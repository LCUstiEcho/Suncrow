package server

import (
	"context"
	"log"
	"time"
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
			if err := store.ReapScanLeases(); err != nil {
				log.Printf("[scan-scheduler] reap leases: %v", err)
			}
		}
	}
}
