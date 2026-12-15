package bcmfixture

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const ConfigTOML = `[storage]
path="data/db"
compress_bytes=32
[collection]
delay=0
qps=5000
[[accounts]]
provider="baidu_bcm"
id="test"
ak_env="TEST_BCE_AK"
sk_env="TEST_BCE_SK"
token_env="TEST_BCE_TOKEN"
regions=["gz"]
[[outputs]]
type="prometheus_remote_write"
id="dest"
url="http://127.0.0.1:9090/api/v1/write"
`

// Prepare writes a temporary configuration and directs only BCE hosts to the fixture.
func Prepare(t *testing.T) (string, *Fixture) {
	t.Helper()
	for k, v := range map[string]string{"TEST_BCE_AK": AK, "TEST_BCE_SK": SK, "TEST_BCE_TOKEN": Token} {
		t.Setenv(k, v)
	}

	file := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(file, []byte(ConfigTOML), 0600); err != nil {
		t.Fatal(err)
	}
	f := &Fixture{Stamp: time.Now().UTC().Truncate(time.Minute).UnixMilli()}
	original := http.DefaultTransport
	http.DefaultTransport = TransportFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Hostname(), ".baidubce.com") {
			return f.RoundTrip(r)
		}
		return original.RoundTrip(r)
	})
	t.Cleanup(func() { http.DefaultTransport = original })

	return file, f
}
