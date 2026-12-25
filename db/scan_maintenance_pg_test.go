package db

import (
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanMaintenanceScheduleLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.Scans()

	item, err := store.GetScanMaintenanceSchedule(scan.MaintenanceKeyAutoScreenshot)
	if err != nil {
		t.Fatalf("seeded maintenance schedule: %v", err)
	}
	if item.NodePlacement != scan.NodePlacementAuto || item.AllowRemoteOverflow || item.PinnedNodeID != nil {
		t.Fatalf("seeded maintenance placement = %+v", item)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`UPDATE scan_maintenance_schedules
SET enabled=$2, cron_expr=$3, timezone=$4, next_run_at=$5,
    node_placement=$6, pinned_node_id=$7, allow_remote_overflow=$8
WHERE key=$1`, item.Key, item.Enabled, item.CronExpr, item.Timezone, item.NextRunAt,
			item.NodePlacement, item.PinnedNodeID, item.AllowRemoteOverflow)
	})

	disabled := false
	if _, err := store.UpdateScanMaintenanceSchedule(item.Key, UpdateScanMaintenanceReq{Enabled: &disabled, UpdatedBy: "test"}); err != nil {
		t.Fatal(err)
	}
	paused, err := store.GetScanMaintenanceSchedule(item.Key)
	if err != nil {
		t.Fatal(err)
	}
	if paused.Enabled || paused.NextRunAt != nil {
		t.Fatalf("paused schedule still runnable: %+v", paused)
	}

	enabled := true
	cron := "*/15 * * * *"
	timezone := "UTC"
	remoteOptimized := scan.NodePlacementRemoteOptimized
	updated, err := store.UpdateScanMaintenanceSchedule(item.Key, UpdateScanMaintenanceReq{
		Enabled: &enabled, CronExpr: &cron, Timezone: &timezone,
		NodePlacement: &remoteOptimized, UpdatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Enabled || updated.CronExpr != cron || updated.Timezone != timezone ||
		updated.NodePlacement != remoteOptimized || updated.NextRunAt == nil {
		t.Fatalf("updated schedule = %+v", updated)
	}

	localFirst := scan.NodePlacementLocalFirst
	overflow := true
	updated, err = store.UpdateScanMaintenanceSchedule(item.Key, UpdateScanMaintenanceReq{
		NodePlacement: &localFirst, AllowRemoteOverflow: &overflow, UpdatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.NodePlacement != localFirst || !updated.AllowRemoteOverflow {
		t.Fatalf("local_first placement = %+v", updated)
	}

	auto := scan.NodePlacementAuto
	updated, err = store.UpdateScanMaintenanceSchedule(item.Key, UpdateScanMaintenanceReq{
		NodePlacement: &auto, UpdatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.NodePlacement != auto || updated.AllowRemoteOverflow {
		t.Fatalf("auto placement did not clear overflow = %+v", updated)
	}

	invalid := "remote"
	if _, err := store.UpdateScanMaintenanceSchedule(item.Key, UpdateScanMaintenanceReq{
		NodePlacement: &invalid, UpdatedBy: "test",
	}); err == nil {
		t.Fatal("invalid node_placement was accepted")
	}
	pinned := scan.NodePlacementPinned
	if _, err := store.UpdateScanMaintenanceSchedule(item.Key, UpdateScanMaintenanceReq{
		NodePlacement: &pinned, UpdatedBy: "test",
	}); err == nil {
		t.Fatal("pinned placement without pinned_node_id was accepted")
	}
	if _, err := store.UpdateScanMaintenanceSchedule(item.Key, UpdateScanMaintenanceReq{
		AllowRemoteOverflow: &overflow, UpdatedBy: "test",
	}); err == nil {
		t.Fatal("overflow with non-local_first placement was accepted")
	}

	if _, err := d.Exec(`UPDATE scan_maintenance_schedules SET next_run_at=now()-interval '1 minute' WHERE key=$1`, item.Key); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	due, err := store.ClaimDueScanMaintenanceSchedules(now, 4)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range due {
		if candidate.Key == item.Key {
			found = true
		}
	}
	if !found {
		t.Fatalf("due schedule not claimed: %+v", due)
	}
	again, err := store.ClaimDueScanMaintenanceSchedules(now, 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range again {
		if candidate.Key == item.Key {
			t.Fatalf("schedule claimed twice before its next slot: %+v", candidate)
		}
	}
	if err := store.RecordScanMaintenanceRun(item.Key, scan.MaintenanceStatusOK, "queued 1 job(s)", 1, now); err != nil {
		t.Fatal(err)
	}
	recorded, err := store.GetScanMaintenanceSchedule(item.Key)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.LastStatus != scan.MaintenanceStatusOK || recorded.LastJobs != 1 || recorded.LastRunAt == nil || recorded.LastMessage != "queued 1 job(s)" {
		t.Fatalf("recorded run = %+v", recorded)
	}
}
