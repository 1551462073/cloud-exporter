package metric

import (
	"strconv"

	"github.com/1551462073/cloud-exporter/internal/codec"
)

type Target struct {
	Provider, Account, Region, Scope, Kind, Name, Unit string
	Identifiers, Dimensions, Stats                     []string
	Period                                             int
}

func (t Target) Key() string { return codec.Digest(codec.JSON(t)) }

type Filter struct {
	Key   string `json:"key"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

type DecodeMeta struct {
	Target  Target
	Filters []Filter
	Routes  []string
	// Persist the requested history slice so replay applies the same boundaries.
	History *TimeRange `json:",omitempty"`
}

// TimeRange is a half-open interval in UTC Unix seconds.
type TimeRange struct{ Start, End int64 }

type Sample struct {
	// Labels and Dimensions are read-only and may be shared by points on a page.
	Labels     map[string]string
	Dimensions map[string]string
	Timestamp  int64
	Value      float64
	Period     int
}

func (t Target) Labels(stat string) map[string]string {
	return map[string]string{"provider": t.Provider, "account": t.Account, "region": t.Region, "scope": t.Scope, "resource_type": t.Kind, "metric": t.Name, "unit": t.Unit, "period": strconv.Itoa(t.Period), "statistic": stat}
}

type StoredPoint struct {
	ID, Series, TS     int64
	Labels, Dimensions string
	Value              float64
}

// CoverageGroup counts both catalog checks and named metric targets in one state.
type CoverageGroup struct {
	Scope, State              string
	Entries, Targets, Checked int64
}
