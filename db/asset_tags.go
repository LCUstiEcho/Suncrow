package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	AssetTagMaxPerAsset = 20
	AssetTagMaxRunes    = 32
)

var (
	ErrInvalidAssetTags = errors.New("invalid_tags")
	ErrInvalidAssetTag  = errors.New("invalid_tag")
)

// NormalizeAssetTagList validates and normalizes a full tag replacement.
// Tags are trimmed, deduplicated case-insensitively (first spelling wins) and
// capped at AssetTagMaxPerAsset entries of AssetTagMaxRunes runes.
func NormalizeAssetTagList(tags []string) ([]string, error) {
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > AssetTagMaxRunes {
			return nil, fmt.Errorf("%w: tag exceeds %d characters", ErrInvalidAssetTags, AssetTagMaxRunes)
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
	}
	if len(out) > AssetTagMaxPerAsset {
		return nil, fmt.Errorf("%w: at most %d tags are allowed", ErrInvalidAssetTags, AssetTagMaxPerAsset)
	}
	return out, nil
}

// ApplyAssetTagChanges applies add/remove edits onto the stored tag set.
// Historical tags are preserved verbatim; only the final set is validated.
func ApplyAssetTagChanges(current, add, remove []string) ([]string, error) {
	removeSet := make(map[string]bool, len(remove))
	for _, raw := range remove {
		if key := strings.ToLower(strings.TrimSpace(raw)); key != "" {
			removeSet[key] = true
		}
	}
	out := make([]string, 0, len(current)+len(add))
	seen := make(map[string]bool, len(current)+len(add))
	for _, raw := range current {
		key := strings.ToLower(strings.TrimSpace(raw))
		if key == "" || removeSet[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, raw)
	}
	for _, raw := range add {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > AssetTagMaxRunes {
			return nil, fmt.Errorf("%w: tag exceeds %d characters", ErrInvalidAssetTags, AssetTagMaxRunes)
		}
		key := strings.ToLower(tag)
		if removeSet[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
	}
	if len(out) > AssetTagMaxPerAsset {
		return nil, fmt.Errorf("%w: at most %d tags are allowed", ErrInvalidAssetTags, AssetTagMaxPerAsset)
	}
	return out, nil
}

// ValidateAssetTagFilter validates a list/export tag filter value.
func ValidateAssetTagFilter(raw string) (string, error) {
	tag := strings.TrimSpace(raw)
	if tag == "" {
		return "", nil
	}
	if utf8.RuneCountInString(tag) > AssetTagMaxRunes {
		return "", fmt.Errorf("%w: tag exceeds %d characters", ErrInvalidAssetTag, AssetTagMaxRunes)
	}
	return tag, nil
}

func sameAssetTagSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// externalAssetRefForAudit resolves the external adapter ref of an asset.
func externalAssetRefForAudit(tx *sql.Tx, assetID int64) (int64, *int64, error) {
	var refID, scopeID int64
	err := tx.QueryRow(`SELECT id, owner_scope_id FROM asset_refs WHERE plane='external' AND local_id=$1 ORDER BY id LIMIT 1`, assetID).Scan(&refID, &scopeID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	return refID, &scopeID, nil
}

func writeAssetTagsAuditTx(tx *sql.Tx, action, actor string, refID int64, scopeID *int64, detail map[string]any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	var entity any
	if refID > 0 {
		entity = refID
	}
	if _, err := tx.Exec(`
		INSERT INTO asset_scope_audit(entity_ref_id, action, from_owner_scope_id, to_owner_scope_id, actor, detail)
		VALUES ($1, $2, $3, $3, $4, $5::jsonb)`, entity, action, scopeID, actor, string(raw)); err != nil {
		return err
	}
	return nil
}

// UpdateAssetTags replaces the operator-managed tags of one external asset and
// records the before/after set in asset_scope_audit (action asset_tags).
func (s *AssetStore) UpdateAssetTags(assetID int64, tags []string, actor string) (*Asset, error) {
	normalized, err := NormalizeAssetTagList(tags)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var rawTags sql.NullString
	if err := tx.QueryRow(`SELECT COALESCE(tags,'{}')::text FROM assets WHERE id=$1 FOR UPDATE`, assetID).Scan(&rawTags); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetNotFound
		}
		return nil, err
	}
	current := parsePGTextArray(rawTags.String)
	if !sameAssetTagSet(current, normalized) {
		if _, err := tx.Exec(`UPDATE assets SET tags=$1::text[], updated_at=now() WHERE id=$2`, marshalStringArray(normalized), assetID); err != nil {
			return nil, err
		}
		refID, scopeID, err := externalAssetRefForAudit(tx, assetID)
		if err != nil {
			return nil, err
		}
		if err := writeAssetTagsAuditTx(tx, "asset_tags", actor, refID, scopeID, map[string]any{
			"asset_id": assetID, "before": current, "after": normalized,
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	items, err := s.GetByIDs([]int64{assetID})
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrAssetNotFound
	}
	return items[0], nil
}

// ChangeAssetTags applies add/remove edits to one external asset.
func (s *AssetStore) ChangeAssetTags(assetID int64, add, remove []string, actor string) (*Asset, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var rawTags sql.NullString
	if err := tx.QueryRow(`SELECT COALESCE(tags,'{}')::text FROM assets WHERE id=$1 FOR UPDATE`, assetID).Scan(&rawTags); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetNotFound
		}
		return nil, err
	}
	current := parsePGTextArray(rawTags.String)
	next, err := ApplyAssetTagChanges(current, add, remove)
	if err != nil {
		return nil, err
	}
	if !sameAssetTagSet(current, next) {
		if _, err := tx.Exec(`UPDATE assets SET tags=$1::text[], updated_at=now() WHERE id=$2`, marshalStringArray(next), assetID); err != nil {
			return nil, err
		}
		refID, scopeID, err := externalAssetRefForAudit(tx, assetID)
		if err != nil {
			return nil, err
		}
		if err := writeAssetTagsAuditTx(tx, "asset_tags", actor, refID, scopeID, map[string]any{
			"asset_id": assetID, "before": current, "after": next, "add": add, "remove": remove,
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	items, err := s.GetByIDs([]int64{assetID})
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrAssetNotFound
	}
	return items[0], nil
}

// ExternalAssetScopeID returns the owner scope of the external adapter ref for
// an asset id. ok is false when no ref exists.
func (s *AssetStore) ExternalAssetScopeID(assetID int64) (scopeID int64, ok bool, err error) {
	err = s.db.QueryRow(`SELECT owner_scope_id FROM asset_refs WHERE plane='external' AND local_id=$1 ORDER BY id LIMIT 1`, assetID).Scan(&scopeID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return scopeID, true, nil
}

// OwnerScopeByID exposes owner-scope lookup for per-item authorization.
func (s *AssetPlaneStore) OwnerScopeByID(id int64) (AssetOwnerScope, error) {
	return s.ownerScopeByID(id)
}

// ChangeRefTags applies add/remove edits to one intranet/cloud ref and records
// the before/after set in asset_scope_audit (action asset_plane_tags).
func (s *AssetPlaneStore) ChangeRefTags(plane string, currentOwner AssetOwnerScope, refID int64, add, remove []string, actor string) ([]string, error) {
	if !validAssetPlane(plane) {
		return nil, fmt.Errorf("invalid asset plane %q", plane)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var ownerScopeID int64
	var rawTags sql.NullString
	if err := tx.QueryRow(`SELECT owner_scope_id, COALESCE(tags,'{}')::text FROM asset_refs WHERE id=$1 AND plane=$2 FOR UPDATE`, refID, plane).Scan(&ownerScopeID, &rawTags); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetPlaneNotFound
		}
		return nil, err
	}
	args := []any{refID, plane}
	pred := appendOwnerScopePredicate("r.owner_scope_id", currentOwner, &args)
	var visible int
	err = tx.QueryRow(`SELECT 1 FROM asset_refs r WHERE r.id=$1 AND r.plane=$2 AND `+pred, args...).Scan(&visible)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetPlaneNotFound
	}
	if err != nil {
		return nil, err
	}
	current := parsePGTextArray(rawTags.String)
	next, err := ApplyAssetTagChanges(current, add, remove)
	if err != nil {
		return nil, err
	}
	if sameAssetTagSet(current, next) {
		return next, nil
	}
	if _, err := tx.Exec(`UPDATE asset_refs SET tags=$1::text[], updated_at=now() WHERE id=$2`, marshalStringArray(next), refID); err != nil {
		return nil, err
	}
	if err := writeAssetTagsAuditTx(tx, "asset_plane_tags", actor, refID, &ownerScopeID, map[string]any{
		"plane": plane, "before": current, "after": next, "add": add, "remove": remove,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return next, nil
}
