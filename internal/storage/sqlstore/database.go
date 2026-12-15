package sqlstore

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// statements binds parameters for the database that owns this connection or transaction.
type statements struct {
	executor executor
	driver   string
}
type database struct {
	statements
	pool *sql.DB
}
type transaction struct {
	statements
	tx *sql.Tx
}

func wrapDatabase(db *sql.DB, driver string) *database { return &database{statements{db, driver}, db} }
func (s statements) bind(query string) string {
	if s.driver != "postgres" || !strings.Contains(query, "?") {
		return query
	}
	var b strings.Builder
	i := 0
	for _, c := range query {
		if c == '?' {
			i++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(i))
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}
func (s statements) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return s.executor.ExecContext(ctx, s.bind(q), args...)
}
func (s statements) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return s.executor.QueryContext(ctx, s.bind(q), args...)
}
func (s statements) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return s.executor.QueryRowContext(ctx, s.bind(q), args...)
}
func (s statements) Exec(q string, args ...any) (sql.Result, error) {
	return s.ExecContext(context.Background(), q, args...)
}
func (s statements) Query(q string, args ...any) (*sql.Rows, error) {
	return s.QueryContext(context.Background(), q, args...)
}
func (s statements) QueryRow(q string, args ...any) *sql.Row {
	return s.QueryRowContext(context.Background(), q, args...)
}
func (s statements) insertID(ctx context.Context, q string, args ...any) (int64, error) {
	if s.driver == "postgres" {
		var id int64
		err := s.QueryRowContext(ctx, q+" RETURNING id", args...).Scan(&id)
		return id, err
	}
	r, err := s.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}
func (d *database) Begin() (*transaction, error) { return d.BeginTx(context.Background(), nil) }
func (d *database) BeginTx(ctx context.Context, opts *sql.TxOptions) (*transaction, error) {
	tx, err := d.pool.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &transaction{statements{tx, d.driver}, tx}, nil
}
func (t *transaction) Commit() error   { return t.tx.Commit() }
func (t *transaction) Rollback() error { return t.tx.Rollback() }
