package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func TestDiscoveryRetryTraceAndCompression(t *testing.T) {
	a, f, _ := setup(t)
	ctx := context.Background()
	f.FailPage = true
	if e := a.Once(ctx); e == nil {
		t.Fatal("expected partial failure")
	}
	if n := num(t, a.db, "SELECT count(*) FROM coverage WHERE state='denied' AND cursor=0"); n != 1 {
		t.Fatal(n)
	}
	initial := num(t, a.db, "SELECT resume_from FROM coverage WHERE state='denied'")
	if initial == 0 {
		t.Fatal("missing start of incomplete window")
	}
	// Model a first collection that failed an hour before the next attempt.
	initial -= 3600
	_, err := a.db.Exec("UPDATE coverage SET resume_from=? WHERE state='denied'", initial)
	runOK(t, err)
	f.FailPage = false
	runOK(t, a.Once(ctx))
	overview, err := a.WebOverview(ctx)
	runOK(t, err)
	if overview.Page == nil || overview.Page.Samples == 0 || overview.Page.RequestID <= 0 || overview.Page.ReadNS <= 0 || overview.Page.WriteNS <= 0 || overview.Page.DecodeNS <= 0 {
		t.Fatalf("missing completed page timing: %+v", overview.Page)
	}
	recent := overview.Archive
	if recent.Limit != 100 || recent.Bodies == 0 || recent.RawBytes <= recent.StoredBytes || recent.StoredBytes <= 0 {
		t.Fatalf("bad archive window: %+v", recent)
	}
	var encoding string
	var payload []byte
	runOK(t, a.db.QueryRow("SELECT qcodec,request FROM requests WHERE action='DescribeMetricData' AND region='gz' ORDER BY id DESC LIMIT 1").Scan(&encoding, &payload))
	raw, err := codec.Unpack(encoding, payload)
	runOK(t, err)
	var q struct {
		Start string `json:"beginDatetime"`
	}
	runOK(t, json.Unmarshal(raw, &q))
	if q.Start != time.Unix(initial, 0).UTC().Format(time.RFC3339) {
		t.Fatalf("resume began at %s, want %s", q.Start, time.Unix(initial, 0).UTC().Format(time.RFC3339))
	}
	if !slices.Contains(f.Offsets, 100) {
		t.Fatal(f.Offsets)
	}
	if n := num(t, a.db, "SELECT count(*) FROM samples"); n != 204 {
		t.Fatalf("stored %d", n)
	}
	if n := num(t, a.db, "SELECT count(*) FROM requests WHERE codec='gzip' AND raw_bytes>length(response)"); n < 1 {
		t.Fatal("no compressed responses")
	}
	if n := num(t, a.db, "SELECT count(*) FROM queue"); n != 204 {
		t.Fatal(n)
	}
	text := scrapeTest(t, a)
	if !strings.Contains(text, `dim_NodeId="node-1"`) || !strings.Contains(text, `region="global"`) {
		t.Fatal("dimension or global product missing")
	}
	scrapeTest(t, a)
	if n := num(t, a.db, "SELECT count(DISTINCT manifest) FROM deliveries WHERE kind='scrape'"); n != 1 {
		t.Fatal("snapshot not shared")
	}
	if n := num(t, a.db, "SELECT count(*) FROM manifest_samples m JOIN samples s ON s.id=m.sample JOIN requests r ON r.id=s.origin"); n != 102 {
		t.Fatal(n)
	}
	rows, e := a.db.Query("SELECT codec,response FROM requests WHERE response IS NOT NULL")
	runOK(t, e)
	defer rows.Close()
	for rows.Next() {
		var encoding string
		var body []byte
		runOK(t, rows.Scan(&encoding, &body))
		raw, e := codec.Unpack(encoding, body)
		runOK(t, e)
		for _, key := range []string{bcmfixture.SK, bcmfixture.Token, bcmfixture.AK, "redaction-check-private"} {
			if bytes.Contains(raw, []byte(key)) {
				t.Fatal("credential in archive")
			}
		}
	}
}

func TestOverviewLimitsArchiveWindow(t *testing.T) {
	a, _, _ := setup(t)
	_, err := a.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<101)
 INSERT INTO requests(started, provider,account,region,action,route,retry,response,raw_bytes)
 SELECT 0,'','','','','',0,CASE WHEN i<101 THEN zeroblob(4) END,100 FROM n`)
	runOK(t, err)
	status, err := a.WebOverview(context.Background())
	runOK(t, err)
	r := status.Archive
	if status.Page != nil || r.Bodies != 99 || r.RawBytes != 9900 || r.StoredBytes != 396 {
		t.Fatal(status)
	}
}

func TestScrapeFailureIsAudited(t *testing.T) {
	a, _, _ := setup(t)
	runOK(t, a.Once(context.Background()))
	_, err := a.db.Exec("UPDATE series SET dimensions='invalid' WHERE id=(SELECT min(id) FROM series)")
	runOK(t, err)
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != 503 || num(t, a.db, "SELECT count(*) FROM deliveries WHERE kind='scrape' AND status=503 AND reason='snapshot_failed'") != 1 {
		t.Fatal("failed scrape missing from audit")
	}
}

type shortScrapeWriter struct {
	*httptest.ResponseRecorder
}

func (w shortScrapeWriter) WriteString(s string) (int, error) {
	if w.Body.Len() != 0 {
		n, _ := w.ResponseRecorder.WriteString(s[:1])
		return n, io.ErrClosedPipe
	}
	return w.ResponseRecorder.WriteString(s)
}

func TestPartialScrapeByteCount(t *testing.T) {
	a, _, _ := setup(t)
	w := shortScrapeWriter{httptest.NewRecorder()}
	a.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if num(t, a.db, "SELECT bytes FROM deliveries WHERE id=? AND reason='write_failed'", w.Header().Get("X-Snapshot-Id")) != int64(w.Body.Len()) {
		t.Fatal("partial response size does not match audit")
	}
}
