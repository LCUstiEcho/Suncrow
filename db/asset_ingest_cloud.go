package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func cloudClaimsForItem(prep preparedIngestItem) map[string]any {
	claims := map[string]any{}
	for k, v := range prep.item.Fields {
		claims[k] = v
	}
	for _, key := range []string{"tenant_id", "object_id", "app_id", "device_id", "service_principal_id", "registration_object_id"} {
		if v, ok := prep.item.Identifiers[key]; ok {
			claims[key] = v
		}
	}
	return claims
}

func cloudScopeForClaims(plane, kind string, merged map[string]any) []identifierBinding {
	var out []identifierBinding
	add := func(ns, scope, value, strength string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		out = append(out, identifierBinding{Namespace: ns, ScopeKey: scope, ValueKey: value, Strength: strength})
	}
	switch kind {
	case "aad_tenant":
		add("tenant_id", "", strings.ToLower(asStringValue(merged["tenant_id"])), assetplane.StrengthStable)
	case "identity_principal":
		scope := tenantScopeKey(intFromAny(merged["cloud_tenant_ref_id"]))
		add("object_id", scope, strings.ToLower(asStringValue(merged["object_id"])), assetplane.StrengthStable)
	case "app_sp":
		scope := tenantScopeKey(intFromAny(merged["cloud_tenant_ref_id"]))
		add("app_id", scope, strings.ToLower(asStringValue(merged["app_id"])), assetplane.StrengthStable)
		add("service_principal_id", scope, strings.ToLower(asStringValue(merged["service_principal_id"])), assetplane.StrengthStable)
		add("registration_object_id", scope, strings.ToLower(asStringValue(merged["registration_object_id"])), assetplane.StrengthStable)
	case "device":
		scope := tenantScopeKey(intFromAny(merged["cloud_tenant_ref_id"]))
		add("device_id", scope, strings.ToLower(asStringValue(merged["device_id"])), assetplane.StrengthStable)
	}
	return out
}

func mergeCloudUnionField(merged map[string]any, received map[string]any, field string, incoming any) {
	policy := assetplane.FieldPolicy(assetplane.PlaneCloud, "", field)
	if policy == assetplane.PolicySetUnion || policy == assetplane.PolicySnapshotSet {
		merged[field] = sortedUniqueClaimValues(claimSetValues(incoming))
		return
	}
	merged[field] = incoming
}

func (svc *AssetIngestService) cloudTenantRefTx(tx *sql.Tx, ownerScopeID int64, tenantID string) (int64, error) {
	tenantID = strings.ToLower(strings.TrimSpace(tenantID))
	if tenantID == "" {
		return 0, nil
	}
	var refID int64
	err := tx.QueryRow(`
SELECT ref_id FROM cloud_tenants
WHERE owner_scope_id=$1 AND lower(tenant_id)=lower($2) AND sync_status <> 'deleted'`, ownerScopeID, tenantID).Scan(&refID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return refID, err
}

func (svc *AssetIngestService) precheckCloudStableTx(
	env *ingestTxEnv, prep preparedIngestItem, kind string, provisional map[string]any, refID int64,
) (assetplane.IngestItemResult, bool, error) {
	bindings := cloudScopeForClaims(env.plane, kind, provisional)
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

func (svc *AssetIngestService) deleteCloudItemTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	kind := item.Kind
	table := ingestPlaneTables[assetplane.PlaneCloud][kind]
	if table == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("unsupported_kind", "kind is not supported")
	}
	var targetID int64
	var err error
	if prep.item.TargetRefID > 0 {
		// A repeated delete of an already-deleted target must report
		// already_deleted instead of invalid_reference.
		if err := validateScopedRefRowTx(env.tx, env.ownerScopeID, env.plane, kind, prep.item.TargetRefID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
		targetID = prep.item.TargetRefID
	}
	tenantID := strings.ToLower(firstNonEmpty(itemIDString(item, "tenant_id"), asStringValue(item.Fields["tenant_id"])))
	var tenantRefID int64
	if kind != "aad_tenant" && targetID == 0 {
		if tenantID == "" {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_tenant", "tenant_id is required")
		}
		tenantRefID, err = svc.cloudTenantRefTx(env.tx, env.ownerScopeID, tenantID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if tenantRefID == 0 {
			return assetplane.IngestItemResult{
				Kind: kind, Status: assetplane.StatusUnchanged,
				Warnings: []string{"delete_target_not_found"},
			}, nil
		}
	} else if kind != "aad_tenant" && tenantID != "" {
		if targetID > 0 {
			var matches bool
			if err := env.tx.QueryRow(`
SELECT EXISTS(
    SELECT 1 FROM `+table+` t
    JOIN cloud_tenants ct ON ct.ref_id = t.cloud_tenant_ref_id
    WHERE t.ref_id=$1 AND t.owner_scope_id=$2 AND lower(ct.tenant_id)=lower($3)
)`, targetID, env.ownerScopeID, tenantID).Scan(&matches); err != nil {
				return assetplane.IngestItemResult{}, err
			}
			if !matches {
				return assetplane.IngestItemResult{}, assetplane.IngestErrorf("tenant_scope_mismatch", "asset does not belong to the requested tenant")
			}
		} else {
			tenantRefID, err = svc.cloudTenantRefTx(env.tx, env.ownerScopeID, tenantID)
			if err != nil {
				return assetplane.IngestItemResult{}, err
			}
		}
	}

	var refs []int64
	if targetID > 0 {
		refs = []int64{targetID}
	} else {
		scope := tenantScopeKey(tenantRefID)
		lookups := []identifierBinding{}
		add := func(namespace, value string) {
			value = strings.TrimSpace(value)
			if value == "" {
				return
			}
			lookups = append(lookups, identifierBinding{
				Namespace: namespace, ScopeKey: scope, ValueKey: strings.ToLower(value),
				Strength: assetplane.StrengthStable,
			})
		}
		switch kind {
		case "aad_tenant":
			add("tenant_id", tenantID)
		case "identity_principal":
			add("object_id", itemIDString(item, "object_id"))
		case "app_sp":
			add("app_id", itemIDString(item, "app_id"))
			add("service_principal_id", itemIDString(item, "service_principal_id"))
			add("registration_object_id", itemIDString(item, "registration_object_id"))
		case "device":
			add("device_id", itemIDString(item, "device_id"))
		}
		refs, err = findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, kind, lookups)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		legacyCollect := func(query string, args ...any) error {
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
		switch kind {
		case "aad_tenant":
			if err := legacyCollect(`
SELECT ref_id FROM cloud_tenants
WHERE owner_scope_id=$1 AND lower(tenant_id)=lower($2) AND sync_status <> 'deleted'`,
				env.ownerScopeID, tenantID); err != nil {
				return assetplane.IngestItemResult{}, err
			}
		case "identity_principal":
			if err := legacyCollect(`
SELECT ref_id FROM cloud_identities
WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND lower(object_id)=lower($3) AND status <> 'deleted'`,
				env.ownerScopeID, tenantRefID, itemIDString(item, "object_id")); err != nil {
				return assetplane.IngestItemResult{}, err
			}
		case "app_sp":
			appID := itemIDString(item, "app_id")
			spID := itemIDString(item, "service_principal_id")
			regID := itemIDString(item, "registration_object_id")
			if err := legacyCollect(`
SELECT DISTINCT ref_id FROM cloud_applications
WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND status <> 'deleted' AND (
    ($3 <> '' AND lower(app_id)=lower($3)) OR
    ($4 <> '' AND lower(COALESCE(service_principal_id,''))=lower($4)) OR
    ($5 <> '' AND lower(COALESCE(registration_object_id,''))=lower($5))
)`, env.ownerScopeID, tenantRefID, appID, spID, regID); err != nil {
				return assetplane.IngestItemResult{}, err
			}
		case "device":
			if err := legacyCollect(`
SELECT ref_id FROM cloud_devices
WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND lower(device_id)=lower($3) AND status <> 'deleted'`,
				env.ownerScopeID, tenantRefID, itemIDString(item, "device_id")); err != nil {
				return assetplane.IngestItemResult{}, err
			}
		}
		refs = uniqueInt64s(refs)
	}
	if len(refs) == 0 {
		return assetplane.IngestItemResult{
			Kind: kind, Status: assetplane.StatusUnchanged,
			Warnings: []string{"delete_target_not_found"},
		}, nil
	}
	if len(refs) > 1 {
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:delete:"+kind,
			map[string]any{"identifiers": item.Identifiers, "matched_ref_ids": refs},
			item.Evidence, "multiple_delete_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{
			Kind: kind, Status: assetplane.StatusConflict, CandidateID: cid,
			Warnings: []string{"conflict:multiple_delete_matches"},
		}, nil
	}
	refID := refs[0]
	if err := validateScopedRefRowTx(env.tx, env.ownerScopeID, env.plane, kind, refID); err != nil {
		return assetplane.IngestItemResult{}, err
	}

	var rowTenantRef int64
	var currentStatus string
	if kind == "aad_tenant" {
		if err := env.tx.QueryRow(`SELECT sync_status FROM cloud_tenants WHERE ref_id=$1 AND owner_scope_id=$2`,
			refID, env.ownerScopeID).Scan(&currentStatus); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return assetplane.IngestItemResult{Kind: kind, Status: assetplane.StatusUnchanged, Warnings: []string{"delete_target_not_found"}}, nil
			}
			return assetplane.IngestItemResult{}, err
		}
	} else {
		if err := env.tx.QueryRow(`SELECT cloud_tenant_ref_id, status FROM `+table+` WHERE ref_id=$1 AND owner_scope_id=$2`,
			refID, env.ownerScopeID).Scan(&rowTenantRef, &currentStatus); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return assetplane.IngestItemResult{Kind: kind, Status: assetplane.StatusUnchanged, Warnings: []string{"delete_target_not_found"}}, nil
			}
			return assetplane.IngestItemResult{}, err
		}
		if tenantRefID > 0 && rowTenantRef != tenantRefID {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("tenant_scope_mismatch", "asset does not belong to the requested tenant")
		}
	}
	if currentStatus == "deleted" {
		return assetplane.IngestItemResult{
			Kind: kind, Status: assetplane.StatusDeleted, RefID: refID,
			Warnings: []string{"already_deleted"},
		}, nil
	}

	retireRefs := []int64{refID}
	if kind == "aad_tenant" {
		for _, childTable := range []string{"cloud_identities", "cloud_applications", "cloud_devices"} {
			rows, err := env.tx.Query(`SELECT ref_id FROM `+childTable+` WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND status <> 'deleted'`,
				env.ownerScopeID, refID)
			if err != nil {
				return assetplane.IngestItemResult{}, err
			}
			for rows.Next() {
				var childRef int64
				if err := rows.Scan(&childRef); err != nil {
					rows.Close()
					return assetplane.IngestItemResult{}, err
				}
				retireRefs = append(retireRefs, childRef)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return assetplane.IngestItemResult{}, err
			}
			rows.Close()
			if _, err := env.tx.Exec(`UPDATE `+childTable+` SET status='deleted', updated_at=now()
WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND status <> 'deleted'`,
				env.ownerScopeID, refID); err != nil {
				return assetplane.IngestItemResult{}, err
			}
		}
		if _, err := env.tx.Exec(`UPDATE cloud_tenants SET sync_status='deleted', updated_at=now() WHERE ref_id=$1 AND owner_scope_id=$2`,
			refID, env.ownerScopeID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	} else {
		if _, err := env.tx.Exec(`UPDATE `+table+` SET status='deleted', updated_at=now() WHERE ref_id=$1 AND owner_scope_id=$2`,
			refID, env.ownerScopeID); err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	retireRefs = uniqueInt64s(retireRefs)
	if _, err := env.tx.Exec(`UPDATE asset_identifiers SET status='retired', updated_at=now()
WHERE asset_ref_id = ANY($1::bigint[]) AND status='active'`, marshalInt64Array(retireRefs)); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if err := svc.touchScopedRefTx(env.tx, refID, "", env.p.seenAt); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if _, err := svc.observeWithChangeTx(env, refID, prep.confidence, item.Evidence); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if _, err := svc.linkTaskRefTx(env, refID, "related"); err != nil {
		return assetplane.IngestItemResult{}, err
	}
	return assetplane.IngestItemResult{Kind: kind, Status: assetplane.StatusDeleted, RefID: refID}, nil
}

func (svc *AssetIngestService) applyCloudItemTx(env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	item := &prep.item
	if item.Action == "delete" {
		return svc.deleteCloudItemTx(env, prep)
	}
	targetID, err := validateItemTargetTx(env, prep)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	kind := item.Kind
	table := ingestPlaneTables[assetplane.PlaneCloud][kind]
	if table == "" {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("unsupported_kind", "kind is not supported")
	}
	tenantID := strings.ToLower(firstNonEmpty(itemIDString(item, "tenant_id"), asStringValue(item.Fields["tenant_id"])))
	var tenantRefID int64
	if kind != "aad_tenant" && targetID > 0 {
		var targetTenantRef int64
		err := env.tx.QueryRow(`SELECT cloud_tenant_ref_id FROM `+table+` WHERE ref_id=$1 AND owner_scope_id=$2`,
			targetID, env.ownerScopeID).Scan(&targetTenantRef)
		if errors.Is(err, sql.ErrNoRows) {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("invalid_reference", "cloud asset record is missing")
		}
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if tenantID != "" {
			resolvedTenant, terr := svc.cloudTenantRefTx(env.tx, env.ownerScopeID, tenantID)
			if terr != nil {
				return assetplane.IngestItemResult{}, terr
			}
			if resolvedTenant != targetTenantRef {
				return assetplane.IngestItemResult{}, assetplane.IngestErrorf("tenant_scope_mismatch", "asset does not belong to the requested tenant")
			}
		}
		tenantRefID = targetTenantRef
	} else if kind != "aad_tenant" {
		if tenantID == "" {
			return assetplane.IngestItemResult{}, assetplane.IngestErrorf("missing_tenant", "tenant_id is required")
		}
		tenantRefID, err = svc.cloudTenantRefTx(env.tx, env.ownerScopeID, tenantID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if tenantRefID == 0 {
			cid, err := svc.upsertCandidateTx(env, prep, "candidate:tenant_not_found",
				map[string]any{"identifiers": item.Identifiers, "fields": item.Fields},
				item.Evidence, "tenant_not_found")
			if err != nil {
				return assetplane.IngestItemResult{}, err
			}
			return assetplane.IngestItemResult{Kind: kind, Status: assetplane.StatusCandidate, CandidateID: cid, Warnings: []string{"tenant_not_found"}}, nil
		}
	}

	var lookups []identifierBinding
	addLookup := func(ns, scope, value string) {
		if strings.TrimSpace(value) != "" {
			lookups = append(lookups, identifierBinding{Namespace: ns, ScopeKey: scope, ValueKey: strings.ToLower(strings.TrimSpace(value)), Strength: assetplane.StrengthStable})
		}
	}
	switch kind {
	case "aad_tenant":
		addLookup("tenant_id", "", tenantID)
	case "identity_principal":
		addLookup("object_id", tenantScopeKey(tenantRefID), itemIDString(item, "object_id"))
	case "app_sp":
		addLookup("app_id", tenantScopeKey(tenantRefID), itemIDString(item, "app_id"))
		addLookup("service_principal_id", tenantScopeKey(tenantRefID), itemIDString(item, "service_principal_id"))
		addLookup("registration_object_id", tenantScopeKey(tenantRefID), itemIDString(item, "registration_object_id"))
	case "device":
		addLookup("device_id", tenantScopeKey(tenantRefID), itemIDString(item, "device_id"))
	}
	var refs []int64
	lookedUp, err := findIdentifierRefsTx(env.tx, env.ownerScopeID, env.plane, kind, lookups)
	if err != nil {
		return assetplane.IngestItemResult{}, err
	}
	if targetID > 0 {
		refs = []int64{targetID}
		for _, looked := range lookedUp {
			if looked != targetID {
				cid, cerr := svc.upsertCandidateTx(env, prep, "conflict:target_mismatch",
					map[string]any{"identifiers": item.Identifiers, "fields": item.Fields,
						"matched_ref_ids": lookedUp, "target_ref_id": targetID},
					item.Evidence, "target_identifier_mismatch")
				if cerr != nil {
					return assetplane.IngestItemResult{}, cerr
				}
				return assetplane.IngestItemResult{
					Kind: kind, Status: assetplane.StatusConflict, CandidateID: cid,
					Warnings: []string{"conflict:target_identifier_mismatch"},
				}, nil
			}
		}
	} else {
		refs = lookedUp
		// Fallback for connector-written rows created before 0130.
		switch kind {
		case "aad_tenant":
			var id int64
			if e := env.tx.QueryRow(`SELECT ref_id FROM cloud_tenants WHERE owner_scope_id=$1 AND lower(tenant_id)=lower($2) AND sync_status <> 'deleted'`, env.ownerScopeID, tenantID).Scan(&id); e == nil {
				refs = append(refs, id)
			} else if !errors.Is(e, sql.ErrNoRows) {
				return assetplane.IngestItemResult{}, e
			}
		case "identity_principal":
			var id int64
			if e := env.tx.QueryRow(`SELECT ref_id FROM cloud_identities WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND lower(object_id)=lower($3) AND status <> 'deleted'`,
				env.ownerScopeID, tenantRefID, itemIDString(item, "object_id")).Scan(&id); e == nil {
				refs = append(refs, id)
			} else if !errors.Is(e, sql.ErrNoRows) {
				return assetplane.IngestItemResult{}, e
			}
		case "app_sp":
			appID := itemIDString(item, "app_id")
			spID := itemIDString(item, "service_principal_id")
			regID := itemIDString(item, "registration_object_id")
			rows, e := env.tx.Query(`
SELECT DISTINCT ref_id FROM cloud_applications
WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND status <> 'deleted' AND (
    ($3 <> '' AND lower(app_id)=lower($3)) OR
    ($4 <> '' AND lower(COALESCE(service_principal_id,''))=lower($4)) OR
    ($5 <> '' AND lower(COALESCE(registration_object_id,''))=lower($5))
)`, env.ownerScopeID, tenantRefID, appID, spID, regID)
			if e != nil {
				return assetplane.IngestItemResult{}, e
			}
			for rows.Next() {
				var id int64
				if e := rows.Scan(&id); e != nil {
					rows.Close()
					return assetplane.IngestItemResult{}, e
				}
				refs = append(refs, id)
			}
			if e := rows.Err(); e != nil {
				rows.Close()
				return assetplane.IngestItemResult{}, e
			}
			rows.Close()
		case "device":
			var id int64
			if e := env.tx.QueryRow(`SELECT ref_id FROM cloud_devices WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND lower(device_id)=lower($3) AND status <> 'deleted'`,
				env.ownerScopeID, tenantRefID, itemIDString(item, "device_id")).Scan(&id); e == nil {
				refs = append(refs, id)
			} else if !errors.Is(e, sql.ErrNoRows) {
				return assetplane.IngestItemResult{}, e
			}
		}
		refs = uniqueInt64s(refs)
	}
	if len(refs) > 1 {
		cid, err := svc.upsertCandidateTx(env, prep, "conflict:"+kind,
			map[string]any{"identifiers": item.Identifiers, "fields": item.Fields, "matched_ref_ids": refs},
			item.Evidence, "multiple_cloud_matches")
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		return assetplane.IngestItemResult{Kind: kind, Status: assetplane.StatusConflict, CandidateID: cid, Warnings: []string{"conflict:multiple_cloud_matches"}}, nil
	}
	var refID int64
	var existing map[string]any
	if len(refs) == 1 {
		refID = refs[0]
		existing, err = loadObjectRowTx(env.tx, table, refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	var refKey string
	var display string
	switch kind {
	case "aad_tenant":
		refKey = "cloud:tenant:" + tenantID
		display = firstNonEmpty(itemIDString(item, "display_name"), asStringValue(item.Fields["display_name"]), tenantID)
	case "identity_principal":
		refKey = "cloud:identity:" + tenantScopeKey(tenantRefID) + ":" + strings.ToLower(itemIDString(item, "object_id"))
		display = firstNonEmpty(itemIDString(item, "display_name"), asStringValue(item.Fields["display_name"]), itemIDString(item, "upn"), asStringValue(item.Fields["upn"]), itemIDString(item, "object_id"))
	case "app_sp":
		refKey = "cloud:app:" + tenantScopeKey(tenantRefID) + ":" + strings.ToLower(itemIDString(item, "app_id"))
		display = firstNonEmpty(itemIDString(item, "display_name"), asStringValue(item.Fields["display_name"]), itemIDString(item, "app_id"))
	case "device":
		refKey = "cloud:device:" + tenantScopeKey(tenantRefID) + ":" + strings.ToLower(itemIDString(item, "device_id"))
		display = firstNonEmpty(itemIDString(item, "display_name"), asStringValue(item.Fields["display_name"]), itemIDString(item, "hostname"), itemIDString(item, "device_id"))
	}
	if refID == 0 {
		provisional := map[string]any{"cloud_tenant_ref_id": tenantRefID}
		for k, v := range cloudClaimsForItem(prep) {
			provisional[k] = normalizeClaimValue(v)
		}
		conflictResult, hasConflict, err := svc.precheckCloudStableTx(env, prep, kind, provisional, 0)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		if hasConflict {
			return conflictResult, nil
		}
		if existing != nil && asStringValue(existing["ref_id"]) != "" {
			refKey = ""
		}
		refID, _, err = svc.upsertPlaneRefTx(env, kind, refKey, display, prep.observedAt, env.p.seenAt, assetplane.StrengthStable)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
		existing, err = loadObjectRowTx(env.tx, table, refID)
		if err != nil {
			return assetplane.IngestItemResult{}, err
		}
	}
	// For tenant kind the ref now exists; record its own ref for child objects.
	if kind == "aad_tenant" {
		tenantRefID = refID
	}
	return svc.finalizeCloudObjectTx(env, prep, kind, table, refID, existing, tenantRefID, display)
}

func (svc *AssetIngestService) finalizeCloudObjectTx(
	env *ingestTxEnv, prep preparedIngestItem, kind, table string, refID int64,
	existing map[string]any, tenantRefID int64, display string,
) (assetplane.IngestItemResult, error) {
	result := assetplane.IngestItemResult{Kind: kind}
	created := existing == nil
	merged := map[string]any{}
	if existing != nil {
		for k, v := range existing {
			merged[k] = v
		}
		if err := ensureBaselineClaimsTx(env.tx, env.ownerScopeID, env.plane, kind, refID, existing, env.p.seenAt); err != nil {
			return result, err
		}
	}
	claims := cloudClaimsForItem(prep)
	delete(claims, "extra")
	prospective := map[string]any{"cloud_tenant_ref_id": tenantRefID}
	for k, v := range merged {
		prospective[k] = v
	}
	for k, v := range claims {
		prospective[k] = normalizeClaimValue(v)
	}
	conflictResult, hasConflict, err := svc.precheckCloudStableTx(env, prep, kind, prospective, refID)
	if err != nil {
		return result, err
	}
	if hasConflict {
		return conflictResult, nil
	}
	if err := svc.touchScopedRefTx(env.tx, refID, display, env.p.seenAt); err != nil {
		return result, err
	}
	accepted, warnings, err := writeClaimsAndDecideTx(env, refID, kind, claims, env.p.seenAt, prep.confidence)
	if err != nil {
		return result, err
	}
	result.Warnings = append(result.Warnings, warnings...)
	changed := created
	for field, value := range accepted {
		before := canonicalClaimValue(merged[field])
		mergeCloudUnionField(merged, accepted, field, value)
		if canonicalClaimValue(merged[field]) != before {
			changed = true
		}
	}
	if extra, ok := prep.item.Fields["extra"]; ok {
		before := canonicalClaimValue(merged["extra"])
		merged["extra"] = mergeExtraMaps(merged["extra"], extra)
		if canonicalClaimValue(merged["extra"]) != before {
			changed = true
		}
	}
	switch kind {
	case "aad_tenant":
		tenantID := strings.ToLower(firstNonEmpty(asStringValue(merged["tenant_id"]), itemIDString(&prep.item, "tenant_id")))
		displayName := firstNonEmpty(asStringValue(merged["display_name"]), display)
		domains := asStringSliceValue(merged["verified_domains"])
		envName := firstNonEmpty(asStringValue(merged["cloud_environment"]), "global")
		provider := firstNonEmpty(asStringValue(merged["service_provider"]), "microsoft")
		missing := []string{}
		if displayName == "" {
			missing = append(missing, "display_name")
		}
		extraRaw, _ := json.Marshal(mergeExtraMaps(merged["extra"], nil))
		if created {
			_, err = env.tx.Exec(`
INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name, verified_domains,
                          cloud_environment, service_provider, sync_status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5::text[],$6,$7,'ready',$8::jsonb,$9,$10)`,
				refID, env.ownerScopeID, tenantID, displayName, marshalStringArray(domains),
				envName, provider, string(extraRaw), prep.observedAt, env.p.seenAt)
		} else {
			_, err = env.tx.Exec(`
UPDATE cloud_tenants SET
    display_name = CASE WHEN $2 <> '' THEN $2 ELSE display_name END,
    verified_domains = $3::text[],
    cloud_environment = CASE WHEN $4 <> '' THEN $4 ELSE cloud_environment END,
    service_provider = CASE WHEN $5 <> '' THEN $5 ELSE service_provider END,
    sync_status = 'ready', extra = $6::jsonb,
    last_seen = GREATEST(last_seen, $7), updated_at = now()
WHERE ref_id = $1 AND sync_status <> 'deleted'`, refID, displayName, marshalStringArray(domains), envName, provider, string(extraRaw), env.p.seenAt)
		}
	case "identity_principal":
		objectID := firstNonEmpty(asStringValue(merged["object_id"]), itemIDString(&prep.item, "object_id"))
		identityKind := firstNonEmpty(asStringValue(merged["identity_kind"]), "user")
		origin := firstNonEmpty(asStringValue(merged["origin"]), "cloud")
		upn := strings.ToLower(firstNonEmpty(asStringValue(merged["upn"]), itemIDString(&prep.item, "upn")))
		displayName := firstNonEmpty(asStringValue(merged["display_name"]), display)
		onPremImmutable := asStringValue(merged["on_prem_immutable_id"])
		onPremSID := asStringValue(merged["on_prem_sid"])
		roles := asStringSliceValue(merged["roles"])
		groups := asStringSliceValue(merged["groups"])
		pimState := asStringValue(merged["pim_state"])
		externalAccess := asStringValue(merged["external_access"])
		var accountEnabled any
		if v, ok := merged["account_enabled"]; ok {
			accountEnabled = v
		}
		missing := []string{}
		if displayName == "" {
			missing = append(missing, "display_name")
		}
		if upn == "" && identityKind == "user" {
			missing = append(missing, "upn")
		}
		extraRaw, _ := json.Marshal(mergeExtraMaps(merged["extra"], nil))
		if created {
			_, err = env.tx.Exec(`
INSERT INTO cloud_identities(ref_id, owner_scope_id, cloud_tenant_ref_id, object_id, identity_kind, origin,
                             upn, display_name, account_enabled, on_prem_immutable_id, on_prem_sid,
                             roles, groups, pim_state, external_access, status, missing_fields, extra,
                             first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::text[],$13::text[],$14,$15,'active',$16::text[],$17::jsonb,$18,$19)`,
				refID, env.ownerScopeID, tenantRefID, objectID, identityKind, origin, upn, displayName,
				accountEnabled, onPremImmutable, onPremSID, marshalStringArray(roles), marshalStringArray(groups),
				pimState, externalAccess, marshalStringArray(missing), string(extraRaw), prep.observedAt, env.p.seenAt)
		} else {
			_, err = env.tx.Exec(`
UPDATE cloud_identities SET
    identity_kind = $2, origin = $3,
    upn = CASE WHEN $4 <> '' THEN $4 ELSE upn END,
    display_name = CASE WHEN $5 <> '' THEN $5 ELSE display_name END,
    account_enabled = COALESCE($6, account_enabled),
    on_prem_immutable_id = CASE WHEN $7 <> '' THEN $7 ELSE on_prem_immutable_id END,
    on_prem_sid = CASE WHEN $8 <> '' THEN $8 ELSE on_prem_sid END,
    roles = $9::text[], groups = $10::text[],
    pim_state = CASE WHEN $11 <> '' THEN $11 ELSE pim_state END,
    external_access = CASE WHEN $12 <> '' THEN $12 ELSE external_access END,
    status = 'active', missing_fields = $13::text[], extra = $14::jsonb,
    last_seen = GREATEST(last_seen, $15), updated_at = now()
WHERE ref_id = $1 AND status <> 'deleted'`, refID, identityKind, origin, upn, displayName, accountEnabled, onPremImmutable, onPremSID,
				marshalStringArray(roles), marshalStringArray(groups), pimState, externalAccess,
				marshalStringArray(missing), string(extraRaw), env.p.seenAt)
		}
	case "app_sp":
		appID := firstNonEmpty(asStringValue(merged["app_id"]), itemIDString(&prep.item, "app_id"))
		displayName := firstNonEmpty(asStringValue(merged["display_name"]), display)
		registrationObjectID := asStringValue(merged["registration_object_id"])
		servicePrincipalID := asStringValue(merged["service_principal_id"])
		homeTenantID := asStringValue(merged["home_tenant_id"])
		appSubType := firstNonEmpty(asStringValue(merged["app_sub_type"]), "enterprise_app")
		publisher := asStringValue(merged["publisher"])
		owners := asStringSliceValue(merged["owners"])
		permissions := mergeExtraMaps(merged["permissions_summary"], nil)
		permissionsRaw, _ := json.Marshal(permissions)
		consentState := asStringValue(merged["consent_state"])
		externalCount := int(intFromAny(merged["external_tenant_count"]))
		credentialStatus := asStringValue(merged["credential_status"])
		var credentialExpires any
		if v := asStringValue(merged["credential_expires_at"]); v != "" {
			if parsed, e := time.Parse(time.RFC3339, v); e == nil {
				credentialExpires = parsed
			}
		}
		redirectURIs := asStringSliceValue(merged["redirect_uris"])
		missing := []string{}
		if displayName == "" {
			missing = append(missing, "display_name")
		}
		extraRaw, _ := json.Marshal(mergeExtraMaps(merged["extra"], nil))
		if created {
			_, err = env.tx.Exec(`
INSERT INTO cloud_applications(ref_id, owner_scope_id, cloud_tenant_ref_id, app_id, display_name,
                              registration_object_id, service_principal_id, home_tenant_id, app_sub_type,
                              publisher, owners, permissions_summary, consent_state, external_tenant_count,
                              credential_status, credential_expires_at, redirect_uris, status, missing_fields,
                              extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::text[],$12::jsonb,$13,$14,$15,$16,$17::text[],'active',$18::text[],$19::jsonb,$20,$21)`,
				refID, env.ownerScopeID, tenantRefID, appID, displayName, registrationObjectID,
				servicePrincipalID, homeTenantID, appSubType, publisher, marshalStringArray(owners),
				string(permissionsRaw), consentState, externalCount, credentialStatus, credentialExpires,
				marshalStringArray(redirectURIs), marshalStringArray(missing), string(extraRaw), prep.observedAt, env.p.seenAt)
		} else {
			_, err = env.tx.Exec(`
UPDATE cloud_applications SET
    display_name = CASE WHEN $2 <> '' THEN $2 ELSE display_name END,
    registration_object_id = CASE WHEN $3 <> '' THEN $3 ELSE registration_object_id END,
    service_principal_id = CASE WHEN $4 <> '' THEN $4 ELSE service_principal_id END,
    home_tenant_id = CASE WHEN $5 <> '' THEN $5 ELSE home_tenant_id END,
    app_sub_type = $6, publisher = CASE WHEN $7 <> '' THEN $7 ELSE publisher END,
    owners = $8::text[], permissions_summary = $9::jsonb,
    consent_state = CASE WHEN $10 <> '' THEN $10 ELSE consent_state END,
    external_tenant_count = $11,
    credential_status = CASE WHEN $12 <> '' THEN $12 ELSE credential_status END,
    credential_expires_at = COALESCE($13, credential_expires_at),
    redirect_uris = $14::text[], status = 'active', missing_fields = $15::text[],
    extra = $16::jsonb, last_seen = GREATEST(last_seen, $17), updated_at = now()
WHERE ref_id = $1 AND status <> 'deleted'`, refID, displayName, registrationObjectID, servicePrincipalID, homeTenantID,
				appSubType, publisher, marshalStringArray(owners), string(permissionsRaw), consentState,
				externalCount, credentialStatus, credentialExpires, marshalStringArray(redirectURIs),
				marshalStringArray(missing), string(extraRaw), env.p.seenAt)
		}
	case "device":
		deviceID := firstNonEmpty(asStringValue(merged["device_id"]), itemIDString(&prep.item, "device_id"))
		displayName := firstNonEmpty(asStringValue(merged["display_name"]), display)
		joinType := firstNonEmpty(asStringValue(merged["join_type"]), "unknown")
		managementState := asStringValue(merged["management_state"])
		complianceState := asStringValue(merged["compliance_state"])
		ownerDisplay := asStringValue(merged["owner_display"])
		hostname := asStringValue(merged["hostname"])
		ipAddresses := asStringSliceValue(merged["ip_addresses"])
		missing := []string{}
		if displayName == "" && hostname == "" {
			missing = append(missing, "display_name")
		}
		extraRaw, _ := json.Marshal(mergeExtraMaps(merged["extra"], nil))
		if created {
			_, err = env.tx.Exec(`
INSERT INTO cloud_devices(ref_id, owner_scope_id, cloud_tenant_ref_id, device_id, display_name,
                          join_type, management_state, compliance_state, owner_display, hostname,
                          ip_addresses, status, missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::text[],'active',$12::text[],$13::jsonb,$14,$15)`,
				refID, env.ownerScopeID, tenantRefID, deviceID, displayName, joinType, managementState,
				complianceState, ownerDisplay, hostname, marshalStringArray(ipAddresses),
				marshalStringArray(missing), string(extraRaw), prep.observedAt, env.p.seenAt)
		} else {
			_, err = env.tx.Exec(`
UPDATE cloud_devices SET
    display_name = CASE WHEN $2 <> '' THEN $2 ELSE display_name END,
    join_type = $3,
    management_state = CASE WHEN $4 <> '' THEN $4 ELSE management_state END,
    compliance_state = CASE WHEN $5 <> '' THEN $5 ELSE compliance_state END,
    owner_display = CASE WHEN $6 <> '' THEN $6 ELSE owner_display END,
    hostname = CASE WHEN $7 <> '' THEN $7 ELSE hostname END,
    ip_addresses = $8::text[], status = 'active', missing_fields = $9::text[],
    extra = $10::jsonb, last_seen = GREATEST(last_seen, $11), updated_at = now()
WHERE ref_id = $1 AND status <> 'deleted'`, refID, displayName, joinType, managementState, complianceState, ownerDisplay,
				hostname, marshalStringArray(ipAddresses), marshalStringArray(missing), string(extraRaw), env.p.seenAt)
		}
	}
	if err != nil {
		return result, err
	}
	obsChanged, err := svc.observeWithChangeTx(env, refID, prep.confidence, prep.item.Evidence)
	if err != nil {
		return result, err
	}
	taskAdded, err := svc.linkTaskRefTx(env, refID, "related")
	if err != nil {
		return result, err
	}
	merged["cloud_tenant_ref_id"] = tenantRefID
	for _, binding := range cloudScopeForClaims(env.plane, kind, merged) {
		binding.Confidence = prep.confidence
		if err := upsertIdentifierBindingTx(env.tx, env.ownerScopeID, refID, env.plane, kind, binding, env.sourceKind, env.sourceID, env.p.seenAt); err != nil {
			return result, err
		}
	}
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

var _ = errors.Is
