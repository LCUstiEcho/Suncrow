package db

import "testing"

// resetScanJobs clears the scan queue before a lease/claim test. The shared
// test database can retain jobs from an interrupted run; leaving them queued
// makes ClaimScanWork return another test's work item.
func resetScanJobs(t *testing.T, d *DB) {
	t.Helper()
	if _, err := d.Exec(`DELETE FROM scan_jobs`); err != nil {
		t.Fatalf("reset scan jobs: %v", err)
	}
}

func resetScanSchedules(t *testing.T, d *DB) {
	t.Helper()
	resetScanJobs(t, d)
	if _, err := d.Exec(`DELETE FROM scan_schedules`); err != nil {
		t.Fatalf("reset scan schedules: %v", err)
	}
}
