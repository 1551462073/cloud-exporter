package webui

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/metric"
)

type testSettings struct{ writes int }

func (*testSettings) BackfillProduct(_ context.Context, account, product string, from, to time.Time) (BackfillResult, error) {
	if account == "busy" {
		return BackfillResult{}, ErrBackfillBusy
	}
	if product != "BCE_BCC" || !from.Before(to) {
		return BackfillResult{}, errors.New("invalid backfill")
	}
	return BackfillResult{CompletedWindows: 1}, nil
}

func (*testSettings) OnceProduct(_ context.Context, account, product string) (RunResult, error) {
	if account != "example" || product != "BCE_BCC" {
		return RunResult{}, ErrCollectionBusy
	}
	return RunResult{Targets: 1}, nil
}

func (*testSettings) WebState() State                               { return State{Revision: "initial"} }
func (*testSettings) WebOverview(context.Context) (Overview, error) { return Overview{}, nil }
func (*testSettings) WebCoverage(_ context.Context, provider, account string) ([]metric.CoverageGroup, error) {
	if account != "example" || (provider != "" && provider != "baidu_bcm") {
		return nil, ErrUnknownAccount
	}
	return []metric.CoverageGroup{}, nil
}
func (*testSettings) WebDeliveries(context.Context) ([]metric.DeliveryAttempt, error) {
	return nil, nil
}
func (s *testSettings) SaveWebSettings(c Change) error {
	if c.Revision != "initial" {
		return ErrConflict
	}
	s.writes++
	return nil
}
func TestPrivateConsoleAPI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "console")
	key, e := AccessKey(dir)
	if e != nil {
		t.Fatal(e)
	}
	again, e := AccessKey(dir)
	if e != nil || again != key {
		t.Fatal("access key did not persist")
	}
	s := &testSettings{}
	h := NewHandler(s, key)
	request := func(method, path, token, host, peer, origin, body string) int {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = host
		r.RemoteAddr = peer
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	host, peer := "127.0.0.1:9109", "127.0.0.1:50000"
	for _, tc := range []struct {
		path, token string
		code        int
	}{
		{"/api/coverage?account=example", "", 401}, {"/api/coverage", key, 400},
		{"/api/coverage?account=missing", key, 404}, {"/api/coverage?account=example", key, 200},
		{"/api/coverage?provider=baidu_bcm&account=example", key, 200}, {"/api/coverage?provider=other&account=example", key, 404},
	} {
		if got := request("GET", tc.path, tc.token, host, peer, "", ""); got != tc.code {
			t.Fatalf("%s: HTTP %d, want %d", tc.path, got, tc.code)
		}
	}
	collect := func(key, body string) int {
		return request("POST", "/api/collect-product", key, host, peer, "", body)
	}
	const selection = `{"Account":"example","Product":"BCE_BCC"}`
	const history = `{"Account":"example","Product":"BCE_BCC","From":"2026-01-02T08:00:00+08:00","To":"2026-01-02T01:00:00Z"}`
	for _, tc := range []struct {
		token, body string
		status      int
	}{
		{"", history, 401}, {key, selection, 400}, {key, history, 200},
		{key, strings.Replace(history, "example", "busy", 1), 409},
		{key, strings.Replace(history, "BCE_BCC", "unknown", 1), 422},
		{key, strings.Replace(history, "T01:00:00Z", "T01:00:00", 1), 400},
	} {
		if got := request("POST", "/api/backfill", tc.token, host, peer, "", tc.body); got != tc.status {
			t.Fatalf("backfill HTTP %d, want %d", got, tc.status)
		}
	}
	if collect("", selection) != 401 || collect(key, "{}") != 400 || collect(key, selection) != 200 || collect(key, `{"Account":"busy","Product":"BCE_BCC"}`) != 409 {
		t.Fatal("unexpected product collection API response")
	}
	if request("GET", "/api/deliveries", "", host, peer, "", "") != 401 || request("GET", "/api/deliveries", key, host, peer, "", "") != 200 {
		t.Fatal("unexpected delivery audit access")
	}
	if request("GET", "/api/overview", "", host, peer, "", "") != 401 || request("GET", "/api/overview", key, host, peer, "", "") != 200 {
		t.Fatal("unexpected overview access")
	}
	if request("GET", "/", "", host, peer, "", "") != 200 || request("GET", "/api/settings", "", host, peer, "", "") != 401 || request("GET", "/api/settings", key, host, peer, "", "") != 200 {
		t.Fatal("incorrect console authentication")
	}
	for _, v := range []struct{ host, peer, origin string }{{"untrusted.invalid", peer, ""}, {host, "192.0.2.10:50000", ""}, {host, peer, "http://untrusted.invalid"}} {
		if request("POST", "/api/settings", key, v.host, v.peer, v.origin, `{"Revision":"initial"}`) != 403 {
			t.Fatal("request crossed console boundary")
		}
	}
	if request("POST", "/api/settings", key, host, peer, "", `{}`) != 409 || request("POST", "/api/settings", key, host, peer, "", `{"Revision":"initial","unexpected":1}`) != 400 || request("POST", "/api/settings", key, host, peer, "", `{"Revision":"initial"}`) != 200 || s.writes != 1 {
		t.Fatal("unexpected API write")
	}
	if l, err := LocalListener("0.0.0.0:0"); err == nil {
		l.Close()
		t.Fatal("non-local admin listener permitted")
	}
}
