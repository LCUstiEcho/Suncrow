package db

import (
	"fmt"
	"strings"
)

// Freshness thresholds shared by list filters, badges, exports, Agent reads
// and the archive suggestion list. Buckets are evaluated by database now(),
// never by Go's clock.
const (
	AssetFreshnessActiveDays = 7
	AssetFreshnessStaleDays  = 30
)

// AssetFreshness is the activity bucket of an asset's last_seen.
type AssetFreshness string

const (
	AssetFreshnessActive AssetFreshness = "active"
	AssetFreshnessAging  AssetFreshness = "aging"
	AssetFreshnessStale  AssetFreshness = "stale"
)

// ParseAssetFreshness validates a freshness filter value. Empty means no
// filter.
func ParseAssetFreshness(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch AssetFreshness(value) {
	case "", AssetFreshnessActive, AssetFreshnessAging, AssetFreshnessStale:
		return value, nil
	default:
		return "", fmt.Errorf("invalid_freshness")
	}
}

// assetFreshnessCaseSQL classifies a whitelisted timestamp column:
// active <= 7 days, aging 8..30 days, stale > 30 days or NULL.
func assetFreshnessCaseSQL(column string) string {
	return fmt.Sprintf(
		"(CASE WHEN %[1]s IS NULL OR %[1]s < now() - interval '%[2]d days' THEN 'stale' WHEN %[1]s >= now() - interval '%[3]d days' THEN 'active' ELSE 'aging' END)",
		column, AssetFreshnessStaleDays, AssetFreshnessActiveDays)
}

// assetStalePredicateSQL matches rows at or beyond the stale threshold; NULL
// last_seen counts as stale (never observed).
func assetStalePredicateSQL(column string) string {
	return fmt.Sprintf("(%s IS NULL OR %s < now() - interval '%d days')", column, column, AssetFreshnessStaleDays)
}
