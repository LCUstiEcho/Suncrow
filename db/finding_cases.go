package db

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var (
	ErrFindingCaseNotFound        = errors.New("finding case not found")
	ErrFindingCaseVersionConflict = errors.New("finding case report version conflict")
	ErrFindingCaseInvalid         = errors.New("invalid finding case input")
	ErrFindingCaseConflict        = errors.New("finding case conflict")
)

const (
	findingCaseMaxTitle = 300
	findingCaseMaxBody  = 200000
	findingCaseMaxText  = 4000
	findingCaseMaxNote  = 2000
	// FindingCaseMaxMemberBatch bounds one create/merge request so a caller
	// cannot force an unbounded finding lookup or membership insert.
	FindingCaseMaxMemberBatch = 100

	FindingCaseActive    = "active"
	FindingCaseDissolved = "dissolved"

	FindingCaseDecisionMerged      = "merged"
	FindingCaseDecisionIndependent = "independent"
)

type FindingCase struct {
	ID            int64               `json:"id"`
	TaskID        int64               `json:"task_id"`
	Title         string              `json:"title"`
	Summary       string              `json:"summary"`
	Severity      string              `json:"severity"`
	Report        string              `json:"report"`
	ReportVersion int64               `json:"report_version"`
	State         string              `json:"state"`
	CreatedBy     string              `json:"created_by"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
	Members       []FindingCaseMember `json:"members"`
	Events        []FindingCaseEvent  `json:"events,omitempty"`
	Reviews       []FindingCaseReview `json:"reviews,omitempty"`

	RootCause               string                `json:"root_cause,omitempty"`
	PrimaryFindingID        *int64                `json:"primary_finding_id,omitempty"`
	GroupKind               string                `json:"group_kind,omitempty"`
	RelationSummary         string                `json:"relation_summary,omitempty"`
	SeverityMode            string                `json:"severity_mode,omitempty"`
	SeverityConfirmedValue  string                `json:"severity_confirmed_value,omitempty"`
	SeverityConfirmedStale  bool                  `json:"severity_confirmed_stale"`
	SeverityRationale       string                `json:"severity_rationale,omitempty"`
	SeverityConfirmedBy     string                `json:"severity_confirmed_by,omitempty"`
	SeverityConfirmedAt     *time.Time            `json:"severity_confirmed_at,omitempty"`
	ReportMode              string                `json:"report_mode,omitempty"`
	ReportDirty             bool                  `json:"report_dirty"`
	ReportStatus            string                `json:"report_status,omitempty"`
	ReportSourceDigest      string                `json:"report_source_digest,omitempty"`
	ReportGeneratedAt       *time.Time            `json:"report_generated_at,omitempty"`
	ReportGeneratedBy       string                `json:"report_generated_by,omitempty"`
	ReportLastError         string                `json:"report_last_error,omitempty"`
	Version                 int64                 `json:"version,omitempty"`
	MemberCount             int                   `json:"member_count,omitempty"`
	EffectiveMemberCount    int                   `json:"effective_member_count,omitempty"`
	MatchedMemberCount      int                   `json:"matched_member_count,omitempty"`
	MatchedObservationCount int                   `json:"matched_observation_count,omitempty"`
	AssetCount              int                   `json:"asset_count,omitempty"`
	TaskCount               int                   `json:"task_count,omitempty"`
	SourceCount             int                   `json:"source_count,omitempty"`
	CompanyID               *int64                `json:"company_id,omitempty"`
	FirstSeenAt             *time.Time            `json:"first_seen_at,omitempty"`
	LastSeenAt              *time.Time            `json:"last_seen_at,omitempty"`
	SplitFromCaseID         *int64                `json:"split_from_case_id,omitempty"`
	RestoredFromCaseID      *int64                `json:"restored_from_case_id,omitempty"`
	Relations               []FindingCaseRelation `json:"relations,omitempty"`
	Closure                 *FindingCaseClosure   `json:"closure,omitempty"`
}

type FindingCaseMember struct {
	FindingID          int64     `json:"finding_id"`
	VulnClass          string    `json:"vulnclass"`
	Name               string    `json:"name"`
	Severity           string    `json:"severity"`
	Summary            string    `json:"summary"`
	Status             string    `json:"status"`
	VerificationStatus string    `json:"verification_status"`
	AddedBy            string    `json:"added_by"`
	AddedAt            time.Time `json:"added_at"`
}

type FindingCaseEvent struct {
	ID        int64          `json:"id"`
	CaseID    int64          `json:"case_id"`
	EventType string         `json:"event_type"`
	Actor     string         `json:"actor"`
	Detail    map[string]any `json:"detail,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

type FindingCaseReview struct {
	ID                int64     `json:"id"`
	CaseID            int64     `json:"case_id"`
	FindingID         int64     `json:"finding_id"`
	Decision          string    `json:"decision"`
	Reason            string    `json:"reason"`
	RootCauseEvidence string    `json:"root_cause_evidence"`
	Reviewer          string    `json:"reviewer"`
	CreatedAt         time.Time `json:"created_at"`
}

func normalizeCaseText(s string, max int) string {
	s = NormalizeCoverageField(s)
	if runes := []rune(s); len(runes) > max {
		return string(runes[:max])
	}
	return s
}

func severityRank(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case SeverityCritical:
		return 4
	case SeverityHigh:
		return 3
	case SeverityMedium:
		return 2
	case SeverityLow:
		return 1
	default:
		return 0
	}
}

func maxFindingSeverity(severities []string) string {
	best, bestRank := "", 0
	for _, s := range severities {
		if r := severityRank(s); r > bestRank {
			best, bestRank = strings.ToLower(strings.TrimSpace(s)), r
		}
	}
	return best
}

type caseFindingRow struct {
	ID                 int64
	VulnClass          string
	Name               string
	Severity           string
	Summary            string
	Status             string
	VerificationStatus string
}

// loadCaseFindingRowsTx validates that every id belongs to the task (or, for a
// triage task, to one of its directly related source tasks). It is used by the
// legacy task-scoped compatibility entry points.
func loadCaseFindingRowsTx(tx *sql.Tx, taskID int64, ids []int64) ([]caseFindingRow, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: at least one finding id is required", ErrFindingCaseInvalid)
	}
	var mode string
	if err := tx.QueryRow(`SELECT COALESCE(task_mode,'goal') FROM tasks WHERE id=$1`, taskID).Scan(&mode); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: task %d not found", ErrFindingCaseNotFound, taskID)
		}
		return nil, err
	}
	query := `
SELECT id, COALESCE(vulnclass,''), COALESCE(name,''), COALESCE(severity,''), COALESCE(summary,''),
       COALESCE(status,''), COALESCE(verification_status,'')
FROM findings WHERE id = ANY($1::bigint[]) AND task_id = $2`
	if mode == TaskModeTriage {
		query = `
SELECT id, COALESCE(vulnclass,''), COALESCE(name,''), COALESCE(severity,''), COALESCE(summary,''),
       COALESCE(status,''), COALESCE(verification_status,'')
FROM findings
WHERE id = ANY($1::bigint[])
  AND (task_id = $2 OR task_id IN (SELECT source_task_id FROM task_relations WHERE task_id = $2))`
	}
	rows, err := tx.Query(query, ids, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []caseFindingRow
	for rows.Next() {
		var r caseFindingRow
		if err := rows.Scan(&r.ID, &r.VulnClass, &r.Name, &r.Severity, &r.Summary, &r.Status, &r.VerificationStatus); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != len(ids) {
		found := map[int64]bool{}
		for _, r := range out {
			found[r.ID] = true
		}
		var missing []string
		for _, id := range ids {
			if !found[id] {
				missing = append(missing, fmt.Sprint(id))
			}
		}
		return nil, fmt.Errorf("%w: finding ids %s are not in this task or its directly related source tasks", ErrFindingNotFound, strings.Join(missing, ", "))
	}
	return out, nil
}

func distinctPositiveIDs(ids []int64) ([]int64, error) {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, fmt.Errorf("%w: finding ids must be positive", ErrFindingCaseInvalid)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	slices.Sort(out)
	return out, nil
}

func memberCaseIDsTx(tx *sql.Tx, findingIDs []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(findingIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(`SELECT finding_id, case_id FROM finding_case_members WHERE finding_id = ANY($1::bigint[])`, findingIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var fid, cid int64
		if err := rows.Scan(&fid, &cid); err != nil {
			return nil, err
		}
		out[fid] = cid
	}
	return out, rows.Err()
}

func caseMembersTx(tx *sql.Tx, caseID int64) ([]int64, error) {
	rows, err := tx.Query(`SELECT finding_id FROM finding_case_members WHERE case_id=$1 ORDER BY finding_id`, caseID)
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

// ---------------------------------------------------------------------------
// Legacy task-scoped entry points (rolled out for the old task panel and
// agent/tests that still call them). They delegate to the global issue model.
// ---------------------------------------------------------------------------

// findingCaseQueryer is satisfied by *DB and *sql.Tx so the task-scope
// predicate can run both outside and inside suggestion transactions.
type findingCaseQueryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

// findingScopeQueryer is the query surface needed by the task finding-scope
// lookup; both *DB and *sql.Tx implement it.
type findingScopeQueryer interface {
	findingCaseQueryer
	Query(query string, args ...any) (*sql.Rows, error)
}

// findingCaseVisibleToTask is the single "is this case visible to the task"
// predicate: the case belongs to the task, or one of its member findings does.
// Only triage tasks additionally see cases whose members come from their
// directly related source tasks (task_relations).
func findingCaseVisibleToTask(q findingCaseQueryer, caseID, taskID int64) (bool, error) {
	if caseID <= 0 || taskID <= 0 {
		return false, nil
	}
	var visible bool
	err := q.QueryRow(`SELECT EXISTS (
  SELECT 1 FROM finding_cases c WHERE c.id=$1 AND c.task_id=$2
) OR EXISTS (
  SELECT 1 FROM finding_case_members m JOIN findings f ON f.id = m.finding_id
  WHERE m.case_id=$1 AND (
    f.task_id=$2
    OR (f.task_id IN (SELECT source_task_id FROM task_relations WHERE task_id=$2)
        AND EXISTS (SELECT 1 FROM tasks t WHERE t.id=$2 AND t.task_mode='triage'))
  )
)`, caseID, taskID).Scan(&visible)
	return visible, err
}

// findingsOutsideTaskScope returns the ids that are NOT visible to the task:
// findings of other tasks, missing ids, or (unless the task is a triage task)
// findings of directly related source tasks. Missing ids are included so a
// caller cannot distinguish "does not exist" from "belongs to another task".
func findingsOutsideTaskScope(q findingScopeQueryer, taskID int64, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var triage bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks t WHERE t.id=$1 AND t.task_mode='triage')`, taskID).Scan(&triage); err != nil {
		return nil, err
	}
	query := `SELECT id FROM findings WHERE id = ANY($1::bigint[]) AND task_id = $2`
	if triage {
		query = `SELECT id FROM findings WHERE id = ANY($1::bigint[])
  AND (task_id = $2 OR task_id IN (SELECT source_task_id FROM task_relations WHERE task_id = $2))`
	}
	rows, err := q.Query(query, ids, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	inScope := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		inScope[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var outside []int64
	for _, id := range ids {
		if !inScope[id] {
			outside = append(outside, id)
		}
	}
	return outside, nil
}

func (d *DB) requireFindingCaseForTask(taskID, caseID int64) (*FindingCase, error) {
	visible, err := findingCaseVisibleToTask(d, caseID, taskID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, ErrFindingCaseNotFound
	}
	return d.GetFindingCaseByID(caseID)
}

// CreateFindingCase keeps the legacy task-panel entry point: findings must be
// in the task scope, missing relation metadata is recorded as legacy_manual
// star edges and an explicit legacy severity above the derived maximum is
// stored as a confirmed severity.
func (d *DB) CreateFindingCase(taskID int64, title, summary, severity, actor string, findingIDs []int64) (*FindingCase, error) {
	if taskID <= 0 {
		return nil, fmt.Errorf("%w: task id is required", ErrFindingCaseInvalid)
	}
	c, err := d.CreateLegacyFindingCase(taskID, title, summary, actor, findingIDs)
	if err != nil {
		return nil, err
	}
	severity = strings.ToLower(strings.TrimSpace(severity))
	if severity != "" {
		if !ValidSeverity(severity) {
			return nil, fmt.Errorf("%w: severity must be critical, high, medium or low", ErrFindingCaseInvalid)
		}
		if severityRank(severity) > severityRank(c.Severity) {
			confirmed, err := d.ConfirmFindingCaseSeverity(c.ID, severity, "legacy task panel setting", actor)
			if err != nil {
				return nil, err
			}
			c = confirmed
		}
	}
	c.TaskID = taskID
	return c, nil
}

// MergeIntoFindingCase keeps the legacy task-scoped merge signature.
func (d *DB) MergeIntoFindingCase(taskID, caseID int64, findingIDs []int64, actor string) (*FindingCase, error) {
	if taskID <= 0 || caseID <= 0 {
		return nil, fmt.Errorf("%w: task and case ids are required", ErrFindingCaseInvalid)
	}
	if _, err := d.requireFindingCaseForTask(taskID, caseID); err != nil {
		return nil, err
	}
	ids, err := distinctPositiveIDs(findingIDs)
	if err != nil {
		return nil, err
	}
	outside, err := findingsOutsideTaskScope(d, taskID, ids)
	if err != nil {
		return nil, err
	}
	if len(outside) > 0 {
		return nil, fmt.Errorf("%w: findings must belong to task %d", ErrFindingNotFound, taskID)
	}
	c, err := d.MergeIntoGlobalFindingCaseLegacy(caseID, ids, actor)
	if err != nil {
		return nil, err
	}
	c.TaskID = taskID
	return c, nil
}

// DetachFindingFromCase keeps the legacy task-scoped detach signature.
func (d *DB) DetachFindingFromCase(taskID, caseID, findingID int64, reason, actor string) (*FindingCase, error) {
	if taskID <= 0 || caseID <= 0 || findingID <= 0 {
		return nil, fmt.Errorf("%w: task, case and finding ids are required", ErrFindingCaseInvalid)
	}
	if _, err := d.requireFindingCaseForTask(taskID, caseID); err != nil {
		return nil, err
	}
	c, err := d.DetachFindingFromCaseGlobal(caseID, findingID, reason, actor)
	if err != nil {
		return nil, err
	}
	c.TaskID = taskID
	return c, nil
}

// UpdateFindingCaseReport keeps the legacy combined report/meta patch: title
// and summary update metadata, report creates a new immutable report version
// and an explicit severity above the derived maximum is confirmed.
func (d *DB) UpdateFindingCaseReport(taskID, caseID, expectedVersion int64, title, summary, severity, report, actor string) (*FindingCase, error) {
	if taskID <= 0 || caseID <= 0 {
		return nil, fmt.Errorf("%w: task and case ids are required", ErrFindingCaseInvalid)
	}
	if expectedVersion < 0 {
		return nil, fmt.Errorf("%w: expected_version must not be negative", ErrFindingCaseInvalid)
	}
	current, err := d.requireFindingCaseForTask(taskID, caseID)
	if err != nil {
		return nil, err
	}
	if len([]rune(report)) > findingCaseMaxBody {
		return nil, fmt.Errorf("%w: report too long (max %d)", ErrFindingCaseInvalid, findingCaseMaxBody)
	}
	severity = strings.ToLower(strings.TrimSpace(severity))
	if severity != "" && !ValidSeverity(severity) {
		return nil, fmt.Errorf("%w: severity must be critical, high, medium or low", ErrFindingCaseInvalid)
	}
	// Report version check first so a stale caller cannot partially update meta.
	if current.ReportVersion != expectedVersion {
		return nil, fmt.Errorf("%w: expected report version %d, current version is %d", ErrFindingCaseVersionConflict, expectedVersion, current.ReportVersion)
	}
	titleNorm := normalizeCaseText(title, findingCaseMaxTitle)
	summaryNorm := normalizeCaseText(summary, findingCaseMaxText)
	if titleNorm != current.Title || summaryNorm != current.Summary {
		updated, err := d.UpdateFindingCaseMeta(caseID, current.Version, FindingCaseMetaPatch{Title: &titleNorm, Summary: &summaryNorm}, actor)
		if err != nil {
			return nil, err
		}
		current = updated
	}
	if severity != "" && severity != strings.ToLower(strings.TrimSpace(current.Severity)) {
		confirmed, err := d.ConfirmFindingCaseSeverity(caseID, severity, "legacy report panel setting", actor)
		if err != nil {
			return nil, err
		}
		current = confirmed
	}
	if strings.TrimSpace(report) != strings.TrimSpace(current.Report) {
		updated, err := d.UpdateFindingCaseReportManual(caseID, expectedVersion, report, actor, "legacy report panel update")
		if err != nil {
			return nil, err
		}
		current = updated
	}
	current.TaskID = taskID
	return current, nil
}

// RecordFindingCaseReview keeps the legacy task-scoped review signature.
func (d *DB) RecordFindingCaseReview(taskID, caseID, findingID int64, decision, reason, rootCauseEvidence, reviewer string) (*FindingCaseReview, error) {
	if taskID <= 0 || caseID <= 0 || findingID <= 0 {
		return nil, fmt.Errorf("%w: task, case and finding ids are required", ErrFindingCaseInvalid)
	}
	if _, err := d.requireFindingCaseForTask(taskID, caseID); err != nil {
		return nil, err
	}
	return d.RecordFindingCaseReviewGlobal(caseID, findingID, decision, reason, rootCauseEvidence, reviewer)
}

// GetFindingCase keeps the legacy task-scoped detail signature. The returned
// TaskID echoes the route task for the old panel contract.
func (d *DB) GetFindingCase(taskID, caseID int64) (*FindingCase, error) {
	if taskID <= 0 {
		return nil, ErrFindingCaseNotFound
	}
	c, err := d.requireFindingCaseForTask(taskID, caseID)
	if err != nil {
		return nil, err
	}
	c.TaskID = taskID
	return c, nil
}

// ListFindingCases keeps the legacy task-scoped list signature.
func (d *DB) ListFindingCases(taskID int64, limit int) ([]*FindingCase, error) {
	cases, err := d.ListGlobalFindingCasesForTask(taskID, limit)
	if err != nil {
		return nil, err
	}
	for _, c := range cases {
		c.TaskID = taskID
	}
	return cases, nil
}

// FindingCaseIDForFinding returns the case a finding currently belongs to (0 if none).
func (d *DB) FindingCaseIDForFinding(findingID int64) (int64, error) {
	if findingID <= 0 {
		return 0, nil
	}
	var caseID int64
	err := d.QueryRow(`SELECT case_id FROM finding_case_members WHERE finding_id=$1`, findingID).Scan(&caseID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return caseID, err
}

// FindingCaseIDsByFindingIDs returns a map of standalone finding id → case id
// for every finding currently attached to a case.
func (d *DB) FindingCaseIDsByFindingIDs(findingIDs []int64) (map[int64]int64, error) {
	out := make(map[int64]int64)
	seen := make(map[int64]bool, len(findingIDs))
	ids := make([]int64, 0, len(findingIDs))
	for _, id := range findingIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Query(`SELECT finding_id, case_id FROM finding_case_members WHERE finding_id = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var findingID, caseID int64
		if err := rows.Scan(&findingID, &caseID); err != nil {
			return nil, err
		}
		out[findingID] = caseID
	}
	return out, rows.Err()
}

// FindingCaseTaskID resolves the origin task of a case id (0 when the case is
// global and has no origin task). It returns ErrFindingCaseNotFound when the
// case does not exist.
func (d *DB) FindingCaseTaskID(caseID int64) (int64, error) {
	if caseID <= 0 {
		return 0, ErrFindingCaseNotFound
	}
	var taskID sql.NullInt64
	err := d.QueryRow(`SELECT task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrFindingCaseNotFound
	}
	if err != nil {
		return 0, err
	}
	return taskID.Int64, nil
}
