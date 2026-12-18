package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func (svc *AssetIngestService) applyIntranetItemTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	if prep.item.Action == "delete" {
		return svc.deleteIntranetItemTx(env, prep)
	}
	switch prep.item.Kind {
	case "host":
		return svc.applyIntranetHostTx(env, prep)
	case "ad_domain":
		return svc.applyIntranetDomainTx(env, prep)
	case "identity":
		return svc.applyIntranetIdentityTx(env, prep)
	case "service":
		return svc.applyIntranetServiceTx(env, prep)
	case "app":
		return svc.applyIntranetAppTx(env, prep)
	case "endpoint":
		return svc.applyIntranetEndpointTx(env, prep)
	default:
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("unsupported_kind", "kind %q is not supported", prep.item.Kind)
	}
}

func validateScopedRefTx(tx *sql.Tx, ownerScopeID int64, plane, kind string, refID int64) error {
	if err := validateScopedRefRowTx(tx, ownerScopeID, plane, kind, refID); err != nil {
		return err
	}
	if table := ingestPlaneTables[plane][kind]; table != "" {
		statusColumn := planeStatusColumn(table)
		var active bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM `+table+` WHERE ref_id=$1 AND owner_scope_id=$2 AND `+statusColumn+` <> 'deleted')`,
			refID, ownerScopeID).Scan(&active); err != nil {
			return err
		}
		if !active {
			return assetplane.IngestErrorf("invalid_reference", "reference is not accessible in this scope")
		}
	}
	return nil
}

// validateScopedRefRowTx validates the shared asset_refs row without checking
// whether the resource-plane row is still active. Delete operations use it so
// a repeated delete can report already_deleted idempotently.
func validateScopedRefRowTx(tx *sql.Tx, ownerScopeID int64, plane, kind string, refID int64) error {
	if refID <= 0 {
		return assetplane.IngestErrorf("invalid_reference", "reference is required")
	}
	var owner int64
	var refPlane, refKind string
	err := tx.QueryRow(`SELECT owner_scope_id, plane, kind FROM asset_refs WHERE id=$1`, refID).Scan(&owner, &refPlane, &refKind)
	if errors.Is(err, sql.ErrNoRows) || owner != ownerScopeID || refPlane != plane || (kind != "" && refKind != kind) {
		return assetplane.IngestErrorf("invalid_reference", "reference is not accessible in this scope")
	}
	return err
}

func validateItemTargetTx(env *ingestTxEnv, prep preparedIngestItem) (int64, error) {
	if prep.item.TargetRefID <= 0 {
		return 0, nil
	}
	if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, prep.item.Kind, prep.item.TargetRefID); err != nil {
		return 0, err
	}
	return prep.item.TargetRefID, nil
}

func intFromAny(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		parsed, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return parsed
	default:
		return 0
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func itemIDString(item *assetplane.IngestItem, keys ...string) string {
	for _, key := range keys {
		if v, ok := item.Identifiers[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		if v, ok := item.Fields[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func itemRefID(item *assetplane.IngestItem, keys ...string) int64 {
	for _, key := range keys {
		if v, ok := item.Identifiers[key]; ok {
			if n := intFromAny(v); n > 0 {
				return n
			}
		}
		if v, ok := item.Fields[key]; ok {
			if n := intFromAny(v); n > 0 {
				return n
			}
		}
	}
	return 0
}

func itemStringList(item *assetplane.IngestItem, keys ...string) []string {
	for _, key := range keys {
		for _, src := range []map[string]any{item.Identifiers, item.Fields} {
			if v, ok := src[key]; ok {
				if list := asStringSliceValue(v); len(list) > 0 {
					return list
				}
			}
		}
	}
	return nil
}

func (svc *AssetIngestService) intranetNetworkScopeTx(env *ingestTxEnv, explicitID int64, ip string) (int64, error) {
	if explicitID > 0 {
		var ok bool
		if err := env.tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM network_scopes WHERE id=$1 AND owner_scope_id=$2 AND status <> 'archived')`,
			explicitID, env.ownerScopeID).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			return 0, assetplane.IngestErrorf("invalid_network_scope", "network scope is not accessible in this owner scope")
		}
		return explicitID, nil
	}
	if env.inCtx.JobNetworkScopeID != nil && *env.inCtx.JobNetworkScopeID > 0 {
		scopeID := *env.inCtx.JobNetworkScopeID
		var ok bool
		if err := env.tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM network_scopes WHERE id=$1 AND owner_scope_id=$2 AND status <> 'archived')`,
			scopeID, env.ownerScopeID).Scan(&ok); err != nil {
			return 0, err
		}
		if ok {
			if strings.TrimSpace(ip) == "" {
				return scopeID, nil
			}
			var contains bool
			if err := env.tx.QueryRow(`
SELECT EXISTS(
    SELECT 1 FROM network_scopes ns
    WHERE ns.id=$1 AND EXISTS (
        SELECT 1 FROM unnest(ns.cidrs) c WHERE $2::inet <<= c::cidr
    )
)`, scopeID, strings.TrimSpace(ip)).Scan(&contains); err != nil {
				return 0, err
			}
			if contains {
				return scopeID, nil
			}
		}
	}
	if strings.TrimSpace(ip) != "" {
		id, err := resolveNetworkScopeTx(env.tx, env.ownerScopeID, ip, env.sourceKind, env.sourceID, "")
		if err != nil {
			return 0, err
		}
		return id, nil
	}
	return 0, nil
}

func (svc *AssetIngestService) upsertPlaneRefTx(env *ingestTxEnv, kind, refKey, displayName string, firstSeen, seenAt time.Time, identityLevel string) (int64, bool, error) {
	if firstSeen.IsZero() || firstSeen.After(seenAt) {
		firstSeen = seenAt
	}
	if identityLevel == "" {
		identityLevel = assetplane.StrengthCorroborated
	}
	displayName = strings.TrimSpace(displayName)
	if len(displayName) > 512 {
		displayName = displayName[:512]
	}
	var id int64
	var inserted bool
	err := env.tx.QueryRow(`
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, local_id, display_name,
                       first_seen, last_seen, identity_level)
VALUES ($1,$2,$3,$4,NULL,$5,$6,$7,$8)
ON CONFLICT (owner_scope_id, plane, kind, ref_key) DO UPDATE SET
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE asset_refs.display_name END,
    first_seen = LEAST(asset_refs.first_seen, EXCLUDED.first_seen),
    last_seen = GREATEST(asset_refs.last_seen, EXCLUDED.last_seen),
    identity_level = CASE
        WHEN asset_refs.identity_level = 'stable' OR EXCLUDED.identity_level = 'stable' THEN 'stable'
        WHEN asset_refs.identity_level = 'corroborated' OR EXCLUDED.identity_level = 'corroborated' THEN 'corroborated'
        ELSE 'locator' END,
    updated_at = now()
RETURNING id, (xmax = 0)`,
		env.ownerScopeID, env.plane, kind, refKey, displayName, firstSeen, seenAt, identityLevel).Scan(&id, &inserted)
	if err != nil {
		return 0, false, err
	}
	if !inserted {
		if table := ingestPlaneTables[env.plane][kind]; table != "" {
			statusColumn := planeStatusColumn(table)
			var existingStatus string
			err := env.tx.QueryRow(`SELECT `+statusColumn+` FROM `+table+` WHERE ref_id=$1 AND owner_scope_id=$2`,
				id, env.ownerScopeID).Scan(&existingStatus)
			if err == nil && existingStatus == "deleted" {
				return 0, false, assetplane.IngestErrorf("deleted_object", "object was deleted and cannot be recreated by observation")
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return 0, false, err
			}
		}
	}
	if _, err := env.tx.Exec(`UPDATE asset_refs SET local_id = COALESCE(local_id, id), updated_at = now() WHERE id=$1`, id); err != nil {
		return 0, false, err
	}
	return id, inserted, nil
}

func (svc *AssetIngestService) touchScopedRefTx(tx *sql.Tx, refID int64, displayName string, seenAt time.Time) error {
	_, err := tx.Exec(`
UPDATE asset_refs
SET display_name = CASE WHEN $2 <> '' THEN $2 ELSE display_name END,
    last_seen = GREATEST(last_seen, $3), updated_at = now()
WHERE id = $1`, refID, strings.TrimSpace(displayName), seenAt)
	return err
}

func (svc *AssetIngestService) observeWithChangeTx(env *ingestTxEnv, refID int64, confidence float64, evidence map[string]any) (bool, error) {
	if evidence == nil {
		evidence = map[string]any{}
	}
	var rawExisting []byte
	err := env.tx.QueryRow(`
SELECT evidence FROM asset_observations
WHERE asset_ref_id=$1 AND source_kind=$2 AND source_id=$3 AND method=$4`,
		refID, env.sourceKind, env.sourceID, env.method).Scan(&rawExisting)
	changed := true
	if err == nil {
		var existing map[string]any
		_ = json.Unmarshal(rawExisting, &existing)
		if existing == nil {
			existing = map[string]any{}
		}
		merged := map[string]any{}
		for k, v := range existing {
			merged[k] = v
		}
		for k, v := range evidence {
			merged[k] = v
		}
		changed = canonicalClaimValue(existing) != canonicalClaimValue(merged)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err := env.p.observe(refID, env.method, confidence, evidence); err != nil {
		return false, err
	}
	return changed, nil
}

func (svc *AssetIngestService) linkTaskRefTx(env *ingestTxEnv, refID int64, role string) (bool, error) {
	if env.inCtx.TaskID <= 0 || refID <= 0 {
		return false, nil
	}
	var exists bool
	if err := env.tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_asset_refs WHERE task_id=$1 AND asset_ref_id=$2 AND role=$3)`,
		env.inCtx.TaskID, refID, role).Scan(&exists); err != nil {
		return false, err
	}
	if err := linkTaskAssetRefTx(env.tx, env.inCtx.TaskID, refID, role, env.sourceKind); err != nil {
		return false, err
	}
	return !exists, nil
}

func claimsForIntranetItem(env *ingestTxEnv, prep preparedIngestItem) map[string]any {
	claims := map[string]any{}
	for k, v := range prep.item.Fields {
		claims[k] = v
	}
	if v, ok := prep.item.Identifiers["object_guid"]; ok {
		claims["object_guid"] = v
	}
	if v, ok := prep.item.Identifiers["ad_object_guid"]; ok {
		claims["object_guid"] = v
	}
	if v, ok := prep.item.Identifiers["sid"]; ok {
		claims["sid"] = v
	}
	if v, ok := prep.item.Identifiers["ad_sid"]; ok {
		claims["sid"] = v
	}
	if v, ok := prep.item.Identifiers["domain_sid"]; ok {
		claims["domain_sid"] = v
	}
	if v, ok := prep.item.Identifiers["ip"].(string); ok && v != "" {
		ips := asStringSliceValue(claims["ip_addresses"])
		ips = mergeUniqueStrings(ips, v)
		claims["ip_addresses"] = ips
	}
	if v := asStringSliceValue(prep.item.Identifiers["ip_addresses"]); len(v) > 0 {
		claims["ip_addresses"] = mergeUniqueStrings(asStringSliceValue(claims["ip_addresses"]), v...)
	}
	if prep.item.Kind == "host" {
		if roles := asStringSliceValue(claims["roles"]); len(roles) > 0 {
			claims["critical_roles"] = mergeUniqueStrings(asStringSliceValue(claims["critical_roles"]), roles...)
			delete(claims, "roles")
		}
	}
	delete(claims, "network_scope_id")
	delete(claims, "host_ref_id")
	delete(claims, "service_ref_id")
	delete(claims, "app_ref_id")
	delete(claims, "ad_domain_ref_id")
	return claims
}

func arrayUnion(incoming any, old any) []any {
	out := []any{}
	seen := map[string]bool{}
	add := func(v any) {
		key := canonicalClaimValue(v)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, v)
	}
	for _, list := range []any{old, incoming} {
		switch v := list.(type) {
		case []any:
			for _, item := range v {
				add(item)
			}
		case []string:
			for _, item := range v {
				add(item)
			}
		case string:
			if v != "" {
				add(v)
			}
		}
	}
	return out
}

func mergeExtraMaps(base any, incoming any) map[string]any {
	out := map[string]any{}
	if m, ok := base.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	if m, ok := incoming.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func stringListFromClaim(value any) []string {
	return asStringSliceValue(value)
}

func applyIntranetAcceptedToRow(kind string, merged map[string]any, field string, value any, priority int) bool {
	setUnion := false
	targetField := field
	switch kind {
	case "host":
		switch field {
		case "roles":
			targetField = "critical_roles"
			setUnion = true
		case "critical_roles", "ip_addresses", "mac_addresses":
			setUnion = true
		case "join_state":
			existing := strings.ToLower(asStringValue(merged["join_state"]))
			incoming := strings.ToLower(asStringValue(value))
			strong := func(s string) bool {
				return s == "ad_domain" || s == "entra_hybrid" || s == "entra_joined" || s == "entra_registered"
			}
			if strong(existing) && !strong(incoming) && priority < 90 {
				return false
			}
		}
	case "app":
		if field == "technologies" || field == "tech_stack" {
			targetField = "tech_stack"
			setUnion = true
		}
	}
	oldTarget := merged[targetField]
	var next any
	if setUnion {
		next = sortedUniqueClaimValues(claimSetValues(value))
	} else {
		next = value
	}
	beforeTarget := canonicalClaimValue(oldTarget)
	afterTarget := canonicalClaimValue(next)
	merged[targetField] = next
	return beforeTarget != afterTarget
}

func (svc *AssetIngestService) precheckIntranetStableTx(
	env *ingestTxEnv, prep preparedIngestItem, kind string, provisional map[string]any, refID int64,
) (assetplane.IngestItemResult, bool, error) {
	bindings := intranetBindingsForItem(env, prep, refID, provisional)
	conflictingBinding, hasConflict, err := precheckStableIdentifierConflictsTx(
		env.ctx, env.tx, env.ownerScopeID, env.plane, kind, bindings, refID)
	if err != nil || !hasConflict {
		return assetplane.IngestItemResult{}, false, err
	}
	cid, err := svc.upsertCandidateTx(env, prep, "conflict:"+kind,
		map[string]any{
			"identifiers": prep.item.Identifiers, "fields": prep.item.Fields,
			"conflict_namespace": conflictingBinding.Namespace,
		}, prep.item.Evidence, "identity_conflict")
	if err != nil {
		return assetplane.IngestItemResult{}, false, err
	}
	return assetplane.IngestItemResult{
		Kind: kind, Status: assetplane.StatusConflict, CandidateID: cid,
		Warnings: []string{"identity_conflict:" + conflictingBinding.Namespace},
	}, true, nil
}

func (svc *AssetIngestService) finalizeIntranetObjectTx(env *ingestTxEnv, prep preparedIngestItem, kind, table string, refID int64, existing map[string]any,
	identityLevel string, writeRow func(merged map[string]any, created bool, seenAt time.Time) error) (assetplane.IngestItemResult, error) {
	result := assetplane.IngestItemResult{Kind: kind}
	created := existing == nil
	merged := map[string]any{}
	if existing != nil {
		for k, v := range existing {
			merged[k] = v
		}
		if observed, ok := merged["updated_at"]; ok {
			_ = observed
		}
		if err := ensureBaselineClaimsTx(env.tx, env.ownerScopeID, env.plane, kind, refID, existing, env.p.seenAt); err != nil {
			return result, err
		}
	}
	// Relationship/scope references are identifiers, not claims. Keep them on
	// the working row so identifier bindings use the same scopes as lookups.
	applyIngestReferencesToRow(&prep.item, kind, merged)
	if kind == "host" && intFromAny(merged["network_scope_id"]) == 0 {
		explicitScope := itemRefID(&prep.item, "network_scope_id")
		if explicitScope == 0 {
			explicitScope = env.batch.NetworkScopeID
		}
		ip := firstNonEmpty(itemIDString(&prep.item, "ip"), firstString(itemStringList(&prep.item, "ip_addresses")))
		scopeID, err := svc.intranetNetworkScopeTx(env, explicitScope, ip)
		if err != nil {
			return result, err
		}
		if scopeID > 0 {
			merged["network_scope_id"] = scopeID
		}
	}
	claims := claimsForIntranetItem(env, prep)
	// Check stable-identifier ownership before writing claims or the row so a
	// conflict leaves the canonical object untouched.
	prospective := map[string]any{}
	for k, v := range merged {
		prospective[k] = v
	}
	for key, value := range claims {
		applyIntranetAcceptedToRow(kind, prospective, key, normalizeClaimValue(value), 100)
	}
	conflictResult, hasConflict, err := svc.precheckIntranetStableTx(env, prep, kind, prospective, refID)
	if err != nil {
		return result, err
	}
	if hasConflict {
		return conflictResult, nil
	}
	accepted, warnings, err := writeClaimsAndDecideTx(env, refID, kind, claims, env.p.seenAt, prep.confidence)
	if err != nil {
		return result, err
	}
	result.Warnings = append(result.Warnings, warnings...)
	changed := created
	fields := make([]string, 0, len(accepted))
	for field := range accepted {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		if applyIntranetAcceptedToRow(kind, merged, field, accepted[field], env.priority) {
			changed = true
		}
	}
	if extra, ok := accepted["extra"]; ok {
		before := canonicalClaimValue(merged["extra"])
		merged["extra"] = mergeExtraMaps(merged["extra"], extra)
		if canonicalClaimValue(merged["extra"]) != before {
			changed = true
		}
	}
	if existing != nil && !created {
		merged["ref_id"] = existing["ref_id"]
	}
	if err := writeRow(merged, created, env.p.seenAt); err != nil {
		return result, err
	}
	obsChanged, err := svc.observeWithChangeTx(env, refID, prep.confidence, prep.item.Evidence)
	if err != nil {
		return result, err
	}
	taskRole := "related"
	if kind == "host" || kind == "ad_domain" || kind == "identity" {
		taskRole = "target"
	}
	taskAdded, err := svc.linkTaskRefTx(env, refID, taskRole)
	if err != nil {
		return result, err
	}
	for _, binding := range intranetBindingsForItem(env, prep, refID, merged) {
		if err := upsertIdentifierBindingTx(env.tx, env.ownerScopeID, refID, env.plane, kind, binding, env.sourceKind, env.sourceID, env.p.seenAt); err != nil {
			return result, err
		}
	}
	_ = env.tx.QueryRow(`SELECT 1 FROM asset_refs WHERE id=$1`, refID).Scan(new(int))
	if created {
		result.Status = assetplane.StatusCreated
	} else if changed {
		result.Status = assetplane.StatusUpdated
	} else if obsChanged || taskAdded {
		result.Status = assetplane.StatusLinked
	} else {
		result.Status = assetplane.StatusUnchanged
	}
	result.RefID = refID
	return result, nil
}

func applyIngestReferencesToRow(item *assetplane.IngestItem, kind string, row map[string]any) {
	if item == nil || row == nil {
		return
	}
	refKeys := []string{"network_scope_id", "host_ref_id", "ad_domain_ref_id", "domain_ref_id", "app_ref_id", "service_ref_id"}
	switch kind {
	case "host":
		refKeys = []string{"network_scope_id"}
	case "identity":
		refKeys = []string{"host_ref_id", "ad_domain_ref_id"}
	case "service":
		refKeys = []string{"host_ref_id"}
	case "endpoint":
		refKeys = []string{"app_ref_id"}
	}
	for _, key := range refKeys {
		if value := itemRefID(item, key); value > 0 && intFromAny(row[key]) <= 0 {
			row[key] = value
		}
	}
}

func intranetBindingsForItem(env *ingestTxEnv, prep preparedIngestItem, refID int64, merged map[string]any) []identifierBinding {
	var out []identifierBinding
	add := func(ns, scope, value, strength string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		out = append(out, identifierBinding{Namespace: ns, ScopeKey: scope, ValueKey: value, Strength: strength, Confidence: prep.confidence})
	}
	netScope := netScopeKey(intFromAny(merged["network_scope_id"]))
	switch prep.item.Kind {
	case "host":
		guid := firstNonEmpty(itemIDString(&prep.item, "ad_object_guid", "object_guid"))
		sid := firstNonEmpty(itemIDString(&prep.item, "ad_sid", "sid"))
		if guid == "" {
			if extra, ok := merged["extra"].(map[string]any); ok {
				if ad, ok := extra["ad"].(map[string]any); ok {
					guid = asStringValue(ad["object_guid"])
					if sid == "" {
						sid = asStringValue(ad["object_sid"])
					}
				}
			}
		}
		add("ad_object_guid", "", strings.ToLower(guid), assetplane.StrengthStable)
		add("ad_sid", "", sid, assetplane.StrengthStable)
		for _, fqdn := range []string{itemIDString(&prep.item, "fqdn"), asStringValue(merged["fqdn"])} {
			if fqdn != "" {
				add("fqdn", netScope, strings.ToLower(fqdn), assetplane.StrengthCorroborated)
			}
		}
		for _, hostname := range []string{itemIDString(&prep.item, "hostname"), asStringValue(merged["hostname"])} {
			if hostname != "" {
				add("hostname", netScope, strings.ToLower(hostname), assetplane.StrengthCorroborated)
			}
		}
		for _, ip := range mergeUniqueStrings(asStringSliceValue(prep.item.Identifiers["ip_addresses"]), itemIDString(&prep.item, "ip")) {
			if ip != "" {
				add("ip", netScope, ip, assetplane.StrengthLocator)
			}
		}
		for _, ip := range asStringSliceValue(merged["ip_addresses"]) {
			add("ip", netScope, ip, assetplane.StrengthLocator)
		}
		for _, mac := range asStringSliceValue(merged["mac_addresses"]) {
			add("mac", netScope, strings.ToLower(mac), assetplane.StrengthCorroborated)
		}
	case "ad_domain":
		add("domain_sid", "", firstNonEmpty(itemIDString(&prep.item, "domain_sid"), asStringValue(merged["domain_sid"])), assetplane.StrengthStable)
		add("fqdn", "", strings.ToLower(firstNonEmpty(itemIDString(&prep.item, "fqdn"), asStringValue(merged["fqdn"]))), assetplane.StrengthCorroborated)
	case "identity":
		scope := domainScopeKey(intFromAny(merged["ad_domain_ref_id"]))
		if asStringValue(merged["identity_source"]) == "local" {
			scope = hostScopeKey(intFromAny(merged["host_ref_id"]))
		}
		add("object_guid", scope, strings.ToLower(firstNonEmpty(itemIDString(&prep.item, "object_guid"), asStringValue(merged["object_guid"]))), assetplane.StrengthStable)
		add("sid", scope, firstNonEmpty(itemIDString(&prep.item, "sid"), asStringValue(merged["sid"])), assetplane.StrengthStable)
		add("upn", scope, strings.ToLower(firstNonEmpty(itemIDString(&prep.item, "upn"), asStringValue(merged["upn"]))), assetplane.StrengthCorroborated)
		add("username", scope, strings.ToLower(firstNonEmpty(itemIDString(&prep.item, "username"), asStringValue(merged["username"]))), assetplane.StrengthCorroborated)
	case "service":
		add("service", hostScopeKey(intFromAny(merged["host_ref_id"])), asStringValue(merged["service_key"]), assetplane.StrengthCorroborated)
	case "app":
		add("app_key", "", strings.ToLower(asStringValue(merged["app_key"])), assetplane.StrengthCorroborated)
		add("url", "", strings.ToLower(asStringValue(merged["url"])), assetplane.StrengthLocator)
	case "endpoint":
		add("endpoint_key", appScopeKey(intFromAny(merged["app_ref_id"])), strings.ToLower(asStringValue(merged["endpoint_key"])), assetplane.StrengthCorroborated)
	}
	return out
}

func (svc *AssetIngestService) applyIntranetHostTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	ips := mergeUniqueStrings(itemStringList(item, "ip_addresses"), itemIDString(item, "ip"))
	for i, ip := range ips {
		if norm, err := assetplane.NormalizeIP(ip); err == nil {
			ips[i] = norm
		}
	}
	macs := itemStringList(item, "mac_addresses")
	for i, mac := range macs {
		macs[i] = strings.ToLower(strings.TrimSpace(mac))
	}
	fqdn := strings.ToLower(firstNonEmpty(itemIDString(item, "fqdn"), asStringValue(item.Fields["fqdn"])))
	hostname := strings.ToLower(firstNonEmpty(itemIDString(item, "hostname"), asStringValue(item.Fields["hostname"])))
	guid := strings.ToLower(itemIDString(item, "ad_object_guid", "object_guid"))
	sid := strings.ToUpper(itemIDString(item, "ad_sid", "sid"))
	explicitScope := itemRefID(item, "network_scope_id")
	if explicitScope == 0 {
		explicitScope = env.batch.NetworkScopeID
	}
	scopeID, err := svc.intranetNetworkScopeTx(env, explicitScope, firstString(ips))
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	netScope := netScopeKey(scopeID)
	lookups := []identifierBinding{}
	addLookup := func(ns, scope, value, strength string) {
		if strings.TrimSpace(value) != "" {
			lookups = append(lookups, identifierBinding{Namespace: ns, ScopeKey: scope, ValueKey: value, Strength: strength})
		}
	}
	addLookup("ad_object_guid", "", guid, assetplane.StrengthStable)
	addLookup("ad_sid", "", sid, assetplane.StrengthStable)
	addLookup("fqdn", netScope, fqdn, assetplane.StrengthCorroborated)
	addLookup("hostname", netScope, hostname, assetplane.StrengthCorroborated)
	for _, ip := range ips {
		addLookup("ip", netScope, ip, assetplane.StrengthLocator)
	}
	for _, mac := range macs {
		addLookup("mac", netScope, strings.ToLower(mac), assetplane.StrengthCorroborated)
	}
	refs, err := findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, "host", lookups)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	// Legacy fallback queries for rows written before asset_identifiers existed.
	legacyFind := func(query string, args ...any) error {
		rows, err := env.tx.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			refs = append(refs, id)
		}
		return rows.Err()
	}
	if guid != "" {
		if err := legacyFind(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND status <> 'deleted' AND lower(COALESCE(extra->'ad'->>'object_guid',''))=lower($2)`, env.ownerScopeID, guid); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	if sid != "" {
		if err := legacyFind(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND status <> 'deleted' AND upper(COALESCE(extra->'ad'->>'object_sid',''))=upper($2)`, env.ownerScopeID, sid); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	scopeMatch := func(column string) string {
		return `((($` + column + `)::bigint = 0 AND network_scope_id IS NULL) OR network_scope_id = ($` + column + `)::bigint)`
	}
	if fqdn != "" {
		if err := legacyFind(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND status <> 'deleted' AND lower(fqdn)=lower($2) AND `+scopeMatch("3"),
			env.ownerScopeID, fqdn, scopeID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	if hostname != "" {
		if err := legacyFind(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND status <> 'deleted' AND lower(hostname)=lower($2) AND `+scopeMatch("3"),
			env.ownerScopeID, hostname, scopeID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	if len(macs) > 0 {
		if err := legacyFind(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND status <> 'deleted' AND mac_addresses && $2::text[] AND `+scopeMatch("3"),
			env.ownerScopeID, marshalStringArray(macs), scopeID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	if len(ips) > 0 {
		for _, ip := range ips {
			ipScope, _ := svc.intranetNetworkScopeTx(env, explicitScope, ip)
			if ipScope > 0 {
				if err := legacyFind(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND status <> 'deleted' AND network_scope_id=$2 AND $3 = ANY(ip_addresses)`, env.ownerScopeID, ipScope, ip); err != nil {
					return assetplane.IngestItemResult{}, err
				}
			} else if err := legacyFind(`SELECT ref_id FROM intranet_hosts WHERE owner_scope_id=$1 AND status <> 'deleted' AND network_scope_id IS NULL AND $2 = ANY(ip_addresses)`, env.ownerScopeID, ip); err != nil {
				return assetplane.IngestItemResult{}, err
			}
		}
	}
	refs = uniqueInt64s(refs)
	targetID, err := validateItemTargetTx(env, prep)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if len(refs) > 1 {
		candPayload := map[string]any{"identifiers": item.Identifiers, "fields": item.Fields, "matched_ref_ids": refs}
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:host", candPayload, item.Evidence, "multiple_host_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: "host", Status: assetplane.StatusConflict, CandidateID: cid, Warnings: []string{"conflict:multiple_host_matches"}}, nil
	}
	var refID int64
	var existing map[string]any
	identityLevel := assetplane.StrengthLocator
	if guid != "" || sid != "" {
		identityLevel = assetplane.StrengthStable
	} else if fqdn != "" || hostname != "" || len(macs) > 0 {
		identityLevel = assetplane.StrengthCorroborated
	}
	if targetID > 0 {
		if len(refs) == 1 && refs[0] == targetID {
			refID = targetID
		} else if len(refs) > 0 {
			candPayload := map[string]any{
				"identifiers": item.Identifiers, "fields": item.Fields,
				"matched_ref_ids": refs, "target_ref_id": targetID,
			}
			cid, err := svc.upsertCandidateTx(env, prep, "conflict:target_mismatch", candPayload, item.Evidence, "target_identifier_mismatch")
			if err != nil {
				return assetplane.IngestItemResult{}, err
			}
			return assetplane.IngestItemResult{
				Kind: "host", Status: assetplane.StatusConflict, CandidateID: cid,
				Warnings: []string{"conflict:target_identifier_mismatch"},
			}, nil
		} else {
			refID = targetID
		}
	} else if len(refs) == 1 {
		refID = refs[0]
	}
	if refID > 0 {
		existing, err = loadObjectRowTx(env.tx, "intranet_hosts", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if existing == nil {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("invalid_reference", "host record is missing")
		}
	}
	if refID == 0 {
		provisional := map[string]any{
			"network_scope_id": scopeID,
			"hostname":         hostname,
			"fqdn":             fqdn,
			"ip_addresses":     ips,
			"mac_addresses":    macs,
		}
		if extra, ok := item.Fields["extra"]; ok {
			provisional["extra"] = extra
		}
		conflictResult, hasConflict, err := svc.precheckIntranetStableTx(env, prep, "host", provisional, 0)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if hasConflict {
			return conflictResult, nil
		}
		hostKey := ""
		switch {
		case guid != "":
			hostKey = "guid:" + guid
		case sid != "":
			hostKey = "sid:" + sid
		case fqdn != "":
			hostKey = "fqdn:" + fqdn
		case hostname != "":
			hostKey = "hostname:" + hostname
		case len(ips) > 0:
			hostKey = fmt.Sprintf("ip:%d:%s", scopeID, ips[0])
		default:
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_host_identity", "host needs a stable id, name or address")
		}
		display := firstNonEmpty(fqdn, hostname, guid, sid, firstString(ips))
		refID, _, err = svc.upsertPlaneRefTx(env, "host", "intranet:host:"+hostKey, display, prep.observedAt, env.p.seenAt, identityLevel)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		existing, err = loadObjectRowTx(env.tx, "intranet_hosts", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	// Build host row inside the writer callback. We need host_key preserved
	// from existing rows or derived deterministically.
	hostKeyValue := ""
	if refID > 0 {
		if row, err := loadObjectRowTx(env.tx, "intranet_hosts", refID); err == nil && row != nil {
			hostKeyValue = asStringValue(row["host_key"])
		}
	}
	if hostKeyValue == "" {
		switch {
		case guid != "":
			hostKeyValue = "guid:" + guid
		case sid != "":
			hostKeyValue = "sid:" + sid
		case fqdn != "":
			hostKeyValue = "fqdn:" + fqdn
		case hostname != "":
			hostKeyValue = "hostname:" + hostname
		case len(ips) > 0:
			hostKeyValue = fmt.Sprintf("ip:%d:%s", scopeID, ips[0])
		default:
			hostKeyValue = fmt.Sprintf("ref:%d", refID)
		}
	}
	result, err := svc.finalizeIntranetObjectTx(env, prep, "host", "intranet_hosts", refID, existing, identityLevel,
		func(merged map[string]any, createdRow bool, seenAt time.Time) error {
			hostnameVal := firstNonEmpty(asStringValue(merged["hostname"]), hostname)
			fqdnVal := strings.ToLower(firstNonEmpty(asStringValue(merged["fqdn"]), fqdn))
			osVal := asStringValue(merged["operating_system"])
			joinState := strings.ToLower(firstNonEmpty(asStringValue(merged["join_state"]), "unknown"))
			if joinState == "" {
				joinState = "unknown"
			}
			workgroup := asStringValue(merged["workgroup_name"])
			ipList := asStringSliceValue(merged["ip_addresses"])
			ipList = mergeUniqueStrings(ipList, ips...)
			macList := asStringSliceValue(merged["mac_addresses"])
			macList = mergeUniqueStrings(macList, macs...)
			rolesList := stringListFromClaim(merged["critical_roles"])
			missing := hostMissingFields(hostnameVal, fqdnVal, osVal, ipList, macList)
			if scopeID <= 0 && intFromAny(merged["network_scope_id"]) <= 0 {
				missing = append(missing, "network_scope_id")
			}
			extra := mergeExtraMaps(merged["extra"], nil)
			extraRaw, _ := json.Marshal(extra)
			scopeArg := any(nil)
			effectiveScope := scopeID
			if existingScope := intFromAny(merged["network_scope_id"]); existingScope > 0 {
				effectiveScope = existingScope
				scopeArg = existingScope
			} else if effectiveScope > 0 {
				scopeArg = effectiveScope
			}
			display := firstNonEmpty(fqdnVal, hostnameVal, firstString(ipList))
			_ = svc.touchScopedRefTx(env.tx, refID, display, seenAt)
			if createdRow {
				_, err := env.tx.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, network_scope_id, host_key, hostname, fqdn,
                           ip_addresses, mac_addresses, operating_system, join_state, workgroup_name,
                           critical_roles, status, missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7::text[],$8::text[],$9,$10,$11,$12::text[],'active',$13::text[],$14::jsonb,$15,$16)`,
					refID, env.ownerScopeID, scopeArg, hostKeyValue, hostnameVal, fqdnVal,
					marshalStringArray(ipList), marshalStringArray(macList), osVal, joinState, workgroup,
					marshalStringArray(rolesList), marshalStringArray(missing), string(extraRaw), prep.observedAt, seenAt)
				return err
			}
			_, err := env.tx.Exec(`
UPDATE intranet_hosts SET
    network_scope_id = COALESCE(network_scope_id, $2),
    hostname = CASE WHEN $3 <> '' THEN $3 ELSE hostname END,
    fqdn = CASE WHEN $4 <> '' THEN $4 ELSE fqdn END,
    ip_addresses = $5::text[],
    mac_addresses = $6::text[],
    operating_system = CASE WHEN $7 <> '' THEN $7 ELSE operating_system END,
    join_state = CASE
        WHEN join_state IN ('ad_domain','entra_hybrid','entra_joined','entra_registered') AND $8 NOT IN ('ad_domain','entra_hybrid','entra_joined','entra_registered') THEN join_state
        ELSE $8 END,
    workgroup_name = CASE WHEN $9 <> '' THEN $9 ELSE workgroup_name END,
    critical_roles = $10::text[],
    status = 'active', missing_fields = $11::text[], extra = $12::jsonb,
    last_seen = GREATEST(last_seen, $13), updated_at = now()
WHERE ref_id = $1`,
				refID, scopeArg, hostnameVal, fqdnVal, marshalStringArray(ipList), marshalStringArray(macList),
				osVal, joinState, workgroup, marshalStringArray(rolesList), marshalStringArray(missing),
				string(extraRaw), seenAt)
			if err != nil {
				return err
			}
			for _, ip := range ipList {
				ipScopeID, _ := svc.intranetNetworkScopeTx(env, explicitScope, ip)
				var ptr *int64
				if ipScopeID > 0 {
					v := ipScopeID
					ptr = &v
				}
				if err := env.p.upsertHostAddress(refID, ptr, ip, firstString(macList), env.sourceID); err != nil {
					return err
				}
			}
			return nil
		})
	return result, err
}

func uniqueInt64s(in []int64) []int64 {
	if len(in) <= 1 {
		return in
	}
	seen := map[int64]bool{}
	out := make([]int64, 0, len(in))
	for _, id := range in {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (svc *AssetIngestService) deleteIntranetItemTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	var refID int64
	// A repeated delete of an explicit target must be able to observe the
	// deleted resource row and report already_deleted instead of failing the
	// active-row validation used by observe/update operations.
	if item.TargetRefID > 0 {
		if err := validateScopedRefRowTx(env.tx, env.ownerScopeID, env.plane, item.Kind, item.TargetRefID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
		refID = item.TargetRefID
	}
	if refID == 0 {
		refs, err := svc.findIntranetDeleteRefsTx(env, prep)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if len(refs) == 0 {
			return assetplane.IngestItemResult{Kind: item.Kind, Status: assetplane.StatusUnchanged, Warnings: []string{"delete_target_not_found"}}, nil
		}
		if len(refs) > 1 {
			cid, err := svc.upsertCandidateTx(env, prep, "conflict:delete:"+item.Kind,
				map[string]any{"identifiers": item.Identifiers, "matched_ref_ids": refs},
				item.Evidence, "multiple_delete_matches")
			if err != nil {
				return assetplane.IngestItemResult{}, err
			}
			return assetplane.IngestItemResult{
				Kind: item.Kind, Status: assetplane.StatusConflict, CandidateID: cid,
				Warnings: []string{"conflict:multiple_delete_matches"},
			}, nil
		}
		refID = refs[0]
	}
	if err := validateScopedRefRowTx(env.tx, env.ownerScopeID, env.plane, item.Kind, refID); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	table := ingestPlaneTables[env.plane][item.Kind]
	if table == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("unsupported_kind", "kind is not supported")
	}
	var currentStatus string
	if err := env.tx.QueryRow(`SELECT status FROM `+table+` WHERE ref_id=$1 AND owner_scope_id=$2`,
		refID, env.ownerScopeID).Scan(&currentStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return assetplane.IngestItemResult{Kind: item.Kind, Status: assetplane.StatusUnchanged, Warnings: []string{"delete_target_not_found"}}, nil
		}
		return assetplane.IngestItemResult{}, err
	}
	if currentStatus == "deleted" {
		return assetplane.IngestItemResult{
			Kind: item.Kind, Status: assetplane.StatusDeleted, RefID: refID,
			Warnings: []string{"already_deleted"},
		}, nil
	}
	if _, err := env.tx.Exec(`UPDATE `+table+` SET status='deleted', updated_at=now() WHERE ref_id=$1 AND owner_scope_id=$2`,
		refID, env.ownerScopeID); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if _, err := env.tx.Exec(`UPDATE asset_identifiers SET status='retired', updated_at=now() WHERE asset_ref_id=$1 AND status='active'`, refID); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if err := svc.touchScopedRefTx(env.tx, refID, "", env.p.seenAt); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if _, err := svc.observeWithChangeTx(env, refID, prep.confidence, prep.item.Evidence); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if _, err := svc.linkTaskRefTx(env, refID, "related"); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	return assetplane.IngestItemResult{Kind: item.Kind, Status: assetplane.StatusDeleted, RefID: refID}, nil
}

func (svc *AssetIngestService) findIntranetDeleteRefsTx(env *ingestTxEnv, prep preparedIngestItem) ([]int64, error) {
	item := &prep.item
	collectLegacy := func(refs *[]int64, query string, args ...any) error {
		rows, err := env.tx.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			*refs = append(*refs, id)
		}
		return rows.Err()
	}
	var lookups []identifierBinding
	add := func(namespace, scope, value, strength string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		lookups = append(lookups, identifierBinding{
			Namespace: namespace, ScopeKey: scope, ValueKey: value, Strength: strength,
		})
	}
	var refs []int64
	switch item.Kind {
	case "host":
		ips := itemStringList(item, "ip_addresses", "ip")
		for i, ip := range ips {
			if normalized, err := assetplane.NormalizeIP(ip); err == nil {
				ips[i] = normalized
			}
		}
		macs := itemStringList(item, "mac_addresses", "mac")
		explicitScope := itemRefID(item, "network_scope_id")
		if explicitScope == 0 {
			explicitScope = env.batch.NetworkScopeID
		}
		scopeID, err := svc.intranetNetworkScopeTx(env, explicitScope, firstString(ips))
		if err != nil {
			return nil, err
		}
		scope := netScopeKey(scopeID)
		guid := strings.ToLower(itemIDString(item, "ad_object_guid", "object_guid"))
		sid := strings.ToUpper(itemIDString(item, "ad_sid", "sid"))
		fqdn := strings.ToLower(itemIDString(item, "fqdn"))
		hostname := strings.ToLower(itemIDString(item, "hostname"))
		add("ad_object_guid", "", guid, assetplane.StrengthStable)
		add("ad_sid", "", sid, assetplane.StrengthStable)
		add("fqdn", scope, fqdn, assetplane.StrengthCorroborated)
		add("hostname", scope, hostname, assetplane.StrengthCorroborated)
		for _, ip := range ips {
			add("ip", scope, ip, assetplane.StrengthLocator)
		}
		for _, mac := range macs {
			add("mac", scope, strings.ToLower(mac), assetplane.StrengthCorroborated)
		}
		if err := collectLegacy(&refs, `
SELECT ref_id FROM intranet_hosts
WHERE owner_scope_id=$1 AND status <> 'deleted' AND (
    ($2 <> '' AND lower(COALESCE(extra->'ad'->>'object_guid',''))=lower($2)) OR
    ($3 <> '' AND upper(COALESCE(extra->'ad'->>'object_sid',''))=upper($3)) OR
    ($4 <> '' AND lower(fqdn)=lower($4) AND (($9::bigint=0 AND network_scope_id IS NULL) OR network_scope_id=$9::bigint)) OR
    ($5 <> '' AND lower(hostname)=lower($5) AND (($9::bigint=0 AND network_scope_id IS NULL) OR network_scope_id=$9::bigint)) OR
    (cardinality($7::text[]) > 0 AND ip_addresses && $7::text[] AND (($9::bigint=0 AND network_scope_id IS NULL) OR network_scope_id=$9::bigint)) OR
    (cardinality($8::text[]) > 0 AND mac_addresses && $8::text[] AND (($9::bigint=0 AND network_scope_id IS NULL) OR network_scope_id=$9::bigint))
)`, env.ownerScopeID, guid, sid, fqdn, hostname, scopeID, marshalStringArray(ips), marshalStringArray(macs), scopeID); err != nil {
			return nil, err
		}
	case "ad_domain":
		sid := strings.ToUpper(itemIDString(item, "domain_sid", "sid"))
		fqdn := strings.ToLower(itemIDString(item, "fqdn", "domain_fqdn"))
		add("domain_sid", "", sid, assetplane.StrengthStable)
		add("fqdn", "", fqdn, assetplane.StrengthCorroborated)
		if err := collectLegacy(&refs, `
SELECT ref_id FROM ad_domains
WHERE owner_scope_id=$1 AND status <> 'deleted' AND (
    ($2 <> '' AND upper(domain_sid)=upper($2)) OR
    ($3 <> '' AND lower(fqdn)=lower($3))
)`, env.ownerScopeID, sid, fqdn); err != nil {
			return nil, err
		}
	case "identity":
		source := strings.ToLower(firstNonEmpty(itemIDString(item, "identity_source"), asStringValue(item.Fields["identity_source"])))
		hostRefID := itemRefID(item, "host_ref_id")
		domainRefID := itemRefID(item, "ad_domain_ref_id")
		if domainRefID == 0 {
			if fqdn := strings.ToLower(firstNonEmpty(itemIDString(item, "ad_domain", "domain_fqdn"), asStringValue(item.Fields["ad_domain"]), asStringValue(item.Fields["domain_fqdn"]))); fqdn != "" {
				_ = env.tx.QueryRow(`SELECT ref_id FROM ad_domains WHERE owner_scope_id=$1 AND lower(fqdn)=lower($2) AND status <> 'deleted' LIMIT 1`,
					env.ownerScopeID, fqdn).Scan(&domainRefID)
			}
		}
		if source == "" {
			if hostRefID > 0 {
				source = "local"
			} else {
				source = "ad"
			}
		}
		scope := domainScopeKey(domainRefID)
		if source == "local" {
			scope = hostScopeKey(hostRefID)
		}
		guid := strings.ToLower(itemIDString(item, "object_guid", "ad_object_guid"))
		sid := strings.ToUpper(itemIDString(item, "sid", "ad_sid"))
		upn := strings.ToLower(itemIDString(item, "upn"))
		username := strings.ToLower(itemIDString(item, "username"))
		add("object_guid", scope, guid, assetplane.StrengthStable)
		add("sid", scope, sid, assetplane.StrengthStable)
		add("upn", scope, upn, assetplane.StrengthCorroborated)
		add("username", scope, username, assetplane.StrengthCorroborated)
		if err := collectLegacy(&refs, `
SELECT ref_id FROM intranet_identities
WHERE owner_scope_id=$1 AND status <> 'deleted'
  AND ($2='' OR identity_source=$2)
  AND ($3=0 OR host_ref_id=$3)
  AND ($4=0 OR ad_domain_ref_id=$4)
  AND (
      ($5 <> '' AND lower(object_guid)=lower($5)) OR
      ($6 <> '' AND upper(sid)=upper($6)) OR
      ($7 <> '' AND lower(upn)=lower($7)) OR
      ($8 <> '' AND lower(username)=lower($8))
  )`, env.ownerScopeID, source, hostRefID, domainRefID, guid, sid, upn, username); err != nil {
			return nil, err
		}
	case "service":
		hostRefID := itemRefID(item, "host_ref_id")
		if hostRefID <= 0 {
			return nil, assetplane.IngestErrorf("host_ref_required", "service delete requires host_ref_id")
		}
		if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "host", hostRefID); err != nil {
			return nil, err
		}
		serviceKey := itemIDString(item, "service_key")
		if serviceKey == "" {
			port := intFromAny(item.Identifiers["port"])
			if port == 0 {
				port = intFromAny(item.Fields["port"])
			}
			if port > 0 {
				transport := normaliseIngestTransport(firstNonEmpty(itemIDString(item, "transport", "proto"), asStringValue(item.Fields["transport"]), asStringValue(item.Fields["proto"])))
				serviceKey = fmt.Sprintf("%s:%d", transport, port)
			}
		}
		add("service", hostScopeKey(hostRefID), serviceKey, assetplane.StrengthCorroborated)
		if serviceKey != "" {
			if err := collectLegacy(&refs, `
SELECT ref_id FROM intranet_services
WHERE owner_scope_id=$1 AND host_ref_id=$2 AND lower(service_key)=lower($3) AND status <> 'deleted'`,
				env.ownerScopeID, hostRefID, serviceKey); err != nil {
				return nil, err
			}
		}
	case "app":
		rawURL := firstNonEmpty(itemIDString(item, "url"), asStringValue(item.Fields["url"]))
		cleanURL, origin := "", ""
		if rawURL != "" {
			var err error
			cleanURL, origin, err = assetplane.NormalizeURL(rawURL)
			if err != nil {
				return nil, assetplane.IngestErrorf("invalid_url", "app url is invalid")
			}
		}
		appKey := normalizeAppKey(itemIDString(item, "app_key"))
		if appKey == "" && origin != "" {
			appKey = normalizeAppKey(origin)
		}
		add("app_key", "", strings.ToLower(appKey), assetplane.StrengthCorroborated)
		add("url", "", strings.ToLower(cleanURL), assetplane.StrengthLocator)
		if err := collectLegacy(&refs, `
SELECT ref_id FROM intranet_apps
WHERE owner_scope_id=$1 AND status <> 'deleted' AND (
    ($2 <> '' AND lower(app_key)=lower($2)) OR
    ($3 <> '' AND lower(url)=lower($3))
)`, env.ownerScopeID, appKey, cleanURL); err != nil {
			return nil, err
		}
	case "endpoint":
		appRefID := itemRefID(item, "app_ref_id")
		if appRefID <= 0 {
			return nil, assetplane.IngestErrorf("app_ref_required", "endpoint delete requires app_ref_id")
		}
		if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "app", appRefID); err != nil {
			return nil, err
		}
		method := strings.ToUpper(firstNonEmpty(itemIDString(item, "method"), asStringValue(item.Fields["method"])))
		rawURL := firstNonEmpty(itemIDString(item, "url"), asStringValue(item.Fields["url"]))
		cleanURL := ""
		if rawURL != "" {
			var err error
			cleanURL, _, err = assetplane.NormalizeURL(rawURL)
			if err != nil {
				return nil, assetplane.IngestErrorf("invalid_url", "endpoint url is invalid")
			}
		}
		endpointKey := itemIDString(item, "endpoint_key")
		if endpointKey == "" && method != "" && cleanURL != "" {
			endpointKey = method + ":" + strings.ToLower(cleanURL)
		}
		add("endpoint_key", appScopeKey(appRefID), strings.ToLower(endpointKey), assetplane.StrengthCorroborated)
		if endpointKey != "" {
			if err := collectLegacy(&refs, `
SELECT ref_id FROM intranet_endpoints
WHERE owner_scope_id=$1 AND app_ref_id=$2 AND lower(endpoint_key)=lower($3) AND status <> 'deleted'`,
				env.ownerScopeID, appRefID, endpointKey); err != nil {
				return nil, err
			}
		}
	default:
		return nil, assetplane.IngestErrorf("unsupported_kind", "kind %q is not supported", item.Kind)
	}
	found, err := findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, item.Kind, lookups)
	if err != nil {
		return nil, err
	}
	refs = append(refs, found...)
	return uniqueInt64s(refs), nil
}

// ---- ad_domain -----------------------------------------------------------

func (svc *AssetIngestService) applyIntranetDomainTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	fqdn := strings.ToLower(firstNonEmpty(itemIDString(item, "fqdn"), asStringValue(item.Fields["fqdn"])))
	sid := strings.ToUpper(firstNonEmpty(itemIDString(item, "domain_sid"), asStringValue(item.Fields["domain_sid"])))
	if fqdn == "" && sid == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_domain_identity", "domain needs fqdn or domain_sid")
	}
	targetID, err := validateItemTargetTx(env, prep)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	var refs []int64
	if targetID > 0 {
		refs = []int64{targetID}
	} else {
		lookups := []identifierBinding{}
		if sid != "" {
			lookups = append(lookups, identifierBinding{Namespace: "domain_sid", ValueKey: sid, Strength: assetplane.StrengthStable})
		}
		if fqdn != "" {
			lookups = append(lookups, identifierBinding{Namespace: "fqdn", ValueKey: fqdn, Strength: assetplane.StrengthCorroborated})
		}
		refs, err = findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, "ad_domain", lookups)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		rows, err := env.tx.Query(`
SELECT ref_id FROM ad_domains
WHERE owner_scope_id=$1 AND status <> 'deleted'
  AND (($2 <> '' AND upper(domain_sid)=upper($2)) OR ($3 <> '' AND lower(fqdn)=lower($3)))`,
			env.ownerScopeID, sid, fqdn)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		for rows.Next() {
			var id int64
			_ = rows.Scan(&id)
			refs = append(refs, id)
		}
		rows.Close()
		refs = uniqueInt64s(refs)
	}
	if len(refs) > 1 {
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:ad_domain", map[string]any{"identifiers": item.Identifiers, "fields": item.Fields}, item.Evidence, "multiple_domain_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: "ad_domain", Status: assetplane.StatusConflict, CandidateID: cid, Warnings: []string{"conflict:multiple_domain_matches"}}, nil
	}
	if len(refs) == 0 && env.priority < 80 {
		cid, err := svc.upsertCandidateTx(env, prep, "candidate:ad_domain", map[string]any{"identifiers": item.Identifiers, "fields": item.Fields}, item.Evidence, "ad_domain_requires_directory")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: "ad_domain", Status: assetplane.StatusCandidate, CandidateID: cid, Warnings: []string{"ad_domain_requires_directory"}}, nil
	}
	var refID int64
	existing := map[string]any(nil)
	if len(refs) == 1 {
		refID = refs[0]
		existing, err = loadObjectRowTx(env.tx, "ad_domains", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	domainKey := adDomainStableKey(sid, fqdn)
	if domainKey == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_domain_identity", "domain needs fqdn or domain_sid")
	}
	if refID == 0 {
		var inserted bool
		conflictResult, hasConflict, err := svc.precheckIntranetStableTx(env, prep, "ad_domain",
			map[string]any{"fqdn": fqdn, "domain_sid": sid, "netbios": itemIDString(item, "netbios")}, 0)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if hasConflict {
			return conflictResult, nil
		}
		refID, inserted, err = svc.upsertPlaneRefTx(env, "ad_domain", "intranet:ad_domain:"+domainKey, firstNonEmpty(strings.ToUpper(itemIDString(item, "netbios")), fqdn), prep.observedAt, env.p.seenAt, assetplane.StrengthCorroborated)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		existing, err = loadObjectRowTx(env.tx, "ad_domains", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		_ = inserted
	}
	domainKeyForRow := domainKey
	if existing != nil && asStringValue(existing["domain_key"]) != "" {
		domainKeyForRow = asStringValue(existing["domain_key"])
	}
	result, err := svc.finalizeIntranetObjectTx(env, prep, "ad_domain", "ad_domains", refID, existing, assetplane.StrengthCorroborated,
		func(merged map[string]any, createdRow bool, seenAt time.Time) error {
			fqdnVal := strings.ToLower(firstNonEmpty(asStringValue(merged["fqdn"]), fqdn))
			sidVal := strings.ToUpper(firstNonEmpty(asStringValue(merged["domain_sid"]), sid))
			netbiosVal := strings.ToUpper(firstNonEmpty(asStringValue(merged["netbios"]), itemIDString(item, "netbios")))
			extra := mergeExtraMaps(merged["extra"], nil)
			for _, key := range []string{"is_trust", "trust_partner", "trust_direction", "trust_type", "trust_attributes"} {
				if v, ok := item.Fields[key]; ok {
					extra[key] = v
				}
			}
			if v, ok := item.Fields["forest_root_domain"]; ok {
				extra["forest_root_domain"] = v
			}
			extraRaw, _ := json.Marshal(extra)
			missing := []string{}
			if sidVal == "" && extra["is_trust"] != true {
				missing = append(missing, "domain_sid")
			}
			if fqdnVal == "" {
				missing = append(missing, "fqdn")
			}
			_ = svc.touchScopedRefTx(env.tx, refID, firstNonEmpty(netbiosVal, fqdnVal), seenAt)
			if createdRow {
				_, err := env.tx.Exec(`
INSERT INTO ad_domains(ref_id, owner_scope_id, domain_key, domain_sid, fqdn, netbios, status,
                       missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,'active',$7::text[],$8::jsonb,$9,$10)`,
					refID, env.ownerScopeID, domainKeyForRow, sidVal, fqdnVal, netbiosVal,
					marshalStringArray(missing), string(extraRaw), prep.observedAt, seenAt)
				return err
			}
			_, err := env.tx.Exec(`
UPDATE ad_domains SET
    domain_sid = CASE WHEN $2 <> '' THEN $2 ELSE domain_sid END,
    fqdn = CASE WHEN $3 <> '' THEN $3 ELSE fqdn END,
    netbios = CASE WHEN $4 <> '' THEN $4 ELSE netbios END,
    status = 'active', missing_fields = $5::text[], extra = $6::jsonb,
    last_seen = GREATEST(last_seen, $7), updated_at = now()
WHERE ref_id = $1`, refID, sidVal, fqdnVal, netbiosVal, marshalStringArray(missing), string(extraRaw), seenAt)
			return err
		})
	return result, err
}

// ---- identity ------------------------------------------------------------

func (svc *AssetIngestService) applyIntranetIdentityTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	source := strings.ToLower(firstNonEmpty(asStringValue(item.Fields["identity_source"]), itemIDString(item, "identity_source")))
	hostRefID := itemRefID(item, "host_ref_id")
	domainRefID := itemRefID(item, "ad_domain_ref_id")
	if source == "" {
		if hostRefID > 0 {
			source = "local"
		} else {
			source = "ad"
		}
	}
	guid := strings.ToLower(firstNonEmpty(itemIDString(item, "object_guid"), asStringValue(item.Fields["object_guid"])))
	sid := strings.ToUpper(firstNonEmpty(itemIDString(item, "sid"), asStringValue(item.Fields["sid"])))
	username := strings.TrimSpace(firstNonEmpty(itemIDString(item, "username"), asStringValue(item.Fields["username"])))
	upn := strings.ToLower(firstNonEmpty(itemIDString(item, "upn"), asStringValue(item.Fields["upn"])))
	subtype := firstNonEmpty(asStringValue(item.Fields["subtype"]), "user")
	targetID, err := validateItemTargetTx(env, prep)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if source == "local" {
		if hostRefID == 0 {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("host_ref_required", "local identity requires host_ref_id")
		}
		if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "host", hostRefID); err != nil {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("host_ref_required", "local identity host was not found")
		}
	} else {
		if domainRefID == 0 {
			fqdn := strings.ToLower(firstNonEmpty(itemIDString(item, "ad_domain", "domain_fqdn"), asStringValue(item.Fields["ad_domain"]), asStringValue(item.Fields["domain_fqdn"])))
			if fqdn != "" {
				_ = env.tx.QueryRow(`SELECT ref_id FROM ad_domains WHERE owner_scope_id=$1 AND lower(fqdn)=lower($2) AND status <> 'deleted' LIMIT 1`,
					env.ownerScopeID, fqdn).Scan(&domainRefID)
			}
		}
		if domainRefID == 0 {
			if env.priority < 90 {
				cid, err := svc.upsertCandidateTx(env, prep, "candidate:identity:domain", map[string]any{"identifiers": item.Identifiers, "fields": item.Fields}, item.Evidence, "ad_domain_required")
				if err != nil {
					return assetplane.IngestItemResult{}, err
				}
				return assetplane.IngestItemResult{Kind: "identity", Status: assetplane.StatusCandidate, CandidateID: cid, Warnings: []string{"ad_domain_required"}}, nil
			}
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("ad_domain_required", "AD identity requires a resolvable ad_domain")
		}
		if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "ad_domain", domainRefID); err != nil {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("ad_domain_required", "AD domain was not found")
		}
	}
	scopeKey := domainScopeKey(domainRefID)
	if source == "local" {
		scopeKey = hostScopeKey(hostRefID)
	}
	var refs []int64
	if targetID > 0 {
		refs = []int64{targetID}
	} else {
		lookups := []identifierBinding{}
		if guid != "" {
			lookups = append(lookups, identifierBinding{Namespace: "object_guid", ScopeKey: scopeKey, ValueKey: guid})
		}
		if sid != "" {
			lookups = append(lookups, identifierBinding{Namespace: "sid", ScopeKey: scopeKey, ValueKey: sid})
		}
		if upn != "" {
			lookups = append(lookups, identifierBinding{Namespace: "upn", ScopeKey: scopeKey, ValueKey: upn})
		}
		if username != "" {
			lookups = append(lookups, identifierBinding{Namespace: "username", ScopeKey: scopeKey, ValueKey: strings.ToLower(username)})
		}
		refs, err = findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, "identity", lookups)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		query := `SELECT ref_id FROM intranet_identities WHERE owner_scope_id=$1 AND identity_source=$2 AND status <> 'deleted'`
		args := []any{env.ownerScopeID, source}
		if source == "local" {
			query += ` AND host_ref_id=$3`
			args = append(args, hostRefID)
		} else {
			query += ` AND ad_domain_ref_id=$3`
			args = append(args, domainRefID)
		}
		if guid != "" {
			query += ` AND lower(object_guid)=lower($4)`
			args = append(args, guid)
		} else if sid != "" {
			query += ` AND upper(sid)=upper($4)`
			args = append(args, sid)
		} else if upn != "" {
			query += ` AND lower(upn)=lower($4)`
			args = append(args, upn)
		} else if username != "" {
			query += ` AND lower(username)=lower($4)`
			args = append(args, username)
		} else {
			query += ` AND false`
		}
		rows, err := env.tx.Query(query, args...)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		for rows.Next() {
			var id int64
			_ = rows.Scan(&id)
			refs = append(refs, id)
		}
		rows.Close()
		refs = uniqueInt64s(refs)
	}
	if len(refs) > 1 {
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:identity", map[string]any{"identifiers": item.Identifiers, "fields": item.Fields}, item.Evidence, "multiple_identity_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: "identity", Status: assetplane.StatusConflict, CandidateID: cid, Warnings: []string{"conflict:multiple_identity_matches"}}, nil
	}
	var refID int64
	existing := map[string]any(nil)
	if len(refs) == 1 {
		refID = refs[0]
		existing, err = loadObjectRowTx(env.tx, "intranet_identities", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	keyPart := firstNonEmpty(guid, sid, upn, username)
	if keyPart == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_identity_identifier", "identity needs object_guid, sid, upn or username")
	}
	identityKey := source + ":" + scopeKey + ":" + subtype + ":" + normalizeADKeyPart(keyPart)
	if existing != nil && asStringValue(existing["identity_key"]) != "" {
		identityKey = asStringValue(existing["identity_key"])
	}
	if refID == 0 {
		conflictResult, hasConflict, err := svc.precheckIntranetStableTx(env, prep, "identity",
			map[string]any{
				"identity_source":  source,
				"host_ref_id":      hostRefID,
				"ad_domain_ref_id": domainRefID,
				"object_guid":      guid,
				"sid":              sid,
			}, 0)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if hasConflict {
			return conflictResult, nil
		}
		refID, _, err = svc.upsertPlaneRefTx(env, "identity", "intranet:identity:"+identityKey, firstNonEmpty(upn, displayNameFromItem(item), username, sid, guid), prep.observedAt, env.p.seenAt, assetplane.StrengthStable)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		existing, err = loadObjectRowTx(env.tx, "intranet_identities", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	result, err := svc.finalizeIntranetObjectTx(env, prep, "identity", "intranet_identities", refID, existing, assetplane.StrengthStable,
		func(merged map[string]any, createdRow bool, seenAt time.Time) error {
			usernameVal := firstNonEmpty(asStringValue(merged["username"]), username)
			upnVal := strings.ToLower(firstNonEmpty(asStringValue(merged["upn"]), upn))
			display := firstNonEmpty(asStringValue(merged["display_name"]), displayNameFromItem(item), upnVal, usernameVal)
			subtypeVal := firstNonEmpty(asStringValue(merged["subtype"]), subtype)
			roles := asStringSliceValue(merged["roles"])
			groups := asStringSliceValue(merged["group_names"])
			extra := mergeExtraMaps(merged["extra"], nil)
			extraRaw, _ := json.Marshal(extra)
			guidVal := strings.ToLower(firstNonEmpty(asStringValue(merged["object_guid"]), guid))
			sidVal := strings.ToUpper(firstNonEmpty(asStringValue(merged["sid"]), sid))
			var accountEnabled any
			if v, ok := merged["account_enabled"]; ok {
				accountEnabled = v
			}
			isAdmin, _ := merged["is_admin"].(bool)
			missing := []string{}
			if display == "" {
				missing = append(missing, "display_name")
			}
			_ = svc.touchScopedRefTx(env.tx, refID, display, seenAt)
			var domainArg, hostArg any
			if source == "local" {
				hostArg = hostRefID
			} else {
				domainArg = domainRefID
			}
			if createdRow {
				_, err := env.tx.Exec(`
INSERT INTO intranet_identities(ref_id, owner_scope_id, identity_key, identity_source, ad_domain_ref_id, host_ref_id,
                               object_guid, sid, username, upn, display_name, subtype, account_enabled, is_admin,
                               roles, group_names, status, missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::text[],$16::text[],'active',$17::text[],$18::jsonb,$19,$20)`,
					refID, env.ownerScopeID, identityKey, source, domainArg, hostArg,
					guidVal, sidVal, usernameVal, upnVal, display, subtypeVal, accountEnabled, isAdmin,
					marshalStringArray(roles), marshalStringArray(groups), marshalStringArray(missing),
					string(extraRaw), prep.observedAt, seenAt)
				return err
			}
			_, err := env.tx.Exec(`
UPDATE intranet_identities SET
    object_guid = CASE WHEN $2 <> '' THEN $2 ELSE object_guid END,
    sid = CASE WHEN $3 <> '' THEN $3 ELSE sid END,
    username = CASE WHEN $4 <> '' THEN $4 ELSE username END,
    upn = CASE WHEN $5 <> '' THEN $5 ELSE upn END,
    display_name = CASE WHEN $6 <> '' THEN $6 ELSE display_name END,
    subtype = CASE WHEN $7 <> '' THEN $7 ELSE subtype END,
    account_enabled = COALESCE($8, account_enabled),
    is_admin = $9 OR is_admin,
    roles = $10::text[],
    group_names = $11::text[],
    status = 'active', missing_fields = $12::text[], extra = $13::jsonb,
    last_seen = GREATEST(last_seen, $14), updated_at = now()
WHERE ref_id = $1`, refID, guidVal, sidVal, usernameVal, upnVal, display, subtypeVal, accountEnabled, isAdmin,
				marshalStringArray(roles), marshalStringArray(groups), marshalStringArray(missing), string(extraRaw), seenAt)
			return err
		})
	return result, err
}

func displayNameFromItem(item *assetplane.IngestItem) string {
	for _, key := range []string{"display_name", "name"} {
		if v, ok := item.Fields[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ---- service -------------------------------------------------------------

func (svc *AssetIngestService) applyIntranetServiceTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	hostRefID := itemRefID(item, "host_ref_id")
	if hostRefID == 0 {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("host_ref_required", "service requires host_ref_id")
	}
	if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "host", hostRefID); err != nil {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("host_ref_required", "service host was not found")
	}
	port := int(itemRefID(item, "port"))
	if port <= 0 {
		if v, ok := item.Fields["port"]; ok {
			port = int(intFromAny(v))
		}
	}
	if port <= 0 || port > 65535 {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("invalid_port", "service port is required")
	}
	transport := strings.ToLower(firstNonEmpty(itemIDString(item, "transport", "proto"), asStringValue(item.Fields["transport"]), asStringValue(item.Fields["proto"])))
	if transport == "" {
		transport = "tcp"
	}
	transport = normaliseIngestTransport(transport)
	serviceKey := firstNonEmpty(itemIDString(item, "service_key"))
	if serviceKey == "" {
		serviceKey = fmt.Sprintf("%s:%d", transport, port)
	}
	targetID, err := validateItemTargetTx(env, prep)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	var refs []int64
	if targetID > 0 {
		refs = []int64{targetID}
	} else {
		lookups := []identifierBinding{{Namespace: "service", ScopeKey: hostScopeKey(hostRefID), ValueKey: serviceKey}}
		refs, err = findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, "service", lookups)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		var id int64
		err := env.tx.QueryRow(`SELECT ref_id FROM intranet_services WHERE owner_scope_id=$1 AND host_ref_id=$2 AND service_key=$3 AND status <> 'deleted'`,
			env.ownerScopeID, hostRefID, serviceKey).Scan(&id)
		if err == nil {
			refs = append(refs, id)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return assetplane.IngestItemResult{}, err
		}
		refs = uniqueInt64s(refs)
	}
	if len(refs) > 1 {
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:service", map[string]any{"identifiers": item.Identifiers, "fields": item.Fields}, item.Evidence, "multiple_service_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: "service", Status: assetplane.StatusConflict, CandidateID: cid, Warnings: []string{"conflict:multiple_service_matches"}}, nil
	}
	var refID int64
	existing := map[string]any(nil)
	if len(refs) == 1 {
		refID = refs[0]
		existing, err = loadObjectRowTx(env.tx, "intranet_services", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	refKey := fmt.Sprintf("intranet:service:host%d:%s", hostRefID, serviceKey)
	if existing != nil && asStringValue(existing["service_key"]) != "" {
		serviceKey = asStringValue(existing["service_key"])
	}
	if refID == 0 {
		refID, _, err = svc.upsertPlaneRefTx(env, "service", refKey, firstNonEmpty(itemIDString(item, "service_name"), fmt.Sprintf("%s/%d", transport, port)), prep.observedAt, env.p.seenAt, assetplane.StrengthCorroborated)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		existing, err = loadObjectRowTx(env.tx, "intranet_services", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	subType := firstNonEmpty(asStringValue(item.Fields["sub_type"]), classifyIngestService(itemIDString(item, "service_name"), asStringValue(item.Fields["product"]), port))
	result, err := svc.finalizeIntranetObjectTx(env, prep, "service", "intranet_services", refID, existing, assetplane.StrengthCorroborated,
		func(merged map[string]any, createdRow bool, seenAt time.Time) error {
			serviceName := firstNonEmpty(asStringValue(merged["service_name"]), itemIDString(item, "service_name"))
			product := asStringValue(merged["product"])
			version := asStringValue(merged["version"])
			banner := asStringValue(merged["banner"])
			protocol := asStringValue(merged["protocol"])
			authMethod := asStringValue(merged["auth_method"])
			subTypeVal := firstNonEmpty(asStringValue(merged["sub_type"]), subType)
			extra := mergeExtraMaps(merged["extra"], nil)
			if cpe, ok := item.Fields["cpe"]; ok {
				extra["cpe"] = cpe
			}
			extraRaw, _ := json.Marshal(extra)
			missing := []string{}
			if serviceName == "" {
				missing = append(missing, "service_name")
			}
			display := firstNonEmpty(serviceName, fmt.Sprintf("%s/%d", transport, port))
			_ = svc.touchScopedRefTx(env.tx, refID, display, seenAt)
			if createdRow {
				_, err := env.tx.Exec(`
INSERT INTO intranet_services(ref_id, owner_scope_id, host_ref_id, service_key, sub_type, transport, port,
                              protocol, service_name, product, version, banner, auth_method, status,
                              missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'active',$14::text[],$15::jsonb,$16,$17)`,
					refID, env.ownerScopeID, hostRefID, serviceKey, subTypeVal, transport, port,
					protocol, serviceName, product, version, banner, authMethod,
					marshalStringArray(missing), string(extraRaw), prep.observedAt, seenAt)
				return err
			}
			_, err := env.tx.Exec(`
UPDATE intranet_services SET
    protocol = CASE WHEN $2 <> '' THEN $2 ELSE protocol END,
    service_name = CASE WHEN $3 <> '' THEN $3 ELSE service_name END,
    product = CASE WHEN $4 <> '' THEN $4 ELSE product END,
    version = CASE WHEN $5 <> '' THEN $5 ELSE version END,
    banner = CASE WHEN $6 <> '' THEN $6 ELSE banner END,
    auth_method = CASE WHEN $7 <> '' THEN $7 ELSE auth_method END,
    sub_type = $8, status = 'active', missing_fields = $9::text[], extra = $10::jsonb,
    last_seen = GREATEST(last_seen, $11), updated_at = now()
WHERE ref_id = $1`, refID, protocol, serviceName, product, version, banner, authMethod, subTypeVal,
				marshalStringArray(missing), string(extraRaw), seenAt)
			return err
		})
	if err != nil {
		return result, err
	}
	if _, err := env.tx.Exec(`UPDATE intranet_services SET host_ref_id=$2 WHERE ref_id=$1 AND host_ref_id IS NULL`, refID, hostRefID); err != nil {
		return result, err
	}
	if err := env.p.relate(hostRefID, refID, "exposes_service", "directed", prep.confidence, "observed", map[string]any{"port": port, "transport": transport}); err != nil {
		return result, err
	}
	return result, nil
}

func normaliseIngestTransport(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tcp", "http", "":
		return "tcp"
	case "udp":
		return "udp"
	default:
		return "other"
	}
}

func classifyIngestService(serviceName, product string, port int) string {
	key := strings.ToLower(serviceName + " " + product)
	switch {
	case strings.Contains(key, "http"), port == 80, port == 443, port == 8080, port == 8443:
		return "web_service"
	case strings.Contains(key, "ssh"), port == 22:
		return "remote_access"
	case strings.Contains(key, "smb"), strings.Contains(key, "rdp"), port == 445, port == 3389:
		return "remote_access"
	case strings.Contains(key, "ldap"), port == 389, port == 636:
		return "directory_service"
	case strings.Contains(key, "dns"), port == 53:
		return "network_service"
	default:
		return "network_service"
	}
}

// ---- app -----------------------------------------------------------------

func normalizeAppKey(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "intranet:app:") {
		return raw
	}
	return "intranet:app:" + raw
}

func (svc *AssetIngestService) applyIntranetAppTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	hostRefID := itemRefID(item, "host_ref_id")
	serviceRefID := itemRefID(item, "service_ref_id")
	if hostRefID > 0 {
		if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "host", hostRefID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	if serviceRefID > 0 {
		if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "service", serviceRefID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	targetID, err := validateItemTargetTx(env, prep)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	rawURL := firstNonEmpty(itemIDString(item, "url"), asStringValue(item.Fields["url"]))
	cleanURL, origin := "", ""
	if rawURL != "" {
		cleanURL, origin, err = assetplane.NormalizeURL(rawURL)
		if err != nil {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("invalid_url", "app url is invalid")
		}
	}
	appKey := normalizeAppKey(itemIDString(item, "app_key"))
	if appKey == "" && origin != "" {
		appKey = normalizeAppKey(origin)
	}
	if appKey == "" && hostRefID > 0 {
		if name := firstNonEmpty(itemIDString(item, "name"), asStringValue(item.Fields["name"])); name != "" {
			appKey = normalizeAppKey(fmt.Sprintf("host:%d:%s", hostRefID, strings.ToLower(name)))
		}
	}
	var refs []int64
	if targetID > 0 {
		refs = []int64{targetID}
	} else {
		lookups := []identifierBinding{}
		if appKey != "" {
			lookups = append(lookups, identifierBinding{Namespace: "app_key", ValueKey: strings.ToLower(appKey)})
		}
		if cleanURL != "" {
			lookups = append(lookups, identifierBinding{Namespace: "url", ValueKey: strings.ToLower(cleanURL)})
		}
		refs, err = findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, "app", lookups)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if appKey != "" {
			var id int64
			err := env.tx.QueryRow(`SELECT ref_id FROM intranet_apps WHERE owner_scope_id=$1 AND app_key=$2 AND status <> 'deleted'`, env.ownerScopeID, appKey).Scan(&id)
			if err == nil {
				refs = append(refs, id)
			} else if !errors.Is(err, sql.ErrNoRows) {
				return assetplane.IngestItemResult{}, err
			}
		}
		refs = uniqueInt64s(refs)
	}
	if len(refs) > 1 {
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:app", map[string]any{"identifiers": item.Identifiers, "fields": item.Fields}, item.Evidence, "multiple_app_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: "app", Status: assetplane.StatusConflict, CandidateID: cid, Warnings: []string{"conflict:multiple_app_matches"}}, nil
	}
	var refID int64
	existing := map[string]any(nil)
	if len(refs) == 1 {
		refID = refs[0]
		existing, err = loadObjectRowTx(env.tx, "intranet_apps", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	if existing != nil && asStringValue(existing["app_key"]) != "" {
		appKey = asStringValue(existing["app_key"])
	}
	if appKey == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_app_identity", "app requires app_key, url or host reference")
	}
	if refID == 0 {
		refID, _, err = svc.upsertPlaneRefTx(env, "app", appKey, firstNonEmpty(itemIDString(item, "name"), asStringValue(item.Fields["name"]), cleanURL, origin), prep.observedAt, env.p.seenAt, assetplane.StrengthCorroborated)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		existing, err = loadObjectRowTx(env.tx, "intranet_apps", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	result, err := svc.finalizeIntranetObjectTx(env, prep, "app", "intranet_apps", refID, existing, assetplane.StrengthCorroborated,
		func(merged map[string]any, createdRow bool, seenAt time.Time) error {
			name := firstNonEmpty(asStringValue(merged["name"]), itemIDString(item, "name"), asStringValue(item.Fields["name"]), cleanURL, origin)
			urlVal := firstNonEmpty(cleanURL, asStringValue(merged["url"]))
			subType := firstNonEmpty(asStringValue(merged["sub_type"]), "internal_web")
			tech := asStringSliceValue(merged["tech_stack"])
			if tech == nil {
				tech = []string{}
			}
			authMethod := asStringValue(merged["auth_method"])
			extra := mergeExtraMaps(merged["extra"], nil)
			for _, key := range []string{"description", "category", "favicon_hash", "banner"} {
				if v, ok := item.Fields[key]; ok {
					extra[key] = v
				}
			}
			extraRaw, _ := json.Marshal(extra)
			missing := []string{}
			if subType == "internal_web" && authMethod == "" {
				missing = append(missing, "auth_method")
			}
			_ = svc.touchScopedRefTx(env.tx, refID, firstNonEmpty(name, urlVal), seenAt)
			var hostArg, serviceArg any
			if hostRefID > 0 {
				hostArg = hostRefID
			} else if v := intFromAny(merged["host_ref_id"]); v > 0 {
				hostRefID = v
				hostArg = v
			}
			if serviceRefID > 0 {
				serviceArg = serviceRefID
			} else if v := intFromAny(merged["service_ref_id"]); v > 0 {
				serviceRefID = v
				serviceArg = v
			}
			if createdRow {
				_, err := env.tx.Exec(`
INSERT INTO intranet_apps(ref_id, owner_scope_id, app_key, name, url, host_ref_id, service_ref_id,
                          sub_type, tech_stack, auth_method, status, missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::text[],$10,'active',$11::text[],$12::jsonb,$13,$14)`,
					refID, env.ownerScopeID, appKey, name, urlVal, hostArg, serviceArg,
					subType, marshalStringArray(tech), authMethod, marshalStringArray(missing), string(extraRaw), prep.observedAt, seenAt)
				return err
			}
			_, err := env.tx.Exec(`
UPDATE intranet_apps SET
    name = CASE WHEN $2 <> '' THEN $2 ELSE name END,
    url = CASE WHEN $3 <> '' THEN $3 ELSE url END,
    host_ref_id = COALESCE($4, host_ref_id),
    service_ref_id = COALESCE($5, service_ref_id),
    sub_type = CASE WHEN $6 <> '' THEN $6 ELSE sub_type END,
    tech_stack = $7::text[],
    auth_method = CASE WHEN $8 <> '' THEN $8 ELSE auth_method END,
    status = 'active', missing_fields = $9::text[], extra = $10::jsonb,
    last_seen = GREATEST(last_seen, $11), updated_at = now()
WHERE ref_id = $1`, refID, name, urlVal, hostArg, serviceArg, subType, marshalStringArray(tech),
				authMethod, marshalStringArray(missing), string(extraRaw), seenAt)
			return err
		})
	if err != nil {
		return result, err
	}
	if hostRefID > 0 {
		if err := env.p.relate(hostRefID, refID, "hosts_app", "directed", prep.confidence, "observed", map[string]any{"url": urlDefault(origin, cleanURL)}); err != nil {
			return result, err
		}
	}
	if serviceRefID > 0 {
		if err := env.p.relate(serviceRefID, refID, "serves_app", "directed", prep.confidence, "observed", map[string]any{"url": urlDefault(origin, cleanURL)}); err != nil {
			return result, err
		}
	}
	return result, nil
}

func urlDefault(origin, clean string) string {
	if origin != "" {
		return origin
	}
	return clean
}

// ---- endpoint ------------------------------------------------------------

func (svc *AssetIngestService) applyIntranetEndpointTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	appRefID := itemRefID(item, "app_ref_id")
	if appRefID == 0 {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("app_ref_required", "endpoint requires app_ref_id")
	}
	if err := validateScopedRefTx(env.tx, env.ownerScopeID, env.plane, "app", appRefID); err != nil {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("app_ref_required", "endpoint app was not found")
	}
	method := strings.ToUpper(firstNonEmpty(itemIDString(item, "method"), asStringValue(item.Fields["method"])))
	rawURL := firstNonEmpty(itemIDString(item, "url"), asStringValue(item.Fields["url"]))
	pathVal := firstNonEmpty(itemIDString(item, "path"), asStringValue(item.Fields["path"]))
	cleanURL, parsedURL := "", (*url.URL)(nil)
	origin := ""
	if rawURL != "" {
		var err error
		cleanURL, origin, err = assetplane.NormalizeURL(rawURL)
		if err != nil {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("invalid_url", "endpoint url is invalid")
		}
		parsedURL, _ = url.Parse(cleanURL)
	}
	if cleanURL == "" && pathVal != "" {
		appRow, err := loadObjectRowTx(env.tx, "intranet_apps", appRefID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		base := asStringValue(appRow["url"])
		if base != "" {
			if u, err := url.Parse(base); err == nil {
				origin = u.Scheme + "://" + u.Host
				if !strings.HasPrefix(pathVal, "/") {
					pathVal = "/" + pathVal
				}
				cleanURL = origin + pathVal
			}
		}
	}
	if pathVal == "" && parsedURL != nil {
		pathVal = parsedURL.Path
		if pathVal == "" {
			pathVal = "/"
		}
	}
	if cleanURL == "" || method == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_endpoint_identity", "endpoint requires url/path and method")
	}
	endpointKey := itemIDString(item, "endpoint_key")
	if endpointKey == "" {
		endpointKey = method + ":" + strings.ToLower(cleanURL)
	}
	targetID, err := validateItemTargetTx(env, prep)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	var refs []int64
	if targetID > 0 {
		refs = []int64{targetID}
	} else {
		refs, err = findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, "endpoint",
			[]identifierBinding{{Namespace: "endpoint_key", ScopeKey: appScopeKey(appRefID), ValueKey: strings.ToLower(endpointKey)}})
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		var id int64
		err := env.tx.QueryRow(`SELECT ref_id FROM intranet_endpoints WHERE owner_scope_id=$1 AND app_ref_id=$2 AND endpoint_key=$3 AND status <> 'deleted'`,
			env.ownerScopeID, appRefID, endpointKey).Scan(&id)
		if err == nil {
			refs = append(refs, id)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return assetplane.IngestItemResult{}, err
		}
		refs = uniqueInt64s(refs)
	}
	if len(refs) > 1 {
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:endpoint", map[string]any{"identifiers": item.Identifiers, "fields": item.Fields}, item.Evidence, "multiple_endpoint_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: "endpoint", Status: assetplane.StatusConflict, CandidateID: cid, Warnings: []string{"conflict:multiple_endpoint_matches"}}, nil
	}
	var refID int64
	existing := map[string]any(nil)
	if len(refs) == 1 {
		refID = refs[0]
		existing, err = loadObjectRowTx(env.tx, "intranet_endpoints", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	if existing != nil && asStringValue(existing["endpoint_key"]) != "" {
		endpointKey = asStringValue(existing["endpoint_key"])
	}
	refKey := fmt.Sprintf("intranet:endpoint:app%d:%s", appRefID, endpointKey)
	if refID == 0 {
		refID, _, err = svc.upsertPlaneRefTx(env, "endpoint", refKey, strings.TrimSpace(method+" "+pathVal), prep.observedAt, env.p.seenAt, assetplane.StrengthCorroborated)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		existing, err = loadObjectRowTx(env.tx, "intranet_endpoints", refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	result, err := svc.finalizeIntranetObjectTx(env, prep, "endpoint", "intranet_endpoints", refID, existing, assetplane.StrengthCorroborated,
		func(merged map[string]any, createdRow bool, seenAt time.Time) error {
			urlVal := firstNonEmpty(cleanURL, asStringValue(merged["url"]))
			pathFinal := firstNonEmpty(pathVal, asStringValue(merged["path"]))
			methodFinal := firstNonEmpty(method, asStringValue(merged["method"]))
			authMethod := asStringValue(merged["auth_method"])
			extra := mergeExtraMaps(merged["extra"], nil)
			for _, key := range []string{"params", "status_code", "content_type"} {
				if v, ok := item.Fields[key]; ok {
					extra[key] = v
				}
			}
			extraRaw, _ := json.Marshal(extra)
			missing := []string{}
			if authMethod == "" {
				missing = append(missing, "auth_method")
			}
			_ = svc.touchScopedRefTx(env.tx, refID, strings.TrimSpace(methodFinal+" "+pathFinal), seenAt)
			if createdRow {
				_, err := env.tx.Exec(`
INSERT INTO intranet_endpoints(ref_id, owner_scope_id, app_ref_id, endpoint_key, url, path, method,
                               auth_method, status, missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'active',$9::text[],$10::jsonb,$11,$12)`,
					refID, env.ownerScopeID, appRefID, endpointKey, urlVal, pathFinal, methodFinal,
					authMethod, marshalStringArray(missing), string(extraRaw), prep.observedAt, seenAt)
				return err
			}
			_, err := env.tx.Exec(`
UPDATE intranet_endpoints SET
    url = CASE WHEN $2 <> '' THEN $2 ELSE url END,
    path = CASE WHEN $3 <> '' THEN $3 ELSE path END,
    method = CASE WHEN $4 <> '' THEN $4 ELSE method END,
    auth_method = CASE WHEN $5 <> '' THEN $5 ELSE auth_method END,
    status = 'active', missing_fields = $6::text[], extra = $7::jsonb,
    last_seen = GREATEST(last_seen, $8), updated_at = now()
WHERE ref_id = $1`, refID, urlVal, pathFinal, methodFinal, authMethod,
				marshalStringArray(missing), string(extraRaw), seenAt)
			return err
		})
	if err != nil {
		return result, err
	}
	if err := env.p.relate(appRefID, refID, "contains_endpoint", "directed", prep.confidence, "observed", map[string]any{"method": method}); err != nil {
		return result, err
	}
	return result, nil
}
