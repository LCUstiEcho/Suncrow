package db

import (
	"context"
	"errors"
	"testing"
)

func TestExportJobLifecyclePersistsResultAndSupportsRetry(t *testing.T) {
	d, err := Open(scratchDSN(t, "export_jobs"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	store := d.ExportJobs()
	job, err := store.Create(ctx, "findings", "csv", []byte(`{"scope":"selected","ids":[1]}`), "tester")
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := store.MarkRunning(ctx, job.ID, 5, "collecting"); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	if ok, err := store.Progress(ctx, job.ID, 60, "building"); err != nil || !ok {
		t.Fatalf("progress = %v / %v", ok, err)
	}
	if ok, err := store.Succeed(ctx, job.ID, "findings.csv", "text/csv", []byte("a,b\n1,2\n")); err != nil || !ok {
		t.Fatalf("succeed = %v / %v", ok, err)
	}
	loaded, err := store.Get(ctx, job.ID, true)
	if err != nil {
		t.Fatalf("get succeeded job: %v", err)
	}
	if loaded.Status != "succeeded" || loaded.Progress != 100 || string(loaded.Result) != "a,b\n1,2\n" {
		t.Fatalf("succeeded job = %+v result=%q", loaded, string(loaded.Result))
	}
	if _, err := store.Retry(ctx, job.ID, "tester"); !errors.Is(err, ErrExportJobInvalidState) {
		t.Fatalf("retry succeeded job error = %v, want invalid state", err)
	}

	failed, err := store.Create(ctx, "findings", "json", []byte(`{"scope":"all"}`), "tester")
	if err != nil {
		t.Fatalf("create failed job: %v", err)
	}
	if err := store.Fail(ctx, failed.ID, "synthetic failure"); err != nil {
		t.Fatalf("fail job: %v", err)
	}
	retry, err := store.Retry(ctx, failed.ID, "tester")
	if err != nil || retry.ID == failed.ID || retry.Status != "queued" {
		t.Fatalf("retry job = %+v / %v", retry, err)
	}
	cancelled, err := store.Cancel(ctx, retry.ID)
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("cancel retry = %+v / %v", cancelled, err)
	}
	listed, err := store.List(ctx, "tester", "findings", 20)
	if err != nil || len(listed) < 2 {
		t.Fatalf("list jobs = %+v / %v", listed, err)
	}
	for _, item := range listed {
		if item.ID == job.ID && len(item.Result) != 0 {
			t.Fatalf("list must not load result bytes: %+v", item)
		}
	}

	expired, err := store.Create(ctx, "findings", "csv", []byte(`{"scope":"all"}`), "tester")
	if err != nil {
		t.Fatalf("create retention fixture: %v", err)
	}
	if err := store.MarkRunning(ctx, expired.ID, 5, "collecting"); err != nil {
		t.Fatalf("mark retention fixture running: %v", err)
	}
	if _, err := store.Succeed(ctx, expired.ID, "old.csv", "text/csv", []byte("old")); err != nil {
		t.Fatalf("finish retention fixture: %v", err)
	}
	if _, err := d.Exec(`UPDATE export_jobs SET finished_at=now()-interval '8 days' WHERE id=$1`, expired.ID); err != nil {
		t.Fatalf("age retention fixture: %v", err)
	}
	if _, err := store.Create(ctx, "findings", "json", []byte(`{"scope":"all"}`), "tester"); err != nil {
		t.Fatalf("trigger retention cleanup: %v", err)
	}
	if _, err := store.Get(ctx, expired.ID, false); !errors.Is(err, ErrExportJobNotFound) {
		t.Fatalf("expired job still present: %v", err)
	}
}

func TestExportJobClaimCancelAndOwnership(t *testing.T) {
	d, err := Open(scratchDSN(t, "export_jobs_claim"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	store := d.ExportJobs()
	owner := ExportJobOwner{Name: "alice"}
	job, err := store.CreateForOwner(ctx, "assets", "csv", []byte(`{"plane":"external"}`), owner)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := store.GetForOwner(ctx, job.ID, ExportJobOwner{Name: "bob"}, false); !errors.Is(err, ErrExportJobNotFound) {
		t.Fatalf("other owner read error = %v", err)
	}
	claimed, err := store.Claim(ctx, []string{"assets"})
	if err != nil || claimed == nil || claimed.ID != job.ID || claimed.Attempts != 1 {
		t.Fatalf("claim = %+v / %v", claimed, err)
	}
	if again, err := store.Claim(ctx, []string{"assets"}); err != nil || again != nil {
		t.Fatalf("second claim = %+v / %v", again, err)
	}
	if ok, err := store.Progress(ctx, job.ID, 40, "building"); err != nil || !ok {
		t.Fatalf("progress = %v / %v", ok, err)
	}
	if _, err := store.CancelForOwner(ctx, job.ID, ExportJobOwner{Name: "bob"}); !errors.Is(err, ErrExportJobNotFound) {
		t.Fatalf("other owner cancel error = %v", err)
	}
	cancelled, err := store.CancelForOwner(ctx, job.ID, owner)
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("cancel = %+v / %v", cancelled, err)
	}
	if again, err := store.CancelForOwner(ctx, job.ID, owner); err != nil || again.Status != "cancelled" {
		t.Fatalf("idempotent cancel = %+v / %v", again, err)
	}
}
