package app

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
)

func (a *App) Reload() error {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	raw, e := a.readFile()
	hash := codec.Digest(raw)
	old := a.active.Load()
	if e == nil && hash == old.hash {
		a.lastRejected = ""
		return nil
	}
	var cfg *config.Config
	if e == nil {
		_, e = config.Parse(raw, a.file, validators)
	}
	if e == nil {
		cfg, e = resolveSavedSettings(raw, a.file, a.overrides)
	}
	if e == nil && (cfg.Listen != old.cfg.Listen || cfg.Storage.Path != old.cfg.Storage.Path || cfg.Database != old.cfg.Database) {
		e = errors.New("listen, storage.path and database connection changes require a restart")
	}
	if e == nil {
		e = checkChangedCredentials(old.cfg, cfg)
	}
	if e != nil {
		if a.lastRejected != hash {
			a.reloadErrors.Add(1)
			a.lastRejected = hash
			return e
		}
		return nil
	}
	a.install(cfg, hash)
	return nil
}

func (a *App) install(cfg *config.Config, hash string) {
	a.cycleMu.Lock()
	a.active.Store(makeGeneration(cfg, a.store, hash))
	if a.stopCycle != nil {
		a.stopCycle()
	}
	if a.stopBackfill != nil {
		a.stopBackfill()
	}
	a.cycleMu.Unlock()
	a.lastReload.Store(time.Now().Unix())
	a.lastRejected = ""
	select {
	case a.wake <- struct{}{}:
	default:
	}
	log.Print("configuration reloaded")
}

// Check new references before swapping a working generation. A later secret
// mount or replacement can make the same configuration valid on the next tick.
func checkChangedCredentials(old, next *config.Config) error {
	prior := map[string]config.Account{}
	for _, a := range old.Accounts {
		prior[a.ID] = a
	}
	for _, a := range next.Accounts {
		p := prior[a.ID]
		check := sourceFactories[a.Provider].checkCredentials
		if check == nil {
			continue
		}
		if e := check(p, a); e != nil {
			return fmt.Errorf("account %s: %w", a.ID, e)
		}
	}
	dests := map[string]config.Destination{}
	for _, d := range old.Outputs {
		dests[d.ID] = d
	}
	for _, d := range next.Outputs {
		if p, ok := dests[d.ID]; ok && p.TokenFile == d.TokenFile && p.TokenEnv == d.TokenEnv {
			continue
		}
		if _, e := d.Token(); e != nil {
			return fmt.Errorf("output %s: %w", d.ID, e)
		}
	}
	return nil
}
