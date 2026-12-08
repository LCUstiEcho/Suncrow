package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanScheduleFiresOnceAndPolicy(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanSchedules(t, d)
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("sched-%d.example.com", suffix)

	sc, err := store.CreateScanSchedule(CreateScanScheduleReq{
		Name:          "schedule-test",
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":[%q]}`, root)),
		NodePlacement: scan.NodePlacementLocalOnly,
		CronExpr:      "* * * * *",
		Timezone:      "UTC",
		Enabled:       true,
		GraceSeconds:  7200,
		MissedPolicy:  "skip",
		OverlapPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_schedules WHERE id=$1`, sc.ID) })
	if _, err := d.Exec(`UPDATE scan_schedules SET next_run_at=now()-interval '1 minute' WHERE id=$1`, sc.ID); err != nil {
		t.Fatal(err)
	}
	fired, err := store.ProcessDueScanSchedules(time.Now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if fired != 1 {
		t.Fatalf("fired = %d, want 1", fired)
	}
	runs, err := store.ListScanScheduleRuns(sc.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].State != scan.ScheduleRunFired || runs[0].JobID == nil {
		t.Fatalf("runs = %+v", runs)
	}
	job, err := store.GetScanJob(*runs[0].JobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Origin != scan.OriginSchedule || job.ScheduleID == nil || *job.ScheduleID != sc.ID || job.ScheduledFor == nil {
		t.Fatalf("scheduled job = %+v", job)
	}
	again, err := store.ProcessDueScanSchedules(time.Now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if again != 0 {
		t.Fatalf("second tick fired = %d, want 0", again)
	}

	missed, err := store.CreateScanSchedule(CreateScanScheduleReq{
		Name: "missed-test", Scope: json.RawMessage(`{"root_domains":["missed.example.com"]}`),
		CronExpr: "* * * * *", Timezone: "UTC", Enabled: true, GraceSeconds: 0,
		MissedPolicy: "skip", OverlapPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_schedules WHERE id=$1`, missed.ID) })
	_, _ = d.Exec(`UPDATE scan_schedules SET next_run_at=now()-interval '10 minutes' WHERE id=$1`, missed.ID)
	if _, err := store.ProcessDueScanSchedules(time.Now(), 10); err != nil {
		t.Fatal(err)
	}
	mruns, _ := store.ListScanScheduleRuns(missed.ID, 10)
	if len(mruns) != 1 || mruns[0].State != scan.ScheduleRunSkippedMissed {
		t.Fatalf("missed runs = %+v", mruns)
	}
	var jobs int
	_ = d.QueryRow(`SELECT count(*) FROM scan_jobs WHERE schedule_id=$1`, missed.ID).Scan(&jobs)
	if jobs != 0 {
		t.Fatalf("missed schedule created %d jobs", jobs)
	}

	catchUp, err := store.CreateScanSchedule(CreateScanScheduleReq{
		Name: "catchup-test", Scope: json.RawMessage(`{"root_domains":["catchup.example.com"]}`),
		CronExpr: "* * * * *", Timezone: "UTC", Enabled: true, GraceSeconds: 0,
		MissedPolicy: "catch_up_once", OverlapPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_schedules WHERE id=$1`, catchUp.ID) })
	_, _ = d.Exec(`UPDATE scan_schedules SET next_run_at=now()-interval '10 minutes' WHERE id=$1`, catchUp.ID)
	if _, err := store.ProcessDueScanSchedules(time.Now(), 10); err != nil {
		t.Fatal(err)
	}
	cruns, _ := store.ListScanScheduleRuns(catchUp.ID, 10)
	if len(cruns) != 1 || cruns[0].State != scan.ScheduleRunFired {
		t.Fatalf("catch-up runs = %+v", cruns)
	}
	if _, err := store.ProcessDueScanSchedules(time.Now(), 10); err != nil {
		t.Fatal(err)
	}
	cruns, _ = store.ListScanScheduleRuns(catchUp.ID, 10)
	if len(cruns) != 1 {
		t.Fatalf("catch_up_once replayed history: %+v", cruns)
	}
}

func TestRunScanScheduleNowQueuesJob(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanSchedules(t, d)
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}
	root := fmt.Sprintf("run-now-%d.example.com", time.Now().UnixNano())
	sc, err := store.CreateScanSchedule(CreateScanScheduleReq{
		Name:          "run-now-test",
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":[%q]}`, root)),
		NodePlacement: scan.NodePlacementLocalOnly,
		CronExpr:      "0 3 * * *",
		Timezone:      "UTC",
		Enabled:       true,
		GraceSeconds:  3600,
		MissedPolicy:  "skip",
		OverlapPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.RunScanScheduleNow(sc.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != scan.JobStatusQueued && job.Status != scan.JobStatusRunning {
		t.Fatalf("run-now job status = %q, want queued or running", job.Status)
	}
	if job.ScheduleID == nil || *job.ScheduleID != sc.ID {
		t.Fatalf("run-now job schedule_id = %v, want %d", job.ScheduleID, sc.ID)
	}
	var steps int
	if err := d.QueryRow(`SELECT count(*) FROM scan_steps WHERE job_id=$1`, job.ID).Scan(&steps); err != nil {
		t.Fatal(err)
	}
	if steps == 0 {
		t.Fatal("run-now job has no materialized steps")
	}
	runs, err := store.ListScanScheduleRuns(sc.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].State != scan.ScheduleRunManual || runs[0].JobID == nil || *runs[0].JobID != job.ID {
		t.Fatalf("manual run audit = %+v", runs)
	}
}

func TestScanScheduleOverlapSkip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanSchedules(t, d)
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	sc, err := store.CreateScanSchedule(CreateScanScheduleReq{
		Name: "overlap-test", Scope: json.RawMessage(`{"root_domains":["overlap.example.com"]}`),
		CronExpr: "* * * * *", Timezone: "UTC", Enabled: true, GraceSeconds: 7200,
		MissedPolicy: "skip", OverlapPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_schedules WHERE id=$1`, sc.ID) })
	var activeJob int64
	if err := d.QueryRow(`
INSERT INTO scan_jobs(name,profile_id,status,origin,target_source,schedule_id,scheduled_for,scope_snapshot)
VALUES ('active',$1,'running','schedule','manual',$2,now(),'{}'::jsonb) RETURNING id`, sc.ProfileID, sc.ID).Scan(&activeJob); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, activeJob) })
	_, _ = d.Exec(`UPDATE scan_schedules SET next_run_at=now()-interval '1 minute' WHERE id=$1`, sc.ID)
	if _, err := store.ProcessDueScanSchedules(time.Now(), 10); err != nil {
		t.Fatal(err)
	}
	runs, _ := store.ListScanScheduleRuns(sc.ID, 10)
	if len(runs) != 1 || runs[0].State != scan.ScheduleRunSkippedOverlap {
		t.Fatalf("overlap runs = %+v", runs)
	}
	var jobs int
	_ = d.QueryRow(`SELECT count(*) FROM scan_jobs WHERE schedule_id=$1`, sc.ID).Scan(&jobs)
	if jobs != 1 {
		t.Fatalf("overlap created extra jobs: %d", jobs)
	}
}
