package agent

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// AssetPriorityCalibrationRecommendation is one reviewable finding from a
// calibration run. SuggestedConfigPatch is a partial AssetPriorityModelConfig
// and is never applied automatically: an operator reviews it, posts it as a
// new model version, and explicitly activates that version.
type AssetPriorityCalibrationRecommendation struct {
	Code                 string         `json:"code"`
	Severity             string         `json:"severity"` // info | warning | action
	Message              string         `json:"message"`
	SuggestedAction      string         `json:"suggested_action"`
	SuggestedConfigPatch map[string]any `json:"suggested_config_patch,omitempty"`
	Evidence             map[string]any `json:"evidence,omitempty"`
}

// AssetPriorityCalibrationAssessment is the structured output of one
// calibration pass over observed action and feedback outcomes.
type AssetPriorityCalibrationAssessment struct {
	GeneratedAt        time.Time                                `json:"generated_at"`
	ActiveModelVersion string                                   `json:"active_model_version"`
	Status             string                                   `json:"status"` // healthy | needs_attention | insufficient_data
	AutoApply          bool                                     `json:"auto_apply"`
	Recommendations    []AssetPriorityCalibrationRecommendation `json:"recommendations"`
	SuggestedVersion   string                                   `json:"suggested_version,omitempty"`
	SuggestedConfig    *AssetPriorityModelConfig                `json:"suggested_config,omitempty"`
	NextReviewAt       time.Time                                `json:"next_review_at"`
	Note               string                                   `json:"note"`
}

const (
	assetPriorityCalibrationMinActions   = 10
	assetPriorityCalibrationMinFeedbacks = 8
	assetPriorityCalibrationInterval     = 7 * 24 * time.Hour
	assetPriorityCalibrationNote         = "Calibration only proposes configuration changes. It never changes the active model automatically; create a new model version, review the shadow comparison, then activate it."
)

// BuildAssetPriorityCalibrationAssessment turns observed metrics into concrete
// suggestions. It is deterministic for a given metrics snapshot and config so
// it can run both on demand and from the periodic worker.
func BuildAssetPriorityCalibrationAssessment(metrics *db.AssetPriorityCalibrationMetrics, cfg *AssetPriorityModelConfig, now time.Time) AssetPriorityCalibrationAssessment {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	active := DefaultAssetPriorityModelConfig()
	if cfg != nil {
		active = resolvePriorityModelConfig([]AssetPriorityModelConfig{*cfg})
	}
	out := AssetPriorityCalibrationAssessment{
		GeneratedAt:        now.UTC(),
		ActiveModelVersion: active.ModelVersion,
		Status:             "healthy",
		AutoApply:          false,
		Recommendations:    []AssetPriorityCalibrationRecommendation{},
		NextReviewAt:       now.UTC().Add(assetPriorityCalibrationInterval),
		Note:               assetPriorityCalibrationNote,
	}
	if metrics == nil {
		out.Status = "insufficient_data"
		return out
	}
	if strings.TrimSpace(out.ActiveModelVersion) == "" {
		out.ActiveModelVersion = metrics.ActiveModelVersion
	}
	add := func(rec AssetPriorityCalibrationRecommendation) {
		out.Recommendations = append(out.Recommendations, rec)
		if rec.Severity != "info" {
			out.Status = "needs_attention"
		}
	}

	if metrics.ActionTotal == 0 && metrics.ActiveNumericEntries == 0 {
		out.Status = "insufficient_data"
		add(AssetPriorityCalibrationRecommendation{
			Code: "no_observations_yet", Severity: "info",
			Message:         "No entry action results or scored entries exist in this window yet; run ordinary collection first.",
			SuggestedAction: "collect_evidence",
		})
		return out
	}

	cooldownPatch := map[string]int{}
	if metrics.ActionTotal >= assetPriorityCalibrationMinActions && metrics.NoNewInfoRate >= 0.5 {
		cooldownPatch = escalatePriorityCooldowns(active.CooldownHours, 1.5, 24)
		evidence := map[string]any{
			"action_total": metrics.ActionTotal, "no_new_info_rate": roundPriorityCalibration(metrics.NoNewInfoRate),
		}
		add(AssetPriorityCalibrationRecommendation{
			Code: "high_no_new_info_rate", Severity: "warning",
			Message: fmt.Sprintf("%.0f%% of recent entry actions produced no new evidence. Repeated checks are consuming effort without changing coverage.",
				metrics.NoNewInfoRate*100),
			SuggestedAction:      "create_model_version_with_longer_cooldown",
			SuggestedConfigPatch: map[string]any{"cooldown_hours": cooldownPatch},
			Evidence:             evidence,
		})
		out.SuggestedConfig = applyPriorityCalibrationPatch(active, map[string]any{"cooldown_hours": cooldownPatch})
	}
	if metrics.RepeatedNoInfoActions >= 3 {
		if len(cooldownPatch) == 0 {
			cooldownPatch = escalatePriorityCooldowns(active.CooldownHours, 1.5, 24)
			out.SuggestedConfig = applyPriorityCalibrationPatch(active, map[string]any{"cooldown_hours": cooldownPatch})
		}
		add(AssetPriorityCalibrationRecommendation{
			Code: "repeated_no_new_info_actions", Severity: "warning",
			Message: fmt.Sprintf("%d actions repeated the same check on the same entry within 7 days and again produced no new evidence.",
				metrics.RepeatedNoInfoActions),
			SuggestedAction:      "create_model_version_with_longer_cooldown",
			SuggestedConfigPatch: map[string]any{"cooldown_hours": cooldownPatch},
			Evidence:             map[string]any{"repeated_no_info_actions": metrics.RepeatedNoInfoActions},
		})
	}
	if metrics.ActionTotal >= assetPriorityCalibrationMinActions && metrics.BlockedRate >= 0.3 {
		add(AssetPriorityCalibrationRecommendation{
			Code: "high_blocked_rate", Severity: "warning",
			Message:         fmt.Sprintf("%.0f%% of recent entry actions were blocked by scope, policy or approval. This is an execution-scope problem, so it needs no scoring change.", metrics.BlockedRate*100),
			SuggestedAction: "review_scope_and_approval_policy",
			Evidence:        map[string]any{"action_total": metrics.ActionTotal, "blocked_rate": roundPriorityCalibration(metrics.BlockedRate)},
		})
	}
	keyCount := metrics.FeedbackByVerdict[db.AssetPriorityVerdictKey]
	falsePositive := metrics.FeedbackByVerdict[db.AssetPriorityVerdictFalsePositive]
	deferred := metrics.FeedbackByVerdict[db.AssetPriorityVerdictDefer]
	feedbackTotal := keyCount + falsePositive + deferred
	if feedbackTotal >= assetPriorityCalibrationMinFeedbacks && keyCount+falsePositive > 0 {
		rate := float64(falsePositive) / float64(keyCount+falsePositive)
		if rate >= 0.25 {
			newCap := math.Max(30, math.Round(active.InspectionOnlyCap-5))
			patch := map[string]any{"inspection_only_cap": newCap}
			out.SuggestedConfig = applyPriorityCalibrationPatch(baseForPriorityCalibrationPatch(out, active), patch)
			add(AssetPriorityCalibrationRecommendation{
				Code: "high_false_positive_rate", Severity: "warning",
				Message:              fmt.Sprintf("%.0f%% of settled feedback marked entries as false positives. A lower inspection-only cap keeps unverified entries below verified weakness signals.", rate*100),
				SuggestedAction:      "create_model_version_with_lower_inspection_cap",
				SuggestedConfigPatch: patch,
				Evidence: map[string]any{
					"feedback_total": feedbackTotal, "key": keyCount,
					"false_positive": falsePositive, "defer": deferred,
				},
			})
		}
	}
	totalEntries := metrics.ActiveNumericEntries + metrics.ActiveInsufficientData
	if totalEntries >= 20 && float64(metrics.ActiveInsufficientData)/float64(totalEntries) >= 0.5 {
		add(AssetPriorityCalibrationRecommendation{
			Code: "high_insufficient_data_share", Severity: "warning",
			Message: fmt.Sprintf("%d of %d external entries still lack enough evidence for a numeric score. The bottleneck is collection coverage, so improving profile and fingerprint collection has more effect than reweighting.",
				metrics.ActiveInsufficientData, totalEntries),
			SuggestedAction: "improve_collection_coverage",
			Evidence: map[string]any{
				"numeric_entries":           metrics.ActiveNumericEntries,
				"insufficient_data_entries": metrics.ActiveInsufficientData,
				"risk_backed_entries":       metrics.ActiveRiskBacked,
				"inspection_only_entries":   metrics.ActiveInspectionOnly,
			},
		})
	}
	if out.SuggestedConfig != nil {
		version := suggestedPriorityCalibrationVersion(active.ModelVersion, now)
		out.SuggestedVersion = version
		out.SuggestedConfig.ModelVersion = version
	}
	sort.SliceStable(out.Recommendations, func(i, j int) bool {
		rank := map[string]int{"action": 0, "warning": 1, "info": 2}
		return rank[out.Recommendations[i].Severity] < rank[out.Recommendations[j].Severity]
	})
	return out
}

func baseForPriorityCalibrationPatch(out AssetPriorityCalibrationAssessment, active AssetPriorityModelConfig) AssetPriorityModelConfig {
	if out.SuggestedConfig != nil {
		return *out.SuggestedConfig
	}
	return active
}

func applyPriorityCalibrationPatch(base AssetPriorityModelConfig, patch map[string]any) *AssetPriorityModelConfig {
	clone := base
	clone.Weights = map[string]map[string]int{}
	for branch, weights := range base.Weights {
		clone.Weights[branch] = map[string]int{}
		for name, value := range weights {
			clone.Weights[branch][name] = value
		}
	}
	clone.FreshnessHours = map[string]int{}
	for key, value := range base.FreshnessHours {
		clone.FreshnessHours[key] = value
	}
	clone.CooldownHours = map[string]int{}
	for key, value := range base.CooldownHours {
		clone.CooldownHours[key] = value
	}
	if raw, ok := patch["cooldown_hours"].(map[string]int); ok {
		for key, value := range raw {
			clone.CooldownHours[key] = value
		}
	}
	if value, ok := patch["inspection_only_cap"].(float64); ok {
		clone.InspectionOnlyCap = value
	}
	return &clone
}

func escalatePriorityCooldowns(current map[string]int, factor float64, addHours int) map[string]int {
	out := map[string]int{}
	for _, key := range []string{"http", "service", "profile"} {
		hours := current[key]
		if hours <= 0 {
			hours = 168
		}
		next := int(math.Ceil(float64(hours) * factor))
		if next < hours+addHours {
			next = hours + addHours
		}
		out[key] = next
	}
	return out
}

func suggestedPriorityCalibrationVersion(activeVersion string, now time.Time) string {
	base := strings.TrimSpace(activeVersion)
	if base == "" {
		base = assetPriorityModelVersion
	}
	return fmt.Sprintf("%s-calibrated-%s", base, now.UTC().Format("20060102"))
}

func roundPriorityCalibration(value float64) float64 {
	return math.Round(value*10000) / 10000
}
