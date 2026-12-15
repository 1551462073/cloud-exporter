package baidu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/1551462073/cloud-exporter/internal/metric"
)

func TestCyclicPagesStopBeforeReplay(t *testing.T) {
	b, store, cfg, _ := setupBCM(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var q struct{ Offset int }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		if q.Offset >= 300 {
			http.Error(w, "overran repeated page", 400)
			return
		}
		var curves []any
		for i := range 100 {
			device := fmt.Sprint(i + q.Offset%200)
			dims := []map[string]string{{"key": "node", "value": device}, {"key": "region", "value": "bj"}}
			if q.Offset == 200 {
				dims[0], dims[1] = dims[1], dims[0]
			}
			curves = append(curves, map[string]any{"dimensions": dims, "metricName": "CPU", "dataPoints": []any{map[string]int{"timestamp": 1000, "avg": q.Offset}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "timeseries": curves})
	}))
	defer srv.Close()
	b.endpoint = func(string) string { return srv.URL }
	b.http = srv.Client()
	tgt := metric.Target{Scope: "BCE_BCC", Provider: "baidu_bcm", Account: cfg.Accounts[0].ID, Region: "bj", Kind: "Instance", Name: "CPU", Stats: []string{"avg"}, Period: 60}
	n, err := b.Fetch(context.Background(), tgt, 0, 60, nil)
	if err == nil || !strings.Contains(err.Error(), "repeated BCM") || calls != 3 || n != 200 {
		t.Fatalf("calls=%d samples=%d err=%v", calls, n, err)
	}
	runOK(t, store.Recover(context.Background(), b.Decode))
	if num(t, store, "SELECT count(*) FROM samples") != 200 || num(t, store, "SELECT count(*) FROM stage WHERE state='pending'") != 0 || num(t, store, "SELECT count(*) FROM requests WHERE http=200 AND status!='ok' AND response IS NOT NULL") != 1 {
		t.Fatal("rejected page must remain archived without publishing revisions")
	}
}
