package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetPriorityModelAndCalibrationHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	store := m.pg.Assets()
	t.Cleanup(func() {
		_ = store.ActivateAssetPriorityModelConfig("asset-priority-v4", "asset-priority-v3")
	})

	// List models: the built-in active model and its shadow comparator are listed.
	rec := httptest.NewRecorder()
	s.listAssetPriorityModels(rec, httptest.NewRequest(http.MethodGet, "/api/asset-priorities/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list models status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Models             []db.AssetPriorityModelConfig `json:"models"`
		ActiveModelVersion string                        `json:"active_model_version"`
		ShadowModelVersion string                        `json:"shadow_model_version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.ActiveModelVersion == "" || listed.ShadowModelVersion == "" || len(listed.Models) < 2 {
		t.Fatalf("unexpected model list: %+v", listed)
	}

	// Upsert a new inactive version.
	version := fmt.Sprintf("api-model-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM asset_priority_model_configs WHERE model_version=$1`, version) })
	body := fmt.Sprintf(`{"model_version":%q,"description":"api test","config":{"algorithm":"bounded_v4","inspection_only_cap":44}}`, version)
	rec = httptest.NewRecorder()
	s.upsertAssetPriorityModel(rec, httptest.NewRequest(http.MethodPost, "/api/asset-priorities/models", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upsert model status=%d body=%s", rec.Code, rec.Body.String())
	}
	stored, err := store.GetAssetPriorityModelConfig(version)
	if err != nil || stored == nil || stored.Active {
		t.Fatalf("stored model=%+v err=%v", stored, err)
	}

	// Invalid configuration is rejected.
	rec = httptest.NewRecorder()
	s.upsertAssetPriorityModel(rec, httptest.NewRequest(http.MethodPost, "/api/asset-priorities/models",
		strings.NewReader(`{"model_version":"bad","config":{"algorithm":"mystery"}}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid config status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Activation rejects unknown versions before touching the queue.
	rec = httptest.NewRecorder()
	s.activateAssetPriorityModel(rec, httptest.NewRequest(http.MethodPost, "/api/asset-priorities/models/activate",
		strings.NewReader(`{"active_model_version":"does-not-exist"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown activation status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Shadow comparison responds with a structured payload.
	rec = httptest.NewRecorder()
	s.assetPriorityShadowComparison(rec, httptest.NewRequest(http.MethodGet, "/api/asset-priorities/shadow?top=5", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("shadow status=%d body=%s", rec.Code, rec.Body.String())
	}
	var shadow map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &shadow); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"active_model_version", "shadow_model_version", "compared_entries"} {
		if _, ok := shadow[key]; !ok {
			t.Fatalf("shadow response missing %s: %s", key, rec.Body.String())
		}
	}

	// Calibration returns both metrics fields and the actionable assessment.
	rec = httptest.NewRecorder()
	s.assetPriorityCalibration(rec, httptest.NewRequest(http.MethodGet, "/api/asset-priorities/calibration?days=30", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("calibration status=%d body=%s", rec.Code, rec.Body.String())
	}
	var calibration struct {
		ActiveModelVersion string           `json:"active_model_version"`
		ActionTotal        int              `json:"action_total"`
		Assessment         map[string]any   `json:"assessment"`
		Runs               []map[string]any `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &calibration); err != nil {
		t.Fatal(err)
	}
	if calibration.ActiveModelVersion == "" || calibration.Assessment == nil || calibration.Runs == nil {
		t.Fatalf("unexpected calibration payload: %s", rec.Body.String())
	}
	if _, ok := calibration.Assessment["recommendations"]; !ok {
		t.Fatalf("assessment missing recommendations: %s", rec.Body.String())
	}
}
