package prometheus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
)

type RemoteWrite struct{ Client *http.Client }

func (w RemoteWrite) Send(ctx context.Context, d config.Destination, blob []byte) (int, error) {
	token, e := d.Token()
	if e != nil {
		return 0, e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(blob))
	if e != nil {
		return 0, e
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Content-Encoding", "snappy")
	req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	req.Header.Set("User-Agent", "cloud-exporter/1")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r, e := w.Client.Do(req)
	if e != nil {
		return 0, errors.New("remote write transport error")
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 64<<10))
	if r.StatusCode/100 != 2 {
		return r.StatusCode, fmt.Errorf("remote write HTTP %d", r.StatusCode)
	}
	return r.StatusCode, nil
}

func (RemoteWrite) Encode(ps []metric.StoredPoint) ([]byte, error) {
	var wr prompb.WriteRequest
	var series int64
	for _, p := range ps {
		if p.Series != series {
			labels, e := promLabels(p.Labels, p.Dimensions)
			if e != nil {
				return nil, e
			}
			ls := []prompb.Label{{Name: "__name__", Value: "cloud_metric_value"}}
			for k, v := range labels {
				ls = append(ls, prompb.Label{Name: k, Value: v})
			}
			sort.Slice(ls, func(i, j int) bool { return ls[i].Name < ls[j].Name })
			wr.Timeseries = append(wr.Timeseries, prompb.TimeSeries{Labels: ls})
			series = p.Series
		}
		last := &wr.Timeseries[len(wr.Timeseries)-1]
		last.Samples = append(last.Samples, prompb.Sample{Timestamp: p.TS, Value: p.Value})
	}
	raw, e := wr.Marshal()
	if e != nil {
		return nil, e
	}
	return snappy.Encode(nil, raw), nil
}
