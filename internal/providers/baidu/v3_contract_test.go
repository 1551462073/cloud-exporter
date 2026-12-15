package baidu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
	"github.com/baidubce/bce-sdk-go/auth"
	bhttp "github.com/baidubce/bce-sdk-go/http"
)

// Rebuild the SDK signature from what actually arrived over HTTPS, including
// the host, URL parameters and temporary credential header.
func validWireSignature(r *http.Request) bool {
	date, err := time.Parse(time.RFC3339, r.Header.Get("x-bce-date"))
	if err != nil || r.TLS == nil || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("x-bce-security-token") != bcmfixture.Token {
		return false
	}
	params := map[string]string{}
	for key := range r.URL.Query() {
		params[key] = r.URL.Query().Get(key)
	}
	var wire bhttp.Request
	wire.SetMethod(r.Method)
	wire.SetUri(r.URL.Path)
	wire.SetParams(params)
	wire.SetHeaders(map[string]string{"Host": r.Host, "x-bce-date": r.Header.Get("x-bce-date"), "Content-Type": r.Header.Get("Content-Type")})
	cred := auth.BceCredentials{AccessKeyId: bcmfixture.AK, SecretAccessKey: bcmfixture.SK, SessionToken: bcmfixture.Token}
	(&auth.BceV1Signer{}).Sign(&wire, &cred, &auth.SignOptions{Timestamp: date.Unix(), ExpireSeconds: 1800, HeadersToSign: auth.DEFAULT_HEADERS_TO_SIGN})
	return wire.Header("Authorization") == r.Header.Get("Authorization")
}

func TestBCMV3HTTPSContract(t *testing.T) {
	b, store, cfg, _ := setupBCM(t)
	if b.endpoint("global") != "https://bcm.bj.baidubce.com" || b.endpoint("gz") != "https://bcm.gz.baidubce.com" {
		t.Fatal("incorrect public BCM endpoint")
	}
	ac := &cfg.Accounts[0]
	ac.Regions, ac.Statistics = []string{"gz"}, []string{"avg", "max"}
	ac.TokenEnv = "TEST_CONTRACT_SESSION"
	t.Setenv(ac.TokenEnv, bcmfixture.Token)
	start := time.Now().UTC().Truncate(time.Minute).Add(-5 * time.Minute)
	stamp := start.UnixMilli()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !validWireSignature(r) {
			http.Error(w, "invalid wire signature", 403)
			return
		}
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		action := r.URL.Query().Get("action")
		base := map[string]any{"scope": "BCE_BCC", "resourceType": "Instance"}
		path := "/v3/bcm"
		var response string
		switch action {
		case "DescribeResourceCatalogs":
			base = map[string]any{}
			response = `{"success":true,"catalogs":[{"scope":"BCE_APIGW","resources":[{"resourceType":"Group"}]},{"scope":"BCE_BCC","resources":[{"resourceType":"Instance"}]}]}`
		case "DescribeMetricCatalogs":
			response = `{"success":true,"catalogs":[{"name":"Gpu","metrics":null,"catalogs":[{"catalogs":null,"metrics":[{"name":"XGpuUsage","resourceIdentifiers":["InstanceId"],"metricDimensions":["gpu"],"unit":"%","period":60,"periodUnit":"s"}]}]}]}`
		case "DescribeDimensionValues", "DescribeMetricData":
			path += "/query"
			base["region"], base["metricName"] = "gz", "XGpuUsage"
			base["beginDatetime"], base["endDatetime"] = start.Format(time.RFC3339), start.Add(time.Minute).Format(time.RFC3339)
			if action == "DescribeDimensionValues" {
				base["dimensionKey"], base["filters"] = "InstanceId", []any{}
				response = `{"success":true,"values":["i-example"]}`
			} else {
				base["filters"] = []any{map[string]any{"key": "InstanceId", "op": "=", "value": "i-example"}}
				base["aggregationOverTime"], base["periodSeconds"] = []any{"avg", "max"}, float64(60)
				base["limit"], base["offset"] = float64(100), float64(0)
				response = fmt.Sprintf(`{"success":true,"timeseries":[{"metricName":"XGpuUsage","dimensions":[{"key":"instanceId","value":"i-example"},{"key":"gpu","value":"gpu0"}],"dataPoints":[{"timestamp":%d,"avg":0,"max":23},{"timestamp":%d,"avg":9}]}]}`, stamp, stamp+60000)
			}
		default:
			t.Errorf("unexpected action %q", action)
		}
		if r.URL.RawQuery != (url.Values{"action": {action}}).Encode() || r.URL.Path != path || !reflect.DeepEqual(got, base) {
			t.Errorf("unexpected %s URL/body: %s %v", action, r.URL, got)
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, response)
	}))
	defer api.Close()
	b.http = api.Client()
	b.endpoint = func(string) string { return api.URL }
	ctx := context.Background()
	var targets []metric.Target
	runOK(t, b.DiscoverProduct(ctx, *ac, "BCE_BCC", func(target metric.Target) error { targets = append(targets, target); return nil }))
	if len(targets) != 1 || targets[0].Name != "XGpuUsage" {
		t.Fatalf("unexpected targets: %+v", targets)
	}
	n, err := b.Fetch(ctx, targets[0], start.Unix(), start.Add(time.Minute).Unix(), nil)
	runOK(t, err)
	if n != 3 || num(t, store, "SELECT count(*) FROM samples JOIN requests ON samples.origin=requests.id WHERE requests.status='ok' AND action='DescribeMetricData'") != 3 {
		t.Fatal("missing data or request lineage")
	}
	if num(t, store, "SELECT count(*) FROM requests WHERE status='ok'") != 4 || num(t, store, "SELECT count(*) FROM samples WHERE ts=? AND value=0", stamp) != 1 {
		t.Fatal("unexpected request count, timestamp or zero handling")
	}
}

func TestBCMGatewayError(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
	}{
		{"SignatureEmpty", 400}, {"IamSignatureInvalid", 403},
	} {
		t.Run(tc.code, func(t *testing.T) {
			b, store, cfg, _ := setupBCM(t)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"code":%q,"requestId":"example-request-id"}`, tc.code)
			}))
			defer server.Close()
			b.endpoint = func(string) string { return server.URL }
			b.http = server.Client()
			_, _, err := b.call(context.Background(), cfg.Accounts[0], "bj", "DescribeResourceCatalogs", struct{}{}, nil)
			var api *apiError
			if !errors.As(err, &api) || api.CoverageState() != "denied" || !strings.Contains(err.Error(), "example-request-id") || num(t, store, "SELECT count(*) FROM requests WHERE code=? AND request_id='example-request-id' AND status='failed'", tc.code) != 1 {
				t.Fatalf("lost BCM gateway diagnostic: %v", err)
			}
		})
	}
}

func TestMixedMetricCatalogKeepsSupportedTargets(t *testing.T) {
	var catalog struct{ Catalogs []metricNode }
	runOK(t, json.Unmarshal([]byte(`{"catalogs":[{"metrics":[{"name":"First","period":1,"periodUnit":"m"},{"name":"Malformed","period":0,"periodUnit":"s"}],"catalogs":[{"metrics":[{"name":"Last","period":60,"periodUnit":"s"}]}]}]}`), &catalog))
	targets, err := collectNodes(catalog.Catalogs, metric.Target{Scope: "BCE_BCC", Kind: "Instance"}, []string{"bj"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Malformed") || len(targets) != 2 || targets[0].Name != "First" || targets[1].Name != "Last" || targets[0].Period != 60 || targets[1].Period != 60 {
		t.Fatalf("partial catalog targets=%v error=%v", targets, err)
	}
}
