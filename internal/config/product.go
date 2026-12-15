package config

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// ProductRule applies only to the named scope in its owning account.
// Empty selections and unset timings inherit the account or collector defaults.
type ProductRule struct {
	Scope                        string
	Disabled                     bool
	Regions, Statistics, Metrics []string
	Interval, Delay, Lookback    *int
}

func (a Account) Product(scope string) ProductRule {
	for _, rule := range a.Products {
		if rule.Scope == scope {
			return rule
		}
	}
	return ProductRule{Scope: scope}
}

func (r ProductRule) Collection(base CollectionConfig) CollectionConfig {
	if r.Interval != nil {
		base.Interval = *r.Interval
	}
	if r.Delay != nil {
		base.Delay = *r.Delay
	}
	if r.Lookback != nil {
		base.Lookback = *r.Lookback
	}
	return base
}

func (a Account) validateProducts(c *Config) error {
	seen := map[string]bool{}
	for _, r := range a.Products {
		if strings.TrimSpace(r.Scope) == "" || strings.TrimSpace(r.Scope) != r.Scope || seen[r.Scope] {
			return fmt.Errorf("账号 %s 的产品标识为空、重复或含首尾空格", a.ID)
		}
		seen[r.Scope] = true
		if !r.Disabled && len(a.Scopes) > 0 && !slices.Contains(a.Scopes, r.Scope) {
			return fmt.Errorf("产品 %s 不在账号 %s 的产品范围内", r.Scope, a.ID)
		}
		t := r.Collection(c.Collection)
		if t.Interval < 1 || t.Lookback < 1 || t.Delay < 0 || int64(t.Delay) >= Days(c.Storage.SampleDays) || int64(max(t.Interval, t.Lookback, t.Delay)) > int64((1<<63-1)/time.Second) {
			return fmt.Errorf("产品 %s 采集时间设置无效", r.Scope)
		}
		for _, name := range r.Metrics {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("产品 %s 包含空指标名", r.Scope)
			}
		}
	}
	return nil
}

// ProductCollection resolves timings without altering the target's durable identity.
func (c *Config) ProductCollection(account, scope string) CollectionConfig {
	for _, a := range c.Accounts {
		if a.ID == account {
			return a.Product(scope).Collection(c.Collection)
		}
	}
	return c.Collection
}
