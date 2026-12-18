package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

type identifierBinding struct {
	Namespace  string
	ScopeKey   string
	ValueKey   string
	Strength   string
	Confidence float64
	ValidFrom  *time.Time
	ValidTo    *time.Time
}

func (b identifierBinding) normalized() identifierBinding {
	b.Namespace = strings.ToLower(strings.TrimSpace(b.Namespace))
	b.ScopeKey = strings.ToLower(strings.TrimSpace(b.ScopeKey))
	b.ValueKey = strings.TrimSpace(b.ValueKey)
	if b.Namespace == "ad_object_guid" || b.Namespace == "object_guid" {
		b.ValueKey = strings.ToLower(b.ValueKey)
	}
	if b.Namespace == "ad_sid" || b.Namespace == "sid" || b.Namespace == "domain_sid" {
		b.ValueKey = strings.ToUpper(b.ValueKey)
	}
	switch b.Strength {
	case assetplane.StrengthStable, assetplane.StrengthCorroborated, assetplane.StrengthLocator:
	default:
		b.Strength = assetplane.StrengthCorroborated
	}
	if b.Confidence <= 0 || b.Confidence > 1 {
		b.Confidence = 0.8
	}
	return b
}

func netScopeKey(scopeID int64) string {
	if scopeID <= 0 {
		return ""
	}
	return fmt.Sprintf("net:%d", scopeID)
}

func tenantScopeKey(tenantRefID int64) string {
	if tenantRefID <= 0 {
		return ""
	}
	return fmt.Sprintf("tenant:%d", tenantRefID)
}

func hostScopeKey(hostRefID int64) string {
	if hostRefID <= 0 {
		return ""
	}
	return fmt.Sprintf("host:%d", hostRefID)
}

func appScopeKey(appRefID int64) string {
	if appRefID <= 0 {
		return ""
	}
	return fmt.Sprintf("app:%d", appRefID)
}

func domainScopeKey(domainRefID int64) string {
	if domainRefID <= 0 {
		return ""
	}
	return fmt.Sprintf("domain:%d", domainRefID)
}

func upsertIdentifierBindingTx(tx *sql.Tx, ownerScopeID, refID int64, plane, kind string, in identifierBinding, sourceKind, sourceID string, observedAt time.Time) error {
	b := in.normalized()
	if b.ValueKey == "" || refID <= 0 {
		return nil
	}
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	if b.Strength == assetplane.StrengthStable {
		var existingRef int64
		var existingStatus string
		err := tx.QueryRow(`
SELECT asset_ref_id, status FROM asset_identifiers
WHERE owner_scope_id=$1 AND plane=$2 AND kind=$3 AND namespace=$4 AND scope_key=$5
  AND value_key=$6 AND strength='stable' AND status='active'
FOR UPDATE`, ownerScopeID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey).Scan(&existingRef, &existingStatus)
		if err == nil && existingRef != refID {
			return assetplane.IngestErrorf("identity_conflict", "stable identifier is already bound to another object")
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && existingRef == refID {
			_, err = tx.Exec(`
UPDATE asset_identifiers
SET source_kind=$2, source_id=$3, confidence=GREATEST(confidence,$4),
    first_seen=LEAST(first_seen,$5), last_seen=GREATEST(last_seen,$5), valid_to=$6
WHERE id = (SELECT id FROM asset_identifiers
            WHERE owner_scope_id=$1 AND plane=$7 AND kind=$8 AND namespace=$9 AND scope_key=$10
              AND value_key=$11 AND strength='stable' AND status='active' LIMIT 1)`,
				ownerScopeID, sourceKind, sourceID, b.Confidence, observedAt, b.ValidTo, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey)
			return err
		}
		_, err = tx.Exec(`
INSERT INTO asset_identifiers(owner_scope_id, asset_ref_id, plane, kind, namespace, scope_key, value_key,
                              strength, source_kind, source_id, confidence, valid_from, valid_to,
                              first_seen, last_seen, status)
VALUES ($1,$2,$3,$4,$5,$6,$7,'stable',$8,$9,$10,$11,$12,$13,$13,'active')
ON CONFLICT (owner_scope_id, plane, kind, namespace, scope_key, value_key)
WHERE strength='stable' AND status='active' DO UPDATE SET
    source_kind=EXCLUDED.source_kind, source_id=EXCLUDED.source_id,
    confidence=GREATEST(asset_identifiers.confidence, EXCLUDED.confidence),
    last_seen=GREATEST(asset_identifiers.last_seen, EXCLUDED.last_seen),
    updated_at=now()`,
			ownerScopeID, refID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey,
			sourceKind, sourceID, b.Confidence, b.ValidFrom, b.ValidTo, observedAt)
		if isUniqueIngestErr(err) {
			var boundRef int64
			if readErr := tx.QueryRow(`
SELECT asset_ref_id FROM asset_identifiers
WHERE owner_scope_id=$1 AND plane=$2 AND kind=$3 AND namespace=$4 AND scope_key=$5
  AND value_key=$6 AND strength='stable' AND status='active'`,
				ownerScopeID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey).Scan(&boundRef); readErr == nil && boundRef != refID {
				return assetplane.IngestErrorf("identity_conflict", "stable identifier is already bound to another object")
			}
		}
		return err
	}
	var existingID int64
	err := tx.QueryRow(`
SELECT id FROM asset_identifiers
WHERE owner_scope_id=$1 AND plane=$2 AND kind=$3 AND namespace=$4 AND scope_key=$5
  AND value_key=$6 AND asset_ref_id=$7 AND status='active'
ORDER BY id LIMIT 1`, ownerScopeID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey, refID).Scan(&existingID)
	if err == nil {
		_, err = tx.Exec(`
UPDATE asset_identifiers
SET source_kind=$2, source_id=$3, confidence=GREATEST(confidence,$4),
    first_seen=LEAST(first_seen,$5), last_seen=GREATEST(last_seen,$5), valid_to=$6, updated_at=now()
WHERE id=$1`, existingID, sourceKind, sourceID, b.Confidence, observedAt, b.ValidTo)
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(`
INSERT INTO asset_identifiers(owner_scope_id, asset_ref_id, plane, kind, namespace, scope_key, value_key,
                              strength, source_kind, source_id, confidence, valid_from, valid_to,
                              first_seen, last_seen, status)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$14,'active')`,
		ownerScopeID, refID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey,
		b.Strength, sourceKind, sourceID, b.Confidence, b.ValidFrom, b.ValidTo, observedAt)
	return err
}

func findIdentifierRefsTx(tx *sql.Tx, ownerScopeID int64, plane, kind string, lookups []identifierBinding) ([]int64, error) {
	if len(lookups) == 0 {
		return nil, nil
	}
	seen := map[int64]bool{}
	var out []int64
	for _, raw := range lookups {
		b := raw.normalized()
		if b.ValueKey == "" {
			continue
		}
		rows, err := tx.Query(`
SELECT DISTINCT asset_ref_id FROM asset_identifiers
WHERE owner_scope_id=$1 AND plane=$2 AND kind=$3 AND namespace=$4 AND scope_key=$5
  AND value_key=$6 AND status='active'
ORDER BY asset_ref_id`, ownerScopeID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// stableIdentifierConflictTx reports whether an active stable binding already
// belongs to a different canonical object.
func stableIdentifierConflictTx(tx *sql.Tx, ownerScopeID int64, plane, kind string, b identifierBinding, refID int64) (bool, error) {
	b = b.normalized()
	if b.Strength != assetplane.StrengthStable || b.ValueKey == "" {
		return false, nil
	}
	var boundRef int64
	err := tx.QueryRow(`
SELECT asset_ref_id FROM asset_identifiers
WHERE owner_scope_id=$1 AND plane=$2 AND kind=$3 AND namespace=$4 AND scope_key=$5
  AND value_key=$6 AND strength='stable' AND status='active'
LIMIT 1`, ownerScopeID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey).Scan(&boundRef)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return boundRef != refID, nil
}

func stableIdentifierLockKey(ownerScopeID int64, plane, kind string, b identifierBinding) string {
	return fmt.Sprintf("%d\x00%s\x00%s\x00%s\x00%s\x00%s", ownerScopeID, plane, kind, b.Namespace, b.ScopeKey, b.ValueKey)
}

func lockStableIdentifierBindingsTx(ctx context.Context, tx *sql.Tx, ownerScopeID int64, plane, kind string, bindings []identifierBinding) error {
	byKey := map[string]identifierBinding{}
	for _, raw := range bindings {
		b := raw.normalized()
		if b.Strength != assetplane.StrengthStable || b.ValueKey == "" {
			continue
		}
		byKey[stableIdentifierLockKey(ownerScopeID, plane, kind, b)] = b
	}
	if len(byKey) == 0 {
		return nil
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		sum := sha256.Sum256([]byte(key))
		lockID := int64(binary.BigEndian.Uint64(sum[:8]))
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, lockID); err != nil {
			return err
		}
	}
	return nil
}

func precheckStableIdentifierConflictsTx(
	ctx context.Context, tx *sql.Tx, ownerScopeID int64, plane, kind string,
	bindings []identifierBinding, refID int64,
) (identifierBinding, bool, error) {
	if err := lockStableIdentifierBindingsTx(ctx, tx, ownerScopeID, plane, kind, bindings); err != nil {
		return identifierBinding{}, false, err
	}
	sorted := make([]identifierBinding, 0, len(bindings))
	for _, raw := range bindings {
		b := raw.normalized()
		if b.Strength == assetplane.StrengthStable && b.ValueKey != "" {
			sorted = append(sorted, b)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return stableIdentifierLockKey(ownerScopeID, plane, kind, sorted[i]) <
			stableIdentifierLockKey(ownerScopeID, plane, kind, sorted[j])
	})
	for _, binding := range sorted {
		conflict, err := stableIdentifierConflictTx(tx, ownerScopeID, plane, kind, binding, refID)
		if err != nil {
			return identifierBinding{}, false, err
		}
		if conflict {
			return binding, true, nil
		}
	}
	return identifierBinding{}, false, nil
}

func claimFieldName(raw string) string {
	switch raw {
	case "ad_object_guid", "object_guid":
		return "object_guid"
	case "ad_sid", "sid":
		return "sid"
	case "ad_domain", "domain_fqdn":
		return "ad_domain"
	case "ip":
		return "ip_addresses"
	case "mac":
		return "mac_addresses"
	default:
		return raw
	}
}

func isSkippedClaimField(field string) bool {
	switch field {
	case "", "extra", "network_scope_id", "host_ref_id", "service_ref_id", "app_ref_id", "ad_domain_ref_id",
		"company_id", "operating_system_missing", "status":
		return true
	default:
		return false
	}
}

func normalizeClaimValue(value any) any {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []string:
		out := make([]any, 0, len(v))
		for _, s := range v {
			out = append(out, s)
		}
		return out
	default:
		return v
	}
}

func isEmptyClaimValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	case []string:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	default:
		return false
	}
}

func canonicalClaimValue(value any) string {
	raw, err := assetplane.CanonicalJSON(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(raw)
}

func upsertFieldClaimTx(tx *sql.Tx, ownerScopeID, refID int64, fieldKey, sourceKind, sourceID, method string,
	priority int, policy string, confidence float64, value any, observedAt time.Time) error {
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id, method,
                               priority, field_policy, confidence, value, observed_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11,now())
ON CONFLICT (asset_ref_id, field_key, source_kind, source_id) DO UPDATE SET
    method=EXCLUDED.method,
    priority=EXCLUDED.priority,
    field_policy=EXCLUDED.field_policy,
    confidence=EXCLUDED.confidence,
    value=EXCLUDED.value,
    observed_at=EXCLUDED.observed_at,
    updated_at=now()
WHERE EXCLUDED.observed_at >= asset_field_claims.observed_at`,
		ownerScopeID, refID, fieldKey, sourceKind, sourceID, method, priority, policy, confidence, string(raw), observedAt)
	return err
}

type fieldClaimRow struct {
	Value      any
	Policy     string
	Priority   int
	Confidence float64
	SourceKind string
	SourceID   string
	Method     string
	ObservedAt time.Time
}

func loadFieldClaimsTx(tx *sql.Tx, refID int64, fieldKey string) ([]fieldClaimRow, error) {
	rows, err := tx.Query(`
SELECT value, field_policy, priority, confidence, source_kind, source_id, method, observed_at
FROM asset_field_claims
WHERE asset_ref_id=$1 AND field_key=$2
ORDER BY priority DESC, confidence DESC, observed_at DESC, source_kind ASC, source_id ASC`,
		refID, fieldKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]fieldClaimRow, 0, 4)
	for rows.Next() {
		var row fieldClaimRow
		var raw []byte
		if err := rows.Scan(&raw, &row.Policy, &row.Priority, &row.Confidence, &row.SourceKind, &row.SourceID, &row.Method, &row.ObservedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &row.Value)
		out = append(out, row)
	}
	return out, rows.Err()
}

func fieldClaimOutranks(a, b fieldClaimRow) bool {
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	if a.Confidence != b.Confidence {
		return a.Confidence > b.Confidence
	}
	if !a.ObservedAt.Equal(b.ObservedAt) {
		return a.ObservedAt.After(b.ObservedAt)
	}
	if a.SourceKind != b.SourceKind {
		return a.SourceKind < b.SourceKind
	}
	return a.SourceID < b.SourceID
}

func sortFieldClaimRows(rows []fieldClaimRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		return fieldClaimOutranks(rows[i], rows[j])
	})
}

func claimSetValues(value any) []any {
	out := make([]any, 0, 4)
	switch in := value.(type) {
	case []any:
		out = append(out, in...)
	case []string:
		for _, item := range in {
			out = append(out, item)
		}
	case nil:
	default:
		out = append(out, in)
	}
	return sortedUniqueClaimValues(out)
}

func sortedUniqueClaimValues(values []any) []any {
	seen := map[string]bool{}
	out := make([]any, 0, len(values))
	for _, value := range values {
		if isEmptyClaimValue(value) {
			continue
		}
		key := canonicalClaimValue(value)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, value)
	}
	sort.Slice(out, func(i, j int) bool {
		return canonicalClaimValue(out[i]) < canonicalClaimValue(out[j])
	})
	return out
}

func projectFieldClaims(policy string, rows []fieldClaimRow) (any, fieldClaimRow, bool) {
	if len(rows) == 0 {
		return nil, fieldClaimRow{}, false
	}
	sorted := append([]fieldClaimRow(nil), rows...)
	sortFieldClaimRows(sorted)
	winner := sorted[0]
	switch policy {
	case assetplane.PolicySetUnion:
		all := make([]any, 0, len(sorted)*2)
		for _, row := range sorted {
			all = append(all, claimSetValues(row.Value)...)
		}
		return sortedUniqueClaimValues(all), winner, true
	case assetplane.PolicySnapshotSet:
		var snap *fieldClaimRow
		for i := range sorted {
			if sorted[i].Policy != assetplane.PolicySnapshotSet {
				continue
			}
			if snap == nil || fieldClaimOutranks(sorted[i], *snap) {
				row := sorted[i]
				snap = &row
			}
		}
		if snap != nil {
			all := append([]any{}, claimSetValues(snap.Value)...)
			for _, row := range sorted {
				if row.SourceKind == snap.SourceKind && row.SourceID == snap.SourceID {
					continue
				}
				if row.Policy == assetplane.PolicySnapshotSet {
					continue
				}
				all = append(all, claimSetValues(row.Value)...)
			}
			return sortedUniqueClaimValues(all), *snap, true
		}
		all := make([]any, 0, len(sorted)*2)
		for _, row := range sorted {
			all = append(all, claimSetValues(row.Value)...)
		}
		return sortedUniqueClaimValues(all), winner, true
	default:
		return winner.Value, winner, true
	}
}

func claimPolicyForEnv(env *ingestTxEnv, kind, fieldKey string) string {
	policy := assetplane.FieldPolicy(env.plane, kind, fieldKey)
	if policy == assetplane.PolicySetUnion &&
		(env.priority >= 90 || (env.batch.Mode == assetplane.ModeFullSnapshot && env.priority >= 85)) {
		return assetplane.PolicySnapshotSet
	}
	return policy
}

func upsertResolvedClaimTx(tx *sql.Tx, ownerScopeID, refID int64, fieldKey string, row fieldClaimRow) error {
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id, method,
                               priority, field_policy, confidence, value, observed_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11,now())
ON CONFLICT (asset_ref_id, field_key, source_kind, source_id) DO UPDATE SET
    method=EXCLUDED.method,
    priority=EXCLUDED.priority,
    field_policy=EXCLUDED.field_policy,
    confidence=EXCLUDED.confidence,
    value=EXCLUDED.value,
    observed_at=EXCLUDED.observed_at,
    updated_at=now()`,
		ownerScopeID, refID, fieldKey, row.SourceKind, row.SourceID, row.Method,
		row.Priority, row.Policy, row.Confidence, string(raw), row.ObservedAt)
	return err
}

// writeClaimsAndDecideTx records incoming field claims and projects the final
// winning value for every touched field. Stale observations never overwrite a
// newer claim; set policies keep a full union; snapshot-set policies replace
// an authoritative set so removed members disappear; immutable fields only
// accept a conflicting replacement from a priority >= 90 source.
func writeClaimsAndDecideTx(env *ingestTxEnv, refID int64, kind string, claims map[string]any, observedAt time.Time, confidence float64) (map[string]any, []string, error) {
	accepted := map[string]any{}
	if len(claims) == 0 {
		return accepted, nil, nil
	}
	var warnings []string
	keys := make([]string, 0, len(claims))
	for key := range claims {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, rawKey := range keys {
		value := normalizeClaimValue(claims[rawKey])
		if isEmptyClaimValue(value) {
			continue
		}
		fieldKey := claimFieldName(rawKey)
		if isSkippedClaimField(fieldKey) {
			continue
		}
		policy := claimPolicyForEnv(env, kind, fieldKey)
		existing, err := loadFieldClaimsTx(env.tx, refID, fieldKey)
		if err != nil {
			return nil, nil, err
		}
		beforeValue, _, beforeFound := projectFieldClaims(policy, existing)
		incoming := fieldClaimRow{
			Value: value, Policy: policy, Priority: env.priority,
			Confidence: confidence, SourceKind: env.sourceKind, SourceID: env.sourceID,
			Method: env.method, ObservedAt: observedAt,
		}
		currentIndex := -1
		for i := range existing {
			if existing[i].SourceKind == env.sourceKind && existing[i].SourceID == env.sourceID {
				currentIndex = i
				break
			}
		}
		if currentIndex >= 0 {
			current := existing[currentIndex]
			if incoming.ObservedAt.Before(current.ObservedAt) {
				warnings = append(warnings, "stale_observation:"+fieldKey)
				continue
			}
			if incoming.ObservedAt.Equal(current.ObservedAt) {
				switch policy {
				case assetplane.PolicySetUnion:
					incoming.Value = sortedUniqueClaimValues(append(claimSetValues(current.Value), claimSetValues(value)...))
				case assetplane.PolicySnapshotSet:
					newValue := claimSetValues(value)
					oldValue := claimSetValues(current.Value)
					if canonicalClaimValue(newValue) == canonicalClaimValue(oldValue) {
						continue
					}
					if canonicalClaimValue(newValue) < canonicalClaimValue(oldValue) {
						warnings = append(warnings, "conflict:"+fieldKey)
						continue
					}
					incoming.Value = newValue
				default:
					if canonicalClaimValue(value) == canonicalClaimValue(current.Value) {
						continue
					}
					if canonicalClaimValue(value) < canonicalClaimValue(current.Value) {
						warnings = append(warnings, "conflict:"+fieldKey)
						continue
					}
					incoming.Value = value
				}
			} else {
				switch policy {
				case assetplane.PolicySetUnion:
					incoming.Value = sortedUniqueClaimValues(append(claimSetValues(current.Value), claimSetValues(value)...))
				case assetplane.PolicySnapshotSet:
					incoming.Value = claimSetValues(value)
				default:
					incoming.Value = value
				}
			}
		} else if policy == assetplane.PolicySetUnion || policy == assetplane.PolicySnapshotSet {
			incoming.Value = claimSetValues(value)
		}

		prospective := append([]fieldClaimRow(nil), existing...)
		if currentIndex >= 0 {
			prospective[currentIndex] = incoming
		} else {
			prospective = append(prospective, incoming)
		}
		afterValue, winner, afterFound := projectFieldClaims(policy, prospective)
		if policy == assetplane.PolicyImmutable && beforeFound && afterFound &&
			canonicalClaimValue(beforeValue) != canonicalClaimValue(afterValue) &&
			incoming.Priority < 90 {
			warnings = append(warnings, "conflict:"+fieldKey)
			continue
		}
		if err := upsertResolvedClaimTx(env.tx, env.ownerScopeID, refID, fieldKey, incoming); err != nil {
			return nil, nil, err
		}
		if !afterFound {
			continue
		}
		incomingWon := winner.SourceKind == env.sourceKind && winner.SourceID == env.sourceID
		if canonicalClaimValue(afterValue) != canonicalClaimValue(value) && !incomingWon {
			warnings = append(warnings, "conflict:"+fieldKey)
		}
		if !beforeFound || canonicalClaimValue(beforeValue) != canonicalClaimValue(afterValue) {
			accepted[fieldKey] = afterValue
		}
	}
	return accepted, warnings, nil
}

func baselineClaimFields(kind string, row map[string]any) map[string]any {
	out := map[string]any{}
	add := func(field string, keys ...string) {
		for _, key := range keys {
			if value, ok := row[key]; ok && !isEmptyClaimValue(value) {
				out[field] = value
				return
			}
		}
	}
	switch kind {
	case "host":
		add("hostname", "hostname")
		add("fqdn", "fqdn")
		add("ip_addresses", "ip_addresses")
		add("mac_addresses", "mac_addresses")
		add("operating_system", "operating_system")
		add("join_state", "join_state")
		add("workgroup_name", "workgroup_name")
		add("critical_roles", "critical_roles")
	case "ad_domain":
		add("fqdn", "fqdn")
		add("netbios", "netbios")
		add("domain_sid", "domain_sid")
	case "identity":
		add("identity_source", "identity_source")
		add("username", "username")
		add("upn", "upn")
		add("display_name", "display_name")
		add("subtype", "subtype")
		add("account_enabled", "account_enabled")
		add("is_admin", "is_admin")
		add("roles", "roles")
		add("group_names", "group_names")
		add("object_guid", "object_guid")
		add("sid", "sid")
	case "service":
		add("service_name", "service_name")
		add("product", "product")
		add("version", "version")
		add("banner", "banner")
		add("protocol", "protocol")
		add("sub_type", "sub_type")
		add("auth_method", "auth_method")
	case "app":
		add("name", "name")
		add("url", "url")
		add("sub_type", "sub_type")
		add("tech_stack", "tech_stack")
		add("auth_method", "auth_method")
		add("description", "description")
		add("category", "category")
	case "endpoint":
		add("url", "url")
		add("path", "path")
		add("method", "method")
		add("status_code", "status_code")
		add("content_type", "content_type")
		add("auth_method", "auth_method")
	case "aad_tenant":
		add("tenant_id", "tenant_id")
		add("display_name", "display_name")
		add("verified_domains", "verified_domains")
		add("cloud_environment", "cloud_environment")
		add("service_provider", "service_provider")
	case "identity_principal":
		add("identity_kind", "identity_kind")
		add("origin", "origin")
		add("upn", "upn")
		add("display_name", "display_name")
		add("account_enabled", "account_enabled")
		add("on_prem_immutable_id", "on_prem_immutable_id")
		add("on_prem_sid", "on_prem_sid")
		add("roles", "roles")
		add("groups", "groups")
		add("pim_state", "pim_state")
		add("external_access", "external_access")
	case "app_sp":
		add("display_name", "display_name")
		add("home_tenant_id", "home_tenant_id")
		add("app_sub_type", "app_sub_type")
		add("publisher", "publisher")
		add("owners", "owners")
		add("consent_state", "consent_state")
		add("external_tenant_count", "external_tenant_count")
		add("credential_status", "credential_status")
		add("redirect_uris", "redirect_uris")
	case "device":
		add("display_name", "display_name")
		add("join_type", "join_type")
		add("management_state", "management_state")
		add("compliance_state", "compliance_state")
		add("owner_display", "owner_display")
		add("hostname", "hostname")
		add("ip_addresses", "ip_addresses")
	}
	return out
}

func ensureBaselineClaimsTx(tx *sql.Tx, ownerScopeID int64, plane, kind string, refID int64, row map[string]any, observedAt time.Time) error {
	if refID <= 0 {
		return nil
	}
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	fields := baselineClaimFields(kind, row)
	for field, value := range fields {
		normalized := normalizeClaimValue(value)
		if isEmptyClaimValue(normalized) {
			continue
		}
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM asset_field_claims WHERE asset_ref_id=$1 AND field_key=$2)`,
			refID, field).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		policy := assetplane.FieldPolicy(plane, kind, field)
		if err := insertBaselineClaimTx(tx, ownerScopeID, refID, field, policy, normalized, observedAt); err != nil {
			return err
		}
	}
	return nil
}

func insertBaselineClaimTx(tx *sql.Tx, ownerScopeID, refID int64, field, policy string, value any, observedAt time.Time) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id, method,
                               priority, field_policy, confidence, value, observed_at, updated_at)
VALUES ($1,$2,$3,'legacy_baseline','','baseline',80,$4,0.8,$5::jsonb,$6,now())
ON CONFLICT (asset_ref_id, field_key, source_kind, source_id) DO NOTHING`,
		ownerScopeID, refID, field, policy, string(raw), observedAt)
	return err
}

var ingestPlaneTables = map[string]map[string]string{
	assetplane.PlaneIntranet: {
		"host": "intranet_hosts", "ad_domain": "ad_domains", "identity": "intranet_identities",
		"service": "intranet_services", "app": "intranet_apps", "endpoint": "intranet_endpoints",
	},
	assetplane.PlaneCloud: {
		"aad_tenant": "cloud_tenants", "identity_principal": "cloud_identities",
		"app_sp": "cloud_applications", "device": "cloud_devices",
	},
}

// planeStatusColumn returns the lifecycle column for a resource-plane table.
// Cloud tenants use sync_status; every other plane table uses status.
func planeStatusColumn(table string) string {
	if table == "cloud_tenants" {
		return "sync_status"
	}
	return "status"
}

func loadObjectRowTx(tx *sql.Tx, table string, refID int64) (map[string]any, error) {
	var raw []byte
	statusColumn := planeStatusColumn(table)
	err := tx.QueryRow(`SELECT row_to_json(t)::jsonb FROM `+table+` t WHERE t.ref_id=$1 AND t.`+statusColumn+` <> 'deleted'`, refID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func asStringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asInt64Value(v any) int64 {
	n, _ := toFloat64Any(v)
	return int64(n)
}

func asStringSliceValue(v any) []string {
	switch in := v.(type) {
	case []any:
		out := make([]string, 0, len(in))
		for _, item := range in {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return in
	default:
		return nil
	}
}

func identityBindingsFromRow(plane, kind string, row map[string]any) []identifierBinding {
	var out []identifierBinding
	add := func(ns, scope, value, strength string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		out = append(out, identifierBinding{Namespace: ns, ScopeKey: scope, ValueKey: value, Strength: strength, Confidence: 0.9})
	}
	switch plane {
	case assetplane.PlaneIntranet:
		switch kind {
		case "host":
			netScope := netScopeKey(asInt64Value(row["network_scope_id"]))
			if extra, ok := row["extra"].(map[string]any); ok {
				if ad, ok := extra["ad"].(map[string]any); ok {
					add("ad_object_guid", "", asStringValue(ad["object_guid"]), assetplane.StrengthStable)
					add("ad_sid", "", asStringValue(ad["object_sid"]), assetplane.StrengthStable)
				}
			}
			add("fqdn", netScope, strings.ToLower(asStringValue(row["fqdn"])), assetplane.StrengthCorroborated)
			add("hostname", netScope, strings.ToLower(asStringValue(row["hostname"])), assetplane.StrengthCorroborated)
			for _, ip := range asStringSliceValue(row["ip_addresses"]) {
				add("ip", netScope, ip, assetplane.StrengthLocator)
			}
			for _, mac := range asStringSliceValue(row["mac_addresses"]) {
				add("mac", netScope, strings.ToLower(mac), assetplane.StrengthCorroborated)
			}
		case "ad_domain":
			add("domain_sid", "", asStringValue(row["domain_sid"]), assetplane.StrengthStable)
			add("fqdn", "", strings.ToLower(asStringValue(row["fqdn"])), assetplane.StrengthCorroborated)
		case "identity":
			source := asStringValue(row["identity_source"])
			scope := domainScopeKey(asInt64Value(row["ad_domain_ref_id"]))
			if source == "local" {
				scope = hostScopeKey(asInt64Value(row["host_ref_id"]))
			}
			add("object_guid", scope, asStringValue(row["object_guid"]), assetplane.StrengthStable)
			add("sid", scope, asStringValue(row["sid"]), assetplane.StrengthStable)
			add("upn", scope, strings.ToLower(asStringValue(row["upn"])), assetplane.StrengthCorroborated)
			add("username", scope, strings.ToLower(asStringValue(row["username"])), assetplane.StrengthCorroborated)
		case "service":
			scope := hostScopeKey(asInt64Value(row["host_ref_id"]))
			add("service", scope, strings.ToLower(asStringValue(row["service_key"])), assetplane.StrengthCorroborated)
		case "app":
			add("app_key", "", strings.ToLower(asStringValue(row["app_key"])), assetplane.StrengthCorroborated)
			add("url", "", strings.ToLower(asStringValue(row["url"])), assetplane.StrengthLocator)
		case "endpoint":
			scope := appScopeKey(asInt64Value(row["app_ref_id"]))
			add("endpoint_key", scope, strings.ToLower(asStringValue(row["endpoint_key"])), assetplane.StrengthCorroborated)
		}
	case assetplane.PlaneCloud:
		switch kind {
		case "aad_tenant":
			add("tenant_id", "", strings.ToLower(asStringValue(row["tenant_id"])), assetplane.StrengthStable)
		case "identity_principal":
			scope := tenantScopeKey(asInt64Value(row["cloud_tenant_ref_id"]))
			add("object_id", scope, strings.ToLower(asStringValue(row["object_id"])), assetplane.StrengthStable)
		case "app_sp":
			scope := tenantScopeKey(asInt64Value(row["cloud_tenant_ref_id"]))
			add("app_id", scope, strings.ToLower(asStringValue(row["app_id"])), assetplane.StrengthStable)
			add("service_principal_id", scope, strings.ToLower(asStringValue(row["service_principal_id"])), assetplane.StrengthStable)
			add("registration_object_id", scope, strings.ToLower(asStringValue(row["registration_object_id"])), assetplane.StrengthStable)
		case "device":
			scope := tenantScopeKey(asInt64Value(row["cloud_tenant_ref_id"]))
			add("device_id", scope, strings.ToLower(asStringValue(row["device_id"])), assetplane.StrengthStable)
		}
	}
	return out
}

func backfillIdentityForObjectTx(tx *sql.Tx, ownerScopeID int64, plane, kind string, refID int64) error {
	table := ingestPlaneTables[plane][kind]
	if table == "" {
		return nil
	}
	row, err := loadObjectRowTx(tx, table, refID)
	if err != nil || row == nil {
		return err
	}
	observedAt := time.Now().UTC()
	if raw := asStringValue(row["updated_at"]); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			observedAt = parsed
		}
	}
	if err := ensureBaselineClaimsTx(tx, ownerScopeID, plane, kind, refID, row, observedAt); err != nil {
		return err
	}
	for _, binding := range identityBindingsFromRow(plane, kind, row) {
		if err := upsertIdentifierBindingTx(tx, ownerScopeID, refID, plane, kind, binding, "legacy_baseline", "", observedAt); err != nil {
			if assetplane.IsIngestError(err, "identity_conflict") {
				// Existing legacy duplicate: record candidate/report elsewhere; do not rebind.
				continue
			}
			return err
		}
	}
	return nil
}

func (svc *AssetIngestService) backfillIdentifiersAndClaimsTx(tx *sql.Tx, ownerScopeID int64, plane string) error {
	tables := ingestPlaneTables[plane]
	for kind, table := range tables {
		statusColumn := planeStatusColumn(table)
		rows, err := tx.Query(`SELECT ref_id FROM `+table+` WHERE owner_scope_id=$1 AND `+statusColumn+` <> 'deleted' ORDER BY ref_id`, ownerScopeID)
		if err != nil {
			return err
		}
		var refs []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			refs = append(refs, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, refID := range refs {
			if err := backfillIdentityForObjectTx(tx, ownerScopeID, plane, kind, refID); err != nil {
				return err
			}
		}
	}
	return nil
}
