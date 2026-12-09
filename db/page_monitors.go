package db

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

var (
	ErrPageMonitorInvalid = errors.New("invalid page monitor")
	ErrPageMonitorMissing = errors.New("page monitor not found")
)

// PageMonitor is one content-level watch on an HTTP(S) page. Content snapshots
// are stored in the row so the diff view has no extra artifact dependency.
type PageMonitor struct {
	ID              int64      `json:"id"`
	CompanyID       int64      `json:"company_id"`
	AssetID         *int64     `json:"asset_id,omitempty"`
	URL             string     `json:"url"`
	Enabled         bool       `json:"enabled"`
	IntervalMinutes int        `json:"interval_minutes"`
	LastHash        string     `json:"last_hash"`
	LastContent     string     `json:"last_content,omitempty"`
	PreviousHash    string     `json:"previous_hash"`
	PreviousContent string     `json:"previous_content,omitempty"`
	LastCheckedAt   *time.Time `json:"last_checked_at,omitempty"`
	LastChangedAt   *time.Time `json:"last_changed_at,omitempty"`
	LastError       string     `json:"last_error"`
	CreatedBy       string     `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type CreatePageMonitorReq struct {
	CompanyID       int64
	URL             string
	IntervalMinutes int
	Enabled         bool
	CreatedBy       string
}

func normalizePageMonitorURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("%w: URL must be an absolute http(s) URL", ErrPageMonitorInvalid)
	}
	u.User = nil
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

func (d *DB) CreatePageMonitor(req CreatePageMonitorReq) (*PageMonitor, error) {
	if req.CompanyID <= 0 {
		return nil, fmt.Errorf("%w: company_id is required", ErrPageMonitorInvalid)
	}
	normalized, err := normalizePageMonitorURL(req.URL)
	if err != nil {
		return nil, err
	}
	if req.IntervalMinutes == 0 {
		req.IntervalMinutes = 60
	}
	if req.IntervalMinutes < 5 || req.IntervalMinutes > 10080 {
		return nil, fmt.Errorf("%w: interval must be between 5 and 10080 minutes", ErrPageMonitorInvalid)
	}
	var assetID sql.NullInt64
	_ = d.QueryRow(`SELECT id FROM assets WHERE company_id=$1 AND url=$2 ORDER BY id LIMIT 1`,
		req.CompanyID, normalized).Scan(&assetID)
	var out PageMonitor
	err = d.QueryRow(`
INSERT INTO page_monitors(company_id, asset_id, url, enabled, interval_minutes, created_by)
VALUES ($1,$2,$3,$4,$5,$6)
RETURNING id, company_id, asset_id, url, enabled, interval_minutes, last_hash,
          previous_hash, last_checked_at, last_changed_at, last_error, created_by, created_at, updated_at`,
		req.CompanyID, nullableInt64(assetID), normalized, req.Enabled, req.IntervalMinutes,
		strings.TrimSpace(req.CreatedBy)).Scan(
		&out.ID, &out.CompanyID, &out.AssetID, &out.URL, &out.Enabled, &out.IntervalMinutes,
		&out.LastHash, &out.PreviousHash, &out.LastCheckedAt, &out.LastChangedAt,
		&out.LastError, &out.CreatedBy, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListPageMonitors returns summary rows; the potentially large snapshots are
// omitted and fetched by GetPageMonitor only when the diff dialog opens.
func (d *DB) ListPageMonitors(companyID int64) ([]PageMonitor, error) {
	q := `
SELECT id, company_id, asset_id, url, enabled, interval_minutes, last_hash,
       previous_hash, last_checked_at, last_changed_at, last_error, created_by, created_at, updated_at
FROM page_monitors`
	args := []any{}
	if companyID > 0 {
		q += ` WHERE company_id=$1`
		args = append(args, companyID)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PageMonitor{}
	for rows.Next() {
		var m PageMonitor
		if err := rows.Scan(&m.ID, &m.CompanyID, &m.AssetID, &m.URL, &m.Enabled, &m.IntervalMinutes,
			&m.LastHash, &m.PreviousHash, &m.LastCheckedAt, &m.LastChangedAt, &m.LastError,
			&m.CreatedBy, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) GetPageMonitor(id int64) (*PageMonitor, error) {
	var m PageMonitor
	err := d.QueryRow(`
SELECT id, company_id, asset_id, url, enabled, interval_minutes, last_hash, last_content,
       previous_hash, previous_content, last_checked_at, last_changed_at, last_error,
       created_by, created_at, updated_at
FROM page_monitors WHERE id=$1`, id).Scan(
		&m.ID, &m.CompanyID, &m.AssetID, &m.URL, &m.Enabled, &m.IntervalMinutes,
		&m.LastHash, &m.LastContent, &m.PreviousHash, &m.PreviousContent,
		&m.LastCheckedAt, &m.LastChangedAt, &m.LastError, &m.CreatedBy, &m.CreatedAt, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPageMonitorMissing
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (d *DB) UpdatePageMonitor(id int64, intervalMinutes int, enabled bool) (*PageMonitor, error) {
	if intervalMinutes < 5 || intervalMinutes > 10080 {
		return nil, fmt.Errorf("%w: interval must be between 5 and 10080 minutes", ErrPageMonitorInvalid)
	}
	res, err := d.Exec(`
UPDATE page_monitors SET interval_minutes=$2, enabled=$3, updated_at=now() WHERE id=$1`,
		id, intervalMinutes, enabled)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrPageMonitorMissing
	}
	return d.GetPageMonitor(id)
}

func (d *DB) DeletePageMonitor(id int64) (bool, error) {
	res, err := d.Exec(`DELETE FROM page_monitors WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ForcePageMonitor makes the monitor due immediately; the scheduler picks it up
// on its next tick. It does not fetch inline, so an API call cannot block on a
// slow target.
func (d *DB) ForcePageMonitor(id int64) (bool, error) {
	res, err := d.Exec(`UPDATE page_monitors SET last_checked_at=NULL, updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ClaimDuePageMonitors marks up to limit due monitors as checked now and
// returns them for the caller to fetch. The claim is a single UPDATE with
// SKIP LOCKED, so two panel processes cannot fetch the same monitor twice.
func (d *DB) ClaimDuePageMonitors(limit int) ([]PageMonitor, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := d.Query(`
UPDATE page_monitors m
SET last_checked_at=now(), updated_at=now()
WHERE m.id IN (
    SELECT id FROM page_monitors
    WHERE enabled
      AND (last_checked_at IS NULL OR last_checked_at + (interval_minutes || ' minutes')::interval <= now())
    ORDER BY last_checked_at NULLS FIRST, id
    FOR UPDATE SKIP LOCKED
    LIMIT $1
)
RETURNING m.id, m.company_id, m.asset_id, m.url, m.enabled, m.interval_minutes,
          m.last_hash, m.previous_hash, m.last_checked_at, m.last_changed_at, m.last_error,
          m.created_by, m.created_at, m.updated_at`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PageMonitor{}
	for rows.Next() {
		var m PageMonitor
		if err := rows.Scan(&m.ID, &m.CompanyID, &m.AssetID, &m.URL, &m.Enabled, &m.IntervalMinutes,
			&m.LastHash, &m.PreviousHash, &m.LastCheckedAt, &m.LastChangedAt, &m.LastError,
			&m.CreatedBy, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// FinishPageMonitorCheck stores the new snapshot. When changed, the previous
// snapshot is rotated into previous_* in the same UPDATE, so the two columns
// always describe the latest observed transition.
func (d *DB) FinishPageMonitorCheck(id int64, content, hash string, changed bool, fetchErr string) error {
	if fetchErr != "" {
		_, err := d.Exec(`UPDATE page_monitors SET last_error=$2, updated_at=now() WHERE id=$1`, id, fetchErr)
		return err
	}
	if changed {
		_, err := d.Exec(`
UPDATE page_monitors
SET previous_content=last_content, previous_hash=last_hash,
    last_content=$2, last_hash=$3, last_error='', last_changed_at=now(), updated_at=now()
WHERE id=$1`, id, content, hash)
		return err
	}
	_, err := d.Exec(`
UPDATE page_monitors SET last_content=$2, last_hash=$3, last_error='', updated_at=now()
WHERE id=$1`, id, content, hash)
	return err
}
