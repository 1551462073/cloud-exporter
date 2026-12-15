package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers/baidu"
	"github.com/1551462073/cloud-exporter/internal/transport"
	"github.com/1551462073/cloud-exporter/internal/webui"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func TestConsoleTracksOnlyCurrentConfiguration(t *testing.T) {
	a, fixture, _ := setup(t)
	ctx := context.Background()
	overview := func() webui.Overview {
		t.Helper()
		view, err := a.WebOverview(ctx)
		runOK(t, err)
		return view
	}
	fixture.FailPage = true
	if err := a.Once(ctx); err == nil {
		t.Fatal("expected partial collection failure")
	}
	failed := overview()
	if failed.AccountCount != 1 || failed.Collecting || failed.LastSuccess != 0 || failed.LastRun == 0 ||
		failed.RunErrors == 0 || failed.Targets != 2 || failed.Samples == 0 ||
		failed.Issue == nil || failed.Issue.Account != "test" || failed.Issue.Class != "denied" || failed.Issue.Stage != "fetch" {
		t.Fatalf("partial result lost: %+v", failed)
	}
	fixture.FailPage = false
	runOK(t, a.Once(ctx))
	success := overview()
	if success.RunErrors != 0 || success.Issue != nil || success.LastSuccess == 0 || success.Samples == 0 {
		t.Fatalf("retry result lost: %+v", success)
	}
	// Hold both windows beyond the test clock, even across a minute boundary.
	_, err := a.store.DB.Exec("UPDATE coverage SET cursor=? WHERE cursor>0", time.Now().Add(time.Hour).Unix())
	runOK(t, err)
	runOK(t, a.Once(ctx))
	if view := overview(); view.Samples != 0 || view.Targets != 2 || view.QueriedTargets != 0 || view.RunErrors != 0 {
		t.Fatalf("caught-up targets shown as new observations: %+v", view)
	}
	runOK(t, a.SaveWebSettings(webui.Change{Revision: a.WebState().Revision, Section: "accounts", Action: "delete", ID: "test"}))
	if view := overview(); view.AccountCount != 0 || view.LastRun != 0 || view.Issue != nil || view.Samples != 0 {
		t.Fatalf("new configuration inherited old run: %+v", view)
	}
}

func TestRecoverPendingAndReplay(t *testing.T) {
	a, f, _ := setup(t)
	s := a.store
	g := a.active.Load()
	target := metric.Target{Provider: "baidu_bcm", Account: "test", Region: "bj", Name: "Busy", Period: 60, Stats: []string{"avg"}}
	meta := metric.DecodeMeta{Target: target}
	data := []byte(fmt.Sprintf(`{"timeseries":[{"metricName":"Busy","dataPoints":[{"timestamp":%d,"avg":0}]}]}`, f.Stamp))
	id, e := s.StartRequest(g.cfg.Accounts[0], "bj", "DescribeMetricData", "/v3/bcm/query", 0, nil, 512)
	runOK(t, e)
	runOK(t, s.FinishRequest(id, "ok", 200, "OK", "id", 1, data, &meta, 0))
	runOK(t, s.Clean(g.cfg.Storage, time.Now().Add(50*24*time.Hour).Unix()))
	if n := num(t, s, "SELECT count(*) FROM requests WHERE response IS NOT NULL"); n != 1 {
		t.Fatal("lost pending raw page")
	}
	runOK(t, s.Recover(context.Background(), g.decode))
	_, e = a.Replay(context.Background(), id)
	runOK(t, e)
	if n := num(t, s, "SELECT count(*) FROM samples"); n != 1 {
		t.Fatal(n)
	}
}

func TestCloudRateLimitAndEmptyWindow(t *testing.T) {
	a, _, _ := setup(t)
	g := a.active.Load()
	client := transport.Client()
	g.sources["baidu_bcm"] = baidu.New(g.cfg, a.store, client)
	tries := 0
	client.Transport = bcmfixture.TransportFunc(func(r *http.Request) (*http.Response, error) {
		tries++
		status := 200
		body := `{"success":true,"timeseries":[]}`
		if tries == 1 {
			status = 429
			body = `{"success":false,"code":"TooManyRequests"}`
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	target := metric.Target{Provider: "baidu_bcm", Account: "test", Region: "bj", Scope: "BCE_BCC", Name: "PasswordFailures", Period: 60, Stats: []string{"avg"}}
	read, err := a.target(context.Background(), g, target, nil)
	runOK(t, err)
	if !read.queried || read.samples != 0 {
		t.Fatal("empty query window was not distinguished from a skipped target")
	}
	if tries != 2 || num(t, a.store, "SELECT count(*) FROM requests WHERE http=429 AND retry=0") != 1 || num(t, a.store, "SELECT count(*) FROM requests WHERE http=200 AND retry=1") != 1 {
		t.Fatal("retry audit incomplete")
	}
	if num(t, a.store, "SELECT count(*) FROM coverage WHERE cursor>0 AND state='empty'") != 1 || num(t, a.store, "SELECT count(*) FROM samples") != 0 {
		t.Fatal("empty window became zero")
	}
}

func TestCatchupHonorsSourceRetention(t *testing.T) {
	a, _, _ := setup(t)
	g := a.active.Load()
	g.cfg.Storage.SampleDays = 90
	tgt := metric.Target{Provider: "baidu_bcm", Account: "test", Scope: "BCE_CDN", Region: "global", Name: "Busy", Period: 3600, Stats: []string{"avg"}}
	now := time.Now().Unix()
	_, err := a.store.BeginWindow(tgt, now-50*86400)
	runOK(t, err)
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	var starts []int64
	http.DefaultTransport = bcmfixture.TransportFunc(func(r *http.Request) (*http.Response, error) {
		var q struct{ BeginDatetime string }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		begin, err := time.Parse(time.RFC3339, q.BeginDatetime)
		if err != nil {
			return nil, err
		}
		starts = append(starts, begin.Unix())
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"success":true,"timeseries":[]}`))}, nil
	})
	_, err = a.target(t.Context(), g, tgt, nil)
	runOK(t, err)
	if len(starts) != 2 || starts[0] < now-40*86400 || starts[0] > time.Now().Unix()-40*86400 {
		t.Fatalf("unexpected catchup windows: %v", starts)
	}
	g.cfg.Collection.Delay = 41 * 86400
	tgt.Name = "Delayed"
	_, err = a.target(t.Context(), g, tgt, nil)
	if err == nil || len(starts) != 2 {
		t.Fatalf("unavailable window appeared successful: starts=%v err=%v", starts, err)
	}
}

func TestCanceledDrain(t *testing.T) {
	a, _, _ := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(a.DrainOnce(ctx), context.Canceled) {
		t.Fatal("canceled drain reported success")
	}
}
