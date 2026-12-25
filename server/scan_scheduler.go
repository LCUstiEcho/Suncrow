package server

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/notify"
	"github.com/LCUstiEcho/suncrow/scan"
)

// ScanScheduleScheduler is independent from the agent trigger Scheduler. It
// must keep running when there are no agent triggers at all.
type ScanScheduleScheduler struct {
	s          *Server
	tick       time.Duration
	lastHealth time.Time
}

func newScanScheduleScheduler(s *Server) *ScanScheduleScheduler {
	return &ScanScheduleScheduler{s: s, tick: 5 * time.Second}
}

func (sc *ScanScheduleScheduler) Run(ctx context.Context) {
	store := sc.s.scanStore()
	if store == nil {
		return
	}
	t := time.NewTicker(sc.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := store.ProcessDueScanSchedules(time.Now(), 10); err != nil {
				log.Printf("[scan-scheduler] tick: %v", err)
			} else if n > 0 {
				log.Printf("[scan-scheduler] fired %d job(s)", n)
			}
			sc.s.runDueScanMaintenance(time.Now())
			offline, err := store.ReapScanLeasesWithOffline()
			if err != nil {
				log.Printf("[scan-scheduler] reap leases: %v", err)
			} else if len(offline) > 0 {
				sc.notifyOfflineNodes(ctx, offline)
			}
			if sc.lastHealth.IsZero() || time.Since(sc.lastHealth) >= 30*time.Second {
				sc.lastHealth = time.Now()
				sc.checkNodeHealth(ctx, store)
				sc.expireNodeCommands(ctx, store)
			}
		}
	}
}

// checkNodeHealth compares remote nodes with the control-plane build and turns
// observed resource pressure into deduplicated alerts. Alerts open once per
// episode and close with a recovery event.
func (sc *ScanScheduleScheduler) checkNodeHealth(ctx context.Context, store *db.ScanStore) {
	nodes, err := store.ListScanNodes(false)
	if err != nil {
		log.Printf("[scan-scheduler] node health: %v", err)
		return
	}
	autoUpgrade := sc.s.scanAutoUpgradeConfig(store)
	for i := range nodes {
		node := &nodes[i]
		health := scan.EvaluateNodeHealth(node, BuildVersion)
		executable := node.Status == scan.NodeStatusOnline || node.Status == scan.NodeStatusDegraded
		enabled := node.DesiredState == scan.NodeDesiredActive || node.DesiredState == scan.NodeDesiredDraining

		if node.Kind == scan.NodeKindRemote && executable && enabled {
			if health.VersionDrift {
				sc.maybeAutoUpgradeNode(store, node, health, autoUpgrade)
				summary := fmt.Sprintf("Node is running %s; the control plane expects %s. Use Upgrade to pin the reviewed image digest.",
					displayVersion(node.Version), displayVersion(health.ExpectedVersion))
				if autoUpgrade.Enabled && autoUpgrade.Ready {
					summary = fmt.Sprintf("Node is running %s; the control plane expects %s. Automatic upgrade runs when the node is idle, keeps it in maintenance while replacing, then resumes it after the new build reports back.",
						displayVersion(node.Version), displayVersion(health.ExpectedVersion))
				}
				sc.openNodeAlert(ctx, store, node, "version_drift", node.Version,
					fmt.Sprintf("Scan node build drift: %s", node.Name),
					summary,
					"version_drift")
			} else if resolved, err := store.ResolveScanNodeAlert(node.ID, "version_drift"); err != nil {
				log.Printf("[scan-scheduler] resolve drift node=%d: %v", node.ID, err)
			} else if resolved {
				_ = store.AddScanNodeEvent(node.ID, "version_recovered", "node now matches the control-plane build")
			}
		}

		if executable && enabled {
			switch health.ResourceState {
			case scan.ResourceStateCritical, scan.ResourceStateWarning:
				detail := strings.Join(health.ResourceWarnings, ",")
				sc.openNodeAlert(ctx, store, node, "resource_pressure", detail,
					fmt.Sprintf("Scan node resource pressure: %s", node.Name),
					fmt.Sprintf("%s. Effective concurrency is %d of %d configured.",
						resourceSummary(health), health.EffectiveConcurrency, health.ConfiguredConcurrency),
					"resource_pressure")
			case scan.ResourceStateOK:
				if resolved, err := store.ResolveScanNodeAlert(node.ID, "resource_pressure"); err != nil {
					log.Printf("[scan-scheduler] resolve resource node=%d: %v", node.ID, err)
				} else if resolved {
					_ = store.AddScanNodeEvent(node.ID, "resource_recovered", "CPU, memory, disk and network pressure cleared")
				}
			}
		}
	}
}

func (sc *ScanScheduleScheduler) openNodeAlert(ctx context.Context, store *db.ScanStore, node *scan.Node, kind, detail, headline, summary, event string) {
	created, first, err := store.UpsertScanNodeAlert(node.ID, kind, detail)
	if err != nil {
		log.Printf("[scan-scheduler] alert node=%d kind=%s: %v", node.ID, kind, err)
		return
	}
	if !created {
		return
	}
	if err := store.AddScanNodeEvent(node.ID, event, summary); err != nil {
		log.Printf("[scan-scheduler] event node=%d kind=%s: %v", node.ID, kind, err)
	}
	base := notifyPublicBaseURL(sc.s.m.PG())
	detailURL := ""
	if base != "" {
		detailURL = base + "/scan/nodes"
	}
	snap := notify.Snapshot{
		Kind:      notify.EventScanNodeHealth,
		Headline:  headline,
		Summary:   summary,
		DetailURL: detailURL,
		NodeID:    node.ID,
		NodeName:  node.Name,
	}
	dedupe := fmt.Sprintf("scan_node_alert:%d:%s:%d", node.ID, kind, first.Unix())
	if _, _, err := sc.s.m.PG().AddNotificationEventDeduped(ctx, notify.EventScanNodeHealth, 0, snap, dedupe); err != nil {
		log.Printf("[scan-scheduler] alert notify node=%d kind=%s: %v", node.ID, kind, err)
	}
}

func (sc *ScanScheduleScheduler) expireNodeCommands(ctx context.Context, store *db.ScanStore) {
	expired, err := store.ExpireScanNodeCommands(10 * time.Minute)
	if err != nil {
		log.Printf("[scan-scheduler] expire node commands: %v", err)
		return
	}
	base := notifyPublicBaseURL(sc.s.m.PG())
	detailURL := ""
	if base != "" {
		detailURL = base + "/scan/nodes"
	}
	for _, cmd := range expired {
		snap := notify.Snapshot{
			Kind:      notify.EventScanNodeHealth,
			Headline:  fmt.Sprintf("Scan node upgrade timed out: node #%d", cmd.NodeID),
			Summary:   "The node did not report the target version within ten minutes. Check its container runtime and the pinned image digest.",
			DetailURL: detailURL,
			NodeID:    cmd.NodeID,
		}
		if _, _, err := sc.s.m.PG().AddNotificationEventDeduped(ctx, notify.EventScanNodeHealth, 0, snap,
			fmt.Sprintf("scan_node_command:%d:timeout", cmd.ID)); err != nil {
			log.Printf("[scan-scheduler] upgrade timeout notify command=%d: %v", cmd.ID, err)
		}
	}
}

func displayVersion(v string) string {
	if strings.TrimSpace(v) == "" {
		return "unknown"
	}
	return v
}

func resourceSummary(h scan.NodeHealth) string {
	if len(h.ResourceWarnings) == 0 {
		return "Resource pressure detected"
	}
	parts := make([]string, 0, len(h.ResourceWarnings))
	for _, warning := range h.ResourceWarnings {
		switch warning {
		case "cpu_pressure":
			parts = append(parts, fmt.Sprintf("CPU load high (%.2f on %d cores)", h.Load1, h.CPUCores))
		case "cpu_saturated":
			parts = append(parts, fmt.Sprintf("CPU saturated (%.2f on %d cores)", h.Load1, h.CPUCores))
		case "memory_pressure":
			parts = append(parts, fmt.Sprintf("memory low (%d%% available)", h.MemoryAvailablePct))
		case "memory_saturated":
			parts = append(parts, fmt.Sprintf("memory critical (%d%% available)", h.MemoryAvailablePct))
		case "disk_pressure":
			parts = append(parts, fmt.Sprintf("disk low (%d%% free)", h.DiskFreePct))
		case "disk_saturated":
			parts = append(parts, fmt.Sprintf("disk critical (%d%% free)", h.DiskFreePct))
		case "network_unavailable":
			parts = append(parts, "no usable network interface")
		default:
			parts = append(parts, warning)
		}
	}
	return strings.Join(parts, "; ")
}

func (sc *ScanScheduleScheduler) notifyOfflineNodes(ctx context.Context, nodes []scan.Node) {
	base := notifyPublicBaseURL(sc.s.m.PG())
	detailURL := ""
	if base != "" {
		detailURL = base + "/scan/nodes"
	}
	for _, node := range nodes {
		snap := notify.Snapshot{
			Kind:      notify.EventScanNodeOffline,
			Headline:  fmt.Sprintf("Scan node offline: %s", node.Name),
			Summary:   "The node stopped sending heartbeats and is no longer claimable. Check its process, token and network.",
			DetailURL: detailURL,
			NodeID:    node.ID,
			NodeName:  node.Name,
		}
		id, err := sc.s.m.PG().AddNotificationEvent(ctx, notify.EventScanNodeOffline, 0, snap)
		if err != nil {
			log.Printf("[scan-scheduler] offline alert node=%d: %v", node.ID, err)
			continue
		}
		log.Printf("[scan-scheduler] offline alert queued node=%d event=%d", node.ID, id)
	}
}
