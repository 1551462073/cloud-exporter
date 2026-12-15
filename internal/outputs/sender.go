package outputs

import (
	"context"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

type Sender interface {
	Encode([]metric.StoredPoint) ([]byte, error)
	Send(context.Context, config.Destination, []byte) (int, error)
}
