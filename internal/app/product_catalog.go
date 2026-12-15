package app

import (
	"fmt"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/providers"
)

func (g *generation) providerCatalogs() map[string]providers.Catalog {
	catalogs := make(map[string]providers.Catalog, len(sourceFactories))
	for id, factory := range sourceFactories {
		catalog := factory.catalog
		if src, ok := g.sources[id].(providers.HistorySource); ok {
			catalog.HistoryRetentionDays = src.HistoryLimits().RetentionDays
		}
		catalogs[id] = catalog
	}
	return catalogs
}

func validateCatalogSelection(a *config.Account) error {
	f, ok := sourceFactories[a.Provider]
	if !ok {
		return fmt.Errorf("账号 %s 的云厂商 %q 未接入", a.ID, a.Provider)
	}
	check := func(scope string) error {
		if _, ok := f.catalog.Products[scope]; !ok {
			return fmt.Errorf("账号 %s 的产品 %q 不在%s的支持目录内", a.ID, scope, f.catalog.Name)
		}
		return nil
	}
	for _, scope := range a.Scopes {
		if err := check(scope); err != nil {
			return err
		}
	}
	for _, rule := range a.Products {
		if err := check(rule.Scope); err != nil {
			return err
		}
	}
	return nil
}

// Callers validate the bootstrap file independently. Old console selections
// remain visible for repair without widening the account's collection scope.
func resolveSavedSettings(raw []byte, file string, o config.Overrides) (*config.Config, error) {
	v := validators
	if o.Accounts != nil {
		v.Account = validateSource
	}
	return config.Resolve(raw, file, v, o)
}
