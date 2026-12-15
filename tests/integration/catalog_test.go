package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers/baidu"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

// Every registered scope sees the same metric name and resource ID. Losing the
// scope during discovery, normalization or delivery would collapse these series.
func TestFullCatalogPipeline(t *testing.T) {
	a, _, _ := setup(t)
	scopes := slices.Sorted(maps.Keys(baidu.Catalog.Products))
	regions := map[string]string{}
	var catalogs []any
	for _, scope := range scopes {
		product := map[string]any{"scope": scope, "resources": []any{map[string]string{"resourceType": "Instance"}}}
		regions[scope] = "gz"
		if scope == "BCE_CDN" {
			product["regions"] = []string{"global"}
			regions[scope] = "global"
		}
		catalogs = append(catalogs, product)
	}
	stamp := time.Now().UTC().Truncate(time.Minute).UnixMilli()
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	http.DefaultTransport = bcmfixture.TransportFunc(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		w := httptest.NewRecorder()
		if r.URL.Host == "127.0.0.1:9090" && r.URL.Path == "/api/v1/write" {
			if r.ContentLength <= 0 {
				return nil, fmt.Errorf("empty remote write request")
			}
			w.WriteHeader(http.StatusNoContent)
			return w.Result(), nil
		}
		if !strings.HasSuffix(r.URL.Hostname(), ".baidubce.com") || !strings.HasPrefix(r.Header.Get("Authorization"), "bce-auth-v1/") {
			return nil, fmt.Errorf("expected signed BCM request")
		}
		var q struct {
			Scope, ResourceType, Region, DimensionKey, MetricName string
			Filters                                               []metric.Filter
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		action := r.URL.Query().Get("action")
		if action != "DescribeResourceCatalogs" && (regions[q.Scope] == "" || q.ResourceType != "Instance") {
			return nil, fmt.Errorf("invalid resource for %s: %s/%s", action, q.Scope, q.ResourceType)
		}
		body := map[string]any{"success": true}
		switch action {
		case "DescribeResourceCatalogs":
			body["catalogs"] = catalogs
		case "DescribeMetricCatalogs":
			body["catalogs"] = []any{map[string]any{"metrics": []any{map[string]any{"name": "Load", "period": 60, "periodUnit": "s", "resourceIdentifiers": []string{"InstanceId"}}}}}
		case "DescribeDimensionValues", "DescribeMetricData":
			if q.Region != regions[q.Scope] || q.MetricName != "Load" {
				return nil, fmt.Errorf("wrong target %s/%s/%s", q.Scope, q.Region, q.MetricName)
			}
			if action == "DescribeDimensionValues" {
				if q.DimensionKey != "InstanceId" {
					return nil, fmt.Errorf("wrong identifier %s", q.DimensionKey)
				}
				body["values"] = []string{"shared-id"}
			} else {
				if !slices.Equal(q.Filters, []metric.Filter{{Key: "InstanceId", Op: "=", Value: "shared-id"}}) {
					return nil, fmt.Errorf("wrong filter for %s", q.Scope)
				}
				body["timeseries"] = []any{map[string]any{"metricName": "Load", "dataPoints": []any{map[string]any{"timestamp": stamp, "avg": 7}}}}
			}
		default:
			return nil, fmt.Errorf("unexpected action %s", action)
		}
		err := json.NewEncoder(w).Encode(body)
		return w.Result(), err
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runOK(t, a.Once(ctx))
	runOK(t, a.DrainOnce(ctx))
	exposition := scrapeTest(t, a)
	for _, scope := range scopes {
		if !strings.Contains(exposition, "scope="+strconv.Quote(scope)) {
			t.Fatalf("missing scrape series for %s", scope)
		}
	}
	want := int64(len(scopes))
	if got := num(t, a.db, "SELECT count(*) FROM requests WHERE status='ok'"); got != 1+3*want {
		t.Fatalf("signed requests=%d want=%d", got, 1+3*want)
	}
	for _, reason := range []string{"served", "acknowledged"} {
		got := num(t, a.db, `SELECT count(DISTINCT json_extract(se.labels,'$.scope')) FROM deliveries d
JOIN manifest_samples m ON m.manifest=d.manifest JOIN samples s ON s.id=m.sample
JOIN series se ON se.id=s.series JOIN requests r ON r.id=s.origin
WHERE d.reason=? AND r.action='DescribeMetricData' AND r.http=200 AND r.response IS NOT NULL AND s.ts=? AND s.value=7`, reason, stamp)
		if got != want {
			t.Fatalf("%s has %d of %d scopes with complete lineage", reason, got, want)
		}
	}
	summarizeLiveCatalog(t, a.db, scopes)
	t.Logf("%d simulated product scopes covered from discovery to audited scrape and push", want)
}
