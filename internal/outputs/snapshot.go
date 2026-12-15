package outputs

import (
	"context"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

// SnapshotStats accompanies the samples served by a pull endpoint.
type SnapshotStats struct{ Queued, Blocked, Staged int64 }

type SnapshotStore interface {
	StartScrape(ctx context.Context, peer string) (int64, error)
	FinishScrape(id int64, httpStatus, writtenBytes int, reason string) error
	Size() (int64, error)
	Snapshot(ctx context.Context, deliveryID int64, cfg *config.Config, visit func(metric.StoredPoint) error) (SnapshotStats, error)
}
