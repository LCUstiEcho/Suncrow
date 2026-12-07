//go:build unix

package sandbox

import (
	"io/fs"
	"os"
	"syscall"
)

func taskFSHardLinkCount(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 0
}

func chownTaskFSFile(f *os.File) {
	if f == nil {
		return
	}
	_ = f.Chown(WorkerUID, WorkerGID)
}
