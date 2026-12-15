package app

import (
	"errors"
	"testing"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

func TestWebProductCoverage(t *testing.T) {
	a, fixture, _ := setup(t)
	ctx := t.Context()
	groups, err := a.WebCoverage(ctx, "", "test")
	runOK(t, err)
	if groups == nil || len(groups) != 0 {
		t.Fatalf("new account coverage %v", groups)
	}
	fixture.FailPage = true
	if err = a.Once(ctx); err == nil {
		t.Fatal("expected partial failure")
	}
	other := metric.Target{Provider: "baidu_bcm", Account: "other", Scope: "BCE_FAKE", Name: "CPU"}
	runOK(t, a.store.Mark(other, 0, "denied", 0))
	other.Provider, other.Account = "fixture", "test"
	runOK(t, a.store.Mark(other, 0, "denied", 0))
	if _, err := a.WebCoverage(ctx, "fixture", "test"); !errors.Is(err, webui.ErrUnknownAccount) {
		t.Fatal("coverage accepted a mismatched provider", err)
	}
	if _, err := a.WebCoverage(ctx, "baidu_bcm", "other"); !errors.Is(err, webui.ErrUnknownAccount) {
		t.Fatal(err)
	}
	groups, err = a.WebCoverage(ctx, "baidu_bcm", "test")
	runOK(t, err)
	var denied, sampled int64
	for _, g := range groups {
		if g.Scope == "BCE_FAKE" {
			t.Fatal("another account leaked into summary")
		}
		if g.Checked <= 0 {
			t.Fatal("missing last check time")
		}
		if g.State == "denied" && g.Scope == "BCE_BCC" {
			denied += g.Targets
		}
		if g.State == "samples" && g.Scope == "BCE_CDN" {
			sampled += g.Targets
		}
	}
	if denied != 1 || sampled != 1 {
		t.Fatalf("missing target outcomes %+v", groups)
	}
	fixture.FailPage = false
	runOK(t, a.Once(ctx))
	checkSuccessfulCoverage(t, a)
}

func checkSuccessfulCoverage(t *testing.T, a *App) {
	t.Helper()
	groups, err := a.WebCoverage(t.Context(), "baidu_bcm", "test")
	runOK(t, err)
	records := make(map[string]int64)
	for _, g := range groups {
		if g.State == "catalog" && (g.Targets != 0 || g.Entries == 0) {
			t.Fatalf("catalog counted as a target %+v", g)
		}
		if g.State == "denied" {
			t.Fatal("stale failure survived retry")
		}
		if g.State == "samples" {
			records[g.Scope] += g.Targets
		}
	}
	if len(records) != 2 || records["BCE_BCC"] != 1 || records["BCE_CDN"] != 1 {
		t.Fatalf("unexpected summary %+v", groups)
	}
}
