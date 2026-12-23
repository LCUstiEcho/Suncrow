package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	FindingCaseReconcileLastSettingKey   = "finding_case_reconcile_last"
	findingCaseReconcileCursorSettingKey = "finding_case_reconcile_cursor"
)

// FindingCaseReconcileResult summarizes one reconciliation pass.
type FindingCaseReconcileResult struct {
	Checked           int       `json:"checked"`
	Repaired          int       `json:"repaired"`
	CacheDrift        int       `json:"cache_drift"`
	DigestDrift       int       `json:"digest_drift"`
	Splits            int       `json:"splits"`
	Dissolved         int       `json:"dissolved"`
	InvalidPrimary    int       `json:"invalid_primary"`
	DanglingRelations int       `json:"dangling_relations"`
	StartedAt         time.Time `json:"started_at"`
	FinishedAt        time.Time `json:"finished_at"`
}

// FindingCaseReconcileRepair is one anomaly repaired or detected by the
// reconciliation task.
type FindingCaseReconcileRepair struct {
	ID        int64          `json:"id"`
	CaseID    int64          `json:"case_id"`
	Kind      string         `json:"kind"`
	Detail    map[string]any `json:"detail,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

type reconcileCaseSnapshot struct {
	state            string
	memberCount      int
	effectiveCount   int
	assetCount       int
	taskCount        int
	severity         string
	groupKind        string
	statusSummary    string
	verificationSum  string
	retestSummary    string
	companyID        int64
	primaryID        int64
	reportDirty      bool
	reportSourceHash string
}

func readReconcileCaseSnapshot(tx *sql.Tx, caseID int64) (*reconcileCaseSnapshot, error) {
	s := &reconcileCaseSnapshot{}
	err := tx.QueryRow(`SELECT state, member_count, effective_member_count, asset_count, task_count,
       COALESCE(severity,''), COALESCE(group_kind,''), COALESCE(status_summary::text,'{}'),
       COALESCE(verification_summary::text,'{}'), COALESCE(retest_summary::text,'{}'),
       COALESCE(company_id,0), COALESCE(primary_finding_id,0), report_dirty, COALESCE(report_source_digest,'')
FROM finding_cases WHERE id=$1`, caseID).Scan(&s.state, &s.memberCount, &s.effectiveCount, &s.assetCount, &s.taskCount,
		&s.severity, &s.groupKind, &s.statusSummary, &s.verificationSum, &s.retestSummary,
		&s.companyID, &s.primaryID, &s.reportDirty, &s.reportSourceHash)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func insertFindingCaseReconcileRepairTx(tx *sql.Tx, caseID int64, kind string, detail map[string]any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO finding_case_reconcile_repairs(case_id, kind, detail) VALUES ($1,$2,$3::jsonb)`,
		caseID, kind, string(raw))
	return err
}

// ReconcileFindingCases audits up to limit active cases starting after the
// stored cursor, repairs derived caches / connectivity / projections and
// records every anomaly in finding_case_reconcile_repairs. The cursor rotates
// so repeated periodic passes cover every active case.
func (d *DB) ReconcileFindingCases(limit int) (*FindingCaseReconcileResult, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 2000 {
		limit = 2000
	}
	res := &FindingCaseReconcileResult{StartedAt: time.Now().UTC()}
	var cursor int64
	if raw, ok, err := d.GetSetting(findingCaseReconcileCursorSettingKey); err != nil {
		return nil, err
	} else if ok {
		if v, perr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); perr == nil && v > 0 {
			cursor = v
		}
	}
	loadIDs := func(after int64) ([]int64, error) {
		rows, err := d.Query(`SELECT id FROM finding_cases WHERE state='active' AND id > $2 ORDER BY id LIMIT $1`, limit, after)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}
	ids, err := loadIDs(cursor)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 && cursor > 0 {
		cursor = 0
		if ids, err = loadIDs(0); err != nil {
			return nil, err
		}
	}
	for _, caseID := range ids {
		if err := d.reconcileOneCaseWithAudit(caseID, res); err != nil {
			return nil, err
		}
		res.Checked++
	}
	if len(ids) > 0 {
		if err := d.SetSetting(findingCaseReconcileCursorSettingKey, strconv.FormatInt(ids[len(ids)-1], 10)); err != nil {
			return nil, err
		}
	}
	res.FinishedAt = time.Now().UTC()
	if raw, err := json.Marshal(res); err == nil {
		_ = d.SetSetting(FindingCaseReconcileLastSettingKey, string(raw))
	}
	return res, nil
}

func (d *DB) reconcileOneCaseWithAudit(caseID int64, res *FindingCaseReconcileResult) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return err
	}
	before, err := readReconcileCaseSnapshot(tx, caseID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if before.state != FindingCaseActive {
		return nil
	}
	var dangling int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM finding_case_relations r
WHERE r.case_id=$1 AND (
  NOT EXISTS (SELECT 1 FROM finding_case_members m WHERE m.case_id=r.case_id AND m.finding_id=r.finding_a)
  OR NOT EXISTS (SELECT 1 FROM finding_case_members m WHERE m.case_id=r.case_id AND m.finding_id=r.finding_b)
)`, caseID).Scan(&dangling); err != nil {
		return err
	}
	currentDigest, err := computeFindingCaseDigestTx(tx, caseID)
	if err != nil {
		return err
	}
	if err := d.reconcileFindingCaseTx(tx, caseID, "reconcile"); err != nil {
		return err
	}
	after, err := readReconcileCaseSnapshot(tx, caseID)
	if err != nil {
		return err
	}
	kinds := map[string]map[string]any{}
	if after.state != FindingCaseActive {
		kinds["dissolved"] = map[string]any{"members": before.memberCount}
		res.Dissolved++
	} else if after.memberCount < before.memberCount {
		kinds["split"] = map[string]any{"before_members": before.memberCount, "after_members": after.memberCount}
		res.Splits++
	}
	var changed []string
	if before.memberCount != after.memberCount {
		changed = append(changed, "member_count")
	}
	if before.effectiveCount != after.effectiveCount {
		changed = append(changed, "effective_member_count")
	}
	if before.severity != after.severity {
		changed = append(changed, "severity")
	}
	if before.groupKind != after.groupKind {
		changed = append(changed, "group_kind")
	}
	if before.statusSummary != after.statusSummary {
		changed = append(changed, "status_summary")
	}
	if before.verificationSum != after.verificationSum {
		changed = append(changed, "verification_summary")
	}
	if before.retestSummary != after.retestSummary {
		changed = append(changed, "retest_summary")
	}
	if before.assetCount != after.assetCount {
		changed = append(changed, "asset_count")
	}
	if before.taskCount != after.taskCount {
		changed = append(changed, "task_count")
	}
	if before.companyID != after.companyID {
		changed = append(changed, "company_id")
	}
	if len(changed) > 0 {
		kinds["cache_drift"] = map[string]any{"fields": changed}
		res.CacheDrift++
	}
	if before.primaryID != 0 && before.primaryID != after.primaryID {
		kinds["invalid_primary"] = map[string]any{"before": before.primaryID, "after": after.primaryID}
		res.InvalidPrimary++
	}
	if before.reportSourceHash != "" && before.reportSourceHash != currentDigest && !before.reportDirty && after.reportDirty {
		kinds["digest_drift"] = map[string]any{"reason": "report_dirty"}
		res.DigestDrift++
	}
	if dangling > 0 {
		kinds["dangling_relations"] = map[string]any{"count": dangling}
		res.DanglingRelations += dangling
	}
	if len(kinds) == 0 {
		return tx.Commit()
	}
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if err := insertFindingCaseReconcileRepairTx(tx, caseID, k, kinds[k]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	res.Repaired++
	return nil
}

// LastFindingCaseReconcile returns the summary of the latest reconciliation
// pass (nil when none has run yet).
func (d *DB) LastFindingCaseReconcile() (*FindingCaseReconcileResult, error) {
	raw, ok, err := d.GetSetting(FindingCaseReconcileLastSettingKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var out FindingCaseReconcileResult
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, nil
	}
	return &out, nil
}

// ListFindingCaseReconcileRepairs lists the most recent reconciliation
// anomaly records.
func (d *DB) ListFindingCaseReconcileRepairs(limit int) ([]FindingCaseReconcileRepair, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.Query(`SELECT id, case_id, kind, COALESCE(detail::text,'{}'), created_at
FROM finding_case_reconcile_repairs ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FindingCaseReconcileRepair{}
	for rows.Next() {
		var r FindingCaseReconcileRepair
		var detail string
		if err := rows.Scan(&r.ID, &r.CaseID, &r.Kind, &detail, &r.CreatedAt); err != nil {
			return nil, err
		}
		if detail != "" {
			_ = json.Unmarshal([]byte(detail), &r.Detail)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
