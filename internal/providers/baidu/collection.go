package baidu

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers"
)

type query struct {
	Scope        string          `json:"scope"`
	ResourceType string          `json:"resourceType"`
	Region       string          `json:"region"`
	Metric       string          `json:"metricName"`
	Start        string          `json:"beginDatetime"`
	End          string          `json:"endDatetime"`
	Filters      []metric.Filter `json:"filters"`
}

type curveDimensions struct {
	Dimensions []dimension
}

type dimension struct{ Key, Value string }

const pageSize = 100

// One pagination sequence belongs to a single set of resource filters.
type dataPages struct {
	meta  metric.DecodeMeta
	seen  map[string]bool
	count int
}

func (p *dataPages) validate(body []byte) error {
	var page struct{ Timeseries []curveDimensions }
	if json.Unmarshal(body, &page) != nil || page.Timeseries == nil {
		return errors.New("missing timeseries")
	}
	p.count = len(page.Timeseries)
	if p.count > pageSize {
		return errors.New("BCM result exceeds requested page size")
	}
	if p.count < pageSize {
		return nil
	}
	fingerprints := make([]string, 0, p.count)
	for _, curve := range page.Timeseries {
		slices.SortFunc(curve.Dimensions, func(a, b dimension) int {
			return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.Value, b.Value))
		})
		fingerprints = append(fingerprints, string(codec.JSON(curve.Dimensions)))
	}
	sort.Strings(fingerprints)
	sig := codec.Digest(codec.JSON(fingerprints))
	if p.seen[sig] {
		return errors.New("repeated BCM result page")
	}
	p.seen[sig] = true
	return nil
}

func (b *BCM) Fetch(ctx context.Context, t metric.Target, start, end int64, routes []string) (int, error) {
	return b.fetch(ctx, t, start, end, routes, nil)
}

func (*BCM) HistoryLimits() providers.HistoryLimits {
	return providers.HistoryLimits{RetentionDays: 40, MaxQueryDays: 31, MaxPoints: 1440}
}

func (b *BCM) FetchHistory(ctx context.Context, t metric.Target, window metric.TimeRange, routes []string) (int, error) {
	return b.fetch(ctx, t, window.Start, window.End, routes, &window)
}

func (b *BCM) fetch(ctx context.Context, t metric.Target, start, end int64, routes []string, history *metric.TimeRange) (int, error) {
	var a config.Account
	for _, account := range b.cfg.Accounts {
		if account.ID == t.Account {
			a = account
			break
		}
	}
	q := query{t.Scope, t.Kind, t.Region, t.Name, iso(start), iso(end), []metric.Filter{}}
	n := 0
	var walk func(query, int) error
	walk = func(q query, level int) error {
		if level < len(t.Identifiers) {
			key := t.Identifiers[level]
			_, body, e := b.call(ctx, a, t.Region, "DescribeDimensionValues", struct {
				query
				Key string `json:"dimensionKey"`
			}{q, key}, nil)
			if e != nil {
				return e
			}
			var resp struct{ Values []string }
			if json.Unmarshal(body, &resp) != nil || resp.Values == nil {
				return errors.New("missing dimension values")
			}
			sort.Strings(resp.Values)
			for _, v := range slices.Compact(resp.Values) {
				child := q
				child.Filters = append(slices.Clone(q.Filters), metric.Filter{Key: key, Op: "=", Value: v})
				if e = walk(child, level+1); e != nil {
					return e
				}
			}
			return nil
		}
		pages := dataPages{meta: metric.DecodeMeta{Target: t, Filters: q.Filters, Routes: routes, History: history}, seen: make(map[string]bool)}
		for offset := 0; ; offset += pageSize {
			payload := struct {
				query
				Limit  int      `json:"limit"`
				Offset int      `json:"offset"`
				Period int      `json:"periodSeconds"`
				Stats  []string `json:"aggregationOverTime"`
			}{q, pageSize, offset, t.Period, t.Stats}
			id, _, e := b.call(ctx, a, t.Region, "DescribeMetricData", payload, &pages)
			if e != nil {
				return e
			}
			count, e := b.store.ReplayPage(ctx, b.Decode, id)
			if e != nil {
				return e
			}
			n += count
			if pages.count < pageSize {
				return nil
			}
		}
	}
	e := walk(q, 0)
	return n, e
}

func iso(sec int64) string { return time.Unix(sec, 0).UTC().Format(time.RFC3339) }
