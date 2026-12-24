package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type AssetEntryActionInput struct {
	ActionID          string
	ScoreID           *int64
	AssetID           int64
	EntryKind         string
	EntryKey          string
	TaskID            *int64
	ActionType        string
	CheckCategories   []string
	Result            string
	PlannedAt         *time.Time
	ExecutedAt        *time.Time
	NewEvidenceIDs    []any
	NewFactCount      int
	NewCandidateCount int
	NewFindingCount   int
	DurationMS        *int
	CostUnits         *float64
	ErrorText         string
}

type AssetEntryAction struct {
	ActionLogID       int64           `json:"action_log_id"`
	ActionID          string          `json:"action_id,omitempty"`
	ScoreID           *int64          `json:"score_id,omitempty"`
	AssetID           int64           `json:"asset_id"`
	EntryKind         string          `json:"entry_kind,omitempty"`
	EntryKey          string          `json:"entry_key,omitempty"`
	TaskID            *int64          `json:"task_id,omitempty"`
	ActionType        string          `json:"action_type"`
	CheckCategories   []string        `json:"check_categories"`
	Result            string          `json:"result"`
	ExecutedAt        time.Time       `json:"executed_at"`
	NewEvidenceIDs    json.RawMessage `json:"new_evidence_ids"`
	NewFactCount      int             `json:"new_fact_count"`
	NewCandidateCount int             `json:"new_candidate_count"`
	NewFindingCount   int             `json:"new_finding_count"`
	DurationMS        *int            `json:"duration_ms,omitempty"`
	CostUnits         *float64        `json:"cost_units,omitempty"`
	ErrorText         string          `json:"error_text,omitempty"`
}

func ValidAssetEntryActionResult(result string) bool {
	switch strings.TrimSpace(strings.ToLower(result)) {
	case "success", "success_no_new_info", "failed", "blocked", "rate_limited":
		return true
	default:
		return false
	}
}

// RecordAssetEntryAction stores the observed result of one entry-scoped
// action. The database trigger enqueues a recompute when the result introduced
// facts, candidates, findings or evidence IDs.
func (s *AssetStore) RecordAssetEntryAction(input AssetEntryActionInput) (int64, error) {
	if s == nil || s.db == nil || input.AssetID <= 0 {
		return 0, fmt.Errorf("asset id is required")
	}
	input.Result = strings.TrimSpace(strings.ToLower(input.Result))
	if !ValidAssetEntryActionResult(input.Result) {
		return 0, fmt.Errorf("invalid action result")
	}
	input.ActionType = strings.TrimSpace(input.ActionType)
	if input.ActionType == "" || len(input.ActionType) > 120 {
		return 0, fmt.Errorf("action type is required")
	}
	if len(input.ErrorText) > 2000 {
		input.ErrorText = input.ErrorText[:2000]
	}
	evidence := input.NewEvidenceIDs
	if evidence == nil {
		evidence = []any{}
	}
	evidenceRaw, err := json.Marshal(evidence)
	if err != nil {
		return 0, err
	}
	categories := input.CheckCategories
	if categories == nil {
		categories = []string{}
	}
	input.EntryKind = strings.TrimSpace(input.EntryKind)
	input.EntryKey = strings.TrimSpace(input.EntryKey)
	if input.ScoreID != nil && *input.ScoreID > 0 && (input.EntryKind == "" || input.EntryKey == "") {
		var kind, key string
		if err := s.db.QueryRow(`SELECT entry_kind, entry_key FROM asset_entry_scores WHERE score_id=$1`, *input.ScoreID).Scan(&kind, &key); err != nil && err != sql.ErrNoRows {
			return 0, err
		}
		if input.EntryKind == "" {
			input.EntryKind = kind
		}
		if input.EntryKey == "" {
			input.EntryKey = key
		}
	}
	executedAt := time.Now().UTC()
	if input.ExecutedAt != nil && !input.ExecutedAt.IsZero() {
		executedAt = input.ExecutedAt.UTC()
	}
	var id int64
	err = s.db.QueryRow(`
INSERT INTO asset_entry_action_log(
    action_id, score_id, asset_id, entry_kind, entry_key, task_id, action_type, check_categories, result,
    planned_at, executed_at, new_evidence_ids, new_fact_count, new_candidate_count,
    new_finding_count, duration_ms, cost_units, error_text
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13,$14,$15,$16,$17,$18)
RETURNING action_log_id`,
		strings.TrimSpace(input.ActionID), input.ScoreID, input.AssetID, input.EntryKind, input.EntryKey, input.TaskID,
		input.ActionType, categories, input.Result, input.PlannedAt, executedAt, evidenceRaw,
		input.NewFactCount, input.NewCandidateCount, input.NewFindingCount,
		input.DurationMS, input.CostUnits, input.ErrorText).Scan(&id)
	return id, err
}

// LatestAssetEntryActions returns the most recent action per entry and action
// type. Scoring uses this to cool down repeated checks that yielded no new
// information.
func (s *AssetStore) LatestAssetEntryActions(assetIDs []int64) (map[string]AssetEntryAction, error) {
	out := make(map[string]AssetEntryAction)
	if s == nil || s.db == nil || len(assetIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT DISTINCT ON (asset_id, entry_kind, entry_key, action_type)
       action_log_id, action_id, score_id, asset_id, entry_kind, entry_key, task_id, action_type,
       COALESCE(array_to_json(check_categories)::text, '[]'), result, executed_at, new_evidence_ids,
       new_fact_count, new_candidate_count, new_finding_count,
       duration_ms, cost_units, error_text
FROM asset_entry_action_log
WHERE asset_id = ANY($1::bigint[])
ORDER BY asset_id, entry_kind, entry_key, action_type, executed_at DESC, action_log_id DESC`, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item AssetEntryAction
		var scoreID, taskID sql.NullInt64
		var durationMS sql.NullInt64
		var cost sql.NullFloat64
		var categoriesRaw []byte
		if err := rows.Scan(&item.ActionLogID, &item.ActionID, &scoreID, &item.AssetID, &item.EntryKind, &item.EntryKey,
			&taskID, &item.ActionType, &categoriesRaw, &item.Result,
			&item.ExecutedAt, &item.NewEvidenceIDs, &item.NewFactCount,
			&item.NewCandidateCount, &item.NewFindingCount, &durationMS, &cost,
			&item.ErrorText); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(categoriesRaw, &item.CheckCategories)
		if item.CheckCategories == nil {
			item.CheckCategories = []string{}
		}
		if scoreID.Valid {
			value := scoreID.Int64
			item.ScoreID = &value
		}
		if taskID.Valid {
			value := taskID.Int64
			item.TaskID = &value
		}
		if durationMS.Valid {
			value := int(durationMS.Int64)
			item.DurationMS = &value
		}
		if cost.Valid {
			value := cost.Float64
			item.CostUnits = &value
		}
		out[fmt.Sprintf("%d|%s|%s|%s", item.AssetID, item.EntryKind, item.EntryKey, item.ActionType)] = item
	}
	return out, rows.Err()
}

func (s *AssetStore) ListAssetEntryActions(assetID int64, limit int) ([]AssetEntryAction, error) {
	if s == nil || s.db == nil || assetID <= 0 {
		return []AssetEntryAction{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(`
SELECT action_log_id, action_id, score_id, asset_id, entry_kind, entry_key, task_id, action_type,
       COALESCE(array_to_json(check_categories)::text, '[]'), result, executed_at, new_evidence_ids,
       new_fact_count, new_candidate_count, new_finding_count,
       duration_ms, cost_units, error_text
FROM asset_entry_action_log
WHERE asset_id=$1
ORDER BY executed_at DESC, action_log_id DESC
LIMIT $2`, assetID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetEntryAction{}
	for rows.Next() {
		var item AssetEntryAction
		var scoreID, taskID sql.NullInt64
		var durationMS sql.NullInt64
		var cost sql.NullFloat64
		var categoriesRaw []byte
		if err := rows.Scan(&item.ActionLogID, &item.ActionID, &scoreID, &item.AssetID, &item.EntryKind, &item.EntryKey,
			&taskID, &item.ActionType, &categoriesRaw, &item.Result,
			&item.ExecutedAt, &item.NewEvidenceIDs, &item.NewFactCount,
			&item.NewCandidateCount, &item.NewFindingCount, &durationMS, &cost,
			&item.ErrorText); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(categoriesRaw, &item.CheckCategories)
		if item.CheckCategories == nil {
			item.CheckCategories = []string{}
		}
		if scoreID.Valid {
			value := scoreID.Int64
			item.ScoreID = &value
		}
		if taskID.Valid {
			value := taskID.Int64
			item.TaskID = &value
		}
		if durationMS.Valid {
			value := int(durationMS.Int64)
			item.DurationMS = &value
		}
		if cost.Valid {
			value := cost.Float64
			item.CostUnits = &value
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
