package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var (
	ErrPostexArtifactNotFound = errors.New("access artifact not found")
	ErrPostexArtifactInvalid  = errors.New("invalid access artifact")
)

type PostexArtifact struct {
	ID          int64      `json:"id"`
	CompanyID   int64      `json:"company_id"`
	SessionID   int64      `json:"session_id"`
	ActionID    *int64     `json:"action_id,omitempty"`
	Kind        string     `json:"kind"`
	Filename    string     `json:"filename"`
	ContentType string     `json:"content_type"`
	SizeBytes   int64      `json:"size_bytes"`
	SHA256      string     `json:"sha256"`
	StorageURI  string     `json:"-"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type PostexArtifactInput struct {
	CompanyID   int64
	SessionID   int64
	ActionID    int64
	Kind        string
	Filename    string
	ContentType string
	SizeBytes   int64
	SHA256      string
	StorageURI  string
	ExpiresAt   *time.Time
}

func (d *DB) InsertPostexArtifact(ctx context.Context, in PostexArtifactInput) (*PostexArtifact, error) {
	switch in.Kind {
	case "output", "upload", "download", "other":
	default:
		return nil, fmt.Errorf("%w: invalid kind", ErrPostexArtifactInvalid)
	}
	if in.CompanyID <= 0 || in.SessionID <= 0 || in.SHA256 == "" || in.StorageURI == "" {
		return nil, fmt.Errorf("%w: company, session, sha256 and storage_uri are required", ErrPostexArtifactInvalid)
	}
	var actionID *int64
	if in.ActionID > 0 {
		actionID = &in.ActionID
	}
	var id int64
	err := d.QueryRowContext(ctx, `
INSERT INTO postex_artifacts(company_id, session_id, action_id, kind, filename,
    content_type, size_bytes, sha256, storage_uri, expires_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
RETURNING id`, in.CompanyID, in.SessionID, actionID, in.Kind, in.Filename,
		in.ContentType, in.SizeBytes, in.SHA256, in.StorageURI, in.ExpiresAt).Scan(&id)
	if err != nil {
		return nil, err
	}
	return d.GetPostexArtifact(ctx, id)
}

func (d *DB) GetPostexArtifact(ctx context.Context, id int64) (*PostexArtifact, error) {
	if id <= 0 {
		return nil, ErrPostexArtifactNotFound
	}
	var a PostexArtifact
	var actionID sql.NullInt64
	var expires, deleted sql.NullTime
	err := d.QueryRowContext(ctx, `
SELECT id, company_id, session_id, action_id, kind, filename, content_type,
       size_bytes, sha256, storage_uri, expires_at, deleted_at, created_at
FROM postex_artifacts WHERE id=$1`, id).Scan(&a.ID, &a.CompanyID, &a.SessionID, &actionID,
		&a.Kind, &a.Filename, &a.ContentType, &a.SizeBytes, &a.SHA256, &a.StorageURI,
		&expires, &deleted, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPostexArtifactNotFound
	}
	if err != nil {
		return nil, err
	}
	if actionID.Valid {
		a.ActionID = &actionID.Int64
	}
	if expires.Valid {
		a.ExpiresAt = &expires.Time
	}
	if deleted.Valid {
		a.DeletedAt = &deleted.Time
	}
	return &a, nil
}

func (d *DB) ListPostexArtifacts(ctx context.Context, sessionID int64, limit int) ([]*PostexArtifact, error) {
	if sessionID <= 0 {
		return nil, ErrPostexSessionNotFound
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.QueryContext(ctx, `
SELECT id, company_id, session_id, action_id, kind, filename, content_type,
       size_bytes, sha256, storage_uri, expires_at, deleted_at, created_at
FROM postex_artifacts
WHERE session_id=$1 AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC LIMIT $2`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PostexArtifact{}
	for rows.Next() {
		var a PostexArtifact
		var actionID sql.NullInt64
		var expires, deleted sql.NullTime
		if err := rows.Scan(&a.ID, &a.CompanyID, &a.SessionID, &actionID, &a.Kind,
			&a.Filename, &a.ContentType, &a.SizeBytes, &a.SHA256, &a.StorageURI,
			&expires, &deleted, &a.CreatedAt); err != nil {
			return nil, err
		}
		if actionID.Valid {
			a.ActionID = &actionID.Int64
		}
		if expires.Valid {
			a.ExpiresAt = &expires.Time
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (d *DB) AttachPostexArtifactToAction(ctx context.Context, artifactID, actionID int64) error {
	tag, err := d.ExecContext(ctx, `
UPDATE postex_artifacts SET action_id=$2 WHERE id=$1 AND (action_id IS NULL OR action_id=$2)`, artifactID, actionID)
	if err != nil {
		return err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: artifact is already attached to another action", ErrPostexArtifactInvalid)
	}
	return nil
}

// FindPostexArtifactByHash returns an existing artifact for reuse when the
// same bytes are uploaded twice for one session.
func (d *DB) FindPostexArtifactByHash(ctx context.Context, sessionID int64, sha string) (*PostexArtifact, error) {
	var id int64
	err := d.QueryRowContext(ctx, `
SELECT id FROM postex_artifacts
WHERE session_id=$1 AND sha256=$2 AND deleted_at IS NULL
ORDER BY id DESC LIMIT 1`, sessionID, sha).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d.GetPostexArtifact(ctx, id)
}

func (d *DB) DeletePostexArtifact(ctx context.Context, id int64) error {
	_, err := d.ExecContext(ctx, `UPDATE postex_artifacts SET deleted_at=now() WHERE id=$1 AND deleted_at IS NULL`, id)
	return err
}

// ListExpiredPostexArtifacts returns live artifact rows whose retention
// timestamp has passed. GC marks rows deleted; it never removes the audit row.
func (d *DB) ListExpiredPostexArtifacts(ctx context.Context, limit int) ([]*PostexArtifact, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := d.QueryContext(ctx, `
SELECT id, company_id, session_id, action_id, kind, filename, content_type,
       size_bytes, sha256, storage_uri, expires_at, deleted_at, created_at
FROM postex_artifacts
WHERE deleted_at IS NULL AND expires_at IS NOT NULL AND expires_at <= now()
ORDER BY expires_at, id
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PostexArtifact{}
	for rows.Next() {
		var a PostexArtifact
		var actionID sql.NullInt64
		var expires, deleted sql.NullTime
		if err := rows.Scan(&a.ID, &a.CompanyID, &a.SessionID, &actionID, &a.Kind,
			&a.Filename, &a.ContentType, &a.SizeBytes, &a.SHA256, &a.StorageURI,
			&expires, &deleted, &a.CreatedAt); err != nil {
			return nil, err
		}
		if actionID.Valid {
			a.ActionID = &actionID.Int64
		}
		if expires.Valid {
			a.ExpiresAt = &expires.Time
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// CountLivePostexArtifactBlobRefs counts other live rows that share the same
// content-addressed blob. A blob must only be unlinked after the last row goes.
func (d *DB) CountLivePostexArtifactBlobRefs(ctx context.Context, storageURI string, excludeID int64) (int64, error) {
	var n int64
	err := d.QueryRowContext(ctx, `
SELECT count(*) FROM postex_artifacts
WHERE storage_uri=$1 AND deleted_at IS NULL AND id<>$2`, storageURI, excludeID).Scan(&n)
	return n, err
}

// LinkPostexActionFinding validates task/company scope before linking evidence.
func (d *DB) LinkPostexActionFinding(ctx context.Context, actionID, findingID int64, role, note string, position int) error {
	switch role {
	case "primary", "supporting", "counter":
	default:
		return fmt.Errorf("%w: invalid role", ErrPostexActionInvalid)
	}
	action, err := d.GetPostexAction(ctx, actionID)
	if err != nil {
		return err
	}
	var taskID sql.NullInt64
	err = d.QueryRowContext(ctx, `SELECT task_id FROM findings WHERE id=$1`, findingID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPostexActionNotFound
	}
	if err != nil {
		return err
	}
	if !taskID.Valid || taskID.Int64 <= 0 {
		return fmt.Errorf("%w: finding must belong to a task", ErrPostexActionInvalid)
	}
	ok, err := d.TaskCoversAsset(ctx, taskID.Int64, action.CompanyID, action.AssetID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrAccessAuthorization
	}
	_, err = d.ExecContext(ctx, `
INSERT INTO finding_postex_actions(finding_id, action_id, role, note, position)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (finding_id, action_id) DO UPDATE
SET role=EXCLUDED.role, note=EXCLUDED.note, position=EXCLUDED.position`,
		findingID, actionID, role, note, position)
	return err
}

func (d *DB) UnlinkPostexActionFinding(ctx context.Context, actionID, findingID int64) error {
	_, err := d.ExecContext(ctx, `
DELETE FROM finding_postex_actions WHERE action_id=$1 AND finding_id=$2`, actionID, findingID)
	return err
}

type PostexActionFinding struct {
	FindingID int64     `json:"finding_id"`
	Role      string    `json:"role"`
	Note      string    `json:"note"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"created_at"`
}

func (d *DB) ListPostexActionFindings(ctx context.Context, actionID int64) ([]PostexActionFinding, error) {
	rows, err := d.QueryContext(ctx, `
SELECT finding_id, role, note, position, created_at
FROM finding_postex_actions WHERE action_id=$1
ORDER BY position, id`, actionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PostexActionFinding{}
	for rows.Next() {
		var f PostexActionFinding
		if err := rows.Scan(&f.FindingID, &f.Role, &f.Note, &f.Position, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
