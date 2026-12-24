package agent

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestBuildAssetPriorityCalibrationAssessment(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cfg := DefaultAssetPriorityModelConfig()

	empty := BuildAssetPriorityCalibrationAssessment(&db.AssetPriorityCalibrationMetrics{}, &cfg, now)
	if empty.Status != "insufficient_data" || empty.AutoApply {
		t.Fatalf("empty assessment status=%q auto_apply=%v", empty.Status, empty.AutoApply)
	}

	healthy := BuildAssetPriorityCalibrationAssessment(&db.AssetPriorityCalibrationMetrics{
		ActionTotal: 20, NoNewInfoRate: 0.1, BlockedRate: 0.05,
		FeedbackByVerdict:    map[string]int{db.AssetPriorityVerdictKey: 9},
		ActiveNumericEntries: 15, ActiveRiskBacked: 12, ActiveInspectionOnly: 3, ActiveInsufficientData: 2,
	}, &cfg, now)
	if healthy.Status != "healthy" || len(healthy.Recommendations) != 0 {
		t.Fatalf("healthy assessment=%+v", healthy)
	}

	noisy := BuildAssetPriorityCalibrationAssessment(&db.AssetPriorityCalibrationMetrics{
		ActionTotal: 40, NoNewInfoRate: 0.65, BlockedRate: 0.1, RepeatedNoInfoActions: 6,
		FeedbackByVerdict:    map[string]int{db.AssetPriorityVerdictKey: 4, db.AssetPriorityVerdictFalsePositive: 4},
		ActiveNumericEntries: 8, ActiveRiskBacked: 2, ActiveInspectionOnly: 6, ActiveInsufficientData: 12,
	}, &cfg, now)
	if noisy.Status != "needs_attention" || noisy.AutoApply {
		t.Fatalf("noisy assessment status=%q auto_apply=%v", noisy.Status, noisy.AutoApply)
	}
	codes := map[string]bool{}
	for _, rec := range noisy.Recommendations {
		codes[rec.Code] = true
	}
	for _, want := range []string{
		"high_no_new_info_rate", "repeated_no_new_info_actions",
		"high_false_positive_rate", "high_insufficient_data_share",
	} {
		if !codes[want] {
			t.Fatalf("missing recommendation %s in %+v", want, noisy.Recommendations)
		}
	}
	if noisy.SuggestedConfig == nil || noisy.SuggestedVersion == "" {
		t.Fatalf("expected a suggested config version, got %+v", noisy.SuggestedConfig)
	}
	if noisy.SuggestedConfig.CooldownHours["http"] <= cfg.CooldownHours["http"] {
		t.Fatalf("expected longer http cooldown, got %d want > %d",
			noisy.SuggestedConfig.CooldownHours["http"], cfg.CooldownHours["http"])
	}
	if noisy.SuggestedConfig.InspectionOnlyCap >= cfg.InspectionOnlyCap {
		t.Fatalf("expected lower inspection cap, got %v want < %v",
			noisy.SuggestedConfig.InspectionOnlyCap, cfg.InspectionOnlyCap)
	}
	// The suggested config must remain valid for upsert.
	raw, err := json.Marshal(noisy.SuggestedConfig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAssetPriorityModelConfig(noisy.SuggestedVersion, raw); err != nil {
		t.Fatalf("suggested config is not valid: %v", err)
	}

	blocked := BuildAssetPriorityCalibrationAssessment(&db.AssetPriorityCalibrationMetrics{
		ActionTotal: 25, BlockedRate: 0.4,
	}, &cfg, now)
	found := false
	for _, rec := range blocked.Recommendations {
		if rec.Code == "high_blocked_rate" {
			found = true
			if rec.SuggestedConfigPatch != nil {
				t.Fatal("blocked rate is a scope/policy problem and must not propose a scoring patch")
			}
		}
	}
	if !found {
		t.Fatalf("missing high_blocked_rate recommendation: %+v", blocked.Recommendations)
	}
}

func TestAssetPriorityCalibrationRunPersistence(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	store := d.Assets()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_priority_calibration_runs WHERE active_model_version LIKE 'calibration-test-%'`)
	})
	version := "calibration-test-" + time.Now().UTC().Format("20060102150405.000000000")
	payload := json.RawMessage(`{"status":"healthy","recommendations":[]}`)
	first, inserted, err := store.RecordAssetPriorityCalibrationRun(version, "healthy", 3, payload, time.Hour)
	if err != nil || !inserted || first == nil {
		t.Fatalf("first calibration run inserted=%v run=%+v err=%v", inserted, first, err)
	}
	second, inserted, err := store.RecordAssetPriorityCalibrationRun(version, "healthy", 3, payload, time.Hour)
	if err != nil || inserted || second != nil {
		t.Fatalf("second calibration run inside interval inserted=%v run=%+v err=%v", inserted, second, err)
	}
	runs, err := store.ListAssetPriorityCalibrationRuns(5)
	if err != nil || len(runs) == 0 || runs[0].RunID != first.RunID {
		t.Fatalf("list calibration runs len=%d err=%v", len(runs), err)
	}
	// Also exercise the live path that the API and worker use.
	metrics, err := store.AssetPriorityCalibrationMetrics(nil, false, time.Now().UTC().AddDate(0, 0, -30))
	if err != nil {
		t.Fatalf("calibration metrics: %v", err)
	}
	if metrics == nil || metrics.ActiveModelVersion == "" {
		t.Fatalf("calibration metrics missing active model: %+v", metrics)
	}
}
