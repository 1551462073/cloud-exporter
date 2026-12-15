package integration

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/app"
	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers/baidu"
	"github.com/1551462073/cloud-exporter/internal/storage/sqlite"
)

// Use the real archive and converter so each latest sample and audit link has an origin.
func seedReadBench(b *testing.B, path string, series int) {
	b.Helper()
	store, err := sqlite.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	account := config.Account{ID: "bench", Provider: "baidu_bcm"}
	meta := metric.DecodeMeta{Target: metric.Target{Provider: account.Provider, Account: account.ID, Region: "bj", Scope: "BCE_BCC", Kind: "Instance", Name: "CPU", Unit: "%", Period: 60, Stats: []string{"avg"}}}
	raw := benchmarkPage(time.Now().Add(-99*time.Minute).UnixMilli(), 100)
	source := new(baidu.BCM)
	for i := range series {
		page := bytes.Replace(raw, []byte("i-bench"), []byte(fmt.Sprintf("i-%05d", i)), 1)
		id, err := store.StartRequest(account, "bj", "DescribeMetricData", "/", 0, []byte(`{"metricName":"CPU"}`), 512)
		if err != nil {
			b.Fatal(err)
		}
		if err = store.FinishRequest(id, "ok", 200, "", "", 0, page, &meta, 512); err != nil {
			b.Fatal(err)
		}
		if n, err := store.ReplayPage(b.Context(), source.Decode, id); err != nil || n != 100 {
			b.Fatalf("seed replay: %d, %v", n, err)
		}
	}
}

func BenchmarkRead(b *testing.B) {
	for _, series := range []int{100, 1000} {
		b.Run(strconv.Itoa(series)+"Series", func(b *testing.B) {
			dir := b.TempDir()
			path := filepath.Join(dir, "data", "bcm.sqlite3")
			seedReadBench(b, path, series)
			file := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(file, nil, 0600); err != nil {
				b.Fatal(err)
			}
			service, err := app.New(file)
			if err != nil {
				b.Fatal(err)
			}
			defer service.Close()
			db, err := sql.Open("sqlite", path)
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			server := httptest.NewServer(service.Handler())
			defer server.Close()
			client := server.Client()
			url := server.URL + "/metrics"
			// Prime the SQLite page cache and verify distinct exported series before timing.
			res, err := client.Get(url)
			if err != nil {
				b.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != 200 || bytes.Count(body, []byte("\ncloud_metric_value{")) != series {
				b.Fatalf("bad warm-up response: %s, %v", res.Status, err)
			}
			auditID, err := strconv.ParseInt(res.Header.Get("X-Snapshot-Id"), 10, 64)
			if err != nil {
				b.Fatal(err)
			}

			b.Run("Archive100", func(b *testing.B) {
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					id := 1 + i%series
					i++
					var format string
					var payload []byte
					err := db.QueryRowContext(b.Context(), "SELECT codec,response FROM requests WHERE id=?", id).Scan(&format, &payload)
					if err != nil {
						b.Fatal(err)
					}
					raw, err := codec.Unpack(format, payload)
					if err != nil || format != "gzip" || len(raw) != 4002 {
						b.Fatalf("archive read: %s %d %v", format, len(raw), err)
					}
				}
			})
			b.Run("LatestPoint", func(b *testing.B) {
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					var ts int64
					var v float64
					err := db.QueryRowContext(b.Context(), "SELECT s.ts,s.value FROM series t JOIN samples s ON s.id=t.latest WHERE t.id=?", 1+i%series).Scan(&ts, &v)
					if err != nil || ts <= 0 || v != 8.1 {
						b.Fatalf("latest point: %d %v %v", ts, v, err)
					}
					i++
				}
			})
			b.Run("History100", func(b *testing.B) {
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					rows, err := db.QueryContext(b.Context(), "SELECT ts,value FROM samples WHERE series=? ORDER BY ts,id LIMIT 100", 1+i%series)
					if err != nil {
						b.Fatal(err)
					}
					n := 0
					for rows.Next() {
						var ts int64
						var v float64
						if err := rows.Scan(&ts, &v); err != nil {
							rows.Close()
							b.Fatal(err)
						}
						n++
					}
					rows.Close()
					if err := rows.Err(); err != nil || n != 100 {
						b.Fatalf("history read: %d %v", n, err)
					}
					i++
				}
			})
			b.Run("AuditTrace", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					rows, err := db.QueryContext(b.Context(), `SELECT s.id,r.id,r.http FROM deliveries d JOIN manifest_samples m ON m.manifest=d.manifest
 JOIN samples s ON s.id=m.sample JOIN requests r ON r.id=s.origin WHERE d.id=?`, auditID)
					if err != nil {
						b.Fatal(err)
					}
					n := 0
					for rows.Next() {
						var sample, origin, status int64
						if err := rows.Scan(&sample, &origin, &status); err != nil {
							rows.Close()
							b.Fatal(err)
						}
						n++
					}
					rows.Close()
					if err := rows.Err(); err != nil || n != series {
						b.Fatalf("audit read: %d %v", n, err)
					}
				}
			})
			b.Run("HTTPMetrics", func(b *testing.B) {
				b.ReportAllocs()
				var durations []time.Duration
				for b.Loop() {
					start := time.Now()
					r, err := client.Get(url)
					if err != nil {
						b.Fatal(err)
					}
					n, err := io.Copy(io.Discard, r.Body)
					r.Body.Close()
					if err != nil || r.StatusCode != 200 || n != r.ContentLength || r.Header.Get("X-Snapshot-Id") == "" {
						b.Fatalf("scrape: %s %d %v", r.Status, n, err)
					}
					durations = append(durations, time.Since(start))
				}
				reportLatencyPercentiles(b, durations)
			})
		})
	}
}
