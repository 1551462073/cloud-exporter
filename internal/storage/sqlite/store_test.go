package sqlite_test

import (
	"database/sql"
	"github.com/1551462073/cloud-exporter/internal/storage/sqlite"
	"os"
	"path/filepath"
	"testing"
)

func TestProtectExistingDatabase(t *testing.T) {
	f := filepath.Join(t.TempDir(), "existing.sqlite3")
	runOK(t, os.WriteFile(f, nil, 0600))
	db, err := sql.Open("sqlite", f)
	runOK(t, err)
	_, err = db.Exec("CREATE TABLE important(value TEXT)")
	runOK(t, err)
	runOK(t, db.Close())
	if other, err := sqlite.Open(f); err == nil {
		other.Close()
		t.Fatal("claimed another database")
	}
	db, err = sql.Open("sqlite", f)
	runOK(t, err)
	defer db.Close()
	var cnt int
	runOK(t, db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&cnt))
	if cnt != 1 {
		t.Fatal("foreign database modified")
	}
}
