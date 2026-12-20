package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	ErrAssetPriorityFeedbackInvalid  = errors.New("invalid priority feedback")
	ErrAssetPriorityFeedbackNotFound = errors.New("priority feedback not found")
)

const (
	AssetPriorityVerdictKey           = "key"
	AssetPriorityVerdictFalsePositive = "false_positive"
	AssetPriorityVerdictDefer         = "defer"
)

// AssetPriorityFeedback is one operator calibration entry for an entry score.
type AssetPriorityFeedback struct {
	FeedbackID   int64      `json:"feedback_id"`
	ScoreID      int64      `json:"score_id"`
	Verdict      string     `json:"verdict"`
	Reason       string     `json:"reason"`
	ActorName    string     `json:"actor_name"`
	ModelVersion string     `json:"model_version,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    time.Time  `json:"expires_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	RevokedBy    string     `json:"revoked_by,omitempty"`
	RevokeReason string     `json:"revoke_reason,omitempty"`
	Active       bool       `json:"active"`
	Adjustment   float64    `json:"adjustment"`
}

type AssetPriorityFeedbackInput struct {
	Verdict     string
	Reason      string
	TTL         time.Duration
	ActorUserID *int64
	ActorName   string
}

// FeedbackAdjustment is the ranking-only delta for one active verdict. It is
// deliberately small and fixed: a single click never rewrites weights.
func feedbackAdjustment(verdict string) float64 {
	switch verdict {
	case AssetPriorityVerdictKey:
		return 8
	case AssetPriorityVerdictFalsePositive:
		return -15
	case AssetPriorityVerdictDefer:
		return -25
	default:
		return 0
	}
}

func ValidAssetPriorityVerdict(verdict string) bool {
	switch verdict {
	case AssetPriorityVerdictKey, AssetPriorityVerdictFalsePositive, AssetPriorityVerdictDefer:
		return true
	}
	return false
}

func scanAssetPriorityFeedback(scanner interface{ Scan(...any) error }) (*AssetPriorityFeedback, error) {
	var item AssetPriorityFeedback
	var revokedAt sql.NullTime
	if err := scanner.Scan(&item.FeedbackID, &item.ScoreID, &item.Verdict, &item.Reason,
		&item.ActorName, &item.ModelVersion, &item.CreatedAt, &item.ExpiresAt,
		&revokedAt, &item.RevokedBy, &item.RevokeReason); err != nil {
		return nil, err
	}
	item.RevokedAt = nullTimePtr(revokedAt)
	item.Active = !revokedAt.Valid && item.ExpiresAt.After(time.Now())
	item.Adjustment = feedbackAdjustment(item.Verdict)
	return &item, nil
}

const assetPriorityFeedbackCols = `feedback_id, score_id, verdict, reason, actor_name, model_version,
       created_at, expires_at, revoked_at, revoked_by, revoke_reason`

// SetAssetPriorityFeedback records a new calibration verdict for one score. An
// earlier active verdict on the same score is revoked as superseded so ranking
// never has to guess between two active opinions.
func (s *AssetStore) SetAssetPriorityFeedback(scoreID int64, input AssetPriorityFeedbackInput) (*AssetPriorityFeedback, error) {
	if s == nil || s.db == nil || scoreID <= 0 {
		return nil, ErrAssetPriorityFeedbackInvalid
	}
	input.Verdict = strings.TrimSpace(input.Verdict)
	input.Reason = strings.TrimSpace(input.Reason)
	if !ValidAssetPriorityVerdict(input.Verdict) || len(input.Reason) == 0 || len(input.Reason) > 500 {
		return nil, ErrAssetPriorityFeedbackInvalid
	}
	if input.TTL <= 0 {
		input.TTL = 14 * 24 * time.Hour
	}
	if input.TTL < time.Hour {
		input.TTL = time.Hour
	}
	if input.TTL > 180*24*time.Hour {
		input.TTL = 180 * 24 * time.Hour
	}
	actorName := strings.TrimSpace(input.ActorName)
	if actorName == "" {
		actorName = "operator"
	}
	var assetRefID int64
	var modelVersion string
	err := s.db.QueryRow(`SELECT asset_ref_id, model_version FROM asset_entry_scores WHERE score_id=$1`, scoreID).
		Scan(&assetRefID, &modelVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPriorityFeedbackNotFound
	}
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
UPDATE asset_entry_priority_feedback
SET revoked_at=now(), revoked_by=$2, revoke_reason='superseded by newer feedback'
WHERE score_id=$1 AND revoked_at IS NULL`, scoreID, actorName); err != nil {
		return nil, err
	}
	row := tx.QueryRow(`
INSERT INTO asset_entry_priority_feedback(
    score_id, asset_ref_id, verdict, reason, actor_user_id, actor_name, model_version, expires_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,now() + ($8 * interval '1 second'))
RETURNING `+assetPriorityFeedbackCols,
		scoreID, assetRefID, input.Verdict, input.Reason, input.ActorUserID, actorName, modelVersion, int64(input.TTL.Seconds()))
	item, err := scanAssetPriorityFeedback(row)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return item, nil
}

// RevokeAssetPriorityFeedback ends an active verdict early, preserving history.
func (s *AssetStore) RevokeAssetPriorityFeedback(feedbackID int64, actorName, reason string) (*AssetPriorityFeedback, error) {
	if s == nil || s.db == nil || feedbackID <= 0 {
		return nil, ErrAssetPriorityFeedbackInvalid
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return nil, ErrAssetPriorityFeedbackInvalid
	}
	actorName = strings.TrimSpace(actorName)
	if actorName == "" {
		actorName = "operator"
	}
	row := s.db.QueryRow(`
UPDATE asset_entry_priority_feedback
SET revoked_at=now(), revoked_by=$2, revoke_reason=$3
WHERE feedback_id=$1 AND revoked_at IS NULL
RETURNING `+assetPriorityFeedbackCols, feedbackID, actorName, reason)
	item, err := scanAssetPriorityFeedback(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPriorityFeedbackNotFound
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}

// ListAssetPriorityFeedback returns the newest feedback rows for one score.
func (s *AssetStore) ListAssetPriorityFeedback(scoreID int64, limit int) ([]AssetPriorityFeedback, error) {
	if s == nil || s.db == nil || scoreID <= 0 {
		return nil, ErrAssetPriorityFeedbackInvalid
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT `+assetPriorityFeedbackCols+`
FROM asset_entry_priority_feedback
WHERE score_id=$1
ORDER BY created_at DESC, feedback_id DESC
LIMIT $2`, scoreID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetPriorityFeedback{}
	for rows.Next() {
		item, err := scanAssetPriorityFeedback(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

func decodeAssetPriorityFeedback(raw json.RawMessage) *AssetPriorityFeedback {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var item AssetPriorityFeedback
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil
	}
	item.Active = item.RevokedAt == nil && item.ExpiresAt.After(time.Now())
	item.Adjustment = feedbackAdjustment(item.Verdict)
	return &item
}
