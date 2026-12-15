package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/app"
	"github.com/1551462073/cloud-exporter/internal/providers/baidu"
)

// The live check is opt-in and uses the production client, isolated storage,
// one operator-selected metric and no remote write destinations.
func TestBaiduLiveProduct(t *testing.T) {
	if os.Getenv("BCM_LIVE_TEST") != "1" {
		t.Skip("set BCM_LIVE_TEST=1 to query a real BCM account")
	}
	scope, region, name := os.Getenv("BCM_LIVE_PRODUCT"), os.Getenv("BCM_LIVE_REGION"), os.Getenv("BCM_LIVE_METRIC")
	if scope == "" || region == "" || name == "" {
		t.Fatal("set BCM_LIVE_PRODUCT, BCM_LIVE_REGION and BCM_LIVE_METRIC for an active resource")
	}
	a := newLiveHarness(t, []string{region}, fmt.Sprintf("scopes=[%q]\n[[accounts.products]]\nscope=%q\nmetrics=[%q]", scope, scope, name))
	db := a.db
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	from, to := os.Getenv("BCM_LIVE_FROM"), os.Getenv("BCM_LIVE_TO")
	if from != "" || to != "" {
		start, err := time.Parse(time.RFC3339, from)
		runOK(t, err)
		end, err := time.Parse(time.RFC3339, to)
		runOK(t, err)
		result, err := a.BackfillProduct(ctx, "live", scope, start, end)
		runOK(t, err)
		rows := num(t, db, `SELECT count(*) FROM samples s JOIN requests r ON s.origin=r.id
			WHERE r.action='DescribeMetricData' AND r.http=200 AND r.status='ok' AND s.ts>=? AND s.ts<?`, start.UnixMilli(), end.UnixMilli())
		if result.Samples == 0 || rows == 0 || rows != num(t, db, "SELECT count(*) FROM samples") {
			t.Fatalf("no complete in-range historical proof: rows=%d result=%+v", rows, result)
		}
		t.Logf("verified %d historical points for %s/%s in [%s, %s)", rows, scope, name, from, to)
		return
	}
	run, err := a.OnceProduct(ctx, "live", scope)
	runOK(t, err)
	if run.Samples == 0 {
		t.Fatalf("no samples in the current window for %s/%s/%s (targets=%d, queried=%d)", scope, region, name, run.Targets, run.QueriedTargets)
	}
	if num(t, db, "SELECT count(*) FROM samples s JOIN requests r ON s.origin=r.id WHERE r.action='DescribeMetricData' AND r.http=200 AND r.status='ok'") == 0 {
		t.Fatal("no persisted samples with a successful BCM request as origin")
	}
	exposition := scrapeTest(t, a)
	for _, line := range strings.Split(exposition, "\n") {
		if strings.HasPrefix(line, "cloud_metric_value{") && strings.Contains(line, "scope="+strconv.Quote(scope)) && strings.Contains(line, "metric="+strconv.Quote(name)) {
			t.Logf("verified %s/%s: %d targets, %d observations", scope, name, run.Targets, run.Samples)
			return
		}
	}
	t.Fatal("no fresh sample for the selected product and metric at /metrics")
}

func newLiveHarness(t *testing.T, regions []string, productSettings string) *harness {
	t.Helper()
	credentials := "ak_env=\"BCE_ACCESS_KEY_ID\"\nsk_env=\"BCE_SECRET_ACCESS_KEY\"\ntoken_env=\"BCE_SESSION_TOKEN\""
	if file := os.Getenv("BCM_LIVE_CREDENTIAL_FILE"); file != "" {
		absolute, err := filepath.Abs(file)
		runOK(t, err)
		credentials = "credential_file=" + strconv.Quote(absolute)
	}
	encoded, err := json.Marshal(regions)
	runOK(t, err)
	dir := t.TempDir()
	file := filepath.Join(dir, "config.toml")
	raw := fmt.Sprintf(`[database]
driver="sqlite"
[storage]
path="live.db"
sample_days=40
[[accounts]]
id="live"
provider="baidu_bcm"
%s
regions=%s
%s
`, credentials, encoded, productSettings)
	runOK(t, os.WriteFile(file, []byte(raw), 0600))
	a, err := app.New(file)
	runOK(t, err)
	t.Cleanup(func() { a.Close() })
	db, err := sql.Open("sqlite", filepath.Join(dir, "live.db"))
	runOK(t, err)
	t.Cleanup(func() { db.Close() })
	return &harness{a, file, db}
}

// Scan the account-visible catalog once. The expected scopes come from the
// operator's inventory and only affect assertions, never what gets collected.
func TestBaiduLiveCatalog(t *testing.T) {
	if os.Getenv("BCM_LIVE_CATALOG") != "1" {
		t.Skip("set BCM_LIVE_CATALOG=1 for full account discovery and collection")
	}
	regions := strings.FieldsFunc(os.Getenv("BCM_LIVE_REGIONS"), func(r rune) bool { return r == ',' || r == ' ' })
	expected := strings.FieldsFunc(os.Getenv("BCM_LIVE_EXPECT_SCOPES"), func(r rune) bool { return r == ',' || r == ' ' })
	if len(expected) == 0 || len(regions) == 0 {
		t.Fatal("set BCM_LIVE_REGIONS and BCM_LIVE_EXPECT_SCOPES for active products")
	}
	for _, scope := range expected {
		if _, ok := baidu.Catalog.Products[scope]; !ok {
			t.Fatalf("unknown expected scope %q", scope)
		}
	}
	a := newLiveHarness(t, regions, "")
	ctx := t.Context()
	if deadline, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(-5*time.Second))
		defer cancel()
	}
	runErr := a.Once(ctx)
	// A partial run must print coverage before returning its error.
	summarizeLiveCatalog(t, a.db, expected)
	runOK(t, runErr)
}

func summarizeLiveCatalog(t *testing.T, db *sql.DB, expected []string) {
	t.Helper()
	rows, err := db.Query(`SELECT json_extract(catalog,'$.Scope'),state,count(*) FROM coverage GROUP BY 1,2 ORDER BY 1,2`)
	runOK(t, err)
	defer rows.Close()
	states := map[string][]string{}
	for rows.Next() {
		var scope, state string
		var n int
		runOK(t, rows.Scan(&scope, &state, &n))
		states[scope] = append(states[scope], fmt.Sprintf("%s=%d", state, n))
	}
	runOK(t, rows.Err())
	runOK(t, rows.Close())
	pointsByScope := map[string]int64{}
	samples, err := db.Query(`SELECT json_extract(se.labels,'$.scope'),count(*) FROM samples s JOIN series se ON se.id=s.series
JOIN requests r ON r.id=s.origin WHERE r.http=200 AND r.status='ok' AND r.action='DescribeMetricData' GROUP BY 1`)
	runOK(t, err)
	defer samples.Close()
	for samples.Next() {
		var scope string
		var n int64
		runOK(t, samples.Scan(&scope, &n))
		pointsByScope[scope] = n
	}
	runOK(t, samples.Err())
	for _, scope := range slices.Sorted(maps.Keys(baidu.Catalog.Products)) {
		points := pointsByScope[scope]
		state := strings.Join(states[scope], " ")
		if state == "" {
			state = "no catalog record"
		}
		t.Logf("%s  archived_points=%d  %s", scope, points, state)
		if slices.Contains(expected, scope) && points == 0 {
			t.Errorf("expected active product %s has no traceable samples", scope)
		}
	}
}
