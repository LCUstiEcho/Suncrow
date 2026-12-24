package db

import (
	"encoding/json"
	"time"
)

// Effective asset priority is the single ordering value shared by the asset
// list, filters, band counts, company Top list, explanations and Planner.
// Operator feedback adjusts the ranking only; the model's raw priority_score
// and band remain untouched.
const priorityActiveFeedbackLateralSQL = ` LEFT JOIN LATERAL (
    SELECT f.feedback_id, f.score_id, f.verdict, f.reason, f.actor_name, f.model_version,
           f.created_at, f.expires_at
    FROM asset_entry_priority_feedback f
    WHERE f.score_id=es.score_id AND f.revoked_at IS NULL AND f.expires_at > now()
    ORDER BY f.created_at DESC, f.feedback_id DESC
    LIMIT 1
) fb ON true`

func priorityFeedbackAdjustmentSQL(alias string) string {
	return `COALESCE(CASE ` + alias + `.verdict
        WHEN 'key' THEN 8 WHEN 'false_positive' THEN -15 WHEN 'defer' THEN -25 ELSE 0 END, 0)`
}

func priorityEffectiveScoreSQL(scoreExpr, basisExpr, feedbackAlias string) string {
	return `CASE WHEN ` + scoreExpr + ` IS NULL THEN NULL ELSE LEAST(
        CASE WHEN ` + basisExpr + ` = 'inspection_only'
             THEN asset_priority_config_number('inspection_only_cap', 59)
             ELSE 100 END,
        GREATEST(0, ` + scoreExpr + ` + ` + priorityFeedbackAdjustmentSQL(feedbackAlias) + `)
    ) END`
}

func priorityEffectiveBandSQL(scoreExpr, basisExpr, feedbackAlias string) string {
	effective := priorityEffectiveScoreSQL(scoreExpr, basisExpr, feedbackAlias)
	return `CASE WHEN ` + effective + ` IS NULL THEN 'insufficient_data'
        WHEN ` + effective + ` >= asset_priority_config_number('band_critical', 80) THEN 'critical'
        WHEN ` + effective + ` >= asset_priority_config_number('band_high', 60) THEN 'high'
        WHEN ` + effective + ` >= asset_priority_config_number('band_normal', 35) THEN 'normal'
        ELSE 'low' END`
}

// AssetPriorityEffectiveScore computes the same ranking adjustment in Go for
// freshly evaluated Planner candidates before they are read back from SQL.
func AssetPriorityEffectiveScore(score *float64, basis string, feedback *AssetPriorityFeedback) *float64 {
	if score == nil {
		return nil
	}
	value := *score
	if feedback != nil && feedback.Active {
		value += feedback.Adjustment
	}
	if basis == "inspection_only" && value > 59 {
		value = 59
	}
	if value < 0 {
		value = 0
	}
	if value > 100 {
		value = 100
	}
	return &value
}

// AssetPriorityBand maps a numeric score to the shared priority band.
func AssetPriorityBand(score *float64) string {
	if score == nil {
		return "insufficient_data"
	}
	switch {
	case *score >= 80:
		return "critical"
	case *score >= 60:
		return "high"
	case *score >= 35:
		return "normal"
	default:
		return "low"
	}
}

// ActiveAssetPriorityFeedback loads the newest active verdict for each score.
func (s *AssetStore) ActiveAssetPriorityFeedback(scoreIDs []int64) (map[int64]AssetPriorityFeedback, error) {
	out := make(map[int64]AssetPriorityFeedback)
	if s == nil || s.db == nil || len(scoreIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT DISTINCT ON (score_id) `+assetPriorityFeedbackCols+`
FROM asset_entry_priority_feedback
WHERE score_id = ANY($1::bigint[]) AND revoked_at IS NULL AND expires_at > now()
ORDER BY score_id, created_at DESC, feedback_id DESC`, scoreIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanAssetPriorityFeedback(rows)
		if err != nil {
			return nil, err
		}
		out[item.ScoreID] = *item
	}
	return out, rows.Err()
}

func decodePriorityFeedbackRaw(raw json.RawMessage) *AssetPriorityFeedback {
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
