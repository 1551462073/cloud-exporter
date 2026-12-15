package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

func TestBackfillRespectsRangeAndLiveCursor(t *testing.T) {
	a, fixture, _ := setup(t)
	ctx := context.Background()
	_, err := a.OnceProduct(ctx, "test", "BCE_BCC")
	runOK(t, err)
	cursor := num(t, a.store, "SELECT max(cursor) FROM coverage")
	// A partially completed real-time window must also survive a manual backfill.
	_, err = a.store.DB.Exec("UPDATE coverage SET resume_from=? WHERE cursor>0", cursor-600)
	runOK(t, err)
	recent := num(t, a.store, "SELECT max(ts) FROM samples")
	queued := num(t, a.store, "SELECT count(*) FROM queue")
	end := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	start := end.Add(-24 * time.Hour)
	boundary := start.Add(1439 * time.Minute)
	fixture.Stamp = boundary.UnixMilli()
	run, err := a.BackfillProduct(ctx, "test", "BCE_BCC", start, end)
	runOK(t, err)
	if run.Targets != 1 || run.CompletedWindows != 2 || run.EmptyWindows != 0 || run.Samples != 202 || run.Failures != 0 {
		t.Fatalf("unexpected split or bounds: %+v", run)
	}
	rows := num(t, a.store, "SELECT count(*) FROM samples WHERE ts>=? AND ts<?", start.UnixMilli(), end.UnixMilli())
	if rows != 202 || num(t, a.store, "SELECT max(cursor) FROM coverage") != cursor || num(t, a.store, "SELECT min(resume_from) FROM coverage WHERE cursor>0") != cursor-600 || num(t, a.store, "SELECT min(s.ts) FROM series JOIN samples s ON s.id=series.latest") != recent {
		t.Fatal("missing history samples, or live cursor/snapshot changed")
	}
	again, err := a.BackfillProduct(ctx, "test", "BCE_BCC", start, end)
	runOK(t, err)
	if again.Samples != run.Samples || num(t, a.store, "SELECT count(*) FROM queue") != queued+rows || num(t, a.store, "SELECT count(*) FROM samples WHERE ts<?", recent-60000) != rows {
		t.Fatal("repeat range duplicated persisted samples or delivery work")
	}
	empty, err := a.BackfillProduct(ctx, "test", "BCE_BCC", boundary.Add(-2*time.Minute), boundary.Add(-time.Minute))
	runOK(t, err)
	if empty.Samples != 0 || empty.EmptyWindows != 1 {
		t.Fatal("exclusive end or empty result", empty)
	}
	fixture.FailPage = true
	partial, err := a.BackfillProduct(ctx, "test", "BCE_BCC", start, end)
	if err == nil || partial.Failures != 1 || partial.Samples != 100 || !strings.Contains(partial.FirstError, "Forbidden") {
		t.Fatalf("partial response lost: %+v %v", partial, err)
	}
}

type waitingHistory struct {
	providers.Source
	providers.HistorySource
	started chan struct{}
}

func (s *waitingHistory) FetchHistory(ctx context.Context, _ metric.Target, _ metric.TimeRange, _ []string) (int, error) {
	close(s.started)
	<-ctx.Done()
	return 0, ctx.Err()
}

func TestBackfillAllowsLiveCollectionAndCancelsOnReload(t *testing.T) {
	a, _, _ := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	g := a.active.Load()
	source := g.sources["baidu_bcm"]
	slow := &waitingHistory{source, source.(providers.HistorySource), make(chan struct{})}
	g.sources["baidu_bcm"] = slow
	end := time.Now().UTC().Truncate(time.Minute)
	done := make(chan error, 1)
	go func() {
		_, err := a.BackfillProduct(ctx, "test", "BCE_CDN", end.Add(-time.Hour), end)
		done <- err
	}()
	select {
	case <-slow.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := a.BackfillProduct(ctx, "test", "BCE_BCC", end.Add(-time.Hour), end); !errors.Is(err, webui.ErrBackfillBusy) {
		t.Fatal(err)
	}
	run, err := a.OnceProduct(ctx, "test", "BCE_CDN")
	runOK(t, err)
	if run.Samples == 0 {
		t.Fatal("live collection stalled during backfill")
	}
	state := a.WebState()
	policy := state.Config.Collection
	policy.QPS++
	runOK(t, a.SaveWebSettings(webui.Change{Revision: state.Revision, Section: "collection", Action: "update", Collection: &policy}))
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("reload did not stop old credentials and policy")
	}
}

func TestBackfillValidation(t *testing.T) {
	a, _, _ := setup(t)
	now := time.Now().UTC().Truncate(time.Second)
	ac := a.WebState().Config.Accounts[0]
	ac.Scopes = []string{"BCE_CDN"}
	runOK(t, a.SaveWebSettings(webui.Change{Revision: a.WebState().Revision, Section: "accounts", Action: "update", ID: ac.ID, Account: &ac, Credential: &webui.Credential{Mode: "keep"}}))
	for _, tc := range []struct {
		account, scope string
		start, end     time.Time
		message        string
	}{
		{"test", "BCE_CDN", now, now, "区间"},
		{"test", "BCE_CDN", now.Add(-time.Hour), now.Add(time.Hour), "区间"},
		{"test", "BCE_CDN", now.Add(-41 * 24 * time.Hour), now, "厂商"},
		{"test", "BCE_CDN", now.Add(-31 * 24 * time.Hour), now, "本地"},
		{"test", "BCE_BCC", now.Add(-time.Hour), now, "未启用"},
		{"unknown", "BCE_CDN", now.Add(-time.Hour), now, "找不到账号"},
	} {
		_, err := a.BackfillProduct(context.Background(), tc.account, tc.scope, tc.start, tc.end)
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("unexpected validation: %v", err)
		}
	}
	if num(t, a.store, "SELECT count(*) FROM requests") != 0 {
		t.Fatal("invalid range reached cloud")
	}
}

func TestBlockedHistoryLeavesLiveDeliveryAvailable(t *testing.T) {
	a, fixture, raw := setup(t)
	var rejected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if rejected.Load() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	raw = strings.Replace(raw, "[[outputs]]", "[[outputs]]\nsend_late_history=true", 1)
	runOK(t, os.WriteFile(a.file, []byte(strings.ReplaceAll(raw, "http://127.0.0.1:9090", server.URL)), 0600))
	runOK(t, a.Reload())
	ctx := context.Background()
	_, err := a.OnceProduct(ctx, "test", "BCE_CDN")
	runOK(t, err)
	runOK(t, a.DrainOnce(ctx))
	dest := a.WebState().Config.Outputs[0]
	old := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour * 6)
	original := fixture.Stamp
	fixture.Stamp = old.UnixMilli()
	_, err = a.BackfillProduct(ctx, "test", "BCE_CDN", old.Add(-time.Minute), old.Add(time.Minute))
	runOK(t, err)
	rejected.Store(true)
	if err := a.DrainOnce(ctx); err == nil {
		t.Fatal("expected rejection of late points")
	}
	batch := num(t, a.store, "SELECT id FROM batches WHERE route=? AND state='blocked'", dest.HistoryRoute())
	fixture.Stamp = original
	rejected.Store(false)
	_, err = a.OnceProduct(ctx, "test", "BCE_BCC")
	runOK(t, err)
	runOK(t, a.DrainOnce(ctx))
	if num(t, a.store, "SELECT count(*) FROM batches WHERE route=? AND state='acked'", dest.Key()) != 2 {
		t.Fatal("rejected history blocked live batches")
	}
	runOK(t, a.RetryBatch(batch))
	runOK(t, a.DrainOnce(ctx))
	if num(t, a.store, "SELECT count(*) FROM queue") != 0 {
		t.Fatal("history retry did not drain")
	}
}
