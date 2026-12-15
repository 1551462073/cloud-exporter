package sqlstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/outputs"
)

func (s *Store) StartScrape(ctx context.Context, peer string) (int64, error) {
	return s.DB.insertID(ctx, "INSERT INTO deliveries(kind,peer,started) VALUES('scrape',?,?)", peer, time.Now().Unix())
}

func (s *Store) FinishScrape(id int64, status, written int, reason string) error {
	_, err := s.DB.Exec("UPDATE deliveries SET finished=?,status=?,bytes=?,reason=? WHERE id=?", time.Now().Unix(), status, written, reason, id)
	return err
}

func (s *Store) Snapshot(ctx context.Context, id int64, c *config.Config, visit func(metric.StoredPoint) error) (stats outputs.SnapshotStats, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return stats, err
	}
	defer tx.Rollback()
	maximum := "greatest"
	if tx.driver == "sqlite" {
		maximum = "max"
	}
	var delays map[[2]string]int
	maxDelay := c.Collection.Delay
	for _, ac := range c.Accounts {
		for _, r := range ac.Products {
			if r.Delay != nil {
				if delays == nil {
					delays = map[[2]string]int{}
				}
				delays[[2]string{ac.ID, r.Scope}] = *r.Delay
				maxDelay = max(maxDelay, *r.Delay)
			}
		}
	}
	now := time.Now().Unix()
	rows, err := tx.Query(`SELECT s.id,t.labels,t.dimensions,s.ts,s.value,t.period FROM series t JOIN samples s ON s.id=t.latest
 WHERE s.ts >= (? - `+maximum+`(?,2*t.period+?))*1000 ORDER BY s.id`, now, c.Collection.Stale, maxDelay)
	if err != nil {
		return stats, err
	}
	var ids []int64
	for rows.Next() {
		var p metric.StoredPoint
		var period int
		if err = rows.Scan(&p.ID, &p.Labels, &p.Dimensions, &p.TS, &p.Value, &period); err == nil && delays != nil {
			var labels map[string]string
			err = json.Unmarshal([]byte(p.Labels), &labels)
			delay, ok := delays[[2]string{labels["account"], labels["scope"]}]
			if !ok {
				delay = c.Collection.Delay
			}
			if err == nil && p.TS < (now-int64(max(c.Collection.Stale, 2*period+delay)))*1000 {
				continue
			}
		}
		if err == nil {
			err = visit(p)
		}
		if err != nil {
			rows.Close()
			return stats, err
		}
		ids = append(ids, p.ID)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return stats, err
	}
	key, err := manifest(tx, ids, c.Storage)
	if err != nil {
		return stats, err
	}
	if _, err = tx.Exec("UPDATE deliveries SET manifest=?,count=? WHERE id=?", key, len(ids), id); err != nil {
		return stats, err
	}
	err = tx.QueryRow(`SELECT (SELECT count(*) FROM queue),(SELECT count(*) FROM batches WHERE state='blocked'),(SELECT count(*) FROM stage WHERE state!='done')`).Scan(&stats.Queued, &stats.Blocked, &stats.Staged)
	if err != nil {
		return stats, err
	}
	return stats, tx.Commit()
}
