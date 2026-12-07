//go:build !unix

package sandbox

import (
	"io/fs"
	"os"
)

func taskFSHardLinkCount(fs.FileInfo) uint64 { return 0 }

func chownTaskFSFile(*os.File) {}
