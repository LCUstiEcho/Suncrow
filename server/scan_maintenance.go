package server

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

// scanMaintenanceRunMu serialises built-in maintenance passes. The scheduler
// and the operator's run-now endpoint share it so the same collector cannot
// claim candidates twice at the same moment.
var scanMaintenanceRunMu sync.Mutex

type scanMaintenanceResult struct {
	Jobs    int    `json:"jobs"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// runDueScanMaintenance executes every built-in maintenance schedule whose
// next_run_at has arrived. Called from the scan schedule scheduler tick.
func (s *Server) runDueScanMaintenance(now time.Time) {
	store := s.scanStore()
	if store == nil {
		return
	}
	if !scanMaintenanceRunMu.TryLock() {
		return
	}
	defer scanMaintenanceRunMu.Unlock()
	due, err := store.ClaimDueScanMaintenanceSchedules(now, 4)
	if err != nil {
		log.Printf("[scan-maintenance] claim: %v", err)
		return
	}
	for _, policy := range due {
		s.executeScanMaintenance(store, policy, false)
	}
}

// triggerScanMaintenance runs one pass immediately without moving the next
// scheduled time, matching a normal schedule's "run now" semantics.
func (s *Server) triggerScanMaintenance(key string) (scanMaintenanceResult, error) {
	store := s.scanStore()
	if store == nil {
		return scanMaintenanceResult{}, errors.New("database unavailable")
	}
	policy, err := store.GetScanMaintenanceSchedule(key)
	if err != nil {
		return scanMaintenanceResult{}, err
	}
	if !scanMaintenanceRunMu.TryLock() {
		return scanMaintenanceResult{}, errors.New("another maintenance run is already in progress; try again shortly")
	}
	defer scanMaintenanceRunMu.Unlock()
	return s.executeScanMaintenance(store, *policy, true), nil
}

func (s *Server) executeScanMaintenance(store *db.ScanStore, policy scan.MaintenanceSchedule, manual bool) scanMaintenanceResult {
	var (
		jobs    int
		message string
		err     error
	)
	switch policy.Key {
	case scan.MaintenanceKeyAutoScreenshot:
		jobs, message, err = s.collectMissingScreenshots()
	case scan.MaintenanceKeyAssetRefresh:
		jobs, message, err = s.collectAssetProbes()
	default:
		err = fmt.Errorf("unknown maintenance workflow %q", policy.Key)
	}
	status := scan.MaintenanceStatusOK
	if err != nil {
		status = scan.MaintenanceStatusFailed
		message = err.Error()
	}
	if message == "" {
		message = "completed"
	}
	if manual {
		message = "manual run: " + message
	}
	if recordErr := store.RecordScanMaintenanceRun(policy.Key, status, message, jobs, time.Now()); recordErr != nil {
		log.Printf("[scan-maintenance] record %s: %v", policy.Key, recordErr)
	}
	log.Printf("[scan-maintenance] %s status=%s jobs=%d %s", policy.Key, status, jobs, message)
	return scanMaintenanceResult{Jobs: jobs, Status: status, Message: message}
}
