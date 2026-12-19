package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// High-confidence, explainable duplicate-suspect rules for the intranet and
// cloud resource planes. A rule only proposes a pair; it never merges. The
// resulting rows are pending asset_candidates with the
// "candidate:duplicate_suspect:<rule>:<hash>" key prefix.

type duplicateSuspectQuery struct {
	Rule       string
	Confidence float64
	SQL        string
}

func duplicateSuspectQueries(plane string) []duplicateSuspectQuery {
	if plane == AssetPlaneIntranet {
		return []duplicateSuspectQuery{
			{
				Rule: "intranet_host_shared_ip", Confidence: 0.85,
				SQL: `
SELECT a.host_ref_id, b.host_ref_id, 'ip', a.ip_address::text,
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM intranet_host_addresses a
JOIN intranet_host_addresses b
  ON b.owner_scope_id = a.owner_scope_id AND b.ip_address = a.ip_address AND b.host_ref_id > a.host_ref_id
JOIN intranet_hosts ha ON ha.ref_id = a.host_ref_id AND ha.status <> 'deleted'
JOIN intranet_hosts hb ON hb.ref_id = b.host_ref_id AND hb.status <> 'deleted'
JOIN asset_refs r1 ON r1.id = a.host_ref_id AND r1.plane = 'intranet' AND r1.kind = 'host' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.host_ref_id AND r2.plane = 'intranet' AND r2.kind = 'host' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1`,
			},
			{
				Rule: "intranet_host_shared_mac", Confidence: 0.9,
				SQL: `
SELECT a.host_ref_id, b.host_ref_id, 'mac', lower(a.mac_address),
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM intranet_host_addresses a
JOIN intranet_host_addresses b
  ON b.owner_scope_id = a.owner_scope_id AND lower(b.mac_address) = lower(a.mac_address) AND b.host_ref_id > a.host_ref_id
JOIN intranet_hosts ha ON ha.ref_id = a.host_ref_id AND ha.status <> 'deleted'
JOIN intranet_hosts hb ON hb.ref_id = b.host_ref_id AND hb.status <> 'deleted'
JOIN asset_refs r1 ON r1.id = a.host_ref_id AND r1.plane = 'intranet' AND r1.kind = 'host' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.host_ref_id AND r2.plane = 'intranet' AND r2.kind = 'host' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1 AND btrim(a.mac_address) <> ''`,
			},
			{
				Rule: "intranet_identity_shared_identifier", Confidence: 0.9,
				SQL: `
SELECT a.ref_id, b.ref_id, 'object_guid', lower(a.object_guid),
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM intranet_identities a
JOIN intranet_identities b
  ON b.owner_scope_id = a.owner_scope_id AND b.ref_id > a.ref_id
 AND a.object_guid <> '' AND lower(a.object_guid) = lower(b.object_guid)
JOIN asset_refs r1 ON r1.id = a.ref_id AND r1.plane = 'intranet' AND r1.kind = 'identity' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.ref_id AND r2.plane = 'intranet' AND r2.kind = 'identity' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1 AND a.status <> 'deleted' AND b.status <> 'deleted'
UNION ALL
SELECT a.ref_id, b.ref_id, 'sid', lower(a.sid),
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM intranet_identities a
JOIN intranet_identities b
  ON b.owner_scope_id = a.owner_scope_id AND b.ref_id > a.ref_id
 AND a.sid <> '' AND lower(a.sid) = lower(b.sid)
JOIN asset_refs r1 ON r1.id = a.ref_id AND r1.plane = 'intranet' AND r1.kind = 'identity' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.ref_id AND r2.plane = 'intranet' AND r2.kind = 'identity' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1 AND a.status <> 'deleted' AND b.status <> 'deleted'
UNION ALL
SELECT a.ref_id, b.ref_id, 'upn', lower(a.upn),
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM intranet_identities a
JOIN intranet_identities b
  ON b.owner_scope_id = a.owner_scope_id AND b.ref_id > a.ref_id
 AND a.upn <> '' AND lower(a.upn) = lower(b.upn)
JOIN asset_refs r1 ON r1.id = a.ref_id AND r1.plane = 'intranet' AND r1.kind = 'identity' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.ref_id AND r2.plane = 'intranet' AND r2.kind = 'identity' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1 AND a.status <> 'deleted' AND b.status <> 'deleted'`,
			},
		}
	}
	if plane == AssetPlaneCloud {
		return []duplicateSuspectQuery{
			{
				Rule: "cloud_object_shared_external_id", Confidence: 0.8,
				SQL: `
SELECT a.ref_id, b.ref_id, 'app_id', lower(btrim(a.app_id)),
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM cloud_applications a
JOIN cloud_applications b
  ON b.owner_scope_id = a.owner_scope_id AND b.ref_id > a.ref_id
 AND b.cloud_tenant_ref_id <> a.cloud_tenant_ref_id
 AND btrim(a.app_id) <> '' AND lower(btrim(a.app_id)) = lower(btrim(b.app_id))
JOIN asset_refs r1 ON r1.id = a.ref_id AND r1.plane = 'cloud' AND r1.kind = 'app_sp' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.ref_id AND r2.plane = 'cloud' AND r2.kind = 'app_sp' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1 AND a.status <> 'deleted' AND b.status <> 'deleted'
UNION ALL
SELECT a.ref_id, b.ref_id, 'device_id', lower(btrim(a.device_id)),
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM cloud_devices a
JOIN cloud_devices b
  ON b.owner_scope_id = a.owner_scope_id AND b.ref_id > a.ref_id
 AND b.cloud_tenant_ref_id <> a.cloud_tenant_ref_id
 AND btrim(a.device_id) <> '' AND lower(btrim(a.device_id)) = lower(btrim(b.device_id))
JOIN asset_refs r1 ON r1.id = a.ref_id AND r1.plane = 'cloud' AND r1.kind = 'device' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.ref_id AND r2.plane = 'cloud' AND r2.kind = 'device' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1 AND a.status <> 'deleted' AND b.status <> 'deleted'
UNION ALL
SELECT a.ref_id, b.ref_id, 'object_id', lower(btrim(a.object_id)),
       r1.kind, COALESCE(NULLIF(r1.display_name,''), r1.ref_key),
       COALESCE(NULLIF(r2.display_name,''), r2.ref_key)
FROM cloud_identities a
JOIN cloud_identities b
  ON b.owner_scope_id = a.owner_scope_id AND b.ref_id > a.ref_id
 AND b.cloud_tenant_ref_id <> a.cloud_tenant_ref_id
 AND btrim(a.object_id) <> '' AND lower(btrim(a.object_id)) = lower(btrim(b.object_id))
JOIN asset_refs r1 ON r1.id = a.ref_id AND r1.plane = 'cloud' AND r1.kind = 'identity_principal' AND r1.merged_into_ref_id IS NULL AND r1.archived_at IS NULL
JOIN asset_refs r2 ON r2.id = b.ref_id AND r2.plane = 'cloud' AND r2.kind = 'identity_principal' AND r2.merged_into_ref_id IS NULL AND r2.archived_at IS NULL
WHERE a.owner_scope_id = $1 AND a.status <> 'deleted' AND b.status <> 'deleted'`,
			},
		}
	}
	return nil
}

// DetectDuplicateSuspects evaluates the high-confidence rules for one plane
// and owner scope and upserts pending asset_candidates rows. It never merges
// or modifies asset data and is safe to call repeatedly.
func (s *AssetPlaneStore) DetectDuplicateSuspects(ctx context.Context, plane string, ownerScopeID int64) (int, error) {
	if plane != AssetPlaneIntranet && plane != AssetPlaneCloud {
		return 0, fmt.Errorf("invalid asset plane %q", plane)
	}
	if ownerScopeID <= 0 {
		return 0, nil
	}
	queries := duplicateSuspectQueries(plane)
	now := time.Now().UTC()
	seen := map[string]bool{}
	written := 0
	for _, q := range queries {
		rows, err := s.db.QueryContext(ctx, q.SQL, ownerScopeID)
		if err != nil {
			return written, err
		}
		type suspect struct {
			refA, refB   int64
			keyKind, key string
			kind         string
			nameA, nameB string
		}
		var list []suspect
		for rows.Next() {
			var r suspect
			if err := rows.Scan(&r.refA, &r.refB, &r.keyKind, &r.key, &r.kind, &r.nameA, &r.nameB); err != nil {
				rows.Close()
				return written, err
			}
			list = append(list, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return written, err
		}
		rows.Close()
		for _, r := range list {
			hashInput := fmt.Sprintf("%s|%d|%d|%s|%s", q.Rule, r.refA, r.refB, r.keyKind, r.key)
			sum := sha256.Sum256([]byte(hashInput))
			digest := hex.EncodeToString(sum[:])[:16]
			candidateKey := "candidate:duplicate_suspect:" + q.Rule + ":" + digest
			dedupeKey := fmt.Sprintf("%s|%d|%d|%s", q.Rule, r.refA, r.refB, r.keyKind)
			if seen[dedupeKey] {
				continue
			}
			seen[dedupeKey] = true
			payload := map[string]any{
				"rule":     q.Rule,
				"ref_a":    fmt.Sprintf("%d", r.refA),
				"ref_b":    fmt.Sprintf("%d", r.refB),
				"kind":     r.kind,
				"key":      r.key,
				"key_kind": r.keyKind,
				"name_a":   r.nameA,
				"name_b":   r.nameB,
			}
			evidence := map[string]any{
				"rule":       q.Rule,
				"ref_a":      r.refA,
				"ref_b":      r.refB,
				"key_kind":   r.keyKind,
				"key":        r.key,
				"confidence": q.Confidence,
			}
			payloadRaw, _ := json.Marshal(payload)
			evidenceRaw, _ := json.Marshal(evidence)
			if _, err := s.db.ExecContext(ctx, `
INSERT INTO asset_candidates(owner_scope_id, plane, kind, candidate_key, payload, evidence, confidence, source_kind, source_id, state, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7,'duplicate_rule',$8,'pending',$9,$9)
ON CONFLICT (owner_scope_id, plane, kind, candidate_key, source_kind, source_id) DO UPDATE SET
  evidence = asset_candidates.evidence || EXCLUDED.evidence,
  confidence = GREATEST(asset_candidates.confidence, EXCLUDED.confidence),
  updated_at = EXCLUDED.updated_at
WHERE asset_candidates.state = 'pending'`,
				ownerScopeID, plane, r.kind, candidateKey, string(payloadRaw), string(evidenceRaw), q.Confidence, q.Rule, now); err != nil {
				return written, err
			}
			written++
		}
	}
	return written, nil
}
