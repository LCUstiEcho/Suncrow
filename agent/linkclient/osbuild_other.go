//go:build !windows

package linkclient

import (
	"os"
	"runtime"
	"strings"
)

// OSBuild reports the Linux kernel release when available.
func OSBuild() string {
	if runtime.GOOS == "linux" {
		if raw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
			return strings.TrimSpace(string(raw))
		}
	}
	return runtime.GOOS
}
