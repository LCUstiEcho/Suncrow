package server

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/LCUstiEcho/suncrow/notify"
	"github.com/LCUstiEcho/suncrow/scan"
)

// ScanScheduleScheduler is independent from the agent trigger Scheduler. It
// must keep running when there are no agent triggers at all.
type ScanScheduleScheduler struct {
	s    *Server
	tick time.Duration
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
			offline, err := store.ReapScanLeasesWithOffline()
			if err != nil {
				log.Printf("[scan-scheduler] reap leases: %v", err)
			} else if len(offline) > 0 {
				sc.notifyOfflineNodes(ctx, offline)
			}
		}
	}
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
