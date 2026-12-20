package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CompanyDecisionSummary is the single company-page read model. Every block is
// computed in one database context and carries the same data version so the
// first screen and its drill-downs can invalidate together.
type CompanyDecisionSummary struct {
	CompanyID     int64                      `json:"company_id"`
	Days          int                        `json:"days"`
	Timezone      string                     `json:"timezone"`
	GeneratedAt   time.Time                  `json:"generated_at"`
	DataVersion   int64                      `json:"data_version"`
	PendingRisks  CompanyPendingRisksSummary `json:"pending_risks"`
	Coverage      CompanyCoverageSummary     `json:"coverage"`
	SourceHealth  CompanySourceHealthSummary `json:"source_health"`
	RecentChanges CompanyRecentChanges       `json:"recent_changes"`
}

type CompanyPendingRisksSummary struct {
	RiskMatches   CompanyRiskMatchSummary     `json:"risk_matches"`
	Findings      CompanyFindingRiskSummary   `json:"findings"`
	PriorityAsset CompanyPriorityAssetSummary `json:"priority_assets"`
}

type CompanyRiskMatchSummary struct {
	Active        int `json:"active"`
	PendingReview int `json:"pending_review"`
	InReview      int `json:"in_review"`
	Ignored       int `json:"ignored"`
	Closed        int `json:"closed"`
	Inactive      int `json:"inactive"`
	LinkedFinding int `json:"linked_finding"`
}

type CompanyFindingRiskSummary struct {
	HighCritical        int `json:"high_critical"`
	Critical            int `json:"critical"`
	High                int `json:"high"`
	PendingVerification int `json:"pending_verification"`
	PendingRetest       int `json:"pending_retest"`
}

type CompanyPriorityAssetSummary struct {
	Total        int  `json:"total"`
	Scored       int  `json:"scored"`
	CriticalHigh int  `json:"critical_high"`
	HasScores    bool `json:"has_scores"`
}

type CompanyCoverageSummary struct {
	Assets            CompanyAssetPlaneCounts `json:"assets"`
	Planes            CompanyAssetCoverageSet `json:"planes"`
	GapTotal          int                     `json:"gap_total"`
	Stale             CompanyAssetPlaneCounts `json:"stale"`
	Unassigned        CompanyAssetPlaneCounts `json:"unassigned"`
	ScreenshotInvalid int64                   `json:"screenshot_invalid"`
	ScreenshotPending int64                   `json:"screenshot_pending"`
	ProbeBackoff      int64                   `json:"probe_backoff"`
}

type CompanySourceHealthItem struct {
	Plane          string     `json:"plane"`
	SourceKind     string     `json:"source_kind"`
	Name           string     `json:"name"`
	Configured     bool       `json:"configured"`
	Enabled        bool       `json:"enabled"`
	Status         string     `json:"status"`
	LastAttemptAt  *time.Time `json:"last_attempt_at,omitempty"`
	LastSuccessAt  *time.Time `json:"last_success_at,omitempty"`
	NextSyncAt     *time.Time `json:"next_sync_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	CapabilityNote string     `json:"capability_note,omitempty"`
}

type CompanyAuthorizationHealth struct {
	Total   int  `json:"total"`
	Active  int  `json:"active"`
	Expired int  `json:"expired"`
	Revoked int  `json:"revoked"`
	Current bool `json:"current"`
}

type CompanySourceHealthSummary struct {
	Items          []CompanySourceHealthItem  `json:"items"`
	Counts         map[string]int             `json:"counts"`
	Authorizations CompanyAuthorizationHealth `json:"authorizations"`
	ScopeRuleCount int                        `json:"scope_rule_count"`
	ScopeReady     bool                       `json:"scope_ready"`
}

type CompanyRecentChanges struct {
	HasBaseline      bool                           `json:"has_baseline"`
	Reason           string                         `json:"reason,omitempty"`
	EarlierSnapshot  *time.Time                     `json:"earlier_snapshot,omitempty"`
	LaterSnapshot    *time.Time                     `json:"later_snapshot,omitempty"`
	AssetDelta       CompanyAssetPlaneCounts        `json:"asset_delta"`
	GapDelta         CompanyAssetPlaneCounts        `json:"gap_delta"`
	PriorityDelta    AssetPriorityBandBreakdown     `json:"priority_delta"`
	ChangedRelations []CompanyRelationDelta         `json:"changed_relations"`
	ChangedItems     []CompanySnapshotEntityChange  `json:"changed_items"`
	ChangeCounts     map[string]int                 `json:"change_counts"`
}

type CompanyRelationDelta struct {
	RelationKind string `json:"relation_kind"`
	State        string `json:"state"`
	Before       int    `json:"before"`
	After        int    `json:"after"`
	Delta        int    `json:"delta"`
}

type CompanySnapshotChangedEntity struct {
	RefID         int64    `json:"ref_id"`
	Plane         string   `json:"plane"`
	Name          string   `json:"name"`
	ChangeKind    string   `json:"change_kind"`
	MissingBefore []string `json:"missing_before,omitempty"`
	MissingAfter  []string `json:"missing_after,omitempty"`
}

// CurrentDataVersion returns the monotonic global mutation version.
func (d *DB) CurrentDataVersion(ctx context.Context) (int64, error) {
	var version int64
	err := d.QueryRowContext(ctx, `SELECT version FROM data_versions WHERE scope='global'`).Scan(&version)
	return version, err
}

// CompanyDecisionSummary returns all four first-screen blocks without asking
// the browser to combine or sum independent endpoints.
func (d *DB) CompanyDecisionSummary(ctx context.Context, companyID int64, days int) (*CompanyDecisionSummary, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("invalid company id")
	}
	if !validCompanyAssetAnalyticsDays(days) {
		return nil, fmt.Errorf("invalid analytics days")
	}
	for attempt := 0; attempt < 3; attempt++ {
		version, err := d.CurrentDataVersion(ctx)
		if err != nil {
			return nil, err
		}
		out, err := d.buildCompanyDecisionSummary(ctx, companyID, days)
		if err != nil {
			return nil, err
		}
		after, err := d.CurrentDataVersion(ctx)
		if err != nil {
			return nil, err
		}
		if after == version {
			out.DataVersion = version
			return out, nil
		}
	}
	return nil, fmt.Errorf("company summary could not obtain a stable data version")
}

func (d *DB) buildCompanyDecisionSummary(ctx context.Context, companyID int64, days int) (*CompanyDecisionSummary, error) {
	out := &CompanyDecisionSummary{
		CompanyID:   companyID,
		Days:        days,
		Timezone:    "UTC",
		GeneratedAt: time.Now().UTC(),
		Coverage: CompanyCoverageSummary{
			Planes: CompanyAssetCoverageSet{
				External: CompanyAssetCoverage{GapBasis: "quality_suspicious", ObservationTimeSource: "asset_provenance.retrieved_at"},
				Intranet: CompanyAssetCoverage{GapBasis: "has_missing", ObservationTimeSource: "asset_observations.last_seen"},
				Cloud:    CompanyAssetCoverage{GapBasis: "has_missing", ObservationTimeSource: "asset_observations.last_seen"},
			},
			Stale:      CompanyAssetPlaneCounts{},
			Unassigned: CompanyAssetPlaneCounts{},
		},
		SourceHealth: CompanySourceHealthSummary{
			Items:  []CompanySourceHealthItem{},
			Counts: map[string]int{},
		},
		RecentChanges: CompanyRecentChanges{
			ChangedRelations: []CompanyRelationDelta{},
			ChangedItems:     []CompanySnapshotEntityChange{},
			ChangeCounts:     map[string]int{},
		},
	}
	if err := d.fillCompanyPendingRisks(ctx, out); err != nil {
		return nil, err
	}
	if err := d.fillCompanyCoverage(ctx, out); err != nil {
		return nil, err
	}
	if err := d.fillCompanySourceHealth(ctx, out); err != nil {
		return nil, err
	}
	if err := d.fillCompanyRecentChanges(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DB) fillCompanyPendingRisks(ctx context.Context, out *CompanyDecisionSummary) error {
	risk := &out.PendingRisks.RiskMatches
	err := d.QueryRowContext(ctx, `
SELECT
  count(*) FILTER (WHERE m.active),
  count(*) FILTER (WHERE m.active AND m.triage_state='pending_review'),
  count(*) FILTER (WHERE m.active AND m.triage_state='in_review'),
  count(*) FILTER (WHERE m.active AND m.triage_state='ignored'),
  count(*) FILTER (WHERE m.active AND m.triage_state='closed'),
  count(*) FILTER (WHERE NOT m.active),
  count(*) FILTER (WHERE m.active AND EXISTS (
      SELECT 1 FROM risk_intel_finding_links l WHERE l.match_id=m.id
  ))
FROM risk_intel_matches m
JOIN asset_refs r ON r.id=m.asset_ref_id
JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
WHERE s.kind='company' AND s.company_id=$1`, out.CompanyID).Scan(
		&risk.Active, &risk.PendingReview, &risk.InReview, &risk.Ignored,
		&risk.Closed, &risk.Inactive, &risk.LinkedFinding,
	)
	if err != nil {
		return err
	}

	filter, err := d.applyAssetScope(FindingFilter{Company: fmt.Sprintf("%d", out.CompanyID)})
	if err != nil {
		return err
	}
	where, args := filter.where()
	const from = ` FROM findings f LEFT JOIN tasks t ON f.task_id=t.id`
	err = d.QueryRowContext(ctx, `SELECT
  count(*) FILTER (WHERE f.severity IN ('critical','high')),
  count(*) FILTER (WHERE f.severity='critical'),
  count(*) FILTER (WHERE f.severity='high'),
  count(*) FILTER (WHERE f.verification_status='unverified'),
  count(*) FILTER (WHERE EXISTS (
      SELECT 1 FROM finding_retests rt
      WHERE rt.finding_id=f.id AND rt.status IN ('pending','running')
  ))`+from+where, args...).Scan(
		&out.PendingRisks.Findings.HighCritical,
		&out.PendingRisks.Findings.Critical,
		&out.PendingRisks.Findings.High,
		&out.PendingRisks.Findings.PendingVerification,
		&out.PendingRisks.Findings.PendingRetest,
	)
	if err != nil {
		return err
	}

	assets := d.Assets()
	priority, err := assets.PriorityBandCounts("", out.CompanyID, false)
	if err != nil {
		return err
	}
	out.PendingRisks.PriorityAsset = CompanyPriorityAssetSummary{
		Total:        priority.Total,
		Scored:       priority.Scored,
		CriticalHigh: priority.Bands.Critical + priority.Bands.High,
		HasScores:    priority.Scored > 0,
	}
	return nil
}

func (d *DB) fillCompanyCoverage(ctx context.Context, out *CompanyDecisionSummary) error {
	assets := d.Assets()
	analytics, err := assets.CompanyAssetAnalytics(out.CompanyID, out.Days)
	if err != nil {
		return err
	}
	out.Coverage.Planes = analytics.Coverage
	out.Coverage.Assets = CompanyAssetPlaneCounts{
		External: analytics.Coverage.External.Total,
		Intranet: analytics.Coverage.Intranet.Total,
		Cloud:    analytics.Coverage.Cloud.Total,
		Total:    analytics.Coverage.External.Total + analytics.Coverage.Intranet.Total + analytics.Coverage.Cloud.Total,
	}
	out.Coverage.GapTotal = analytics.Coverage.External.GapCount +
		analytics.Coverage.Intranet.GapCount + analytics.Coverage.Cloud.GapCount

	if err := d.queryStaleAndUnassignedAssets(ctx, out.CompanyID, &out.Coverage); err != nil {
		return err
	}
	health, err := assets.Health(ctx, out.CompanyID, false)
	if err != nil {
		return err
	}
	out.Coverage.ScreenshotInvalid = health.InvalidScreenshotRefs
	out.Coverage.ScreenshotPending = health.ScreenshotPending
	out.Coverage.ProbeBackoff = health.ProbeBackoff
	return nil
}

func (d *DB) queryStaleAndUnassignedAssets(ctx context.Context, companyID int64, out *CompanyCoverageSummary) error {
	rows, err := d.QueryContext(ctx, `
WITH refs AS (
    SELECT r.plane, r.last_seen, 'company' AS bucket
    FROM asset_refs r
    JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
    WHERE s.kind='company' AND s.company_id=$1
      AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
    UNION ALL
    SELECT r.plane, r.last_seen, 'unassigned' AS bucket
    FROM asset_refs r
    JOIN asset_owner_scopes s ON s.id=r.owner_scope_id
    WHERE s.kind='unassigned'
      AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
)
SELECT
  r.plane,
  count(*) FILTER (WHERE bucket='company' AND `+assetStalePredicateSQL("r.last_seen")+`) AS stale,
  count(*) FILTER (WHERE bucket='unassigned') AS unassigned
FROM refs r
GROUP BY r.plane`, companyID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var plane string
		var stale, unassigned int
		if err := rows.Scan(&plane, &stale, &unassigned); err != nil {
			return err
		}
		switch plane {
		case AssetPlaneExternal:
			out.Stale.External = stale
			out.Unassigned.External = unassigned
		case AssetPlaneIntranet:
			out.Stale.Intranet = stale
			out.Unassigned.Intranet = unassigned
		case AssetPlaneCloud:
			out.Stale.Cloud = stale
			out.Unassigned.Cloud = unassigned
		}
	}
	out.Stale.Total = out.Stale.External + out.Stale.Intranet + out.Stale.Cloud
	out.Unassigned.Total = out.Unassigned.External + out.Unassigned.Intranet + out.Unassigned.Cloud
	return rows.Err()
}

func (d *DB) fillCompanySourceHealth(ctx context.Context, out *CompanyDecisionSummary) error {
	health := &out.SourceHealth
	health.Counts = map[string]int{
		"ready": 0, "configured_not_synced": 0, "syncing": 0, "stale": 0,
		"error": 0, "disabled": 0, "not_configured": 0,
	}
	for _, kind := range []string{
		AssetSourceFOFAKey, AssetSourceHunterKey, AssetSourceAppStoreKey, AssetSourceICPKey,
	} {
		item, err := d.externalSourceHealth(ctx, out.CompanyID, kind)
		if err != nil {
			return err
		}
		health.Items = append(health.Items, item)
		health.Counts[item.Status]++
	}

	store := d.AssetPlanes()
	scope, err := store.ResolveOwnerScope("", out.CompanyID, false)
	if err != nil && !errors.Is(err, ErrAssetOwnerScopeNotFound) {
		return err
	}
	if err == nil {
		for _, plane := range []string{AssetPlaneIntranet, AssetPlaneCloud} {
			details, listErr := store.ListSourceDetails(scope, plane)
			if listErr != nil {
				return listErr
			}
			for _, detail := range details {
				name := strings.TrimSpace(detail.Name)
				if name == "" {
					name = detail.SourceKind
				}
				item := CompanySourceHealthItem{
					Plane:         plane,
					SourceKind:    detail.SourceKind,
					Name:          name,
					Configured:    true,
					Enabled:       detail.Enabled,
					Status:        detail.Status,
					LastAttemptAt: detail.LastAttemptAt,
					LastSuccessAt: detail.LastSuccessAt,
					NextSyncAt:    detail.NextSyncAt,
					LastError:     detail.LastError,
				}
				if !detail.Enabled && item.Status == "ready" {
					item.Status = "disabled"
				}
				if len(detail.Capabilities) > 0 {
					ready := 0
					for _, capability := range detail.Capabilities {
						if capability.State == "ready" {
							ready++
						}
					}
					item.CapabilityNote = fmt.Sprintf("%d/%d ready", ready, len(detail.Capabilities))
				}
				health.Items = append(health.Items, item)
				health.Counts[item.Status]++
			}
		}
	}

	scopeRules, err := d.Companies().GetScope(out.CompanyID)
	if err != nil {
		return err
	}
	health.ScopeRuleCount = len(scopeRules)
	health.ScopeReady = len(scopeRules) > 0

	authorizations, err := d.Authorizations().List(ctx, out.CompanyID)
	if err != nil {
		return err
	}
	authHealth := &health.Authorizations
	authHealth.Total = len(authorizations)
	for _, authorization := range authorizations {
		switch authorization.Status {
		case "active":
			authHealth.Active++
		case "expired":
			authHealth.Expired++
		case "revoked":
			authHealth.Revoked++
		}
		if authorization.Active {
			authHealth.Current = true
		}
	}
	return nil
}

func (d *DB) externalSourceHealth(ctx context.Context, companyID int64, kind string) (CompanySourceHealthItem, error) {
	item := CompanySourceHealthItem{
		Plane: AssetPlaneExternal, SourceKind: kind, Name: kind, Status: "not_configured",
	}
	var enabled sql.NullBool
	var lastTest sql.NullTime
	var configError sql.NullString
	var lastAttempt, lastSuccess sql.NullTime
	var runStatus, runError sql.NullString
	err := d.QueryRowContext(ctx, `
SELECT c.enabled, c.last_test_at, c.last_error,
       r.started_at, r.finished_at, r.status, r.error
FROM (SELECT 1) seed
LEFT JOIN asset_source_configs c ON c.source=$1
LEFT JOIN LATERAL (
    SELECT started_at, finished_at, status, error
    FROM asset_source_runs
    WHERE source=$1 AND company_id=$2
    ORDER BY started_at DESC, id DESC
    LIMIT 1
) r ON true`, kind, companyID).Scan(
		&enabled, &lastTest, &configError, &lastAttempt, &lastSuccess, &runStatus, &runError,
	)
	if err != nil {
		return item, err
	}
	if !enabled.Valid {
		return item, nil
	}
	item.Configured = true
	item.Enabled = enabled.Bool
	item.LastAttemptAt = nullTimePtr(lastAttempt)
	item.LastSuccessAt = nullTimePtr(lastSuccess)
	if configError.Valid {
		item.LastError = configError.String
	}
	switch {
	case !enabled.Bool:
		item.Status = "disabled"
	case runStatus.Valid && runStatus.String == "running":
		item.Status = "syncing"
	case runStatus.Valid && runStatus.String == "failed":
		item.Status = "error"
		if runError.Valid {
			item.LastError = runError.String
		}
	case item.LastSuccessAt == nil:
		item.Status = "configured_not_synced"
	case time.Since(*item.LastSuccessAt) > 72*time.Hour:
		item.Status = "stale"
	default:
		item.Status = "ready"
	}
	return item, nil
}

func (d *DB) fillCompanyRecentChanges(ctx context.Context, out *CompanyDecisionSummary) error {
	snapshots, err := d.Assets().ListCompanyAssetSnapshots(out.CompanyID, 2)
	if err != nil {
		return err
	}
	changes := &out.RecentChanges
	if len(snapshots) < 2 {
		changes.HasBaseline = false
		changes.Reason = "no_comparable_snapshots"
		return nil
	}
	later, earlier := snapshots[0], snapshots[1]
	if later.CreatedAt.Before(earlier.CreatedAt) {
		later, earlier = earlier, later
	}
	changes.HasBaseline = true
	changes.Reason = "compared_latest_two_snapshots"
	changes.EarlierSnapshot = &earlier.CreatedAt
	changes.LaterSnapshot = &later.CreatedAt
	changes.AssetDelta = CompanyAssetPlaneCounts{
		External: later.Summary.Planes.External - earlier.Summary.Planes.External,
		Intranet: later.Summary.Planes.Intranet - earlier.Summary.Planes.Intranet,
		Cloud:    later.Summary.Planes.Cloud - earlier.Summary.Planes.Cloud,
	}
	changes.AssetDelta.Total = changes.AssetDelta.External + changes.AssetDelta.Intranet + changes.AssetDelta.Cloud
	changes.GapDelta = CompanyAssetPlaneCounts{
		External: later.Summary.Coverage.External.GapCount - earlier.Summary.Coverage.External.GapCount,
		Intranet: later.Summary.Coverage.Intranet.GapCount - earlier.Summary.Coverage.Intranet.GapCount,
		Cloud:    later.Summary.Coverage.Cloud.GapCount - earlier.Summary.Coverage.Cloud.GapCount,
	}
	changes.GapDelta.Total = changes.GapDelta.External + changes.GapDelta.Intranet + changes.GapDelta.Cloud
	if later.Summary.Priority != nil && earlier.Summary.Priority != nil {
		changes.PriorityDelta = AssetPriorityBandBreakdown{
			Critical:         later.Summary.Priority.Bands.Critical - earlier.Summary.Priority.Bands.Critical,
			High:             later.Summary.Priority.Bands.High - earlier.Summary.Priority.Bands.High,
			Normal:           later.Summary.Priority.Bands.Normal - earlier.Summary.Priority.Bands.Normal,
			Low:              later.Summary.Priority.Bands.Low - earlier.Summary.Priority.Bands.Low,
			InsufficientData: later.Summary.Priority.Bands.InsufficientData - earlier.Summary.Priority.Bands.InsufficientData,
		}
	}
	type relationKey struct{ kind, state string }
	beforeRelations := map[relationKey]int{}
	for _, item := range earlier.Summary.Relations {
		beforeRelations[relationKey{item.RelationKind, item.State}] = item.Count
	}
	for _, item := range later.Summary.Relations {
		key := relationKey{item.RelationKind, item.State}
		before := beforeRelations[key]
		if before != item.Count {
			changes.ChangedRelations = append(changes.ChangedRelations, CompanyRelationDelta{
				RelationKind: item.RelationKind, State: item.State,
				Before: before, After: item.Count, Delta: item.Count - before,
			})
		}
		delete(beforeRelations, key)
	}
	for key, before := range beforeRelations {
		changes.ChangedRelations = append(changes.ChangedRelations, CompanyRelationDelta{
			RelationKind: key.kind, State: key.state, Before: before, After: 0, Delta: -before,
		})
	}
	diff, err := d.Assets().DiffCompanyAssetSnapshots(ctx, out.CompanyID, earlier.ID, later.ID, 50)
	if err != nil {
		return err
	}
	if diff.Available {
		changes.ChangedItems = diff.Items
		changes.ChangeCounts = diff.Counts
	} else {
		for _, legacy := range diffSnapshotMissingItems(earlier.Summary.MissingTop, later.Summary.MissingTop) {
			changes.ChangedItems = append(changes.ChangedItems, CompanySnapshotEntityChange{
				RefID: legacy.RefID, Plane: legacy.Plane, Name: legacy.Name,
				ChangeKind: legacy.ChangeKind, MissingBefore: legacy.MissingBefore, MissingAfter: legacy.MissingAfter,
			})
			changes.ChangeCounts[legacy.ChangeKind]++
		}
	}
	return nil
}

func diffSnapshotMissingItems(before, after CompanyAssetSnapshotMissingTop) []CompanySnapshotChangedEntity {
	type indexed struct {
		plane string
		item  AssetPlaneGapItem
	}
	old := map[int64]indexed{}
	for _, item := range before.Intranet {
		old[item.RefID] = indexed{AssetPlaneIntranet, item}
	}
	for _, item := range before.Cloud {
		old[item.RefID] = indexed{AssetPlaneCloud, item}
	}
	out := []CompanySnapshotChangedEntity{}
	for _, item := range after.Intranet {
		entry, ok := old[item.RefID]
		if !ok {
			out = append(out, CompanySnapshotChangedEntity{
				RefID: item.RefID, Plane: AssetPlaneIntranet, Name: item.Name,
				ChangeKind: "missing_fields_new", MissingAfter: item.MissingFields,
			})
			continue
		}
		if strings.Join(entry.item.MissingFields, ",") != strings.Join(item.MissingFields, ",") {
			out = append(out, CompanySnapshotChangedEntity{
				RefID: item.RefID, Plane: AssetPlaneIntranet, Name: item.Name,
				ChangeKind:    "missing_fields_changed",
				MissingBefore: entry.item.MissingFields, MissingAfter: item.MissingFields,
			})
		}
		delete(old, item.RefID)
	}
	for _, item := range after.Cloud {
		entry, ok := old[item.RefID]
		if !ok {
			out = append(out, CompanySnapshotChangedEntity{
				RefID: item.RefID, Plane: AssetPlaneCloud, Name: item.Name,
				ChangeKind: "missing_fields_new", MissingAfter: item.MissingFields,
			})
			continue
		}
		if strings.Join(entry.item.MissingFields, ",") != strings.Join(item.MissingFields, ",") {
			out = append(out, CompanySnapshotChangedEntity{
				RefID: item.RefID, Plane: AssetPlaneCloud, Name: item.Name,
				ChangeKind:    "missing_fields_changed",
				MissingBefore: entry.item.MissingFields, MissingAfter: item.MissingFields,
			})
		}
		delete(old, item.RefID)
	}
	for refID, entry := range old {
		out = append(out, CompanySnapshotChangedEntity{
			RefID: refID, Plane: entry.plane, Name: entry.item.Name,
			ChangeKind: "missing_fields_cleared", MissingBefore: entry.item.MissingFields,
		})
	}
	return out
}
