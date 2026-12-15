package sqlstore

import (
	"database/sql"
	"errors"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

func (s *Store) Cursor(t metric.Target) (int64, error) {
	var v int64
	col := "cursor_ts"
	if s.DB.driver == "sqlite" {
		col = "cursor"
	}
	e := s.DB.QueryRow("SELECT "+col+" FROM coverage WHERE target=?", t.Key()).Scan(&v)
	if errors.Is(e, sql.ErrNoRows) {
		e = nil
	}
	return v, e
}

func (s *Store) Mark(t metric.Target, cursor int64, state string, n int) error {
	q := `INSERT INTO coverage(target,catalog,cursor,state,checked,observations) VALUES(?,?,?,?,?,?)
 ON CONFLICT(target) DO UPDATE SET cursor=max(cursor,excluded.cursor),state=excluded.state,checked=excluded.checked,observations=excluded.observations,
 resume_from=CASE WHEN excluded.cursor>0 THEN NULL ELSE coverage.resume_from END`
	if s.DB.driver == "postgres" {
		q = `INSERT INTO coverage(target,catalog,cursor_ts,state,checked,observations) VALUES(?,?,?,?,?,?)
 ON CONFLICT(target) DO UPDATE SET cursor_ts=greatest(coverage.cursor_ts,excluded.cursor_ts),state=excluded.state,checked=excluded.checked,observations=excluded.observations,
 resume_from=CASE WHEN excluded.cursor_ts>0 THEN NULL ELSE coverage.resume_from END`
	} else if s.DB.driver == "mysql" {
		q = `INSERT INTO coverage(target,catalog,cursor_ts,state,checked,observations) VALUES(?,?,?,?,?,?)
 ON DUPLICATE KEY UPDATE cursor_ts=greatest(cursor_ts,VALUES(cursor_ts)),state=VALUES(state),checked=VALUES(checked),observations=VALUES(observations),resume_from=CASE WHEN VALUES(cursor_ts)>0 THEN NULL ELSE resume_from END`
	}
	_, e := s.DB.Exec(q, t.Key(), codec.JSON(t), cursor, state, time.Now().Unix(), n)
	return e
}

// Keep the beginning of even the first incomplete window across outages.
func (s *Store) BeginWindow(t metric.Target, start int64) (int64, error) {
	var saved int64
	if s.DB.driver == "mysql" {
		tx, err := s.DB.Begin()
		if err != nil {
			return 0, err
		}
		defer tx.Rollback()
		key := t.Key()
		_, err = tx.Exec(`INSERT INTO coverage(target,catalog,state,checked,resume_from) VALUES(?,?,'collecting',?,?)
 ON DUPLICATE KEY UPDATE resume_from=coalesce(resume_from,VALUES(resume_from))`, key, codec.JSON(t), time.Now().Unix(), start)
		if err != nil {
			return 0, err
		}
		if err = tx.QueryRow("SELECT resume_from FROM coverage WHERE target=?", key).Scan(&saved); err != nil {
			return 0, err
		}
		return saved, tx.Commit()
	}
	e := s.DB.QueryRow(`INSERT INTO coverage(target,catalog,state,checked,resume_from) VALUES(?,?,'collecting',?,?)
 ON CONFLICT(target) DO UPDATE SET resume_from=coalesce(coverage.resume_from,excluded.resume_from)
 RETURNING resume_from`, t.Key(), codec.JSON(t), time.Now().Unix(), start).Scan(&saved)
	return saved, e
}
