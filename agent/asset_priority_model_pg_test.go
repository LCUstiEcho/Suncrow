package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestAssetPriorityModelConfigValidation(t *testing.T) {
	valid := DefaultAssetPriorityModelConfig()
	valid.BandHigh = 90
	if _, err := ParseAssetPriorityModelConfig("bad-bands", mustPriorityConfigJSON(t, valid)); err == nil {
		t.Fatal("expected invalid band ordering to be rejected")
	}
	badAlgorithm := DefaultAssetPriorityModelConfig()
	badAlgorithm.Algorithm = "mystery"
	if _, err := ParseAssetPriorityModelConfig("bad-algo", mustPriorityConfigJSON(t, badAlgorithm)); err == nil {
		t.Fatal("expected unknown algorithm to be rejected")
	}
	partial := map[string]any{"algorithm": "branched_v3", "inspection_only_cap": 42}
	parsed, err := ParseAssetPriorityModelConfig("partial-v3", mustPriorityConfigJSON(t, partial))
	if err != nil {
		t.Fatalf("partial config: %v", err)
	}
	if parsed.InspectionOnlyCap != 42 || parsed.Weights["risk_backed"]["weakness"] != 45 {
		t.Fatalf("partial config defaults not filled: %+v", parsed)
	}
}

func TestAssetPriorityModelShadowDoubleComputationAndSwitch(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	store := d.Assets()
	if err := store.ActivateAssetPriorityModelConfig(assetPriorityModelVersion, assetPriorityLegacyModelVersion); err != nil {
		t.Fatalf("reset model selection: %v", err)
	}
	stamp := time.Now().UnixNano()
	domain := fmt.Sprintf("model-shadow-%d.example.test", stamp)
	assetURL := "https://" + domain + "/"
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, domain).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	var assetID int64
	if err := d.QueryRow(`
INSERT INTO assets(type, domain, root_domain, url, service_type, company_id)
VALUES ('subdomain', $1, $1, $2, 'http', $3) RETURNING id`, domain, assetURL, companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_http_details WHERE asset_id=$1`, assetID)
		_, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})
	if _, err := d.Exec(`
INSERT INTO asset_http_details(asset_id, url, final_url, status_code, server, observed_at, source)
VALUES ($1, $2, $2, 200, 'nginx', now(), 'test')`, assetID, assetURL); err != nil {
		t.Fatalf("insert http detail: %v", err)
	}

	// v4 active: the directly observed entry gets an inspection-only score,
	// while the shadow v2 replay leaves it empty (weight gate 30 < 60).
	if _, err := RecomputeGlobalAssetPriorityByID(context.Background(), store, assetID); err != nil {
		t.Fatalf("v3 recompute: %v", err)
	}
	var liveModel, liveBasis string
	var liveScore *float64
	if err := d.QueryRow(`
SELECT es.model_version, es.priority_score, COALESCE(es.score_basis,'')
FROM asset_entry_scores es JOIN asset_refs ar ON ar.id=es.asset_ref_id
WHERE ar.plane='external' AND ar.local_id=$1 AND es.entry_kind='asset' AND es.entry_key='self'`,
		assetID).Scan(&liveModel, &liveScore, &liveBasis); err != nil {
		t.Fatalf("read live v4 score: %v", err)
	}
	if liveModel != assetPriorityModelVersion || liveScore == nil || liveBasis != "inspection_only" {
		t.Fatalf("live v4 model=%q score=%v basis=%q", liveModel, liveScore, liveBasis)
	}
	var activeModel, shadowModel, activeBasis, shadowBasis string
	var activeScore, shadowScore *float64
	if err := d.QueryRow(`
SELECT ss.active_model_version, ss.shadow_model_version, ss.active_score, ss.shadow_score,
       ss.active_basis, ss.shadow_basis
FROM asset_entry_shadow_scores ss
JOIN asset_refs ar ON ar.id=ss.asset_ref_id
JOIN asset_entry_scores es ON es.score_id=ss.score_id
WHERE ar.plane='external' AND ar.local_id=$1 AND es.entry_kind='asset' AND es.entry_key='self'`,
		assetID).Scan(&activeModel, &shadowModel, &activeScore, &shadowScore, &activeBasis, &shadowBasis); err != nil {
		t.Fatalf("read shadow result: %v", err)
	}
	if activeModel != assetPriorityModelVersion || shadowModel != assetPriorityLegacyModelVersion ||
		activeScore == nil || shadowScore != nil || activeBasis != "inspection_only" {
		t.Fatalf("shadow row active=(%s,%v,%s) shadow=(%s,%v,%s)",
			activeModel, activeScore, activeBasis, shadowModel, shadowScore, shadowBasis)
	}
	comparison, err := store.AssetPriorityShadowComparison(&companyID, false, 10)
	if err != nil {
		t.Fatalf("shadow comparison: %v", err)
	}
	if comparison.ComparedEntries < 2 || comparison.LostEntries < 1 || comparison.ShadowEmpty < 1 {
		t.Fatalf("comparison=%+v, want compared/lost/shadow-empty entries", comparison)
	}

	// Switch live scoring to legacy v2 and keep v4 as the comparator.
	if err := store.ActivateAssetPriorityModelConfig(assetPriorityLegacyModelVersion, assetPriorityModelVersion); err != nil {
		t.Fatalf("activate legacy model: %v", err)
	}
	result, err := RecomputeGlobalAssetPriorityByID(context.Background(), store, assetID)
	if err != nil {
		t.Fatalf("v2 recompute: %v", err)
	}
	if result.ModelVersion != assetPriorityLegacyModelVersion {
		t.Fatalf("result model=%q, want legacy", result.ModelVersion)
	}
	if err := d.QueryRow(`
SELECT es.model_version, es.priority_score, COALESCE(es.score_basis,'')
FROM asset_entry_scores es JOIN asset_refs ar ON ar.id=es.asset_ref_id
WHERE ar.plane='external' AND ar.local_id=$1 AND es.entry_kind='asset' AND es.entry_key='self'`,
		assetID).Scan(&liveModel, &liveScore, &liveBasis); err != nil {
		t.Fatalf("read live v2 score: %v", err)
	}
	if liveModel != assetPriorityLegacyModelVersion || liveScore != nil {
		t.Fatalf("live v2 model=%q score=%v, want null score under legacy gate", liveModel, liveScore)
	}
	comparison, err = store.AssetPriorityShadowComparison(&companyID, false, 10)
	if err != nil {
		t.Fatalf("reverse shadow comparison: %v", err)
	}
	if comparison.ActiveModelVersion != assetPriorityLegacyModelVersion ||
		comparison.ShadowModelVersion != assetPriorityModelVersion ||
		comparison.RescuedEntries < 1 || comparison.ActiveEmpty < 1 {
		t.Fatalf("reverse comparison=%+v, want v4 shadow rescuing empty v2 entries", comparison)
	}

	// A custom configuration version changes the live cap without a code change.
	custom := DefaultAssetPriorityModelConfig()
	custom.InspectionOnlyCap = 40
	customVersion := fmt.Sprintf("asset-priority-cap-%d", stamp)
	t.Cleanup(func() {
		_ = store.ActivateAssetPriorityModelConfig(assetPriorityModelVersion, AssetPriorityV3ModelConfig().ModelVersion)
		_, _ = d.Exec(`DELETE FROM asset_priority_model_configs WHERE model_version=$1`, customVersion)
	})
	raw := mustPriorityConfigJSON(t, custom)
	if _, err := store.UpsertAssetPriorityModelConfig(customVersion, "test cap", raw); err != nil {
		t.Fatalf("upsert custom config: %v", err)
	}
	if err := store.ActivateAssetPriorityModelConfig(customVersion, ""); err != nil {
		t.Fatalf("activate custom config: %v", err)
	}
	if _, err := RecomputeGlobalAssetPriorityByID(context.Background(), store, assetID); err != nil {
		t.Fatalf("custom recompute: %v", err)
	}
	if err := d.QueryRow(`
SELECT es.priority_score
FROM asset_entry_scores es JOIN asset_refs ar ON ar.id=es.asset_ref_id
WHERE ar.plane='external' AND ar.local_id=$1 AND es.entry_kind='asset' AND es.entry_key='self'`,
		assetID).Scan(&liveScore); err != nil {
		t.Fatalf("read capped score: %v", err)
	}
	if liveScore == nil || *liveScore > 40 {
		t.Fatalf("custom cap score=%v, want <= 40", liveScore)
	}
	if _, err := store.UpsertAssetPriorityModelConfig(customVersion, "mutated", raw); err == nil {
		t.Fatal("expected mutable active config to remain immutable")
	}
	if err := store.ActivateAssetPriorityModelConfig(assetPriorityModelVersion, AssetPriorityV3ModelConfig().ModelVersion); err != nil {
		t.Fatalf("restore default models: %v", err)
	}
}

func mustPriorityConfigJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
