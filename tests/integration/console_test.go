package integration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/webui"
)

func TestConsoleOperatorWorkflow(t *testing.T) {
	if os.Getenv("CLOUD_EXPORTER_PLAYWRIGHT") == "" {
		t.Skip("set CLOUD_EXPORTER_PLAYWRIGHT to the installed Playwright module")
	}
	a, _, _ := setup(t)
	handler := webui.NewHandler(a, "browser-fixture")
	// Hold one HTTP response open so the browser can prove explicit cancellation
	// reaches the server while ordinary navigation keeps the connection alive.
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/backfill" && r.Header.Get("X-Test-Wait") == "cancel" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(15 * time.Second):
			}
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()

	cmd := exec.CommandContext(t.Context(), "node", "testdata/console-flow.cjs", server.URL)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console workflow: %v\n%s", err, b)
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("canceling the task did not cancel the HTTP request")
	}
	if n := num(t, a.db, "SELECT count(*) FROM samples"); n == 0 {
		t.Fatal("the browser workflow did not store any samples")
	}
}
