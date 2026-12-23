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

var ErrExportJobNotFound = errors.New("export job not found")
var ErrExportJobInvalidState = errors.New("export job is not in a valid state for this action")

type ExportJobOwner struct {
	UserID int64
	Name   string
}

type ExportJob struct {
	ID             int64           `json:"id"`
	Kind           string          `json:"kind"`
	Format         string          `json:"format"`
	Status         string          `json:"status"`
	Params         json.RawMessage `json:"params"`
	Meta           json.RawMessage `json:"meta"`
	Progress       int             `json:"progress"`
	Stage          string          `json:"stage"`
	Filename       string          `json:"filename"`
	ContentType    string          `json:"content_type"`
	Result         []byte          `json:"-"`
	Error          string          `json:"error"`
	CreatedBy      string          `json:"created_by"`
	OwnerUserID    *int64          `json:"owner_user_id,omitempty"`
	Attempts       int             `json:"attempts"`
	AcknowledgedAt *time.Time      `json:"acknowledged_at,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	StartedAt      *time.Time      `json:"started_at,omitempty"`
	HeartbeatAt    *time.Time      `json:"heartbeat_at,omitempty"`
	FinishedAt     *time.Time      `json:"finished_at,omitempty"`
}

type ExportJobStore struct{ db *DB }

func (d *DB) ExportJobs() *ExportJobStore {
	return &ExportJobStore{db: d}
}

const exportJobColumns = `id, kind, format, status, params, meta, progress, stage, filename, content_type,
	error, created_by, owner_user_id, attempts, acknowledged_at, created_at, started_at, heartbeat_at, finished_at`

func scanExportJob(scanner interface{ Scan(...any) error }, job *ExportJob, withResult bool) error {
	args := []any{
		&job.ID, &job.Kind, &job.Format, &job.Status, &job.Params, &job.Meta,
		&job.Progress, &job.Stage, &job.Filename, &job.ContentType, &job.Error,
		&job.CreatedBy, &job.OwnerUserID, &job.Attempts, &job.AcknowledgedAt,
		&job.CreatedAt, &job.StartedAt, &job.HeartbeatAt, &job.FinishedAt,
	}
	if withResult {
		args = append(args, &job.Result)
	}
	return scanner.Scan(args...)
}

func normalizeExportParam(raw []byte) []byte {
	if len(raw) == 0 {
		return []byte(`{}`)
	}
	return append([]byte{}, raw...)
}

func exportJobOwnerPredicate(alias string, owner ExportJobOwner, args *[]any) string {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	if owner.UserID > 0 && owner.Name != "" {
		*args = append(*args, owner.UserID, owner.Name)
		return fmt.Sprintf("(%sowner_user_id=$%d OR (%sowner_user_id IS NULL AND %screated_by=$%d))",
			prefix, len(*args)-1, prefix, prefix, len(*args))
	}
	if owner.UserID > 0 {
		*args = append(*args, owner.UserID)
		return fmt.Sprintf("%sowner_user_id=$%d", prefix, len(*args))
	}
	if owner.Name != "" {
		*args = append(*args, owner.Name)
		return fmt.Sprintf("%screated_by=$%d", prefix, len(*args))
	}
	return "FALSE"
}

func (s *ExportJobStore) Create(ctx context.Context, kind, format string, params []byte, createdBy string) (*ExportJob, error) {
	return s.CreateForOwner(ctx, kind, format, params, ExportJobOwner{Name: createdBy})
}

func (s *ExportJobStore) CreateForOwner(ctx context.Context, kind, format string, params []byte, owner ExportJobOwner) (*ExportJob, error) {
	if owner.Name == "" {
		owner.Name = "operator"
	}
	_, _ = s.CleanupFinished(ctx)
	var ownerID any
	if owner.UserID > 0 {
		ownerID = owner.UserID
	}
	job := &ExportJob{
		Kind: kind, Format: format, Params: normalizeExportParam(params), Meta: json.RawMessage(`{}`),
		CreatedBy: owner.Name,
	}
	err := s.db.QueryRowContext(ctx, `
INSERT INTO export_jobs(kind, format, params, created_by, owner_user_id)
VALUES ($1,$2,$3::jsonb,$4,$5)
RETURNING id, status, progress, stage, created_at, attempts, meta`,
		kind, format, string(job.Params), owner.Name, ownerID).Scan(
		&job.ID, &job.Status, &job.Progress, &job.Stage, &job.CreatedAt, &job.Attempts, &job.Meta,
	)
	if err != nil {
		return nil, err
	}
	if owner.UserID > 0 {
		id := owner.UserID
		job.OwnerUserID = &id
	}
	return job, nil
}

// Get is the worker/internal loader. HTTP handlers must use GetForOwner.
func (s *ExportJobStore) Get(ctx context.Context, id int64, includeResult bool) (*ExportJob, error) {
	cols := exportJobColumns
	if includeResult {
		cols += ", result"
	}
	job := &ExportJob{}
	err := scanExportJob(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM export_jobs WHERE id=$1`, id), job, includeResult)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrExportJobNotFound
	}
	return job, err
}

func (s *ExportJobStore) GetForOwner(ctx context.Context, id int64, owner ExportJobOwner, includeResult bool) (*ExportJob, error) {
	args := []any{id}
	where := exportJobOwnerPredicate("", owner, &args)
	cols := exportJobColumns
	if includeResult {
		cols += ", result"
	}
	job := &ExportJob{}
	err := scanExportJob(s.db.QueryRowContext(ctx,
		`SELECT `+cols+` FROM export_jobs WHERE id=$1 AND `+where, args...), job, includeResult)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrExportJobNotFound
	}
	return job, err
}

// List keeps the pre-ownership shape for internal callers and migrations.
func (s *ExportJobStore) List(ctx context.Context, createdBy, kind string, limit int) ([]ExportJob, error) {
	return s.ListForOwner(ctx, ExportJobOwner{Name: createdBy}, kind, "", limit)
}

func (s *ExportJobStore) ListForOwner(ctx context.Context, owner ExportJobOwner, kind, status string, limit int) ([]ExportJob, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	args := []any{}
	conds := []string{exportJobOwnerPredicate("", owner, &args)}
	if kind != "" {
		kinds := make([]string, 0, 4)
		for _, item := range strings.Split(kind, ",") {
			if value := strings.TrimSpace(item); value != "" {
				kinds = append(kinds, value)
			}
		}
		if len(kinds) > 0 {
			args = append(args, kinds)
			conds = append(conds, fmt.Sprintf("kind=ANY($%d::text[])", len(args)))
		}
	}
	switch status {
	case "active":
		conds = append(conds, "status IN ('queued','running')")
	case "finished":
		conds = append(conds, "status IN ('succeeded','failed','cancelled')")
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+exportJobColumns+`
FROM export_jobs WHERE `+strings.Join(conds, " AND ")+
		fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ExportJob{}
	for rows.Next() {
		var job ExportJob
		if err := scanExportJob(rows, &job, false); err != nil {
			return nil, err
		}
		items = append(items, job)
	}
	return items, rows.Err()
}

func (s *ExportJobStore) UnreadCount(ctx context.Context, owner ExportJobOwner) (int, error) {
	args := []any{}
	where := exportJobOwnerPredicate("", owner, &args)
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM export_jobs
WHERE `+where+` AND status IN ('succeeded','failed') AND acknowledged_at IS NULL`, args...).Scan(&count)
	return count, err
}

func (s *ExportJobStore) Acknowledge(ctx context.Context, owner ExportJobOwner, ids []int64) (int64, error) {
	args := []any{}
	where := exportJobOwnerPredicate("", owner, &args)
	idFilter := ""
	if len(ids) > 0 {
		args = append(args, ids)
		idFilter = fmt.Sprintf(" AND id = ANY($%d::bigint[])", len(args))
	}
	res, err := s.db.ExecContext(ctx, `UPDATE export_jobs
SET acknowledged_at=now()
WHERE `+where+` AND status IN ('succeeded','failed') AND acknowledged_at IS NULL`+idFilter, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteForOwner removes one finished export job owned by the owner. Active
// jobs must be cancelled first so a worker never writes into a deleted row.
func (s *ExportJobStore) DeleteForOwner(ctx context.Context, id int64, owner ExportJobOwner) error {
	args := []any{id}
	where := "id=$1 AND " + exportJobOwnerPredicate("", owner, &args)
	res, err := s.db.ExecContext(ctx, `DELETE FROM export_jobs
WHERE `+where+` AND status IN ('succeeded','failed','cancelled')`, args...)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected > 0 {
		return nil
	}
	job, err := s.GetForOwner(ctx, id, owner, false)
	if err != nil {
		return err
	}
	if job.Status == "queued" || job.Status == "running" {
		return fmt.Errorf("%w: cancel the export before deleting it", ErrExportJobInvalidState)
	}
	return ErrExportJobNotFound
}

// DeleteFinishedForOwner removes every finished export job owned by the owner.
func (s *ExportJobStore) DeleteFinishedForOwner(ctx context.Context, owner ExportJobOwner) (int64, error) {
	args := []any{}
	where := exportJobOwnerPredicate("", owner, &args)
	res, err := s.db.ExecContext(ctx, `DELETE FROM export_jobs
WHERE `+where+` AND status IN ('succeeded','failed','cancelled')`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Claim atomically reserves one queued job for one worker lane.
func (s *ExportJobStore) Claim(ctx context.Context, kinds []string) (*ExportJob, error) {
	job := &ExportJob{}
	err := scanExportJob(s.db.QueryRowContext(ctx, `
WITH candidate AS (
    SELECT id FROM export_jobs
    WHERE status='queued' AND kind = ANY($1::text[])
    ORDER BY created_at, id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE export_jobs j
SET status='running', progress=0, stage='starting', attempts=attempts+1,
    started_at=now(), heartbeat_at=now(), error=''
FROM candidate
WHERE j.id=candidate.id
RETURNING j.id, j.kind, j.format, j.status, j.params, j.meta, j.progress, j.stage, j.filename,
          j.content_type, j.error, j.created_by, j.owner_user_id, j.attempts, j.acknowledged_at,
          j.created_at, j.started_at, j.heartbeat_at, j.finished_at`, kinds), job, false)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return job, err
}

// RequeueStaleRunning recovers abandoned running jobs once; a second loss fails them.
func (s *ExportJobStore) RequeueStaleRunning(ctx context.Context) (requeued, failed int64, err error) {
	res, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='queued', progress=0, stage='queued', started_at=NULL, heartbeat_at=NULL, error=''
WHERE status='running' AND attempts < 2
  AND (heartbeat_at IS NULL OR heartbeat_at < now() - interval '2 minutes')`)
	if err != nil {
		return 0, 0, err
	}
	requeued, _ = res.RowsAffected()
	res, err = s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='failed', stage='failed', error='export worker was interrupted twice; retry the export',
    heartbeat_at=now(), finished_at=now()
WHERE status='running' AND attempts >= 2
  AND (heartbeat_at IS NULL OR heartbeat_at < now() - interval '2 minutes')`)
	if err != nil {
		return requeued, 0, err
	}
	failed, _ = res.RowsAffected()
	return requeued, failed, nil
}

func (s *ExportJobStore) Heartbeat(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE export_jobs SET heartbeat_at=now() WHERE id=$1 AND status='running'`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// MarkRunning is retained for older tests/internal callers. The worker uses Claim.
func (s *ExportJobStore) MarkRunning(ctx context.Context, id int64, progress int, stage string) error {
	result, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='running', progress=$2, stage=$3, started_at=COALESCE(started_at,now()),
    heartbeat_at=now(), error='', attempts=attempts+1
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
	return s.SucceedWithMeta(ctx, id, filename, contentType, []byte(`{}`), result)
}

func (s *ExportJobStore) SucceedWithMeta(ctx context.Context, id int64, filename, contentType string, meta, result []byte) (bool, error) {
	if len(meta) == 0 {
		meta = []byte(`{}`)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='succeeded', progress=100, stage='ready', filename=$2, content_type=$3,
    result=$4, meta=$5::jsonb, error='', heartbeat_at=now(), finished_at=now()
WHERE id=$1 AND status='running'`, id, filename, contentType, result, string(meta))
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

// Cancel is the legacy unscoped internal helper.
func (s *ExportJobStore) Cancel(ctx context.Context, id int64) (*ExportJob, error) {
	return s.cancel(ctx, id, nil)
}

func (s *ExportJobStore) CancelForOwner(ctx context.Context, id int64, owner ExportJobOwner) (*ExportJob, error) {
	return s.cancel(ctx, id, &owner)
}

func (s *ExportJobStore) cancel(ctx context.Context, id int64, owner *ExportJobOwner) (*ExportJob, error) {
	args := []any{id}
	where := "id=$1"
	if owner != nil {
		where += " AND " + exportJobOwnerPredicate("", *owner, &args)
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE export_jobs
SET status='cancelled', stage='cancelled', error='', heartbeat_at=now(), finished_at=now()
WHERE `+where+` AND status IN ('queued','running')`, args...)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		var job *ExportJob
		if owner != nil {
			job, err = s.GetForOwner(ctx, id, *owner, false)
		} else {
			job, err = s.Get(ctx, id, false)
		}
		if err != nil {
			return nil, err
		}
		if job.Status == "cancelled" {
			return job, nil
		}
		return nil, ErrExportJobInvalidState
	}
	if owner != nil {
		return s.GetForOwner(ctx, id, *owner, false)
	}
	return s.Get(ctx, id, false)
}

func (s *ExportJobStore) Retry(ctx context.Context, id int64, createdBy string) (*ExportJob, error) {
	return s.RetryForOwner(ctx, id, ExportJobOwner{Name: createdBy})
}

func (s *ExportJobStore) RetryForOwner(ctx context.Context, id int64, owner ExportJobOwner) (*ExportJob, error) {
	old, err := s.GetForOwner(ctx, id, owner, false)
	if err != nil {
		return nil, err
	}
	if old.Status != "failed" && old.Status != "cancelled" {
		return nil, fmt.Errorf("%w: only failed or cancelled exports can be retried", ErrExportJobInvalidState)
	}
	return s.CreateForOwner(ctx, old.Kind, old.Format, old.Params, owner)
}

func (s *ExportJobStore) CleanupFinished(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
DELETE FROM export_jobs
WHERE status IN ('succeeded','failed','cancelled')
  AND COALESCE(finished_at, created_at) < now() - interval '7 days'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
