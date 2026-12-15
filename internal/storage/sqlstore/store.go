package sqlstore

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"github.com/1551462073/cloud-exporter/internal/metric"
	_ "modernc.org/sqlite"
)

type Store struct {
	DB       *database
	path     string
	lock     *os.File
	lastPage atomic.Pointer[metric.PageTiming]
}

//go:embed schema/sqlite.sql
var schema string

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	lock, e := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		lock.Close()
		return nil, errors.New("database is in use")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		lock.Close()
		return nil, e
	}
	info, e := f.Stat()
	f.Close()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		lock.Close()
		return nil, errors.New("database must be a private, regular file")
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		lock.Close()
		return nil, e
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{DB: wrapDatabase(db, "sqlite"), path: path, lock: lock}
	var version, appID, tables int
	e = db.QueryRow("SELECT user_version,application_id,(SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%') FROM pragma_user_version,pragma_application_id").Scan(&version, &appID, &tables)
	if e == nil && !(version == 0 && appID == 0 && tables == 0 || (version == 1 || version == 2) && appID == 1128418629) {
		e = fmt.Errorf("unrecognized database or unsupported version %d", version)
	}
	if e == nil {
		migration := ""
		if version == 1 {
			migration = "ALTER TABLE samples ADD COLUMN last_observed INTEGER;"
		}
		_, e = db.Exec("PRAGMA auto_vacuum=INCREMENTAL; PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000; BEGIN;" + migration + schema + "COMMIT;")
	}
	if e == nil {
		_, e = db.Exec("UPDATE requests SET status='unknown' WHERE status='started'; UPDATE deliveries SET reason='unknown' WHERE finished IS NULL")
	}
	if e != nil {
		s.Close()
		return nil, e
	}
	return s, nil
}

func (s *Store) Close() error {
	e := s.DB.pool.Close()
	if s.lock != nil {
		s.lock.Close()
	}
	return e
}
