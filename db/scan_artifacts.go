package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

// ErrScanArtifactNotFound is returned for an unknown artifact id.
var ErrScanArtifactNotFound = errors.New("scan artifact not found")

// ScanWorkLease identifies the job and run behind a valid lease.
type ScanWorkLease struct {
	JobID      int64
	RunID      int64
	WorkItemID int64
	LeaseEpoch int64
	InstanceID string
}

// ValidateScanWorkLease checks a lease without writing. The caller still must
// re-check on insert; this is only used to choose the artifact directory.
func (s *ScanStore) ValidateScanWorkLease(workItemID, nodeID, leaseEpoch int64, instanceID string) (*ScanWorkLease, error) {
	var l ScanWorkLease
	err := s.db.QueryRow(`
SELECT w.job_id, r.id, w.id, w.lease_epoch, w.lease_instance_id
FROM scan_work_items w
JOIN scan_runs r ON r.work_item_id=w.id AND r.status='running'
WHERE w.id=$1`, workItemID).
		Scan(&l.JobID, &l.RunID, &l.WorkItemID, &l.LeaseEpoch, &l.InstanceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanLeaseStale
	}
	if err != nil {
		return nil, err
	}
	if l.LeaseEpoch != leaseEpoch || l.InstanceID != instanceID {
		return nil, ErrScanLeaseStale
	}
	if nodeID > 0 {
		var leaseNode sql.NullInt64
		if err := s.db.QueryRow(`SELECT lease_node_id FROM scan_work_items WHERE id=$1`, workItemID).Scan(&leaseNode); err != nil {
			return nil, err
		}
		if !leaseNode.Valid || leaseNode.Int64 != nodeID {
			return nil, ErrScanLeaseStale
		}
	}
	return &l, nil
}

// InsertScanArtifact records a stored artifact after re-checking the lease.
func (s *ScanStore) InsertScanArtifact(workItemID, nodeID, leaseEpoch int64, instanceID, kind, filename, contentType string, size int64, sha, storagePath string) (*scan.Artifact, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var (
		jobID     int64
		runID     int64
		state     string
		epoch     int64
		leaseInst string
		leaseNode sql.NullInt64
	)
	err = tx.QueryRow(`
SELECT w.job_id, w.state, w.lease_epoch, w.lease_instance_id, r.id, w.lease_node_id
FROM scan_work_items w
JOIN scan_runs r ON r.work_item_id=w.id AND r.status='running'
WHERE w.id=$1 FOR UPDATE OF w`, workItemID).
		Scan(&jobID, &state, &epoch, &leaseInst, &runID, &leaseNode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanLeaseStale
	}
	if err != nil {
		return nil, err
	}
	if state != scan.WorkItemStatusLeased && state != scan.WorkItemStatusRunning {
		return nil, ErrScanWorkCancelled
	}
	if epoch != leaseEpoch || leaseInst != instanceID {
		return nil, ErrScanLeaseStale
	}
	if nodeID > 0 && (!leaseNode.Valid || leaseNode.Int64 != nodeID) {
		return nil, ErrScanLeaseStale
	}
	var id int64
	err = tx.QueryRow(`
INSERT INTO scan_artifacts(job_id, run_id, work_item_id, kind, filename, content_type,
                           size_bytes, sha256, storage_path)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT (run_id, sha256) DO UPDATE SET filename=EXCLUDED.filename
RETURNING id`,
		jobID, runID, workItemID, strings.TrimSpace(kind), sanitizeArtifactName(filename),
		strings.TrimSpace(contentType), size, strings.ToLower(strings.TrimSpace(sha)), storagePath).Scan(&id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetScanArtifact(id)
}

func sanitizeArtifactName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "artifact.bin"
	}
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "..", "_")
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// ListScanArtifacts returns artifacts for a job.
func (s *ScanStore) ListScanArtifacts(jobID int64) ([]scan.Artifact, error) {
	rows, err := s.db.Query(`
SELECT id, job_id, run_id, work_item_id, kind, filename, content_type,
       size_bytes, sha256, storage_path, created_at
FROM scan_artifacts WHERE job_id=$1 ORDER BY id DESC`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.Artifact{}
	for rows.Next() {
		var a scan.Artifact
		if err := rows.Scan(&a.ID, &a.JobID, &a.RunID, &a.WorkItemID, &a.Kind,
			&a.Filename, &a.ContentType, &a.SizeBytes, &a.SHA256, &a.StoragePath, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetScanArtifact returns one artifact or ErrScanArtifactNotFound.
func (s *ScanStore) GetScanArtifact(id int64) (*scan.Artifact, error) {
	var a scan.Artifact
	err := s.db.QueryRow(`
SELECT id, job_id, run_id, work_item_id, kind, filename, content_type,
       size_bytes, sha256, storage_path, created_at
FROM scan_artifacts WHERE id=$1`, id).
		Scan(&a.ID, &a.JobID, &a.RunID, &a.WorkItemID, &a.Kind, &a.Filename,
			&a.ContentType, &a.SizeBytes, &a.SHA256, &a.StoragePath, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanArtifactNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.StoragePath == "" {
		return nil, fmt.Errorf("artifact %d has no storage path", a.ID)
	}
	return &a, nil
}

// ListScreenshotStoragePaths returns distinct screenshot storage paths after
// the given cursor in ascending order. The thumbnail backfill uses it so
// content-addressed duplicate rows are only processed once.
func (s *ScanStore) ListScreenshotStoragePaths(after string, limit int) ([]string, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.db.Query(`
SELECT DISTINCT storage_path
FROM scan_artifacts
WHERE kind = 'screenshot' AND storage_path <> '' AND storage_path > $1
ORDER BY storage_path
LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0, limit)
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PurgedScanArtifact is one artifact row removed by the retention task. The
// caller removes StoragePath from disk after the transaction commits.
type PurgedScanArtifact struct {
	ID          int64
	StoragePath string
	SizeBytes   int64
}

// PurgeScanArtifactsBefore deletes artifact rows created before cutoff and
// returns their storage paths. It uses SKIP LOCKED so a concurrent download
// does not block the whole retention pass.
func (s *ScanStore) PurgeScanArtifactsBefore(cutoff time.Time, limit int) ([]PurgedScanArtifact, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`
SELECT id, storage_path, size_bytes
FROM scan_artifacts sa
WHERE created_at < $1
  AND NOT EXISTS (
      SELECT 1 FROM assets a
      WHERE a.screenshot_artifact_id = sa.id
  )
  AND NOT EXISTS (
      SELECT 1 FROM intranet_apps ia
      WHERE ia.screenshot_artifact_id = sa.id
  )
ORDER BY created_at, id
FOR UPDATE SKIP LOCKED
LIMIT $2`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	var items []PurgedScanArtifact
	ids := make([]int64, 0, limit)
	for rows.Next() {
		var item PurgedScanArtifact
		if err := rows.Scan(&item.ID, &item.StoragePath, &item.SizeBytes); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
		ids = append(ids, item.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, tx.Commit()
	}
	// An expired screenshot must not leave assets pointing at a row that no
	// longer exists: clear the reference in the same transaction as the delete.
	if _, err := tx.Exec(`
UPDATE assets SET screenshot_artifact_id=NULL
WHERE screenshot_artifact_id = ANY($1::bigint[])`, ids); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM scan_artifacts WHERE id = ANY($1::bigint[])`, ids); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}
