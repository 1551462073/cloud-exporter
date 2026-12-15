package providers

import (
	"context"
	"errors"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

type Source interface {
	Discover(context.Context, config.Account, func(metric.Target) error) error
	Fetch(context.Context, metric.Target, int64, int64, []string) (int, error)
	Decode(metric.DecodeMeta, []byte) ([]metric.Sample, error)
}

// ProductDiscoverer can refresh one product without changing the full account catalog.
type ProductDiscoverer interface {
	DiscoverProduct(context.Context, config.Account, string, func(metric.Target) error) error
}

// HistorySource declares the vendor's native history limits. FetchHistory
// archives and normalizes one slice, preserving its original timestamps.
type HistorySource interface {
	ProductDiscoverer
	HistoryLimits() HistoryLimits
	FetchHistory(context.Context, metric.Target, metric.TimeRange, []string) (int, error)
}

type HistoryLimits struct {
	RetentionDays, MaxQueryDays, MaxPoints int64
}

func (l HistoryLimits) WindowEnd(start, end, period int64) int64 {
	// The remote API can include both query boundaries.
	return min(end, start+min(l.MaxQueryDays*86400, (l.MaxPoints-1)*period))
}

// Archive is the durable boundary used by a cloud source before publishing samples.
type Archive interface {
	StartRequest(account config.Account, region, action, route string, retry int, request []byte, minCompressBytes int) (int64, error)
	FinishRequest(id int64, status string, httpStatus int, code, requestID string, elapsed time.Duration, body []byte, meta *metric.DecodeMeta, minCompressBytes int) error
	ReplayPage(context.Context, func(metric.DecodeMeta, []byte) ([]metric.Sample, error), int64) (int, error)
	Mark(target metric.Target, cursor int64, state string, observations int) error
	Size() (int64, error)
}

func FailureState(err error) string {
	var classified interface{ CoverageState() string }
	if errors.As(err, &classified) {
		return classified.CoverageState()
	}
	return "failed"
}
