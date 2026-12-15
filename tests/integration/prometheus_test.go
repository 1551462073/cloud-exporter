package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Set PROMETHEUS_BINARY to exercise both protocols against a real TSDB.
func TestPrometheusIntegration(t *testing.T) {
	binary := os.Getenv("PROMETHEUS_BINARY")
	if binary == "" {
		t.Skip("set PROMETHEUS_BINARY for real Prometheus")
	}
	a, fixture, config := setup(t)
	exportHTTP := httptest.NewServer(a.Handler())
	defer exportHTTP.Close()
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	runOK(t, e)
	addr := listener.Addr().String()
	runOK(t, listener.Close())
	root := t.TempDir()
	yaml := fmt.Sprintf("global:\n  scrape_interval: 1s\nscrape_configs:\n  - job_name: cloud-exporter\n    static_configs:\n      - targets: [%q]\n", strings.TrimPrefix(exportHTTP.URL, "http://"))
	yaml += "storage:\n  tsdb:\n    out_of_order_time_window: 7d\n"
	cfg := filepath.Join(root, "prometheus.yml")
	runOK(t, os.WriteFile(cfg, []byte(yaml), 0600))
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--config.file="+cfg, "--storage.tsdb.path="+filepath.Join(root, "tsdb"), "--web.listen-address="+addr, "--web.enable-remote-write-receiver")
	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	runOK(t, cmd.Start())
	defer func() {
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	}()
	base := "http://" + addr
	eventually := func(desc string, ok func() bool) {
		t.Helper()
		for !ok() {
			select {
			case <-ctx.Done():
				t.Fatal("timeout: " + desc)
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	eventually("readiness", func() bool {
		r, e := http.Get(base + "/-/ready")
		if e != nil {
			return false
		}
		defer r.Body.Close()
		return r.StatusCode == 200
	})
	config = strings.Replace(config, "127.0.0.1:9090", addr, 1)
	runOK(t, os.WriteFile(a.file, []byte(config), 0600))
	runOK(t, a.Reload())

	runOK(t, a.Once(ctx))
	runOK(t, a.DrainOnce(ctx))
	query := func(q string) string {
		u := base + "/api/v1/query?" + url.Values{"query": {q}}.Encode()
		r, e := http.Get(u)
		if e != nil {
			return ""
		}
		defer r.Body.Close()
		var v struct {
			Data struct{ Result []struct{ Value []any } }
		}
		if json.NewDecoder(r.Body).Decode(&v) != nil || len(v.Data.Result) == 0 {
			return ""
		}
		return fmt.Sprint(v.Data.Result[0].Value[1])
	}
	eventually("Prometheus scrape", func() bool { return query(`count(cloud_metric_value{job="cloud-exporter"})`) == "102" })
	eventually("remote write", func() bool { return query(`count(cloud_metric_value{job=""})`) == "102" })
	if got := query(`cloud_metric_value{scope="BCE_BCC",dim_device="100",job=""}`); got != "100" {
		t.Fatalf("remote value: %q", got)
	}
	if n := num(t, a.db, "SELECT count(*) FROM deliveries WHERE kind='push' AND reason='acknowledged'"); n == 0 {
		t.Fatal("missing remote ack")
	}
	old := time.Now().UTC().Truncate(time.Minute).Add(-24 * time.Hour)
	history := func(at time.Time) {
		t.Helper()
		fixture.Stamp = at.UnixMilli()
		result, err := a.BackfillProduct(ctx, "test", "BCE_CDN", at.Add(-time.Minute), at.Add(time.Minute))
		runOK(t, err)
		if result.Samples != 2 {
			t.Fatalf("backfill result: %+v", result)
		}
		runOK(t, a.DrainOnce(ctx))
	}
	history(old)
	if num(t, a.db, "SELECT count(*) FROM deliveries WHERE kind='late_or_superseded' AND reason='retained_locally'") == 0 {
		t.Fatal("default destination policy did not audit late history")
	}
	runOK(t, os.WriteFile(a.file, []byte(strings.Replace(config, "[[outputs]]", "[[outputs]]\nsend_late_history=true", 1)), 0600))
	runOK(t, a.Reload())
	old = old.Add(-time.Hour)
	history(old)
	eventually("out-of-order historical sample", func() bool {
		return query(fmt.Sprintf(`timestamp(cloud_metric_value{scope="BCE_CDN",dim_device="0",job=""} @ %d)`, old.Unix())) == fmt.Sprint(old.Unix())
	})
}
