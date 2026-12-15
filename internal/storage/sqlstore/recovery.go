package sqlstore

import (
	"context"

	"github.com/1551462073/cloud-exporter/internal/metric"
)

func (s *Store) Recover(ctx context.Context, decode func(metric.DecodeMeta, []byte) ([]metric.Sample, error)) error {
	rows, e := s.DB.QueryContext(ctx, "SELECT request_id FROM stage WHERE state='pending' ORDER BY request_id")
	if e != nil {
		return e
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	var first error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, e = s.ReplayPage(ctx, decode, id); e != nil && first == nil {
			first = e
		}
	}
	return first
}
