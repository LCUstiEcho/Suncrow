package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrAssetGapNotFound      = errors.New("asset collection gap not found")
	ErrAssetGapInvalid       = errors.New("invalid asset collection gap request")
	ErrAssetGapInvalidPlane  = errors.New("invalid asset collection gap plane")
	ErrAssetGapInvalidReason = errors.New("invalid asset collection gap reason")
	ErrAssetGapInvalidStatus = errors.New("invalid asset collection gap status")
	ErrAssetGapRefreshBusy   = errors.New("asset collection gap refresh is already running for this scope")
	ErrAssetGapSnoozeTooLong = errors.New("asset collection gap snooze exceeds 180 days")
	ErrAssetGapSnoozeInPast  = errors.New("asset collection gap snooze must end in the future")
)

const (
	AssetGapStatusOpen    = "open"
	AssetGapStatusSnoozed = "snoozed"
	AssetGapStatusClosed  = "closed"
)

type AssetCollectionGap struct {
	ID              int64      `json:"id"`
	OwnerScopeID    int64      `json:"owner_scope_id"`
	AssetRefID      *int64     `json:"asset_ref_id,omitempty"`
	SourceID        *int64     `json:"source_id,omitempty"`
	Plane           string     `json:"plane"`
	EntityKind      string     `json:"entity_kind"`
	EntityName      string     `json:"entity_name"`
	GapCode         string     `json:"gap_code"`
	TemplateVersion int        `json:"template_version"`
	MissingFields   []string   `json:"missing_fields"`
	ReasonCategory  string     `json:"reason_category"`
	SuggestedAction string     `json:"suggested_action"`
	Priority        int        `json:"priority"`
	Status          string     `json:"status"`
	AttemptCount    int        `json:"attempt_count"`
	LastAttemptAt   *time.Time `json:"last_attempt_at,omitempty"`
	FirstSeenAt     time.Time  `json:"first_seen_at"`
	LastSeenAt      time.Time  `json:"last_seen_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	SnoozedUntil    *time.Time `json:"snoozed_until,omitempty"`
	SnoozeReason    string     `json:"snooze_reason"`
	ClosedAt        *time.Time `json:"closed_at,omitempty"`
	CloseReason     string     `json:"close_reason"`
	CoveredBy       string     `json:"covered_by,omitempty"`
	Confidence      string     `json:"confidence,omitempty"`
	CoveredAt       *time.Time `json:"covered_at,omitempty"`
}

type AssetCollectionGapFilter struct {
	OwnerScopeID      int64
	CompanyScopesOnly bool
	AssetRefID        int64
	Plane             string
	Status            string
	Reason            string
	GapCode           string
	Suggested         string
	IncludeClosed     bool
	Limit             int
	Offset            int
}

type AssetCollectionGapPage struct {
	Items  []AssetCollectionGap `json:"items"`
	Total  int                  `json:"total"`
	Limit  int                  `json:"limit"`
	Offset int                  `json:"offset"`
	Counts map[string]int       `json:"counts"`
}

type AssetGapRefreshResult struct {
	Plane  string `json:"plane"`
	Open   int    `json:"open"`
	Closed int    `json:"closed"`
}

type AssetGapSnoozeInput struct {
	Reason       string
	SnoozedUntil time.Time
}

type CollectionGapStore struct{ db *DB }

func (d *DB) CollectionGaps() *CollectionGapStore {
	return &CollectionGapStore{db: d}
}

type detectedAssetGap struct {
	OwnerScopeID    int64
	AssetRefID      *int64
	SourceID        *int64
	Plane           string
	EntityKind      string
	EntityName      string
	GapCode         string
	TemplateVersion int
	MissingFields   []string
	Reason          string
	Action          string
	Priority        int
}

// Refresh recomputes the queue for one company (or all companies when
// companyID is zero) and one plane (or all planes when plane is empty).
// Existing snoozes survive until their deadline; gaps no longer detected are
// closed with history retained.
func (s *CollectionGapStore) Refresh(ctx context.Context, companyID int64, plane string) ([]AssetGapRefreshResult, error) {
	if plane != "" && plane != AssetPlaneExternal && plane != AssetPlaneIntranet && plane != AssetPlaneCloud {
		return nil, ErrAssetGapInvalidPlane
	}
	planes := []string{plane}
	if plane == "" {
		planes = []string{AssetPlaneExternal, AssetPlaneIntranet, AssetPlaneCloud}
	}
	var scopeID int64
	if companyID > 0 {
		scope, err := s.db.AssetPlanes().ResolveOwnerScope("", companyID, false)
		if errors.Is(err, ErrAssetOwnerScopeNotFound) {
			return []AssetGapRefreshResult{}, nil
		}
		if err != nil {
			return nil, err
		}
		scopeID = scope.ID
	}
	out := make([]AssetGapRefreshResult, 0, len(planes))
	for _, currentPlane := range planes {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		// Serialize the same company+plane even when manual and automatic
		// refreshes run in different server instances. A company-wide manual
		// refresh takes the global lock; scoped workers share it and serialize
		// only their own scope.
		globalKey := "asset-gap-refresh:global:" + currentPlane
		if scopeID == 0 {
			var locked bool
			if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1, 0))`, globalKey).Scan(&locked); err != nil {
				tx.Rollback()
				return nil, err
			}
			if !locked {
				tx.Rollback()
				return nil, ErrAssetGapRefreshBusy
			}
		} else {
			var locked bool
			if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock_shared(hashtextextended($1, 0))`, globalKey).Scan(&locked); err != nil {
				tx.Rollback()
				return nil, err
			}
			if !locked {
				tx.Rollback()
				return nil, ErrAssetGapRefreshBusy
			}
			scopeKey := fmt.Sprintf("asset-gap-refresh:scope:%d:%s", scopeID, currentPlane)
			if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1, 0))`, scopeKey).Scan(&locked); err != nil {
				tx.Rollback()
				return nil, err
			}
			if !locked {
				tx.Rollback()
				return nil, ErrAssetGapRefreshBusy
			}
		}
		detected, err := s.detectPlane(ctx, companyID, scopeID, currentPlane)
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		var scanStart time.Time
		if err := tx.QueryRowContext(ctx, `SELECT now()`).Scan(&scanStart); err != nil {
			tx.Rollback()
			return nil, err
		}
		for _, gap := range detected {
			if err := upsertDetectedGap(ctx, tx, gap); err != nil {
				tx.Rollback()
				return nil, err
			}
		}
		args := []any{currentPlane, scanStart}
		scopePredicate := ""
		if scopeID > 0 {
			args = append(args, scopeID)
			scopePredicate = fmt.Sprintf(" AND owner_scope_id=$%d", len(args))
		}
		result, err := tx.ExecContext(ctx, `
UPDATE asset_collection_gaps
SET status='closed', closed_at=now(), updated_at=now(),
    snoozed_until=NULL, snooze_reason='', close_reason='collection_condition_cleared'
WHERE plane=$1 AND status <> 'closed' AND last_seen_at < $2`+scopePredicate, args...)
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		closed, _ := result.RowsAffected()
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		resultPage, err := s.List(ctx, AssetCollectionGapFilter{
			OwnerScopeID: scopeID, Plane: currentPlane, Status: AssetGapStatusOpen, Limit: 1,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, AssetGapRefreshResult{
			Plane: currentPlane, Open: resultPage.Counts[AssetGapStatusOpen], Closed: int(closed),
		})
	}
	return out, nil
}

func upsertDetectedGap(ctx context.Context, tx *sql.Tx, gap detectedAssetGap) error {
	if gap.MissingFields == nil {
		gap.MissingFields = []string{}
	}
	rawFields, err := json.Marshal(gap.MissingFields)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO asset_collection_gaps(
    owner_scope_id, asset_ref_id, source_id, plane, entity_kind, entity_name, gap_code,
    template_version, missing_fields, reason_category, suggested_action, priority,
    status, attempt_count, last_attempt_at, first_seen_at, last_seen_at, updated_at
) VALUES(
    $1, $2, $3, $4, $5, $6, $7, $8,
    ARRAY(SELECT jsonb_array_elements_text($9::jsonb)), $10, $11, $12,
    'open', 1, now(), now(), now(), now()
)
ON CONFLICT (plane, owner_scope_id, COALESCE(asset_ref_id, 0), gap_code) DO UPDATE SET
    source_id=COALESCE(EXCLUDED.source_id, asset_collection_gaps.source_id),
    entity_kind=EXCLUDED.entity_kind,
    entity_name=EXCLUDED.entity_name,
    template_version=GREATEST(asset_collection_gaps.template_version, EXCLUDED.template_version),
    missing_fields=EXCLUDED.missing_fields,
    reason_category=EXCLUDED.reason_category,
    suggested_action=EXCLUDED.suggested_action,
    priority=EXCLUDED.priority,
    status=CASE
        WHEN asset_collection_gaps.status='snoozed'
             AND asset_collection_gaps.snoozed_until > now() THEN 'snoozed'
        ELSE 'open'
    END,
    snoozed_until=CASE
        WHEN asset_collection_gaps.status='snoozed'
             AND asset_collection_gaps.snoozed_until > now() THEN asset_collection_gaps.snoozed_until
        ELSE NULL
    END,
    snooze_reason=CASE
        WHEN asset_collection_gaps.status='snoozed'
             AND asset_collection_gaps.snoozed_until > now() THEN asset_collection_gaps.snooze_reason
        ELSE ''
    END,
    closed_at=NULL, close_reason='',
    attempt_count=asset_collection_gaps.attempt_count + 1,
    last_attempt_at=now(),
    last_seen_at=now(), updated_at=now()`,
		gap.OwnerScopeID, gap.AssetRefID, gap.SourceID, gap.Plane, gap.EntityKind, gap.EntityName,
		gap.GapCode, gap.TemplateVersion, string(rawFields), gap.Reason, gap.Action, gap.Priority,
	)
	return err
}

func (s *CollectionGapStore) detectPlane(ctx context.Context, companyID, scopeID int64, plane string) ([]detectedAssetGap, error) {
	out, err := s.detectPlaneAssets(ctx, companyID, scopeID, plane)
	if err != nil {
		return nil, err
	}
	sourceGaps, err := s.detectSourceGaps(ctx, companyID, scopeID, plane)
	if err != nil {
		return nil, err
	}
	out = append(out, sourceGaps...)
	authGaps, err := s.detectAuthorizationGaps(ctx, companyID, scopeID, plane)
	if err != nil {
		return nil, err
	}
	out = append(out, authGaps...)
	return out, nil
}

func (s *CollectionGapStore) detectPlaneAssets(ctx context.Context, companyID, scopeID int64, plane string) ([]detectedAssetGap, error) {
	switch plane {
	case AssetPlaneExternal:
		return s.detectExternalAssetGaps(ctx, companyID, scopeID)
	case AssetPlaneIntranet, AssetPlaneCloud:
		return s.detectDirectoryPlaneGaps(ctx, companyID, scopeID, plane)
	default:
		return nil, ErrAssetGapInvalidPlane
	}
}

func (s *CollectionGapStore) detectExternalAssetGaps(ctx context.Context, companyID, scopeID int64) ([]detectedAssetGap, error) {
	scopeCondition := `($2::bigint=0 OR s.id=$2::bigint) AND ($1::bigint=0 OR s.company_id=$1::bigint)`
	args := []any{companyID, scopeID}
	out := []detectedAssetGap{}
	appendQuery := func(query string, mapRow func(scanner interface{ Scan(...any) error }) (detectedAssetGap, error)) error {
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			gap, err := mapRow(rows)
			if err != nil {
				return err
			}
			if gap.MissingFields == nil {
				gap.MissingFields = []string{}
			}
			out = append(out, gap)
		}
		return rows.Err()
	}
	baseFrom := `
FROM assets a
JOIN asset_refs r ON r.plane='external' AND r.local_id=a.id AND r.kind=a.type
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
WHERE r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
  AND ` + scopeCondition
	entityName := `COALESCE(NULLIF(a.domain,''), NULLIF(a.root_domain,''), NULLIF(a.ip,''), NULLIF(a.url,''), NULLIF(r.display_name,''), r.ref_key)`

	if err := appendQuery(`
SELECT r.owner_scope_id, r.id, a.type, `+entityName+`
`+baseFrom+` AND COALESCE(a.quality,'ok')='suspicious'`, func(row interface{ Scan(...any) error }) (detectedAssetGap, error) {
		var gap detectedAssetGap
		err := row.Scan(&gap.OwnerScopeID, &gap.AssetRefID, &gap.EntityKind, &gap.EntityName)
		gap.Plane, gap.GapCode, gap.Reason, gap.Action = AssetPlaneExternal, "quality_suspicious", "needs_manual_confirmation", "manual_fix"
		gap.TemplateVersion, gap.Priority = 1, 80
		return gap, err
	}); err != nil {
		return nil, err
	}

	if err := appendQuery(`
SELECT r.owner_scope_id, r.id, a.type, `+entityName+`,
       CASE WHEN a.screenshot_artifact_id IS NOT NULL THEN 'screenshot_artifact_invalid' ELSE 'screenshot_unavailable' END,
       CASE WHEN a.screenshot_artifact_id IS NOT NULL OR COALESCE(a.screenshot_skip_reason,'')<>''
                              OR a.screenshot_attempts>=3 THEN 'collection_failed' ELSE 'not_collected' END
`+baseFrom+`
  AND a.type='service' AND a.service_type='http'
  AND (
      (a.screenshot_artifact_id IS NOT NULL AND NOT EXISTS (
          SELECT 1 FROM scan_artifacts sa WHERE sa.id=a.screenshot_artifact_id AND sa.size_bytes>0
      ))
      OR (a.screenshot_artifact_id IS NULL AND COALESCE(a.status_code,0)<>204 AND (
          COALESCE(a.screenshot_skip_reason,'')<>''
          OR (a.screenshot_attempts>=3 AND COALESCE(a.status_code,0) NOT BETWEEN 200 AND 299)
      ))
  )`, func(row interface{ Scan(...any) error }) (detectedAssetGap, error) {
		var gap detectedAssetGap
		var code string
		err := row.Scan(&gap.OwnerScopeID, &gap.AssetRefID, &gap.EntityKind, &gap.EntityName, &code, &gap.Reason)
		gap.Plane, gap.GapCode, gap.Action, gap.TemplateVersion, gap.Priority = AssetPlaneExternal, code, "rescan", 1, 75
		gap.MissingFields = []string{"screenshot"}
		return gap, err
	}); err != nil {
		return nil, err
	}

	if err := appendQuery(`
SELECT r.owner_scope_id, r.id, a.type, `+entityName+`,
       CASE WHEN a.probe_attempts>=3 THEN 'collection_failed' ELSE 'not_collected' END
`+baseFrom+`
  AND a.type IN ('app','service','endpoint')
  AND COALESCE(a.url,'') ~* '^https?://'
  AND (
      a.status_code IS NULL
      OR NOT EXISTS (SELECT 1 FROM asset_http_details h WHERE h.asset_id=a.id)
  )`, func(row interface{ Scan(...any) error }) (detectedAssetGap, error) {
		var gap detectedAssetGap
		err := row.Scan(&gap.OwnerScopeID, &gap.AssetRefID, &gap.EntityKind, &gap.EntityName, &gap.Reason)
		gap.Plane, gap.GapCode, gap.Action, gap.TemplateVersion, gap.Priority = AssetPlaneExternal, "http_details_missing", "complete", 1, 65
		gap.MissingFields = []string{"http_details"}
		return gap, err
	}); err != nil {
		return nil, err
	}

	if err := appendQuery(`
SELECT r.owner_scope_id, r.id, a.type, `+entityName+`
`+baseFrom+`
  AND COALESCE(a.url,'') ILIKE 'https://%'
  AND NOT EXISTS (SELECT 1 FROM asset_certificates c WHERE c.asset_id=a.id)`, func(row interface{ Scan(...any) error }) (detectedAssetGap, error) {
		var gap detectedAssetGap
		err := row.Scan(&gap.OwnerScopeID, &gap.AssetRefID, &gap.EntityKind, &gap.EntityName)
		gap.Plane, gap.GapCode, gap.Reason, gap.Action = AssetPlaneExternal, "tls_certificate_missing", "not_collected", "complete"
		gap.TemplateVersion, gap.Priority, gap.MissingFields = 1, 55, []string{"certificate"}
		return gap, err
	}); err != nil {
		return nil, err
	}

	if err := appendQuery(`
SELECT r.owner_scope_id, r.id, a.type, `+entityName+`
`+baseFrom+`
  AND COALESCE(a.domain,'')='' AND COALESCE(a.root_domain,'')=''
  AND COALESCE(a.ip,'')='' AND COALESCE(a.url,'')=''`, func(row interface{ Scan(...any) error }) (detectedAssetGap, error) {
		var gap detectedAssetGap
		err := row.Scan(&gap.OwnerScopeID, &gap.AssetRefID, &gap.EntityKind, &gap.EntityName)
		gap.Plane, gap.GapCode, gap.Reason, gap.Action = AssetPlaneExternal, "identity_missing", "not_collected", "complete"
		gap.TemplateVersion, gap.Priority, gap.MissingFields = 1, 95, []string{"identity"}
		return gap, err
	}); err != nil {
		return nil, err
	}

	if err := appendQuery(`
SELECT r.owner_scope_id, r.id, a.type, `+entityName+`
`+baseFrom+` AND `+assetStalePredicateSQL("r.last_seen"), func(row interface{ Scan(...any) error }) (detectedAssetGap, error) {
		var gap detectedAssetGap
		err := row.Scan(&gap.OwnerScopeID, &gap.AssetRefID, &gap.EntityKind, &gap.EntityName)
		gap.Plane, gap.GapCode, gap.Reason, gap.Action = AssetPlaneExternal, "asset_stale", "expired", "rescan"
		gap.TemplateVersion, gap.Priority, gap.MissingFields = 1, 60, []string{"freshness"}
		return gap, err
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *CollectionGapStore) detectDirectoryPlaneGaps(ctx context.Context, companyID, scopeID int64, plane string) ([]detectedAssetGap, error) {
	union, err := s.db.AssetPlanes().itemUnion(plane)
	if err != nil {
		return nil, err
	}
	args := []any{companyID, scopeID}
	scopeCondition := `($1::bigint=0 OR s.company_id=$1::bigint) AND ($2::bigint=0 OR q.owner_scope_id=$2::bigint)`
	rows, err := s.db.QueryContext(ctx, `
SELECT q.owner_scope_id, q.ref_id, q.kind, q.name, q.missing_json, r.last_seen
FROM (`+union+`) q
JOIN asset_refs r ON r.id=q.ref_id
JOIN asset_owner_scopes s ON s.id=q.owner_scope_id
WHERE q.status <> 'deleted' AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
  AND `+scopeCondition, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []detectedAssetGap{}
	now := time.Now()
	for rows.Next() {
		var gap detectedAssetGap
		var missingJSON string
		var lastSeen sql.NullTime
		if err := rows.Scan(&gap.OwnerScopeID, &gap.AssetRefID, &gap.EntityKind, &gap.EntityName, &missingJSON, &lastSeen); err != nil {
			return nil, err
		}
		gap.Plane, gap.TemplateVersion = plane, 1
		missing := decodeJSONStringArray(missingJSON)
		if len(missing) > 0 {
			gap.GapCode = "missing_fields"
			gap.MissingFields = missing
			gap.Reason, gap.Action = "not_collected", "complete"
			if missingNeedsManualConfirmation(missing) {
				gap.Reason, gap.Action = "needs_manual_confirmation", "manual_fix"
			}
			gap.Priority = 55
			if len(missing) > 2 {
				gap.Priority = 72
			}
			out = append(out, gap)
		}
		refID := *gap.AssetRefID
		if !lastSeen.Valid || now.Sub(lastSeen.Time) >= AssetFreshnessStaleDays*24*time.Hour {
			stale := gap
			stale.GapCode = "asset_stale"
			stale.MissingFields = []string{"freshness"}
			stale.Reason, stale.Action, stale.Priority = "expired", "rescan", 60
			stale.AssetRefID = &refID
			out = append(out, stale)
		}
	}
	return out, rows.Err()
}

func missingNeedsManualConfirmation(fields []string) bool {
	for _, field := range fields {
		lower := strings.ToLower(field)
		if strings.Contains(lower, "owner") || strings.Contains(lower, "critical") ||
			strings.Contains(lower, "business") || strings.Contains(lower, "account_enabled") {
			return true
		}
	}
	return false
}

func (s *CollectionGapStore) detectSourceGaps(ctx context.Context, companyID, scopeID int64, plane string) ([]detectedAssetGap, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT src.id, src.owner_scope_id, src.source_kind, COALESCE(NULLIF(src.name,''), src.source_kind),
       src.enabled, src.status, COALESCE(src.last_error,''), src.last_success_at, src.stale_after
FROM asset_plane_sources src
JOIN asset_owner_scopes os ON os.id=src.owner_scope_id
WHERE src.plane=$3
  AND ($1::bigint=0 OR os.company_id=$1::bigint)
  AND ($2::bigint=0 OR src.owner_scope_id=$2::bigint)`, companyID, scopeID, plane)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []detectedAssetGap{}
	for rows.Next() {
		var sourceID int64
		var ownerScopeID int64
		var sourceKind, name, status, lastError string
		var enabled bool
		var lastSuccess, staleAfter sql.NullTime
		if err := rows.Scan(&sourceID, &ownerScopeID, &sourceKind, &name, &enabled, &status, &lastError, &lastSuccess, &staleAfter); err != nil {
			return nil, err
		}
		gap := detectedAssetGap{
			OwnerScopeID: ownerScopeID, SourceID: &sourceID, Plane: plane, EntityKind: "source", EntityName: name,
			TemplateVersion: 1, MissingFields: []string{}, Priority: 70,
		}
		switch {
		case !enabled:
			gap.GapCode, gap.Reason, gap.Action, gap.Priority = fmt.Sprintf("source_disabled:%d", sourceID), "source_disabled", "resync", 78
		case status == "error" || strings.TrimSpace(lastError) != "":
			gap.GapCode, gap.Reason, gap.Action, gap.Priority = fmt.Sprintf("source_error:%d", sourceID), "collection_failed", "resync", 88
		case !lastSuccess.Valid:
			gap.GapCode, gap.Reason, gap.Action, gap.Priority = fmt.Sprintf("source_not_synced:%d", sourceID), "not_collected", "resync", 72
		case staleAfter.Valid && staleAfter.Time.Before(time.Now()):
			gap.GapCode, gap.Reason, gap.Action, gap.Priority = fmt.Sprintf("source_stale:%d", sourceID), "expired", "resync", 65
		default:
			continue
		}
		out = append(out, gap)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	capabilityGaps, err := s.detectUnsupportedCapabilityGaps(ctx, companyID, scopeID, plane)
	if err != nil {
		return nil, err
	}
	return append(out, capabilityGaps...), nil
}

func (s *CollectionGapStore) detectUnsupportedCapabilityGaps(ctx context.Context, companyID, scopeID int64, plane string) ([]detectedAssetGap, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT src.id, src.owner_scope_id, COALESCE(NULLIF(src.name,''), src.source_kind),
       cap.capability_key, COALESCE(cap.last_error,'')
FROM asset_plane_capabilities cap
JOIN asset_plane_sources src ON src.id=cap.source_id
JOIN asset_owner_scopes os ON os.id=src.owner_scope_id
WHERE src.plane=$3 AND cap.state='unsupported'
  AND ($1::bigint=0 OR os.company_id=$1::bigint)
  AND ($2::bigint=0 OR src.owner_scope_id=$2::bigint)`, companyID, scopeID, plane)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []detectedAssetGap{}
	for rows.Next() {
		var sourceID, ownerScopeID int64
		var name, capabilityKey, detail string
		if err := rows.Scan(&sourceID, &ownerScopeID, &name, &capabilityKey, &detail); err != nil {
			return nil, err
		}
		out = append(out, detectedAssetGap{
			OwnerScopeID: ownerScopeID, SourceID: &sourceID, Plane: plane,
			EntityKind: "source_capability", EntityName: name + " · " + capabilityKey,
			GapCode:         fmt.Sprintf("source_capability_unsupported:%d:%s", sourceID, capabilityKey),
			TemplateVersion: 1, MissingFields: []string{capabilityKey},
			Reason: "source_unsupported", Action: "manual_fix", Priority: 45,
		})
	}
	return out, rows.Err()
}

func (s *CollectionGapStore) detectAuthorizationGaps(ctx context.Context, companyID, scopeID int64, plane string) ([]detectedAssetGap, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT os.id, COALESCE(c.name, 'Company #' || os.company_id::text),
       EXISTS (
           SELECT 1 FROM company_authorizations a
           WHERE a.company_id=os.company_id AND a.status='active'
             AND a.starts_at <= now() AND a.ends_at > now()
       )
FROM asset_owner_scopes os
JOIN companies c ON c.id=os.company_id
WHERE os.kind='company'
  AND ($1::bigint=0 OR os.company_id=$1::bigint)
  AND ($2::bigint=0 OR os.id=$2::bigint)`, companyID, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []detectedAssetGap{}
	for rows.Next() {
		var ownerScopeID int64
		var name string
		var authorized bool
		if err := rows.Scan(&ownerScopeID, &name, &authorized); err != nil {
			return nil, err
		}
		if authorized {
			continue
		}
		out = append(out, detectedAssetGap{
			OwnerScopeID: ownerScopeID, Plane: plane, EntityKind: "company", EntityName: name,
			GapCode: "authorization_missing", TemplateVersion: 1, MissingFields: []string{"authorization"},
			Reason: "no_permission", Action: "authorize", Priority: 95,
		})
	}
	return out, rows.Err()
}

func (s *CollectionGapStore) List(ctx context.Context, filter AssetCollectionGapFilter) (*AssetCollectionGapPage, error) {
	if filter.Plane != "" && filter.Plane != AssetPlaneExternal && filter.Plane != AssetPlaneIntranet && filter.Plane != AssetPlaneCloud {
		return nil, ErrAssetGapInvalidPlane
	}
	if filter.Status != "" && filter.Status != AssetGapStatusOpen &&
		filter.Status != AssetGapStatusSnoozed && filter.Status != AssetGapStatusClosed {
		return nil, ErrAssetGapInvalidStatus
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	if _, err := s.db.ExecContext(ctx, `
UPDATE asset_collection_gaps
SET status='open', snoozed_until=NULL, snooze_reason='', updated_at=now()
WHERE status='snoozed' AND snoozed_until IS NOT NULL AND snoozed_until <= now()`); err != nil {
		return nil, err
	}
	conds := []string{"1=1"}
	args := []any{}
	add := func(value any, condition string) {
		args = append(args, value)
		conds = append(conds, fmt.Sprintf(condition, len(args)))
	}
	if filter.OwnerScopeID > 0 {
		add(filter.OwnerScopeID, "g.owner_scope_id=$%d")
	} else if filter.OwnerScopeID < 0 {
		conds = append(conds, "FALSE")
	}
	if filter.CompanyScopesOnly {
		conds = append(conds, "g.owner_scope_id IN (SELECT id FROM asset_owner_scopes WHERE kind='company')")
	}
	if filter.AssetRefID > 0 {
		add(filter.AssetRefID, "g.asset_ref_id=$%d")
	}
	if filter.Plane != "" {
		add(filter.Plane, "g.plane=$%d")
	}
	if filter.Status != "" {
		add(filter.Status, "g.status=$%d")
	} else if !filter.IncludeClosed {
		conds = append(conds, "(g.status <> 'closed' OR (g.status='snoozed' AND g.snoozed_until <= now()))")
	}
	if filter.Reason != "" {
		add(filter.Reason, "g.reason_category=$%d")
	}
	if filter.GapCode != "" {
		add(filter.GapCode, "g.gap_code=$%d")
	}
	if filter.Suggested != "" {
		add(filter.Suggested, "g.suggested_action=$%d")
	}
	where := " WHERE " + strings.Join(conds, " AND ")
	from := ` FROM asset_collection_gaps g`
	base := from + where
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+base, args...).Scan(&total); err != nil {
		return nil, err
	}
	pageArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)
	rows, err := s.db.QueryContext(ctx, `
SELECT g.id, g.owner_scope_id, g.asset_ref_id, g.source_id, g.plane, g.entity_kind, g.entity_name, g.gap_code,
       g.template_version, COALESCE(array_to_json(g.missing_fields)::text,'[]'), g.reason_category,
       g.suggested_action, g.priority, g.status, g.attempt_count, g.last_attempt_at, g.first_seen_at,
       g.last_seen_at, g.updated_at, g.snoozed_until, g.snooze_reason, g.closed_at, g.close_reason,
       COALESCE(prov.source_kind,''), COALESCE(prov.confidence,''), prov.retrieved_at`+
		from+gapProvenanceJoin+where+fmt.Sprintf(` ORDER BY
       CASE g.status WHEN 'open' THEN 0 WHEN 'snoozed' THEN 1 ELSE 2 END,
       g.priority DESC, g.last_seen_at DESC, g.id DESC
       LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2), pageArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AssetCollectionGap{}
	for rows.Next() {
		var item AssetCollectionGap
		var fieldsJSON string
		if err := rows.Scan(
			&item.ID, &item.OwnerScopeID, &item.AssetRefID, &item.SourceID, &item.Plane, &item.EntityKind,
			&item.EntityName, &item.GapCode, &item.TemplateVersion, &fieldsJSON,
			&item.ReasonCategory, &item.SuggestedAction, &item.Priority, &item.Status,
			&item.AttemptCount, &item.LastAttemptAt, &item.FirstSeenAt, &item.LastSeenAt,
			&item.UpdatedAt, &item.SnoozedUntil, &item.SnoozeReason, &item.ClosedAt, &item.CloseReason,
			&item.CoveredBy, &item.Confidence, &item.CoveredAt,
		); err != nil {
			return nil, err
		}
		item.MissingFields = decodeJSONStringArray(fieldsJSON)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	countRows, err := s.db.QueryContext(ctx, `SELECT g.status, count(*)`+base+` GROUP BY g.status`, args...)
	if err != nil {
		return nil, err
	}
	defer countRows.Close()
	counts := map[string]int{AssetGapStatusOpen: 0, AssetGapStatusSnoozed: 0, AssetGapStatusClosed: 0}
	for countRows.Next() {
		var status string
		var count int
		if err := countRows.Scan(&status, &count); err != nil {
			return nil, err
		}
		counts[status] = count
	}
	return &AssetCollectionGapPage{Items: items, Total: total, Limit: filter.Limit, Offset: filter.Offset, Counts: counts}, countRows.Err()
}

func (s *CollectionGapStore) Snooze(ctx context.Context, id int64, input AssetGapSnoozeInput) (*AssetCollectionGap, error) {
	if id <= 0 || strings.TrimSpace(input.Reason) == "" {
		return nil, ErrAssetGapInvalid
	}
	now := time.Now()
	if !input.SnoozedUntil.After(now) {
		return nil, ErrAssetGapSnoozeInPast
	}
	if input.SnoozedUntil.After(now.Add(180 * 24 * time.Hour)) {
		return nil, ErrAssetGapSnoozeTooLong
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE asset_collection_gaps
SET status='snoozed', snoozed_until=$2, snooze_reason=$3, updated_at=now(), closed_at=NULL
WHERE id=$1 AND status <> 'closed'`, id, input.SnoozedUntil, strings.TrimSpace(input.Reason))
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrAssetGapNotFound
	}
	return s.Get(ctx, id)
}

func (s *CollectionGapStore) Reopen(ctx context.Context, id int64) (*AssetCollectionGap, error) {
	result, err := s.db.ExecContext(ctx, `
UPDATE asset_collection_gaps
SET status='open', snoozed_until=NULL, snooze_reason='', closed_at=NULL, close_reason='', updated_at=now()
WHERE id=$1`, id)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrAssetGapNotFound
	}
	return s.Get(ctx, id)
}

// RecordAttempt records an explicit operator-triggered collection action. The
// queue row remains the same identity; only its attempt history advances.
func (s *CollectionGapStore) RecordAttempt(ctx context.Context, id int64) (*AssetCollectionGap, error) {
	result, err := s.db.ExecContext(ctx, `
UPDATE asset_collection_gaps
SET attempt_count=attempt_count+1, last_attempt_at=now(), updated_at=now()
WHERE id=$1 AND status <> 'closed'`, id)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrAssetGapNotFound
	}
	return s.Get(ctx, id)
}

func (s *CollectionGapStore) Get(ctx context.Context, id int64) (*AssetCollectionGap, error) {
	var item AssetCollectionGap
	var fieldsJSON string
	err := s.db.QueryRowContext(ctx, `
SELECT g.id, g.owner_scope_id, g.asset_ref_id, g.source_id, g.plane, g.entity_kind, g.entity_name, g.gap_code,
       g.template_version, COALESCE(array_to_json(g.missing_fields)::text,'[]'), g.reason_category,
       g.suggested_action, g.priority, g.status, g.attempt_count, g.last_attempt_at, g.first_seen_at,
       g.last_seen_at, g.updated_at, g.snoozed_until, g.snooze_reason, g.closed_at, g.close_reason,
       COALESCE(prov.source_kind,''), COALESCE(prov.confidence,''), prov.retrieved_at
FROM asset_collection_gaps g`+gapProvenanceJoin+` WHERE g.id=$1`, id).Scan(
		&item.ID, &item.OwnerScopeID, &item.AssetRefID, &item.SourceID, &item.Plane, &item.EntityKind,
		&item.EntityName, &item.GapCode, &item.TemplateVersion, &fieldsJSON,
		&item.ReasonCategory, &item.SuggestedAction, &item.Priority, &item.Status,
		&item.AttemptCount, &item.LastAttemptAt, &item.FirstSeenAt, &item.LastSeenAt,
		&item.UpdatedAt, &item.SnoozedUntil, &item.SnoozeReason, &item.ClosedAt, &item.CloseReason,
		&item.CoveredBy, &item.Confidence, &item.CoveredAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetGapNotFound
	}
	if err != nil {
		return nil, err
	}
	item.MissingFields = decodeJSONStringArray(fieldsJSON)
	return &item, nil
}

// gapProvenanceJoin resolves the most recent field-level source for the
// external asset behind a gap, so the queue can explain who last wrote data
// and how confident that source was instead of only saying a field is missing.
const gapProvenanceJoin = `
LEFT JOIN LATERAL (
    SELECT p.source_kind, p.confidence, p.retrieved_at
    FROM asset_refs r
    JOIN asset_provenance p ON p.asset_id = r.local_id
    WHERE r.plane = 'external' AND r.id = g.asset_ref_id AND r.local_id IS NOT NULL
    ORDER BY p.retrieved_at DESC
    LIMIT 1
) prov ON true`
