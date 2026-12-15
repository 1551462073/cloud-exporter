package integration

import (
	"database/sql"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/1551462073/cloud-exporter/internal/app"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

type harness struct {
	*app.App
	file string
	db   *sql.DB
}

func setup(t *testing.T) (*harness, *bcmfixture.Fixture, string) {
	t.Helper()
	file, f := bcmfixture.Prepare(t)
	a, e := app.New(file)
	runOK(t, e)
	t.Cleanup(func() { a.Close() })
	db, e := sql.Open("sqlite", filepath.Join(filepath.Dir(file), "data", "db"))
	runOK(t, e)
	t.Cleanup(func() { db.Close() })
	return &harness{a, file, db}, f, bcmfixture.ConfigTOML
}

func num(t *testing.T, db *sql.DB, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if e := db.QueryRow(q, args...).Scan(&n); e != nil {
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

func scrapeTest(t *testing.T, a *harness) string {
	t.Helper()
	r := httptest.NewRecorder()
	a.Handler().ServeHTTP(r, httptest.NewRequest("GET", "/metrics", nil))
	if r.Code != 200 {
		t.Fatalf("scrape %d: %s", r.Code, r.Body)
	}
	return r.Body.String()
}
