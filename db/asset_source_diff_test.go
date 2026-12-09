package db

import (
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/fofa"
)

func TestDiffAssetSourceRunItems(t *testing.T) {
	port8080 := 8080
	port443 := 443
	observed := time.Now()
	previous := []AssetSourceRunItem{
		{
			ExternalID: "keep", Host: "keep.example", IP: "203.0.113.10",
			Port: &port8080, Protocol: "http", Title: "Old title", Server: "nginx",
			ObservedAt: &observed,
		},
		{
			ExternalID: "gone", Host: "gone.example", IP: "203.0.113.11",
			Port: &port443, Protocol: "https", Title: "Gone",
		},
	}
	current := []AssetSourceRunItem{
		{
			ExternalID: "keep", Host: "keep.example", IP: "203.0.113.10",
			Port: &port8080, Protocol: "http", Title: "New title", Server: "nginx",
			ObservedAt: func() *time.Time { v := observed.Add(time.Hour); return &v }(),
		},
		{
			ExternalID: "new", Host: "new.example", IP: "203.0.113.12",
			Port: &port443, Protocol: "https", Title: "New",
		},
	}

	got := DiffAssetSourceRunItems(previous, current)
	if len(got.Added) != 1 || got.Added[0].ExternalID != "new" {
		t.Fatalf("added = %+v", got.Added)
	}
	if len(got.Removed) != 1 || got.Removed[0].ExternalID != "gone" {
		t.Fatalf("removed = %+v", got.Removed)
	}
	if len(got.Changed) != 1 || got.Changed[0].ExternalID != "keep" {
		t.Fatalf("changed = %+v", got.Changed)
	}
	changes := got.Changed[0].Changes
	if len(changes) != 1 || changes[0].Field != "title" ||
		changes[0].Before != "Old title" || changes[0].After != "New title" {
		t.Fatalf("changes = %+v", changes)
	}
}

func TestDiffAssetSourceRunItemsIgnoresObservedAt(t *testing.T) {
	first := time.Now()
	second := first.Add(24 * time.Hour)
	item := AssetSourceRunItem{
		ExternalID: "stable", Host: "stable.example", IP: "203.0.113.20",
		Title: "Stable", ObservedAt: &first,
	}
	next := item
	next.ObservedAt = &second

	got := DiffAssetSourceRunItems([]AssetSourceRunItem{item}, []AssetSourceRunItem{next})
	if len(got.Added) != 0 || len(got.Removed) != 0 || len(got.Changed) != 0 {
		t.Fatalf("observed_at-only change produced a diff: %+v", got)
	}
}

func TestCreateRefreshPlanDiffPersistsCountsAndSamples(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.AssetSources()
	seed := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("fofa-diff-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_source_refresh_plans WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()

	plan, err := store.CreateRefreshPlan(AssetSourceRefreshPlanInput{
		CompanyID: companyID, Name: "diff plan", Query: `app="nginx"`,
		Fields: "host,ip,port,title", Page: 1, Pages: 1, Size: 100,
		IntervalMinutes: 360, AutoImport: false, Authorized: false,
		Enabled: true, CreatedBy: "test", NextRunAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}

	runOne, err := store.CreateRun(CreateAssetSourceRunReq{
		CompanyID: companyID, Query: plan.Query, Fields: []string{"host", "ip", "port", "title"},
		Page: 1, Size: 100, CreatedBy: "test", RefreshPlanID: plan.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertRunItemsFrom(runOne.ID, 0, []fofa.Item{
		{ExternalID: "a", Host: "a.example", IP: "203.0.113.31", Port: 80, Title: "A"},
		{ExternalID: "b", Host: "b.example", IP: "203.0.113.32", Port: 443, Title: "B"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRunWithStats(runOne.ID, 2, 2, 0, "", 0, 0); err != nil {
		t.Fatal(err)
	}
	baseline, err := store.CreateRefreshPlanDiff(plan.ID, runOne.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !baseline.Baseline || baseline.AddedCount != 0 || baseline.RemovedCount != 0 || baseline.ChangedCount != 0 {
		t.Fatalf("baseline diff = %+v", baseline)
	}

	runTwo, err := store.CreateRun(CreateAssetSourceRunReq{
		CompanyID: companyID, Query: plan.Query, Fields: []string{"host", "ip", "port", "title"},
		Page: 1, Size: 100, CreatedBy: "test", RefreshPlanID: plan.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertRunItemsFrom(runTwo.ID, 0, []fofa.Item{
		{ExternalID: "a", Host: "a.example", IP: "203.0.113.31", Port: 80, Title: "A changed"},
		{ExternalID: "c", Host: "c.example", IP: "203.0.113.33", Port: 8443, Title: "C"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRunWithStats(runTwo.ID, 2, 2, 0, "", 0, 0); err != nil {
		t.Fatal(err)
	}
	diff, err := store.CreateRefreshPlanDiff(plan.ID, runTwo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Baseline || diff.AddedCount != 1 || diff.RemovedCount != 1 || diff.ChangedCount != 1 {
		t.Fatalf("second diff = %+v", diff)
	}
	if len(diff.Added) != 1 || diff.Added[0].ExternalID != "c" {
		t.Fatalf("added sample = %+v", diff.Added)
	}
	if len(diff.Removed) != 1 || diff.Removed[0].ExternalID != "b" {
		t.Fatalf("removed sample = %+v", diff.Removed)
	}
	if len(diff.Changed) != 1 || len(diff.Changed[0].Changes) != 1 ||
		diff.Changed[0].Changes[0].Field != "title" {
		t.Fatalf("changed sample = %+v", diff.Changed)
	}

	again, err := store.CreateRefreshPlanDiff(plan.ID, runTwo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != diff.ID {
		t.Fatalf("idempotent diff id = %d, want %d", again.ID, diff.ID)
	}
	updated, err := store.GetRefreshPlan(plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.LastDiffID == nil || *updated.LastDiffID != diff.ID ||
		updated.LastAddedCount != 1 || updated.LastRemovedCount != 1 || updated.LastChangedCount != 1 {
		t.Fatalf("plan diff summary = %+v", updated)
	}
}
