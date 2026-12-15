package sqlstore

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/1551462073/cloud-exporter/internal/config"
)

func (s *Store) Settings() (config.Overrides, error) {
	var o config.Overrides
	var raw []byte
	e := s.DB.QueryRow("SELECT settings FROM web_settings WHERE id=1").Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		return o, nil
	}
	if e != nil {
		return o, e
	}
	e = json.Unmarshal(raw, &o)
	return o, e
}
func (s *Store) SaveSettings(o config.Overrides) error {
	raw, e := json.Marshal(o)
	if e != nil {
		return e
	}
	q := "INSERT INTO web_settings VALUES(1,?) ON CONFLICT(id) DO UPDATE SET settings=excluded.settings"
	if s.DB.driver == "mysql" {
		q = "INSERT INTO web_settings VALUES(1,?) ON DUPLICATE KEY UPDATE settings=VALUES(settings)"
	}
	_, e = s.DB.Exec(q, raw)
	return e
}
