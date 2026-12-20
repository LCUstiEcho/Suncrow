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
}
