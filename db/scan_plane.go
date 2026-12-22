package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

// ErrScanJobNotFound is returned when a scan job id does not exist.
var ErrScanJobNotFound = errors.New("scan job not found")

// ScanStore operates on the native scan-plane tables from migration 0036.
type ScanStore struct{ db *DB }

// Scans returns the scan-plane store.
func (d *DB) Scans() *ScanStore { return &ScanStore{db: d} }

const scanJobCols = `j.id, j.task_id, j.company_id, COALESCE(j.asset_plane, 'external'), j.network_scope_id,
	j.name, j.profile_id,
	COALESCE(p.name, ''), j.status, j.origin, j.target_source,
	j.target_source_ref, j.schedule_id, j.scheduled_for, j.scope_snapshot,
	j.node_placement, j.pinned_node_id, j.allow_remote_overflow, j.options,
	j.created_by, j.created_at, j.started_at, j.finished_at, j.error`

const scanJobFrom = ` FROM scan_jobs j
	LEFT JOIN scan_profiles p ON p.id = j.profile_id`

func scanJob(sc interface{ Scan(...any) error }) (*scan.Job, error) {
	var (
		job             scan.Job
		taskID          sql.NullInt64
		companyID       sql.NullInt64
		networkScopeID  sql.NullInt64
		profileID       sql.NullInt64
		scheduleID      sql.NullInt64
		pinnedNodeID    sql.NullInt64
		targetSourceRef []byte
		scopeSnapshot   []byte
		options         []byte
		scheduledFor    sql.NullTime
		startedAt       sql.NullTime
		finishedAt      sql.NullTime
	)
	if err := sc.Scan(
		&job.ID, &taskID, &companyID, &job.AssetPlane, &networkScopeID,
		&job.Name, &profileID, &job.ProfileName,
		&job.Status, &job.Origin, &job.TargetSource, &targetSourceRef,
		&scheduleID, &scheduledFor, &scopeSnapshot, &job.NodePlacement,
		&pinnedNodeID, &job.AllowRemoteOverflow, &options, &job.CreatedBy,
		&job.CreatedAt, &startedAt, &finishedAt, &job.Error,
	); err != nil {
		return nil, err
	}
	job.TaskID = nullInt64Ptr(taskID)
	job.CompanyID = nullInt64Ptr(companyID)
	job.NetworkScopeID = nullInt64Ptr(networkScopeID)
	job.ProfileID = nullInt64Ptr(profileID)
	job.ScheduleID = nullInt64Ptr(scheduleID)
	job.PinnedNodeID = nullInt64Ptr(pinnedNodeID)
	job.ScheduledFor = nullTimePtr(scheduledFor)
	job.StartedAt = nullTimePtr(startedAt)
	job.FinishedAt = nullTimePtr(finishedAt)
	job.TargetSourceRef = rawJSONOrObject(targetSourceRef)
	job.ScopeSnapshot = rawJSONOrObject(scopeSnapshot)
	job.Options = rawJSONOrObject(options)
	return &job, nil
}

func nullInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func nullTimePtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func rawJSONOrObject(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(raw)
}

func scanJobWhere(filter scan.JobFilter) (string, []any) {
	where := "1=1"
	args := make([]any, 0, 8)
	add := func(column string, value any) {
		args = append(args, value)
		where += fmt.Sprintf(" AND %s=$%d", column, len(args))
	}
	if filter.Status != "" {
		add("j.status", filter.Status)
	}
	if filter.Origin != "" {
		add("j.origin", filter.Origin)
	}
	if filter.TargetSource != "" {
		add("j.target_source", filter.TargetSource)
	}
	if filter.NodePlacement != "" {
		add("j.node_placement", filter.NodePlacement)
	}
	if filter.NodeID > 0 {
		add("j.pinned_node_id", filter.NodeID)
	}
	if filter.ScheduleID > 0 {
		add("j.schedule_id", filter.ScheduleID)
	}
	if filter.CompanyID > 0 {
		add("j.company_id", filter.CompanyID)
	}
	if filter.TaskID > 0 {
		add("j.task_id", filter.TaskID)
	}
	if filter.AssetPlane != "" {
		add("j.asset_plane", filter.AssetPlane)
	}
	if filter.NetworkScopeID > 0 {
		add("j.network_scope_id", filter.NetworkScopeID)
	}
	return where, args
}

// ListScanJobs returns one newest-first page plus the full match count.
func (s *ScanStore) ListScanJobs(filter scan.JobFilter) ([]scan.Job, int, error) {
	where, args := scanJobWhere(filter)
	var total int
	if err := s.db.QueryRow(`SELECT count(*)`+scanJobFrom+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	query := `SELECT ` + scanJobCols + scanJobFrom + ` WHERE ` + where +
		fmt.Sprintf(` ORDER BY j.id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args))
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	jobs := make([]scan.Job, 0, minInt(limit, total))
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		jobs = append(jobs, *job)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return jobs, total, nil
}

// ScanJobProgress returns per-job work/observation/candidate counts for the
// list view in one round trip.
func (s *ScanStore) ScanJobProgress(jobIDs []int64) (map[int64]scan.JobProgress, error) {
	out := make(map[int64]scan.JobProgress, len(jobIDs))
	if len(jobIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
WITH ids AS (SELECT unnest($1::bigint[]) AS job_id),
w AS (
    SELECT job_id, count(*) AS total,
           count(*) FILTER (WHERE state IN ('succeeded','failed','cancelled','expired')) AS done,
           count(*) FILTER (WHERE state='succeeded') AS succeeded,
           count(*) FILTER (WHERE state IN ('failed','expired')) AS failed,
           array_to_json(array_agg(DISTINCT engine))::text AS engines
    FROM scan_work_items WHERE job_id = ANY($1::bigint[]) GROUP BY job_id
),
o AS (SELECT job_id, count(*) AS total FROM scan_observations WHERE job_id = ANY($1::bigint[]) GROUP BY job_id),
c AS (SELECT job_id, count(*) AS total FROM scan_candidates WHERE job_id = ANY($1::bigint[]) GROUP BY job_id)
SELECT ids.job_id, COALESCE(w.total,0), COALESCE(w.done,0), COALESCE(w.succeeded,0),
       COALESCE(w.failed,0), COALESCE(o.total,0), COALESCE(c.total,0), COALESCE(w.engines,'[]')
FROM ids
LEFT JOIN w ON w.job_id=ids.job_id
LEFT JOIN o ON o.job_id=ids.job_id
LEFT JOIN c ON c.job_id=ids.job_id`, jobIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p scan.JobProgress
		var engines string
		if err := rows.Scan(&id, &p.WorkItems, &p.WorkDone, &p.WorkSucceeded,
			&p.WorkFailed, &p.Observations, &p.Candidates, &engines); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(engines), &p.Engines)
		out[id] = p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	nodes, err := s.ScanJobNodes(jobIDs)
	if err != nil {
		return nil, err
	}
	for id, p := range out {
		p.Nodes = nodes[id]
		out[id] = p
	}
	return out, nil
}

// ScanJobNodes returns the nodes that actually ran work for each job,
// aggregated from immutable scan_runs snapshots keyed by node name.
func (s *ScanStore) ScanJobNodes(jobIDs []int64) (map[int64][]scan.JobNodeUsage, error) {
	out := make(map[int64][]scan.JobNodeUsage, len(jobIDs))
	if len(jobIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT w.job_id, n.id, n.name, n.kind,
       count(*) AS runs,
       count(*) FILTER (WHERE r.status='running') AS running,
       count(*) FILTER (WHERE r.status='succeeded') AS succeeded,
       count(*) FILTER (WHERE r.status IN ('failed','lost','cancelled')) AS failed
FROM scan_runs r
JOIN scan_work_items w ON w.id=r.work_item_id
JOIN scan_nodes n ON n.id=r.node_id
WHERE w.job_id = ANY($1::bigint[])
GROUP BY w.job_id, n.id, n.name, n.kind
ORDER BY w.job_id, n.id`, jobIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var jobID int64
		var usage scan.JobNodeUsage
		if err := rows.Scan(&jobID, &usage.NodeID, &usage.NodeName, &usage.NodeKind,
			&usage.Runs, &usage.Running, &usage.Succeeded, &usage.Failed); err != nil {
			return nil, err
		}
		out[jobID] = append(out[jobID], usage)
	}
	return out, rows.Err()
}

// GetScanJob returns one job or ErrScanJobNotFound.
func (s *ScanStore) GetScanJob(id int64) (*scan.Job, error) {
	job, err := scanJob(s.db.QueryRow(`SELECT `+scanJobCols+scanJobFrom+` WHERE j.id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanJobNotFound
	}
	return job, err
}

// ScanJobExists reports whether a job id exists without loading the row.
func (s *ScanStore) ScanJobExists(id int64) (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM scan_jobs WHERE id=$1)`, id).Scan(&exists)
	return exists, err
}

// ListScanJobSteps returns the job's stage rows in dependency display order.
func (s *ScanStore) ListScanJobSteps(jobID int64) ([]scan.Step, error) {
	rows, err := s.db.Query(`
SELECT id, job_id, stage, ordinal, state, array_to_json(depends_on)::text, config, created_at
FROM scan_steps
WHERE job_id=$1
ORDER BY ordinal, id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	steps := []scan.Step{}
	for rows.Next() {
		var (
			step      scan.Step
			depends   string
			rawConfig []byte
		)
		if err := rows.Scan(&step.ID, &step.JobID, &step.Stage, &step.Ordinal,
			&step.State, &depends, &rawConfig, &step.CreatedAt); err != nil {
			return nil, err
		}
		step.DependsOn = []int64{}
		if depends != "" {
			if err := json.Unmarshal([]byte(depends), &step.DependsOn); err != nil {
				return nil, fmt.Errorf("scan step %d depends_on: %w", step.ID, err)
			}
		}
		step.Config = rawJSONOrObject(rawConfig)
		steps = append(steps, step)
	}
	return steps, rows.Err()
}

// ListScanJobWorkItems returns the job's lease queue rows.
func (s *ScanStore) ListScanJobWorkItems(jobID int64) ([]scan.WorkItem, error) {
	rows, err := s.db.Query(`
SELECT id, job_id, step_id, engine, input_key, inputs, params, state,
       priority, attempt, max_attempts, not_before, lease_node_id,
       lease_instance_id, lease_epoch, lease_expires_at, heartbeat_at,
       result_summary, error, created_at, updated_at
FROM scan_work_items
WHERE job_id=$1
ORDER BY id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []scan.WorkItem{}
	for rows.Next() {
		var (
			item           scan.WorkItem
			inputs         []byte
			params         []byte
			resultSummary  []byte
			notBefore      sql.NullTime
			leaseNodeID    sql.NullInt64
			leaseExpiresAt sql.NullTime
			heartbeatAt    sql.NullTime
		)
		if err := rows.Scan(&item.ID, &item.JobID, &item.StepID, &item.Engine,
			&item.InputKey, &inputs, &params, &item.State, &item.Priority,
			&item.Attempt, &item.MaxAttempts, &notBefore, &leaseNodeID,
			&item.LeaseInstanceID, &item.LeaseEpoch, &leaseExpiresAt,
			&heartbeatAt, &resultSummary, &item.Error, &item.CreatedAt,
			&item.UpdatedAt); err != nil {
			return nil, err
		}
		item.Inputs = rawJSONOrObject(inputs)
		item.Params = rawJSONOrObject(params)
		item.ResultSummary = rawJSONOrObject(resultSummary)
		item.NotBefore = nullTimePtr(notBefore)
		item.LeaseNodeID = nullInt64Ptr(leaseNodeID)
		item.LeaseExpiresAt = nullTimePtr(leaseExpiresAt)
		item.HeartbeatAt = nullTimePtr(heartbeatAt)
		items = append(items, item)
	}
	return items, rows.Err()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
