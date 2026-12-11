//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows"
)

func secureAgentDataDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return fmt.Errorf("agent data directory is empty")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return fmt.Errorf("agent data directory ACL requires an elevated process; rerun in an Administrator terminal")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create agent data directory: %w", err)
	}
	out, err := exec.Command(
		"icacls", dir,
		"/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F",
		"/T",
	).CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}
