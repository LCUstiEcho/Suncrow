//go:build !unix

package db

import "os"

func protectScanNodeToken(path string) error {
	return os.Chmod(path, 0o600)
}
