package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const assetRelationReviewReasonMaxRunes = 500

var (
	ErrAssetRelationNotFound             = errors.New("asset relation not found")
	ErrAssetRelationInvalidDecision      = errors.New("invalid decision")
	ErrAssetRelationReviewReasonRequired = errors.New("review reason required")
	ErrAssetRelationReviewReasonTooLong  = errors.New("review reason too long")
)

// AssetRelationReview is the result of a human confirm / reject verdict on one
// asset_relations row.
type AssetRelationReview struct {
	RelationID   int64      `json:"relation_id"`
	RelationKind string     `json:"relation_kind"`
	FromRefID    int64      `json:"from_ref_id"`
	ToRefID      int64      `json:"to_ref_id"`
	ReviewState  string     `json:"review_state"`
	ReviewedBy   string     `json:"reviewed_by,omitempty"`
	ReviewedAt   *time.Time `json:"reviewed_at,omitempty"`
	ReviewReason string     `json:"review_reason,omitempty"`
	ConfirmedAt  *time.Time `json:"confirmed_at,omitempty"`
}

// RelationOwnerScope resolves the owner scope that governs one relation. A
// missing relation or a dirty cross-scope relation is reported as not found so
// the HTTP layer can authorize the scope without leaking endpoint existence.
func (s *AssetPlaneStore) RelationOwnerScope(relationID int64) (*AssetOwnerScope, error) {
	if relationID <= 0 {
		return nil, ErrAssetRelationNotFound
	}
	var scopeID int64
	err := s.db.QueryRow(`
SELECT r.owner_scope_id
FROM asset_relations r
WHERE r.id = $1
  AND `+assetRelationPairInScopeSQL("r"), relationID).Scan(&scopeID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetRelationNotFound
	}
	if err != nil {
		return nil, err
	}
	scope, err := s.ownerScopeByID(scopeID)
	if errors.Is(err, ErrAssetOwnerScopeNotFound) {
		return nil, ErrAssetRelationNotFound
	}
	if err != nil {
		return nil, err
	}
	return &scope, nil
}

// ReviewRelation records a confirm or reject verdict for one relation inside
// the caller's owner scope. A relation outside the scope, or one whose
// endpoints disagree on owner scope, is reported as ErrAssetRelationNotFound
// so existence never leaks across scopes.
func (s *AssetPlaneStore) ReviewRelation(relationID int64, current AssetOwnerScope, decision, reason, actor string) (*AssetRelationReview, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != "confirm" && decision != "reject" {
		return nil, ErrAssetRelationInvalidDecision
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > assetRelationReviewReasonMaxRunes {
		return nil, ErrAssetRelationReviewReasonTooLong
	}
	if decision == "reject" && reason == "" {
		return nil, ErrAssetRelationReviewReasonRequired
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	args := []any{relationID}
	scopePred := appendOwnerScopePredicate("r.owner_scope_id", current, &args)
	var scopeID, fromRef, toRef int64
	var relationKind string
	err = tx.QueryRow(`SELECT r.owner_scope_id, r.from_ref_id, r.to_ref_id, r.relation_kind
FROM asset_relations r
WHERE r.id = $1
  AND `+scopePred+`
  AND `+assetRelationPairInScopeSQL("r")+`
FOR UPDATE`, args...).Scan(&scopeID, &fromRef, &toRef, &relationKind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetRelationNotFound
	}
	if err != nil {
		return nil, err
	}

	review := &AssetRelationReview{
		RelationID:   relationID,
		RelationKind: relationKind,
		FromRefID:    fromRef,
		ToRefID:      toRef,
	}
	var reviewedAt, confirmedAt sql.NullTime
	if decision == "confirm" {
		err = tx.QueryRow(`
UPDATE asset_relations
   SET review_state = 'confirmed',
       reviewed_by = $2,
       reviewed_at = now(),
       review_reason = $3,
       confirmed_at = COALESCE(confirmed_at, now()),
       updated_at = now()
 WHERE id = $1
RETURNING review_state, reviewed_by, reviewed_at, review_reason, confirmed_at`,
			relationID, actor, reason).Scan(&review.ReviewState, &review.ReviewedBy, &reviewedAt, &review.ReviewReason, &confirmedAt)
	} else {
		err = tx.QueryRow(`
UPDATE asset_relations
   SET review_state = 'rejected',
       reviewed_by = $2,
       reviewed_at = now(),
       review_reason = $3,
       confirmed_at = NULL,
       updated_at = now()
 WHERE id = $1
RETURNING review_state, reviewed_by, reviewed_at, review_reason, confirmed_at`,
			relationID, actor, reason).Scan(&review.ReviewState, &review.ReviewedBy, &reviewedAt, &review.ReviewReason, &confirmedAt)
	}
	if err != nil {
		return nil, err
	}
	review.ReviewedAt = nullTimePtr(reviewedAt)
	review.ConfirmedAt = nullTimePtr(confirmedAt)

	detail, err := json.Marshal(map[string]any{
		"relation_id":   relationID,
		"relation_kind": relationKind,
		"from_ref_id":   fromRef,
		"to_ref_id":     toRef,
		"decision":      decision,
		"reason":        reason,
		"review_state":  review.ReviewState,
	})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`
INSERT INTO asset_scope_audit(entity_ref_id, action, from_owner_scope_id, to_owner_scope_id, actor, detail)
VALUES ($1, 'asset_relation_review', $2, $2, $3, $4::jsonb)`,
		fromRef, scopeID, actor, string(detail)); err != nil {
		return nil, fmt.Errorf("write relation review audit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return review, nil
}
