package sqlstore

import (
	"context"
	"fmt"

	"github.com/1551462073/cloud-exporter/internal/metric"
)

// ProductCoverage summarizes the last check of each retained target or catalog
// entry. It is read on demand, independently of collection and scrape traffic.
func (s *Store) ProductCoverage(ctx context.Context, provider, account string) ([]metric.CoverageGroup, error) {
	field := "json_extract(CAST(catalog AS TEXT), '$.%s')"
	switch s.DB.driver {
	case "mysql":
		field = "json_unquote(json_extract(convert(catalog USING utf8mb4), '$.%s'))"
	case "postgres":
		field = "(convert_from(catalog, 'UTF8')::json ->> '%s')"
	}
	column := func(name string) string { return fmt.Sprintf(field, name) }
	query := fmt.Sprintf(`SELECT %s, state, COUNT(*), SUM(CASE WHEN %s <> '' THEN 1 ELSE 0 END), MAX(checked)
		FROM coverage WHERE %s=? AND %s=? GROUP BY 1,2 ORDER BY 1,2`,
		column("Scope"), column("Name"), column("Provider"), column("Account"))
	rows, err := s.DB.QueryContext(ctx, query, provider, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []metric.CoverageGroup{}
	for rows.Next() {
		var g metric.CoverageGroup
		if err := rows.Scan(&g.Scope, &g.State, &g.Entries, &g.Targets, &g.Checked); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, rows.Err()
}
