package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// AssetRefArchive is the archive state of one asset_refs row. It is embedded
// into the external Asset DTO (detail only) and the plane item DTO.
type AssetRefArchive struct {
	ArchivedAt    *time.Time `json:"archived_at,omitempty"`
	ArchivedBy    string     `json:"archived_by,omitempty"`
	ArchiveReason string     `json:"archive_reason,omitempty"`
}

func applyAssetRefArchiveTx(tx *sql.Tx, refID, scopeID int64, archived bool, actor, reason string) error {
	action := "asset_archive"
	var err error
	if archived {
		_, err = tx.Exec(
			`UPDATE asset_refs SET archived_at = now(), archived_by = $2, archive_reason = $3, updated_at = now() WHERE id = $1`,
			refID, actor, reason)
	} else {
		action = "asset_restore"
		_, err = tx.Exec(
			`UPDATE asset_refs SET archived_at = NULL, archived_by = '', archive_reason = '', updated_at = now() WHERE id = $1`,
			refID)
	}
	if err != nil {
		return err
	}
	detail, err := json.Marshal(map[string]any{"archived": archived, "reason": reason})
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO asset_scope_audit(entity_ref_id, action, from_owner_scope_id, to_owner_scope_id, actor, detail)
		VALUES ($1, $2, $3, $3, $4, $5::jsonb)`,
		refID, action, scopeID, actor, string(detail))
	return err
}

// SetArchived archives or restores one intranet / cloud ref. The current
// owner scope is enforced inside the locking query: a ref outside the scope
// (or already merged away) is reported as not found.
func (s *AssetPlaneStore) SetArchived(plane string, current AssetOwnerScope, refID int64, archived bool, actor, reason string) error {
	if !validAssetPlane(plane) {
		return fmt.Errorf("invalid asset plane %q", plane)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	args := []any{refID, plane}
	pred := appendOwnerScopePredicate("r.owner_scope_id", current, &args)
	var scopeID int64
	var archivedAt sql.NullTime
	err = tx.QueryRow(
		`SELECT r.owner_scope_id, r.archived_at FROM asset_refs r
		 WHERE r.id = $1 AND r.plane = $2 AND r.merged_into_ref_id IS NULL AND `+pred+` FOR UPDATE`,
		args...).Scan(&scopeID, &archivedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAssetPlaneNotFound
	}
	if err != nil {
		return err
	}
	if archived == archivedAt.Valid {
		return nil
	}
	if err := applyAssetRefArchiveTx(tx, refID, scopeID, archived, actor, reason); err != nil {
		return err
	}
	return tx.Commit()
}

// SetExternalArchived archives or restores one external asset through its
// mirrored asset_refs row. Callers validate target scope authorization.
func (s *AssetStore) SetExternalArchived(assetID int64, archived bool, actor, reason string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	var refID, scopeID int64
	var archivedAt sql.NullTime
	err = tx.QueryRow(
		`SELECT r.id, r.owner_scope_id, r.archived_at FROM asset_refs r
		 WHERE r.plane = 'external' AND r.local_id = $1 FOR UPDATE`,
		assetID).Scan(&refID, &scopeID, &archivedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAssetNotFound
	}
	if err != nil {
		return err
	}
	if archived == archivedAt.Valid {
		return nil
	}
	if err := applyAssetRefArchiveTx(tx, refID, scopeID, archived, actor, reason); err != nil {
		return err
	}
	return tx.Commit()
}

// AttachArchiveInfo fills archive state for external assets. Only archived
// rows are queried, so live detail responses carry no extra fields.
func (s *AssetStore) AttachArchiveInfo(assets []*Asset) error {
	if len(assets) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(assets))
	for _, asset := range assets {
		ids = append(ids, asset.ID)
	}
	rows, err := s.db.Query(
		`SELECT local_id, archived_at, archived_by, archive_reason
		 FROM asset_refs
		 WHERE plane = 'external' AND local_id = ANY($1::bigint[]) AND archived_at IS NOT NULL`,
		ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[int64]AssetRefArchive{}
	for rows.Next() {
		var localID int64
		var at time.Time
		var by, reason string
		if err := rows.Scan(&localID, &at, &by, &reason); err != nil {
			return err
		}
		archivedAt := at
		byID[localID] = AssetRefArchive{ArchivedAt: &archivedAt, ArchivedBy: by, ArchiveReason: reason}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, asset := range assets {
		if info, ok := byID[asset.ID]; ok {
			asset.ArchivedAt = info.ArchivedAt
			asset.ArchivedBy = info.ArchivedBy
			asset.ArchiveReason = info.ArchiveReason
		}
	}
	return nil
}

// AssetOwnerSuggestion is one read-only ownership suggestion for an
// unassigned asset. Confirmed is true when the basis comes from an
// operator-approved scope (active network scope or approved domain rule).
type AssetOwnerSuggestion struct {
	RefID       int64  `json:"ref_id,omitempty"`
	AssetID     int64  `json:"asset_id,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Name        string `json:"name,omitempty"`
	CompanyID   int64  `json:"company_id"`
	CompanyName string `json:"company_name"`
	Basis       string `json:"basis"`
	Evidence    string `json:"evidence"`
	Confirmed   bool   `json:"confirmed"`
}

func clampOwnerSuggestionLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

// UnassignedScope returns the singleton unassigned owner scope.
func (s *AssetPlaneStore) UnassignedScope() (AssetOwnerScope, error) {
	scope := AssetOwnerScope{Kind: "unassigned", Value: "unassigned"}
	err := s.db.QueryRow(`SELECT id FROM asset_owner_scopes WHERE kind = 'unassigned'`).Scan(&scope.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return AssetOwnerScope{}, ErrAssetOwnerScopeNotFound
	}
	if err != nil {
		return AssetOwnerScope{}, err
	}
	return scope, nil
}

// OwnerSuggestions lists read-only ownership suggestions for unassigned
// intranet / cloud assets. Nothing is written and assets without evidence are
// never returned.
func (s *AssetPlaneStore) OwnerSuggestions(plane string, limit int) ([]AssetOwnerSuggestion, error) {
	if !validAssetPlane(plane) {
		return nil, fmt.Errorf("invalid asset plane %q", plane)
	}
	scope, err := s.UnassignedScope()
	if errors.Is(err, ErrAssetOwnerScopeNotFound) {
		return []AssetOwnerSuggestion{}, nil
	}
	if err != nil {
		return nil, err
	}
	limit = clampOwnerSuggestionLimit(limit)

	var candidates string
	if plane == AssetPlaneIntranet {
		candidates = `
  SELECT h.ref_id, 1 AS priority, os.company_id, c.name AS company_name,
         'network_scope' AS basis,
         match_cidr.cidr_text || ' -> ' || c.name AS evidence,
         TRUE AS confirmed
  FROM intranet_hosts h
  JOIN asset_refs r ON r.id = h.ref_id AND r.plane = 'intranet'
       AND r.owner_scope_id = $1 AND r.merged_into_ref_id IS NULL AND r.archived_at IS NULL
  JOIN intranet_host_addresses ia ON ia.host_ref_id = h.ref_id
  JOIN network_scopes ns ON ns.status = 'active'
  JOIN asset_owner_scopes os ON os.id = ns.owner_scope_id AND os.kind = 'company'
  JOIN companies c ON c.id = os.company_id
  JOIN LATERAL (
      SELECT cidr_text
      FROM unnest(ns.cidrs) AS cidr_text
      WHERE try_inet(cidr_text) IS NOT NULL AND ia.ip_address <<= try_inet(cidr_text)
      LIMIT 1
  ) match_cidr ON TRUE
  WHERE h.status <> 'deleted'
  UNION ALL
  SELECT h.ref_id, 2 AS priority, os.company_id, c.name AS company_name,
         'ad_domain' AS basis,
         'AD ' || COALESCE(NULLIF(d.fqdn, ''), d.domain_key) || ' -> ' || c.name AS evidence,
         FALSE AS confirmed
  FROM intranet_hosts h
  JOIN asset_refs r ON r.id = h.ref_id AND r.plane = 'intranet'
       AND r.owner_scope_id = $1 AND r.merged_into_ref_id IS NULL AND r.archived_at IS NULL
  JOIN host_directory_bindings b ON b.host_ref_id = h.ref_id AND b.ad_domain_ref_id IS NOT NULL
  JOIN ad_domains d ON d.ref_id = b.ad_domain_ref_id AND d.status <> 'deleted'
  JOIN asset_owner_scopes os ON os.id = d.owner_scope_id AND os.kind = 'company'
  JOIN companies c ON c.id = os.company_id
  WHERE h.status <> 'deleted'`
	} else {
		candidates = `
  SELECT obj.ref_id, 2 AS priority, os.company_id, c.name AS company_name,
         'tenant_scope' AS basis,
         'tenant ' || t.tenant_id || ' -> ' || c.name AS evidence,
         FALSE AS confirmed
  FROM (
      SELECT ref_id, cloud_tenant_ref_id FROM cloud_applications WHERE status <> 'deleted'
      UNION ALL
      SELECT ref_id, cloud_tenant_ref_id FROM cloud_devices WHERE status <> 'deleted'
      UNION ALL
      SELECT ref_id, cloud_tenant_ref_id FROM cloud_identities WHERE status <> 'deleted'
  ) obj
  JOIN asset_refs r ON r.id = obj.ref_id AND r.plane = 'cloud'
       AND r.owner_scope_id = $1 AND r.merged_into_ref_id IS NULL AND r.archived_at IS NULL
  JOIN cloud_tenants t ON t.ref_id = obj.cloud_tenant_ref_id
  JOIN asset_owner_scopes os ON os.id = t.owner_scope_id AND os.kind = 'company'
  JOIN companies c ON c.id = os.company_id`
	}
	query := `
WITH candidates AS (` + candidates + `
), picked AS (
  SELECT DISTINCT ON (ref_id) ref_id, company_id, company_name, basis, evidence, confirmed
  FROM candidates
  ORDER BY ref_id, priority, company_id
  LIMIT $2
)
SELECT p.ref_id, p.company_id, p.company_name, p.basis, p.evidence, p.confirmed,
       rr.kind, COALESCE(NULLIF(rr.display_name, ''), rr.ref_key)
FROM picked p
JOIN asset_refs rr ON rr.id = p.ref_id
ORDER BY p.company_id, p.ref_id`
	rows, err := s.db.Query(query, scope.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AssetOwnerSuggestion, 0)
	for rows.Next() {
		var item AssetOwnerSuggestion
		if err := rows.Scan(&item.RefID, &item.CompanyID, &item.CompanyName, &item.Basis, &item.Evidence, &item.Confirmed, &item.Kind, &item.Name); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// OwnerSuggestions lists read-only ownership suggestions for unassigned
// external assets whose root_domain matches an operator-approved domain rule.
func (s *AssetStore) OwnerSuggestions(limit int) ([]AssetOwnerSuggestion, error) {
	limit = clampOwnerSuggestionLimit(limit)
	rows, err := s.db.Query(`
WITH picked AS (
  SELECT DISTINCT ON (a.id) a.id AS asset_id, os.company_id, c.name AS company_name,
         'domain_scope' AS basis,
         a.root_domain || ' -> ' || c.name AS evidence,
         TRUE AS confirmed
  FROM assets a
  JOIN asset_refs r ON r.plane = 'external' AND r.local_id = a.id AND r.archived_at IS NULL
  JOIN asset_owner_scopes us ON us.id = r.owner_scope_id AND us.kind = 'unassigned'
  JOIN company_scope cs ON cs.approved_by_operator AND cs.kind = 'domain' AND a.root_domain = cs.domain
  JOIN asset_owner_scopes os ON os.company_id = cs.company_id AND os.kind = 'company'
  JOIN companies c ON c.id = os.company_id
  WHERE COALESCE(a.root_domain, '') <> ''
  ORDER BY a.id, cs.company_id
  LIMIT $1
)
SELECT p.asset_id, p.company_id, p.company_name, p.basis, p.evidence, p.confirmed,
       a.type, COALESCE(NULLIF(a.domain, ''), NULLIF(a.url, ''), NULLIF(a.ip, ''), a.root_domain, '')
FROM picked p
JOIN assets a ON a.id = p.asset_id
ORDER BY p.company_id, p.asset_id`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AssetOwnerSuggestion, 0)
	for rows.Next() {
		var item AssetOwnerSuggestion
		if err := rows.Scan(&item.AssetID, &item.CompanyID, &item.CompanyName, &item.Basis, &item.Evidence, &item.Confirmed, &item.Kind, &item.Name); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// AssetArchiveSuggestion is one read-only "long unseen" candidate for manual
// archiving. The threshold is the shared freshness stale threshold (30 days).
type AssetArchiveSuggestion struct {
	RefID    int64      `json:"ref_id,omitempty"`
	AssetID  int64      `json:"asset_id,omitempty"`
	Kind     string     `json:"kind,omitempty"`
	Name     string     `json:"name,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
}

// AssetArchiveSuggestionList wraps suggestions with the threshold used so the
// UI never hardcodes the number.
type AssetArchiveSuggestionList struct {
	ThresholdDays int                      `json:"threshold_days"`
	Items         []AssetArchiveSuggestion `json:"items"`
}

// ArchiveSuggestions lists unarchived intranet / cloud assets whose last_seen
// is older than the stale threshold, oldest first. It is read-only.
func (s *AssetPlaneStore) ArchiveSuggestions(plane string, owner AssetOwnerScope, limit int) (*AssetArchiveSuggestionList, error) {
	if !validAssetPlane(plane) {
		return nil, fmt.Errorf("invalid asset plane %q", plane)
	}
	limit = clampOwnerSuggestionLimit(limit)
	union, err := s.itemUnion(plane)
	if err != nil {
		return nil, err
	}
	args := []any{}
	scopePred := appendOwnerScopePredicate("r.owner_scope_id", owner, &args)
	args = append(args, limit)
	query := fmt.Sprintf(`
SELECT q.ref_id, q.kind, q.name, q.last_seen
FROM (%s) q
JOIN asset_refs r ON r.id = q.ref_id
WHERE q.status <> 'deleted'
  AND r.merged_into_ref_id IS NULL
  AND r.archived_at IS NULL
  AND %s
  AND %s
ORDER BY q.last_seen ASC NULLS FIRST, q.ref_id ASC
LIMIT $%d`, union, scopePred, assetStalePredicateSQL("q.last_seen"), len(args))
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &AssetArchiveSuggestionList{ThresholdDays: AssetFreshnessStaleDays, Items: make([]AssetArchiveSuggestion, 0)}
	for rows.Next() {
		var item AssetArchiveSuggestion
		var lastSeen sql.NullTime
		if err := rows.Scan(&item.RefID, &item.Kind, &item.Name, &lastSeen); err != nil {
			return nil, err
		}
		item.LastSeen = nullTimePtr(lastSeen)
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// ArchiveSuggestions lists unarchived external assets whose last_seen is
// older than the stale threshold, oldest first. It is read-only.
func (s *AssetStore) ArchiveSuggestions(owner AssetOwnerScope, limit int) (*AssetArchiveSuggestionList, error) {
	limit = clampOwnerSuggestionLimit(limit)
	args := []any{}
	scopePred := appendOwnerScopePredicate("r.owner_scope_id", owner, &args)
	args = append(args, limit)
	query := fmt.Sprintf(`
SELECT a.id, a.type,
       COALESCE(NULLIF(a.domain, ''), NULLIF(a.url, ''), NULLIF(a.ip, ''), a.root_domain, ''),
       a.last_seen
FROM assets a
JOIN asset_refs r ON r.plane = 'external' AND r.local_id = a.id
WHERE COALESCE(a.quality, 'ok') = 'ok'
  AND r.merged_into_ref_id IS NULL
  AND r.archived_at IS NULL
  AND %s
  AND %s
ORDER BY a.last_seen ASC, a.id ASC
LIMIT $%d`, scopePred, assetStalePredicateSQL("a.last_seen"), len(args))
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &AssetArchiveSuggestionList{ThresholdDays: AssetFreshnessStaleDays, Items: make([]AssetArchiveSuggestion, 0)}
	for rows.Next() {
		var item AssetArchiveSuggestion
		var lastSeen sql.NullTime
		if err := rows.Scan(&item.AssetID, &item.Kind, &item.Name, &lastSeen); err != nil {
			return nil, err
		}
		item.LastSeen = nullTimePtr(lastSeen)
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// NormalizeArchiveReason validates the reason for an archive action. Archiving
// requires a non-empty reason; restoring may omit it.
func ValidateArchiveReason(archived bool, raw string) (string, error) {
	reason := strings.TrimSpace(raw)
	if archived && reason == "" {
		return "", fmt.Errorf("reason_required")
	}
	if len([]rune(reason)) > 500 {
		return "", fmt.Errorf("reason_too_long")
	}
	return reason, nil
}
