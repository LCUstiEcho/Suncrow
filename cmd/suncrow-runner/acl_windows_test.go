//go:build windows

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestSecureAgentDataDirRequiresElevation(t *testing.T) {
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("process is elevated")
	}
	err := secureAgentDataDir(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "Administrator") {
		t.Fatalf("error = %v, want an Administrator elevation hint", err)
	}
}

func TestSecureAgentDataDirRestrictsDACL(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("requires an elevated process to read the tightened ACL")
	}
	dir := filepath.Join(t.TempDir(), "agent")
	if err := secureAgentDataDir(dir); err != nil {
		t.Fatalf("secureAgentDataDir: %v", err)
	}
	sd, err := windows.GetNamedSecurityInfo(
		dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL: %v", err)
	}
	if dacl == nil {
		t.Fatal("secured directory has no DACL")
	}
	seen := map[string]bool{}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatalf("GetAce(%d): %v", i, err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		seen[sid.String()] = true
	}
	for _, sid := range []string{"S-1-5-18", "S-1-5-32-544"} {
		if !seen[sid] {
			t.Fatalf("DACL is missing %s: %v", sid, seen)
		}
	}
}
