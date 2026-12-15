package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

// BackfillProduct uses the active account and its shared API limiter. It can
// run alongside the scheduled cycle and never reads or advances its cursors.
func (a *App) BackfillProduct(ctx context.Context, account, scope string, from, to time.Time) (webui.BackfillResult, error) {
	var result webui.BackfillResult
	a.cycleMu.Lock()
	if a.stopBackfill != nil {
		a.cycleMu.Unlock()
		return result, webui.ErrBackfillBusy
	}
	g := a.active.Load()
	ctx, cancel := context.WithCancel(ctx)
	a.stopBackfill = cancel
	a.cycleMu.Unlock()
	defer func() {
		cancel()
		a.cycleMu.Lock()
		a.stopBackfill = nil
		a.cycleMu.Unlock()
	}()

	ac, err := g.enabledProduct(account, scope)
	if err != nil {
		return result, err
	}
	src, ok := g.sources[ac.Provider].(providers.HistorySource)
	if !ok {
		return result, fmt.Errorf("厂商 %s 尚未接入历史查询", ac.Provider)
	}
	now := time.Now()
	if from.IsZero() || to.IsZero() || from.Nanosecond() != 0 || to.Nanosecond() != 0 || !from.Before(to) || to.After(now) {
		return result, errors.New("请指定整秒的历史区间，开始须早于结束，结束不能晚于当前时间")
	}
	limits := src.HistoryLimits()
	if now.Unix()-from.Unix() > limits.RetentionDays*86400 {
		return result, fmt.Errorf("开始时间超出厂商最近 %d 天的历史保留期", limits.RetentionDays)
	}
	if now.Unix()-from.Unix() > int64(g.cfg.Storage.SampleDays)*86400 {
		return result, fmt.Errorf("开始时间超出本地标准样本保留期（%d 天），可先在存储设置中延长保留期", g.cfg.Storage.SampleDays)
	}
	var routes []string
	for _, dest := range g.cfg.Outputs {
		route := dest.Key()
		if dest.SendLateHistory {
			route = dest.HistoryRoute()
		}
		routes = append(routes, route)
	}
	var first error
	record := func(err error) {
		result.Failures++
		if first == nil {
			first = err
			result.FirstError = err.Error()
		}
	}
	err = src.DiscoverProduct(ctx, ac, scope, func(t metric.Target) error {
		if t.Scope != scope || t.Account != ac.ID || t.Provider != ac.Provider || t.Period < 1 {
			return errors.New("历史查询返回了无效的指标目标")
		}
		result.Targets++
		for start := from.Unix(); start < to.Unix(); {
			end := limits.WindowEnd(start, to.Unix(), int64(t.Period))
			n, err := src.FetchHistory(ctx, t, metric.TimeRange{Start: start, End: end}, routes)
			result.Samples += int64(n)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				record(fmt.Errorf("%s/%s [%s, %s): %w", t.Region, t.Name, time.Unix(start, 0).UTC().Format(time.RFC3339), time.Unix(end, 0).UTC().Format(time.RFC3339), err))
				break
			}
			result.CompletedWindows++
			if n == 0 {
				result.EmptyWindows++
			}
			start = end
		}
		return ctx.Err()
	})
	if err != nil {
		record(err)
	}
	return result, first
}
