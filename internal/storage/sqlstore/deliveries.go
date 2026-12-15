package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/outputs"
)

type sendBatch struct {
	ID      int64
	Payload []byte
	Tries   int
	AuditID int64
}

var errQueueAdvanced = errors.New("skipped revisions advanced the queue")

func (s *Store) nextBatch(d config.Destination, c config.StorageConfig, sender outputs.Sender, route string, history bool) (*sendBatch, error) {
	now := time.Now().Unix()
	tx, e := s.DB.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var b sendBatch
	var state string
	var due int64
	e = tx.QueryRow("SELECT id,payload,tries,state,due FROM batches WHERE route=? AND state!='acked' ORDER BY id LIMIT 1", route).Scan(&b.ID, &b.Payload, &b.Tries, &state, &due)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	var ids []int64
	if e == nil {
		if state == "blocked" || due > now {
			return nil, nil
		}
		rows, e := tx.Query("SELECT sample FROM queue WHERE batch=? ORDER BY sample", b.ID)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var id int64
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return nil, e
			}
			ids = append(ids, id)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
	} else {
		// A receiver can accept a missing old timestamp but cannot overwrite a
		// delivered value. Keep late revisions local, including on batch retries.
		revision := "0"
		watermarkExpr := "COALESCE(sent.ts,-1)"
		sentJoin := "LEFT JOIN sent ON sent.route=q.route AND sent.series=s.series"
		args := []any{route}
		if history {
			revision = "CASE WHEN EXISTS(SELECT 1 FROM samples v WHERE v.series=s.series AND v.ts=s.ts AND v.id<>s.id) THEN 1 ELSE 0 END"
			watermarkExpr = "COALESCE((SELECT max(ts) FROM sent WHERE series=s.series AND route IN (?,?)),-1)"
			sentJoin = ""
			args = []any{d.Key(), route, route}
		} else if d.SendLateHistory {
			// History may have been acknowledged ahead of the live queue.
			// Deliver still-missing live points, but keep overlapping revisions local.
			sentJoin += " LEFT JOIN sent hist ON hist.route=? AND hist.series=s.series"
			watermarkExpr = `CASE WHEN hist.ts>=s.ts AND EXISTS(SELECT 1 FROM samples v
				WHERE v.series=s.series AND v.ts=s.ts AND v.id<s.id)
				THEN s.ts ELSE COALESCE(sent.ts,-1) END`
			args = []any{d.HistoryRoute(), route}
		}
		rows, e := tx.Query(`SELECT s.id,s.series,s.ts,t.labels,t.dimensions,s.value,`+watermarkExpr+","+revision+`
   FROM queue q JOIN samples s ON s.id=q.sample JOIN series t ON t.id=s.series
   `+sentJoin+` WHERE q.route=? AND q.batch IS NULL ORDER BY s.series,s.ts,s.id DESC LIMIT 500`, args...)
		if e != nil {
			return nil, e
		}
		var ps []metric.StoredPoint
		var skipped []int64
		for rows.Next() {
			var p metric.StoredPoint
			var watermark int64
			var revised int
			if e = rows.Scan(&p.ID, &p.Series, &p.TS, &p.Labels, &p.Dimensions, &p.Value, &watermark, &revised); e != nil {
				rows.Close()
				return nil, e
			}
			lateGap := history && p.TS < watermark && revised == 0
			if (p.TS <= watermark && !lateGap) || (len(ps) > 0 && ps[len(ps)-1].Series == p.Series && ps[len(ps)-1].TS == p.TS) {
				skipped = append(skipped, p.ID)
				continue
			}
			ps = append(ps, p)
			ids = append(ids, p.ID)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
		if len(skipped) > 0 {
			aid, e := audit(tx, "late_or_superseded", d.ID, nil, skipped, c)
			if e != nil {
				return nil, e
			}
			if _, e = tx.Exec("UPDATE deliveries SET finished=?,reason='retained_locally' WHERE id=?", now, aid); e != nil {
				return nil, e
			}
			for _, id := range skipped {
				if _, e = tx.Exec("DELETE FROM queue WHERE route=? AND sample=?", route, id); e != nil {
					return nil, e
				}
			}
		}
		if len(ps) == 0 {
			if e = tx.Commit(); e != nil {
				return nil, e
			}
			if len(skipped) > 0 {
				return nil, errQueueAdvanced
			}
			return nil, nil
		}
		b.Payload, e = sender.Encode(ps)
		if e != nil {
			return nil, e
		}
		b.ID, e = tx.insertID(context.Background(), "INSERT INTO batches(route,created,state,payload,digest) VALUES(?,?,'pending',?,?)", route, now, b.Payload, codec.Digest(b.Payload))
		if e != nil {
			return nil, e
		}
		for _, id := range ids {
			if _, e = tx.Exec("UPDATE queue SET batch=? WHERE route=? AND sample=?", b.ID, route, id); e != nil {
				return nil, e
			}
		}
	}
	b.AuditID, e = audit(tx, "push", d.ID, b.ID, ids, c)
	if e != nil {
		return nil, e
	}
	if _, e = tx.Exec("UPDATE batches SET tries=tries+1 WHERE id=?", b.ID); e != nil {
		return nil, e
	}
	return &b, tx.Commit()
}

func (s *Store) SendBatch(ctx context.Context, d config.Destination, c config.StorageConfig, sender outputs.Sender) (bool, error) {
	more, err := s.sendBatch(ctx, d, c, sender, d.Key(), false)
	if !d.SendLateHistory || ctx.Err() != nil {
		return more, err
	}
	historyMore, historyErr := s.sendBatch(ctx, d, c, sender, d.HistoryRoute(), true)
	return more || historyMore, errors.Join(err, historyErr)
}

func (s *Store) sendBatch(ctx context.Context, d config.Destination, c config.StorageConfig, sender outputs.Sender, route string, history bool) (bool, error) {
	b, e := s.nextBatch(d, c, sender, route, history)
	if errors.Is(e, errQueueAdvanced) {
		return true, nil
	}
	if e != nil || b == nil {
		return false, e
	}
	status, sendErr := sender.Send(ctx, d, b.Payload)
	tx, e := s.DB.Begin()
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	state := "acked"
	reason := "acknowledged"
	due := now
	if sendErr != nil {
		state = "pending"
		reason = "retry"
		due += int64(1) << min(b.Tries, 8)
		if status >= 300 && status < 500 && status != 429 {
			state = "blocked"
			reason = "rejected"
		}
	} else {
		query := `INSERT INTO sent(route,series,ts)
   SELECT q.route,s.series,max(s.ts) FROM queue q JOIN samples s ON s.id=q.sample WHERE q.batch=? GROUP BY q.route,s.series`
		switch tx.driver {
		case "sqlite":
			query += " ON CONFLICT(route,series) DO UPDATE SET ts=max(ts,excluded.ts)"
		case "postgres":
			query += " ON CONFLICT(route,series) DO UPDATE SET ts=greatest(sent.ts,excluded.ts)"
		case "mysql":
			query += " ON DUPLICATE KEY UPDATE ts=greatest(sent.ts,VALUES(ts))"
		}
		_, e = tx.Exec(query, b.ID)
		if e != nil {
			return false, e
		}
		if _, e = tx.Exec("DELETE FROM queue WHERE batch=?", b.ID); e != nil {
			return false, e
		}
	}
	_, e = tx.Exec("UPDATE batches SET state=?,due=? WHERE id=?", state, due, b.ID)
	if e != nil {
		return false, e
	}
	_, e = tx.Exec("UPDATE deliveries SET finished=?,status=?,bytes=?,reason=? WHERE id=?", now, status, len(b.Payload), reason, b.AuditID)
	if e != nil {
		return false, e
	}
	if e = tx.Commit(); e != nil {
		return false, e
	}
	return sendErr == nil, sendErr
}

func (s *Store) RetryBatch(id int64) error {
	r, e := s.DB.Exec("UPDATE batches SET state='pending',due=0 WHERE id=? AND state='blocked'", id)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e == nil && n != 1 {
		return errors.New("no blocked batch with this id")
	}
	return e
}
