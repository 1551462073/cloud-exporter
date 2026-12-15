package app

import (
	"os"
	"strings"
	"testing"

	"github.com/1551462073/cloud-exporter/tests/fixtures/bcmfixture"
)

func TestHotReload(t *testing.T) {
	a, _, cfg := setup(t)
	old := a.active.Load()
	write := func(s string) { runOK(t, os.WriteFile(a.file, []byte(s), 0600)) }
	write(strings.ReplaceAll(cfg, "qps=5000", "qps=0"))
	if a.Reload() == nil || a.active.Load() != old {
		t.Fatal("invalid config installed")
	}
	write(strings.ReplaceAll(cfg, `path="data/db"`, `path="bad"`))
	if a.Reload() == nil || a.active.Load() != old {
		t.Fatal("changed DB")
	}
	write(strings.ReplaceAll(cfg, "qps=5000", "qps=15"))
	runOK(t, a.Reload())
	if a.active.Load().cfg.Collection.QPS != 15 {
		t.Fatal("not reloaded")
	}
}
func TestReloadRetriesNewCredentialReference(t *testing.T) {
	a, _, cfg := setup(t)
	old := a.active.Load()
	key := "TEST_BCM_RELOAD_KEY"
	t.Setenv(key, "")
	next := strings.Replace(cfg, "TEST_BCE_AK", key, 1)
	runOK(t, os.WriteFile(a.file, []byte(next), 0600))
	if a.Reload() == nil || a.active.Load() != old {
		t.Fatal("accepted missing credential")
	}
	t.Setenv(key, bcmfixture.AK)
	runOK(t, a.Reload())
	if a.active.Load() == old {
		t.Fatal("failed to retry unchanged file after credential became available")
	}
}
