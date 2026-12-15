package baidu

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func TestStoragePressureRecovery(t *testing.T) {
	b, s, c, _ := setupBCM(t)
	c.Storage.MaxMiB = 1
	sent := 0
	b.http.Transport = bcmfixture.TransportFunc(func(*http.Request) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"success":true,"catalogs":[]}`))}, nil
	})
	// Incompressible input is unnecessary for this check. Insert occupied SQL pages directly.
	_, err := s.DB.Exec("INSERT INTO requests(started,provider,account,region,action,route,retry,response) VALUES(0,'test','test','bj','test','/',0,zeroblob(2500000))")
	runOK(t, err)
	request := func() error {
		_, _, err := b.call(context.Background(), c.Accounts[0], "bj", "DescribeResourceCatalogs", struct{}{}, nil)
		return err
	}
	if request() == nil || sent != 0 {
		t.Fatal("cloud call at capacity")
	}
	runOK(t, s.Clean(c.Storage, time.Now().Unix()))
	runOK(t, request())
	if sent != 1 {
		t.Fatal("collection did not resume")
	}
}
