package app

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
)

func (a *App) dispatchLoop(ctx context.Context) {
	running := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	defer wg.Wait()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		g := a.active.Load()
		for _, dest := range g.cfg.Outputs {
			key := dest.Key()
			mu.Lock()
			busy := running[key]
			if !busy {
				running[key] = true
			}
			mu.Unlock()
			if busy {
				continue
			}
			wg.Add(1)
			go func(d config.Destination) {
				defer wg.Done()
				defer func() { mu.Lock(); delete(running, d.Key()); mu.Unlock() }()
				for ctx.Err() == nil && a.active.Load() == g {
					more, e := a.store.SendBatch(ctx, d, g.cfg.Storage, g.sinks[d.Type])
					if e != nil {
						log.Printf("output %s: %v", d.ID, e)
					}
					if !more {
						return
					}
				}
			}(dest)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (a *App) DrainOnce(ctx context.Context) error {
	g := a.active.Load()
	var errs []error
	for _, d := range g.cfg.Outputs {
		for ctx.Err() == nil {
			more, e := a.store.SendBatch(ctx, d, g.cfg.Storage, g.sinks[d.Type])
			if e != nil {
				errs = append(errs, e)
			}
			if !more {
				break
			}
		}
	}
	return errors.Join(append(errs, ctx.Err())...)
}
