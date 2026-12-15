package baidu

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/1551462073/cloud-exporter/internal/metric"
)

func (b *BCM) Decode(m metric.DecodeMeta, raw []byte) ([]metric.Sample, error) {
	var p struct {
		Timeseries []struct {
			curveDimensions
			MetricName string
			DataPoints []map[string]json.RawMessage
		}
	}
	if e := json.Unmarshal(raw, &p); e != nil || p.Timeseries == nil {
		return nil, errors.New("invalid time series response")
	}
	labels := make([]map[string]string, len(m.Target.Stats))
	for i, stat := range m.Target.Stats {
		labels[i] = m.Target.Labels(stat)
	}
	count := 0
	for _, curve := range p.Timeseries {
		count += len(curve.DataPoints)
	}
	out := make([]metric.Sample, 0, count)
	for _, r := range p.Timeseries {
		if r.MetricName != m.Target.Name {
			return nil, errors.New("response metric differs from requested metric")
		}
		dims := map[string]string{}
		present := map[string]bool{}
		for _, d := range r.Dimensions {
			if _, dup := dims[d.Key]; dup {
				return nil, errors.New("duplicate dimension")
			}
			dims[d.Key] = d.Value
			present[strings.ToLower(d.Key)] = true
		}
		for _, f := range m.Filters {
			if !present[strings.ToLower(f.Key)] {
				dims[f.Key] = f.Value
			}
		}
		for _, fields := range r.DataPoints {
			ts, e := strconv.ParseInt(string(fields["timestamp"]), 10, 64)
			if e != nil || ts <= 0 {
				return nil, errors.New("invalid BCM timestamp")
			}
			if w := m.History; w != nil && (ts/1000 < w.Start || ts/1000 >= w.End) {
				continue
			}
			for i, stat := range m.Target.Stats {
				v := fields[stat]
				if len(v) == 0 || string(v) == "null" {
					continue
				}
				val, e := strconv.ParseFloat(string(v), 64)
				if e != nil {
					return nil, errors.New("invalid metric value")
				}
				out = append(out, metric.Sample{Labels: labels[i], Dimensions: dims, Timestamp: ts, Value: val, Period: m.Target.Period})
			}
		}
	}
	return out, nil
}
