package app

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/webui"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func TestProductSettingsAndCadence(t *testing.T) {
	a, _, _ := setup(t)
	ctx := context.Background()
	base := a.WebState()
	ac := base.Config.Accounts[0]
	fast, delay := 15, 0
	ac.Products = []config.ProductRule{{Scope: "BCE_BCC", Interval: &fast, Delay: &delay, Regions: []string{"bj"}, Metrics: []string{"Busy"}}, {Scope: "BCE_CDN", Disabled: true}}
	save := func() {
		t.Helper()
		runOK(t, a.SaveWebSettings(webui.Change{Revision: a.WebState().Revision, Section: "accounts", Action: "update", ID: ac.ID, Account: &ac, Credential: &webui.Credential{Mode: "keep"}}))
	}
	save()
	g := a.active.Load()
	deadlines := map[int]time.Time{}
	start := time.Now()
	due, _ := schedule(g.cfg, deadlines, start)
	if !due[15] || !due[60] {
		t.Fatal("initial schedule did not include both intervals")
	}
	due, next := schedule(g.cfg, deadlines, start.Add(15*time.Second))
	if !due[15] || due[60] || !next.Equal(start.Add(30*time.Second)) {
		t.Fatal("product changed default cadence")
	}
	runOK(t, a.collect(ctx, g, map[int]bool{60: true}))
	if num(t, a.store, "SELECT count(*) FROM requests WHERE action='DescribeMetricData'") != 0 {
		t.Fatal("disabled or deferred product was fetched")
	}
	runOK(t, a.collect(ctx, g, due))
	if num(t, a.store, "SELECT count(*) FROM samples") == 0 || num(t, a.store, "SELECT count(*) FROM requests WHERE action='DescribeMetricData' AND region!='bj'") != 0 {
		t.Fatal("product region ignored")
	}
	ac.Products[0].Metrics = []string{"not-present"}
	save()
	before := num(t, a.store, "SELECT count(*) FROM requests WHERE action='DescribeMetricData'")
	runOK(t, a.Once(ctx))
	if num(t, a.store, "SELECT count(*) FROM requests WHERE action='DescribeMetricData'") != before {
		t.Fatal("metric allowlist ignored")
	}
	ac.Products[0].Interval = new(int)
	rev := a.WebState().Revision
	err := a.SaveWebSettings(webui.Change{Revision: rev, Section: "accounts", Action: "update", ID: ac.ID, Account: &ac, Credential: &webui.Credential{Mode: "keep"}})
	if err == nil || a.WebState().Revision != rev {
		t.Fatal("invalid product interval changed active configuration")
	}
}

func TestCatalogRejectsUnknownConfiguration(t *testing.T) {
	a, _, original := setup(t)
	const unknown = "BCE_UNLISTED"
	for _, selection := range []string{"scopes=[\"BCE_UNLISTED\"]", "[[accounts.products]]\nscope=\"BCE_UNLISTED\"\ndisabled=true"} {
		raw := strings.Replace(original, "[[outputs]]", selection+"\n[[outputs]]", 1)
		runOK(t, os.WriteFile(a.file, []byte(raw), 0600))
		if _, err := ReadConfig(a.file); err == nil || !strings.Contains(err.Error(), unknown) {
			t.Fatalf("bootstrap accepted unknown selection or lost diagnostic: %v", err)
		}
		before := a.WebState().Revision
		if err := a.Reload(); err == nil || before != a.WebState().Revision {
			t.Fatal("invalid file reload changed the active catalog")
		}
	}
	runOK(t, os.WriteFile(a.file, []byte(original), 0600))
	state := a.WebState()
	for _, useRule := range []bool{true, false} {
		ac := state.Config.Accounts[0]
		if useRule {
			ac.Products = []config.ProductRule{{Scope: unknown, Disabled: true}}
		} else {
			ac.Scopes = []string{unknown}
		}
		err := a.SaveWebSettings(webui.Change{Revision: state.Revision, Section: "accounts", Action: "update", ID: ac.ID, Account: &ac, Credential: &webui.Credential{Mode: "keep"}})
		if err == nil || !strings.Contains(err.Error(), unknown) || a.WebState().Revision != state.Revision {
			t.Fatalf("web accepted unknown selection or lost diagnostic: %v", err)
		}
	}
}

func TestRepairLegacyCatalogWithoutWideningScope(t *testing.T) {
	file, _ := bcmfixture.Prepare(t)
	a, err := New(file)
	runOK(t, err)
	ac := a.WebState().Config.Accounts[0]
	interval := 1
	ac.Scopes = []string{"BCE_UNLISTED"}
	ac.Products = []config.ProductRule{{Scope: "BCE_UNLISTED", Interval: &interval}}
	accounts := []config.Account{ac}
	runOK(t, a.store.SaveSettings(config.Overrides{Accounts: &accounts}))
	runOK(t, a.Close())
	a, err = New(file)
	runOK(t, err)
	defer a.Close()
	state := a.WebState()
	saved := state.Config.Accounts[0]
	if !slices.Equal(saved.Scopes, ac.Scopes) || len(saved.Products) != 1 {
		t.Fatal("legacy selection lost from the repair form")
	}
	due, _ := schedule(state.Config, map[int]time.Time{}, time.Now())
	if due[interval] {
		t.Fatal("unsupported legacy rule scheduled a collection")
	}
	runOK(t, a.Once(context.Background()))
	if n := num(t, a.store, "SELECT count(*) FROM requests WHERE action='DescribeMetricCatalogs'"); n != 0 {
		t.Fatalf("legacy selection expanded to %d product queries", n)
	}
	saved.Scopes = []string{"BCE_BCC"}
	saved.Products = []config.ProductRule{}
	runOK(t, a.SaveWebSettings(webui.Change{Revision: state.Revision, Section: "accounts", Action: "update", ID: saved.ID, Account: &saved, Credential: &webui.Credential{Mode: "keep"}}))
	runOK(t, a.Once(context.Background()))
	if n := num(t, a.store, "SELECT count(*) FROM requests WHERE action='DescribeMetricCatalogs'"); n != 1 {
		t.Fatalf("expected one repaired product query, got %d", n)
	}
}

func TestSingleProductCollection(t *testing.T) {
	a, _, _ := setup(t)
	ctx := context.Background()
	for _, item := range [][2]string{{"test", "BCE_UNLISTED"}, {"missing", "BCE_BCC"}} {
		if _, err := a.OnceProduct(ctx, item[0], item[1]); err == nil {
			t.Fatal("accepted invalid product or account")
		}
	}
	if num(t, a.store, "SELECT count(*) FROM requests") != 0 {
		t.Fatal("invalid selection contacted cloud")
	}
	first, err := a.OnceProduct(ctx, "test", "BCE_BCC")
	runOK(t, err)
	if first.Targets != 1 || first.QueriedTargets != 1 || first.Samples == 0 || num(t, a.store, "SELECT count(*) FROM requests WHERE action='DescribeMetricCatalogs'") != 1 || num(t, a.store, "SELECT count(*) FROM coverage WHERE state='filtered'") != 0 {
		t.Fatalf("unexpected scope or collection evidence: %+v", first)
	}
	if strings.Contains(scrapeTest(t, a), "BCE_CDN") {
		t.Fatal("unexpected product in scoped scrape")
	}
	_, err = a.store.DB.Exec("UPDATE coverage SET cursor=? WHERE cursor>0", time.Now().Add(time.Hour).Unix())
	runOK(t, err)
	next, err := a.OnceProduct(ctx, "test", "BCE_BCC")
	runOK(t, err)
	if next.QueriedTargets != 0 || next.Samples != 0 || next.Targets != 1 {
		t.Fatalf("lost durable cursor: %+v", next)
	}
	runOK(t, a.Once(ctx))
	if !strings.Contains(scrapeTest(t, a), "BCE_CDN") {
		t.Fatal("scoped lookup polluted account discovery cache")
	}
	ac := a.WebState().Config.Accounts[0]
	ac.Scopes = []string{"BCE_BCC"}
	ac.Products = []config.ProductRule{{Scope: "BCE_BCC", Disabled: true}}
	runOK(t, a.SaveWebSettings(webui.Change{Revision: a.WebState().Revision, Section: "accounts", Action: "update", ID: ac.ID, Account: &ac, Credential: &webui.Credential{Mode: "keep"}}))
	before := num(t, a.store, "SELECT count(*) FROM requests")
	for _, scope := range []string{"BCE_BCC", "BCE_CDN"} {
		if _, err := a.OnceProduct(ctx, ac.ID, scope); err == nil {
			t.Fatal("queried a disabled or excluded product")
		}
	}
	if num(t, a.store, "SELECT count(*) FROM requests") != before {
		t.Fatal("unexpected calls after scope restriction")
	}
}
