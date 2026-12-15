package app

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/outputs"
	"github.com/1551462073/cloud-exporter/internal/providers"
)

type fixtureSource struct {
	store   providers.Archive
	account config.Account
	stamp   int64
}

func (f *fixtureSource) Discover(ctx context.Context, a config.Account, yield func(metric.Target) error) error {
	f.account = a
	return yield(metric.Target{Provider: a.Provider, Account: a.ID, Scope: "fixture", Name: "Temp", Period: 60})
}

func (f *fixtureSource) Fetch(ctx context.Context, t metric.Target, start, end int64, routes []string) (int, error) {
	id, e := f.store.StartRequest(f.account, "", "read", "/", 0, nil, 50)
	if e != nil {
		return 0, e
	}
	e = f.store.FinishRequest(id, "ok", 200, "", "", time.Millisecond, []byte("42"), &metric.DecodeMeta{Target: t, Routes: routes}, 50)
	if e != nil {
		return 0, e
	}
	return f.store.ReplayPage(ctx, f.Decode, id)
}

func (f *fixtureSource) Decode(m metric.DecodeMeta, body []byte) ([]metric.Sample, error) {
	value, e := strconv.ParseFloat(string(body), 64)
	if e != nil {
		return nil, e
	}
	return []metric.Sample{{Labels: m.Target.Labels("current"), Dimensions: map[string]string{"room": "west"}, Timestamp: f.stamp, Value: value, Period: 60}}, nil
}

type fixtureSink struct{ received string }

func (f *fixtureSink) Encode(points []metric.StoredPoint) ([]byte, error) {
	return []byte(fmt.Sprintf("%.0f", points[0].Value)), nil
}

func (f *fixtureSink) Send(_ context.Context, _ config.Destination, body []byte) (int, error) {
	f.received = string(body)
	return 200, nil
}

func TestOtherSourceAndSink(t *testing.T) {
	a, _, _ := setup(t)
	sink := &fixtureSink{}
	sourceFactories["fixture"] = sourceFactory{catalog: providers.Catalog{Name: "Fixture", Products: map[string]providers.Product{"fixture": {Name: "Fixture"}}}, new: func(c *config.Config, s providers.Archive) providers.Source {
		return &fixtureSource{store: s, stamp: time.Now().UnixMilli()}
	}, validate: func(a *config.Account) error { return nil }}
	outputFactories["fixture"] = func() outputs.Sender { return sink }
	defer delete(sourceFactories, "fixture")
	defer delete(outputFactories, "fixture")
	for _, ac := range []config.Account{
		{ID: "lab", Provider: "fixture", Scopes: []string{"BCE_BCC"}},
		{ID: "bce", Provider: "baidu_bcm", Scopes: []string{"fixture"}},
	} {
		if validateCatalogSelection(&ac) == nil {
			t.Fatalf("accepted another provider's product under %s", ac.Provider)
		}
	}
	cfg := `[storage]
path="data/db"
[[accounts]]
id="lab"
provider="fixture"
[[outputs]]
id="warehouse"
type="fixture"
url="https://metrics.example.org/input"
`
	runOK(t, os.WriteFile(a.file, []byte(cfg), 0600))
	runOK(t, a.Reload())
	ctx := context.Background()
	runOK(t, a.Once(ctx))
	runOK(t, a.DrainOnce(ctx))
	if sink.received != "42" || !strings.Contains(scrapeTest(t, a), `dim_room="west"`) {
		t.Fatal("missing normalized sample")
	}
	attempts, err := a.WebDeliveries(ctx)
	runOK(t, err)
	if len(attempts) != 2 || attempts[0].Kind != "scrape" || attempts[0].Reason != "served" ||
		attempts[0].Samples == nil || *attempts[0].Samples != 1 || attempts[1].Kind != "push" ||
		attempts[1].Reason != "acknowledged" || attempts[1].Peer != "warehouse" || attempts[1].HTTP == nil || *attempts[1].HTTP != 200 {
		t.Fatalf("incorrect output history: %+v", attempts)
	}
}
