package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/fofa"
)

func TestAssetSourceAccountBudgetAndReserve(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.AssetSources()
	seed := time.Now().UnixNano()
	emailA := fmt.Sprintf("budget-a-%d@example.com", seed)
	emailB := fmt.Sprintf("budget-b-%d@example.com", seed)
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_source_accounts WHERE email IN ($1,$2)`, emailA, emailB)
	}()

	first, err := store.SaveAccount(0, AssetSourceAccountInput{
		Label: "primary", Email: emailA, APIKey: "key-a", Enabled: true,
		Priority: 10, MonthlyQueryBudget: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SaveAccount(0, AssetSourceAccountInput{
		Label: "secondary", Email: emailB, APIKey: "key-b", Enabled: true,
		Priority: 0, MonthlyQueryBudget: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	cred, err := store.ReserveFOFAAccountQuery(now)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Account.ID != first.ID || cred.APIKey != "key-a" || cred.Account.MonthQueries != 1 {
		t.Fatalf("first reserve = %+v key=%q", cred.Account, cred.APIKey)
	}
	cred, err = store.ReserveFOFAAccountQuery(now)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Account.ID != second.ID || cred.APIKey != "key-b" || cred.Account.MonthQueries != 1 {
		t.Fatalf("second reserve = %+v key=%q", cred.Account, cred.APIKey)
	}
	if _, err := store.ReserveFOFAAccountQuery(now); !errors.Is(err, ErrAssetSourceQuota) {
		t.Fatalf("exhausted reserve err = %v", err)
	}
	accounts, err := store.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]AssetSourceAccount{}
	for _, account := range accounts {
		byID[account.ID] = account
	}
	if byID[first.ID].MonthQueries != 1 || byID[second.ID].MonthQueries != 1 {
		t.Fatalf("month usage = %+v", byID)
	}
}

func TestAssetSourceQueryCacheRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.AssetSources()
	key := FOFACacheKey(fmt.Sprintf("cache-%d", time.Now().UnixNano()), []string{"host", "ip"}, 1, 100, false)
	defer func() { _, _ = d.Exec(`DELETE FROM asset_source_query_cache WHERE cache_key=$1`, key) }()

	now := time.Now()
	if err := store.PutFOFACache(key, AssetSourceCacheEntry{
		Items: []fofa.Item{{
			ExternalID: "cache-1", Host: "cache.example", IP: "203.0.113.9",
			Raw: map[string]string{"host": "cache.example"},
		}},
		Total: 1, Fields: []string{"host", "ip"}, Raw: json.RawMessage(`{"ok":true}`),
	}, time.Minute, now); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetFOFACache(key, now)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Total != 1 || len(got.Items) != 1 || got.Items[0].Host != "cache.example" {
		t.Fatalf("cache hit = %+v", got)
	}
	var raw map[string]any
	if err := json.Unmarshal(got.Raw, &raw); err != nil || raw["ok"] != true {
		t.Fatalf("cache raw = %s err=%v", got.Raw, err)
	}
	if got, err := store.GetFOFACache(key, now.Add(2*time.Minute)); err != nil || got != nil {
		t.Fatalf("expired cache = %+v err=%v", got, err)
	}
	if deleted, err := store.DeleteExpiredFOFACache(now.Add(2 * time.Minute)); err != nil || deleted < 1 {
		t.Fatalf("delete expired = %d err=%v", deleted, err)
	}
}

func TestAssetSourceRefreshPlanCRUDAndClaim(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	seed := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("fofa-plan-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM asset_source_refresh_plans WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	store := d.AssetSources()
	plan, err := store.CreateRefreshPlan(AssetSourceRefreshPlanInput{
		CompanyID: companyID, Name: "scheduled nginx", Query: `app="nginx"`,
		Fields: "host,ip", Page: 1, Pages: 2, Size: 100, IntervalMinutes: 60,
		AutoImport: true, Authorized: true, Enabled: true, CreatedBy: "test",
		NextRunAt: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ID == 0 || plan.IntervalMinutes != 60 || !plan.Authorized || !plan.AutoImport {
		t.Fatalf("plan = %+v", plan)
	}
	now := time.Now()
	claimed, err := store.ClaimDueRefreshPlans(now, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range claimed {
		if item.ID == plan.ID {
			found = true
			if item.LastStatus != "running" || !item.NextRunAt.After(now) {
				t.Fatalf("claimed plan = %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("due plan was not claimed")
	}
	again, err := store.ClaimDueRefreshPlans(now.Add(time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range again {
		if item.ID == plan.ID {
			t.Fatal("plan was claimed twice before its next interval")
		}
	}
	run, err := store.CreateRun(CreateAssetSourceRunReq{
		CompanyID: companyID, Query: `app="nginx"`, Fields: []string{"host"},
		Page: 1, Size: 100, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = d.Exec(`DELETE FROM asset_source_runs WHERE id=$1`, run.ID) }()
	if err := store.FinishRefreshPlan(plan.ID, run.ID, "succeeded", ""); err != nil {
		t.Fatal(err)
	}
	updated, err := store.GetRefreshPlan(plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.LastRunID == nil || *updated.LastRunID != run.ID || updated.LastStatus != "succeeded" {
		t.Fatalf("finished plan = %+v", updated)
	}
	updated, err = store.UpdateRefreshPlan(plan.ID, AssetSourceRefreshPlanInput{
		CompanyID: companyID, Name: "paused nginx", Query: `app="nginx"`,
		Fields: "host", Page: 1, Pages: 1, Size: 50, IntervalMinutes: 120,
		AutoImport: false, Authorized: false, Enabled: false, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.AutoImport || updated.IntervalMinutes != 120 {
		t.Fatalf("updated plan = %+v", updated)
	}
	if err := store.DeleteRefreshPlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetRefreshPlan(plan.ID); !errors.Is(err, ErrAssetSourceNotFound) {
		t.Fatalf("deleted plan err = %v", err)
	}
}
