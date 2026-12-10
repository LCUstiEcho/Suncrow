package server

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

const scanAutoUpgradeDefaultCooldown = 30 * time.Minute

type scanAutoUpgradeSettings struct {
	Enabled         bool   `json:"enabled"`
	Ready           bool   `json:"ready"`
	TargetVersion   string `json:"target_version,omitempty"`
	CooldownSeconds int64  `json:"cooldown_seconds"`
	Image           string `json:"-"`
	Digest          string `json:"-"`
	Cooldown        time.Duration
}

// scanAutoUpgradeConfig is evaluated on every health tick. Explicit upgrade
// keys win; otherwise the same pinned engine image that the deploy script writes
// for workers is the node image. The enabled default keeps new installs
// hands-off, while SUNCROW_SCAN_NODE_AUTO_UPGRADE=0 keeps the manual button as
// the only path.
func (s *Server) scanAutoUpgradeConfig(store *db.ScanStore) scanAutoUpgradeSettings {
	out := scanAutoUpgradeSettings{
		Enabled:       scanAutoUpgradeEnabled(),
		TargetVersion: strings.TrimSpace(BuildVersion),
		Cooldown:      scanAutoUpgradeCooldown(),
	}
	out.Image = strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NODE_UPGRADE_IMAGE"))
	out.Digest = strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NODE_UPGRADE_DIGEST"))
	if out.Image == "" || out.Digest == "" {
		out.Image = strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ENGINE_IMAGE"))
		out.Digest = strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ENGINE_DIGEST"))
	}
	if (!upgradeImagePattern.MatchString(out.Image) || strings.Contains(out.Image, "@") ||
		!upgradeDigestPattern.MatchString(out.Digest)) && store != nil {
		if packs, err := store.ListScanEnginePacks(); err == nil {
			for _, pack := range packs {
				if pack.Enabled && upgradeImagePattern.MatchString(pack.Image) &&
					!strings.Contains(pack.Image, "@") && upgradeDigestPattern.MatchString(pack.ImageDigest) {
					out.Image = strings.TrimSpace(pack.Image)
					out.Digest = strings.TrimSpace(pack.ImageDigest)
					break
				}
			}
		}
	}
	out.Ready = out.Enabled && out.TargetVersion != "" &&
		upgradeImagePattern.MatchString(out.Image) && !strings.Contains(out.Image, "@") &&
		upgradeDigestPattern.MatchString(out.Digest)
	out.CooldownSeconds = int64(out.Cooldown / time.Second)
	return out
}

func scanAutoUpgradeEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NODE_AUTO_UPGRADE"))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

func scanAutoUpgradeCooldown() time.Duration {
	raw := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NODE_AUTO_UPGRADE_COOLDOWN"))
	if raw == "" {
		return scanAutoUpgradeDefaultCooldown
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return scanAutoUpgradeDefaultCooldown
	}
	return d
}

func (sc *ScanScheduleScheduler) maybeAutoUpgradeNode(store *db.ScanStore, node *scan.Node, health scan.NodeHealth, settings scanAutoUpgradeSettings) {
	if node == nil || node.Kind != scan.NodeKindRemote || node.DesiredState != scan.NodeDesiredActive ||
		(node.Status != scan.NodeStatusOnline && node.Status != scan.NodeStatusDegraded) ||
		!health.VersionDrift || !settings.Ready {
		return
	}
	cmd, created, err := store.QueueAutomaticScanNodeUpgrade(node.ID, settings.TargetVersion, settings.Image, settings.Digest, settings.Cooldown)
	if err != nil {
		log.Printf("[scan-scheduler] auto upgrade node=%d: %v", node.ID, err)
		return
	}
	if created {
		log.Printf("[scan-scheduler] auto upgrade queued node=%d command=%d target=%s", node.ID, cmd.ID, cmd.TargetVersion)
	}
}
