package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanPlaneReadOnlyStore(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	suffix := time.Now().UnixNano()
	var companyID, profileID, scheduleID, manualJobID, scheduledJobID int64

	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		fmt.Sprintf("scan-test-%d", suffix), fmt.Sprintf("scan-test-%d", suffix)).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })

	if err := d.QueryRow(`INSERT INTO scan_profiles(name,description,definition) VALUES($1,'test','{"stages":[]}'::jsonb) RETURNING id`,
		fmt.Sprintf("scan-profile-%d", suffix)).Scan(&profileID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_profiles WHERE id=$1`, profileID) })

	if err := d.QueryRow(`
INSERT INTO scan_schedules(name,profile_id,company_id,scope,cron_expr,timezone,next_run_at)
VALUES($1,$2,$3,'{"root_domains":["example.com"]}'::jsonb,'0 2 * * *','UTC',now())
RETURNING id`,
		fmt.Sprintf("scan-schedule-%d", suffix), profileID, companyID).Scan(&scheduleID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_schedules WHERE id=$1`, scheduleID) })

	if err := d.QueryRow(`
INSERT INTO scan_jobs(name,company_id,profile_id,status,origin,target_source,target_source_ref,scope_snapshot,created_by,options)
VALUES($1,$2,$3,'queued','manual','fofa','{"query":"app=\"nginx\""}'::jsonb,'{"root_domains":["example.com"]}'::jsonb,$4,'{"passive":true}'::jsonb)
RETURNING id`,
		fmt.Sprintf("manual-scan-%d", suffix), companyID, profileID, fmt.Sprintf("test-%d", suffix)).Scan(&manualJobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, manualJobID) })

	if err := d.QueryRow(`
INSERT INTO scan_jobs(name,company_id,profile_id,status,origin,target_source,schedule_id,scheduled_for,scope_snapshot,created_by)
VALUES($1,$2,$3,'draft','schedule','asset_library',$4,now(),'{"root_domains":["example.com"]}'::jsonb,$5)
RETURNING id`,
		fmt.Sprintf("scheduled-scan-%d", suffix), companyID, profileID, scheduleID, fmt.Sprintf("test-%d", suffix)).Scan(&scheduledJobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, scheduledJobID) })

	var firstStepID, secondStepID int64
	if err := d.QueryRow(`INSERT INTO scan_steps(job_id,stage,ordinal,state) VALUES($1,'discovery',1,'done') RETURNING id`, manualJobID).Scan(&firstStepID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO scan_steps(job_id,stage,ordinal,state,depends_on) VALUES($1,'websites',2,'pending',ARRAY[$2]::bigint[]) RETURNING id`,
		manualJobID, firstStepID).Scan(&secondStepID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO scan_work_items(job_id,step_id,engine,input_key,inputs,params,state,priority,lease_epoch)
VALUES($1,$2,'httpx','example.com','{"hosts":["example.com"]}'::jsonb,'{"threads":20}'::jsonb,'pending',5,0)`,
		manualJobID, secondStepID); err != nil {
		t.Fatal(err)
	}

	store := d.Scans()

	manual, total, err := store.ListScanJobs(scan.JobFilter{Origin: scan.OriginManual, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(manual) != 1 || manual[0].ID != manualJobID {
		t.Fatalf("manual filter: total=%d jobs=%+v", total, manual)
	}
	if manual[0].ProfileName == "" {
		t.Fatalf("manual job did not join profile name: %+v", manual[0])
	}
	if string(manual[0].TargetSourceRef) != `{"query": "app=\"nginx\""}` {
		t.Fatalf("target_source_ref = %s", manual[0].TargetSourceRef)
	}

	scheduled, total, err := store.ListScanJobs(scan.JobFilter{ScheduleID: scheduleID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(scheduled) != 1 || scheduled[0].ID != scheduledJobID {
		t.Fatalf("schedule filter: total=%d jobs=%+v", total, scheduled)
	}
	if scheduled[0].ScheduledFor == nil || scheduled[0].ScheduleID == nil || *scheduled[0].ScheduleID != scheduleID {
		t.Fatalf("scheduled job lost its slot: %+v", scheduled[0])
	}

	fofa, total, err := store.ListScanJobs(scan.JobFilter{TargetSource: scan.TargetSourceFOFA, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(fofa) != 1 || fofa[0].ID != manualJobID {
		t.Fatalf("target source filter: total=%d jobs=%+v", total, fofa)
	}

	page, total, err := store.ListScanJobs(scan.JobFilter{CompanyID: companyID, Limit: 1, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(page) != 1 {
		t.Fatalf("page: total=%d jobs=%+v", total, page)
	}

	job, err := store.GetScanJob(manualJobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Name != fmt.Sprintf("manual-scan-%d", suffix) || job.Status != scan.JobStatusQueued {
		t.Fatalf("job = %+v", job)
	}
	var scope map[string][]string
	if err := json.Unmarshal(job.ScopeSnapshot, &scope); err != nil {
		t.Fatalf("scope snapshot: %v", err)
	}
	if len(scope["root_domains"]) != 1 || scope["root_domains"][0] != "example.com" {
		t.Fatalf("scope = %+v", scope)
	}

	steps, err := store.ListScanJobSteps(manualJobID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || steps[0].Stage != "discovery" || steps[1].Stage != "websites" {
		t.Fatalf("steps = %+v", steps)
	}
	if len(steps[1].DependsOn) != 1 || steps[1].DependsOn[0] != firstStepID {
		t.Fatalf("depends_on = %+v", steps[1].DependsOn)
	}

	items, err := store.ListScanJobWorkItems(manualJobID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Engine != "httpx" || items[0].Priority != 5 {
		t.Fatalf("work items = %+v", items)
	}
	if string(items[0].Inputs) != `{"hosts": ["example.com"]}` {
		t.Fatalf("inputs = %s", items[0].Inputs)
	}

	if _, err := store.GetScanJob(manualJobID + scheduledJobID + 999999); !errors.Is(err, ErrScanJobNotFound) {
		t.Fatalf("missing job err = %v", err)
	}
}
