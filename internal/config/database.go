package config

import (
	"errors"
	"os"
	"strings"
)

// Connection settings are resolved before override records can be read.
type DatabaseConfig struct {
	Driver  string
	DSNEnv  string `toml:"dsn_env"`
	DSNFile string `toml:"dsn_file"`
}

func (d *DatabaseConfig) validate(resolve func(string) string) error {
	switch d.Driver {
	case "", "sqlite":
		d.Driver = "sqlite"
	case "pg", "postgresql", "postgres":
		d.Driver = "postgres"
	case "mysql":
	default:
		return errors.New("unsupported database driver")
	}
	if d.DSNEnv != "" && d.DSNFile != "" {
		return errors.New("choose one database DSN reference")
	}
	if d.Driver == "sqlite" && (d.DSNEnv != "" || d.DSNFile != "") {
		return errors.New("SQLite uses storage.path")
	}
	if d.Driver != "sqlite" && d.DSNEnv == "" && d.DSNFile == "" {
		d.DSNEnv = "CLOUD_EXPORTER_DB_DSN"
	}
	d.DSNFile = resolve(d.DSNFile)
	return nil
}

func (d DatabaseConfig) DSN() (string, error) {
	value := os.Getenv(d.DSNEnv)
	if d.DSNFile != "" {
		raw, err := ReadSecretFile(d.DSNFile)
		if err != nil {
			return "", err
		}
		value = string(raw)
	}
	if strings.TrimSpace(value) == "" {
		return "", errors.New("database DSN unavailable")
	}
	return strings.TrimSpace(value), nil
}
