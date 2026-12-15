package sqlite_test

import (
	"bytes"
	"context"
	"fmt"
	"github.com/1551462073/cloud-exporter/internal/app"
	"github.com/1551462073/cloud-exporter/internal/storage/sqlite"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
	"slices"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/outputs/prometheus"
	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
)

// Collect through the app, then reopen its actual archive to exercise the durable queue.
func seededStore(t *testing.T) (*sqlite.Store, *config.Config) {
	t.Helper()
	file, _ := bcmfixture.Prepare(t)
	service, e := app.New(file)
	runOK(t, e)
	defer service.Close()
	runOK(t, service.Once(context.Background()))
	runOK(t, service.Close())
	cfg, e := app.ReadConfig(file)
	runOK(t, e)
	store, e := sqlite.Open(cfg.Storage.Path)
	runOK(t, e)
	t.Cleanup(func() { store.Close() })
	return store, cfg
}
func num(t *testing.T, s *sqlite.Store, q string, args ...any) int64 {
	t.Helper()
	var value int64
	runOK(t, s.DB.QueryRow(q, args...).Scan(&value))
	return value
}
func runOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type mockSender struct {
	prometheus.RemoteWrite
	status int
	bodies [][]byte
}

func (m *mockSender) Send(_ context.Context, _ config.Destination, p []byte) (int, error) {
	m.bodies = append(m.bodies, slices.Clone(p))
	if m.status != 200 {
		return m.status, fmt.Errorf("reject")
	}
	return 200, nil
}

func TestIntermediateRetentionAndDeliveryRecovery(t *testing.T) {
	s, cfg := seededStore(t)
	ctx := context.Background()
	d := cfg.Outputs[0]
	m := &mockSender{status: 503}
	if _, e := s.SendBatch(ctx, d, cfg.Storage, m); e == nil {
		t.Fatal("expected failure")
	}
	future := time.Now().Add(45 * 24 * time.Hour).Unix()
	runOK(t, s.Clean(cfg.Storage, future))
	if n := num(t, s, "SELECT count(*) FROM stage WHERE state='done'"); n != 0 {
		t.Fatal(n)
	}
	if n := num(t, s, "SELECT count(*) FROM requests WHERE response IS NOT NULL"); n != 0 {
		t.Fatal(n)
	}
	if n := num(t, s, "SELECT count(*) FROM samples"); n != 204 {
		t.Fatal("pending samples lost", n)
	}
	if n := num(t, s, "SELECT count(*) FROM batches WHERE payload IS NOT NULL"); n != 1 {
		t.Fatal("lost frozen payload")
	}
	_, e := s.DB.Exec("UPDATE batches SET due=0")
	runOK(t, e)
	m.status = 200
	_, e = s.SendBatch(ctx, d, cfg.Storage, m)
	runOK(t, e)
	if !bytes.Equal(m.bodies[0], m.bodies[1]) {
		t.Fatal("retry payload changed")
	}
	raw, e := snappy.Decode(nil, m.bodies[0])
	runOK(t, e)
	var wr prompb.WriteRequest
	runOK(t, wr.Unmarshal(raw))
	if len(wr.Timeseries) != 102 {
		t.Fatal(len(wr.Timeseries))
	}
	for _, series := range wr.Timeseries {
		if len(series.Samples) != 2 || series.Samples[0].Timestamp >= series.Samples[1].Timestamp {
			t.Fatal("out of order")
		}
	}
	runOK(t, s.Clean(cfg.Storage, future))
	for _, table := range []string{"queue", "batches", "samples", "requests", "manifests", "series", "sent", "deliveries"} {
		if n := num(t, s, "SELECT count(*) FROM "+table); n != 0 {
			t.Fatal(table, n)
		}
	}
}

func TestFrozenBatchAcrossRestart(t *testing.T) {
	s, cfg := seededStore(t)
	ctx := context.Background()
	m := &mockSender{status: 403}
	d := cfg.Outputs[0]
	if _, err := s.SendBatch(ctx, d, cfg.Storage, m); err == nil {
		t.Fatal("expected rejected batch")
	}
	batch := num(t, s, "SELECT id FROM batches WHERE state='blocked'")
	runOK(t, s.Close())
	restarted, err := sqlite.Open(cfg.Storage.Path)
	runOK(t, err)
	defer restarted.Close()
	m.status = 200
	ok, err := restarted.SendBatch(ctx, d, cfg.Storage, m)
	runOK(t, err)
	if ok || len(m.bodies) != 1 {
		t.Fatal("rejected batch resent automatically")
	}
	runOK(t, restarted.RetryBatch(batch))
	ok, err = restarted.SendBatch(ctx, d, cfg.Storage, m)
	runOK(t, err)
	if !ok || !bytes.Equal(m.bodies[0], m.bodies[1]) {
		t.Fatal("restarted with changed payload")
	}
	runOK(t, restarted.Clean(cfg.Storage, time.Now().Add(25*time.Hour).Unix()))
	if num(t, restarted, "SELECT count(*) FROM batches WHERE payload IS NULL AND state='acked'") != 1 || num(t, restarted, "SELECT count(*) FROM deliveries WHERE batch=?", batch) != 2 {
		t.Fatal("intermediate payload and audit do not have independent lifetimes")
	}
}
