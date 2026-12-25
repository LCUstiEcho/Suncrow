package agent

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	assetPriorityLegacyModelVersion    = "asset-priority-v2"
	assetPriorityLegacyV3ModelVersion  = "asset-priority-v3"
	assetPriorityAlgorithmBoundedV4    = "bounded_v4"
	assetPriorityAlgorithmBranchedV3   = "branched_v3"
	assetPriorityAlgorithmLegacyV2     = "legacy_v2"
	assetPriorityMaxConfigFreshnessHrs = 24 * 365 * 10
)

// AssetPriorityModelConfig is the versioned, data-driven scoring configuration.
// The active row in asset_priority_model_configs is loaded on every evaluation
// so activating a new version changes the next recompute without a restart.
type AssetPriorityModelConfig struct {
	ModelVersion      string                    `json:"model_version,omitempty"`
	Algorithm         string                    `json:"algorithm"`
	Weights           map[string]map[string]int `json:"weights"`
	InspectionOnlyCap float64                   `json:"inspection_only_cap"`
	BandCritical      float64                   `json:"band_critical"`
	BandHigh          float64                   `json:"band_high"`
	BandNormal        float64                   `json:"band_normal"`
	FreshnessHours    map[string]int            `json:"freshness_hours"`
	CooldownHours     map[string]int            `json:"cooldown_hours"`
	DiversityPerAsset int                       `json:"diversity_per_asset"`
}

// DefaultAssetPriorityModelConfig returns the built-in v4 configuration used
// when no active row exists or a direct unit test calls a scorer without one.
//
// v4 keeps every branch weight set summing to 100 and scores each component on
// a fixed denominator: an applicable component contributes weight x normalized
// value, a missing component contributes zero, and the branch ceiling scales the
// result (100 for risk_backed, inspection_only_cap for inspection_only). Adding
// real evidence can therefore only raise the score, and the inspection-only
// ceiling is structural instead of a post-hoc clamp that piles entries up at 59.
func DefaultAssetPriorityModelConfig() AssetPriorityModelConfig {
	return AssetPriorityModelConfig{
		ModelVersion: assetPriorityModelVersion,
		Algorithm:    assetPriorityAlgorithmBoundedV4,
		Weights: map[string]map[string]int{
			"risk_backed":     {"weakness": 60, "exposure": 20, "impact": 10, "inspection_value": 10},
			"inspection_only": {"exposure": 20, "impact": 15, "inspection_value": 65},
		},
		InspectionOnlyCap: 59,
		BandCritical:      80,
		BandHigh:          60,
		BandNormal:        35,
		FreshnessHours:    map[string]int{"http": 168, "service": 168, "scan_candidate": 336, "risk_signal": 720},
		CooldownHours:     map[string]int{"http": 72, "service": 168, "profile": 168},
		DiversityPerAsset: 2,
	}
}

// AssetPriorityV3ModelConfig returns the replay configuration for the
// branched_v3 scorer. It is kept so an operator can keep comparing new
// versions against the previous production model without v3 behaviour being
// redefined by v4 defaults.
func AssetPriorityV3ModelConfig() AssetPriorityModelConfig {
	return AssetPriorityModelConfig{
		ModelVersion: assetPriorityLegacyV3ModelVersion,
		Algorithm:    assetPriorityAlgorithmBranchedV3,
		Weights: map[string]map[string]int{
			"risk_backed":     {"weakness": 45, "exposure": 25, "impact": 15, "inspection_value": 15},
			"inspection_only": {"exposure": 25, "impact": 15, "inspection_value": 15},
		},
		InspectionOnlyCap: 59,
		BandCritical:      80,
		BandHigh:          60,
		BandNormal:        35,
		FreshnessHours:    map[string]int{"http": 168, "service": 168, "scan_candidate": 336, "risk_signal": 720},
		CooldownHours:     map[string]int{"http": 72, "service": 168, "profile": 168},
		DiversityPerAsset: 2,
	}
}

// LegacyAssetPriorityV2ModelConfig returns the replay configuration for the
// pre-v3 scorer: 50/30/20 weights, a 60-point applicability gate and 30-day
// evidence freshness.
func LegacyAssetPriorityV2ModelConfig() AssetPriorityModelConfig {
	return AssetPriorityModelConfig{
		ModelVersion:      assetPriorityLegacyModelVersion,
		Algorithm:         assetPriorityAlgorithmLegacyV2,
		Weights:           map[string]map[string]int{"risk_backed": {"weakness": 50, "exposure": 30, "impact": 20}},
		InspectionOnlyCap: 59,
		BandCritical:      80,
		BandHigh:          60,
		BandNormal:        35,
		FreshnessHours:    map[string]int{"http": 720, "service": 720, "scan_candidate": 720, "risk_signal": 720},
		CooldownHours:     map[string]int{"http": 72, "service": 168, "profile": 168},
		DiversityPerAsset: 2,
	}
}

func assetPriorityBaseConfig(algorithm string) AssetPriorityModelConfig {
	switch algorithm {
	case assetPriorityAlgorithmLegacyV2:
		return LegacyAssetPriorityV2ModelConfig()
	case assetPriorityAlgorithmBranchedV3:
		return AssetPriorityV3ModelConfig()
	default:
		return DefaultAssetPriorityModelConfig()
	}
}

// ParseAssetPriorityModelConfig decodes, fills omitted fields from the
// algorithm default, and validates a configuration. It is used both when
// loading rows from PostgreSQL and when accepting an operator-authored version.
func ParseAssetPriorityModelConfig(modelVersion string, raw json.RawMessage) (AssetPriorityModelConfig, error) {
	modelVersion = strings.TrimSpace(modelVersion)
	if modelVersion == "" {
		return AssetPriorityModelConfig{}, fmt.Errorf("model version is required")
	}
	if len(modelVersion) > 120 {
		return AssetPriorityModelConfig{}, fmt.Errorf("model version must be at most 120 characters")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return AssetPriorityModelConfig{}, fmt.Errorf("model config is required")
	}
	var cfg AssetPriorityModelConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return AssetPriorityModelConfig{}, fmt.Errorf("decode model config: %w", err)
	}
	cfg.ModelVersion = modelVersion
	base := DefaultAssetPriorityModelConfig()
	if cfg.Algorithm == "" {
		cfg.Algorithm = base.Algorithm
	}
	base = assetPriorityBaseConfig(cfg.Algorithm)
	if cfg.Weights == nil {
		cfg.Weights = base.Weights
	} else {
		for branch, defaults := range base.Weights {
			if cfg.Weights[branch] == nil {
				cfg.Weights[branch] = defaults
				continue
			}
			for component, value := range defaults {
				if _, ok := cfg.Weights[branch][component]; !ok {
					cfg.Weights[branch][component] = value
				}
			}
		}
	}
	if cfg.InspectionOnlyCap == 0 {
		cfg.InspectionOnlyCap = base.InspectionOnlyCap
	}
	if cfg.BandCritical == 0 {
		cfg.BandCritical = base.BandCritical
	}
	if cfg.BandHigh == 0 {
		cfg.BandHigh = base.BandHigh
	}
	if cfg.BandNormal == 0 {
		cfg.BandNormal = base.BandNormal
	}
	if cfg.FreshnessHours == nil {
		cfg.FreshnessHours = base.FreshnessHours
	} else {
		for key, value := range base.FreshnessHours {
			if _, ok := cfg.FreshnessHours[key]; !ok {
				cfg.FreshnessHours[key] = value
			}
		}
	}
	if cfg.CooldownHours == nil {
		cfg.CooldownHours = base.CooldownHours
	} else {
		for key, value := range base.CooldownHours {
			if _, ok := cfg.CooldownHours[key]; !ok {
				cfg.CooldownHours[key] = value
			}
		}
	}
	if cfg.DiversityPerAsset == 0 {
		cfg.DiversityPerAsset = base.DiversityPerAsset
	}
	if err := validateAssetPriorityModelConfig(cfg); err != nil {
		return AssetPriorityModelConfig{}, err
	}
	return cfg, nil
}

func validateAssetPriorityModelConfig(cfg AssetPriorityModelConfig) error {
	switch cfg.Algorithm {
	case assetPriorityAlgorithmBoundedV4:
		for branch, required := range map[string][]string{
			"risk_backed":     {"weakness", "exposure", "impact", "inspection_value"},
			"inspection_only": {"exposure", "impact", "inspection_value"},
		} {
			weights := cfg.Weights[branch]
			sum := 0
			for _, component := range required {
				value, ok := weights[component]
				if !ok {
					return fmt.Errorf("weights.%s.%s is required", branch, component)
				}
				if value < 0 || value > 100 {
					return fmt.Errorf("weights.%s.%s must be between 0 and 100", branch, component)
				}
				sum += value
			}
			if sum != 100 {
				return fmt.Errorf("weights.%s must sum to 100, got %d", branch, sum)
			}
		}
	case assetPriorityAlgorithmBranchedV3:
		for branch, required := range map[string][]string{
			"risk_backed":     {"weakness", "exposure", "impact", "inspection_value"},
			"inspection_only": {"exposure", "impact", "inspection_value"},
		} {
			weights := cfg.Weights[branch]
			sum := 0
			for _, component := range required {
				value, ok := weights[component]
				if !ok {
					return fmt.Errorf("weights.%s.%s is required", branch, component)
				}
				if value < 0 || value > 100 {
					return fmt.Errorf("weights.%s.%s must be between 0 and 100", branch, component)
				}
				sum += value
			}
			if sum <= 0 {
				return fmt.Errorf("weights.%s must have a positive total", branch)
			}
		}
	case assetPriorityAlgorithmLegacyV2:
		weights := cfg.Weights["risk_backed"]
		sum := 0
		for _, component := range []string{"weakness", "exposure", "impact"} {
			value, ok := weights[component]
			if !ok {
				return fmt.Errorf("weights.risk_backed.%s is required", component)
			}
			if value < 0 || value > 100 {
				return fmt.Errorf("weights.risk_backed.%s must be between 0 and 100", component)
			}
			sum += value
		}
		if sum <= 0 {
			return fmt.Errorf("weights.risk_backed must have a positive total")
		}
	default:
		return fmt.Errorf("algorithm must be %s, %s or %s", assetPriorityAlgorithmBoundedV4, assetPriorityAlgorithmBranchedV3, assetPriorityAlgorithmLegacyV2)
	}
	if cfg.InspectionOnlyCap < 0 || cfg.InspectionOnlyCap > 100 {
		return fmt.Errorf("inspection_only_cap must be between 0 and 100")
	}
	if cfg.BandNormal < 0 || cfg.BandNormal >= cfg.BandHigh ||
		cfg.BandHigh >= cfg.BandCritical || cfg.BandCritical > 100 {
		return fmt.Errorf("band thresholds must satisfy 0 <= band_normal < band_high < band_critical <= 100")
	}
	if cfg.Algorithm == assetPriorityAlgorithmBoundedV4 && cfg.InspectionOnlyCap >= cfg.BandHigh {
		return fmt.Errorf("inspection_only_cap must stay below band_high so inspection-only scores cannot reach the high band")
	}
	for _, key := range []string{"http", "service", "scan_candidate", "risk_signal"} {
		hours, ok := cfg.FreshnessHours[key]
		if !ok || hours <= 0 || hours > assetPriorityMaxConfigFreshnessHrs {
			return fmt.Errorf("freshness_hours.%s must be between 1 and %d", key, assetPriorityMaxConfigFreshnessHrs)
		}
	}
	for _, key := range []string{"http", "service", "profile"} {
		hours, ok := cfg.CooldownHours[key]
		if !ok || hours < 0 || hours > assetPriorityMaxConfigFreshnessHrs {
			return fmt.Errorf("cooldown_hours.%s must be between 0 and %d", key, assetPriorityMaxConfigFreshnessHrs)
		}
	}
	if cfg.DiversityPerAsset < 1 || cfg.DiversityPerAsset > 50 {
		return fmt.Errorf("diversity_per_asset must be between 1 and 50")
	}
	return nil
}

func normalizePriorityModelConfig(cfg AssetPriorityModelConfig) AssetPriorityModelConfig {
	if cfg.Algorithm == "" {
		return DefaultAssetPriorityModelConfig()
	}
	if cfg.ModelVersion == "" {
		if cfg.Algorithm == assetPriorityAlgorithmLegacyV2 {
			cfg.ModelVersion = assetPriorityLegacyModelVersion
		} else {
			cfg.ModelVersion = assetPriorityModelVersion
		}
	}
	base := DefaultAssetPriorityModelConfig()
	base = assetPriorityBaseConfig(cfg.Algorithm)
	if cfg.Weights == nil {
		cfg.Weights = base.Weights
	}
	if cfg.FreshnessHours == nil {
		cfg.FreshnessHours = base.FreshnessHours
	}
	if cfg.CooldownHours == nil {
		cfg.CooldownHours = base.CooldownHours
	}
	if cfg.InspectionOnlyCap == 0 {
		cfg.InspectionOnlyCap = base.InspectionOnlyCap
	}
	if cfg.BandCritical == 0 {
		cfg.BandCritical = base.BandCritical
	}
	if cfg.BandHigh == 0 {
		cfg.BandHigh = base.BandHigh
	}
	if cfg.BandNormal == 0 {
		cfg.BandNormal = base.BandNormal
	}
	if cfg.DiversityPerAsset == 0 {
		cfg.DiversityPerAsset = base.DiversityPerAsset
	}
	return cfg
}

func resolvePriorityModelConfig(configs []AssetPriorityModelConfig) AssetPriorityModelConfig {
	if len(configs) == 0 {
		return DefaultAssetPriorityModelConfig()
	}
	return normalizePriorityModelConfig(configs[0])
}

func (c AssetPriorityModelConfig) weight(branch, component string) int {
	if weights := c.Weights[branch]; weights != nil {
		return weights[component]
	}
	return 0
}

func (c AssetPriorityModelConfig) inspectionWeight() int {
	base := resolvePriorityModelConfig([]AssetPriorityModelConfig{c})
	if value := base.weight("risk_backed", "inspection_value"); value > 0 {
		return value
	}
	return base.weight("inspection_only", "inspection_value")
}

func (c AssetPriorityModelConfig) freshnessWindow(kind string) time.Duration {
	base := resolvePriorityModelConfig([]AssetPriorityModelConfig{c})
	hours := base.FreshnessHours[kind]
	if hours <= 0 {
		hours = 168
	}
	return time.Duration(hours) * time.Hour
}

func (c AssetPriorityModelConfig) cooldownDuration(kind string) time.Duration {
	base := resolvePriorityModelConfig([]AssetPriorityModelConfig{c})
	hours, ok := base.CooldownHours[kind]
	if !ok {
		hours = 168
	}
	return time.Duration(hours) * time.Hour
}

func (c AssetPriorityModelConfig) band(score *float64) string {
	if score == nil {
		return "insufficient_data"
	}
	base := resolvePriorityModelConfig([]AssetPriorityModelConfig{c})
	switch {
	case *score >= base.BandCritical:
		return "critical"
	case *score >= base.BandHigh:
		return "high"
	case *score >= base.BandNormal:
		return "normal"
	default:
		return "low"
	}
}

func (c AssetPriorityModelConfig) effectiveCap(basis string) float64 {
	if basis == "inspection_only" {
		if c.InspectionOnlyCap > 0 {
			return c.InspectionOnlyCap
		}
		return 59
	}
	return 100
}

func priorityEffectiveScoreWithConfig(score *float64, basis string, feedback *db.AssetPriorityFeedback, cfg AssetPriorityModelConfig) *float64 {
	if score == nil {
		return nil
	}
	value := *score
	if feedback != nil && feedback.Active {
		value += feedback.Adjustment
	}
	if cap := cfg.effectiveCap(basis); value > cap {
		value = cap
	}
	if value < 0 {
		value = 0
	}
	if value > 100 {
		value = 100
	}
	return &value
}

func parseStoredPriorityModelConfig(row *db.AssetPriorityModelConfig) (AssetPriorityModelConfig, error) {
	cfg, err := ParseAssetPriorityModelConfig(row.ModelVersion, row.Config)
	if err != nil {
		return AssetPriorityModelConfig{}, fmt.Errorf("model %q: %w", row.ModelVersion, err)
	}
	return cfg, nil
}

// ActiveAssetPriorityModelVersion returns the currently active model version,
// falling back to the built-in v4 identifier when the table has no active row.
func ActiveAssetPriorityModelVersion(assetStore *db.AssetStore) (string, error) {
	if assetStore == nil {
		return assetPriorityModelVersion, nil
	}
	row, err := assetStore.ActiveAssetPriorityModelConfig()
	if err != nil {
		return "", err
	}
	if row == nil || strings.TrimSpace(row.ModelVersion) == "" {
		return assetPriorityModelVersion, nil
	}
	return row.ModelVersion, nil
}

// LoadActiveAssetPriorityModelConfig returns the live scoring configuration,
// falling back to the built-in v4 default when no active row exists.
func LoadActiveAssetPriorityModelConfig(assetStore *db.AssetStore) (AssetPriorityModelConfig, error) {
	active, _, err := loadPriorityModelConfigs(assetStore)
	return active, err
}
func loadPriorityModelConfigs(assetStore *db.AssetStore) (AssetPriorityModelConfig, *AssetPriorityModelConfig, error) {
	active := DefaultAssetPriorityModelConfig()
	if assetStore != nil {
		row, err := assetStore.ActiveAssetPriorityModelConfig()
		if err != nil {
			return AssetPriorityModelConfig{}, nil, fmt.Errorf("load active priority model config: %w", err)
		}
		if row != nil {
			parsed, err := parseStoredPriorityModelConfig(row)
			if err != nil {
				return AssetPriorityModelConfig{}, nil, err
			}
			active = parsed
		}
	}
	var shadow *AssetPriorityModelConfig
	if assetStore != nil {
		row, err := assetStore.ShadowAssetPriorityModelConfig()
		if err != nil {
			return AssetPriorityModelConfig{}, nil, fmt.Errorf("load shadow priority model config: %w", err)
		}
		if row != nil && row.ModelVersion != active.ModelVersion {
			parsed, err := parseStoredPriorityModelConfig(row)
			if err != nil {
				// A broken shadow version must not stop the live model from scoring.
				slog.Warn("[asset-priority] ignoring invalid shadow model config", "model_version", row.ModelVersion, "err", err)
			} else {
				shadow = &parsed
			}
		}
	}
	return active, shadow, nil
}
