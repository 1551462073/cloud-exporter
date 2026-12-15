package sqlstore

import (
	"context"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

func (s *Store) StartRequest(a config.Account, region, action, route string, retry int, request []byte, min int) (int64, error) {
	encoding, b, e := codec.Pack(request, min)
	if e != nil {
		return 0, e
	}
	return s.DB.insertID(context.Background(), "INSERT INTO requests(started,provider,account,region,action,route,retry,qcodec,request) VALUES(?,?,?,?,?,?,?,?,?)", time.Now().Unix(), a.Provider, a.ID, region, action, route, retry, encoding, b)
}

func (s *Store) FinishRequest(id int64, status string, httpStatus int, code, requestID string, elapsed time.Duration, body []byte, m *metric.DecodeMeta, min int) error {
	encoding, b, e := codec.Pack(body, min)
	if e != nil {
		return e
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var meta []byte
	if m != nil {
		meta = codec.JSON(m)
	}
	_, e = tx.Exec("UPDATE requests SET status=?,http=?,code=?,request_id=?,latency_ms=?,codec=?,response=?,raw_bytes=?,meta=? WHERE id=?", status, httpStatus, code, requestID, elapsed.Milliseconds(), encoding, b, len(body), meta, id)
	if e == nil && m != nil && status == "ok" {
		_, e = tx.Exec("INSERT INTO stage VALUES(?,'pending',?)", id, time.Now().Unix())
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}
