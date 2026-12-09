//go:build unix

package main

import (
	"fmt"
	"os"
	"syscall"
)

func socketGID(info os.FileInfo) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d", stat.Gid)
	}
	return ""
}
