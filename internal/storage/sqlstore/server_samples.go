package sqlstore

import (
	"context"
	"strings"
)

// Read the latest versions for the distinct keys in this chunk, then append
// only new values. The single writer lock covers this entire transaction.
func insertServerPoints(ctx context.Context, tx *transaction, points []pointRow, requestID, now int64) error {
	args := make([]any, 0, len(points)*2)
	for _, p := range points {
		args = append(args, p.key.series, p.key.timestamp)
	}
	q := "SELECT s.series,s.ts,s.value,s.origin,s.id,coalesce(s.last_observed,s.origin) FROM samples s WHERE (s.series,s.ts) IN (" +
		strings.TrimSuffix(strings.Repeat("(?,?),", len(points)), ",") +
		") AND s.id=(SELECT max(old.id) FROM samples old WHERE old.series=s.series AND old.ts=s.ts)"
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	type prior struct {
		value                float64
		origin, id, observed int64
	}
	previous := map[sampleKey]prior{}
	for rows.Next() {
		var k sampleKey
		var v prior
		if err = rows.Scan(&k.series, &k.timestamp, &v.value, &v.origin, &v.id, &v.observed); err != nil {
			rows.Close()
			return err
		}
		previous[k] = v
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	args = args[:0]
	confirmed := []any{requestID}
	for _, p := range points {
		if old, ok := previous[p.key]; ok {
			if p.value == old.value && requestID > old.observed {
				confirmed = append(confirmed, old.id)
			}
			if p.value == old.value || requestID <= old.origin || requestID < old.observed {
				continue
			}
		}
		args = append(args, p.key.series, p.key.timestamp, p.value, requestID, now)
	}
	if len(confirmed) > 1 {
		keys := strings.TrimSuffix(strings.Repeat("?,", len(confirmed)-1), ",")
		if _, err := tx.ExecContext(ctx, "UPDATE samples SET last_observed=? WHERE id IN ("+keys+")", confirmed...); err != nil {
			return err
		}
	}
	if len(args) == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO samples(series,ts,value,origin,converted) VALUES "+strings.TrimSuffix(strings.Repeat("(?,?,?,?,?),", len(args)/5), ","), args...)
	return err
}
