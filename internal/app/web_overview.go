package app

import (
	"context"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

func (a *App) WebOverview(ctx context.Context) (webui.Overview, error) {
	recent, err := a.store.RecentArchive(ctx)
	g := a.active.Load()
	status := webui.Overview{
		Collecting: g.collecting.Load(), AccountCount: len(g.cfg.Accounts),
		Archive: recent, Page: a.store.LastPage(),
	}
	if last := g.lastCycle.Load(); last != nil {
		status.RunResult = *last
	}
	return status, err
}

func (a *App) WebDeliveries(ctx context.Context) ([]metric.DeliveryAttempt, error) {
	return a.store.RecentDeliveries(ctx)
}

func (a *App) WebCoverage(ctx context.Context, provider, id string) ([]metric.CoverageGroup, error) {
	for _, account := range a.active.Load().cfg.Accounts {
		if account.ID == id && (provider == "" || provider == account.Provider) {
			return a.store.ProductCoverage(ctx, account.Provider, id)
		}
	}
	return nil, webui.ErrUnknownAccount
}
