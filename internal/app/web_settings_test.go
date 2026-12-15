package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

func TestWebOnlySetupSurvivesRestart(t *testing.T) {
	t.Chdir(t.TempDir())
	a, e := New("")
	runOK(t, e)
	defer a.Close()
	first := a.WebState()
	if len(first.Config.Accounts) != 0 {
		t.Fatal("expected empty first run")
	}
	save := func(change webui.Change) {
		t.Helper()
		change.Revision = a.WebState().Revision
		runOK(t, a.SaveWebSettings(change))
	}
	account := config.Account{Provider: "baidu_bcm", ID: "prod", Regions: []string{"bj"}}
	cred := webui.Credential{Mode: "inline", AccessKey: "test-web-access", SecretKey: "test-web-secret", SessionToken: "test-session-token"}
	save(webui.Change{Section: "accounts", Action: "create", ID: "prod", Account: &account, Credential: &cred})
	path := a.WebState().Config.Accounts[0].CredentialFile
	info, e := os.Stat(path)
	runOK(t, e)
	if info.Mode().Perm() != 0600 {
		t.Fatal("credential file is not private")
	}
	if !a.WebState().Overrides["accounts"] {
		t.Fatal("no account override")
	}
	account.Regions = []string{"gz"}
	save(webui.Change{Section: "accounts", Action: "update", ID: "prod", Account: &account, Credential: &webui.Credential{Mode: "keep"}})
	if a.WebState().Config.Accounts[0].CredentialFile != path {
		t.Fatal("unrelated edit replaced credential")
	}
	dest := config.Destination{ID: "prom", Type: "prometheus_remote_write", URL: "http://127.0.0.1:9090/api/v1/write"}
	save(webui.Change{Section: "outputs", Action: "create", ID: dest.ID, Output: &dest, Credential: &webui.Credential{Mode: "inline", Bearer: "test-bearer-token"}})
	storage := a.WebState().Config.Storage
	storage.StageHours = 36
	save(webui.Change{Section: "storage", Action: "update", Storage: &storage})
	c := a.WebState().Config.Collection
	c.Interval = 90
	save(webui.Change{Section: "collection", Action: "update", Collection: &c})
	var persisted []byte
	runOK(t, a.store.DB.QueryRow("SELECT settings FROM web_settings").Scan(&persisted))
	state, e := json.Marshal(a.WebState())
	runOK(t, e)
	for _, v := range []string{cred.AccessKey, cred.SecretKey, cred.SessionToken, "test-bearer-token"} {
		if bytes.Contains(state, []byte(v)) || bytes.Contains(persisted, []byte(v)) {
			t.Fatal("secret in view or database")
		}
	}
	if _, e = os.Stat("config.toml"); !os.IsNotExist(e) {
		t.Fatal("bootstrap file created")
	}
	runOK(t, a.Close())
	a, e = New("")
	runOK(t, e)
	defer a.Close()
	cfg := a.WebState().Config
	if cfg.Accounts[0].Regions[0] != "gz" || cfg.Storage.StageHours != 36 || cfg.Collection.Interval != 90 || len(cfg.Outputs) != 1 {
		t.Fatal("effective configuration lost")
	}
	after := a.WebState().Revision
	invalid := *cfg
	invalid.Collection.QPS = 0
	if e = a.SaveWebSettings(webui.Change{Revision: after, Section: "collection", Action: "update", Collection: &invalid.Collection}); e == nil || after != a.WebState().Revision {
		t.Fatal("rejected update modified configuration")
	}
	cred.SecretKey = "rotated-key"
	save(webui.Change{Section: "accounts", Action: "update", ID: "prod", Account: &account, Credential: &cred})
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("obsolete secret not released")
	}
	path = a.WebState().Config.Accounts[0].CredentialFile
	save(webui.Change{Section: "accounts", Action: "delete", ID: "prod"})
	if len(a.WebState().Config.Accounts) != 0 {
		t.Fatal("last account not removed")
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("managed secret not released on delete")
	}
	save(webui.Change{Section: "outputs", Action: "reset"})
	if a.WebState().Overrides["outputs"] || len(a.WebState().Config.Outputs) != 0 {
		t.Fatal("output reset failed")
	}
}

func TestWebOverridesAndFileChanges(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.toml")
	runOK(t, os.WriteFile(file, []byte("[collection]\nqps=20\n"), 0600))
	a, e := New(file)
	runOK(t, e)
	defer a.Close()
	first := a.WebState()
	c := first.Config.Collection
	c.QPS = 35
	change := webui.Change{Section: "collection", Action: "update", Collection: &c, Revision: first.Revision}
	runOK(t, a.SaveWebSettings(change))
	if !errors.Is(a.SaveWebSettings(change), webui.ErrConflict) {
		t.Fatal("stale write accepted")
	}
	original, err := os.ReadFile(file)
	runOK(t, err)
	if string(original) != "[collection]\nqps=20\n" {
		t.Fatal("web edit overwrote bootstrap file")
	}
	change.Revision = a.WebState().Revision
	runOK(t, os.WriteFile(file, []byte("[collection]\nqps=25\n[storage]\nraw_days=14\n"), 0600))
	if !errors.Is(a.SaveWebSettings(change), webui.ErrConflict) {
		t.Fatal("external edit missed")
	}
	runOK(t, a.Reload())
	v := a.WebState()
	if v.Config.Collection.QPS != 35 || v.Config.Storage.RawDays != 14 {
		t.Fatal("wrong precedence")
	}
	runOK(t, a.SaveWebSettings(webui.Change{Section: "collection", Action: "reset", Revision: v.Revision}))
	if a.WebState().Config.Collection.QPS != 25 {
		t.Fatal("reset did not use latest file")
	}
	// Fail account validation after the inline secret has been staged.
	bad := config.Account{ID: "bad", Provider: "baidu_bcm", Regions: []string{"invalid region!"}}
	e = a.SaveWebSettings(webui.Change{Revision: a.WebState().Revision, Section: "accounts", Action: "create", ID: "bad", Account: &bad, Credential: &webui.Credential{Mode: "inline", AccessKey: "invalid-ak", SecretKey: "invalid-sk"}})
	if e == nil {
		t.Fatal("invalid account accepted")
	}
	entries, e := os.ReadDir(filepath.Join(a.adminDir(), "secrets"))
	runOK(t, e)
	if len(entries) != 0 {
		t.Fatal("failed transaction leaked a credential file")
	}
}

func TestResetPreservesExternalCredential(t *testing.T) {
	a, _, _ := setup(t)
	dir := filepath.Join(a.adminDir(), "secrets")
	runOK(t, os.MkdirAll(dir, 0700))
	path := filepath.Join(dir, "bcm-operator")
	runOK(t, os.WriteFile(path, []byte(`{"accessKeyId":"test","secretAccessKey":"test"}`), 0600))
	ac := config.Account{ID: "other", Provider: "baidu_bcm", CredentialFile: path, Regions: []string{"bj"}}
	runOK(t, a.SaveWebSettings(webui.Change{Revision: a.WebState().Revision, Section: "accounts", Action: "create", ID: ac.ID, Account: &ac, Credential: &webui.Credential{Mode: "file"}}))
	runOK(t, a.SaveWebSettings(webui.Change{Revision: a.WebState().Revision, Section: "accounts", Action: "reset"}))
	if _, e := os.Stat(path); e != nil {
		t.Fatal("operator-supplied credential file removed")
	}
}
