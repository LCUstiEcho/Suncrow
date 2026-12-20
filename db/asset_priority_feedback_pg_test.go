package db

import (
	"fmt"
	"testing"
	"time"
)

func TestAssetPriorityFeedbackAdjustsRankingAndCanBeRevoked(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_priority_feedback"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	companyID, _ := mergeTestCompany(t, d, "priority-feedback")
	stamp := time.Now().UnixNano()
	var assetID int64
	if err := d.QueryRow(`
INSERT INTO assets(type, domain, root_domain, company_id, quality)
VALUES ('subdomain', $1, $1, $2, 'ok') RETURNING id`,
		fmt.Sprintf("feedback-%d.test", stamp), companyID).Scan(&assetID); err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	var refID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
		t.Fatalf("find asset ref: %v", err)
	}
	var scoreID int64
	if err := d.QueryRow(`
INSERT INTO asset_entry_scores(asset_ref_id, entry_kind, entry_key, priority_score, priority_band, model_version, profile_model_version)
VALUES ($1, 'asset', 'entry-1', 60, 'normal', 'rules-v1', 'profile-v1')
RETURNING score_id`, refID).Scan(&scoreID); err != nil {
		t.Fatalf("insert score: %v", err)
	}

	actorID := int64(7)
	first, err := d.Assets().SetAssetPriorityFeedback(scoreID, AssetPriorityFeedbackInput{
		Verdict: AssetPriorityVerdictKey, Reason: "internet-facing VPN portal", TTL: 14 * 24 * time.Hour,
		ActorUserID: &actorID, ActorName: "tester",
	})
	if err != nil {
		t.Fatalf("set key feedback: %v", err)
	}
	if !first.Active || first.Adjustment != 8 {
		t.Fatalf("first feedback active=%v adjustment=%v", first.Active, first.Adjustment)
	}

	entries, err := d.Assets().ListGlobalAssetPriorityExplanationsForAsset(assetID)
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}
	if len(entries) != 1 || entries[0].EffectiveScore == nil || *entries[0].EffectiveScore != 68 {
		t.Fatalf("effective score after key feedback = %+v", entries)
	}
	if entries[0].Feedback == nil || entries[0].Feedback.Verdict != AssetPriorityVerdictKey {
		t.Fatalf("feedback not attached: %+v", entries[0].Feedback)
	}

	second, err := d.Assets().SetAssetPriorityFeedback(scoreID, AssetPriorityFeedbackInput{
		Verdict: AssetPriorityVerdictFalsePositive, Reason: "test fixture host", TTL: 14 * 24 * time.Hour,
		ActorName: "tester",
	})
	if err != nil {
		t.Fatalf("set false-positive feedback: %v", err)
	}
	history, err := d.Assets().ListAssetPriorityFeedback(scoreID, 10)
	if err != nil {
		t.Fatalf("list feedback history: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("feedback history length = %d, want 2", len(history))
	}
	foundSuperseded := false
	for _, item := range history {
		if item.FeedbackID == first.FeedbackID {
			if item.RevokedAt == nil || item.RevokeReason == "" {
				t.Fatalf("older feedback was not marked superseded: %+v", item)
			}
			foundSuperseded = true
		}
	}
	if !foundSuperseded {
		t.Fatal("older feedback row missing from history")
	}
	entries, err = d.Assets().ListGlobalAssetPriorityExplanationsForAsset(assetID)
	if err != nil {
		t.Fatalf("list entries after second verdict: %v", err)
	}
	if entries[0].EffectiveScore == nil || *entries[0].EffectiveScore != 45 {
		t.Fatalf("effective score after false-positive feedback = %+v", entries[0].EffectiveScore)
	}

	if _, err := d.Assets().RevokeAssetPriorityFeedback(second.FeedbackID, "tester", "was wrong"); err != nil {
		t.Fatalf("revoke feedback: %v", err)
	}
	entries, err = d.Assets().ListGlobalAssetPriorityExplanationsForAsset(assetID)
	if err != nil {
		t.Fatalf("list entries after revoke: %v", err)
	}
	if entries[0].Feedback != nil || entries[0].EffectiveScore == nil || *entries[0].EffectiveScore != 60 {
		t.Fatalf("effective score after revoke = %+v feedback=%+v", entries[0].EffectiveScore, entries[0].Feedback)
	}

	if _, err := d.Exec(`UPDATE asset_entry_priority_feedback SET expires_at = now() - interval '1 hour' WHERE score_id=$1`, scoreID); err != nil {
		t.Fatalf("expire feedback: %v", err)
	}
	entries, err = d.Assets().ListGlobalAssetPriorityExplanationsForAsset(assetID)
	if err != nil {
		t.Fatalf("list entries after expiry: %v", err)
	}
	if entries[0].Feedback != nil {
		t.Fatalf("expired feedback must not stay attached: %+v", entries[0].Feedback)
	}
}
