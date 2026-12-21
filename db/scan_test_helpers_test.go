package db

import (
	"strings"
	"testing"
)

// requireScopedTestDatabase refuses destructive table-wide resets unless the
// connection points at this package's dedicated "*_db" test database.
func requireScopedTestDatabase(t *testing.T, d *DB) {
	t.Helper()
	var name string
	if err := d.QueryRow(`SELECT current_database()`).Scan(&name); err != nil {
		t.Fatalf("resolve current database: %v", err)
	}
	if !strings.HasSuffix(name, "_db") {
		t.Fatalf("refusing destructive scan reset on database %q: run tests against a *_db test database", name)
	}
}

// resetScanJobs clears the scan queue before a lease/claim test. The shared
// test database can retain jobs from an interrupted run; leaving them queued
// makes ClaimScanWork return another test's work item.
func resetScanJobs(t *testing.T, d *DB) {
	t.Helper()
	requireScopedTestDatabase(t, d)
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
