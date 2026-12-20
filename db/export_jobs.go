package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var ErrExportJobNotFound = errors.New("export job not found")
var ErrExportJobInvalidState = errors.New("export job is not in a valid state for this action")

type ExportJob struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	Format      string          `json:"format"`
	Status      string          `json:"status"`
	Params      json.RawMessage `json:"params"`
	Progress    int             `json:"progress"`
	Stage       string          `json:"stage"`
	Filename    string          `json:"filename"`
	ContentType string          `json:"content_type"`
	Result      []byte          `json:"-"`
	Error       string          `json:"error"`
	CreatedBy   string          `json:"created_by"`
	CreatedAt   time.Time       `json:"created_at"`
	StartedAt   *time.Time      `json:"started_at,omitempty"`
	HeartbeatAt *time.Time      `json:"heartbeat_at,omitempty"`
	FinishedAt  *time.Time      `json:"finished_at,omitempty"`
}

type ExportJobStore struct{ db *DB }

func (d *DB) ExportJobs() *ExportJobStore {
	return &ExportJobStore{db: d}
}

func (s *ExportJobStore) Create(ctx context.Context, kind, format string, params []byte, createdBy string) (*ExportJob, error) {
	if len(params) == 0 {
		params = []byte(`{}`)
	}
	job := &ExportJob{
		Kind: kind, Format: format, Params: append([]byte{}, params...), CreatedBy: createdBy,
	}
	err := s.db.QueryRowContext(ctx, `
INSERT INTO export_jobs(kind, format, params, created_by)
VALUES ($1,$2,$3::jsonb,$4)
RETURNING id, status, progress, stage, created_at`, kind, format, string(params), createdBy).Scan(
		&job.ID, &job.Status, &job.Progress, &job.Stage, &job.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return job, nil
}

func (s *ExportJobStore) Get(ctx context.Context, id int64, includeResult bool) (*ExportJob, error) {
	cols := `id, kind, format, status, params, progress, stage, filename, content_type, error,
	         created_by, created_at, started_at, heartbeat_at, finished_at`
	if includeResult {
		cols += ", result"
	}
	row := s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM export_jobs WHERE id=$1`, id)
	job := &ExportJob{}
	scans := []any{
		&job.ID, &job.Kind, &job.Format, &job.Status, &job.Params, &job.Progress,
		&job.Stage, &job.Filename, &job.ContentType, &job.Error, &job.CreatedBy,
		&job.CreatedAt, &job.StartedAt, &job.HeartbeatAt, &job.FinishedAt,
	}
	if includeResult {
		scans = append(scans, &job.Result)
	}
	err := row.Scan(scans...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrExportJobNotFound
	}
	if err != nil {
		return nil, err
	}
	if job.Status == "running" && job.HeartbeatAt != nil && time.Since(*job.HeartbeatAt) > 2*time.Minute {
		_, _ = s.db.ExecContext(ctx, `
UPDATE export_jobs SET status='failed', error=$2, finished_at=now()
WHERE id=$1 AND status='running'`, id, "worker heartbeat expired; retry the export")
		job.Status = "failed"
		job.Error = "worker heartbeat expired; retry the export"
	}
	return job, nil
}

func (s *ExportJobStore) MarkRunning(ctx context.Context, id int64, progress int, stage string) error {
	result, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='running', progress=$2, stage=$3, started_at=COALESCE(started_at,now()),
    heartbeat_at=now(), error=''
WHERE id=$1 AND status='queued'`, id, progress, stage)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrExportJobInvalidState
	}
	return nil
}

func (s *ExportJobStore) Progress(ctx context.Context, id int64, progress int, stage string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET progress=$2, stage=$3, heartbeat_at=now()
WHERE id=$1 AND status='running'`, id, progress, stage)
	if err != nil {
		return false, err
	}
	affected, _ := result.RowsAffected()
	return affected > 0, nil
}

func (s *ExportJobStore) Succeed(ctx context.Context, id int64, filename, contentType string, result []byte) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='succeeded', progress=100, stage='ready', filename=$2, content_type=$3,
    result=$4, error='', heartbeat_at=now(), finished_at=now()
WHERE id=$1 AND status='running'`, id, filename, contentType, result)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	return affected > 0, nil
}

func (s *ExportJobStore) Fail(ctx context.Context, id int64, message string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='failed', error=$2, stage='failed', heartbeat_at=now(), finished_at=now()
WHERE id=$1 AND status IN ('queued','running')`, id, message)
	return err
}

func (s *ExportJobStore) Cancel(ctx context.Context, id int64) (*ExportJob, error) {
	result, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='cancelled', stage='cancelled', error='', heartbeat_at=now(), finished_at=now()
WHERE id=$1 AND status IN ('queued','running')`, id)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		job, getErr := s.Get(ctx, id, false)
		if getErr != nil {
			return nil, getErr
		}
		if job.Status == "cancelled" {
			return job, nil
		}
		return nil, ErrExportJobInvalidState
	}
	return s.Get(ctx, id, false)
}

func (s *ExportJobStore) Retry(ctx context.Context, id int64, createdBy string) (*ExportJob, error) {
	old, err := s.Get(ctx, id, false)
	if err != nil {
		return nil, err
	}
	if old.Status != "failed" && old.Status != "cancelled" {
		return nil, fmt.Errorf("%w: only failed or cancelled exports can be retried", ErrExportJobInvalidState)
	}
	return s.Create(ctx, old.Kind, old.Format, old.Params, createdBy)
}
