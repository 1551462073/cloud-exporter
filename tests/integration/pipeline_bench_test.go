package integration

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers/baidu"
	"github.com/1551462073/cloud-exporter/internal/storage/sqlite"
)

func reportLatencyPercentiles(b *testing.B, durations []time.Duration) {
	slices.Sort(durations)
	for _, percentile := range []int{95, 99} {
		index := (percentile*len(durations) - 1) / 100
		b.ReportMetric(float64(durations[index].Nanoseconds())/1000, fmt.Sprintf("us/p%d", percentile))
	}
}

func benchmarkPage(start int64, size int) []byte {
	var buf bytes.Buffer
	buf.WriteString(`{"success":true,"timeseries":[{"metricName":"CPU","dimensions":[{"key":"InstanceId","value":"i-bench"}],"dataPoints":[`)
	for i := range size {
		if i > 0 {
			buf.WriteByte(',')
		}
		fmt.Fprintf(&buf, `{"timestamp":%d,"avg":%d.%d}`, start+int64(i)*60000, i%91, i%7)
	}
	buf.WriteString(`]}]}`)
	return buf.Bytes()
}

func BenchmarkPipeline(b *testing.B) {
	const points = 100
	const epoch int64 = 1800000000000
	account := config.Account{ID: "bench", Provider: "baidu_bcm"}
	meta := metric.DecodeMeta{Target: metric.Target{Provider: account.Provider, Account: account.ID, Region: "bj", Scope: "BCE_BCC", Kind: "Instance", Name: "CPU", Unit: "%", Period: 60, Stats: []string{"avg"}}, Routes: []string{"bench-output"}}
	body := benchmarkPage(epoch, points)
	source := new(baidu.BCM)
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"Small", []byte(`{"metric":"CPU"}`)}, {"Page100", body}, {"Page1440", benchmarkPage(epoch, 1440)},
	} {
		b.Run("Pack/"+tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.raw)))
			var packed []byte
			var err error
			for b.Loop() {
				_, packed, err = codec.Pack(tc.raw, 512)
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(packed)), "stored-B/page")
		})
	}
	b.Run("Decode100", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			samples, err := source.Decode(meta, body)
			if err != nil || len(samples) != points {
				b.Fatalf("samples=%d err=%v", len(samples), err)
			}
		}
		b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*points), "ns/sample")
	})
	for _, name := range []string{"Replay100", "ArchiveAndReplay100"} {
		b.Run(name, func(b *testing.B) {
			store, err := sqlite.Open(filepath.Join(b.TempDir(), "benchmark.db"))
			if err != nil {
				b.Fatal(err)
			}
			defer store.Close()
			ts := epoch
			var durations []time.Duration
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				ts += points * 60000
				raw := benchmarkPage(ts, points)
				var start time.Time
				if name == "ArchiveAndReplay100" {
					b.StartTimer()
					start = time.Now()
				}
				id, err := store.StartRequest(account, "bj", "DescribeMetricData", "/", 0, []byte(`{"metricName":"CPU"}`), 512)
				if err != nil {
					b.Fatal(err)
				}
				err = store.FinishRequest(id, "ok", 200, "", "", 0, raw, &meta, 512)
				if err != nil {
					b.Fatal(err)
				}
				if name == "Replay100" {
					b.StartTimer()
					start = time.Now()
				}
				n, err := store.ReplayPage(b.Context(), source.Decode, id)
				durations = append(durations, time.Since(start))
				if err != nil || n != points {
					b.Fatalf("samples=%d err=%v", n, err)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*points), "ns/sample")
			reportLatencyPercentiles(b, durations)
		})
	}
}
