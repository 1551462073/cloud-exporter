package baidu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers"
)

type metricNode struct {
	Catalogs []metricNode
	Metrics  []struct {
		Name, PeriodUnit, Unit                string
		Period                                float64
		ResourceIdentifiers, MetricDimensions []string
	}
}

func collectNodes(nodes []metricNode, base metric.Target, regions, metrics []string) (out []metric.Target, err error) {
	var failures []error
	for _, node := range nodes {
		for _, m := range node.Metrics {
			if len(metrics) > 0 && !slices.Contains(metrics, m.Name) {
				continue
			}
			scale, ok := map[string]float64{"ms": 0.001, "s": 1, "m": 60, "min": 60, "h": 3600, "d": 86400}[m.PeriodUnit]
			seconds := math.Ceil(m.Period * scale)
			if !ok || m.Name == "" || seconds <= 0 || seconds > float64(math.MaxInt64/int64(time.Second)) {
				failures = append(failures, fmt.Errorf("invalid metadata for %s/%s/%s", base.Scope, base.Kind, m.Name))
				continue
			}
			t := base
			t.Name = m.Name
			t.Unit = m.Unit
			t.Period = int(seconds)
			t.Identifiers = m.ResourceIdentifiers
			t.Dimensions = m.MetricDimensions
			for _, r := range regions {
				if !regionName.MatchString(r) {
					return nil, errors.New("invalid catalog region")
				}
				t.Region = r
				out = append(out, t)
			}
		}
		children, e := collectNodes(node.Catalogs, base, regions, metrics)
		if e != nil {
			failures = append(failures, e)
		}
		out = append(out, children...)
	}
	return out, errors.Join(failures...)
}

func (b *BCM) Discover(ctx context.Context, a config.Account, yield func(metric.Target) error) error {
	if c := b.catalogs[a.ID]; c.until.After(time.Now()) {
		for _, t := range c.targets {
			if e := yield(t); e != nil {
				return e
			}
		}
		return nil
	}
	return b.discover(ctx, a, "", yield)
}

func (b *BCM) DiscoverProduct(ctx context.Context, a config.Account, scope string, yield func(metric.Target) error) error {
	if _, ok := Catalog.Products[scope]; !ok {
		return fmt.Errorf("unknown BCM product %q", scope)
	}
	return b.discover(ctx, a, scope, yield)
}

func (b *BCM) discover(ctx context.Context, a config.Account, only string, yield func(metric.Target) error) error {
	_, blob, e := b.call(ctx, a, "bj", "DescribeResourceCatalogs", struct{}{}, nil)
	if e != nil {
		return e
	}
	var p struct {
		Catalogs []struct {
			Scope     string
			Regions   []string
			Resources []struct{ ResourceType string }
		}
	}
	if json.Unmarshal(blob, &p) != nil || p.Catalogs == nil {
		return errors.New("invalid resource catalog")
	}
	var results []metric.Target
	seen := map[string]bool{}
	found := map[string]bool{}
	var failures []error
	for _, product := range p.Catalogs {
		if only != "" && product.Scope != only {
			continue
		}
		if _, ok := Catalog.Products[product.Scope]; !ok {
			continue
		}
		found[product.Scope] = true
		if len(product.Resources) == 0 {
			t := metric.Target{Provider: a.Provider, Account: a.ID, Scope: product.Scope}
			if e = b.store.Mark(t, 0, "empty_resource_catalog", 0); e != nil {
				return e
			}
		}
		rule := a.Product(product.Scope)
		stats := a.Statistics
		if len(rule.Statistics) > 0 {
			stats = rule.Statistics
		}
		regions := product.Regions
		if len(regions) == 0 {
			regions = a.Regions
			if len(rule.Regions) > 0 {
				regions = rule.Regions
			}
		}
		for _, res := range product.Resources {
			base := metric.Target{Provider: a.Provider, Account: a.ID, Scope: product.Scope, Kind: res.ResourceType, Stats: stats}
			if rule.Disabled || len(a.Scopes) > 0 && !slices.Contains(a.Scopes, product.Scope) {
				if e = b.store.Mark(base, 0, "filtered", 0); e != nil {
					return e
				}
				continue
			}
			_, body, err := b.call(ctx, a, "bj", "DescribeMetricCatalogs", map[string]string{"scope": base.Scope, "resourceType": base.Kind}, nil)
			var list struct{ Catalogs []metricNode }
			if err == nil {
				err = json.Unmarshal(body, &list)
				if err == nil && list.Catalogs == nil {
					err = errors.New("missing metric catalog")
				}
			}
			var targets []metric.Target
			if err == nil {
				targets, err = collectNodes(list.Catalogs, base, regions, rule.Metrics)
			}
			state := "catalog"
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				failures = append(failures, fmt.Errorf("%s/%s: %w", base.Scope, base.Kind, err))
				state = providers.FailureState(err)
			} else if len(targets) == 0 {
				state = "empty_metric_catalog"
			}
			if err = b.store.Mark(base, 0, state, len(targets)); err != nil {
				return err
			}
			for _, t := range targets {
				k := t.Key()
				if !seen[k] {
					seen[k] = true
					results = append(results, t)
					if err = yield(t); err != nil {
						return err
					}
				}
			}
		}
	}
	expected := slices.Clone(a.Scopes)
	for _, rule := range a.Products {
		if !rule.Disabled && !slices.Contains(expected, rule.Scope) {
			expected = append(expected, rule.Scope)
		}
	}
	if only != "" {
		expected = []string{only}
	}
	for _, scope := range expected {
		if _, supported := Catalog.Products[scope]; !supported || a.Product(scope).Disabled {
			continue
		}
		if !found[scope] {
			if e = b.store.Mark(metric.Target{Provider: a.Provider, Account: a.ID, Scope: scope}, 0, "missing_scope", 0); e != nil {
				return e
			}
			failures = append(failures, fmt.Errorf("configured scope %s missing from catalog", scope))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	if only == "" {
		b.catalogs[a.ID] = catalogCache{time.Now().Add(config.Seconds(b.cfg.Collection.Discovery)), results}
	}
	return nil
}
