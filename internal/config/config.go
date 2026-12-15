package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Listen     string
	Database   DatabaseConfig
	Storage    StorageConfig
	Collection CollectionConfig
	Accounts   []Account
	Outputs    []Destination
}

type StorageConfig struct {
	Path          string
	RawDays       int `toml:"raw_days"`
	SampleDays    int `toml:"sample_days"`
	AuditDays     int `toml:"audit_days"`
	StageHours    int `toml:"stage_hours"`
	CompressBytes int `toml:"compress_bytes"`
	MaxMiB        int `toml:"max_mib"`
}

type CollectionConfig struct {
	Interval  int
	Delay     int
	Lookback  int
	Discovery int
	Workers   int
	QPS       int
	Stale     int
}

type Account struct {
	ID             string
	Provider       string
	Regions        []string
	Scopes         []string
	Products       []ProductRule
	Statistics     []string
	CredentialFile string `toml:"credential_file"`
	AKEnv          string `toml:"ak_env"`
	SKEnv          string `toml:"sk_env"`
	TokenEnv       string `toml:"token_env"`
	Role           string
}

type Destination struct {
	SendLateHistory bool `toml:"send_late_history"`
	ID              string
	Type            string
	URL             string
	TokenEnv        string `toml:"token_env"`
	TokenFile       string `toml:"token_file"`
}

func (d Destination) Key() string {
	hash := sha256.Sum256([]byte(d.Type + "\x00" + d.URL))
	return d.ID + "-" + hex.EncodeToString(hash[:8])
}

func (d Destination) HistoryRoute() string {
	return d.Key() + "#history"
}

func Days(n int) int64            { return int64(n) * 86400 }
func Seconds(n int) time.Duration { return time.Second * time.Duration(n) }

var configID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$`)

type Validators struct {
	Account func(*Account) error
	Output  func(string) bool
}

func Parse(raw []byte, path string, validators Validators) (*Config, error) {
	return Resolve(raw, path, validators, Overrides{})
}

func Resolve(raw []byte, path string, validators Validators, overrides Overrides) (*Config, error) {
	c := Config{
		Listen:     "127.0.0.1:9108",
		Database:   DatabaseConfig{Driver: os.Getenv("CLOUD_EXPORTER_DB_DRIVER")},
		Storage:    StorageConfig{Path: "data/bcm.sqlite3", RawDays: 7, SampleDays: 30, AuditDays: 30, StageHours: 24, CompressBytes: 512, MaxMiB: 4096},
		Collection: CollectionConfig{Interval: 60, Delay: 120, Lookback: 300, Discovery: 3600, Workers: 4, QPS: 8, Stale: 900},
	}
	meta, err := toml.Decode(string(raw), &c)
	if err != nil {
		return nil, errors.New("invalid TOML configuration")
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return nil, fmt.Errorf("unknown config key %s", keys[0])
	}
	overrides.apply(&c)
	_, port, err := net.SplitHostPort(c.Listen)
	portNum, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || portNum == 0 {
		return nil, fmt.Errorf("invalid listen address")
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	resolve := func(s string) string {
		if s == "" || filepath.IsAbs(s) {
			return s
		}
		return filepath.Join(dir, s)
	}
	if err := c.Database.validate(resolve); err != nil {
		return nil, err
	}
	s := &c.Storage
	k := c.Collection
	if s.Path == "" || s.RawDays < 1 || s.SampleDays < 1 || s.AuditDays < 1 || s.StageHours < 1 || s.CompressBytes < 0 || s.MaxMiB < 1 ||
		int64(s.MaxMiB) > math.MaxInt64>>20 ||
		int64(max(s.RawDays, s.AuditDays, s.SampleDays)) > math.MaxInt64/86400000 || int64(s.StageHours) > math.MaxInt64/3600 {
		return nil, errors.New("invalid storage limits")
	}
	s.Path = resolve(s.Path)
	if k.Interval < 1 || k.Delay < 0 || int64(k.Delay) >= Days(s.SampleDays) || k.Lookback < 1 || k.Discovery < 1 ||
		k.Workers < 1 || k.Workers > 128 || k.QPS < 1 || k.QPS > 10000 || k.Stale < 1 ||
		int64(max(k.Interval, k.Delay, k.Discovery, k.Stale, k.Lookback)) > math.MaxInt64/int64(time.Second) {
		return nil, errors.New("invalid collection settings")
	}
	ids := map[string]bool{}
	for i := range c.Accounts {
		a := &c.Accounts[i]
		if !configID.MatchString(a.ID) || ids[a.ID] {
			return nil, errors.New("invalid, duplicate or unsupported account")
		}
		ids[a.ID] = true
		if err := a.validateProducts(&c); err != nil {
			return nil, err
		}
		if err := validators.Account(a); err != nil {
			return nil, err
		}
		a.CredentialFile = resolve(a.CredentialFile)
	}
	ids = map[string]bool{}
	for i := range c.Outputs {
		d := &c.Outputs[i]
		if !configID.MatchString(d.ID) || ids[d.ID] || !validators.Output(d.Type) {
			return nil, errors.New("invalid, duplicate or unsupported output")
		}
		ids[d.ID] = true
		u, e := url.Parse(d.URL)
		if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
			return nil, errors.New("invalid destination URL (credentials and query strings forbidden)")
		}
		local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
		if u.Scheme != "https" && !(local && u.Scheme == "http") {
			return nil, errors.New("destination requires HTTPS or loopback HTTP")
		}
		if d.TokenEnv != "" && d.TokenFile != "" {
			return nil, errors.New("choose one token source")
		}
		d.TokenFile = resolve(d.TokenFile)
	}
	return &c, nil
}
