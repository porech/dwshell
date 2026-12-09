package main

import (
	"context"
	"github.com/porech/dwshell/internal/update"
	"path/filepath"
	"testing"
)

func TestUpdatePreferencesCLI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	for _, args := range [][]string{{"--disable"}, {"--enable"}, {"--skip", "1.9.0"}, {"--reset-skip"}} {
		if code := runUpdate(context.Background(), append(args, "--config", path)); code != 0 {
			t.Fatal(args, code)
		}
	}
	p, err := update.Load(path + ".updates.json")
	if err != nil || p.Disabled || p.SkippedVersion != "" {
		t.Fatal(p, err)
	}
	for _, args := range [][]string{{"--skip", "invalid"}, {"--enable", "--disable"}, {"unexpected"}} {
		if code := runUpdate(context.Background(), append(args, "--config", path)); code == 0 {
			t.Fatal("accepted", args)
		}
	}
}
func TestUpdateNeverInterceptsNoninteractiveCommands(t *testing.T) {
	for _, cmd := range []string{"help", "version", "update", "list", "shell"} {
		if handled, _ := automaticUpdates(context.Background(), []string{cmd}, cmd); handled {
			t.Fatal(cmd)
		}
	}
}
