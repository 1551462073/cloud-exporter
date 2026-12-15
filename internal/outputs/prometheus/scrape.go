package prometheus

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/outputs"
)

type Gauge struct {
	Name  string
	Value int64
}

func Scrape(w http.ResponseWriter, r *http.Request, store outputs.SnapshotStore, c *config.Config, selfMetrics func() []Gauge) (result error) {
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	aid, e := store.StartScrape(r.Context(), peer)
	if e != nil {
		http.Error(w, "storage unavailable", 503)
		return e
	}
	var status = 503
	var written int
	reason := "snapshot_failed"
	defer func() {
		err := store.FinishScrape(aid, status, written, reason)
		result = errors.Join(result, err)
	}()
	size, e := store.Size()
	if e != nil {
		http.Error(w, "storage unavailable", 503)
		return e
	}
	var values, stamps strings.Builder
	var labels scrapeLabelEncoder
	values.WriteString("# HELP cloud_metric_value Latest cloud metric in the labeled unit.\n# TYPE cloud_metric_value gauge\n")
	stamps.WriteString("# HELP cloud_metric_sample_timestamp_seconds Original UTC sample time.\n# TYPE cloud_metric_sample_timestamp_seconds gauge\n")
	stats, e := store.Snapshot(r.Context(), aid, c, func(p metric.StoredPoint) error {
		fields, e := labels.fields(p.Labels, p.Dimensions)
		if e != nil {
			return e
		}
		values.WriteString("cloud_metric_value")
		values.WriteString(fields)
		values.WriteByte(' ')
		values.WriteString(strconv.FormatFloat(p.Value, 'g', -1, 64))
		values.WriteByte('\n')
		stamps.WriteString("cloud_metric_sample_timestamp_seconds")
		stamps.WriteString(fields)
		stamps.WriteByte(' ')
		stamps.WriteString(strconv.FormatFloat(float64(p.TS)/1000, 'f', 3, 64))
		stamps.WriteByte('\n')
		return nil
	})
	if e != nil {
		http.Error(w, "snapshot unavailable", 503)
		return e
	}
	gauges := append(selfMetrics(),
		Gauge{"pending_samples", stats.Queued}, Gauge{"blocked_batches", stats.Blocked}, Gauge{"unconverted_pages", stats.Staged},
		Gauge{"storage_bytes", size}, Gauge{"storage_limit_bytes", int64(c.Storage.MaxMiB) << 20})
	for _, v := range gauges {
		fmt.Fprintf(&stamps, "cloud_exporter_%s %d\n", v.Name, v.Value)
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("X-Snapshot-Id", strconv.FormatInt(aid, 10))
	w.Header().Set("Content-Length", strconv.Itoa(values.Len()+stamps.Len()))
	status = http.StatusOK
	reason = "served"
	if r.Method == http.MethodHead {
		reason = "head"
		return nil
	}
	var writeErr error
	written, writeErr = io.WriteString(w, values.String())
	if writeErr == nil {
		var n int
		n, writeErr = io.WriteString(w, stamps.String())
		written += n
	}
	if writeErr != nil {
		reason = "write_failed"
	}
	return writeErr
}
