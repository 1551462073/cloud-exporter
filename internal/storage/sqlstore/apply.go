package sqlstore

import (
	"context"
	"database/sql"
	"errors"

	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

type seriesKey struct{ labels, dimensions string }
type sampleKey struct{ series, timestamp int64 }
type pointRow struct {
	key   sampleKey
	value float64
}

// nil and empty label sets have distinct canonical JSON keys in existing databases.
func sameFields(a, b map[string]string) bool { return (a == nil) == (b == nil) && maps.Equal(a, b) }

func resolveSeries(ctx context.Context, tx *transaction, ids map[seriesKey]int64, p metric.Sample) (int64, error) {
	key := seriesKey{string(codec.JSON(p.Labels)), string(codec.JSON(p.Dimensions))}
	if series, ok := ids[key]; ok {
		return series, nil
	}
	if tx.driver != "sqlite" {
		fingerprint := codec.Digest([]byte(key.labels + "\x00" + key.dimensions))
		var series int64
		err := tx.QueryRowContext(ctx, "SELECT id FROM series WHERE fingerprint=? AND labels=? AND dimensions=?", fingerprint, key.labels, key.dimensions).Scan(&series)
		if errors.Is(err, sql.ErrNoRows) {
			series, err = tx.insertID(ctx, "INSERT INTO series(labels,dimensions,period,fingerprint) VALUES(?,?,?,?)", key.labels, key.dimensions, p.Period, fingerprint)
		}
		if err == nil {
			ids[key] = series
		}
		return series, err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO series(labels,dimensions,period) VALUES(?,?,?) ON CONFLICT(labels,dimensions) DO NOTHING", key.labels, key.dimensions, p.Period)
	if err != nil {
		return 0, err
	}
	var series int64
	if err = tx.QueryRowContext(ctx, "SELECT id FROM series WHERE labels=? AND dimensions=?", key.labels, key.dimensions).Scan(&series); err != nil {
		return 0, err
	}
	ids[key] = series
	return series, nil
}

// Keep the source of a revision immutable. A newer observation of the same
// value only advances its watermark and never creates a new delivery.
func insertPoints(ctx context.Context, tx *transaction, rows []pointRow, requestID, now int64) error {
	if len(rows) == 0 {
		return nil
	}
	if tx.driver != "sqlite" {
		return insertServerPoints(ctx, tx, rows, requestID, now)
	}
	var stmt strings.Builder
	stmt.WriteString("WITH incoming(ord,series,ts,value) AS (VALUES ")
	args := make([]any, 0, len(rows)*3+4)
	for i, row := range rows {
		if i > 0 {
			stmt.WriteByte(',')
		}
		stmt.WriteString("(" + strconv.Itoa(i) + ",?,?,?)")
		args = append(args, row.key.series, row.key.timestamp, row.value)
	}
	withRows := stmt.String() + ") "
	const latest = ` FROM incoming i LEFT JOIN samples old ON old.id=(
		SELECT id FROM samples WHERE series=i.series AND ts=i.ts ORDER BY id DESC LIMIT 1) `
	inserted, err := tx.ExecContext(ctx, withRows+"INSERT INTO samples(series,ts,value,origin,converted) SELECT i.series,i.ts,i.value,?,?"+latest+
		"WHERE old.id IS NULL OR (old.value IS NOT i.value AND old.origin<? AND (old.last_observed IS NULL OR old.last_observed<=?)) ORDER BY i.ord",
		append(args, requestID, now, requestID, requestID)...)
	if err != nil {
		return err
	}
	n, err := inserted.RowsAffected()
	if err != nil || n == int64(len(rows)) {
		return err
	}
	_, err = tx.ExecContext(ctx, withRows+"UPDATE samples SET last_observed=? WHERE id IN (SELECT old.id"+latest+
		"WHERE old.value=i.value AND coalesce(old.last_observed,old.origin)<?)", append(args, requestID, requestID)...)
	return err
}

func (s *Store) apply(ctx context.Context, id int64, samples []metric.Sample, routes []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state string
	if err = tx.QueryRowContext(ctx, "SELECT state FROM stage WHERE request_id=?", id).Scan(&state); err != nil || state == "done" {
		return err
	}
	// Replaying a page must not enqueue already delivered samples a second time.
	var previousID int64
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM samples WHERE origin=?", id).Scan(&previousID); err != nil {
		return err
	}
	const batchSize = 128
	seriesIDs := make(map[seriesKey]int64)
	rows := make([]pointRow, 0, min(batchSize, len(samples)))
	seen := make(map[sampleKey]bool)
	now := time.Now().Unix()
	var series int64
	for i, p := range samples {
		if i == 0 || !sameFields(p.Labels, samples[i-1].Labels) || !sameFields(p.Dimensions, samples[i-1].Dimensions) {
			series, err = resolveSeries(ctx, tx, seriesIDs, p)
			if err != nil {
				return err
			}
		}
		sk := sampleKey{series, p.Timestamp}
		// A repeated timestamp must see the earlier decision within this page.
		if len(rows) == batchSize || seen[sk] {
			if err = insertPoints(ctx, tx, rows, id, now); err != nil {
				return err
			}
			rows = rows[:0]
			clear(seen)
		}
		rows = append(rows, pointRow{sk, p.Value})
		seen[sk] = true
	}
	if err = insertPoints(ctx, tx, rows, id, now); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE series SET latest=(SELECT id FROM samples WHERE series=series.id ORDER BY ts DESC,id DESC LIMIT 1)
 WHERE id IN (SELECT series FROM samples WHERE origin=? AND id>?)`, id, previousID)
	if err != nil {
		return err
	}
	for _, route := range routes {
		_, err = tx.ExecContext(ctx, "INSERT INTO queue(route,sample) SELECT ?,id FROM samples WHERE origin=? AND id>?", route, id, previousID)
		if err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE stage SET state='done',changed=? WHERE request_id=?", now, id); err != nil {
		return err
	}
	return tx.Commit()
}
