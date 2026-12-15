package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
)

//go:embed schema/mysql.sql schema/postgres.sql
var serverSchemas embed.FS

// Every physical session takes the lock, including replacement connections after
// a network failure. A one-connection pool serializes storage transactions.
type writerConnector struct {
	driver.Connector
	lockSQL string
}

var errWriterBusy = errors.New("database already in use by another exporter")

func (c writerConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	q, ok := conn.(driver.QueryerContext)
	if !ok {
		conn.Close()
		return nil, errors.New("database driver cannot acquire writer lock")
	}
	rows, err := q.QueryContext(ctx, c.lockSQL, nil)
	if err != nil {
		conn.Close()
		return nil, err
	}
	var v [1]driver.Value
	err = rows.Next(v[:])
	closeErr := rows.Close()
	acquired, convErr := driver.Bool.ConvertValue(v[0])
	if e := errors.Join(err, closeErr, convErr); e != nil {
		conn.Close()
		return nil, e
	}
	if acquired != true {
		conn.Close()
		return nil, errWriterBusy
	}
	return conn, nil
}

func OpenConfig(cfg *config.Config) (*Store, error) {
	d := cfg.Database
	if d.Driver == "" || d.Driver == "sqlite" {
		return Open(cfg.Storage.Path)
	}
	dsn, err := d.DSN()
	if err != nil {
		return nil, err
	}
	var c driver.Connector
	var lock string
	switch d.Driver {
	case "mysql":
		opts, e := mysql.ParseDSN(dsn)
		if e != nil || opts.DBName == "" {
			return nil, errors.New("invalid MySQL DSN or missing database name")
		}
		// Keep the capacity check current on each replacement session (MySQL 8).
		if opts.Params == nil {
			opts.Params = map[string]string{}
		}
		if _, ok := opts.Params["information_schema_stats_expiry"]; !ok {
			opts.Params["information_schema_stats_expiry"] = "0"
		}
		c, err = mysql.NewConnector(opts)
		lock = "SELECT GET_LOCK(SHA2(CONCAT('cloud-exporter:',DATABASE()),256),0)"
	case "postgres":
		c, err = pq.NewConnector(dsn)
		lock = "SELECT pg_try_advisory_lock(1128418629, 1)"
	default:
		return nil, errors.New("unsupported storage backend")
	}
	if err != nil {
		return nil, errors.New("invalid database connection settings")
	}
	db := sql.OpenDB(writerConnector{c, lock})
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{DB: wrapDatabase(db, d.Driver)}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		if errors.Is(err, errWriterBusy) {
			return nil, errWriterBusy
		}
		return nil, fmt.Errorf("cannot connect to %s, check database name, credentials and TLS settings", d.Driver)
	}
	if err = s.initServer(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) initServer(ctx context.Context) error {
	db := s.DB
	scope := "table_schema=current_schema()"
	if db.driver == "mysql" {
		scope = "table_schema=DATABASE()"
	}
	var tables, marker int64
	err := db.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(CASE WHEN table_name='cloud_exporter_schema' THEN 1 ELSE 0 END),0) FROM information_schema.tables WHERE "+scope).Scan(&tables, &marker)
	if err != nil {
		return err
	}
	if marker == 0 && tables > 0 {
		return errors.New("storage requires an empty database/schema or an existing cloud-exporter database")
	}
	if marker == 0 {
		if _, err = db.ExecContext(ctx, "CREATE TABLE cloud_exporter_schema(id INTEGER PRIMARY KEY, version INTEGER NOT NULL)"); err != nil {
			return err
		}
	}
	var version int
	err = db.QueryRowContext(ctx, "SELECT version FROM cloud_exporter_schema WHERE id=1").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = db.ExecContext(ctx, "INSERT INTO cloud_exporter_schema VALUES (1,0)")
	}
	if err != nil {
		return err
	}
	if version < 0 || version > 2 {
		return fmt.Errorf("unsupported cloud-exporter schema version %d", version)
	}
	if version == 0 {
		// MySQL commits DDL individually. The pending marker and idempotent
		// statements let startup finish an interrupted initialization.
		raw, err := serverSchemas.ReadFile("schema/" + db.driver + ".sql")
		if err != nil {
			return err
		}
		for _, stmt := range strings.Split(string(raw), ";") {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if _, err = db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("create %s tables: %w", db.driver, err)
			}
		}
	}
	if version < 2 {
		// MySQL may have committed the column before the version marker.
		var columns int
		if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.columns WHERE "+scope+" AND table_name='samples' AND column_name='last_observed'").Scan(&columns); err != nil {
			return err
		}
		if columns == 0 {
			if _, err = db.ExecContext(ctx, "ALTER TABLE samples ADD COLUMN last_observed BIGINT"); err != nil {
				return err
			}
		}
		if _, err = db.ExecContext(ctx, "UPDATE cloud_exporter_schema SET version=2 WHERE id=1"); err != nil {
			return err
		}
	}
	if _, err = db.ExecContext(ctx, "UPDATE requests SET status='unknown' WHERE status='started'"); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "UPDATE deliveries SET reason='unknown' WHERE finished IS NULL")
	return err
}
