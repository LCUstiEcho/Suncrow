package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func cleanImportValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if assetplane.IsSensitiveKey(key) {
				continue
			}
			out[key] = cleanImportValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cleanImportValue(item)
		}
		return out
	case []string:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = assetplane.RedactSecretPatterns(item, nil)
		}
		return out
	case string:
		return assetplane.RedactSecretPatterns(v, nil)
	default:
		return v
	}
}

func cleanImportMap(input map[string]any) map[string]any {
	if len(input) == 0 {
		return map[string]any{}
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return map[string]any{}
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return map[string]any{}
	}
	cleaned, _ := cleanImportValue(decoded).(map[string]any)
	if cleaned == nil {
		return map[string]any{}
	}
	return cleaned
}

func localIdentityRefKey(hostRefID int64, identity assetplane.LocalIdentity) (string, bool) {
	hostPart := fmt.Sprintf("%d", hostRefID)
	sid := strings.ToUpper(strings.TrimSpace(identity.ObjectSID))
	if sid != "" {
		return "intranet:identity:local:" + hostPart + ":sid:" + normalizeADKeyPart(sid), true
	}
	username := strings.ToLower(strings.TrimSpace(identity.Username))
	if username == "" {
		return "", false
	}
	return "intranet:identity:local:" + hostPart + ":user:" + normalizeADKeyPart(username), true
}

// ApplyLocalIdentitySnapshot writes host-scoped local accounts and groups.
// The identity key is always anchored to the host ref so identical usernames
// on different machines never merge. Sensitive fields are dropped before the
// JSON snapshot reaches any table.
func (s *AssetPlaneStore) ApplyLocalIdentitySnapshot(scopeID, hostRefID int64, src assetplane.SourceRuntime, snap *assetplane.LocalIdentitySnapshot) (*AssetPlaneApplyResult, error) {
	if snap == nil {
		return nil, errors.New("local identity snapshot is required")
	}
	if hostRefID <= 0 {
		return nil, ErrAssetPlaneNotFound
	}
	seenAt := snap.StartedAt.UTC()
	if seenAt.IsZero() {
		seenAt = time.Now().UTC()
	}
	p, err := newPlaneIngestTx(s.db, scopeID, AssetPlaneIntranet, "local_identity", src.ID, seenAt)
	if err != nil {
		return nil, err
	}
	defer p.tx.Rollback() //nolint:errcheck
	if snap.Full {
		p.attachConnectorSnapshot(
			fmt.Sprintf("local_identity:%d:%s", hostRefID, seenAt.UTC().Format(time.RFC3339Nano)),
			seenAt, []string{"identity"})
	}

	var hostname string
	err = p.tx.QueryRow(`
SELECT hostname FROM intranet_hosts
WHERE ref_id=$1 AND owner_scope_id=$2 AND status <> 'deleted'`, hostRefID, scopeID).Scan(&hostname)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPlaneNotFound
	}
	if err != nil {
		return nil, err
	}

	seenRefs := make([]int64, 0, len(snap.Identities))
	for _, identity := range snap.Identities {
		refKey, ok := localIdentityRefKey(hostRefID, identity)
		if !ok {
			continue
		}
		sid := strings.ToUpper(strings.TrimSpace(identity.ObjectSID))
		username := strings.TrimSpace(identity.Username)
		display := firstText(identity.DisplayName, username, sid)
		if display == "" {
			continue
		}
		identityKey := strings.TrimPrefix(refKey, "intranet:identity:")
		refID, err := p.upsertRef("identity", refKey, display, seenAt)
		if err != nil {
			return nil, err
		}
		seenRefs = append(seenRefs, refID)

		subtype := strings.TrimSpace(identity.Subtype)
		if subtype == "" {
			subtype = "local_user"
		}
		missing := make([]string, 0, 2)
		if sid == "" {
			missing = append(missing, "sid")
		}
		if username == "" {
			missing = append(missing, "username")
		}
		roles := cleanStrings(identity.Roles, 64, 128)
		groups := cleanStrings(identity.GroupNames, 128, 256)
		extraRaw := mergeEvidenceJSON(nil, cleanImportMap(identity.Extra))
		if _, err := p.tx.Exec(`
INSERT INTO intranet_identities(ref_id, owner_scope_id, identity_key, identity_source, host_ref_id,
                               object_guid, sid, username, upn, display_name, subtype, account_enabled,
                               is_admin, roles, group_names, status, missing_fields, extra, first_seen, last_seen)
VALUES ($1,$2,$3,'local',$4,'',$5,$6,'',$7,$8,$9,$10,$11::text[],$12::text[],'active',$13::text[],$14::jsonb,$15,$15)
ON CONFLICT (ref_id) DO UPDATE SET
    host_ref_id = EXCLUDED.host_ref_id,
    sid = CASE WHEN EXCLUDED.sid <> '' THEN EXCLUDED.sid ELSE intranet_identities.sid END,
    username = CASE WHEN EXCLUDED.username <> '' THEN EXCLUDED.username ELSE intranet_identities.username END,
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE intranet_identities.display_name END,
    subtype = EXCLUDED.subtype,
    account_enabled = EXCLUDED.account_enabled,
    is_admin = EXCLUDED.is_admin,
    roles = EXCLUDED.roles,
    group_names = EXCLUDED.group_names,
    status = 'active',
    missing_fields = EXCLUDED.missing_fields,
    extra = intranet_identities.extra || EXCLUDED.extra,
    last_seen = GREATEST(intranet_identities.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			refID, scopeID, identityKey, hostRefID, sid, username, display, subtype,
			identity.AccountEnabled, identity.IsAdmin, marshalStringArray(roles),
			marshalStringArray(groups), marshalStringArray(missing), extraRaw, seenAt); err != nil {
			return nil, err
		}
		if err := p.observe(refID, "local-identity", 0.9, map[string]any{
			"host_ref_id": hostRefID, "hostname": hostname, "username": username, "sid": sid,
		}); err != nil {
			return nil, err
		}
		if err := p.relate(hostRefID, refID, "has_local_identity", "directed", 0.95, "observed",
			map[string]any{"username": username, "sid": sid}); err != nil {
			return nil, err
		}
		p.result.Counts["local_identity"]++
	}

	if snap.Full {
		seenArray := marshalInt64Array(seenRefs)
		res, err := p.tx.Exec(`
UPDATE intranet_identities
SET status='stale', updated_at=now()
WHERE owner_scope_id=$1 AND host_ref_id=$2 AND identity_source='local'
  AND status='active' AND NOT (ref_id = ANY($3::bigint[]))`, scopeID, hostRefID, seenArray)
		if err != nil {
			return nil, err
		}
		affected, _ := res.RowsAffected()
		p.addStaleCount(int(affected))
	}
	return p.finish()
}

func natViewKey(hostRefID int64, view assetplane.NATView, transport string) string {
	return stableStructuredKey("nat",
		fmt.Sprintf("%d", hostRefID),
		transport,
		strings.ToLower(strings.TrimSpace(view.OutsideAddress)),
		fmt.Sprintf("%d", view.OutsidePort),
		strings.ToLower(strings.TrimSpace(view.InsideAddress)),
		fmt.Sprintf("%d", view.InsidePort),
		strings.ToLower(strings.TrimSpace(view.Protocol)),
	)
}

func normalizeNATTransport(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tcp":
		return "tcp"
	case "udp":
		return "udp"
	default:
		return "other"
	}
}

// ApplyNATViewSnapshot stores explicit or scan-derived NAT pre-translation
// observations. It never fabricates a mapping from a single private IP.
func (s *AssetPlaneStore) ApplyNATViewSnapshot(scopeID, hostRefID int64, src assetplane.SourceRuntime, snap *assetplane.NATViewSnapshot) (*AssetPlaneApplyResult, error) {
	if snap == nil {
		return nil, errors.New("NAT view snapshot is required")
	}
	if hostRefID <= 0 {
		return nil, ErrAssetPlaneNotFound
	}
	seenAt := snap.StartedAt.UTC()
	if seenAt.IsZero() {
		seenAt = time.Now().UTC()
	}
	p, err := newPlaneIngestTx(s.db, scopeID, AssetPlaneIntranet, "nat_view", src.ID, seenAt)
	if err != nil {
		return nil, err
	}
	defer p.tx.Rollback() //nolint:errcheck
	if snap.Full {
		p.attachConnectorSnapshot(
			fmt.Sprintf("nat_view:%d:%s", hostRefID, seenAt.UTC().Format(time.RFC3339Nano)),
			seenAt, nil)
	}

	var hostname string
	err = p.tx.QueryRow(`
SELECT hostname FROM intranet_hosts
WHERE ref_id=$1 AND owner_scope_id=$2 AND status <> 'deleted'`, hostRefID, scopeID).Scan(&hostname)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPlaneNotFound
	}
	if err != nil {
		return nil, err
	}

	seenKeys := make([]string, 0, len(snap.Views))
	for _, view := range snap.Views {
		outside := strings.TrimSpace(view.OutsideAddress)
		inside := strings.TrimSpace(view.InsideAddress)
		if outside == "" && inside == "" {
			continue
		}
		if outside != "" && len(outside) > 256 {
			return nil, errors.New("NAT outside_address exceeds 256 characters")
		}
		var insideArg any
		if inside != "" {
			ip := net.ParseIP(strings.Trim(inside, "[]"))
			if ip == nil {
				return nil, fmt.Errorf("invalid NAT inside_address %q", inside)
			}
			inside = ip.String()
			insideArg = inside
		}
		for _, port := range []int{view.OutsidePort, view.InsidePort} {
			if port < 0 || port > 65535 {
				return nil, errors.New("NAT port must be between 1 and 65535")
			}
		}
		outsidePortArg := nullableIntArg(view.OutsidePort)
		insidePortArg := nullableIntArg(view.InsidePort)
		transport := normalizeNATTransport(view.Transport)
		key := natViewKey(hostRefID, view, transport)
		seenKeys = append(seenKeys, key)
		confidence := view.Confidence
		if confidence <= 0 || confidence > 1 {
			confidence = 1
		}
		protocol := strings.TrimSpace(view.Protocol)
		extraRaw := mergeEvidenceJSON(nil, cleanImportMap(view.Extra))
		sourceKind := firstText(src.SourceKind, "nat_view")
		sourceRef := fmt.Sprintf("source:%d", src.ID)
		if src.ID == 0 {
			sourceRef = "manual"
		}
		if _, err := p.tx.Exec(`
INSERT INTO intranet_nat_views(owner_scope_id, host_ref_id, view_key, outside_address, outside_port,
                               inside_address, inside_port, transport, protocol, source_kind, source_ref,
                               confidence, status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6::inet,$7,$8,$9,$10,$11,$12,'active',$13::jsonb,$14,$14)
ON CONFLICT (owner_scope_id, view_key) DO UPDATE SET
    host_ref_id = EXCLUDED.host_ref_id,
    outside_address = EXCLUDED.outside_address,
    outside_port = EXCLUDED.outside_port,
    inside_address = EXCLUDED.inside_address,
    inside_port = EXCLUDED.inside_port,
    transport = EXCLUDED.transport,
    protocol = EXCLUDED.protocol,
    source_kind = EXCLUDED.source_kind,
    source_ref = EXCLUDED.source_ref,
    confidence = GREATEST(intranet_nat_views.confidence, EXCLUDED.confidence),
    status = 'active',
    extra = intranet_nat_views.extra || EXCLUDED.extra,
    last_seen = GREATEST(intranet_nat_views.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			scopeID, hostRefID, key, outside, outsidePortArg, insideArg, insidePortArg,
			transport, protocol, sourceKind, sourceRef, confidence, extraRaw, seenAt); err != nil {
			return nil, err
		}
		if err := p.observe(hostRefID, "nat-view:"+key, 0.85, map[string]any{
			"hostname": hostname, "outside_address": outside, "outside_port": view.OutsidePort,
			"inside_address": inside, "inside_port": view.InsidePort, "transport": transport,
		}); err != nil {
			return nil, err
		}
		p.result.Counts["nat_view"]++
	}

	if snap.Full {
		keyArray := marshalStringArray(seenKeys)
		res, err := p.tx.Exec(`
UPDATE intranet_nat_views
SET status='stale', updated_at=now()
WHERE owner_scope_id=$1 AND host_ref_id=$2 AND status='active'
  AND NOT (view_key = ANY($3::text[]))`, scopeID, hostRefID, keyArray)
		if err != nil {
			return nil, err
		}
		affected, _ := res.RowsAffected()
		p.addStaleCount(int(affected))
	}
	return p.finish()
}

func dhcpLeaseRefKey(lease assetplane.DHCPLease, ip string) string {
	if id := strings.TrimSpace(lease.LeaseID); id != "" {
		return stableStructuredKey("dhcp_lease_lease", strings.ToLower(id))
	}
	from, to := "", ""
	if lease.ValidFrom != nil && !lease.ValidFrom.IsZero() {
		from = lease.ValidFrom.UTC().Format(time.RFC3339Nano)
	}
	if lease.ValidTo != nil && !lease.ValidTo.IsZero() {
		to = lease.ValidTo.UTC().Format(time.RFC3339Nano)
	}
	return stableStructuredKey("dhcp_lease_occupancy", ip,
		strings.ToUpper(strings.TrimSpace(lease.MACAddress)), from, to)
}

// ApplyDHCPLeaseSnapshot records DHCP address occupancy as time-bounded
// entries in intranet_host_addresses. Reusing an IP on another host closes the
// previous active interval instead of overwriting history, and a full snapshot
// closes leases that are no longer present.
func (s *AssetPlaneStore) ApplyDHCPLeaseSnapshot(scopeID, hostRefID int64, src assetplane.SourceRuntime, snap *assetplane.DHCPLeaseSnapshot) (*AssetPlaneApplyResult, error) {
	if snap == nil {
		return nil, errors.New("DHCP lease snapshot is required")
	}
	if hostRefID <= 0 {
		return nil, ErrAssetPlaneNotFound
	}
	seenAt := snap.StartedAt.UTC()
	if seenAt.IsZero() {
		seenAt = time.Now().UTC()
	}
	sourceKind := firstText(src.SourceKind, "dhcp_lease")
	p, err := newPlaneIngestTx(s.db, scopeID, AssetPlaneIntranet, sourceKind, src.ID, seenAt)
	if err != nil {
		return nil, err
	}
	defer p.tx.Rollback() //nolint:errcheck
	if snap.Full {
		p.attachConnectorSnapshot(
			fmt.Sprintf("%s:%d:%s", sourceKind, hostRefID, seenAt.UTC().Format(time.RFC3339Nano)),
			seenAt, nil)
	}

	var hostname string
	err = p.tx.QueryRow(`
SELECT hostname FROM intranet_hosts
WHERE ref_id=$1 AND owner_scope_id=$2 AND status <> 'deleted'`, hostRefID, scopeID).Scan(&hostname)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPlaneNotFound
	}
	if err != nil {
		return nil, err
	}

	seenRefs := make([]string, 0, len(snap.Leases))
	for _, lease := range snap.Leases {
		ip := net.ParseIP(strings.Trim(strings.TrimSpace(lease.IPAddress), "[]"))
		if ip == nil {
			return nil, fmt.Errorf("invalid DHCP ip_address %q", lease.IPAddress)
		}
		ipText := ip.String()
		mac := strings.TrimSpace(lease.MACAddress)
		if len(mac) > 128 {
			return nil, errors.New("DHCP mac_address exceeds 128 characters")
		}
		var networkScopeArg any
		if lease.NetworkScopeID > 0 {
			var exists int
			err := p.tx.QueryRow(`
SELECT 1 FROM network_scopes
WHERE id=$1 AND owner_scope_id=$2 AND status <> 'archived'`, lease.NetworkScopeID, scopeID).Scan(&exists)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("DHCP network_scope_id %d was not found in this owner scope", lease.NetworkScopeID)
			}
			if err != nil {
				return nil, err
			}
			networkScopeArg = lease.NetworkScopeID
		}
		validFrom := seenAt
		if lease.ValidFrom != nil && !lease.ValidFrom.IsZero() {
			validFrom = lease.ValidFrom.UTC()
		}
		var validToArg any
		if lease.ValidTo != nil && !lease.ValidTo.IsZero() {
			validTo := lease.ValidTo.UTC()
			if !validTo.After(validFrom) {
				return nil, errors.New("DHCP valid_to must be after valid_from")
			}
			validToArg = validTo
		}
		refKey := dhcpLeaseRefKey(lease, ipText)
		seenRefs = append(seenRefs, refKey)

		// The same address position may only be actively occupied by one host
		// inside the same owner and network scope.
		if _, err := p.tx.Exec(`
UPDATE intranet_host_addresses
SET valid_to=GREATEST(valid_from, $3::timestamptz), updated_at=now()
WHERE owner_scope_id=$1 AND ip_address=$2::inet AND host_ref_id<>$4
  AND (valid_to IS NULL OR valid_to > $3::timestamptz)
  AND valid_from <= $3::timestamptz
  AND network_scope_id IS NOT DISTINCT FROM $5::bigint`,
			scopeID, ipText, seenAt, hostRefID, networkScopeArg); err != nil {
			return nil, err
		}

		var addressID int64
		err := p.tx.QueryRow(`
SELECT id FROM intranet_host_addresses
WHERE owner_scope_id=$1 AND host_ref_id=$2 AND ip_address=$3::inet
  AND (source_ref=$4 OR valid_to IS NULL OR valid_to > $5::timestamptz)
ORDER BY (source_ref=$4) DESC, (valid_to IS NOT NULL) ASC, id DESC
LIMIT 1`, scopeID, hostRefID, ipText, refKey, seenAt).Scan(&addressID)
		switch {
		case err == nil:
			if _, err := p.tx.Exec(`
UPDATE intranet_host_addresses
SET network_scope_id=COALESCE($2::bigint, network_scope_id),
    mac_address=CASE WHEN $3::text <> '' THEN $3::text ELSE mac_address END,
    valid_from=LEAST(valid_from, $4::timestamptz),
    valid_to=$5::timestamptz,
    source_kind=$6::text,
    source_ref=$7::text,
    last_seen=GREATEST(last_seen, $8::timestamptz),
    updated_at=now()
WHERE id=$1`, addressID, networkScopeArg, mac, validFrom, validToArg, sourceKind, refKey, seenAt); err != nil {
				return nil, err
			}
		case errors.Is(err, sql.ErrNoRows):
			if _, err := p.tx.Exec(`
INSERT INTO intranet_host_addresses(owner_scope_id, host_ref_id, network_scope_id, ip_address, mac_address,
                                    valid_from, valid_to, source_kind, source_ref, first_seen, last_seen)
VALUES ($1,$2,$3,$4::inet,$5,$6::timestamptz,$7::timestamptz,$8,$9,$6::timestamptz,$10::timestamptz)`,
				scopeID, hostRefID, networkScopeArg, ipText, mac, validFrom, validToArg, sourceKind, refKey, seenAt); err != nil {
				return nil, err
			}
		default:
			return nil, err
		}

		extra := cleanImportMap(lease.Extra)
		evidence := map[string]any{
			"host_ref_id":   hostRefID,
			"hostname":      hostname,
			"ip_address":    ipText,
			"mac_address":   mac,
			"lease_id":      strings.TrimSpace(lease.LeaseID),
			"hostname_hint": strings.TrimSpace(lease.Hostname),
			"valid_from":    validFrom,
		}
		if validToArg != nil {
			evidence["valid_to"] = validToArg
		}
		if len(extra) > 0 {
			evidence["extra"] = extra
		}
		if err := p.observe(hostRefID, "dhcp-lease:"+refKey, 0.95, evidence); err != nil {
			return nil, err
		}
		p.result.Counts["dhcp_lease"]++
	}

	if snap.Full {
		seenArray := marshalStringArray(seenRefs)
		res, err := p.tx.Exec(`
UPDATE intranet_host_addresses
SET valid_to=GREATEST(valid_from, $4::timestamptz), updated_at=now()
WHERE owner_scope_id=$1 AND host_ref_id=$2 AND source_kind=$3
  AND (valid_to IS NULL OR valid_to > $4::timestamptz)
  AND valid_from <= $4::timestamptz
  AND NOT (source_ref = ANY($5::text[]))`,
			scopeID, hostRefID, sourceKind, seenAt, seenArray)
		if err != nil {
			return nil, err
		}
		affected, _ := res.RowsAffected()
		p.addStaleCount(int(affected))
	}
	return p.finish()
}

func nullableIntArg(value int) any {
	if value <= 0 {
		return nil
	}
	return value
}
