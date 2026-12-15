package app

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/storage/sqlstore"
)

type App struct {
	cycleMu                  sync.Mutex
	stopCycle                context.CancelFunc
	stopBackfill             context.CancelFunc
	store                    *sqlstore.Store
	file                     string
	active                   atomic.Pointer[generation]
	reloadMu                 sync.Mutex
	lastRejected             string
	optionalFile             bool
	overrides                config.Overrides
	wake                     chan struct{}
	reloadErrors, lastReload atomic.Int64
	lastRun, lastSuccess     atomic.Int64
	runErrors, inProgress    atomic.Int64
}

func New(file string) (*App, error) {
	return newApp(file, file == "")
}

func newApp(file string, optional bool) (*App, error) {
	if file == "" {
		file = "config.toml"
	}
	a := &App{file: file, optionalFile: optional, wake: make(chan struct{}, 1)}
	raw, e := a.readFile()
	if e != nil {
		return nil, e
	}
	cfg, e := config.Parse(raw, file, validators)
	if e != nil {
		return nil, e
	}
	s, e := sqlstore.OpenConfig(cfg)
	if e != nil {
		return nil, e
	}
	a.store = s
	a.overrides, e = s.Settings()
	if e == nil {
		cfg, e = resolveSavedSettings(raw, file, a.overrides)
	}
	if e != nil {
		s.Close()
		return nil, e
	}
	a.active.Store(makeGeneration(cfg, s, codec.Digest(raw)))
	a.lastReload.Store(time.Now().Unix())
	return a, nil
}

func (a *App) readFile() ([]byte, error) {
	raw, e := os.ReadFile(a.file)
	if e == nil {
		a.optionalFile = false
	}
	if errors.Is(e, os.ErrNotExist) && a.optionalFile {
		return nil, nil
	}
	return raw, e
}

func (a *App) Close() error { return a.store.Close() }
func (a *App) Replay(ctx context.Context, id int64) (int, error) {
	return a.store.ReplayID(ctx, id, a.active.Load().decode)
}

func (a *App) RetryBatch(id int64) error { return a.store.RetryBatch(id) }
func (a *App) Clean() error              { return a.store.Clean(a.active.Load().cfg.Storage, time.Now().Unix()) }
func ReadConfig(path string) (*config.Config, error) {
	if path == "" {
		path = "config.toml"
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return config.Parse(nil, path, validators)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return config.Parse(raw, path, validators)
}
