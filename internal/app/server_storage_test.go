package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/webui"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

// The DSN must point to an empty disposable database owned by this test.
func TestServerStoragePipeline(t *testing.T) {
	for _, driver := range []string{"mysql", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			env := "CLOUD_EXPORTER_TEST_" + strings.ToUpper(driver) + "_DSN"
			if os.Getenv(env) == "" {
				t.Skip("set " + env + " to an empty disposable database")
			}
			file, fixture := bcmfixture.Prepare(t)
			var reject atomic.Bool
			reject.Store(true)
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if reject.Load() {
					w.WriteHeader(403)
					return
				}
				w.WriteHeader(204)
			}))
			defer receiver.Close()
			raw := fmt.Sprintf("[database]\ndriver=%q\ndsn_env=%q\n", driver, env) + strings.ReplaceAll(bcmfixture.ConfigTOML, "http://127.0.0.1:9090", receiver.URL)
			raw = strings.Replace(raw, "[[outputs]]", `[[accounts.products]]
scope="BCE_BCC"
statistics=["avg"]
metrics=["Busy"]
regions=["bj"]
interval=120
delay=0
lookback=360
[[outputs]]
send_late_history=true`, 1)
			runOK(t, os.WriteFile(file, []byte(raw), 0600))
			a, err := New(file)
			runOK(t, err)
			defer func() {
				if a != nil {
					a.Close()
				}
			}()
			if num(t, a.store, "SELECT count(*) FROM requests") != 0 {
				t.Fatal("test requires an unused database")
			}
			if second, e := New(file); e == nil {
				second.Close()
				t.Fatal("second writer acquired database")
			}
			ctx := context.Background()
			runOK(t, a.Once(ctx))
			checkSuccessfulCoverage(t, a)
			overview, err := a.WebOverview(ctx)
			runOK(t, err)
			if a.DrainOnce(ctx) == nil {
				t.Fatal("receiver refusal was not reported")
			}
			reject.Store(false)
			batch := num(t, a.store, "SELECT id FROM batches WHERE state='blocked'")
			runOK(t, a.Close())
			a = nil
			a, err = New(file)
			runOK(t, err)
			if num(t, a.store, "SELECT count(*) FROM queue") == 0 {
				t.Fatal("restart lost unacknowledged samples")
			}
			runOK(t, a.RetryBatch(batch))
			runOK(t, a.DrainOnce(ctx))
			text := scrapeTest(t, a)
			if !strings.Contains(text, `region="bj"`) || !strings.Contains(text, `region="global"`) {
				t.Fatal("missing product overrides or global product")
			}
			if got := num(t, a.store, "SELECT count(*) FROM coverage WHERE state='catalog'"); got != 2 {
				t.Fatalf("expected two discovered products, got %d", got)
			}
			if overview.Samples == 0 || overview.Archive.Bodies == 0 || overview.Page == nil {
				t.Fatal("missing run evidence")
			}
			audits, err := a.WebDeliveries(ctx)
			runOK(t, err)
			if len(audits) < 2 || audits[0].Reason != "served" || audits[1].Reason != "acknowledged" {
				t.Fatalf("unexpected audits %+v", audits)
			}
			old := time.Now().UTC().Truncate(time.Minute).Add(-24 * time.Hour)
			fixture.Stamp = old.UnixMilli()
			backfill, err := a.BackfillProduct(ctx, "test", "BCE_CDN", old.Add(-time.Minute), old.Add(time.Minute))
			runOK(t, err)
			runOK(t, a.DrainOnce(ctx))
			if backfill.Samples != 2 || num(t, a.store, "SELECT count(*) FROM batches WHERE route=? AND state='acked'", a.WebState().Config.Outputs[0].HistoryRoute()) != 1 {
				t.Fatal("missing acknowledged history batch")
			}
			sampleCount := num(t, a.store, "SELECT count(*) FROM samples")
			_, err = a.Replay(ctx, overview.Page.RequestID)
			runOK(t, err)
			if num(t, a.store, "SELECT count(*) FROM samples") != sampleCount || num(t, a.store, "SELECT count(*) FROM queue") != 0 {
				t.Fatal("replay duplicated data")
			}
			c := a.WebState().Config.Collection
			c.QPS = 40
			runOK(t, a.SaveWebSettings(webui.Change{Section: "collection", Action: "update", Revision: a.WebState().Revision, Collection: &c}))
			// Reopen a populated v1 schema with delivered samples and saved settings.
			_, err = a.store.DB.Exec("ALTER TABLE samples DROP COLUMN last_observed")
			runOK(t, err)
			_, err = a.store.DB.Exec("UPDATE cloud_exporter_schema SET version=1 WHERE id=1")
			runOK(t, err)
			runOK(t, a.Close())
			a = nil
			a, err = New(file)
			runOK(t, err)
			if a.WebState().Config.Collection.QPS != 40 || num(t, a.store, "SELECT count(*) FROM samples") != sampleCount {
				t.Fatal("restart lost settings or samples")
			}
			checkServerReplayOrder(t, a)
			runOK(t, a.store.Clean(a.WebState().Config.Storage, time.Now().Add(100*24*time.Hour).Unix()))
			if num(t, a.store, "SELECT count(*) FROM samples") != 0 || num(t, a.store, "SELECT count(*) FROM requests") != 0 {
				t.Fatal("retention left expired data")
			}
		})
	}
}

func checkServerReplayOrder(t *testing.T, a *App) {
	t.Helper()
	ac := a.WebState().Config.Accounts[0]
	target := metric.Target{Account: ac.ID, Provider: ac.Provider, Scope: "BCE_BCC", Name: "ReplayOrder", Period: 60, Stats: []string{"avg"}}
	meta := metric.DecodeMeta{Target: target, Routes: []string{a.WebState().Config.Outputs[0].Key()}}
	var ids []int64
	for _, value := range []int{10, 99, 10} {
		id, err := a.store.StartRequest(ac, "bj", "DescribeMetricData", "/v3/bcm/query", 0, nil, 512)
		runOK(t, err)
		body := fmt.Sprintf(`{"timeseries":[{"metricName":"ReplayOrder","dataPoints":[{"timestamp":1000,"avg":%d}]}]}`, value)
		runOK(t, a.store.FinishRequest(id, "ok", 200, "", "", 0, []byte(body), &meta, 512))
		ids = append(ids, id)
	}
	for _, i := range []int{0, 2, 1} {
		_, err := a.Replay(context.Background(), ids[i])
		runOK(t, err)
	}
	if num(t, a.store, "SELECT count(*) FROM samples WHERE ts=1000 AND value=10 AND origin=? AND last_observed=?", ids[0], ids[2]) != 1 || num(t, a.store, "SELECT count(*) FROM queue") != 1 {
		t.Fatal("out-of-order replay changed a confirmed sample or its delivery")
	}
	runOK(t, a.DrainOnce(context.Background()))
}
