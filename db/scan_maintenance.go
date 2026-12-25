package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

// ErrScanMaintenanceNotFound means the built-in maintenance schedule key is
// unknown.
var ErrScanMaintenanceNotFound = errors.New("scan maintenance schedule not found")

// UpdateScanMaintenanceReq carries a partial update of a built-in maintenance
// schedule. Nil fields keep their current value.
type UpdateScanMaintenanceReq struct {
	Enabled   *bool
	CronExpr  *string
	Timezone  *string
	UpdatedBy string
}

const scanMaintenanceCols = `key, name, description, enabled, cron_expr, timezone,
	next_run_at, last_run_at, last_status, last_message, last_jobs, updated_by, updated_at`

func scanMaintenanceSchedule(sc interface{ Scan(...any) error }) (*scan.MaintenanceSchedule, error) {
	var (
		item scan.MaintenanceSchedule
		next sql.NullTime
		last sql.NullTime
	)
	if err := sc.Scan(&item.Key, &item.Name, &item.Description, &item.Enabled,
		&item.CronExpr, &item.Timezone, &next, &last, &item.LastStatus,
		&item.LastMessage, &item.LastJobs, &item.UpdatedBy, &item.UpdatedAt); err != nil {
		return nil, err
	}
	item.NextRunAt = nullTimePtr(next)
	item.LastRunAt = nullTimePtr(last)
	return &item, nil
}

// ListScanMaintenanceSchedules returns the built-in maintenance workflows in
// display order.
func (s *ScanStore) ListScanMaintenanceSchedules() ([]scan.MaintenanceSchedule, error) {
	rows, err := s.db.Query(`SELECT ` + scanMaintenanceCols + `
FROM scan_maintenance_schedules
ORDER BY CASE key WHEN 'auto-screenshot' THEN 1 WHEN 'asset-refresh' THEN 2 ELSE 99 END, key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.MaintenanceSchedule{}
	for rows.Next() {
		item, err := scanMaintenanceSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// GetScanMaintenanceSchedule returns one built-in maintenance schedule.
func (s *ScanStore) GetScanMaintenanceSchedule(key string) (*scan.MaintenanceSchedule, error) {
	item, err := scanMaintenanceSchedule(s.db.QueryRow(
		`SELECT `+scanMaintenanceCols+` FROM scan_maintenance_schedules WHERE key=$1`,
		strings.TrimSpace(key)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanMaintenanceNotFound
	}
	return item, err
}

// UpdateScanMaintenanceSchedule validates and stores a partial update.
func (s *ScanStore) UpdateScanMaintenanceSchedule(key string, req UpdateScanMaintenanceReq) (*scan.MaintenanceSchedule, error) {
	current, err := s.GetScanMaintenanceSchedule(key)
	if err != nil {
		return nil, err
	}
	enabled := current.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	cronExpr := current.CronExpr
	if req.CronExpr != nil {
		cronExpr = strings.TrimSpace(*req.CronExpr)
	}
	timezone := current.Timezone
	if req.Timezone != nil && strings.TrimSpace(*req.Timezone) != "" {
		timezone = strings.TrimSpace(*req.Timezone)
	}
	if _, _, err := scan.ParseCronSchedule(cronExpr, timezone); err != nil {
		return nil, err
	}
	next := current.NextRunAt
	scheduleChanged := cronExpr != current.CronExpr || timezone != current.Timezone
	switch {
	case !enabled:
		next = nil
	case current.NextRunAt == nil || !current.Enabled || scheduleChanged:
		nextRun, err := scan.NextCronRun(cronExpr, timezone, time.Now())
		if err != nil {
			return nil, err
		}
		next = &nextRun
	}
	_, err = s.db.Exec(`
UPDATE scan_maintenance_schedules
SET enabled=$2, cron_expr=$3, timezone=$4, next_run_at=$5,
    updated_by=$6, updated_at=now()
WHERE key=$1`, current.Key, enabled, cronExpr, timezone, next, strings.TrimSpace(req.UpdatedBy))
	if err != nil {
		return nil, err
	}
	return s.GetScanMaintenanceSchedule(current.Key)
}

// ClaimDueScanMaintenanceSchedules locks due maintenance schedules and advances
// their next_run_at before the caller runs the collector, so overlapping
// scheduler ticks cannot run the same pass twice.
func (s *ScanStore) ClaimDueScanMaintenanceSchedules(now time.Time, limit int) ([]scan.MaintenanceSchedule, error) {
	if limit <= 0 || limit > 20 {
		limit = 4
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`SELECT `+scanMaintenanceCols+`
FROM scan_maintenance_schedules
WHERE enabled AND next_run_at IS NOT NULL AND next_run_at <= $1
ORDER BY next_run_at
FOR UPDATE SKIP LOCKED LIMIT $2`, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	var due []scan.MaintenanceSchedule
	for rows.Next() {
		item, err := scanMaintenanceSchedule(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		due = append(due, *item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	claimed := make([]scan.MaintenanceSchedule, 0, len(due))
	for _, item := range due {
		if item.NextRunAt == nil {
			continue
		}
		next, err := scan.NextCronRunAfterSlot(item.CronExpr, item.Timezone, item.NextRunAt.UTC(), now)
		if err != nil {
			if _, err := tx.Exec(`UPDATE scan_maintenance_schedules SET enabled=false, next_run_at=NULL, updated_at=now() WHERE key=$1`, item.Key); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := tx.Exec(`UPDATE scan_maintenance_schedules SET next_run_at=$2, updated_at=now() WHERE key=$1`, item.Key, next); err != nil {
			return nil, err
		}
		claimed = append(claimed, item)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claimed, nil
}

// RecordScanMaintenanceRun stores the outcome of one maintenance pass.
func (s *ScanStore) RecordScanMaintenanceRun(key, status, message string, jobs int, at time.Time) error {
	if jobs < 0 {
		jobs = 0
	}
	message = strings.TrimSpace(message)
	if runes := []rune(message); len(runes) > 500 {
		message = string(runes[:500])
	}
	res, err := s.db.Exec(`
UPDATE scan_maintenance_schedules
SET last_run_at=$2, last_status=$3, last_message=$4, last_jobs=$5, updated_at=now()
WHERE key=$1`, strings.TrimSpace(key), at.UTC(), status, message, jobs)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrScanMaintenanceNotFound, key)
	}
	return nil
}
