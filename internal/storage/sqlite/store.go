// Package sqlite opens the embedded storage backend.
package sqlite

import "github.com/1551462073/cloud-exporter/internal/storage/sqlstore"

type Store = sqlstore.Store

func Open(path string) (*Store, error) { return sqlstore.Open(path) }
