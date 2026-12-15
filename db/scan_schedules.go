package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

var ErrScanScheduleNotFound = errors.New("scan schedule not found")

// CreateScanScheduleReq is the operator request for a cron schedule.
type CreateScanScheduleReq struct {
	Name                string
	ProfileID           int64
	CompanyID           int64
	Scope               json.RawMessage
	AssetPlane          string
	NetworkScopeID      *int64
	NodePlacement       string
	PinnedNodeID        *int64
	AllowRemoteOverflow bool
	CronExpr            string
	Timezone            string
	Enabled             bool
	GraceSeconds        int
	MissedPolicy        string
	OverlapPolicy       string
	MaxRuntimeSeconds   int
	CreatedBy           string
	UpdatedBy           string
}

const scanScheduleCols = `id, name, profile_id, company_id, scope, asset_plane, network_scope_id, node_placement,
	pinned_node_id, allow_remote_overflow, cron_expr, timezone, enabled,
	next_run_at, last_run_at, grace_seconds, missed_policy, overlap_policy,
	max_runtime_seconds, created_by, updated_by, created_at, updated_at, deleted_at`

func scanSchedule(sc interface{ Scan(...any) error }) (*scan.Schedule, error) {
	var (
		s         scan.Schedule
		companyID sql.NullInt64
		networkID sql.NullInt64
		pinned    sql.NullInt64
		next      sql.NullTime
		last      sql.NullTime
		deleted   sql.NullTime
		scope     []byte
	)
	if err := sc.Scan(&s.ID, &s.Name, &s.ProfileID, &companyID, &scope,
		&s.AssetPlane, &networkID,
		&s.NodePlacement, &pinned, &s.AllowRemoteOverflow, &s.CronExpr,
		&s.Timezone, &s.Enabled, &next, &last, &s.GraceSeconds,
		&s.MissedPolicy, &s.OverlapPolicy, &s.MaxRuntimeSeconds,
		&s.CreatedBy, &s.UpdatedBy, &s.CreatedAt, &s.UpdatedAt, &deleted); err != nil {
		return nil, err
	}
	s.CompanyID = nullInt64Ptr(companyID)
	s.NetworkScopeID = nullInt64Ptr(networkID)
	s.PinnedNodeID = nullInt64Ptr(pinned)
	s.NextRunAt = nullTimePtr(next)
	s.LastRunAt = nullTimePtr(last)
	s.DeletedAt = nullTimePtr(deleted)
	s.Scope = rawJSONOrObject(scope)
	if s.AssetPlane == "" {
		s.AssetPlane = scan.AssetPlaneExternal
	}
	return &s, nil
}

func (s *ScanStore) normalizeSchedulePlane(assetPlane string, networkScopeID *int64, companyID int64) (string, *int64, error) {
	assetPlane = strings.TrimSpace(assetPlane)
	if assetPlane == "" {
		assetPlane = scan.AssetPlaneExternal
	}
	if !scan.ValidScanAssetPlane(assetPlane) {
		return "", nil, fmt.Errorf("invalid asset_plane %q", assetPlane)
	}
	if assetPlane != scan.AssetPlaneIntranet {
		if networkScopeID != nil && *networkScopeID > 0 {
			return "", nil, errors.New("network_scope_id is only allowed for intranet scan schedules")
		}
		return assetPlane, nil, nil
	}
	if networkScopeID == nil {
		return assetPlane, nil, nil
	}
	if *networkScopeID <= 0 {
		return "", nil, errors.New("network_scope_id must be a positive integer")
	}
	var exists bool
	if err := s.db.QueryRow(`
SELECT EXISTS(
    SELECT 1
    FROM network_scopes ns
    JOIN asset_owner_scopes aos ON aos.id = ns.owner_scope_id
    WHERE ns.id=$1
      AND ns.status <> 'archived'
      AND (
          ($2 > 0 AND aos.kind='company' AND aos.company_id=$2)
          OR ($2 = 0 AND aos.kind='unassigned')
      )
)`, *networkScopeID, companyID).Scan(&exists); err != nil {
		return "", nil, err
	}
	if !exists {
		return "", nil, errors.New("network_scope_id does not belong to this company or is archived")
	}
	return assetPlane, networkScopeID, nil
}

// CreateScanSchedule validates cron/timezone/scope and computes the first run.
func (s *ScanStore) CreateScanSchedule(req CreateScanScheduleReq) (*scan.Schedule, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 200 {
		return nil, errors.New("name is required and must be at most 200 bytes")
	}
	if req.NodePlacement == "" {
		req.NodePlacement = scan.NodePlacementLocalOnly
	}
	if !scan.ValidNodePlacement(req.NodePlacement) {
		return nil, fmt.Errorf("invalid node_placement %q", req.NodePlacement)
	}
	if req.NodePlacement == scan.NodePlacementPinned {
		if req.PinnedNodeID == nil || *req.PinnedNodeID <= 0 {
			return nil, errors.New("pinned_node_id is required for pinned placement")
		}
		if err := s.validatePinnedNode(*req.PinnedNodeID); err != nil {
			return nil, err
		}
	} else if req.PinnedNodeID != nil {
		return nil, errors.New("pinned_node_id is only allowed for pinned placement")
	}
	if req.AllowRemoteOverflow && req.NodePlacement != scan.NodePlacementLocalFirst {
		return nil, errors.New("allow_remote_overflow is only allowed for local_first placement")
	}
	if req.ProfileID <= 0 {
		if err := s.db.QueryRow(`SELECT id FROM scan_profiles WHERE name='web-baseline' ORDER BY version DESC LIMIT 1`).Scan(&req.ProfileID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, errors.New("profile_id is required")
			}
			return nil, err
		}
	}
	profile, err := s.GetScanProfile(req.ProfileID)
	if err != nil {
		return nil, err
	}
	if !profile.Enabled {
		return nil, errors.New("scan profile is disabled")
	}
	scope, err := scan.ParseScope(req.Scope)
	if err != nil {
		return nil, err
	}
	if req.CompanyID > 0 {
		var exists bool
		if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1)`, req.CompanyID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, errors.New("company not found")
		}
	}
	if _, err := s.resolveScanScope(0, req.CompanyID, scope); err != nil {
		return nil, err
	}
	assetPlane, networkScopeID, err := s.normalizeSchedulePlane(req.AssetPlane, req.NetworkScopeID, req.CompanyID)
	if err != nil {
		return nil, err
	}
	rawScope, _ := json.Marshal(scope)
	if req.Timezone == "" {
		req.Timezone = "Asia/Shanghai"
	}
	if req.MissedPolicy == "" {
		req.MissedPolicy = "skip"
	}
	if req.OverlapPolicy == "" {
		req.OverlapPolicy = "skip"
	}
	if req.GraceSeconds < 0 {
		return nil, errors.New("grace_seconds must be non-negative")
	}
	if req.MaxRuntimeSeconds < 0 {
		return nil, errors.New("max_runtime_seconds must be non-negative")
	}
	if req.MissedPolicy != "skip" && req.MissedPolicy != "catch_up_once" {
		return nil, errors.New("missed_policy must be skip or catch_up_once")
	}
	if req.OverlapPolicy != "skip" && req.OverlapPolicy != "queue_one" {
		return nil, errors.New("overlap_policy must be skip or queue_one")
	}
	var next any
	if req.Enabled {
		nextRun, err := scan.NextCronRun(req.CronExpr, req.Timezone, time.Now())
		if err != nil {
			return nil, err
		}
		next = nextRun
	}
	var id int64
	err = s.db.QueryRow(`
INSERT INTO scan_schedules(name, profile_id, company_id, scope, asset_plane, network_scope_id, node_placement,
    pinned_node_id, allow_remote_overflow, cron_expr, timezone, enabled, next_run_at,
    grace_seconds, missed_policy, overlap_policy, max_runtime_seconds, created_by, updated_by)
VALUES ($1,$2,NULLIF($3,0),$4::jsonb,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
RETURNING id`,
		name, req.ProfileID, req.CompanyID, rawScope, assetPlane, networkScopeID, req.NodePlacement, req.PinnedNodeID,
		req.AllowRemoteOverflow, strings.TrimSpace(req.CronExpr), req.Timezone, req.Enabled,
		next, req.GraceSeconds, req.MissedPolicy, req.OverlapPolicy, req.MaxRuntimeSeconds,
		strings.TrimSpace(req.CreatedBy), strings.TrimSpace(req.CreatedBy)).Scan(&id)
	if err != nil {
		return nil, err
	}
	return s.GetScanSchedule(id)
}

// ListScanSchedules returns soft-deleted rows excluded by default.
func (s *ScanStore) ListScanSchedules(companyID int64, includeDeleted bool) ([]scan.Schedule, error) {
	where := `WHERE deleted_at IS NULL`
	args := []any{}
	if includeDeleted {
		where = `WHERE 1=1`
	}
	if companyID > 0 {
		args = append(args, companyID)
		where += fmt.Sprintf(` AND company_id=$%d`, len(args))
	}
	rows, err := s.db.Query(`SELECT `+scanScheduleCols+` FROM scan_schedules `+where+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.Schedule{}
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sc)
	}
	return out, rows.Err()
}

// GetScanSchedule returns one schedule.
func (s *ScanStore) GetScanSchedule(id int64) (*scan.Schedule, error) {
	sc, err := scanSchedule(s.db.QueryRow(`SELECT `+scanScheduleCols+` FROM scan_schedules WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanScheduleNotFound
	}
	return sc, err
}

// UpdateScanSchedule replaces all editable fields.
func (s *ScanStore) UpdateScanSchedule(id int64, req CreateScanScheduleReq) (*scan.Schedule, error) {
	old, err := s.GetScanSchedule(id)
	if err != nil {
		return nil, err
	}
	if old.DeletedAt != nil {
		return nil, ErrScanScheduleNotFound
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = old.Name
	}
	if req.ProfileID <= 0 {
		req.ProfileID = old.ProfileID
	}
	if req.CompanyID == 0 && old.CompanyID != nil {
		req.CompanyID = *old.CompanyID
	}
	if len(req.Scope) == 0 {
		req.Scope = old.Scope
	}
	oldCompanyID := derefInt64(old.CompanyID)
	if strings.TrimSpace(req.AssetPlane) == "" {
		req.AssetPlane = old.AssetPlane
	}
	if strings.TrimSpace(req.AssetPlane) == scan.AssetPlaneExternal {
		req.NetworkScopeID = nil
	} else if req.NetworkScopeID == nil && old.NetworkScopeID != nil && req.CompanyID == oldCompanyID {
		req.NetworkScopeID = old.NetworkScopeID
	}
	if req.NodePlacement == "" {
		req.NodePlacement = old.NodePlacement
	}
	if req.PinnedNodeID == nil {
		req.PinnedNodeID = old.PinnedNodeID
	}
	if req.CronExpr == "" {
		req.CronExpr = old.CronExpr
	}
	if req.Timezone == "" {
		req.Timezone = old.Timezone
	}
	if req.MissedPolicy == "" {
		req.MissedPolicy = old.MissedPolicy
	}
	if req.OverlapPolicy == "" {
		req.OverlapPolicy = old.OverlapPolicy
	}
	if req.GraceSeconds == 0 {
		req.GraceSeconds = old.GraceSeconds
	}
	if req.MaxRuntimeSeconds == 0 {
		req.MaxRuntimeSeconds = old.MaxRuntimeSeconds
	}
	req.Enabled = old.Enabled
	if req.ProfileID != old.ProfileID {
		profile, err := s.GetScanProfile(req.ProfileID)
		if err != nil {
			return nil, err
		}
		if !profile.Enabled {
			return nil, errors.New("scan profile is disabled")
		}
	}
	scope, err := scan.ParseScope(req.Scope)
	if err != nil {
		return nil, err
	}
	if _, err := s.resolveScanScope(0, req.CompanyID, scope); err != nil {
		return nil, err
	}
	assetPlane, networkScopeID, err := s.normalizeSchedulePlane(req.AssetPlane, req.NetworkScopeID, req.CompanyID)
	if err != nil {
		return nil, err
	}
	rawScope, _ := json.Marshal(scope)
	nextRun, err := scan.NextCronRun(req.CronExpr, req.Timezone, time.Now())
	if err != nil {
		return nil, err
	}
	var next any = nextRun
	if !old.Enabled {
		next = nil
	}
	_, err = s.db.Exec(`
UPDATE scan_schedules SET
    name=$1, profile_id=$2, company_id=NULLIF($3,0), scope=$4::jsonb,
    asset_plane=$5, network_scope_id=$6, node_placement=$7, pinned_node_id=$8, allow_remote_overflow=$9,
    cron_expr=$10, timezone=$11, next_run_at=$12, grace_seconds=$13,
    missed_policy=$14, overlap_policy=$15, max_runtime_seconds=$16, updated_by=$17
WHERE id=$18 AND deleted_at IS NULL`,
		strings.TrimSpace(req.Name), req.ProfileID, req.CompanyID, rawScope,
		assetPlane, networkScopeID, req.NodePlacement, req.PinnedNodeID, req.AllowRemoteOverflow,
		strings.TrimSpace(req.CronExpr), req.Timezone, next, req.GraceSeconds,
		req.MissedPolicy, req.OverlapPolicy, req.MaxRuntimeSeconds, strings.TrimSpace(req.UpdatedBy), id)
	if err != nil {
		return nil, err
	}
	return s.GetScanSchedule(id)
}

// DeleteScanSchedule soft-deletes and stops scheduling.
func (s *ScanStore) DeleteScanSchedule(id int64) error {
	res, err := s.db.Exec(`
UPDATE scan_schedules SET deleted_at=now(), enabled=false, next_run_at=NULL
WHERE id=$1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrScanScheduleNotFound
	}
	return nil
}

// SetScanSchedulePaused pauses or resumes a schedule.
func (s *ScanStore) SetScanSchedulePaused(id int64, paused bool, updatedBy string) (*scan.Schedule, error) {
	sc, err := s.GetScanSchedule(id)
	if err != nil {
		return nil, err
	}
	if sc.DeletedAt != nil {
		return nil, ErrScanScheduleNotFound
	}
	if paused {
		_, err = s.db.Exec(`UPDATE scan_schedules SET enabled=false, next_run_at=NULL, updated_by=$1 WHERE id=$2`,
			strings.TrimSpace(updatedBy), id)
	} else {
		next, nerr := scan.NextCronRun(sc.CronExpr, sc.Timezone, time.Now())
		if nerr != nil {
			return nil, nerr
		}
		_, err = s.db.Exec(`UPDATE scan_schedules SET enabled=true, next_run_at=$1, updated_by=$2 WHERE id=$3`,
			next, strings.TrimSpace(updatedBy), id)
	}
	if err != nil {
		return nil, err
	}
	return s.GetScanSchedule(id)
}

// RunScanScheduleNow creates a manual job and records the schedule as its
// source without consuming a time slot.
func (s *ScanStore) RunScanScheduleNow(id int64, createdBy string) (*scan.Job, error) {
	sc, err := s.GetScanSchedule(id)
	if err != nil {
		return nil, err
	}
	if sc.DeletedAt != nil {
		return nil, ErrScanScheduleNotFound
	}
	job, err := s.CreateScanJob(CreateScanJobReq{
		CompanyID:           derefInt64(sc.CompanyID),
		AssetPlane:          sc.AssetPlane,
		NetworkScopeID:      sc.NetworkScopeID,
		ProfileID:           sc.ProfileID,
		Name:                sc.Name + " (run now)",
		TargetSource:        scan.TargetSourceManual,
		Scope:               sc.Scope,
		NodePlacement:       sc.NodePlacement,
		PinnedNodeID:        sc.PinnedNodeID,
		AllowRemoteOverflow: sc.AllowRemoteOverflow,
		CreatedBy:           createdBy,
	})
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`UPDATE scan_jobs SET schedule_id=$1 WHERE id=$2`, id, job.ID); err != nil {
		return nil, err
	}
	var runID int64
	if err := s.db.QueryRow(`
INSERT INTO scan_schedule_runs(schedule_id, scheduled_for, state, job_id, reason)
VALUES ($1, now(), 'manual', $2, 'triggered from run now')
RETURNING id`, id, job.ID).Scan(&runID); err != nil {
		return nil, err
	}
	// A manual "run now" must behave like a fired schedule: the job has to be
	// queued and its first stage materialized, not left as a draft that the
	// operator has to start again from the jobs page.
	started, err := s.StartScanJob(job.ID)
	if err != nil {
		_, _ = s.db.Exec(`UPDATE scan_schedule_runs SET state='failed', reason=$1 WHERE id=$2`, err.Error(), runID)
		return nil, fmt.Errorf("job %d was created but could not be started: %w", job.ID, err)
	}
	return started, nil
}

func derefInt64(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

// ListScanScheduleRuns returns the occurrence audit history.
func (s *ScanStore) ListScanScheduleRuns(scheduleID int64, limit int) ([]scan.ScheduleRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`
SELECT id, schedule_id, scheduled_for, state, job_id, reason, created_at
FROM scan_schedule_runs WHERE schedule_id=$1 ORDER BY scheduled_for DESC LIMIT $2`, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.ScheduleRun{}
	for rows.Next() {
		var (
			r   scan.ScheduleRun
			job sql.NullInt64
		)
		if err := rows.Scan(&r.ID, &r.ScheduleID, &r.ScheduledFor, &r.State, &job, &r.Reason, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.JobID = nullInt64Ptr(job)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ProcessDueScanSchedules implements one scheduler tick. It locks due rows,
// records every slot, creates at most the configured overlap, and advances
// next_run_at without replaying a backlog.
func (s *ScanStore) ProcessDueScanSchedules(now time.Time, limit int) (int, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`
SELECT `+scanScheduleCols+`
FROM scan_schedules
WHERE enabled AND deleted_at IS NULL AND next_run_at IS NOT NULL AND next_run_at <= $1
ORDER BY next_run_at
FOR UPDATE SKIP LOCKED LIMIT $2`, now.UTC(), limit)
	if err != nil {
		return 0, err
	}
	var due []scan.Schedule
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		due = append(due, *sc)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	fired := 0
	for _, sc := range due {
		if sc.NextRunAt == nil {
			continue
		}
		slot := sc.NextRunAt.UTC()
		next, err := scan.NextCronRunAfterSlot(sc.CronExpr, sc.Timezone, slot, now)
		if err != nil {
			_, _ = tx.Exec(`
INSERT INTO scan_schedule_runs(schedule_id, scheduled_for, state, reason)
VALUES ($1,$2,'failed',$3) ON CONFLICT DO NOTHING`, sc.ID, slot, err.Error())
			_, _ = tx.Exec(`UPDATE scan_schedules SET enabled=false, next_run_at=NULL WHERE id=$1`, sc.ID)
			continue
		}
		late := now.Sub(slot) > time.Duration(sc.GraceSeconds)*time.Second
		if late && sc.MissedPolicy == "skip" {
			_, _ = tx.Exec(`
INSERT INTO scan_schedule_runs(schedule_id, scheduled_for, state, reason)
VALUES ($1,$2,'skipped_missed','missed the grace window') ON CONFLICT DO NOTHING`, sc.ID, slot)
			_, err = tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID)
			if err != nil {
				return fired, err
			}
			continue
		}
		var active, queued int
		if err := tx.QueryRow(`
SELECT count(*), count(*) FILTER (WHERE status IN ('draft','queued'))
FROM scan_jobs
WHERE schedule_id=$1 AND status IN ('draft','queued','running','paused','cancelling')`, sc.ID).
			Scan(&active, &queued); err != nil {
			return fired, err
		}
		skipForOverlap := active > 0
		if sc.OverlapPolicy == "queue_one" && queued == 0 {
			skipForOverlap = false
		}
		var runID int64
		err = tx.QueryRow(`
INSERT INTO scan_schedule_runs(schedule_id, scheduled_for, state, reason)
VALUES ($1,$2,'fired','')
ON CONFLICT (schedule_id, scheduled_for) DO NOTHING
RETURNING id`, sc.ID, slot).Scan(&runID)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err := tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID); err != nil {
				return fired, err
			}
			continue
		}
		if err != nil {
			return fired, err
		}
		if skipForOverlap {
			if _, err := tx.Exec(`UPDATE scan_schedule_runs SET state='skipped_overlap', reason='previous run is still active' WHERE id=$1`, runID); err != nil {
				return fired, err
			}
			if _, err := tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID); err != nil {
				return fired, err
			}
			continue
		}
		scope, err := scan.ParseScope(sc.Scope)
		if err != nil {
			_, _ = tx.Exec(`UPDATE scan_schedule_runs SET state='failed', reason=$1 WHERE id=$2`, err.Error(), runID)
			_, _ = tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID)
			continue
		}
		var ownerScopeID int64
		if sc.AssetPlane == scan.AssetPlaneIntranet {
			ownerScopeID, err = ensureScanOwnerScopeTx(tx, derefInt64(sc.CompanyID))
			if err != nil {
				_, _ = tx.Exec(`UPDATE scan_schedule_runs SET state='blocked_scope', reason=$1 WHERE id=$2`, err.Error(), runID)
				_, _ = tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID)
				continue
			}
			if sc.NetworkScopeID != nil {
				if err := validateScanNetworkScopeTx(tx, ownerScopeID, *sc.NetworkScopeID); err != nil {
					_, _ = tx.Exec(`UPDATE scan_schedule_runs SET state='blocked_scope', reason=$1 WHERE id=$2`, err.Error(), runID)
					_, _ = tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID)
					continue
				}
			}
		}
		snapshot, err := s.resolveScanScope(0, derefInt64(sc.CompanyID), scope)
		if err != nil {
			_, _ = tx.Exec(`UPDATE scan_schedule_runs SET state='blocked_scope', reason=$1 WHERE id=$2`, err.Error(), runID)
			_, _ = tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID)
			continue
		}
		var jobID int64
		err = tx.QueryRow(`
INSERT INTO scan_jobs(task_id, company_id, asset_plane, network_scope_id, name, profile_id, status, origin,
    target_source, target_source_ref, schedule_id, scheduled_for, scope_snapshot,
    node_placement, pinned_node_id, allow_remote_overflow, options, created_by)
VALUES (NULL,$1,$2,$3,$4,$5,'queued','schedule','manual','{}'::jsonb,$6,$7,$8::jsonb,
        $9,$10,$11,'{}'::jsonb,$12)
RETURNING id`,
			sc.CompanyID, sc.AssetPlane, sc.NetworkScopeID, sc.Name, sc.ProfileID, sc.ID, slot, snapshot,
			sc.NodePlacement, sc.PinnedNodeID, sc.AllowRemoteOverflow, sc.CreatedBy).Scan(&jobID)
		if err != nil {
			_, _ = tx.Exec(`UPDATE scan_schedule_runs SET state='failed', reason=$1 WHERE id=$2`, err.Error(), runID)
			_, _ = tx.Exec(`UPDATE scan_schedules SET next_run_at=$1 WHERE id=$2`, next, sc.ID)
			continue
		}
		if sc.AssetPlane == scan.AssetPlaneIntranet && sc.NetworkScopeID == nil {
			scopeID, scopeErr := ensureScanNetworkScopeTx(tx, ownerScopeID, jobID, sc.Name, scope)
			if scopeErr != nil {
				return fired, scopeErr
			}
			if _, scopeErr = tx.Exec(`UPDATE scan_jobs SET network_scope_id=$2 WHERE id=$1`, jobID, scopeID); scopeErr != nil {
				return fired, scopeErr
			}
		}
		profileID := sc.ProfileID
		if err := ensureScanSteps(tx, &scan.Job{ID: jobID, ProfileID: &profileID}); err != nil {
			return fired, err
		}
		if err := advanceScanJob(tx, jobID, true); err != nil {
			return fired, err
		}
		if _, err := tx.Exec(`UPDATE scan_schedule_runs SET job_id=$1 WHERE id=$2`, jobID, runID); err != nil {
			return fired, err
		}
		if _, err := tx.Exec(`UPDATE scan_schedules SET last_run_at=$1, next_run_at=$2 WHERE id=$3`, time.Now().UTC(), next, sc.ID); err != nil {
			return fired, err
		}
		fired++
	}
	if err := tx.Commit(); err != nil {
		return fired, err
	}
	return fired, nil
}
