package sqlstore

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

func TestBatchedRevisionsAndQueue(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "pages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	newPage := func() int64 {
		t.Helper()
		id, err := s.StartRequest(config.Account{}, "", "", "", 0, nil, 512)
		if err == nil {
			err = s.FinishRequest(id, "ok", 200, "", "", 0, []byte("page"), &metric.DecodeMeta{}, 512)
		}
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	check := func(want int, stmt string, args ...any) {
		t.Helper()
		var got int
		if err := s.DB.QueryRow(stmt, args...).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d, err %v", stmt, got, want, err)
		}
	}
	older, newer := newPage(), newPage()
	var page []metric.Sample
	for i := range 130 {
		page = append(page, metric.Sample{Timestamp: int64(i + 1), Value: float64(i), Labels: map[string]string{"metric": "cpu"}, Period: 60})
	}
	point := page[129]
	point.Value = 500
	page = append(page, point) // conflicting timestamp inside the last chunk
	if err := s.apply(ctx, older, page, []string{"sink", "sink"}); err == nil {
		t.Fatal("expected queue failure")
	}
	check(0, "SELECT count(*) FROM samples")
	check(0, "SELECT count(*) FROM series")
	check(1, "SELECT count(*) FROM stage WHERE request_id=? AND state='pending'", older)
	if err := s.apply(ctx, older, page, []string{"sink"}); err != nil {
		t.Fatal(err)
	}
	check(130, "SELECT count(*) FROM samples")
	check(129, "SELECT value FROM samples WHERE id=(SELECT latest FROM series)")
	if err := s.apply(ctx, newer, []metric.Sample{page[129], point}, []string{"sink"}); err != nil {
		t.Fatal(err)
	}
	check(500, "SELECT value FROM samples WHERE id=(SELECT latest FROM series)")
	check(131, "SELECT count(*) FROM queue")
	if _, err := s.DB.Exec("DELETE FROM queue; UPDATE stage SET state='pending'"); err != nil {
		t.Fatal(err)
	}
	if err := s.apply(ctx, older, page, []string{"sink"}); err != nil {
		t.Fatal(err)
	}
	if err := s.apply(ctx, newer, []metric.Sample{point}, []string{"sink"}); err != nil {
		t.Fatal(err)
	}
	check(131, "SELECT count(*) FROM samples")
	check(0, "SELECT count(*) FROM queue")
	check(500, "SELECT value FROM samples WHERE id=(SELECT latest FROM series)")
}

func TestOlderPageAfterDuplicateCannotReviseSample(t *testing.T) {
	file := filepath.Join(t.TempDir(), "order.db")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s != nil {
			s.Close()
		}
	})
	var ids [3]int64
	for i := range ids {
		id, err := s.StartRequest(config.Account{}, "", "", "", 0, nil, 512)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.FinishRequest(id, "ok", 200, "", "", 0, []byte("page"), &metric.DecodeMeta{}, 512); err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	for _, step := range []struct {
		idx   int
		value float64
	}{{0, 10}, {2, 10}, {1, 99}} {
		if err := s.apply(context.Background(), ids[step.idx], []metric.Sample{{Timestamp: 1000, Value: step.value}}, []string{"out"}); err != nil {
			t.Fatal(err)
		}
		if step.idx == 0 {
			// Exercise an existing v1 database containing both data and a queue.
			if _, err := s.DB.Exec("ALTER TABLE samples DROP COLUMN last_observed; PRAGMA user_version=1"); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = Open(file)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	var value, origin, queued int64
	err = s.DB.QueryRow("SELECT value, origin, (SELECT COUNT(*) FROM queue) FROM samples WHERE id=(SELECT latest FROM series)").Scan(&value, &origin, &queued)
	if err != nil || value != 10 || origin != ids[0] || queued != 1 {
		t.Fatalf("value=%d origin=%d queued=%d err=%v", value, origin, queued, err)
	}
}
