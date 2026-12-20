package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	TaskModeGoal     = "goal"
	TaskModeCoverage = "coverage"
	TaskModeTriage   = "triage"
	// TaskModeRiskVerify runs a restricted, server-side, read-only verification
	// of one risk match. It never starts planner/worker LLM loops.
	TaskModeRiskVerify = "risk_verify"

	FrontierUntested      = "untested"
	FrontierRunning       = "running"
	FrontierVerifiedClean = "verified_clean"
	FrontierVulnerable    = "vulnerable"
	FrontierWaived        = "waived"
	FrontierOutOfScope    = "out_of_scope"

	MaxFrontierRiskAreas = 32
	MaxFrontierCells     = 2000
	maxFrontierReason    = 500
)

// ValidTaskMode reports whether mode is one of the supported task modes.
func ValidTaskMode(mode string) bool {
	return mode == TaskModeGoal || mode == TaskModeCoverage || mode == TaskModeTriage || mode == TaskModeRiskVerify
}

// NormalizeRiskArea folds a risk class to one canonical key so "SQL injection",
// "SQLi" and "sqli" do not become three distinct frontier cells.
func NormalizeRiskArea(raw string) string {
	s := strings.ToLower(NormalizeCoverageField(raw))
	if s == "" {
		return ""
	}
	if alias, ok := riskAreaAliases[s]; ok {
		return alias
	}
	return s
}

var riskAreaAliases = map[string]string{
	"sql injection":                     "sqli",
	"sql_injection":                     "sqli",
	"sql-injection":                     "sqli",
	"bola":                              "idor",
	"broken object level authorization": "idor",
	"broken object":                     "idor",
	"broken object level authorisation": "idor",
	"cross-site scripting":              "xss",
	"cross site scripting":              "xss",
	"rce":                               "rce",
	"remote code execution":             "rce",
	"command injection":                 "command_injection",
	"command_injection":                 "command_injection",
	"cmdi":                              "command_injection",
	"lfi":                               "lfi",
	"path traversal":                    "path_traversal",
	"path_traversal":                    "path_traversal",
	"directory traversal":               "path_traversal",
	"local file inclusion":              "lfi",
	"broken access control":             "access_control",
	"access control":                    "access_control",
	"broken authentication":             "auth",
	"authentication":                    "auth",
	"arbitrary file upload":             "upload",
	"unrestricted file upload":          "upload",
	"server-side request forgery":       "ssrf",
	"server side request forgery":       "ssrf",
	"open redirect":                     "open_redirect",
}

// CoverageCell is one frontier cell: a surface x risk class x actor state.
type CoverageCell struct {
	ID        int64     `json:"-"`
	Surface   string    `json:"surface"`
	RiskArea  string    `json:"risk_area"`
	Actor     string    `json:"actor"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CoverageFrontier is the bounded view of one task's coverage state.
type CoverageFrontier struct {
	TaskID           int64          `json:"task_id"`
	Mode             string         `json:"task_mode"`
	Total            int            `json:"total"`
	Uncovered        int            `json:"uncovered"`
	ByState          map[string]int `json:"by_state"`
	Cells            []CoverageCell `json:"cells"`
	DesiredTotal     int            `json:"desired_total"`
	Truncated        bool           `json:"truncated,omitempty"`
	Incomplete       bool           `json:"incomplete,omitempty"`
	IncompleteReason string         `json:"incomplete_reason,omitempty"`
}

// TaskMode returns tasks.task_mode (goal by default).
func (s *AssetStore) DB() *DB {
	if s == nil {
		return nil
	}
	return s.db
}

// TaskMode returns tasks.task_mode (goal by default).
func (s *AssetStore) TaskMode(taskID int64) (string, error) {
	if taskID <= 0 {
		return TaskModeGoal, nil
	}
	var mode string
	if err := s.db.QueryRow(`SELECT COALESCE(task_mode,'goal') FROM tasks WHERE id=$1`, taskID).Scan(&mode); err != nil {
		return TaskModeGoal, err
	}
	if !ValidTaskMode(mode) {
		return TaskModeGoal, nil
	}
	return mode, nil
}

// SetTaskMode validates and updates tasks.task_mode.
func (s *AssetStore) SetTaskMode(taskID int64, mode string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = TaskModeGoal
	}
	if !ValidTaskMode(mode) {
		return fmt.Errorf("task_mode must be goal, coverage or triage")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(`UPDATE tasks SET task_mode=$2 WHERE id=$1`, taskID, mode)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if _, err := reconcileCoverageFrontierTx(tx, taskID); err != nil {
		return err
	}
	return tx.Commit()
}

func frontierHost(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.Trim(s, "[]")
	s = strings.TrimRight(s, ".")
	if s == "" {
		return ""
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	if !frontierHostRe.MatchString(s) {
		return ""
	}
	return s
}

func canonicalFrontierCIDR(raw string) string {
	_, network, err := net.ParseCIDR(strings.TrimSpace(raw))
	if err != nil || network == nil {
		return ""
	}
	return network.String()
}

func canonicalFrontierURL(raw string) string {
	s := strings.TrimSpace(raw)
	fields := strings.Fields(s)
	if len(fields) == 2 && fields[0] == strings.ToUpper(fields[0]) {
		if candidate, err := url.Parse(fields[1]); err == nil &&
			(candidate.Scheme == "http" || candidate.Scheme == "https") {
			s = fields[1]
		}
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	host := frontierHost(u.Hostname())
	if host == "" {
		return ""
	}
	if port := u.Port(); port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.User = nil
	u.Host = host
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

// normalizeFrontierSurface is the operator/API surface form. Typed collection
// surfaces keep their prefix; CIDRs and URLs retain their full meaning.
func normalizeFrontierSurface(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "domain:") {
		host := frontierHost(strings.TrimPrefix(s, "domain:"))
		if host == "" {
			return ""
		}
		return "domain:" + host
	}
	if cidr := canonicalFrontierCIDR(s); cidr != "" {
		return cidr
	}
	if canonical := canonicalFrontierURL(raw); canonical != "" {
		return canonical
	}
	host := frontierHost(s)
	if host == "" || strings.ContainsAny(s, " /?#,;'\"\\") {
		return ""
	}
	return host
}

// coverageEvidenceSurface maps an agent's coverage declaration to the only
// frontier surface it can address. It never maps a URL to its host: proving one
// endpoint does not cover every endpoint on that host. Collection surfaces
// (domain:) are intentionally unreachable from a single agent declaration.
func coverageEvidenceSurface(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(strings.ToLower(s), "domain:") {
		return ""
	}
	if cidr := canonicalFrontierCIDR(s); cidr != "" {
		return cidr
	}
	if canonical := canonicalFrontierURL(s); canonical != "" {
		return canonical
	}
	if strings.ContainsAny(s, " /?#,;'\"\\") {
		return ""
	}
	return frontierHost(s)
}

// CoverageEvidenceSurface returns the exact canonical frontier surface an
// evidence claim can address. It never broadens a URL or endpoint to its host
// and never maps a single host to a root-domain collection.
func CoverageEvidenceSurface(raw string) string {
	return coverageEvidenceSurface(raw)
}

func scopeFrontierSurface(kind, domain, netText string) string {
	switch kind {
	case "root_domain", "egress_domain":
		if host := frontierHost(domain); host != "" {
			return "domain:" + host
		}
	case "subdomain", "domain", "egress_host":
		return frontierHost(domain)
	case "ip":
		ip, _, err := net.ParseCIDR(netText)
		if err != nil {
			ip = net.ParseIP(strings.TrimSpace(netText))
		}
		if ip != nil {
			return ip.String()
		}
	case "cidr", "egress_cidr":
		if netText == "" {
			netText = domain
		}
		return canonicalFrontierCIDR(netText)
	}
	return ""
}

var (
	frontierHostRe = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
)

// frontierRiskAreasTx returns the capped risk areas plus how many distinct
// normalized risk areas existed before the cap, so callers can surface
// truncation instead of silently dropping requirements.
func frontierRiskAreasTx(tx *sql.Tx, taskID int64) ([]string, int, error) {
	rows, err := tx.Query(`
SELECT n.payload FROM exploration_nodes n
JOIN tasks t ON t.exploration_id = n.exploration_id
WHERE t.id = $1 AND n.kind = 'goal'`, taskID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, 0, err
		}
		var p struct {
			VulnClass string `json:"vulnclass"`
		}
		if json.Unmarshal(raw, &p) != nil {
			continue
		}
		if ra := NormalizeRiskArea(p.VulnClass); ra != "" {
			seen[ra] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := make([]string, 0, len(seen))
	for ra := range seen {
		out = append(out, ra)
	}
	sort.Strings(out)
	total := len(out)
	if len(out) > MaxFrontierRiskAreas {
		out = out[:MaxFrontierRiskAreas]
	}
	return out, total, nil
}

// coverageFrontierPlan is the desired frontier implied by the task's current
// goal risk areas and operator-approved scope, independent of the cells that
// were actually materialized.
type coverageFrontierPlan struct {
	Risks            []string
	Surfaces         []string
	RiskAreasTotal   int
	DroppedRiskAreas int
	DesiredCells     int
	Truncated        bool
	Incomplete       bool
	IncompleteReason string
}

func coverageFrontierPlanTx(tx *sql.Tx, taskID int64) (coverageFrontierPlan, error) {
	var p coverageFrontierPlan
	risks, totalRisks, err := frontierRiskAreasTx(tx, taskID)
	if err != nil {
		return p, err
	}
	surfaces, err := frontierSurfacesTx(tx, taskID)
	if err != nil {
		return p, err
	}
	p.Risks, p.Surfaces = risks, surfaces
	p.RiskAreasTotal = totalRisks
	p.DroppedRiskAreas = totalRisks - len(risks)
	p.DesiredCells = totalRisks * len(surfaces)
	var reasons []string
	if totalRisks == 0 {
		reasons = append(reasons, "no goal risk areas: add a vulnclass to at least one goal node")
	}
	if len(surfaces) == 0 {
		reasons = append(reasons, "no recognizable operator-approved scope surfaces: add and approve a host/domain/CIDR task scope")
	}
	if p.DroppedRiskAreas > 0 {
		reasons = append(reasons, fmt.Sprintf("risk areas exceed the limit of %d (%d dropped)", MaxFrontierRiskAreas, p.DroppedRiskAreas))
	}
	if p.DesiredCells > MaxFrontierCells {
		reasons = append(reasons, fmt.Sprintf("desired cells %d exceed the limit of %d", p.DesiredCells, MaxFrontierCells))
	}
	p.Truncated = p.DroppedRiskAreas > 0 || p.DesiredCells > MaxFrontierCells
	p.Incomplete = len(reasons) > 0
	p.IncompleteReason = strings.Join(reasons, "; ")
	return p, nil
}

func (s *AssetStore) coverageFrontierPlan(taskID int64) (coverageFrontierPlan, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return coverageFrontierPlan{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	return coverageFrontierPlanTx(tx, taskID)
}

func frontierSurfacesTx(tx *sql.Tx, taskID int64) ([]string, error) {
	rows, err := tx.Query(`
SELECT kind, COALESCE(domain,''), COALESCE(net::text,'')
FROM task_scope
WHERE task_id=$1 AND approved_by_operator=true AND COALESCE(expanded,false)=false
  AND kind IN ('root_domain','subdomain','domain','ip','cidr')
UNION ALL
SELECT 'egress_' || e.kind, e.value, ''
FROM task_scope_egress e
WHERE e.task_id=$1
  AND EXISTS (
      SELECT 1 FROM task_scope ts
      WHERE ts.task_id=e.task_id AND ts.kind='company'
        AND ts.company_id=e.company_id
        AND ts.approved_by_operator=true AND COALESCE(ts.expanded,false)=false
  )`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var kind, value, netStr string
		if err := rows.Scan(&kind, &value, &netStr); err != nil {
			return nil, err
		}
		if s := scopeFrontierSurface(kind, value, netStr); s != "" {
			seen[s] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out, nil
}

// reconcileCoverageFrontierTx makes active cells exactly match the task's
// current coverage mode, operator-approved surfaces and goal risk areas.
//
// Cells are soft-retired rather than deleted: coverage_frontier_history has an
// ON DELETE CASCADE foreign key to the cell, so deletion would erase audit
// history. Re-entering the same mode/scope/goal reactivates the existing row at
// untested, never at an old verified_clean or waived state. Inactive rows are
// excluded from quotas and all current-state readers.
func reconcileCoverageFrontierTx(tx *sql.Tx, taskID int64) (int, error) {
	if _, err := tx.Exec(
		`SELECT pg_advisory_xact_lock(hashtextextended('suncrow_coverage_frontier:' || ($1::bigint)::text, 0))`,
		taskID,
	); err != nil {
		return 0, err
	}
	var mode string
	if err := tx.QueryRow(`SELECT COALESCE(task_mode,'goal') FROM tasks WHERE id=$1`, taskID).Scan(&mode); err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	enabled := mode == TaskModeCoverage
	var risks, surfaces []string
	desiredSurfaces := make([]string, 0)
	desiredRisks := make([]string, 0)
	if enabled {
		plan, err := coverageFrontierPlanTx(tx, taskID)
		if err != nil {
			return 0, err
		}
		risks, surfaces = plan.Risks, plan.Surfaces
		for _, surface := range surfaces {
			for _, risk := range risks {
				if len(desiredSurfaces) >= MaxFrontierCells {
					break
				}
				desiredSurfaces = append(desiredSurfaces, surface)
				desiredRisks = append(desiredRisks, risk)
			}
			if len(desiredSurfaces) >= MaxFrontierCells {
				break
			}
		}
	}
	if _, err := tx.Exec(`
WITH withdrawn AS (
    UPDATE coverage_frontier cf
    SET active=false, reason='not in current coverage frontier', updated_by='frontier_reconcile', updated_at=now()
    WHERE cf.task_id=$1 AND cf.active=true
      AND (
          $4::boolean = FALSE OR cf.actor <> '*'
          OR NOT EXISTS (
              SELECT 1
              FROM unnest($2::text[], $3::text[]) AS desired(surface, risk_area)
              WHERE desired.surface=cf.surface AND desired.risk_area=cf.risk_area
          )
      )
    RETURNING cf.id, cf.surface, cf.risk_area, cf.actor, cf.state
)
INSERT INTO coverage_frontier_history(
    task_id, cell_id, surface, risk_area, actor, old_state, new_state, reason, changed_by
)
SELECT $1, id, surface, risk_area, actor, state, 'withdrawn',
       'not in current coverage frontier', 'frontier_reconcile'
FROM withdrawn`, taskID, desiredSurfaces, desiredRisks, enabled); err != nil {
		return 0, err
	}

	reactivated := int64(0)
	if len(desiredSurfaces) > 0 {
		res, err := tx.Exec(`
WITH restored AS (
    UPDATE coverage_frontier cf
    SET active=true, state='untested', reason='', updated_by='scope_seed', updated_at=now()
    WHERE cf.task_id=$1 AND cf.active=false AND cf.actor='*'
      AND EXISTS (
          SELECT 1
          FROM unnest($2::text[], $3::text[]) AS desired(surface, risk_area)
          WHERE desired.surface=cf.surface AND desired.risk_area=cf.risk_area
      )
    RETURNING cf.id, cf.surface, cf.risk_area, cf.actor
)
INSERT INTO coverage_frontier_history(
    task_id, cell_id, surface, risk_area, actor, old_state, new_state, reason, changed_by
)
SELECT $1, id, surface, risk_area, actor, 'withdrawn', 'untested',
       're-entered current coverage frontier', 'scope_seed'
FROM restored`, taskID, desiredSurfaces, desiredRisks)
		if err != nil {
			return 0, err
		}
		reactivated, _ = res.RowsAffected()

		res, err = tx.Exec(`
INSERT INTO coverage_frontier(task_id, surface, risk_area, actor, state, updated_by, active)
SELECT $1, desired.surface, desired.risk_area, '*', 'untested', 'scope_seed', true
FROM unnest($2::text[], $3::text[]) AS desired(surface, risk_area)
ON CONFLICT (task_id, surface, risk_area, actor) DO NOTHING`, taskID, desiredSurfaces, desiredRisks)
		if err != nil {
			return 0, err
		}
		inserted, _ := res.RowsAffected()
		return int(reactivated + inserted), nil
	}
	return 0, nil
}

func ensureCoverageFrontierTx(tx *sql.Tx, taskID int64) (int, error) {
	return reconcileCoverageFrontierTx(tx, taskID)
}

func reconcileExplorationFrontiersTx(tx *sql.Tx, explorationID int64) error {
	rows, err := tx.Query(`SELECT id FROM tasks WHERE exploration_id=$1 ORDER BY id`, explorationID)
	if err != nil {
		return err
	}
	var taskIDs []int64
	for rows.Next() {
		var taskID int64
		if err := rows.Scan(&taskID); err != nil {
			rows.Close()
			return err
		}
		taskIDs = append(taskIDs, taskID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, taskID := range taskIDs {
		if _, err := reconcileCoverageFrontierTx(tx, taskID); err != nil {
			return err
		}
	}
	return nil
}

// SeedCoverageFrontier materializes frontier cells for a coverage-mode task
// from operator-approved scope only. It also withdraws cells that no longer
// match the current mode, scope and goals.
func (s *AssetStore) SeedCoverageFrontier(taskID int64) (int, error) {
	if taskID <= 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	n, err := ensureCoverageFrontierTx(tx, taskID)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// syncCoverageFrontierTx applies only a server-confirmed frontier state onto a
// matching seeded cell, in the same transaction as the ledger write. The
// worker's declared outcome alone never advances the frontier.
func syncCoverageFrontierTx(tx *sql.Tx, taskID int64, e CoverageEntry) error {
	if _, err := ensureCoverageFrontierTx(tx, taskID); err != nil {
		return err
	}
	newState := strings.TrimSpace(e.ConfirmedState)
	if newState != FrontierUntested && newState != FrontierVerifiedClean && newState != FrontierVulnerable {
		return nil
	}
	surface := coverageEvidenceSurface(e.Surface)
	if surface == "" {
		return nil
	}
	rows, err := tx.Query(`
SELECT id, surface, actor, state FROM coverage_frontier
WHERE task_id=$1 AND active=true AND risk_area=$2 AND surface=$3`,
		taskID, NormalizeRiskArea(e.RiskArea), surface)
	if err != nil {
		return err
	}
	type match struct {
		id     int64
		surf   string
		actor  string
		oldEst string
	}
	var matches []match
	for rows.Next() {
		var m match
		if err := rows.Scan(&m.id, &m.surf, &m.actor, &m.oldEst); err != nil {
			rows.Close()
			return err
		}
		matches = append(matches, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, m := range matches {
		if m.oldEst == FrontierWaived || m.oldEst == newState {
			continue
		}
		if _, err := tx.Exec(`UPDATE coverage_frontier SET state=$2, reason=$3, updated_by=$4, updated_at=now() WHERE id=$1`,
			m.id, newState, e.Reason, e.Worker); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO coverage_frontier_history(task_id, cell_id, surface, risk_area, actor, old_state, new_state, reason, changed_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, taskID, m.id, m.surf, NormalizeRiskArea(e.RiskArea), m.actor, m.oldEst, newState, e.Reason, e.Worker); err != nil {
			return err
		}
	}
	return nil
}

// CoverageFrontierState returns the bounded frontier view for a task, seeding
// eligible cells on first read.
func (s *AssetStore) CoverageFrontierState(taskID int64, limit int) (*CoverageFrontier, error) {
	if _, err := s.SeedCoverageFrontier(taskID); err != nil {
		return nil, err
	}
	mode, err := s.TaskMode(taskID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	var plan coverageFrontierPlan
	if mode == TaskModeCoverage {
		plan, err = s.coverageFrontierPlan(taskID)
		if err != nil {
			return nil, err
		}
	}
	out := &CoverageFrontier{
		TaskID: taskID, Mode: mode, ByState: map[string]int{},
		DesiredTotal: plan.DesiredCells, Truncated: plan.Truncated,
		Incomplete: plan.Incomplete, IncompleteReason: plan.IncompleteReason,
	}
	rows, err := s.db.Query(`SELECT state, COUNT(*) FROM coverage_frontier WHERE task_id=$1 AND active=true GROUP BY state`, taskID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			rows.Close()
			return nil, err
		}
		out.ByState[state] = n
		out.Total += n
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out.Uncovered = out.ByState[FrontierUntested] + out.ByState[FrontierRunning]
	if mode == TaskModeCoverage && out.Total == 0 && !out.Incomplete {
		out.Incomplete = true
		out.IncompleteReason = "no active frontier cells were materialized for the current scope and risk areas"
	}
	cellRows, err := s.db.Query(`
SELECT surface, risk_area, actor, state, reason, updated_by, updated_at
FROM coverage_frontier WHERE task_id=$1 AND active=true
ORDER BY CASE state WHEN 'untested' THEN 0 WHEN 'running' THEN 1 WHEN 'vulnerable' THEN 2 ELSE 3 END,
         risk_area, surface, actor
LIMIT $2`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer cellRows.Close()
	for cellRows.Next() {
		var c CoverageCell
		if err := cellRows.Scan(&c.Surface, &c.RiskArea, &c.Actor, &c.State, &c.Reason, &c.UpdatedBy, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out.Cells = append(out.Cells, c)
	}
	return out, cellRows.Err()
}

// CoverageGateState is the complete coverage-mode completion gate: uncovered
// cells (with a bounded sample) or an incomplete/truncated frontier (zero cells
// or requirements dropped at the risk-area/cell caps) both block completion.
type CoverageGateState struct {
	Uncovered int
	Sample    []CoverageCell
	Blocked   bool
	Reason    string
}

// CoverageGateState evaluates the coverage completion gate for taskID.
func (s *AssetStore) CoverageGateState(taskID int64) (CoverageGateState, error) {
	var st CoverageGateState
	if taskID <= 0 {
		return st, nil
	}
	mode, err := s.TaskMode(taskID)
	if err != nil || mode != TaskModeCoverage {
		return st, err
	}
	if _, err := s.SeedCoverageFrontier(taskID); err != nil {
		return st, err
	}
	plan, err := s.coverageFrontierPlan(taskID)
	if err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM coverage_frontier WHERE task_id=$1 AND active=true AND state IN ('untested','running')`, taskID).Scan(&st.Uncovered); err != nil {
		return st, err
	}
	if st.Uncovered == 0 {
		var active int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM coverage_frontier WHERE task_id=$1 AND active=true`, taskID).Scan(&active); err != nil {
			return st, err
		}
		if plan.Incomplete {
			st.Blocked = true
			st.Reason = plan.IncompleteReason
		} else if active == 0 {
			st.Blocked = true
			st.Reason = "no active frontier cells were materialized for the current scope and risk areas"
		}
		return st, nil
	}
	st.Blocked = true
	st.Reason = plan.IncompleteReason
	rows, err := s.db.Query(`
SELECT surface, risk_area, actor, state, reason, updated_by, updated_at
FROM coverage_frontier WHERE task_id=$1 AND active=true AND state IN ('untested','running')
ORDER BY risk_area, surface, actor LIMIT 8`, taskID)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var cell CoverageCell
		if err := rows.Scan(&cell.Surface, &cell.RiskArea, &cell.Actor, &cell.State, &cell.Reason, &cell.UpdatedBy, &cell.UpdatedAt); err != nil {
			return st, err
		}
		st.Sample = append(st.Sample, cell)
	}
	return st, rows.Err()
}

// CoverageGate reports whether coverage-mode completion is blocked by untested
// or running cells, with a bounded sample so the refusal is actionable. Blocked
// is also true when the frontier is incomplete or truncated with no uncovered
// cells; use CoverageGateState to read that reason.
func (s *AssetStore) CoverageGate(taskID int64) (uncovered int, sample []CoverageCell, blocked bool, err error) {
	st, err := s.CoverageGateState(taskID)
	if err != nil {
		return 0, nil, false, err
	}
	return st.Uncovered, st.Sample, st.Blocked, nil
}

// WaiveCoverageCell is the operator waiver path: it requires a reason, moves
// matching cell(s) to waived, and appends a frontier history row. It never
// modifies the original finding or ledger evidence.
func (s *AssetStore) WaiveCoverageCell(taskID int64, surface, riskArea, actor, reason, by string) (int, error) {
	if taskID <= 0 {
		return 0, fmt.Errorf("task id is required")
	}
	riskArea = NormalizeRiskArea(riskArea)
	if riskArea == "" {
		return 0, fmt.Errorf("risk_area is required")
	}
	surface = strings.TrimSpace(surface)
	if surface != "" {
		surface = normalizeFrontierSurface(surface)
		if surface == "" {
			return 0, fmt.Errorf("surface is not a valid host or scope value")
		}
	}
	if actor = strings.TrimSpace(actor); actor == "" {
		actor = "*"
	}
	reason = NormalizeCoverageField(reason)
	if reason == "" {
		return 0, fmt.Errorf("reason is required for a coverage waiver")
	}
	if len([]rune(reason)) > maxFrontierReason {
		return 0, fmt.Errorf("reason too long (max %d)", maxFrontierReason)
	}
	if by = strings.TrimSpace(by); by == "" {
		by = "operator"
	}
	if _, err := s.SeedCoverageFrontier(taskID); err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended('suncrow_coverage_frontier:' || ($1::bigint)::text, 0))`, taskID); err != nil {
		return 0, err
	}
	query := `SELECT id, surface, actor, state FROM coverage_frontier
WHERE task_id=$1 AND active=true AND risk_area=$2 AND actor=$3`
	args := []any{taskID, riskArea, actor}
	if surface != "" {
		query += ` AND surface=$4`
		args = append(args, surface)
	}
	rows, err := tx.Query(query, args...)
	if err != nil {
		return 0, err
	}
	var cells []struct {
		id      int64
		state   string
		surface string
		actor   string
	}
	for rows.Next() {
		var c struct {
			id      int64
			state   string
			surface string
			actor   string
		}
		if err := rows.Scan(&c.id, &c.surface, &c.actor, &c.state); err != nil {
			rows.Close()
			return 0, err
		}
		cells = append(cells, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(cells) == 0 {
		return 0, fmt.Errorf("no matching coverage frontier cell (risk_area=%s actor=%s surface=%s)", riskArea, actor, surface)
	}
	changed := 0
	for _, c := range cells {
		if c.state == FrontierWaived {
			continue
		}
		if _, err := tx.Exec(`UPDATE coverage_frontier SET state=$2, reason=$3, updated_by=$4, updated_at=now() WHERE id=$1`,
			c.id, FrontierWaived, reason, by); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`INSERT INTO coverage_frontier_history(task_id, cell_id, surface, risk_area, actor, old_state, new_state, reason, changed_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, taskID, c.id, c.surface, riskArea, c.actor, c.state, FrontierWaived, reason, by); err != nil {
			return 0, err
		}
		changed++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return changed, nil
}
