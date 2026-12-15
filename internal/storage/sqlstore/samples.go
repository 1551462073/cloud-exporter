package sqlstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

func (s *Store) ReplayPage(ctx context.Context, decode func(metric.DecodeMeta, []byte) ([]metric.Sample, error), id int64) (int, error) {
	var encoding string
	var blob, meta []byte
	readStart := time.Now()
	if e := s.DB.QueryRowContext(ctx, "SELECT codec,response,meta FROM requests WHERE id=? AND response IS NOT NULL AND meta IS NOT NULL AND status='ok'", id).Scan(&encoding, &blob, &meta); e != nil {
		return 0, e
	}
	var m metric.DecodeMeta
	if e := json.Unmarshal(meta, &m); e != nil {
		return 0, e
	}
	unpackStart := time.Now()
	b, e := codec.Unpack(encoding, blob)
	if e != nil {
		return 0, e
	}
	decodeStart := time.Now()
	points, e := decode(m, b)
	if e != nil {
		_, mark := s.DB.Exec("UPDATE stage SET state='failed',changed=? WHERE request_id=?", time.Now().Unix(), id)
		return 0, errors.Join(e, mark)
	}
	writeStart := time.Now()
	if e = s.apply(ctx, id, points, m.Routes); e != nil {
		return 0, e
	}
	s.lastPage.Store(&metric.PageTiming{
		RequestID: id, Samples: len(points),
		ReadNS:   unpackStart.Sub(readStart).Nanoseconds(),
		UnpackNS: decodeStart.Sub(unpackStart).Nanoseconds(),
		DecodeNS: writeStart.Sub(decodeStart).Nanoseconds(),
		WriteNS:  time.Since(writeStart).Nanoseconds(),
	})
	return len(points), nil
}

func (s *Store) ReplayID(ctx context.Context, id int64, decode func(metric.DecodeMeta, []byte) ([]metric.Sample, error)) (int, error) {
	q := `INSERT INTO stage(request_id,state,changed) SELECT id,'pending',? FROM requests
 WHERE id=? AND meta IS NOT NULL AND response IS NOT NULL AND status='ok'`
	if s.DB.driver == "mysql" {
		q += " ON DUPLICATE KEY UPDATE state='pending',changed=VALUES(changed)"
	} else {
		q += " ON CONFLICT(request_id) DO UPDATE SET state='pending',changed=excluded.changed"
	}
	_, e := s.DB.ExecContext(ctx, q, time.Now().Unix(), id)
	if e != nil {
		return 0, e
	}
	return s.ReplayPage(ctx, decode, id)
}
