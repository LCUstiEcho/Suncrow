package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/notify"
	"github.com/LCUstiEcho/suncrow/scan"
)

// ErrScanJobState is returned when a lifecycle transition is not allowed.
var ErrScanJobState = errors.New("scan job state does not allow this operation")

// CreateScanJobReq is the operator request for a one-shot scan.
type CreateScanJobReq struct {
	TaskID              int64
	CompanyID           int64
	AssetPlane          string
	NetworkScopeID      *int64
	ProfileID           int64
	Name                string
	TargetSource        string
	Scope               json.RawMessage
	TargetSourceRef     json.RawMessage
	Options             json.RawMessage
	NodePlacement       string
	PinnedNodeID        *int64
	AllowRemoteOverflow bool
	CreatedBy           string
}

// CreateScanJob validates scope and inserts a draft job. It does not start
// execution; the caller must call StartScanJob.
func (s *ScanStore) CreateScanJob(req CreateScanJobReq) (*scan.Job, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 200 {
		return nil, errors.New("name is required and must be at most 200 bytes")
	}
	if req.TargetSource == "" {
		req.TargetSource = scan.TargetSourceManual
	}
	if !scan.ValidTargetSource(req.TargetSource) {
		return nil, fmt.Errorf("invalid target_source %q", req.TargetSource)
	}
	req.AssetPlane = strings.TrimSpace(req.AssetPlane)
	if req.AssetPlane == "" {
		req.AssetPlane = scan.AssetPlaneExternal
	}
	if !scan.ValidScanAssetPlane(req.AssetPlane) {
		return nil, fmt.Errorf("invalid asset_plane %q", req.AssetPlane)
	}
	if req.NetworkScopeID != nil {
		if *req.NetworkScopeID <= 0 {
			return nil, errors.New("network_scope_id must be a positive integer")
		}
		if req.AssetPlane != scan.AssetPlaneIntranet {
			return nil, errors.New("network_scope_id is only allowed for intranet scan jobs")
		}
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
	} else if req.PinnedNodeID != nil {
		return nil, errors.New("pinned_node_id is only allowed for pinned placement")
	}
	if req.AllowRemoteOverflow && req.NodePlacement != scan.NodePlacementLocalFirst {
		return nil, errors.New("allow_remote_overflow is only allowed for local_first placement")
	}
	scope, err := scan.ParseScope(req.Scope)
	if err != nil {
		return nil, err
	}
	if req.TargetSource == scan.TargetSourceFOFA {
		var ref struct {
			RunID int64 `json:"run_id"`
		}
		if err := json.Unmarshal(rawJSONOrObject(req.TargetSourceRef), &ref); err != nil {
			return nil, fmt.Errorf("invalid FOFA target_source_ref: %w", err)
		}
		if err := s.db.AssetSources().ValidateFOFAScanScope(ref.RunID, req.CompanyID, scope); err != nil {
			return nil, err
		}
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
	if req.ProfileID <= 0 {
		if err := s.db.QueryRow(`
SELECT id FROM scan_profiles WHERE name='web-baseline' ORDER BY version DESC LIMIT 1`).Scan(&req.ProfileID); err != nil {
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
	if _, err := scan.ParseProfileDefinition(profile.Definition); err != nil {
		return nil, err
	}
	if req.NodePlacement == scan.NodePlacementPinned {
		if err := s.validatePinnedNode(*req.PinnedNodeID); err != nil {
			return nil, err
		}
	}
	snapshot, err := s.resolveScanScope(req.TaskID, req.CompanyID, scope)
	if err != nil {
		return nil, err
	}
	targetRef := rawJSONOrObject(req.TargetSourceRef)
	options := rawJSONOrObject(req.Options)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var ownerScopeID int64
	var networkScopeID any
	if req.AssetPlane == scan.AssetPlaneIntranet {
		ownerScopeID, err = ensureScanOwnerScopeTx(tx, req.CompanyID)
		if err != nil {
			return nil, err
		}
		if req.NetworkScopeID != nil {
			if err := validateScanNetworkScopeTx(tx, ownerScopeID, *req.NetworkScopeID); err != nil {
				return nil, err
			}
			networkScopeID = *req.NetworkScopeID
		}
	}
	var id int64
	err = tx.QueryRow(`
INSERT INTO scan_jobs(
    task_id, company_id, asset_plane, network_scope_id, name, profile_id, status, origin, target_source,
    target_source_ref, scope_snapshot, node_placement, pinned_node_id,
    allow_remote_overflow, options, created_by
) VALUES (
    NULLIF($1,0), NULLIF($2,0), $3, $4, $5, $6, 'draft', 'manual', $7,
    $8::jsonb, $9::jsonb, $10, $11, $12, $13::jsonb, $14
) RETURNING id`,
		req.TaskID, req.CompanyID, req.AssetPlane, networkScopeID, name, req.ProfileID, req.TargetSource,
		targetRef, snapshot, req.NodePlacement, req.PinnedNodeID,
		req.AllowRemoteOverflow, options, strings.TrimSpace(req.CreatedBy)).Scan(&id)
	if err != nil {
		return nil, err
	}
	if req.AssetPlane == scan.AssetPlaneIntranet && networkScopeID == nil {
		scopeID, err := ensureScanNetworkScopeTx(tx, ownerScopeID, id, name, scope)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE scan_jobs SET network_scope_id=$2 WHERE id=$1`, id, scopeID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetScanJob(id)
}

func (s *ScanStore) validatePinnedNode(id int64) error {
	var kind, desired, status string
	var deleted bool
	err := s.db.QueryRow(`
SELECT kind, desired_state, status, deleted_at IS NOT NULL
FROM scan_nodes WHERE id=$1`, id).Scan(&kind, &desired, &status, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("pinned scan node not found")
	}
	if err != nil {
		return err
	}
	if deleted || desired != scan.NodeDesiredActive || status == scan.NodeStatusOffline {
		return errors.New("pinned scan node is not available")
	}
	return nil
}

// StartScanJob materializes steps and seeds claimable work. It is idempotent
// for a job that is already running.
func (s *ScanStore) StartScanJob(id int64) (*scan.Job, error) {
	s.preflightJobScope(id)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	job, err := scanJob(tx.QueryRow(`SELECT `+scanJobCols+scanJobFrom+` WHERE j.id=$1 FOR UPDATE OF j`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanJobNotFound
	}
	if err != nil {
		return nil, err
	}
	switch job.Status {
	case scan.JobStatusRunning, scan.JobStatusQueued:
	case scan.JobStatusDraft, scan.JobStatusPaused:
	default:
		return nil, fmt.Errorf("%w: status %s", ErrScanJobState, job.Status)
	}
	if job.NodePlacement == scan.NodePlacementLocalOnly {
		if err := localNodeAvailable(tx); err != nil {
			return nil, err
		}
	}
	if job.NodePlacement == scan.NodePlacementPinned && job.PinnedNodeID != nil {
		if err := validatePinnedNodeTx(tx, *job.PinnedNodeID); err != nil {
			return nil, err
		}
	}
	if err := ensureScanSteps(tx, job); err != nil {
		return nil, err
	}
	// Draft/paused jobs become claimable before advancing: advanceScanJob's
	// terminal transitions only apply to queued/running/paused rows, so
	// advancing while the row is still draft silently dropped the "nothing to
	// scan" outcome and left the job queued forever with zero work items.
	if _, err := tx.Exec(`
UPDATE scan_jobs
SET status='queued',
    started_at=COALESCE(started_at, now()),
    finished_at=NULL,
    error=''
WHERE id=$1 AND status IN ('draft','paused')`, id); err != nil {
		return nil, err
	}
	// notifyFinish stays false for the synchronous start pass; a job that
	// finishes without ever running still gets its terminal status below.
	if err := advanceScanJob(tx, id, false); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetScanJob(id)
}

func localNodeAvailable(tx *sql.Tx) error {
	var desired string
	var deleted bool
	err := tx.QueryRow(`
SELECT desired_state, deleted_at IS NOT NULL FROM scan_nodes WHERE kind='local' LIMIT 1`).Scan(&desired, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("local scan node is not registered")
	}
	if err != nil {
		return err
	}
	if deleted || desired != scan.NodeDesiredActive {
		return errors.New("local scan node is disabled")
	}
	return nil
}

func validatePinnedNodeTx(tx *sql.Tx, id int64) error {
	var desired, status string
	var deleted bool
	err := tx.QueryRow(`SELECT desired_state, status, deleted_at IS NOT NULL FROM scan_nodes WHERE id=$1`, id).
		Scan(&desired, &status, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("pinned scan node not found")
	}
	if err != nil {
		return err
	}
	if deleted || desired != scan.NodeDesiredActive || status == scan.NodeStatusOffline {
		return errors.New("pinned scan node is not available")
	}
	return nil
}

func ensureScanSteps(tx *sql.Tx, job *scan.Job) error {
	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM scan_steps WHERE job_id=$1`, job.ID).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	if job.ProfileID == nil {
		return errors.New("scan job has no profile")
	}
	var raw []byte
	if err := tx.QueryRow(`SELECT definition FROM scan_profiles WHERE id=$1`, *job.ProfileID).Scan(&raw); err != nil {
		return err
	}
	def, err := scan.ParseProfileDefinition(raw)
	if err != nil {
		return err
	}
	riskTemplateIDs := []string{}
	if job.TargetSource == scan.TargetSourceRiskMatch {
		var options struct {
			RiskPOC *struct {
				CVEID       string   `json:"cve_id"`
				TemplateID  string   `json:"template_id"`
				TemplateIDs []string `json:"template_ids"`
			} `json:"risk_poc"`
		}
		_ = json.Unmarshal(job.Options, &options)
		if options.RiskPOC != nil {
			seen := map[string]bool{}
			add := func(raw string) {
				id := strings.ToUpper(strings.TrimSpace(raw))
				if id == "" || seen[id] || len(riskTemplateIDs) >= 100 {
					return
				}
				seen[id] = true
				riskTemplateIDs = append(riskTemplateIDs, id)
			}
			for _, id := range options.RiskPOC.TemplateIDs {
				add(id)
			}
			if len(riskTemplateIDs) == 0 {
				templateID := options.RiskPOC.TemplateID
				if strings.TrimSpace(templateID) == "" {
					templateID = options.RiskPOC.CVEID
				}
				add(templateID)
			}
		}
	}
	ids := map[string]int64{}
	for i, st := range def.Stages {
		params := st.Params
		if st.Engine == "nuclei" && len(riskTemplateIDs) > 0 {
			params = make(map[string]any, len(st.Params)+1)
			for key, value := range st.Params {
				params[key] = value
			}
			params["template_ids"] = riskTemplateIDs
		}
		var stepID int64
		cfg, _ := json.Marshal(map[string]any{
			"definition_id": st.ID,
			"engine":        st.Engine,
			"input":         st.Input,
			"batch_size":    st.BatchSize,
			"params":        params,
		})
		if err := tx.QueryRow(`
INSERT INTO scan_steps(job_id, stage, ordinal, state, depends_on, config)
VALUES ($1,$2,$3,'pending','{}',$4::jsonb)
RETURNING id`, job.ID, st.Stage, i, cfg).Scan(&stepID); err != nil {
			return err
		}
		ids[st.ID] = stepID
	}
	for _, st := range def.Stages {
		deps := []int64{}
		for _, dep := range st.DependsOn {
			deps = append(deps, ids[dep])
		}
		if _, err := tx.Exec(`UPDATE scan_steps SET depends_on=$1::bigint[] WHERE id=$2`, int64Array(deps), ids[st.ID]); err != nil {
			return err
		}
	}
	return nil
}

func int64Array(v []int64) string {
	if len(v) == 0 {
		return "{}"
	}
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = fmt.Sprintf("%d", n)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// PauseScanJob stops new claims but lets leased work finish.
func (s *ScanStore) PauseScanJob(id int64) error {
	res, err := s.db.Exec(`
UPDATE scan_jobs SET status='paused'
WHERE id=$1 AND status IN ('queued','running')`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: pause", ErrScanJobState)
	}
	return nil
}

// ResumeScanJob re-queues a paused job.
func (s *ScanStore) ResumeScanJob(id int64) error {
	res, err := s.db.Exec(`
UPDATE scan_jobs SET status='queued'
WHERE id=$1 AND status='paused'`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: resume", ErrScanJobState)
	}
	return nil
}

// CancelScanJob cancels pending and leased work and closes active runs.
func (s *ScanStore) CancelScanJob(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var status string
	if err := tx.QueryRow(`SELECT status FROM scan_jobs WHERE id=$1 FOR UPDATE`, id).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrScanJobNotFound
		}
		return err
	}
	switch status {
	case scan.JobStatusCancelled, scan.JobStatusCompleted, scan.JobStatusFailed, scan.JobStatusPartial:
		return fmt.Errorf("%w: cancel %s", ErrScanJobState, status)
	}
	// Stop the work items before closing their runs. A claim holds the work
	// item row lock while inserting the run; updating runs first lets that
	// claim commit afterwards and leaves an orphan run that stays 'running'
	// forever. This order makes the claim finish first so the run update below
	// always sees it.
	if _, err := tx.Exec(`
UPDATE scan_work_items
SET state='cancelled', lease_expires_at=NULL, updated_at=now(),
    error=CASE WHEN error='' THEN 'job cancelled' ELSE error END
WHERE job_id=$1 AND state IN ('pending','leased','running')`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
UPDATE scan_runs SET status='cancelled', finished_at=now(), error='job cancelled'
WHERE status='running' AND work_item_id IN (SELECT id FROM scan_work_items WHERE job_id=$1)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
UPDATE scan_steps SET state='skipped'
WHERE job_id=$1 AND state IN ('pending','ready','running')`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
UPDATE scan_jobs SET status='cancelled', finished_at=now()
WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteScanJob permanently removes a finished job and its dependent scan
// rows. Active jobs must be cancelled first so an operator cannot delete work
// while a node still holds a lease. Returned artifact paths must be removed
// from disk by the caller after the transaction commits.
func (s *ScanStore) DeleteScanJob(id int64) ([]PurgedScanArtifact, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	var status string
	if err := tx.QueryRow(`SELECT status FROM scan_jobs WHERE id=$1 FOR UPDATE`, id).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrScanJobNotFound
		}
		return nil, err
	}
	switch status {
	case scan.JobStatusDraft, scan.JobStatusCompleted, scan.JobStatusPartial, scan.JobStatusFailed, scan.JobStatusCancelled:
	default:
		return nil, fmt.Errorf("%w: delete %s; cancel the job first", ErrScanJobState, status)
	}

	rows, err := tx.Query(`
SELECT id, storage_path, size_bytes
FROM scan_artifacts
WHERE job_id=$1
FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	var artifacts []PurgedScanArtifact
	artifactIDs := make([]int64, 0)
	for rows.Next() {
		var item PurgedScanArtifact
		if err := rows.Scan(&item.ID, &item.StoragePath, &item.SizeBytes); err != nil {
			rows.Close()
			return nil, err
		}
		artifacts = append(artifacts, item)
		artifactIDs = append(artifactIDs, item.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	if len(artifactIDs) > 0 {
		if _, err := tx.Exec(`
UPDATE assets SET screenshot_artifact_id=NULL
WHERE screenshot_artifact_id = ANY($1::bigint[])`, artifactIDs); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`DELETE FROM scan_jobs WHERE id=$1`, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return artifacts, nil
}

// ScanObservationFilter narrows a job's normalized observation history. An
// empty filter is equivalent to the previous limit/offset-only API.
type ScanObservationFilter struct {
	Kind     string
	AssetKey string
	Engine   string
	Category string
	Query    string
	SinceID  int64
	Limit    int
	Offset   int
}

// ListScanJobObservations returns a newest-first page.
func (s *ScanStore) ListScanJobObservations(jobID int64, limit, offset int) ([]map[string]any, int, error) {
	return s.ListScanJobObservationsFiltered(jobID, ScanObservationFilter{Limit: limit, Offset: offset})
}

// ListScanJobObservationsFiltered returns a newest-first page with optional
// kind/asset/engine/query/since_id filters. Filtering in SQL keeps large scan
// jobs usable by both the UI and the Agent tool instead of making callers page
// through unrelated observations.
func (s *ScanStore) ListScanJobObservationsFiltered(jobID int64, f ScanObservationFilter) ([]map[string]any, int, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where := []string{"o.job_id=$1"}
	args := []any{jobID}
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	addValues := func(column, raw string) {
		values := splitCSV(raw)
		if len(values) == 1 {
			add(column+"=$%d", values[0])
			return
		}
		add(column+" = ANY($%d::text[])", marshalStringArray(values))
	}
	if len(splitCSV(f.Kind)) > 0 {
		addValues("o.kind", f.Kind)
	}
	if v := strings.TrimSpace(f.AssetKey); v != "" {
		add("o.asset_key=$%d", v)
	}
	if len(splitCSV(f.Engine)) > 0 {
		addValues("r.engine", f.Engine)
	}
	if v := strings.TrimSpace(f.Category); v != "" {
		add("o.data->'candidate'->>'category'=$%d", v)
	}
	if v := strings.TrimSpace(f.Query); v != "" {
		add("o.data::text ILIKE '%%' || $%d || '%%'", v)
	}
	if f.SinceID > 0 {
		add("o.id > $%d", f.SinceID)
	}
	whereSQL := "WHERE " + strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRow(`
SELECT count(*)
FROM scan_observations o
JOIN scan_runs r ON r.id=o.run_id
`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.Limit, f.Offset)
	rows, err := s.db.Query(`
SELECT o.id, o.run_id, o.kind, o.asset_key, o.observed_at, o.data, o.record_hash, r.engine
FROM scan_observations o
JOIN scan_runs r ON r.id=o.run_id
`+whereSQL+fmt.Sprintf(`
ORDER BY o.id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var (
			id         int64
			runID      int64
			kind       string
			key        string
			observedAt time.Time
			data       []byte
			hash       string
			engine     string
		)
		if err := rows.Scan(&id, &runID, &kind, &key, &observedAt, &data, &hash, &engine); err != nil {
			return nil, 0, err
		}
		out = append(out, map[string]any{
			"id": id, "run_id": runID, "kind": kind, "asset_key": key,
			"observed_at": observedAt, "data": rawJSONOrObject(data), "record_hash": hash,
			"engine": engine,
		})
	}
	return out, total, rows.Err()
}

const (
	scanDiffMaxFields     = 12
	scanDiffMaxFieldValue = 600
)

// DiffScanJobAssets compares the newest observation for every asset key in two
// jobs without an optional filter. It deliberately reads observation history
// instead of the current asset table, so the result remains an accurate
// point-in-time job comparison even after later scans update shared assets.
func (s *ScanStore) DiffScanJobAssets(jobID, baseJobID int64, limit int) (*scan.JobAssetDiff, error) {
	return s.DiffScanJobAssetsFiltered(jobID, baseJobID, limit, "", "")
}

// DiffScanJobAssetsFiltered additionally filters by asset change type and by a
// top-level observation field. Counts always describe the complete comparison;
// Matched and Items describe the filtered view.
func (s *ScanStore) DiffScanJobAssetsFiltered(jobID, baseJobID int64, limit int, change, field string) (*scan.JobAssetDiff, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	change = strings.ToLower(strings.TrimSpace(change))
	if change == "all" {
		change = ""
	}
	if change != "" && !validScanDiffChange(change) {
		return nil, fmt.Errorf("invalid asset diff change %q", change)
	}
	field = strings.TrimSpace(field)
	if len(field) > 128 {
		return nil, fmt.Errorf("asset diff field is too long")
	}
	var (
		total   int
		added   int
		changed int
		removed int
		matched int
		fields  []byte
		raw     []byte
	)
	err := s.db.QueryRow(`
WITH current_assets AS (
    SELECT DISTINCT ON (asset_key) asset_key, kind, observed_at, data
    FROM scan_observations
    WHERE job_id=$1
    ORDER BY asset_key, observed_at DESC, id DESC
),
base_assets AS (
    SELECT DISTINCT ON (asset_key) asset_key, kind, observed_at, data
    FROM scan_observations
    WHERE job_id=$2
    ORDER BY asset_key, observed_at DESC, id DESC
),
diff AS (
    SELECT COALESCE(c.asset_key, b.asset_key) AS asset_key,
           CASE
               WHEN b.asset_key IS NULL THEN 'added'
               WHEN c.asset_key IS NULL THEN 'removed'
               ELSE 'changed'
           END AS change,
           c.kind AS current_kind,
           c.observed_at AS current_observed_at,
           c.data AS current_data,
           b.kind AS base_kind,
           b.observed_at AS base_observed_at,
           b.data AS base_data
    FROM current_assets c
    FULL OUTER JOIN base_assets b USING (asset_key)
    WHERE c.asset_key IS NULL
       OR b.asset_key IS NULL
       OR c.kind IS DISTINCT FROM b.kind
       OR c.data IS DISTINCT FROM b.data
),
field_changes AS (
    SELECT d.asset_key,
           k.key AS field,
           left(COALESCE(
               CASE WHEN jsonb_typeof(d.base_data->k.key)='string'
                    THEN d.base_data->>k.key
                    ELSE (d.base_data->k.key)::text END, ''
           ), `+fmt.Sprint(scanDiffMaxFieldValue)+`) AS before,
           left(COALESCE(
               CASE WHEN jsonb_typeof(d.current_data->k.key)='string'
                    THEN d.current_data->>k.key
                    ELSE (d.current_data->k.key)::text END, ''
           ), `+fmt.Sprint(scanDiffMaxFieldValue)+`) AS after
    FROM diff d
    CROSS JOIN LATERAL (
        SELECT jsonb_object_keys(COALESCE(d.current_data,'{}'::jsonb)) AS key
        UNION
        SELECT jsonb_object_keys(COALESCE(d.base_data,'{}'::jsonb)) AS key
    ) k
    WHERE d.change='changed'
      AND d.current_data->k.key IS DISTINCT FROM d.base_data->k.key
    UNION ALL
    SELECT d.asset_key,
           'asset_kind' AS field,
           left(COALESCE(d.base_kind,''), 80) AS before,
           left(COALESCE(d.current_kind,''), 80) AS after
    FROM diff d
    WHERE d.change='changed'
      AND d.current_kind IS DISTINCT FROM d.base_kind
),
change_agg AS (
    SELECT asset_key,
           count(*)::int AS changes_total,
           COALESCE(jsonb_agg(
               jsonb_build_object('field', field, 'before', before, 'after', after)
               ORDER BY field
           ) FILTER (WHERE rn <= `+fmt.Sprint(scanDiffMaxFields)+`), '[]'::jsonb) AS changes
    FROM (
        SELECT field_changes.*,
               row_number() OVER (PARTITION BY asset_key ORDER BY field) AS rn
        FROM field_changes
    ) numbered
    GROUP BY asset_key
),
filtered AS (
    SELECT d.*,
           COALESCE(a.changes_total, 0)::int AS changes_total,
           COALESCE(a.changes, '[]'::jsonb) AS changes
    FROM diff d
    LEFT JOIN change_agg a USING (asset_key)
    WHERE ($4 = '' OR d.change = $4)
      AND ($5 = '' OR (
          d.change = 'changed'
          AND EXISTS (
              SELECT 1 FROM field_changes f
              WHERE f.asset_key = d.asset_key AND f.field = $5
          )
      ))
)
SELECT stats.total,
       stats.added,
       stats.changed,
       stats.removed,
       stats.matched,
       COALESCE(fields.fields, '[]'::jsonb),
       COALESCE(items.items, '[]'::jsonb)
FROM (
    SELECT count(*)::int AS total,
           count(*) FILTER (WHERE change='added')::int AS added,
           count(*) FILTER (WHERE change='changed')::int AS changed,
           count(*) FILTER (WHERE change='removed')::int AS removed,
           (SELECT count(*)::int FROM filtered) AS matched
    FROM diff
) stats
CROSS JOIN (
    SELECT jsonb_agg(field ORDER BY occurrences DESC, field) AS fields
    FROM (
        SELECT field, count(*) AS occurrences
        FROM field_changes
        GROUP BY field
    ) f
) fields
CROSS JOIN (
    SELECT jsonb_agg(jsonb_build_object(
               'asset_key', asset_key,
               'change', change,
               'changes', changes,
               'changes_total', changes_total,
               'current', CASE WHEN current_kind IS NULL THEN NULL ELSE jsonb_build_object(
                   'kind', current_kind,
                   'observed_at', current_observed_at,
                   'data', current_data
               ) END,
               'base', CASE WHEN base_kind IS NULL THEN NULL ELSE jsonb_build_object(
                   'kind', base_kind,
                   'observed_at', base_observed_at,
                   'data', base_data
               ) END
           ) ORDER BY CASE change WHEN 'added' THEN 0 WHEN 'changed' THEN 1 ELSE 2 END,
                      asset_key) AS items
    FROM (
        SELECT *
        FROM filtered
        ORDER BY CASE change WHEN 'added' THEN 0 WHEN 'changed' THEN 1 ELSE 2 END,
                 asset_key
        LIMIT $3
    ) picked
) items`, jobID, baseJobID, limit, change, field).Scan(
		&total, &added, &changed, &removed, &matched, &fields, &raw)
	if err != nil {
		return nil, err
	}
	items := []scan.AssetDiffItem{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, fmt.Errorf("decode asset diff: %w", err)
		}
	}
	for i := range items {
		items[i].ChangesTruncated = items[i].ChangesTotal > len(items[i].Changes)
		for j := range items[i].Changes {
			if scanDiffSensitiveField(items[i].Changes[j].Field) {
				items[i].Changes[j].Before = "[redacted]"
				items[i].Changes[j].After = "[redacted]"
			}
		}
	}
	fieldList := []string{}
	if len(fields) > 0 {
		if err := json.Unmarshal(fields, &fieldList); err != nil {
			return nil, fmt.Errorf("decode asset diff fields: %w", err)
		}
	}
	return &scan.JobAssetDiff{
		JobID:     jobID,
		BaseJobID: baseJobID,
		Change:    change,
		Field:     field,
		Added:     added,
		Changed:   changed,
		Removed:   removed,
		Total:     total,
		Matched:   matched,
		Fields:    fieldList,
		Limit:     limit,
		Truncated: matched > len(items),
		Items:     items,
	}, nil
}

func validScanDiffChange(change string) bool {
	switch change {
	case "added", "changed", "removed":
		return true
	default:
		return false
	}
}

func scanDiffSensitiveField(field string) bool {
	field = strings.ToLower(field)
	for _, token := range []string{
		"authorization", "cookie", "password", "passwd", "secret", "token",
		"credential", "api_key", "api-key", "apikey", "session", "csrf", "xsrf",
		"header",
	} {
		if strings.Contains(field, token) {
			return true
		}
	}
	return false
}

// ListScanJobCandidates returns candidates; none of them is a finding. An
// empty category returns every category, otherwise the result is filtered to
// vulnerability / takeover / secret / exposure.
func (s *ScanStore) ListScanJobCandidates(jobID int64, limit int, category string) ([]scan.Candidate, error) {
	return s.ListScanJobCandidatesFiltered(jobID, limit, category, false)
}

// ListScanJobCandidatesFiltered additionally decides whether candidates that
// were already seen by an earlier job are returned. The default view hides
// duplicates so the list reads as one issue per company; includeDuplicates
// exposes the per-job rows for audit.
func (s *ScanStore) ListScanJobCandidatesFiltered(jobID int64, limit int, category string, includeDuplicates bool) ([]scan.Candidate, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `
SELECT c.id, c.job_id, c.run_id, c.observation_id, c.finding_id, c.engine, c.severity, c.title,
       c.asset_key, c.category, c.state, c.data, c.fingerprint, c.duplicate_of,
       canon.job_id, c.created_at, c.updated_at
FROM scan_candidates c
LEFT JOIN scan_candidates canon ON canon.id = c.duplicate_of
WHERE c.job_id=$1`
	args := []any{jobID}
	if !includeDuplicates {
		query += " AND c.duplicate_of IS NULL"
	}
	if category != "" {
		if !scan.ValidCandidateCategory(category) {
			return nil, fmt.Errorf("invalid candidate category %q", category)
		}
		query += fmt.Sprintf(" AND c.category=$%d", len(args)+1)
		args = append(args, category)
	}
	query += fmt.Sprintf(" ORDER BY c.id DESC LIMIT $%d", len(args)+1)
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.Candidate{}
	for rows.Next() {
		var (
			c         scan.Candidate
			obsID     sql.NullInt64
			finding   sql.NullInt64
			duplicate sql.NullInt64
			canonJob  sql.NullInt64
			raw       []byte
		)
		if err := rows.Scan(&c.ID, &c.JobID, &c.RunID, &obsID, &finding, &c.Engine,
			&c.Severity, &c.Title, &c.AssetKey, &c.Category, &c.State, &raw,
			&c.Fingerprint, &duplicate, &canonJob, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.ObservationID = nullInt64Ptr(obsID)
		c.FindingID = nullInt64Ptr(finding)
		c.DuplicateOf = nullInt64Ptr(duplicate)
		c.CanonicalJobID = nullInt64Ptr(canonJob)
		c.Data = rawJSONOrObject(raw)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *ScanStore) resolveScanScope(taskID, companyID int64, scope scan.Scope) (json.RawMessage, error) {
	resolution, err := s.expandScopeFromAssets(companyID, &scope)
	if err != nil {
		return nil, err
	}
	approval := map[string]any{
		"kind":       "operator",
		"task_id":    nil,
		"company_id": nil,
		"checked_at": time.Now().UTC(),
	}
	if taskID > 0 {
		approval["kind"] = "task"
		approval["task_id"] = taskID
	}
	if companyID > 0 {
		approval["company_id"] = companyID
	}
	if taskID > 0 {
		rows, err := s.db.Query(`
SELECT kind, company_id, domain, net::text, value
FROM task_scope
WHERE task_id=$1 AND approved_by_operator`, taskID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var rules []scopeRule
		for rows.Next() {
			var (
				kind    string
				cid     sql.NullInt64
				domain  sql.NullString
				netText sql.NullString
				value   sql.NullString
			)
			if err := rows.Scan(&kind, &cid, &domain, &netText, &value); err != nil {
				return nil, err
			}
			r := scopeRule{kind: kind, domain: domain.String, network: netText.String, value: value.String}
			if cid.Valid {
				r.companyID = cid.Int64
			}
			rules = append(rules, r)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(rules) == 0 {
			return nil, errors.New("task has no operator-approved scope")
		}
		var companyRules []scopeRule
		for _, r := range rules {
			if r.kind == "company" && (companyID == 0 || r.companyID == companyID || r.companyID == 0) {
				extra, err := s.companyScopeRules(r.companyID)
				if err != nil {
					return nil, err
				}
				companyRules = append(companyRules, extra...)
			}
		}
		rules = append(rules, companyRules...)
		if err := scopeCoveredByRules(scope, rules); err != nil {
			return nil, err
		}
	} else if companyID > 0 {
		rules, err := s.companyScopeRules(companyID)
		if err != nil {
			return nil, err
		}
		if len(rules) > 0 {
			if err := scopeCoveredByRules(scope, rules); err != nil {
				return nil, err
			}
			approval["kind"] = "company"
		}
	}
	payload := map[string]any{
		"root_domains":   scope.RootDomains,
		"subdomains":     scope.Subdomains,
		"ips":            scope.IPs,
		"cidrs":          scope.CIDRs,
		"urls":           scope.URLs,
		"company_assets": scope.CompanyAssets,
		"icps":           scope.ICPs,
		"approval":       approval,
	}
	if resolution != nil {
		payload["resolution"] = resolution
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

type scopeRule struct {
	kind      string
	companyID int64
	domain    string
	network   string
	value     string
}

func (s *ScanStore) companyScopeRules(companyID int64) ([]scopeRule, error) {
	if companyID <= 0 {
		return nil, nil
	}
	rows, err := s.db.Query(`
SELECT kind, domain, net::text, value
FROM company_scope
WHERE company_id=$1 AND approved_by_operator`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rules []scopeRule
	for rows.Next() {
		var (
			r       scopeRule
			domain  sql.NullString
			netText sql.NullString
			value   sql.NullString
		)
		if err := rows.Scan(&r.kind, &domain, &netText, &value); err != nil {
			return nil, err
		}
		r.companyID = companyID
		r.domain = domain.String
		r.network = netText.String
		r.value = value.String
		rules = append(rules, r)
	}
	return rules, rows.Err()
}

func scopeCoveredByRules(scope scan.Scope, rules []scopeRule) error {
	domainApproved := func(host string) bool {
		for _, r := range rules {
			d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.domain)), ".")
			if d == "" {
				d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.value)), ".")
			}
			if d == "" {
				continue
			}
			if host == d || strings.HasSuffix(host, "."+d) {
				return true
			}
		}
		return false
	}
	ipApproved := func(raw string) bool {
		ip := net.ParseIP(raw)
		if ip == nil {
			return false
		}
		for _, r := range rules {
			if r.kind == "ip" && (r.domain == raw || r.value == raw || r.network == raw) {
				return true
			}
			if r.network != "" {
				if _, n, err := net.ParseCIDR(r.network); err == nil && n.Contains(ip) {
					return true
				}
			}
		}
		return false
	}
	for _, d := range scope.RootDomains {
		if !domainApproved(d) {
			return fmt.Errorf("target %q is outside operator-approved scope", d)
		}
	}
	for _, d := range scope.Subdomains {
		if !domainApproved(d) {
			return fmt.Errorf("target %q is outside operator-approved scope", d)
		}
	}
	for _, ip := range scope.IPs {
		if !ipApproved(ip) {
			return fmt.Errorf("target %q is outside operator-approved scope", ip)
		}
	}
	for _, c := range scope.CIDRs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			return err
		}
		ones, _ := n.Mask.Size()
		covered := false
		for _, r := range rules {
			if r.network == "" {
				continue
			}
			_, rn, err := net.ParseCIDR(r.network)
			if err != nil {
				continue
			}
			rOnes, _ := rn.Mask.Size()
			if rn.Contains(n.IP) && rOnes <= ones {
				covered = true
				break
			}
		}
		if !covered {
			return fmt.Errorf("target %q is outside operator-approved scope", c)
		}
	}
	for _, u := range scope.URLs {
		host, _ := scanURLHost(u)
		if host == "" || (!domainApproved(host) && !ipApproved(host)) {
			return fmt.Errorf("target %q is outside operator-approved scope", u)
		}
	}
	return nil
}

func scanURLHost(raw string) (string, string) {
	if u, err := url.Parse(raw); err == nil {
		return strings.ToLower(u.Hostname()), u.Scheme
	}
	return "", ""
}

// advanceScanJob is the single state machine step used after start and after
// each result. Callers hold the job row lock. notifyFinish is false only for the
// pre-start call, which runs before the job's status is made runnable.
func advanceScanJob(tx *sql.Tx, jobID int64, notifyFinish bool) error {
	var jobStatus string
	var scopeRaw []byte
	if err := tx.QueryRow(`SELECT status, scope_snapshot FROM scan_jobs WHERE id=$1 FOR UPDATE`, jobID).Scan(&jobStatus, &scopeRaw); err != nil {
		return err
	}
	scope, err := scan.ParseScope(scopeRaw)
	if err != nil {
		return err
	}
	steps, err := loadStepsTx(tx, jobID)
	if err != nil {
		return err
	}
	terminal := map[int64]bool{}
	anyFailed := false
	anyWork := false
	for _, st := range steps {
		items, err := loadWorkItemsTx(tx, st.ID)
		if err != nil {
			return err
		}
		depsDone := true
		for _, dep := range st.DependsOn {
			if !terminal[dep] {
				depsDone = false
				break
			}
		}
		if len(items) == 0 {
			if !depsDone {
				if st.State != scan.StepStatusPending {
					if _, err := tx.Exec(`UPDATE scan_steps SET state='pending' WHERE id=$1`, st.ID); err != nil {
						return err
					}
				}
				continue
			}
			candidates, err := stageInputsTx(tx, jobID, st, scope)
			if err != nil {
				return err
			}
			if len(candidates) == 0 {
				if _, err := tx.Exec(`UPDATE scan_steps SET state='skipped' WHERE id=$1`, st.ID); err != nil {
					return err
				}
				terminal[st.ID] = true
				continue
			}
			if err := createWorkItemsTx(tx, jobID, st, candidates); err != nil {
				return err
			}
			items, err = loadWorkItemsTx(tx, st.ID)
			if err != nil {
				return err
			}
		}
		anyWork = true
		pending := false
		failed := false
		for _, it := range items {
			switch it.State {
			case scan.WorkItemStatusPending, scan.WorkItemStatusLeased, scan.WorkItemStatusRunning:
				pending = true
			case scan.WorkItemStatusFailed, scan.WorkItemStatusExpired:
				failed = true
			}
		}
		if pending {
			state := scan.StepStatusReady
			if anyRunning(items) {
				state = scan.StepStatusRunning
			}
			if _, err := tx.Exec(`UPDATE scan_steps SET state=$1 WHERE id=$2`, state, st.ID); err != nil {
				return err
			}
			continue
		}
		state := scan.StepStatusDone
		if failed {
			state = scan.StepStatusFailed
			anyFailed = true
		}
		if _, err := tx.Exec(`UPDATE scan_steps SET state=$1 WHERE id=$2`, state, st.ID); err != nil {
			return err
		}
		terminal[st.ID] = true
	}
	allTerminal := true
	for _, st := range steps {
		if !terminal[st.ID] {
			allTerminal = false
			break
		}
	}
	switch {
	case !allTerminal:
		if jobStatus != scan.JobStatusPaused {
			_, err = tx.Exec(`UPDATE scan_jobs SET status='running' WHERE id=$1 AND status IN ('queued','running')`, jobID)
		}
	case anyFailed:
		err = finishScanJobTx(tx, jobID, jobStatus, scan.JobStatusPartial, notifyFinish)
	default:
		if !anyWork {
			err = finishScanJobTx(tx, jobID, jobStatus, scan.JobStatusFailed, notifyFinish)
		} else {
			err = finishScanJobTx(tx, jobID, jobStatus, scan.JobStatusCompleted, notifyFinish)
		}
	}
	return err
}

// finishScanJobTx moves a job into a terminal status exactly once and queues the
// completion notification in the same transaction.
//
// The status guard is what makes the event idempotent: later advance calls after
// the job is already terminal update zero rows and therefore must not queue
// another notification. Persisting the event in the same transaction as the
// status change means the message can never describe a completion that did not
// commit.
func finishScanJobTx(tx *sql.Tx, jobID int64, prevStatus, nextStatus string, notifyFinish bool) error {
	if prevStatus == scan.JobStatusCancelled || prevStatus == nextStatus {
		// A cancelled job must stay cancelled, and a repeated advance on an
		// already-terminal job must not emit a second notification.
		return nil
	}
	if prevStatus != scan.JobStatusQueued && prevStatus != scan.JobStatusRunning && prevStatus != scan.JobStatusPaused {
		return nil
	}
	var res sql.Result
	var err error
	if nextStatus == scan.JobStatusFailed {
		res, err = tx.Exec(`UPDATE scan_jobs SET status=$1, finished_at=now(), error='no scan targets matched the profile or job filters' WHERE id=$2 AND status IN ('queued','running','paused')`, nextStatus, jobID)
	} else {
		res, err = tx.Exec(`UPDATE scan_jobs SET status=$1, finished_at=now() WHERE id=$2 AND status IN ('queued','running','paused')`, nextStatus, jobID)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Somebody else already moved the job; do not duplicate the event.
		return nil
	}
	if notifyFinish {
		queueScanJobFinishedTx(tx, jobID, nextStatus)
	}
	return nil
}

// queueScanJobFinishedTx writes a best-effort completion event. It never returns
// an error: RecordNotificationEventTx already isolates its own failures with a
// savepoint, and a notification problem must not roll back the scan result.
func queueScanJobFinishedTx(tx *sql.Tx, jobID int64, status string) {
	var (
		jobName    string
		company    string
		startedAt  sql.NullTime
		finishedAt sql.NullTime
		assets     int64
		candidates int64
	)
	err := tx.QueryRow(`
SELECT j.name, COALESCE(c.name, ''), j.started_at, j.finished_at,
       (SELECT count(DISTINCT asset_key) FROM scan_observations WHERE job_id=j.id),
       (SELECT count(*) FROM scan_candidates WHERE job_id=j.id AND duplicate_of IS NULL)
FROM scan_jobs j
LEFT JOIN companies c ON c.id=j.company_id
WHERE j.id=$1`, jobID).Scan(&jobName, &company, &startedAt, &finishedAt, &assets, &candidates)
	if err != nil {
		slog.Error("[scan] failed to load job for completion notification", "job", jobID, "err", err)
		return
	}
	duration := int64(0)
	if startedAt.Valid && finishedAt.Valid {
		duration = int64(finishedAt.Time.Sub(startedAt.Time).Seconds())
		if duration < 0 {
			duration = 0
		}
	}
	var base string
	_ = tx.QueryRow(`SELECT value FROM settings WHERE key='notify_public_base_url'`).Scan(&base)
	detailURL := ""
	if base = strings.TrimRight(strings.TrimSpace(base), "/"); base != "" {
		detailURL = fmt.Sprintf("%s/scan/jobs/detail?id=%d", base, jobID)
	}
	headline := fmt.Sprintf("Scan job %s: %s", status, jobName)
	parts := []string{
		fmt.Sprintf("Company: %s", fallbackText(company, "-")),
		fmt.Sprintf("Status: %s", status),
		fmt.Sprintf("Assets: %d", assets),
		fmt.Sprintf("Candidates: %d", candidates),
		fmt.Sprintf("Duration: %s", formatScanDuration(duration)),
	}
	snap := notify.Snapshot{
		Kind:            notify.EventScanJobFinished,
		Headline:        headline,
		Summary:         strings.Join(parts, " · "),
		DetailURL:       detailURL,
		JobID:           jobID,
		JobName:         jobName,
		JobStatus:       status,
		CompanyName:     company,
		AssetCount:      assets,
		CandidateCount:  candidates,
		DurationSeconds: duration,
	}
	RecordNotificationEventTx(context.Background(), tx, notify.EventScanJobFinished, 0, snap)
}

func fallbackText(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// formatScanDuration renders a duration for notification text, e.g. 45s or 5m32s.
func formatScanDuration(seconds int64) string {
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	minutes := seconds / 60
	rest := seconds % 60
	if minutes < 60 {
		return fmt.Sprintf("%dm%ds", minutes, rest)
	}
	hours := minutes / 60
	minutes %= 60
	return fmt.Sprintf("%dh%dm", hours, minutes)
}

func anyRunning(items []scan.WorkItem) bool {
	for _, it := range items {
		if it.State == scan.WorkItemStatusLeased || it.State == scan.WorkItemStatusRunning {
			return true
		}
	}
	return false
}

func loadStepsTx(tx *sql.Tx, jobID int64) ([]scan.Step, error) {
	rows, err := tx.Query(`
SELECT id, job_id, stage, ordinal, state, array_to_json(depends_on)::text, config, created_at
FROM scan_steps WHERE job_id=$1 ORDER BY ordinal, id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []scan.Step
	for rows.Next() {
		var (
			st     scan.Step
			deps   string
			config []byte
		)
		if err := rows.Scan(&st.ID, &st.JobID, &st.Stage, &st.Ordinal, &st.State, &deps, &config, &st.CreatedAt); err != nil {
			return nil, err
		}
		st.DependsOn = []int64{}
		_ = json.Unmarshal([]byte(deps), &st.DependsOn)
		st.Config = rawJSONOrObject(config)
		out = append(out, st)
	}
	return out, rows.Err()
}

func loadWorkItemsTx(tx *sql.Tx, stepID int64) ([]scan.WorkItem, error) {
	rows, err := tx.Query(`
SELECT id, state FROM scan_work_items WHERE step_id=$1`, stepID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []scan.WorkItem
	for rows.Next() {
		var it scan.WorkItem
		if err := rows.Scan(&it.ID, &it.State); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

type stepConfig struct {
	DefinitionID string         `json:"definition_id"`
	Engine       string         `json:"engine"`
	Input        string         `json:"input"`
	BatchSize    int            `json:"batch_size"`
	Params       map[string]any `json:"params"`
}

func decodeStepConfig(raw json.RawMessage) stepConfig {
	var cfg stepConfig
	_ = json.Unmarshal(raw, &cfg)
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 50
	}
	return cfg
}

func stageInputsTx(tx *sql.Tx, jobID int64, st scan.Step, scope scan.Scope) ([]string, error) {
	targets, err := stageInputsRawTx(tx, jobID, st, scope)
	if err != nil {
		return nil, err
	}
	return filterStageTargetsTx(tx, jobID, targets)
}

func stageInputsRawTx(tx *sql.Tx, jobID int64, st scan.Step, scope scan.Scope) ([]string, error) {
	cfg := decodeStepConfig(st.Config)
	if cfg.Input == "root_domain" || cfg.Input == "cidr" {
		return scopeTargets(scope, cfg.Input), nil
	}
	var out []string
	if len(st.DependsOn) == 0 {
		out = scopeTargets(scope, cfg.Input)
	} else {
		rows, err := tx.Query(`
SELECT o.kind, o.asset_key
FROM scan_observations o
JOIN scan_work_items w ON w.job_id=o.job_id
JOIN scan_runs r ON r.id=o.run_id
WHERE o.job_id=$1 AND w.step_id = ANY($2::bigint[]) AND r.work_item_id=w.id`, jobID, int64Array(st.DependsOn))
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for rows.Next() {
			var kind, key string
			if err := rows.Scan(&kind, &key); err != nil {
				rows.Close()
				return nil, err
			}
			if !inputKindMatches(cfg.Input, kind, key) || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, key)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	sort.Strings(out)
	return out, nil
}

// jobTargetFilters are the operator-facing knobs stored in scan_jobs.options.
// ExcludePatterns is a case-insensitive substring list; ExcludeKnownAssets
// drops targets that already exist in the job company's asset library, which is
// the task-level "do not scan what we already have" dedupe switch.
type jobTargetFilters struct {
	ExcludePatterns    []string `json:"exclude_patterns"`
	ExcludeKnownAssets bool     `json:"exclude_known_assets"`
}

func filterStageTargetsTx(tx *sql.Tx, jobID int64, targets []string) ([]string, error) {
	var (
		companyID sql.NullInt64
		raw       []byte
	)
	if err := tx.QueryRow(`SELECT company_id, options FROM scan_jobs WHERE id=$1`, jobID).Scan(&companyID, &raw); err != nil {
		return nil, err
	}
	var filters jobTargetFilters
	_ = json.Unmarshal(raw, &filters)
	if len(filters.ExcludePatterns) == 0 && !filters.ExcludeKnownAssets {
		return targets, nil
	}
	var known map[string]bool
	if filters.ExcludeKnownAssets && companyID.Valid {
		known = map[string]bool{}
		rows, err := tx.Query(`SELECT COALESCE(domain,''), COALESCE(ip,''), COALESCE(url,'')
FROM assets WHERE company_id=$1`, companyID.Int64)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var domain, ip, rawURL string
			if err := rows.Scan(&domain, &ip, &rawURL); err != nil {
				rows.Close()
				return nil, err
			}
			addKnownAssetKeys(known, domain, ip, rawURL)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return applyJobTargetFilters(targets, filters.ExcludePatterns, known), nil
}

// applyJobTargetFilters is pure so the matching rules can be unit-tested
// without a database. Patterns intentionally use substring matching rather
// than glob/regex: an operator typing "dev." means "anything under the dev
// namespace", and a typo can never turn the filter into a silently disabled
// regex.
func applyJobTargetFilters(targets, patterns []string, known map[string]bool) []string {
	normalizedPatterns := make([]string, 0, len(patterns))
	for _, p := range patterns {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			normalizedPatterns = append(normalizedPatterns, p)
		}
	}
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		key := normalizeTargetKey(target)
		hostKey := ""
		if u, err := url.Parse(target); err == nil && u.Hostname() != "" {
			hostKey = normalizeTargetKey(u.Hostname())
		}
		if known != nil {
			if key != "" && known[key] {
				continue
			}
			if hostKey != "" && known[hostKey] {
				continue
			}
		}
		excluded := false
		for _, p := range normalizedPatterns {
			if strings.Contains(strings.ToLower(target), p) || (key != "" && strings.Contains(key, p)) {
				excluded = true
				break
			}
		}
		if !excluded {
			out = append(out, target)
		}
	}
	return out
}

func addKnownAssetKeys(set map[string]bool, domain, ip, rawURL string) {
	for _, v := range []string{domain, ip} {
		if k := normalizeTargetKey(v); k != "" {
			set[k] = true
		}
	}
	if rawURL == "" {
		return
	}
	if k := normalizeTargetKey(rawURL); k != "" {
		set[k] = true
	}
	if u, err := url.Parse(rawURL); err == nil {
		if host := normalizeTargetKey(u.Hostname()); host != "" {
			set[host] = true
		}
	}
}

func normalizeTargetKey(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.TrimPrefix(raw, "*.")
	raw = strings.TrimSuffix(raw, "/")
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return host
	}
	return raw
}

func scopeTargets(scope scan.Scope, input string) []string {
	switch input {
	case "root_domain":
		return append([]string(nil), scope.RootDomains...)
	case "domain":
		return append(append([]string(nil), scope.RootDomains...), scope.Subdomains...)
	case "subdomain":
		return append([]string(nil), scope.Subdomains...)
	case "ip":
		return append([]string(nil), scope.IPs...)
	case "cidr":
		return append([]string(nil), scope.CIDRs...)
	case "url", "http_url":
		return append([]string(nil), scope.URLs...)
	case "host":
		return append(append([]string(nil), scope.RootDomains...), append(scope.Subdomains, append(scope.IPs, scope.URLs...)...)...)
	case "service":
		return append([]string(nil), scope.URLs...)
	}
	return nil
}

func inputKindMatches(input, kind, key string) bool {
	isURL := strings.HasPrefix(key, "http://") || strings.HasPrefix(key, "https://")
	isIP := net.ParseIP(key) != nil
	switch input {
	case "domain":
		return (kind == "root_domain" || kind == "subdomain") && !isURL && !isIP
	case "subdomain":
		return kind == "subdomain" && !isURL && !isIP
	case "host":
		return (kind == "subdomain" || kind == "ip") && !isURL
	case "ip":
		return kind == "ip" || isIP
	case "url", "http_url", "service":
		return isURL
	}
	return false
}

func createWorkItemsTx(tx *sql.Tx, jobID int64, st scan.Step, targets []string) error {
	cfg := decodeStepConfig(st.Config)
	if strings.TrimSpace(cfg.Engine) == "" {
		return errors.New("scan step has no engine")
	}
	spec, ok := scan.EngineSpecFor(cfg.Engine)
	if !ok {
		return fmt.Errorf("unknown scan engine %q", cfg.Engine)
	}
	batch := workItemBatchSize(cfg)
	targets, err := filterCDNTargetsTx(tx, jobID, st.ID, cfg.Engine, cfg.Params, targets)
	if err != nil {
		return err
	}
	if cfg.Engine == "rustscan" {
		if _, v6 := splitTargetsByIPVersion(targets); len(v6) > 0 {
			return fmt.Errorf("stage %d uses rustscan, which supports IPv4 targets only; use naabu for IPv6", st.ID)
		}
	}
	// nmap cannot mix address families in one invocation and naabu only scans
	// IPv4 unless told otherwise. Plan separate work items for literal IPv6
	// targets so the node can pass -6 / -iv 6 without guessing per chunk.
	groups := [][]string{targets}
	if cfg.Engine == "naabu" || cfg.Engine == "nmap" {
		if v4, v6 := splitTargetsByIPVersion(targets); len(v4) > 0 && len(v6) > 0 {
			groups = [][]string{v4, v6}
		}
	}
	params, err := resolveContentParamsTx(tx, cfg.Params)
	if err != nil {
		return err
	}
	for _, group := range groups {
		for i := 0; i < len(group); i += batch {
			end := i + batch
			if end > len(group) {
				end = len(group)
			}
			chunk := group[i:end]
			fields := map[string]any{
				"input":   cfg.Input,
				"targets": chunk,
				"format":  spec.OutputFormat,
			}
			if cfg.Engine == "nmap" || cfg.Engine == "fingerprintx" {
				protocol, _ := cfg.Params["protocol"].(string)
				ports, err := openPortsForTargetsTx(tx, chunk, protocol)
				if err != nil {
					return err
				}
				if len(ports) > 0 {
					fields["ports"] = ports
				}
			}
			inputs, _ := json.Marshal(fields)
			sum := sha256.Sum256([]byte(strings.Join(chunk, "\n")))
			key := spec.Engine + ":" + hex.EncodeToString(sum[:8])
			if _, err := tx.Exec(`
INSERT INTO scan_work_items(job_id, step_id, engine, input_key, inputs, params, state, priority)
VALUES ($1,$2,$3,$4,$5::jsonb,$6::jsonb,'pending',0)
ON CONFLICT (job_id, step_id, engine, input_key) DO NOTHING`,
				jobID, st.ID, spec.Engine, key, inputs, params); err != nil {
				return err
			}
		}
	}
	return nil
}

// splitTargetsByIPVersion separates literal IPv6 targets (addresses and
// CIDRs) from everything else. Hostnames stay in the default/IPv4 group:
// resolving them at plan time would make work-item creation depend on DNS and
// still would not tell nmap which family the operator intended.
func splitTargetsByIPVersion(targets []string) (v4, v6 []string) {
	for _, raw := range targets {
		target := strings.TrimSpace(raw)
		if target == "" {
			continue
		}
		isV6 := false
		if ip := net.ParseIP(strings.Trim(target, "[]")); ip != nil {
			isV6 = ip.To4() == nil
		} else if _, network, err := net.ParseCIDR(target); err == nil {
			isV6 = network.IP.To4() == nil
		}
		if isV6 {
			v6 = append(v6, raw)
		} else {
			v4 = append(v4, raw)
		}
	}
	return v4, v6
}

// resolveContentParamsTx makes the engine args point at the mounted content
// path before the work item is claimed. A node that predates the content
// downloader then fails loudly with "file not found" instead of silently
// running the built-in wordlist or template tree.
func resolveContentParamsTx(tx *sql.Tx, params map[string]any) ([]byte, error) {
	wordlistID, templateIDs, err := scan.ContentRefs(params)
	if err != nil {
		return nil, err
	}
	if wordlistID == 0 && len(templateIDs) == 0 {
		return json.Marshal(params)
	}
	out := make(map[string]any, len(params)+2)
	for key, value := range params {
		out[key] = value
	}
	if wordlistID > 0 {
		var kind string
		if err := tx.QueryRow(`SELECT kind FROM scan_content WHERE id=$1`, wordlistID).Scan(&kind); err != nil {
			return nil, fmt.Errorf("scan wordlist %d: %w", wordlistID, err)
		}
		if kind != "wordlist" {
			return nil, fmt.Errorf("scan content %d is a %s, not a wordlist", wordlistID, kind)
		}
		out["wordlist"] = fmt.Sprintf("/work/content-%d.txt", wordlistID)
	}
	if len(templateIDs) > 0 {
		templates := contentTemplateList(params["templates"])
		seen := map[string]bool{}
		for _, path := range templates {
			seen[path] = true
		}
		for _, id := range templateIDs {
			var kind string
			if err := tx.QueryRow(`SELECT kind FROM scan_content WHERE id=$1`, id).Scan(&kind); err != nil {
				return nil, fmt.Errorf("scan template %d: %w", id, err)
			}
			if kind != "nuclei_template" {
				return nil, fmt.Errorf("scan content %d is a %s, not a nuclei template", id, kind)
			}
			path := fmt.Sprintf("/work/content-%d.yaml", id)
			if !seen[path] {
				seen[path] = true
				templates = append(templates, path)
			}
		}
		out["templates"] = templates
	}
	return json.Marshal(out)
}

func contentTemplateList(value any) []string {
	var parts []string
	switch v := value.(type) {
	case string:
		parts = strings.Split(v, ",")
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
	case []string:
		parts = v
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func workItemBatchSize(cfg stepConfig) int {
	batch := cfg.BatchSize
	if batch <= 0 {
		batch = 50
	}
	// httpx screenshots spawn one headless browser per target. Large batches
	// exhaust small hosts, which then stalls the control plane and expires
	// otherwise healthy leases, so keep each screenshot work item bounded.
	if cfg.Engine == "httpx" && scanParamBool(cfg.Params, "screenshot", true) && batch > 20 {
		batch = 20
	}
	return batch
}

// scanParamBool reads a boolean scan-template parameter. JSON numbers and the
// usual "on/off" strings are accepted so operator-authored templates remain
// forgiving.
func scanParamBool(params map[string]any, key string, fallback bool) bool {
	value, ok := params[key]
	if !ok {
		return fallback
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	case float64:
		return v != 0
	case int:
		return v != 0
	}
	return fallback
}

// filterCDNTargetsTx drops targets whose HTTP asset was already classified as
// CDN-fronted. Port scanning a CDN edge produces the CDN's open ports and says
// nothing about the customer origin, so skipping these targets is the default
// for naabu and rustscan stages. Templates can opt back in with
// {"skip_cdn": false}.
func filterCDNTargetsTx(tx *sql.Tx, jobID, stepID int64, engine string, params map[string]any, targets []string) ([]string, error) {
	if (engine != "naabu" && engine != "rustscan") || len(targets) == 0 ||
		!scanParamBool(params, "skip_cdn", true) {
		return targets, nil
	}
	skip := map[string]CDNPreflightRow{}
	preflight, err := cdnSkipTargetsTx(tx, targets)
	if err != nil {
		return nil, err
	}
	for host, row := range preflight {
		skip[host] = row
	}
	rows, err := tx.Query(`
SELECT COALESCE(domain,''), COALESCE(ip,''), COALESCE(cdn_name,'')
FROM assets
WHERE COALESCE(cdn_name,'') <> ''
  AND (domain = ANY($1::text[]) OR ip = ANY($1::text[]))`, marshalStringArray(targets))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var domain, ip, provider string
		if err := rows.Scan(&domain, &ip, &provider); err != nil {
			return nil, err
		}
		row := CDNPreflightRow{Provider: provider, Source: "asset-enrichment"}
		if domain != "" {
			skip[domain] = row
		}
		if ip != "" {
			skip[ip] = row
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(targets))
	evidence := make([]map[string]any, 0, len(skip))
	for _, target := range targets {
		row, skipped := skip[target]
		if !skipped {
			out = append(out, target)
			continue
		}
		evidence = append(evidence, map[string]any{
			"target": target, "provider": row.Provider, "cname": row.CNAME,
			"source": row.Source, "step_id": stepID,
		})
	}
	if len(evidence) > 0 {
		raw, err := json.Marshal(evidence)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`
UPDATE scan_jobs
SET options = jsonb_set(
    COALESCE(options, '{}'::jsonb),
    '{cdn_skips}',
    COALESCE(options->'cdn_skips', '[]'::jsonb) || $2::jsonb,
    true)
WHERE id=$1`, jobID, raw); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// openPortsForTargetsTx returns the comma-separated ports observed for each IP.
// The service stage uses this so nmap scans the ports naabu actually found
// instead of falling back to its own default top-1000 list. The scan protocol
// filters the list: "udp" keeps UDP observations, anything else keeps TCP
// (legacy rows without a protocol are TCP).
func openPortsForTargetsTx(tx *sql.Tx, targets []string, protocol string) (map[string]string, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	wantUDP := strings.EqualFold(strings.TrimSpace(protocol), "udp")
	wantBoth := strings.EqualFold(strings.TrimSpace(protocol), "both") ||
		strings.EqualFold(strings.TrimSpace(protocol), "tcp,udp") ||
		strings.EqualFold(strings.TrimSpace(protocol), "udp,tcp")
	rows, err := tx.Query(`
SELECT ip, array_to_json(open_ports)::text
FROM assets
WHERE type='ip' AND ip = ANY($1::text[])`, marshalStringArray(targets))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ip, raw string
		if err := rows.Scan(&ip, &raw); err != nil {
			return nil, err
		}
		var parsed []PortService
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			continue
		}
		seen := map[int]struct{}{}
		nums := make([]int, 0, len(parsed))
		for _, item := range parsed {
			if item.Port < 1 || item.Port > 65535 {
				continue
			}
			itemUDP := strings.EqualFold(item.Protocol, "udp")
			if !wantBoth && itemUDP != wantUDP {
				continue
			}
			if _, ok := seen[item.Port]; ok {
				continue
			}
			seen[item.Port] = struct{}{}
			nums = append(nums, item.Port)
		}
		if len(nums) == 0 {
			continue
		}
		sort.Ints(nums)
		parts := make([]string, 0, len(nums))
		for _, port := range nums {
			parts = append(parts, strconv.Itoa(port))
		}
		out[ip] = strings.Join(parts, ",")
	}
	return out, rows.Err()
}
