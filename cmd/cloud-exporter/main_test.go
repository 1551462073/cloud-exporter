package main

import (
	"os"
	"testing"
)

func TestConflictingModesCannotReportSuccessOrOpenStore(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"--once", "--check-config"}, {"--retry-batch", "2", "--replay", "1"}, {"--check-config", "--replay", "1"},
		{"--retry-batch", "0"}, {"--replay", "-1"}, {"--once", "unexpected"},
	} {
		if err := run(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	if err := run([]string{"--check-config"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("data"); !os.IsNotExist(err) {
		t.Fatal("validation opened the store")
	}
}
