package sqlstore

import (
	"os"

	"github.com/1551462073/cloud-exporter/internal/config"
)

// SQLite may reuse freed pages. Count only occupied pages plus the live WAL.
func (s *Store) Size() (int64, error) {
	var bytes int64
	switch s.DB.driver {
	case "postgres":
		err := s.DB.QueryRow("SELECT coalesce(sum(pg_total_relation_size(c.oid)),0) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND c.relkind='r'").Scan(&bytes)
		return bytes, err
	case "mysql":
		err := s.DB.QueryRow("SELECT coalesce(sum(data_length+index_length),0) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&bytes)
		return bytes, err
	}
	e := s.DB.QueryRow("SELECT (page_count-freelist_count)*page_size FROM pragma_page_count,pragma_freelist_count,pragma_page_size").Scan(&bytes)
	if e != nil {
		return 0, e
	}
	info, e := os.Stat(s.path + "-wal")
	if e == nil {
		bytes += info.Size()
	} else if !os.IsNotExist(e) {
		return 0, e
	}
	return bytes, nil
}

func (s *Store) Clean(cfg config.StorageConfig, now int64) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	stage := now - int64(cfg.StageHours)*3600
	audit := now - config.Days(cfg.AuditDays)
	raw := now - config.Days(cfg.RawDays)
	// Unconverted pages and unconfirmed batches survive every TTL.
	jobs := []struct {
		q    string
		args []any
	}{
		{"DELETE FROM stage WHERE state='done' AND changed<?", []any{stage}},
		{"UPDATE requests SET request=NULL,response=NULL,meta=NULL WHERE started<? AND (request IS NOT NULL OR response IS NOT NULL) AND NOT EXISTS(SELECT 1 FROM stage WHERE request_id=requests.id AND state!='done')", []any{raw}},
		{"UPDATE batches SET payload=NULL WHERE state='acked' AND payload IS NOT NULL AND due<?", []any{stage}},
		{"DELETE FROM deliveries WHERE started<? AND (batch IS NULL OR batch NOT IN(SELECT id FROM batches WHERE state!='acked'))", []any{audit}},
		{"DELETE FROM batches WHERE state='acked' AND due<? AND NOT EXISTS(SELECT 1 FROM deliveries WHERE batch=batches.id)", []any{audit}},
		{"DELETE FROM manifests WHERE NOT EXISTS(SELECT 1 FROM deliveries WHERE manifest=manifests.id)", nil},
		{"DELETE FROM samples WHERE ts<? AND NOT EXISTS(SELECT 1 FROM manifest_samples WHERE sample=samples.id) AND NOT EXISTS(SELECT 1 FROM queue WHERE sample=samples.id)", []any{(now - config.Days(cfg.SampleDays)) * 1000}},
		{"UPDATE series SET latest=(SELECT id FROM samples WHERE series=series.id ORDER BY ts DESC,id DESC LIMIT 1) WHERE latest NOT IN(SELECT id FROM samples)", nil},
		{"DELETE FROM sent WHERE series IN(SELECT id FROM series WHERE latest IS NULL)", nil},
		{"DELETE FROM series WHERE latest IS NULL", nil},
		{"DELETE FROM requests WHERE started<? AND NOT EXISTS(SELECT 1 FROM samples WHERE origin=requests.id) AND NOT EXISTS(SELECT 1 FROM stage WHERE request_id=requests.id)", []any{min(raw, audit)}},
		{"DELETE FROM coverage WHERE checked<?", []any{now - config.Days(cfg.SampleDays)}},
	}
	for _, j := range jobs {
		if _, e = tx.Exec(j.q, j.args...); e != nil {
			return e
		}
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	if s.DB.driver != "sqlite" {
		return nil
	}
	_, e = s.DB.Exec("PRAGMA incremental_vacuum(512); PRAGMA wal_checkpoint(TRUNCATE)")
	return e
}
