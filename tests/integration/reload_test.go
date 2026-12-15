package integration

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/app"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func TestLoopbackConfigWatcher(t *testing.T) {
	if os.Getenv("PROMETHEUS_BINARY") == "" {
		t.Skip("set PROMETHEUS_BINARY for loopback integration tests")
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	runOK(t, e)
	address := listener.Addr().String()
	runOK(t, listener.Close())
	file, _ := bcmfixture.Prepare(t)
	base := bcmfixture.ConfigTOML
	config := fmt.Sprintf("listen=%q\n%s", address, strings.Replace(base, "delay=0", "stale=900\ndelay=0", 1))
	config = strings.Split(config, "[[outputs]]")[0]

	replace := func(s string) {
		runOK(t, os.WriteFile(file+".new", []byte(s), 0600))
		runOK(t, os.Rename(file+".new", file))
	}
	replace(config)
	service, e := app.New(file)
	runOK(t, e)
	defer service.Close()
	ctx, stop := context.WithCancel(context.Background())
	hup := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- service.Run(ctx, hup, "127.0.0.1:0") }()
	defer func() { stop(); runOK(t, <-done) }()
	until := func(test func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for !test() {
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for running exporter")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	readGauge := func(key string) int64 {
		r, e := http.Get("http://" + address + "/metrics")
		if e != nil {
			return -1
		}
		defer r.Body.Close()
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			return -1
		}
		for line := range strings.SplitSeq(string(raw), "\n") {
			if v, ok := strings.CutPrefix(line, "cloud_exporter_"+key+" "); ok {
				n, _ := strconv.ParseInt(v, 10, 64)
				return n
			}
		}
		return -1
	}
	until(func() bool { return readGauge("last_success_timestamp_seconds") > 0 })
	first := readGauge("last_reload_timestamp_seconds")
	replace(strings.Replace(config, "stale=900", "stale=42", 1))
	until(func() bool { return readGauge("last_reload_timestamp_seconds") > first })
	loaded := readGauge("last_reload_timestamp_seconds")
	replace(strings.Replace(config, "stale=900", "stale=-4", 1))
	hup <- syscall.SIGHUP
	until(func() bool { return readGauge("config_reload_errors_total") > 0 })
	if readGauge("last_reload_timestamp_seconds") != loaded {
		t.Fatal("invalid edit replaced active configuration")
	}
	r, e := http.Get("http://" + address + "/metrics")
	runOK(t, e)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatal("exporter unavailable during reload")
	}
}
