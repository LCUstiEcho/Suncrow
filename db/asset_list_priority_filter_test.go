package db

import (
	"fmt"
	"testing"
	"time"
)

func TestAssetPrioritySortAndFilters(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("asset-priority-list-%d", time.Now().UnixNano())

	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })

	createAsset := func(suffix string) int64 {
		t.Helper()
		var id int64
		domain := marker + "-" + suffix + ".example.test"
		if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
			domain, companyID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, id) })
		return id
	}

	base := time.Now().UTC().Truncate(time.Second)
	upsert := func(assetID int64, key string, value *float64, band string, evidenceAge time.Duration, scoredAt time.Time) {
		t.Helper()
		evidence := time.Now().UTC().Add(-evidenceAge)
		id, err := store.UpsertAssetEntryScore(AssetEntryScoreInput{
			AssetID: assetID, EntryKind: "asset", EntryKey: key,
			PriorityScore: value, PriorityBand: band,
			Confidence: value, ProfileCompleteness: value,
			ProfileStatus: "incomplete", ScoreStatus: "current",
			Components: map[string]any{}, Reasons: []map[string]any{},
			MissingData: []string{}, ModelVersion: "test-priority",
			ProfileModelVersion: "test-profile", EvidenceUpdatedAt: &evidence,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`UPDATE asset_entry_scores SET scored_at=$1 WHERE score_id=$2`, scoredAt, id); err != nil {
			t.Fatal(err)
		}
	}
	score := func(v float64) *float64 { return &v }

	assetA := createAsset("a") // critical 90, fresh, older scored_at
	assetB := createAsset("b") // critical 90, stale evidence
	assetC := createAsset("c") // normal 50
	assetD := createAsset("d") // never scored
	assetE := createAsset("e") // insufficient_data (NULL score, row exists)
	assetF := createAsset("f") // critical 90, fresh, newest scored_at

	upsert(assetA, "self", score(90), "critical", time.Hour, base)
	upsert(assetB, "self", score(90), "critical", 40*24*time.Hour, base)
	upsert(assetC, "self", score(50), "normal", time.Hour, base)
	upsert(assetE, "self", nil, "insufficient_data", time.Hour, base)
	upsert(assetF, "self", score(90), "critical", time.Hour, base.Add(time.Hour))

	sortPriority := AssetSort{Field: AssetSortPriority, Desc: true}
	ids := func(items []*Asset) []int64 {
		out := make([]int64, 0, len(items))
		for _, item := range items {
			out = append(out, item.ID)
		}
		return out
	}
	equalIDs := func(got []int64, want ...int64) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range want {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	// Score first, stale only demotes ties, NULL score / no row last.
	got, err := store.QueryByCompanySorted(companyID, "", 50, 0, sortPriority)
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(ids(got), assetF, assetA, assetB, assetC, assetE, assetD) {
		t.Fatalf("priority order = %v, want %v", ids(got), []int64{assetF, assetA, assetB, assetC, assetE, assetD})
	}
	if err := store.AttachAssetPriorities(got); err != nil {
		t.Fatal(err)
	}
	if got[0].Priority == nil || got[0].Priority.PriorityBand != "critical" || got[0].Priority.PriorityScore == nil || *got[0].Priority.PriorityScore != 90 {
		t.Fatalf("top priority summary = %+v, want critical 90", got[0].Priority)
	}
	if got[2].Priority == nil || got[2].Priority.ScoreStatus != "stale" {
		t.Fatalf("stale summary = %+v, want ScoreStatus stale", got[2].Priority)
	}
	if got[4].Priority == nil || got[4].Priority.PriorityScore != nil || got[4].Priority.PriorityBand != "insufficient_data" {
		t.Fatalf("insufficient_data summary = %+v", got[4].Priority)
	}
	if got[5].Priority != nil {
		t.Fatalf("unscored asset priority = %+v, want nil", got[5].Priority)
	}

	critical := AssetListFilter{PriorityBand: "critical"}
	got, err = store.QueryByCompanySorted(companyID, "", 50, 0, sortPriority, critical)
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(ids(got), assetF, assetA, assetB) {
		t.Fatalf("priority_band=critical = %v, want %v", ids(got), []int64{assetF, assetA, assetB})
	}
	if n, err := store.CountByCompany(companyID, "", critical); err != nil || n != 3 {
		t.Fatalf("CountByCompany(critical) = %d, %v; want 3", n, err)
	}

	scoredTrue := AssetListFilter{Scored: boolPtr(true)}
	got, err = store.QueryByCompanySorted(companyID, "", 50, 0, sortPriority, scoredTrue)
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(ids(got), assetF, assetA, assetB, assetC, assetE) {
		t.Fatalf("scored=true = %v", ids(got))
	}
	if n, err := store.CountByCompany(companyID, "", scoredTrue); err != nil || n != 5 {
		t.Fatalf("CountByCompany(scored) = %d, %v; want 5", n, err)
	}

	scoredFalse := AssetListFilter{Scored: boolPtr(false)}
	got, err = store.QueryByCompanySorted(companyID, "", 50, 0, sortPriority, scoredFalse)
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(ids(got), assetD) {
		t.Fatalf("scored=false = %v, want %v", ids(got), []int64{assetD})
	}
	if n, err := store.CountByCompany(companyID, "", scoredFalse); err != nil || n != 1 {
		t.Fatalf("CountByCompany(unscored) = %d, %v; want 1", n, err)
	}

	// The orthogonal filter must also apply to the DSL branch.
	got, err = store.QueryDSLForCompanySorted(marker, "", 0, companyID, 50, 0, sortPriority, critical)
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(ids(got), assetF, assetA, assetB) {
		t.Fatalf("DSL + priority_band = %v, want %v", ids(got), []int64{assetF, assetA, assetB})
	}
	if n, err := store.CountDSLForCompany(marker, "", 0, companyID, critical); err != nil || n != 3 {
		t.Fatalf("CountDSLForCompany(critical) = %d, %v; want 3", n, err)
	}

	// The sidebar distribution uses the same best-entry LATERAL as the list.
	counts, err := store.PriorityBandCounts("subdomain", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Total != 6 || counts.Scored != 5 {
		t.Fatalf("band counts total/scored = %d/%d, want 6/5", counts.Total, counts.Scored)
	}
	wantBands := AssetPriorityBandBreakdown{Critical: 3, Normal: 1, InsufficientData: 1, Unscored: 1}
	if counts.Bands != wantBands {
		t.Fatalf("band breakdown = %+v, want %+v", counts.Bands, wantBands)
	}
	otherType, err := store.PriorityBandCounts("ip", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	if otherType.Total != 0 || otherType.Scored != 0 || otherType.Bands != (AssetPriorityBandBreakdown{}) {
		t.Fatalf("other type band counts = %+v, want zero", otherType)
	}

	// Company page top list: the same order as the list sort, restricted to
	// assets that actually have a stored entry score row.
	topAssets, err := store.TopPriorityAssets(companyID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(ids(topAssets), assetF, assetA, assetB, assetC, assetE) {
		t.Fatalf("TopPriorityAssets = %v, want %v", ids(topAssets), []int64{assetF, assetA, assetB, assetC, assetE})
	}
	if topAssets[0].Priority == nil || topAssets[0].Priority.PriorityBand != "critical" || topAssets[0].Priority.EntryKind != "asset" {
		t.Fatalf("top asset summary = %+v", topAssets[0].Priority)
	}
	if last := topAssets[len(topAssets)-1]; last.Priority == nil || last.Priority.PriorityScore != nil || last.Priority.PriorityBand != "insufficient_data" {
		t.Fatalf("last top asset summary = %+v", last.Priority)
	}
	limited, err := store.TopPriorityAssets(companyID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(ids(limited), assetF, assetA) {
		t.Fatalf("TopPriorityAssets(limit=2) = %v, want %v", ids(limited), []int64{assetF, assetA})
	}
}

func boolPtr(v bool) *bool { return &v }
