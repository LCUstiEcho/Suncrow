//go:build unix

package db

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const defaultScanNodeFileID = 65532

// protectScanNodeToken keeps the local node token readable only by the node
// UID. The control plane runs as root in the compose deployment, while the
// node runs as 65532; a root-owned 0600 file survives container recreation but
// is unreadable to the node. Non-root local deployments keep their own UID and
// mode.
func protectScanNodeToken(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return nil
	}
	uid, err := scanNodeFileID("SUNCROW_SCAN_NODE_UID")
	if err != nil {
		return err
	}
	gid, err := scanNodeFileID("SUNCROW_SCAN_NODE_GID")
	if err != nil {
		return err
	}
	if err := os.Chown(path, uid, gid); err != nil {
		return fmt.Errorf("chown scan node token: %w", err)
	}
	return nil
}

func scanNodeFileID(key string) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defaultScanNodeFileID, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", key)
	}
	return n, nil
}
