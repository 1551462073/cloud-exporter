package baidu

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/storage/sqlite"
	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func setupBCM(t *testing.T) (*BCM, *sqlite.Store, *config.Config, *bcmfixture.Fixture) {
	t.Helper()
	t.Setenv("BCM_TEST_AK", bcmfixture.AK)
	t.Setenv("BCM_TEST_SK", bcmfixture.SK)
	cfg := &config.Config{Accounts: []config.Account{{ID: "test", Provider: "baidu_bcm", AKEnv: "BCM_TEST_AK", SKEnv: "BCM_TEST_SK"}}, Collection: config.CollectionConfig{QPS: 5000}, Storage: config.StorageConfig{MaxMiB: 4096, RawDays: 7, AuditDays: 30, SampleDays: 30, StageHours: 24}}
	store, e := sqlite.Open(filepath.Join(t.TempDir(), "db"))
	runOK(t, e)
	t.Cleanup(func() { store.Close() })
	fixture := &bcmfixture.Fixture{}
	return New(cfg, store, &http.Client{Transport: fixture}), store, cfg, fixture
}

func num(t *testing.T, s *sqlite.Store, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if e := s.DB.QueryRow(q, args...).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func runOK(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func TestRoleCredentialsAndFileRotation(t *testing.T) {
	b, s, cfg, f := setupBCM(t)
	ac := cfg.Accounts[0]
	ac.Role = "owner/monitor"
	for range 2 {
		c, e := b.credentials(context.Background(), ac)
		runOK(t, e)
		if c.AccessKeyID != "role-key" {
			t.Fatal("STS")
		}
	}
	if f.STS != 1 || num(t, s, "SELECT count(*) FROM requests WHERE action='AssumeRole' AND raw_bytes=0") != 1 {
		t.Fatal("STS refresh/cache")
	}
	file := filepath.Join(t.TempDir(), "credentials.json")
	ac.CredentialFile = file
	ac.Role = ""
	for i := range 2 {
		key := "rotated-" + strconv.Itoa(i)
		runOK(t, os.WriteFile(file, codec.JSON(identity{AccessKeyID: key, Secret: "only-in-file"}), 0600))
		c, e := baseCredentials(ac)
		runOK(t, e)
		if c.AccessKeyID != key {
			t.Fatal("not rotated")
		}
	}
	runOK(t, os.Chmod(file, 0644))
	if _, e := baseCredentials(ac); e == nil {
		t.Fatal("accepted public credential file")
	}
}

func TestRedactDimensions(t *testing.T) {
	raw := safeJSON([]byte(`{"name":"PasswordFailures","dimensions":[{"key":"token","value":"private-value"}]}`), nil)
	if !bytes.Contains(raw, []byte("PasswordFailures")) || bytes.Contains(raw, []byte("private-value")) {
		t.Fatal("incorrect redaction")
	}
}
