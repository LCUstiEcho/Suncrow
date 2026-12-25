package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestAssetPriorityRecomputeQueueClaimsCompletesAndRetries(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("priority-queue-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
		marker+".example.test", companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	// Keep queue assertions deterministic despite rows queued by earlier tests.
	if _, err := d.Exec(`DELETE FROM asset_score_recompute_queue`); err != nil {
		t.Fatal(err)
	}

	// Inserting a scored asset queues its profile; the trigger coalesces onto one row.
	if _, err := d.Exec(`UPDATE assets SET page_title='Queue Test' WHERE id=$1`, assetID); err != nil {
		t.Fatal(err)
	}
	jobs, err := store.ClaimAssetScoreRecomputeJobs("test-worker", 20, time.Minute)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	var claimed *AssetScoreRecomputeJob
	for i := range jobs {
		if jobs[i].AssetID == assetID {
			claimed = &jobs[i]
			break
		}
	}
	if claimed == nil || claimed.Attempts != 1 {
		t.Fatalf("asset %d not claimed with attempt 1: %+v", assetID, jobs)
	}

	// A change after the claim must survive completion and be claimed again.
	if _, err := d.Exec(`UPDATE assets SET page_title='Changed During Claim' WHERE id=$1`, assetID); err != nil {
		t.Fatal(err)
	}
	completed, err := store.CompleteAssetScoreRecomputeJob(assetID, "test-worker")
	if err != nil || completed {
		t.Fatalf("complete after newer dirty event completed=%v err=%v, want released row", completed, err)
	}
	var claimedAt any
	var attempts int
	if err := d.QueryRow(`SELECT claimed_at, attempts FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).Scan(&claimedAt, &attempts); err != nil {
		t.Fatal(err)
	}
	if claimedAt != nil {
		t.Fatalf("released row still claimed: %v", claimedAt)
	}
	jobs, err = store.ClaimAssetScoreRecomputeJobs("second-worker", 20, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	foundSecond := false
	for _, job := range jobs {
		if job.AssetID == assetID {
			foundSecond = true
		}
	}
	if !foundSecond {
		t.Fatalf("newer dirty event was dropped: %+v", jobs)
	}
	completed, err = store.CompleteAssetScoreRecomputeJob(assetID, "second-worker")
	if err != nil || !completed {
		t.Fatalf("complete completed=%v err=%v, want true", completed, err)
	}

	// A failed attempt records backoff and error detail without losing the row.
	if _, err := d.Exec(`UPDATE assets SET page_title='Retry Test' WHERE id=$1`, assetID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimAssetScoreRecomputeJobs("retry-worker", 20, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FailAssetScoreRecomputeJob(assetID, "retry-worker", "scoring failed"); err != nil {
		t.Fatalf("fail job: %v", err)
	}
	var lastError string
	var available time.Time
	if err := d.QueryRow(`SELECT last_error, available_at FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).Scan(&lastError, &available); err != nil {
		t.Fatal(err)
	}
	if lastError != "scoring failed" || !available.After(time.Now()) {
		t.Fatalf("failed job last_error=%q available_at=%s", lastError, available)
	}
}

func TestAssetEntryActionLogsAndTriggersRecompute(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("priority-action-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
		marker+".example.test", companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	// Drain the asset insertion trigger before testing action-triggered enqueue.
	if _, err := d.Exec(`DELETE FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	blockedID, err := store.RecordAssetEntryAction(AssetEntryActionInput{
		AssetID: assetID, ActionType: "refresh_service_fingerprint", CheckCategories: []string{"service_fingerprint"},
		Result: "blocked", ExecutedAt: &now, ErrorText: "target no longer in scope",
	})
	if err != nil || blockedID <= 0 {
		t.Fatalf("record blocked action id=%d err=%v", blockedID, err)
	}
	var queued int
	if err := d.QueryRow(`SELECT count(*) FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("blocked action enqueued recompute: count=%d err=%v", queued, err)
	}

	successID, err := store.RecordAssetEntryAction(AssetEntryActionInput{
		AssetID: assetID, ActionType: "refresh_service_fingerprint", CheckCategories: []string{"service_fingerprint"},
		Result: "success", ExecutedAt: &now, NewFactCount: 1, NewEvidenceIDs: []any{int64(77)},
	})
	if err != nil || successID <= 0 {
		t.Fatalf("record success action id=%d err=%v", successID, err)
	}
	var reasonsRaw []byte
	if err := d.QueryRow(`SELECT array_to_json(reasons)::text FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).Scan(&reasonsRaw); err != nil {
		t.Fatalf("action did not enqueue recompute: %v", err)
	}
	var reasons []string
	if err := json.Unmarshal(reasonsRaw, &reasons); err != nil {
		t.Fatal(err)
	}
	if len(reasons) != 1 || reasons[0] != "action_new_evidence" {
		t.Fatalf("action enqueue reasons=%v", reasons)
	}
	actions, err := store.ListAssetEntryActions(assetID, 10)
	if err != nil || len(actions) != 2 {
		t.Fatalf("listed actions=%+v err=%v", actions, err)
	}
	latest, err := store.LatestAssetEntryActions([]int64{assetID})
	if err != nil {
		t.Fatal(err)
	}
	item, ok := latest[fmt.Sprintf("%d|||refresh_service_fingerprint", assetID)]
	if !ok || item.Result != "success" || item.NewFactCount != 1 {
		t.Fatalf("latest action=%+v ok=%v", item, ok)
	}
}

func TestAssetPriorityFindingProofPersistsAcrossRecomputes(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("priority-proof-%d", time.Now().UnixNano())
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain) VALUES('subdomain',$1,$1) RETURNING id`,
		marker+".example.test").Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	var findingID int64
	if err := d.QueryRow(`INSERT INTO findings(name,severity,status,asset_ids) VALUES('Proof Test','critical','confirmed',jsonb_build_array($1::bigint)) RETURNING id`, assetID).Scan(&findingID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM findings WHERE id=$1`, findingID) })
	if err := store.RecordAssetPriorityFindingProof(findingID, 0, "server_proof"); err != nil {
		t.Fatal(err)
	}
	findings, err := store.AssetPriorityFindings([]int64{assetID})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || !findings[0].ProofVerified {
		t.Fatalf("persisted proof not loaded: %+v", findings)
	}
}

func TestAssetPriorityModelBackfillOnlyQueuesAssetsWithoutCurrentModel(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("priority-backfill-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
		marker+".example.test", companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	if _, err := d.Exec(`DELETE FROM asset_score_recompute_queue`); err != nil {
		t.Fatal(err)
	}

	if _, err := store.EnqueueAssetPriorityModelBackfill("asset-priority-v3"); err != nil {
		t.Fatal(err)
	}
	var queued int
	if err := d.QueryRow(`SELECT count(*) FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("asset without model score queued=%d, want 1", queued)
	}

	if _, err := d.Exec(`DELETE FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID); err != nil {
		t.Fatal(err)
	}
	var refID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO asset_entry_scores(asset_ref_id,entry_kind,entry_key,priority_score,priority_band,score_basis,model_version,profile_model_version)
VALUES($1,'asset','self',45,'normal','inspection_only','asset-priority-v3','asset-profile-v2')`, refID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnqueueAssetPriorityModelBackfill("asset-priority-v3"); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 0 {
		t.Fatalf("asset with current model score queued=%d, want 0", queued)
	}
}

func TestAssetPriorityConfidenceBackfillRunsOnce(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("priority-confidence-backfill-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
		marker+".example.test", companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_priority_schema_flags WHERE flag='confidence_v2_backfill'`)
		_, _ = d.Exec(`DELETE FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID)
	})
	if _, err := d.Exec(`DELETE FROM asset_priority_schema_flags WHERE flag='confidence_v2_backfill'`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID); err != nil {
		t.Fatal(err)
	}

	queued, err := store.EnqueueAssetPriorityConfidenceBackfill()
	if err != nil {
		t.Fatal(err)
	}
	if queued < 1 {
		t.Fatalf("confidence backfill queued=%d, want at least this asset", queued)
	}
	var reasonQueued bool
	if err := d.QueryRow(`SELECT 'confidence_backfill' = ANY(reasons) FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).
		Scan(&reasonQueued); err != nil {
		t.Fatalf("asset was not queued for confidence backfill: %v", err)
	}
	if !reasonQueued {
		t.Fatal("queue reasons missing confidence_backfill")
	}
	if _, err := d.Exec(`DELETE FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID); err != nil {
		t.Fatal(err)
	}
	again, err := store.EnqueueAssetPriorityConfidenceBackfill()
	if err != nil {
		t.Fatal(err)
	}
	if again != 0 {
		t.Fatalf("second confidence backfill queued=%d, want 0 because the flag is already set", again)
	}
	var queuedAfter int
	if err := d.QueryRow(`SELECT count(*) FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).Scan(&queuedAfter); err != nil {
		t.Fatal(err)
	}
	if queuedAfter != 0 {
		t.Fatalf("asset queued again after one-time flag: %d", queuedAfter)
	}
}

func TestEffectivePriorityIsConsistentAcrossAssetSurfaces(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("priority-effective-%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, marker).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })

	createScored := func(suffix string, score float64) (int64, int64) {
		t.Helper()
		var assetID int64
		if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,company_id) VALUES('subdomain',$1,$1,$2) RETURNING id`,
			marker+"-"+suffix+".example.test", companyID).Scan(&assetID); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
		var refID int64
		if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
			t.Fatal(err)
		}
		var scoreID int64
		if err := d.QueryRow(`
INSERT INTO asset_entry_scores(asset_ref_id,entry_kind,entry_key,priority_score,priority_band,score_basis,model_version,profile_model_version)
VALUES($1,'asset','self',$2,'normal','inspection_only','asset-priority-v3','asset-profile-v2') RETURNING score_id`,
			refID, score).Scan(&scoreID); err != nil {
			t.Fatal(err)
		}
		return assetID, scoreID
	}
	assetA, scoreA := createScored("a", 55)
	assetB, _ := createScored("b", 50)

	feedback, err := store.SetAssetPriorityFeedback(scoreA, AssetPriorityFeedbackInput{
		Verdict: AssetPriorityVerdictKey, Reason: "operator says first", TTL: 24 * time.Hour, ActorName: "tester",
	})
	if err != nil {
		t.Fatal(err)
	}
	sortPriority := AssetSort{Field: AssetSortPriority, Desc: true}
	got, err := store.QueryByCompanySorted(companyID, "", 20, 0, sortPriority)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != assetA {
		t.Fatalf("priority order after key feedback=%v, want asset %d first", assetIDsForTest(got), assetA)
	}
	if err := store.AttachAssetPriorities(got); err != nil {
		t.Fatal(err)
	}
	if got[0].Priority == nil || got[0].Priority.EffectiveScore == nil || *got[0].Priority.EffectiveScore != 59 ||
		got[0].Priority.PriorityScore == nil || *got[0].Priority.PriorityScore != 55 || got[0].Priority.EffectiveBand != "normal" {
		t.Fatalf("key feedback summary=%+v, want raw 55 effective 59 normal", got[0].Priority)
	}
	counts, err := store.PriorityBandCounts("subdomain", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Bands.Normal != 2 || counts.Bands.Low != 0 {
		t.Fatalf("band counts after key feedback=%+v, want 2 normal", counts.Bands)
	}
	top, err := store.TopPriorityAssets(companyID, 10)
	if err != nil || len(top) != 2 || top[0].ID != assetA {
		t.Fatalf("top assets after key feedback=%v err=%v", assetIDsForTest(top), err)
	}

	if _, err := store.SetAssetPriorityFeedback(scoreA, AssetPriorityFeedbackInput{
		Verdict: AssetPriorityVerdictDefer, Reason: "lower now", TTL: 24 * time.Hour, ActorName: "tester",
	}); err != nil {
		t.Fatal(err)
	}
	got, err = store.QueryByCompanySorted(companyID, "", 20, 0, sortPriority)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != assetB {
		t.Fatalf("priority order after defer=%v, want asset %d first", assetIDsForTest(got), assetB)
	}
	if err := store.AttachAssetPriorities(got); err != nil {
		t.Fatal(err)
	}
	if got[1].Priority == nil || got[1].Priority.EffectiveScore == nil || *got[1].Priority.EffectiveScore != 30 ||
		got[1].Priority.PriorityScore == nil || *got[1].Priority.PriorityScore != 55 || got[1].Priority.EffectiveBand != "low" {
		t.Fatalf("defer summary=%+v, want raw 55 effective 30 low", got[1].Priority)
	}
	counts, err = store.PriorityBandCounts("subdomain", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Bands.Normal != 1 || counts.Bands.Low != 1 {
		t.Fatalf("band counts after defer=%+v, want 1 normal and 1 low", counts.Bands)
	}
	entries, err := store.ListGlobalAssetPriorityExplanationsForAsset(assetA)
	if err != nil || len(entries) != 1 {
		t.Fatalf("explanation entries=%+v err=%v", entries, err)
	}
	if entries[0].EffectiveScore == nil || *entries[0].EffectiveScore != 30 || entries[0].PriorityScore == nil || *entries[0].PriorityScore != 55 {
		t.Fatalf("explanation raw/effective mismatch: %+v", entries[0])
	}
	if entries[0].Feedback == nil || entries[0].Feedback.FeedbackID != feedback.FeedbackID {
		// The newer defer verdict supersedes the older key verdict; ensure the active one is attached.
		if entries[0].Feedback == nil || entries[0].Feedback.Verdict != AssetPriorityVerdictDefer {
			t.Fatalf("active feedback not attached: %+v", entries[0].Feedback)
		}
	}
}

func assetIDsForTest(items []*Asset) []int64 {
	out := make([]int64, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	return out
}

func TestAssetPriorityModelUpgradePreservesShadowSnapshot(t *testing.T) {
	d := priorityTestDB(t)
	store := d.Assets()
	marker := fmt.Sprintf("priority-shadow-%d", time.Now().UnixNano())
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain) VALUES('subdomain',$1,$1) RETURNING id`,
		marker+".example.test").Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	var refID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO asset_entry_scores(asset_ref_id,entry_kind,entry_key,priority_score,priority_band,model_version,profile_model_version)
VALUES($1,'asset','self',60,'high','asset-priority-v2','asset-profile-v1')`, refID); err != nil {
		t.Fatal(err)
	}
	score := 45.0
	completeness := 50.0
	if _, err := store.UpsertAssetEntryScore(AssetEntryScoreInput{
		AssetID: assetID, EntryKind: "asset", EntryKey: "self", PriorityScore: &score,
		PriorityBand: "normal", ScoreBasis: "inspection_only", ProfileCompleteness: &completeness,
		ProfileStatus: "incomplete", ScoreStatus: "current", Components: map[string]any{},
		Reasons: []map[string]any{}, MissingData: []string{}, ModelVersion: "asset-priority-v3",
		ProfileModelVersion: "asset-profile-v2", TriggerReason: "model_upgrade",
	}); err != nil {
		t.Fatal(err)
	}
	var oldModel, oldBand string
	var oldScore float64
	if err := d.QueryRow(`SELECT model_version, priority_score, priority_band FROM asset_entry_score_shadow WHERE asset_ref_id=$1`, refID).
		Scan(&oldModel, &oldScore, &oldBand); err != nil {
		t.Fatalf("shadow snapshot not captured: %v", err)
	}
	if oldModel != "asset-priority-v2" || oldScore != 60 || oldBand != "high" {
		t.Fatalf("shadow snapshot=%s/%v/%s, want asset-priority-v2/60/high", oldModel, oldScore, oldBand)
	}
	var liveVersion string
	var liveScore float64
	if err := d.QueryRow(`SELECT model_version, priority_score FROM asset_entry_scores WHERE asset_ref_id=$1`, refID).Scan(&liveVersion, &liveScore); err != nil {
		t.Fatal(err)
	}
	if liveVersion != "asset-priority-v3" || liveScore != 45 {
		t.Fatalf("live score=%s/%v, want asset-priority-v3/45", liveVersion, liveScore)
	}
}
