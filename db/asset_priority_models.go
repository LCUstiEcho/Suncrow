package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// AssetPriorityModelConfig is one versioned scoring configuration. Config is
// validated and normalised by the agent package before it is stored here.
type AssetPriorityModelConfig struct {
	ModelVersion string          `json:"model_version"`
	Active       bool            `json:"active"`
	Shadow       bool            `json:"shadow"`
	Description  string          `json:"description"`
	Config       json.RawMessage `json:"config"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

const assetPriorityModelConfigCols = `model_version, active, shadow, description, config_json, created_at, updated_at`

func scanAssetPriorityModelConfig(row interface{ Scan(...any) error }) (*AssetPriorityModelConfig, error) {
	var item AssetPriorityModelConfig
	if err := row.Scan(&item.ModelVersion, &item.Active, &item.Shadow, &item.Description,
		&item.Config, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return nil, err
	}
	if len(item.Config) == 0 {
		item.Config = json.RawMessage(`{}`)
	}
	return &item, nil
}

// ListAssetPriorityModelConfigs returns every configured scoring version.
func (s *AssetStore) ListAssetPriorityModelConfigs() ([]AssetPriorityModelConfig, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	rows, err := s.db.Query(`SELECT ` + assetPriorityModelConfigCols + `
FROM asset_priority_model_configs
ORDER BY active DESC, shadow DESC, model_version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AssetPriorityModelConfig, 0)
	for rows.Next() {
		item, err := scanAssetPriorityModelConfig(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// GetAssetPriorityModelConfig returns one configured version or nil when it
// does not exist.
func (s *AssetStore) GetAssetPriorityModelConfig(modelVersion string) (*AssetPriorityModelConfig, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	modelVersion = strings.TrimSpace(modelVersion)
	if modelVersion == "" {
		return nil, nil
	}
	item, err := scanAssetPriorityModelConfig(s.db.QueryRow(
		`SELECT `+assetPriorityModelConfigCols+` FROM asset_priority_model_configs WHERE model_version=$1`, modelVersion))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

// ActiveAssetPriorityModelConfig returns the live scoring configuration, or
// nil when no row is flagged active (callers then use the built-in v3 default).
func (s *AssetStore) ActiveAssetPriorityModelConfig() (*AssetPriorityModelConfig, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	item, err := scanAssetPriorityModelConfig(s.db.QueryRow(
		`SELECT ` + assetPriorityModelConfigCols + ` FROM asset_priority_model_configs WHERE active LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

// ShadowAssetPriorityModelConfig returns the comparator used for online
// double-scoring, or nil when shadow scoring is disabled.
func (s *AssetStore) ShadowAssetPriorityModelConfig() (*AssetPriorityModelConfig, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	item, err := scanAssetPriorityModelConfig(s.db.QueryRow(
		`SELECT ` + assetPriorityModelConfigCols + ` FROM asset_priority_model_configs WHERE shadow LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

// UpsertAssetPriorityModelConfig creates or updates an inactive configuration.
// The active configuration is immutable so an operator can never silently
// change the meaning of already-persisted model_version values.
func (s *AssetStore) UpsertAssetPriorityModelConfig(modelVersion, description string, config json.RawMessage) (*AssetPriorityModelConfig, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	modelVersion = strings.TrimSpace(modelVersion)
	if modelVersion == "" || len(modelVersion) > 120 {
		return nil, fmt.Errorf("model version is required and must be at most 120 characters")
	}
	if len(strings.TrimSpace(string(config))) == 0 || !json.Valid(config) {
		return nil, fmt.Errorf("model config must be valid JSON")
	}
	existing, err := s.GetAssetPriorityModelConfig(modelVersion)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.Active {
		return nil, fmt.Errorf("active model configuration %q is immutable; create a new model version", modelVersion)
	}
	if len(description) > 500 {
		description = description[:500]
	}
	item, err := scanAssetPriorityModelConfig(s.db.QueryRow(`
INSERT INTO asset_priority_model_configs(model_version, description, config_json)
VALUES ($1, $2, $3::jsonb)
ON CONFLICT (model_version) DO UPDATE SET
    description = EXCLUDED.description,
    config_json = EXCLUDED.config_json,
    updated_at = now()
RETURNING `+assetPriorityModelConfigCols, modelVersion, description, config))
	if err != nil {
		return nil, err
	}
	return item, nil
}

// ActivateAssetPriorityModelConfig selects the live scoring version and an
// optional shadow comparator. It clears previous shadow evaluation rows because
// they belong to the old active/shadow pair.
func (s *AssetStore) ActivateAssetPriorityModelConfig(activeVersion, shadowVersion string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("asset store is unavailable")
	}
	activeVersion = strings.TrimSpace(activeVersion)
	shadowVersion = strings.TrimSpace(shadowVersion)
	if activeVersion == "" {
		return fmt.Errorf("active model version is required")
	}
	if activeVersion == shadowVersion {
		return fmt.Errorf("shadow model version must differ from the active model version")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	required := []string{activeVersion}
	if shadowVersion != "" {
		required = append(required, shadowVersion)
	}
	var found int
	if err := tx.QueryRow(`SELECT count(*) FROM asset_priority_model_configs WHERE model_version = ANY($1::text[])`,
		required).Scan(&found); err != nil {
		return err
	}
	if found != len(required) {
		return fmt.Errorf("one or more model versions are not configured")
	}
	if _, err := tx.Exec(`UPDATE asset_priority_model_configs
SET active = false, shadow = false, updated_at = now()
WHERE active OR shadow`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE asset_priority_model_configs SET active = true, updated_at = now()
WHERE model_version = $1`, activeVersion); err != nil {
		return err
	}
	if shadowVersion != "" {
		if _, err := tx.Exec(`UPDATE asset_priority_model_configs SET shadow = true, updated_at = now()
WHERE model_version = $1`, shadowVersion); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM asset_entry_shadow_scores`); err != nil {
		return err
	}
	return tx.Commit()
}

// AssetEntryShadowScoreInput is one comparator result written beside a live
// score row.
type AssetEntryShadowScoreInput struct {
	ScoreID            int64
	AssetID            int64
	EntryKind          string
	EntryKey           string
	ActiveModelVersion string
	ShadowModelVersion string
	ActiveScore        *float64
	ActiveBand         string
	ActiveBasis        string
	ShadowScore        *float64
	ShadowBand         string
	ShadowBasis        string
	ShadowComponents   any
	ShadowMissing      any
}

// UpsertAssetEntryShadowScore stores the comparator result for a live score.
func (s *AssetStore) UpsertAssetEntryShadowScore(input AssetEntryShadowScoreInput) error {
	if s == nil || s.db == nil || input.ScoreID <= 0 || input.AssetID <= 0 {
		return fmt.Errorf("shadow score requires score and asset ids")
	}
	if input.ActiveModelVersion == "" || input.ShadowModelVersion == "" ||
		input.ActiveModelVersion == input.ShadowModelVersion {
		return fmt.Errorf("shadow score requires two distinct model versions")
	}
	components, err := json.Marshal(input.ShadowComponents)
	if err != nil {
		return err
	}
	if input.ShadowComponents == nil {
		components = []byte(`{}`)
	}
	missing, err := json.Marshal(input.ShadowMissing)
	if err != nil {
		return err
	}
	if input.ShadowMissing == nil {
		missing = []byte(`[]`)
	}
	_, err = s.db.Exec(`
INSERT INTO asset_entry_shadow_scores(
    score_id, asset_ref_id, entry_kind, entry_key,
    active_model_version, shadow_model_version,
    active_score, active_band, active_basis,
    shadow_score, shadow_band, shadow_basis, score_delta,
    shadow_components, shadow_missing, evaluated_at
)
SELECT $1, ar.id, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
       CASE WHEN $7::double precision IS NULL OR $10::double precision IS NULL
            THEN NULL ELSE $7::double precision - $10::double precision END,
       $13::jsonb, $14::jsonb, now()
FROM asset_refs ar
WHERE ar.plane='external' AND ar.local_id=$2
ON CONFLICT (score_id, shadow_model_version) DO UPDATE SET
    asset_ref_id = EXCLUDED.asset_ref_id,
    entry_kind = EXCLUDED.entry_kind,
    entry_key = EXCLUDED.entry_key,
    active_model_version = EXCLUDED.active_model_version,
    shadow_model_version = EXCLUDED.shadow_model_version,
    active_score = EXCLUDED.active_score,
    active_band = EXCLUDED.active_band,
    active_basis = EXCLUDED.active_basis,
    shadow_score = EXCLUDED.shadow_score,
    shadow_band = EXCLUDED.shadow_band,
    shadow_basis = EXCLUDED.shadow_basis,
    score_delta = EXCLUDED.score_delta,
    shadow_components = EXCLUDED.shadow_components,
    shadow_missing = EXCLUDED.shadow_missing,
    evaluated_at = now()`,
		input.ScoreID, input.AssetID, input.EntryKind, input.EntryKey,
		input.ActiveModelVersion, input.ShadowModelVersion,
		input.ActiveScore, input.ActiveBand, input.ActiveBasis,
		input.ShadowScore, input.ShadowBand, input.ShadowBasis,
		components, missing)
	return err
}

type AssetPriorityShadowSample struct {
	AssetID     int64    `json:"asset_id"`
	EntryKind   string   `json:"entry_kind"`
	EntryKey    string   `json:"entry_key"`
	ActiveScore *float64 `json:"active_score"`
	ShadowScore *float64 `json:"shadow_score"`
	ActiveBand  string   `json:"active_band"`
	ShadowBand  string   `json:"shadow_band"`
	ActiveBasis string   `json:"active_basis"`
	ShadowBasis string   `json:"shadow_basis"`
	ScoreDelta  *float64 `json:"score_delta,omitempty"`
}

type AssetPriorityBandMigration struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"`
}

type AssetPriorityShadowComparison struct {
	ActiveModelVersion   string                       `json:"active_model_version"`
	ShadowModelVersion   string                       `json:"shadow_model_version"`
	ComparedEntries      int                          `json:"compared_entries"`
	ActiveNumeric        int                          `json:"active_numeric"`
	ShadowNumeric        int                          `json:"shadow_numeric"`
	ActiveRiskBacked     int                          `json:"active_risk_backed"`
	ShadowRiskBacked     int                          `json:"shadow_risk_backed"`
	ActiveInspectionOnly int                          `json:"active_inspection_only"`
	ShadowInspectionOnly int                          `json:"shadow_inspection_only"`
	ActiveEmpty          int                          `json:"active_empty"`
	ShadowEmpty          int                          `json:"shadow_empty"`
	RescuedEntries       int                          `json:"rescued_entries"`
	LostEntries          int                          `json:"lost_entries"`
	BasisChanges         int                          `json:"basis_changes"`
	BandChanges          int                          `json:"band_changes"`
	AverageScoreDelta    float64                      `json:"average_score_delta"`
	BandMigrations       []AssetPriorityBandMigration `json:"band_migrations"`
	TopK                 int                          `json:"top_k"`
	TopKOverlap          int                          `json:"top_k_overlap"`
	TopKActive           []AssetPriorityShadowSample  `json:"top_k_active"`
	TopKShadow           []AssetPriorityShadowSample  `json:"top_k_shadow"`
	LargestDeltas        []AssetPriorityShadowSample  `json:"largest_deltas"`
}

const priorityCompanyAssetFilterSQL = `
JOIN asset_refs ar ON ar.id = es.asset_ref_id AND ar.plane = 'external'
JOIN assets a ON a.id = ar.local_id
WHERE ($1::bigint IS NULL OR a.company_id = $1::bigint)
  AND (NOT $2::boolean OR a.company_id IS NULL)`

// AssetPriorityShadowComparison summarizes the comparator rows for the active
// and shadow model versions currently selected.
func (s *AssetStore) AssetPriorityShadowComparison(companyID *int64, unassigned bool, topN int) (*AssetPriorityShadowComparison, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	if topN <= 0 {
		topN = 20
	}
	if topN > 100 {
		topN = 100
	}
	companyArg, unassignedOnly := priorityCompanyScope(companyID, unassigned)
	out := &AssetPriorityShadowComparison{
		BandMigrations: []AssetPriorityBandMigration{},
		TopKActive:     []AssetPriorityShadowSample{},
		TopKShadow:     []AssetPriorityShadowSample{},
		LargestDeltas:  []AssetPriorityShadowSample{},
		TopK:           topN,
	}
	active, err := s.ActiveAssetPriorityModelConfig()
	if err != nil {
		return nil, err
	}
	if active == nil {
		return out, nil
	}
	out.ActiveModelVersion = active.ModelVersion
	shadow, err := s.ShadowAssetPriorityModelConfig()
	if err != nil {
		return nil, err
	}
	if shadow == nil || shadow.ModelVersion == active.ModelVersion {
		return out, nil
	}
	out.ShadowModelVersion = shadow.ModelVersion

	pairCTE := `
WITH pair AS (
    SELECT ss.asset_ref_id, ar.local_id AS asset_id, ss.entry_kind, ss.entry_key,
           ss.active_score, ss.shadow_score, ss.active_band, ss.shadow_band,
           ss.active_basis, ss.shadow_basis, ss.score_delta
    FROM asset_entry_shadow_scores ss
    JOIN asset_refs ar ON ar.id = ss.asset_ref_id AND ar.plane='external'
    JOIN assets a ON a.id = ar.local_id
    WHERE ss.active_model_version = $1
      AND ss.shadow_model_version = $2
      AND ($3::bigint IS NULL OR a.company_id = $3::bigint)
      AND (NOT $4::boolean OR a.company_id IS NULL)
)`
	if err := s.db.QueryRow(pairCTE+`
SELECT count(*),
       count(*) FILTER (WHERE active_score IS NOT NULL),
       count(*) FILTER (WHERE shadow_score IS NOT NULL),
       count(*) FILTER (WHERE active_basis = 'risk_backed'),
       count(*) FILTER (WHERE shadow_basis = 'risk_backed'),
       count(*) FILTER (WHERE active_basis = 'inspection_only'),
       count(*) FILTER (WHERE shadow_basis = 'inspection_only'),
       count(*) FILTER (WHERE active_score IS NULL),
       count(*) FILTER (WHERE shadow_score IS NULL),
       count(*) FILTER (WHERE active_score IS NULL AND shadow_score IS NOT NULL),
       count(*) FILTER (WHERE active_score IS NOT NULL AND shadow_score IS NULL),
       count(*) FILTER (WHERE active_basis IS DISTINCT FROM shadow_basis),
       count(*) FILTER (WHERE active_band IS DISTINCT FROM shadow_band),
       COALESCE(avg(score_delta), 0)
FROM pair`, active.ModelVersion, shadow.ModelVersion, companyArg, unassignedOnly).Scan(
		&out.ComparedEntries, &out.ActiveNumeric, &out.ShadowNumeric,
		&out.ActiveRiskBacked, &out.ShadowRiskBacked,
		&out.ActiveInspectionOnly, &out.ShadowInspectionOnly,
		&out.ActiveEmpty, &out.ShadowEmpty,
		&out.RescuedEntries, &out.LostEntries,
		&out.BasisChanges, &out.BandChanges, &out.AverageScoreDelta); err != nil {
		return nil, err
	}

	migrationRows, err := s.db.Query(pairCTE+`
SELECT active_band, shadow_band, count(*)
FROM pair
WHERE active_band IS DISTINCT FROM shadow_band
GROUP BY active_band, shadow_band
ORDER BY count(*) DESC, active_band, shadow_band`, active.ModelVersion, shadow.ModelVersion, companyArg, unassignedOnly)
	if err != nil {
		return nil, err
	}
	for migrationRows.Next() {
		var item AssetPriorityBandMigration
		if err := migrationRows.Scan(&item.From, &item.To, &item.Count); err != nil {
			migrationRows.Close()
			return nil, err
		}
		out.BandMigrations = append(out.BandMigrations, item)
	}
	if err := migrationRows.Close(); err != nil {
		return nil, err
	}

	loadSamples := func(order string, where string, args ...any) ([]AssetPriorityShadowSample, error) {
		query := pairCTE + `
SELECT asset_id, entry_kind, entry_key, active_score, shadow_score,
       active_band, shadow_band, active_basis, shadow_basis, score_delta
FROM pair ` + where + ` ORDER BY ` + order + ` LIMIT $5`
		base := []any{active.ModelVersion, shadow.ModelVersion, companyArg, unassignedOnly}
		rows, err := s.db.Query(query, append(base, topN)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		samples := make([]AssetPriorityShadowSample, 0)
		for rows.Next() {
			var item AssetPriorityShadowSample
			var activeScore, shadowScore, delta sql.NullFloat64
			if err := rows.Scan(&item.AssetID, &item.EntryKind, &item.EntryKey,
				&activeScore, &shadowScore, &item.ActiveBand, &item.ShadowBand,
				&item.ActiveBasis, &item.ShadowBasis, &delta); err != nil {
				return nil, err
			}
			if activeScore.Valid {
				v := activeScore.Float64
				item.ActiveScore = &v
			}
			if shadowScore.Valid {
				v := shadowScore.Float64
				item.ShadowScore = &v
			}
			if delta.Valid {
				v := delta.Float64
				item.ScoreDelta = &v
			}
			samples = append(samples, item)
		}
		return samples, rows.Err()
	}
	if out.TopKActive, err = loadSamples(
		`(active_score IS NULL), active_score DESC NULLS LAST,
         CASE WHEN active_basis='risk_backed' THEN 0 ELSE 1 END,
         asset_id, entry_kind, entry_key`, ``); err != nil {
		return nil, err
	}
	if out.TopKShadow, err = loadSamples(
		`(shadow_score IS NULL), shadow_score DESC NULLS LAST,
         CASE WHEN shadow_basis='risk_backed' THEN 0 ELSE 1 END,
         asset_id, entry_kind, entry_key`, ``); err != nil {
		return nil, err
	}
	if out.LargestDeltas, err = loadSamples(
		`abs(score_delta) DESC NULLS LAST, asset_id, entry_kind, entry_key`,
		`WHERE score_delta IS NOT NULL`); err != nil {
		return nil, err
	}
	activeTop := make(map[string]struct{}, len(out.TopKActive))
	for _, item := range out.TopKActive {
		activeTop[fmt.Sprintf("%d|%s|%s", item.AssetID, item.EntryKind, item.EntryKey)] = struct{}{}
	}
	for _, item := range out.TopKShadow {
		if _, ok := activeTop[fmt.Sprintf("%d|%s|%s", item.AssetID, item.EntryKind, item.EntryKey)]; ok {
			out.TopKOverlap++
		}
	}
	return out, nil
}

type AssetPriorityResultCount struct {
	Result string `json:"result"`
	Count  int    `json:"count"`
}

type AssetPriorityCalibrationMetrics struct {
	Since                  time.Time                  `json:"since"`
	ActiveModelVersion     string                     `json:"active_model_version"`
	ActionTotal            int                        `json:"action_total"`
	ActionsByResult        []AssetPriorityResultCount `json:"actions_by_result"`
	NoNewInfoRate          float64                    `json:"no_new_info_rate"`
	BlockedRate            float64                    `json:"blocked_rate"`
	RepeatedNoInfoActions  int                        `json:"repeated_no_info_actions"`
	DecisionsByType        map[string]int             `json:"decisions_by_type"`
	FeedbackByVerdict      map[string]int             `json:"feedback_by_verdict"`
	ActiveNumericEntries   int                        `json:"active_numeric_entries"`
	ActiveRiskBacked       int                        `json:"active_risk_backed_entries"`
	ActiveInspectionOnly   int                        `json:"active_inspection_only_entries"`
	ActiveInsufficientData int                        `json:"active_insufficient_data_entries"`
}

// AssetPriorityCalibrationMetrics returns the observed inputs used to decide
// whether a calibration run should propose a new model configuration. It does
// not change scoring by itself.
func (s *AssetStore) AssetPriorityCalibrationMetrics(companyID *int64, unassigned bool, since time.Time) (*AssetPriorityCalibrationMetrics, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	if since.IsZero() {
		since = time.Now().UTC().AddDate(0, 0, -30)
	}
	companyArg, unassignedOnly := priorityCompanyScope(companyID, unassigned)
	out := &AssetPriorityCalibrationMetrics{
		Since:             since.UTC(),
		ActionsByResult:   []AssetPriorityResultCount{},
		DecisionsByType:   map[string]int{},
		FeedbackByVerdict: map[string]int{},
	}
	if active, err := s.ActiveAssetPriorityModelConfig(); err != nil {
		return nil, err
	} else if active != nil {
		out.ActiveModelVersion = active.ModelVersion
	}
	rows, err := s.db.Query(`
SELECT l.result, count(*)
FROM asset_entry_action_log l
JOIN assets a ON a.id = l.asset_id
WHERE l.executed_at >= $3
  AND ($1::bigint IS NULL OR a.company_id = $1::bigint)
  AND (NOT $2::boolean OR a.company_id IS NULL)
GROUP BY l.result
ORDER BY count(*) DESC, l.result`, companyArg, unassignedOnly, since)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item AssetPriorityResultCount
		if err := rows.Scan(&item.Result, &item.Count); err != nil {
			rows.Close()
			return nil, err
		}
		out.ActionsByResult = append(out.ActionsByResult, item)
		out.ActionTotal += item.Count
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, item := range out.ActionsByResult {
		if out.ActionTotal == 0 {
			break
		}
		switch item.Result {
		case "success_no_new_info":
			out.NoNewInfoRate = float64(item.Count) / float64(out.ActionTotal)
		case "blocked":
			out.BlockedRate = float64(item.Count) / float64(out.ActionTotal)
		}
	}
	if err := s.db.QueryRow(`
WITH ordered AS (
    SELECT l.result, l.executed_at,
           LAG(l.result) OVER w AS prev_result,
           LAG(l.executed_at) OVER w AS prev_at
    FROM asset_entry_action_log l
    JOIN assets a ON a.id = l.asset_id
    WHERE l.executed_at >= $3
      AND ($1::bigint IS NULL OR a.company_id = $1::bigint)
      AND (NOT $2::boolean OR a.company_id IS NULL)
    WINDOW w AS (PARTITION BY l.asset_id, l.entry_kind, l.entry_key, l.action_type
                 ORDER BY l.executed_at, l.action_log_id)
)
SELECT count(*) FILTER (
    WHERE result = 'success_no_new_info'
      AND prev_result = 'success_no_new_info'
      AND executed_at - prev_at < interval '7 days'
) FROM ordered`, companyArg, unassignedOnly, since).Scan(&out.RepeatedNoInfoActions); err != nil {
		return nil, err
	}
	decisionRows, err := s.db.Query(`
SELECT d.decision, count(*)
FROM asset_priority_decisions d
JOIN asset_entry_scores es ON es.score_id = d.score_id
JOIN asset_refs ar ON ar.id = es.asset_ref_id AND ar.plane='external'
JOIN assets a ON a.id = ar.local_id
WHERE d.created_at >= $3
  AND ($1::bigint IS NULL OR a.company_id = $1::bigint)
  AND (NOT $2::boolean OR a.company_id IS NULL)
GROUP BY d.decision`, companyArg, unassignedOnly, since)
	if err != nil {
		return nil, err
	}
	for decisionRows.Next() {
		var name string
		var count int
		if err := decisionRows.Scan(&name, &count); err != nil {
			decisionRows.Close()
			return nil, err
		}
		out.DecisionsByType[name] = count
	}
	if err := decisionRows.Close(); err != nil {
		return nil, err
	}
	feedbackRows, err := s.db.Query(`
SELECT f.verdict, count(*)
FROM asset_entry_priority_feedback f
JOIN asset_entry_scores es ON es.score_id = f.score_id
JOIN asset_refs ar ON ar.id = es.asset_ref_id AND ar.plane='external'
JOIN assets a ON a.id = ar.local_id
WHERE f.created_at >= $3 AND f.revoked_at IS NULL
  AND ($1::bigint IS NULL OR a.company_id = $1::bigint)
  AND (NOT $2::boolean OR a.company_id IS NULL)
GROUP BY f.verdict`, companyArg, unassignedOnly, since)
	if err != nil {
		return nil, err
	}
	for feedbackRows.Next() {
		var name string
		var count int
		if err := feedbackRows.Scan(&name, &count); err != nil {
			feedbackRows.Close()
			return nil, err
		}
		out.FeedbackByVerdict[name] = count
	}
	if err := feedbackRows.Close(); err != nil {
		return nil, err
	}
	if out.ActiveModelVersion != "" {
		if err := s.db.QueryRow(`
SELECT count(*) FILTER (WHERE es.priority_score IS NOT NULL),
       count(*) FILTER (WHERE es.score_basis='risk_backed'),
       count(*) FILTER (WHERE es.score_basis='inspection_only'),
       count(*) FILTER (WHERE es.priority_score IS NULL)
FROM asset_entry_scores es
JOIN asset_refs ar ON ar.id = es.asset_ref_id AND ar.plane='external'
JOIN assets a ON a.id = ar.local_id
WHERE es.model_version = $3
  AND ($1::bigint IS NULL OR a.company_id = $1::bigint)
  AND (NOT $2::boolean OR a.company_id IS NULL)`,
			companyArg, unassignedOnly, out.ActiveModelVersion).Scan(
			&out.ActiveNumericEntries, &out.ActiveRiskBacked, &out.ActiveInspectionOnly, &out.ActiveInsufficientData); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AssetPriorityCalibrationRun is one persisted calibration assessment.
type AssetPriorityCalibrationRun struct {
	RunID              int64           `json:"run_id"`
	EvaluatedAt        time.Time       `json:"evaluated_at"`
	ActiveModelVersion string          `json:"active_model_version"`
	Status             string          `json:"status"`
	ActionTotal        int             `json:"action_total"`
	Assessment         json.RawMessage `json:"assessment"`
}

// RecordAssetPriorityCalibrationRun stores a calibration assessment unless a
// run already exists inside minInterval. It returns inserted=false when the
// interval prevents a new row, which keeps periodic workers idempotent.
func (s *AssetStore) RecordAssetPriorityCalibrationRun(activeVersion, status string, actionTotal int, assessment json.RawMessage, minInterval time.Duration) (*AssetPriorityCalibrationRun, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, fmt.Errorf("asset store is unavailable")
	}
	if len(assessment) == 0 || !json.Valid(assessment) {
		assessment = json.RawMessage(`{}`)
	}
	seconds := int64(minInterval / time.Second)
	if seconds < 0 {
		seconds = 0
	}
	var run AssetPriorityCalibrationRun
	err := s.db.QueryRow(`
INSERT INTO asset_priority_calibration_runs(active_model_version, status, action_total, assessment_json)
SELECT $1, $2, $3, $4::jsonb
WHERE NOT EXISTS (
    SELECT 1 FROM asset_priority_calibration_runs
    WHERE $5::bigint <= 0 OR evaluated_at > now() - ($5::bigint * interval '1 second')
)
RETURNING run_id, evaluated_at, active_model_version, status, action_total, assessment_json`,
		activeVersion, status, actionTotal, assessment, seconds).Scan(
		&run.RunID, &run.EvaluatedAt, &run.ActiveModelVersion, &run.Status, &run.ActionTotal, &run.Assessment)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &run, true, nil
}

// ListAssetPriorityCalibrationRuns returns the latest persisted calibration
// assessments, newest first.
func (s *AssetStore) ListAssetPriorityCalibrationRuns(limit int) ([]AssetPriorityCalibrationRun, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.db.Query(`
SELECT run_id, evaluated_at, active_model_version, status, action_total, assessment_json
FROM asset_priority_calibration_runs
ORDER BY evaluated_at DESC, run_id DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AssetPriorityCalibrationRun, 0)
	for rows.Next() {
		var run AssetPriorityCalibrationRun
		if err := rows.Scan(&run.RunID, &run.EvaluatedAt, &run.ActiveModelVersion, &run.Status, &run.ActionTotal, &run.Assessment); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}
