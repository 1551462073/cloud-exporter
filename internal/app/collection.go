package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

type targetRead struct {
	samples int
	queried bool
}

func (a *App) target(ctx context.Context, g *generation, t metric.Target, routes []string) (targetRead, error) {
	var read targetRead
	cfg := g.cfg
	now := time.Now().Unix()
	policy := cfg.ProductCollection(t.Account, t.Scope)
	period := int64(t.Period)
	end := (now - int64(policy.Delay)) / period * period
	cursor, e := a.store.Cursor(t)
	if e != nil {
		return read, e
	}
	if cursor >= end {
		return read, nil
	}
	start := cursor
	if start == 0 {
		start = end
	}
	start -= max(int64(policy.Lookback), 2*period)
	start, e = a.store.BeginWindow(t, start/period*period)
	if e != nil {
		return read, e
	}
	limits := providers.HistoryLimits{MaxQueryDays: 31, MaxPoints: 1440}
	if src, ok := g.sources[t.Provider].(providers.HistorySource); ok {
		limits = src.HistoryLimits()
	}
	retention := int64(cfg.Storage.SampleDays)
	if limits.RetentionDays > 0 {
		retention = min(retention, limits.RetentionDays)
	}
	earliest := now - retention*86400
	if end <= earliest {
		err := fmt.Errorf("collection delay and metric period put the query outside the %d-day retention window", retention)
		return read, errors.Join(err, a.store.Mark(t, 0, "failed", 0))
	}
	start = max(start, earliest)
	for start < end {
		until := limits.WindowEnd(start, end, period)
		read.queried = true
		count, e := g.sources[t.Provider].Fetch(ctx, t, start, until, routes)
		read.samples += count
		if e != nil {
			mark := a.store.Mark(t, 0, providers.FailureState(e), read.samples)
			return read, errors.Join(e, mark)
		}
		state := "samples"
		if read.samples == 0 {
			state = "empty"
		}
		if e = a.store.Mark(t, until, state, read.samples); e != nil {
			return read, e
		}
		start = until
	}
	return read, nil
}

func (a *App) Once(ctx context.Context) error { return a.collect(ctx, nil, nil) }

func (a *App) collect(ctx context.Context, scheduled *generation, due map[int]bool) error {
	_, err := a.runCollection(ctx, scheduled, due, "", "")
	return err
}

// OnceProduct runs the normal ingestion path for one enabled product. It refreshes
// cloud metadata and honors the same durable cursor, retention and output routes.
func (a *App) OnceProduct(ctx context.Context, account, scope string) (webui.RunResult, error) {
	if account == "" || scope == "" {
		return webui.RunResult{}, errors.New("请同时指定账号与产品标识")
	}
	return a.runCollection(ctx, nil, nil, account, scope)
}

func (a *App) runCollection(ctx context.Context, scheduled *generation, due map[int]bool, account, scope string) (webui.RunResult, error) {
	var result webui.RunResult
	a.cycleMu.Lock()
	if a.stopCycle != nil {
		a.cycleMu.Unlock()
		return result, webui.ErrCollectionBusy
	}
	g := a.active.Load()
	if scheduled != nil && scheduled != g {
		a.cycleMu.Unlock()
		return result, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	a.stopCycle = cancel
	a.cycleMu.Unlock()
	defer func() { cancel(); a.cycleMu.Lock(); a.stopCycle = nil; a.cycleMu.Unlock() }()
	a.inProgress.Store(1)
	defer a.inProgress.Store(0)
	accounts := g.cfg.Accounts
	var productSource providers.ProductDiscoverer
	if scope != "" {
		ac, err := g.enabledProduct(account, scope)
		if err != nil {
			return result, err
		}
		var ok bool
		if productSource, ok = g.sources[ac.Provider].(providers.ProductDiscoverer); !ok {
			return result, fmt.Errorf("厂商 %s 尚未支持按产品刷新目录", ac.Provider)
		}
		accounts = []config.Account{ac}
	}
	var errs, samples, queried atomic.Int64
	var first sync.Once
	var firstError error
	report := func(issue webui.RunIssue, e error) {
		if e != nil {
			errs.Add(1)
			first.Do(func() {
				firstError = e
				issue.Class = providers.FailureState(e)
				var remote interface {
					RequestDetails() (string, int, string, string)
				}
				if errors.As(e, &remote) {
					issue.Action, issue.HTTP, issue.Code, issue.RequestID = remote.RequestDetails()
				}
				result.Issue = &issue
			})
			log.Printf("collection: %v", e)
		}
	}
	g.collecting.Store(len(g.cfg.Accounts) > 0)
	defer g.collecting.Store(false)
	report(webui.RunIssue{Stage: "recovery"}, a.store.Recover(ctx, g.decode))
	if len(g.cfg.Accounts) == 0 {
		a.runErrors.Store(errs.Load())
		return result, errors.New("no cloud account configured")
	}
	var routes []string
	for _, d := range g.cfg.Outputs {
		routes = append(routes, d.Key())
	}
	jobs := make(chan metric.Target)
	var workers sync.WaitGroup
	for i := 0; i < g.cfg.Collection.Workers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for t := range jobs {
				read, e := a.target(ctx, g, t, routes)
				samples.Add(int64(read.samples))
				if read.queried {
					queried.Add(1)
				}
				if e != nil {
					report(webui.RunIssue{Stage: "fetch", Account: t.Account, Region: t.Region, Scope: t.Scope, Metric: t.Name}, fmt.Errorf("%s/%s/%s/%s: %w", t.Account, t.Region, t.Scope, t.Name, e))
				}
			}
		}()
	}
	var deferred bool
	for _, ac := range accounts {
		if due != nil && !due[g.cfg.Collection.Interval] {
			active := false
			for _, rule := range ac.Products {
				_, supported := sourceFactories[ac.Provider].catalog.Products[rule.Scope]
				if supported && !rule.Disabled && rule.Interval != nil && due[*rule.Interval] {
					active = true
					break
				}
			}
			if !active {
				deferred = true
				continue
			}
		}
		yield := func(t metric.Target) error {
			if scope != "" && (t.Scope != scope || t.Account != account) {
				return errors.New("adapter returned an unexpected product or account")
			}
			if _, ok := sourceFactories[ac.Provider].catalog.Products[t.Scope]; !ok {
				return nil
			}
			if due != nil && !due[ac.Product(t.Scope).Collection(g.cfg.Collection).Interval] {
				deferred = true
				return nil
			}
			select {
			case jobs <- t:
				result.Targets++
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		var e error
		if productSource != nil {
			e = productSource.DiscoverProduct(ctx, ac, scope, yield)
		} else {
			e = g.sources[ac.Provider].Discover(ctx, ac, yield)
		}
		if e != nil {
			report(webui.RunIssue{Stage: "discovery", Account: ac.ID}, fmt.Errorf("discovery %s: %w", ac.ID, e))
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	workers.Wait()
	result.Samples, result.QueriedTargets = samples.Load(), queried.Load()
	result.RunErrors = errs.Load()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if deferred && result.Targets == 0 && errs.Load() == 0 {
		return result, nil
	}
	now := time.Now().Unix()
	result.LastRun = now
	if result.RunErrors == 0 {
		result.LastSuccess = now
	} else if prior := g.lastCycle.Load(); prior != nil {
		result.LastSuccess = prior.LastSuccess
	}
	if scope == "" {
		g.lastCycle.Store(&result)
		a.lastRun.Store(now)
		a.runErrors.Store(errs.Load())
		if result.RunErrors == 0 {
			a.lastSuccess.Store(now)
		}
	}
	if errs.Load() > 0 {
		return result, fmt.Errorf("collection finished with %d errors: %w", errs.Load(), firstError)
	}
	return result, nil
}

func (g *generation) enabledProduct(account, scope string) (config.Account, error) {
	for _, ac := range g.cfg.Accounts {
		if ac.ID != account {
			continue
		}
		if _, ok := sourceFactories[ac.Provider].catalog.Products[scope]; !ok || ac.Product(scope).Disabled || len(ac.Scopes) > 0 && !slices.Contains(ac.Scopes, scope) {
			return ac, fmt.Errorf("账号 %s 未启用产品 %q", account, scope)
		}
		return ac, nil
	}
	return config.Account{}, fmt.Errorf("找不到账号 %q", account)
}

// Each cadence has its own deadline. A fast product never accelerates its siblings.
func schedule(c *config.Config, deadlines map[int]time.Time, now time.Time) (map[int]bool, time.Time) {
	intervals := map[int]bool{c.Collection.Interval: true}
	for _, a := range c.Accounts {
		for _, r := range a.Products {
			_, supported := sourceFactories[a.Provider].catalog.Products[r.Scope]
			if supported && !r.Disabled && r.Interval != nil {
				intervals[*r.Interval] = true
			}
		}
	}
	due := map[int]bool{}
	var next time.Time
	for interval := range intervals {
		d := deadlines[interval]
		if !d.After(now) {
			due[interval] = true
			d = now.Add(config.Seconds(interval))
			deadlines[interval] = d
		}
		if next.IsZero() || d.Before(next) {
			next = d
		}
	}
	return due, next
}

func (a *App) collectLoop(ctx context.Context) {
	var current *generation
	var deadlines map[int]time.Time
	for ctx.Err() == nil {
		g := a.active.Load()
		if current != g {
			current = g
			deadlines = map[int]time.Time{}
		}
		due, next := schedule(g.cfg, deadlines, time.Now())
		if len(due) > 0 {
			if errors.Is(a.collect(ctx, g, due), webui.ErrCollectionBusy) {
				next = time.Now().Add(time.Second)
				for interval := range due {
					deadlines[interval] = next
				}
			}
		}
		timer := time.NewTimer(max(time.Until(next), time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-a.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
