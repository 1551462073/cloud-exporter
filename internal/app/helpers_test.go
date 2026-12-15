package app

import (
	"net/http/httptest"
	"testing"

	"github.com/1551462073/cloud-exporter/internal/storage/sqlite"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func setup(t *testing.T) (*App, *bcmfixture.Fixture, string) {
	t.Helper()
	file, f := bcmfixture.Prepare(t)
	a, e := New(file)
	runOK(t, e)
	t.Cleanup(func() { a.Close() })
	return a, f, bcmfixture.ConfigTOML
}

func num(t *testing.T, s *sqlite.Store, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if e := s.DB.QueryRow(q, args...).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func runOK(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func scrapeTest(t *testing.T, a *App) string {
	t.Helper()
	r := httptest.NewRecorder()
	a.Handler().ServeHTTP(r, httptest.NewRequest("GET", "/metrics", nil))
	if r.Code != 200 {
		t.Fatalf("scrape %d: %s", r.Code, r.Body)
	}
	return r.Body.String()
}
