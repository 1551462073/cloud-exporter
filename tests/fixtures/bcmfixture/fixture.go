package bcmfixture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/metric"
)

const AK = "fixture-access-key"
const SK = "fixture-secret-key"
const Token = "fixture-session-token"

type TransportFunc func(*http.Request) (*http.Response, error)

func (f TransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type Fixture struct {
	mu       sync.Mutex
	FailPage bool
	Offsets  []int
	Stamp    int64
	STS      int
}

func (f *Fixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	action := r.URL.Query().Get("action")
	if !strings.HasPrefix(r.Header.Get("Authorization"), "bce-auth-v1/") {
		return nil, fmt.Errorf("unsigned request")
	}
	status := 200
	out := map[string]any{"success": true, "code": "OK", "note": SK, "password": "redaction-check-private"}
	if r.URL.Hostname() == "sts.bj.baidubce.com" {
		f.STS++
		out = map[string]any{"accessKeyId": "role-key", "secretAccessKey": "role-secret", "sessionToken": "role-session", "expiration": time.Now().Add(time.Hour).UTC()}
	} else {
		var q struct {
			Scope, ResourceType, MetricName, DimensionKey, BeginDatetime, EndDatetime string
			Filters                                                                   []metric.Filter
			Offset, Limit                                                             int
		}
		if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
			return nil, e
		}
		if q.Scope == "BCE_UNLISTED" {
			return nil, fmt.Errorf("unexpected query for unlisted product")
		}
		switch action {
		case "DescribeResourceCatalogs":
			out["catalogs"] = []any{
				map[string]any{"scope": "BCE_CDN", "regions": []string{"global"}, "resources": []any{map[string]string{"resourceType": "Service"}}},
				map[string]any{"scope": "BCE_BCC", "resources": []any{map[string]string{"resourceType": "Node"}}},
				map[string]any{"scope": "BCE_UNLISTED", "resources": []any{map[string]string{"resourceType": "Future"}}},
			}
		case "DescribeMetricCatalogs":
			ids := []string{}
			if q.Scope == "BCE_BCC" {
				ids = []string{"ClusterId", "NodeId"}
			}
			out["catalogs"] = []any{map[string]any{"catalogs": []any{map[string]any{"metrics": []any{map[string]any{"name": "Busy", "resourceIdentifiers": ids, "period": 60, "periodUnit": "s", "unit": "%"}}}}}}
		case "DescribeDimensionValues":
			switch q.DimensionKey {
			case "ClusterId":
				if len(q.Filters) != 0 {
					return nil, fmt.Errorf("bad first filter")
				}
				out["values"] = []string{"cluster-1"}
			case "NodeId":
				if len(q.Filters) != 1 || q.Filters[0].Value != "cluster-1" {
					return nil, fmt.Errorf("bad second filter")
				}
				out["values"] = []string{"node-1"}
			default:
				return nil, fmt.Errorf("unknown dimension")
			}
		case "DescribeMetricData":
			if q.Limit != 100 || r.URL.Path != "/v3/bcm/query" {
				return nil, fmt.Errorf("bad query")
			}
			n := 1
			if q.Scope == "BCE_BCC" {
				n = 101
				if len(q.Filters) != 2 {
					return nil, fmt.Errorf("missing required IDs")
				}
				f.Offsets = append(f.Offsets, q.Offset)
			}
			if f.FailPage && q.Offset == 100 {
				status = 403
				out["success"] = false
				out["code"] = "Forbidden"
				break
			}
			rows := []any{}
			for i := q.Offset; i < min(q.Offset+q.Limit, n); i++ {
				rows = append(rows, map[string]any{"metricName": "Busy", "dimensions": []any{map[string]string{"key": "device", "value": fmt.Sprint(i)}},
					"dataPoints": []any{map[string]any{"timestamp": f.Stamp - 60000, "avg": 0}, map[string]any{"timestamp": f.Stamp, "avg": i}}})
			}
			out["timeseries"] = rows
		default:
			return nil, fmt.Errorf("bad action %s", action)
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{"X-Bce-Request-Id": []string{"request-1"}}, Body: io.NopCloser(bytes.NewReader(codec.JSON(out)))}, nil
}
