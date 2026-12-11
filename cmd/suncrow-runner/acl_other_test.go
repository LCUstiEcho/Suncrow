//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecureAgentDataDirRestrictsMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent")
	if err := secureAgentDataDir(dir); err != nil {
		t.Fatalf("secureAgentDataDir: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("directory mode = %o, want no group/other access", perm)
	}
}

func TestSecureAgentDataDirRejectsEmptyPath(t *testing.T) {
	if err := secureAgentDataDir(" "); err == nil {
		t.Fatal("expected an empty data directory error")
	}
}
