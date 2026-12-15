package webui

import (
	"context"
	"errors"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers"
)

var ErrUnknownAccount = errors.New("未找到该云账号")
var ErrConflict = errors.New("配置已变更，请重新载入后再保存")
var ErrCollectionBusy = errors.New("已有采集任务正在运行，完成后可重试")
var ErrBackfillBusy = errors.New("已有历史补采正在运行，完成后可重试")

type State struct {
	Revision  string
	Config    *config.Config
	Catalogs  map[string]providers.Catalog
	Overrides map[string]bool
}
type Change struct {
	Revision, Section, Action, ID string
	Account                       *config.Account
	Output                        *config.Destination
	Collection                    *config.CollectionConfig
	Storage                       *config.StorageConfig
	Credential                    *Credential
}

// Secrets are accepted only on writes. State contains references, never these values.
type Credential struct{ Mode, AccessKey, SecretKey, SessionToken, Bearer string }
type Settings interface {
	BackfillProduct(context.Context, string, string, time.Time, time.Time) (BackfillResult, error)
	OnceProduct(context.Context, string, string) (RunResult, error)
	WebState() State
	SaveWebSettings(Change) error
	WebOverview(context.Context) (Overview, error)
	WebCoverage(ctx context.Context, provider, account string) ([]metric.CoverageGroup, error)
	WebDeliveries(context.Context) ([]metric.DeliveryAttempt, error)
}

type BackfillResult struct {
	Targets, CompletedWindows, EmptyWindows, Samples, Failures int64
	FirstError                                                 string `json:",omitempty"`
}

// RunResult describes the last completed cycle under the current settings.
type RunResult struct {
	LastSuccess, LastRun, RunErrors  int64
	Targets, QueriedTargets, Samples int64
	Issue                            *RunIssue
}

type RunIssue struct {
	Stage, Account, Region, Scope, Metric, Class string
	Action, Code, RequestID                      string
	HTTP                                         int
}

type Overview struct {
	RunResult
	Collecting   bool
	AccountCount int
	Archive      metric.ArchiveWindow
	Page         *metric.PageTiming
}
