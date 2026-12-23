package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	CaseRelationFingerprintDuplicate = "fingerprint_duplicate"
	CaseRelationSameRootCause       = "same_root_cause"
	CaseRelationComposite           = "composite_escalation"
	CaseRelationRelatedManual       = "related_manual"
	CaseRelationLegacyManual        = "legacy_manual"

	CaseSourceAutoFingerprint = "auto_fingerprint"
	CaseSourceAutoSemantic    = "auto_semantic"
	CaseSourceAISuggestion    = "ai_suggestion"
	CaseSourceManual          = "manual"
	CaseSourceLegacy          = "legacy"

	CaseGroupDedup         = "dedup"
	CaseGroupSameRootCause = "same_root_cause"
	CaseGroupComposite     = "composite"
	CaseGroupMixed         = "mixed"
	CaseGroupLegacy        = "legacy"

	SeverityModeDerivedMax        = "derived_max"
	SeverityModeCombinedConfirmed = "combined_confirmed"

	ReportModeAuto   = "auto"
	ReportModeManual = "manual"

	ReportStatusNone       = "none"
	ReportStatusQueued     = "queued"
	ReportStatusGenerating = "generating"
	ReportStatusReady      = "ready"
	ReportStatusFailed     = "failed"

	SuggestionActionMerge  = "merge"
	SuggestionActionDetach = "detach"

	SuggestionStatePending  = "pending"
	SuggestionStateAccepted = "accepted"
	SuggestionStateRejected = "rejected"
	SuggestionStateExpired  = "expired"
)

type FindingCaseRelation struct {
	ID           int64     `json:"id"`
	CaseID       int64     `json:"case_id"`
	FindingA     int64     `json:"finding_a"`
	FindingB     int64     `json:"finding_b"`
	RelationKind string    `json:"relation_kind"`
	Direction    string    `json:"direction"`
	Confidence   *float64  `json:"confidence,omitempty"`
	Rationale    string    `json:"rationale"`
	Source       string    `json:"source"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
}

type FindingCaseRelationInput struct {
	FindingA     int64    `json:"finding_a"`
	FindingB     int64    `json:"finding_b"`
	RelationKind string   `json:"relation_kind"`
	Direction    string   `json:"direction"`
	Rationale    string   `json:"rationale"`
	Confidence   *float64 `json:"confidence"`
}

type FindingCaseClosure struct {
	CaseID           int64           `json:"case_id"`
	Reason           string          `json:"reason"`
	Actor            string          `json:"actor"`
	ClosedAt         time.Time       `json:"closed_at"`
	RemovedFindingID *int64          `json:"removed_finding_id,omitempty"`
	MergedIntoCaseID *int64          `json:"merged_into_case_id,omitempty"`
	SplitFromCaseID  *int64          `json:"split_from_case_id,omitempty"`
	Members          json.RawMessage `json:"members"`
	Relations        json.RawMessage `json:"relations"`
	GroupKind        string          `json:"group_kind"`
	SeverityMode     string          `json:"severity_mode"`
	Severity         string          `json:"severity"`
	ReportVersion    int64           `json:"report_version"`
}

// ---------------------------------------------------------------------------
// Locking: identity layer first (sorted keys), then issue/case locks (sorted
// case ids). Never acquire them in the reverse order.
// ---------------------------------------------------------------------------

func lockFindingIdentityKeysTx(tx *sql.Tx, keys []string) error {
	seen := map[string]bool{}
	var sorted []string
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, k); err != nil {
			return err
		}
	}
	return nil
}

func lockFindingIssueTx(tx *sql.Tx, caseIDs ...int64) error {
	uniq := map[int64]bool{}
	var sorted []int64
	for _, id := range caseIDs {
		if id <= 0 || uniq[id] {
			continue
		}
		uniq[id] = true
		sorted = append(sorted, id)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	for _, id := range sorted {
		if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended('suncrow_finding_issue:' || ($1::bigint)::text, 0))`, id); err != nil {
			return err
		}
	}
	return nil
}

func loadIdentityLockKeysTx(tx *sql.Tx, ids []int64) ([]string, error) {
	var keys []string
	for _, id := range ids {
		var key string
		err := tx.QueryRow(`SELECT COALESCE(NULLIF(dedup_key,''), COALESCE(fingerprint,''))
FROM findings WHERE id=$1`, id).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if key != "" {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// ---------------------------------------------------------------------------
// Blocks / relations / connectivity
// ---------------------------------------------------------------------------

func normalizePair(a, b int64) (int64, int64) {
	if a > b {
		return b, a
	}
	return a, b
}

// blockedPairsTx returns the blocked pairs among ids from both the global table
// and the legacy task-scoped table (rollout compatibility).
func blockedPairsTx(tx *sql.Tx, ids []int64) (map[[2]int64]string, error) {
	out := map[[2]int64]string{}
	if len(ids) < 2 {
		return out, nil
	}
	rows, err := tx.Query(`
SELECT finding_a, finding_b, COALESCE(reason,'') FROM finding_case_blocks_global
WHERE finding_a = ANY($1::bigint[]) AND finding_b = ANY($1::bigint[])
UNION ALL
SELECT finding_a, finding_b, COALESCE(reason,'') FROM finding_case_blocks
WHERE finding_a = ANY($1::bigint[]) AND finding_b = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b int64
		var reason string
		if err := rows.Scan(&a, &b, &reason); err != nil {
			return nil, err
		}
		a, b = normalizePair(a, b)
		out[[2]int64{a, b}] = reason
	}
	return out, rows.Err()
}

func checkGlobalCaseBlocksTx(tx *sql.Tx, ids []int64) error {
	blocks, err := blockedPairsTx(tx, ids)
	if err != nil {
		return err
	}
	for pair, reason := range blocks {
		if reason == "" {
			return fmt.Errorf("%w: findings %d and %d were manually separated; a permanent pair blocker prevents merging them again", ErrFindingCaseConflict, pair[0], pair[1])
		}
		return fmt.Errorf("%w: findings %d and %d were manually separated (%s); a permanent pair blocker prevents merging them again", ErrFindingCaseConflict, pair[0], pair[1], reason)
	}
	return nil
}

func insertGlobalBlockTx(tx *sql.Tx, a, b int64, reason, actor string) error {
	a, b = normalizePair(a, b)
	_, err := tx.Exec(`INSERT INTO finding_case_blocks_global(finding_a, finding_b, reason, created_by)
VALUES ($1,$2,$3,$4) ON CONFLICT (finding_a, finding_b) DO NOTHING`, a, b, reason, actor)
	return err
}

func loadCaseRelationsTx(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, caseID int64) ([]FindingCaseRelation, error) {
	rows, err := q.Query(`SELECT id, case_id, finding_a, finding_b, relation_kind, direction, confidence, rationale, source, created_by, created_at
FROM finding_case_relations WHERE case_id=$1 ORDER BY finding_a, finding_b, relation_kind, id`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FindingCaseRelation
	for rows.Next() {
		var r FindingCaseRelation
		var conf sql.NullFloat64
		if err := rows.Scan(&r.ID, &r.CaseID, &r.FindingA, &r.FindingB, &r.RelationKind, &r.Direction, &conf, &r.Rationale, &r.Source, &r.CreatedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		if conf.Valid {
			v := conf.Float64
			r.Confidence = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// connectedComponents partitions ids using the undirected edges.
func connectedComponents(ids []int64, edges [][2]int64) [][]int64 {
	parent := make(map[int64]int64, len(ids))
	for _, id := range ids {
		parent[id] = id
	}
	var find func(int64) int64
	find = func(x int64) int64 {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	for _, e := range edges {
		ra, rb := find(e[0]), find(e[1])
		if ra != rb {
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}
	}
	groups := map[int64][]int64{}
	for _, id := range ids {
		root := find(id)
		groups[root] = append(groups[root], id)
	}
	out := make([][]int64, 0, len(groups))
	for _, g := range groups {
		slices.Sort(g)
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

func relationEdges(rels []FindingCaseRelation) [][2]int64 {
	out := make([][2]int64, 0, len(rels))
	for _, r := range rels {
		out = append(out, [2]int64{r.FindingA, r.FindingB})
	}
	return out
}

func inputRelationEdges(rels []FindingCaseRelationInput) [][2]int64 {
	out := make([][2]int64, 0, len(rels))
	for _, r := range rels {
		out = append(out, [2]int64{r.FindingA, r.FindingB})
	}
	return out
}

func validRelationKind(kind string) bool {
	switch kind {
	case CaseRelationFingerprintDuplicate, CaseRelationSameRootCause, CaseRelationComposite,
		CaseRelationRelatedManual, CaseRelationLegacyManual:
		return true
	}
	return false
}

func normalizeRelationInput(in FindingCaseRelationInput, members map[int64]bool) (FindingCaseRelationInput, error) {
	return normalizeRelationInputWithLegacy(in, members, false)
}

func normalizeRelationInputWithLegacy(in FindingCaseRelationInput, members map[int64]bool, allowLegacy bool) (FindingCaseRelationInput, error) {
	in.RelationKind = strings.ToLower(strings.TrimSpace(in.RelationKind))
	in.Direction = strings.ToLower(strings.TrimSpace(in.Direction))
	in.Rationale = normalizeCaseText(in.Rationale, findingCaseMaxNote)
	if in.Direction == "" {
		in.Direction = "none"
	}
	if in.Direction != "none" && in.Direction != "a_to_b" && in.Direction != "b_to_a" {
		return in, fmt.Errorf("%w: invalid relation direction %q", ErrFindingCaseInvalid, in.Direction)
	}
	if !validRelationKind(in.RelationKind) {
		return in, fmt.Errorf("%w: invalid relation kind %q", ErrFindingCaseInvalid, in.RelationKind)
	}
	if in.RelationKind == CaseRelationLegacyManual && !allowLegacy {
		return in, fmt.Errorf("%w: legacy_manual relations are reserved for migration", ErrFindingCaseInvalid)
	}
	if in.FindingA <= 0 || in.FindingB <= 0 || in.FindingA == in.FindingB {
		return in, fmt.Errorf("%w: a relation needs two distinct positive finding ids", ErrFindingCaseInvalid)
	}
	if !members[in.FindingA] || !members[in.FindingB] {
		return in, fmt.Errorf("%w: relation endpoints must be members of the case", ErrFindingCaseInvalid)
	}
	if in.RelationKind == CaseRelationRelatedManual || in.RelationKind == CaseRelationComposite {
		if in.Rationale == "" {
			return in, fmt.Errorf("%w: relation %s requires a rationale", ErrFindingCaseInvalid, in.RelationKind)
		}
	}
	if in.RelationKind == CaseRelationFingerprintDuplicate {
		in.Rationale = "同指纹重复观测"
	}
	if in.FindingA > in.FindingB {
		in.FindingA, in.FindingB = in.FindingB, in.FindingA
		if in.Direction == "a_to_b" {
			in.Direction = "b_to_a"
		} else if in.Direction == "b_to_a" {
			in.Direction = "a_to_b"
		}
	}
	return in, nil
}

func insertCaseRelationTx(tx *sql.Tx, caseID int64, in FindingCaseRelationInput, source, actor string) (int64, error) {
	var id int64
	err := tx.QueryRow(`INSERT INTO finding_case_relations
(case_id, finding_a, finding_b, relation_kind, direction, confidence, rationale, source, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT (case_id, finding_a, finding_b, relation_kind) DO NOTHING
RETURNING id`, caseID, in.FindingA, in.FindingB, in.RelationKind, in.Direction, in.Confidence, in.Rationale, source, actor).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func deriveGroupKind(rels []FindingCaseRelation) string {
	if len(rels) == 0 {
		return CaseGroupLegacy
	}
	kinds := map[string]bool{}
	for _, r := range rels {
		kinds[r.RelationKind] = true
	}
	if len(kinds) == 1 {
		for k := range kinds {
			switch k {
			case CaseRelationFingerprintDuplicate:
				return CaseGroupDedup
			case CaseRelationSameRootCause:
				return CaseGroupSameRootCause
			case CaseRelationComposite:
				return CaseGroupComposite
			case CaseRelationLegacyManual:
				return CaseGroupLegacy
			}
		}
	}
	return CaseGroupMixed
}

// ---------------------------------------------------------------------------
// Identity layer (duplicate_of) projection into the grouping layer.
// ---------------------------------------------------------------------------

func canonicalRootTx(tx *sql.Tx, id int64) (int64, error) {
	cur := id
	for depth := 0; depth < 32; depth++ {
		var dup sql.NullInt64
		err := tx.QueryRow(`SELECT duplicate_of FROM findings WHERE id=$1`, cur).Scan(&dup)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if !dup.Valid || dup.Int64 <= 0 {
			return cur, nil
		}
		cur = dup.Int64
	}
	return cur, nil
}

// syncFingerprintProjectionTx derives fingerprint_duplicate edges from the
// current duplicate_of pointers of the case members, never overriding a
// permanent block. Returns true when any relation edge changed.
func syncFingerprintProjectionTx(tx *sql.Tx, caseID int64) (bool, error) {
	members, err := caseMembersTx(tx, caseID)
	if err != nil || len(members) == 0 {
		return false, err
	}
	inCase := map[int64]bool{}
	for _, id := range members {
		inCase[id] = true
	}
	type pair struct{ a, b int64 }
	desired := map[pair]bool{}
	for _, id := range members {
		root, err := canonicalRootTx(tx, id)
		if err != nil {
			return false, err
		}
		if root <= 0 || root == id || !inCase[root] {
			continue
		}
		a, b := normalizePair(root, id)
		desired[pair{a, b}] = true
	}
	existing, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return false, err
	}
	have := map[pair]int64{}
	for _, r := range existing {
		if r.RelationKind == CaseRelationFingerprintDuplicate && r.Source == CaseSourceAutoFingerprint {
			have[pair{r.FindingA, r.FindingB}] = r.ID
		}
	}
	changed := false
	for p := range desired {
		if _, ok := have[p]; ok {
			continue
		}
		blocked, err := blockedPairsTx(tx, []int64{p.a, p.b})
		if err != nil {
			return false, err
		}
		if len(blocked) > 0 {
			continue
		}
		conf := 1.0
		if _, err := insertCaseRelationTx(tx, caseID, FindingCaseRelationInput{
			FindingA: p.a, FindingB: p.b, RelationKind: CaseRelationFingerprintDuplicate,
			Direction: "none", Rationale: "同指纹重复观测", Confidence: &conf,
		}, CaseSourceAutoFingerprint, "system"); err != nil {
			return false, err
		}
		changed = true
	}
	for p, relID := range have {
		if desired[p] {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM finding_case_relations WHERE id=$1`, relID); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// ---------------------------------------------------------------------------
// Recompute derived caches
// ---------------------------------------------------------------------------

type caseMemberState struct {
	ID                     int64
	TaskID                 int64
	Severity               string
	Status                 string
	VerificationStatus     string
	PoeLevel               int64
	Report                 string
	EvidenceVersion        int64
	ReportEvidenceVersion  int64
	DuplicateOf            int64
	DedupBypass            bool
	CreatedAt              time.Time
}

type findingCaseQuerier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func loadCaseMemberStatesTx(q findingCaseQuerier, caseID int64) ([]caseMemberState, error) {
	rows, err := q.Query(`SELECT f.id, COALESCE(f.task_id,0), COALESCE(f.severity,''), COALESCE(f.status,'pending'),
       COALESCE(f.verification_status,''), COALESCE(f.poe_level,0), COALESCE(f.report,''),
       COALESCE(f.evidence_version,0), COALESCE(f.report_evidence_version,0),
       COALESCE(f.duplicate_of,0), f.dedup_bypass, f.created_at
FROM finding_case_members m JOIN findings f ON f.id = m.finding_id
WHERE m.case_id=$1 ORDER BY f.id`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []caseMemberState
	for rows.Next() {
		var s caseMemberState
		if err := rows.Scan(&s.ID, &s.TaskID, &s.Severity, &s.Status, &s.VerificationStatus, &s.PoeLevel,
			&s.Report, &s.EvidenceVersion, &s.ReportEvidenceVersion, &s.DuplicateOf, &s.DedupBypass, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func aggregateCaseStatus(states []caseMemberState) string {
	if len(states) == 0 {
		return ""
	}
	counts := map[string]int{}
	for _, s := range states {
		st := strings.ToLower(strings.TrimSpace(s.Status))
		if st == "" {
			st = FindingPending
		}
		counts[st]++
	}
	if counts[FindingConfirmed] > 0 {
		return FindingConfirmed
	}
	if counts[FindingInProgress] > 0 {
		return FindingInProgress
	}
	if counts[FindingPending] > 0 {
		return FindingPending
	}
	for st, n := range counts {
		if n == len(states) {
			return st
		}
	}
	return "mixed"
}

func computeCaseDigest(states []caseMemberState, rels []FindingCaseRelation, groupKind, severityMode, severityRationale string) string {
	h := sha256.New()
	for _, s := range states {
		rh := sha256.Sum256([]byte(s.Report))
		fmt.Fprintf(h, "m:%d|sev:%s|st:%s|vs:%s|poe:%d|task:%d|dup:%d|bp:%t|rh:%s|ev:%d|rev:%d\n",
			s.ID, s.Severity, s.Status, s.VerificationStatus, s.PoeLevel, s.TaskID, s.DuplicateOf, s.DedupBypass,
			hex.EncodeToString(rh[:8]), s.EvidenceVersion, s.ReportEvidenceVersion)
	}
	for _, r := range rels {
		fmt.Fprintf(h, "r:%d-%d|k:%s|d:%s|s:%s|q:%s\n", r.FindingA, r.FindingB, r.RelationKind, r.Direction, r.Source, r.Rationale)
	}
	fmt.Fprintf(h, "g:%s|sm:%s|sr:%s\n", groupKind, severityMode, severityRationale)
	return hex.EncodeToString(h.Sum(nil))
}

func jsonString(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// recomputeFindingCaseTx recomputes the derived cache columns of one case and
// never writes manual fields (title/summary/root_cause/primary/report/severity
// confirmation inputs). It bumps version only when content actually changed.
func recomputeFindingCaseTx(tx *sql.Tx, caseID int64) error {
	var groupKind, severityMode, severityRationale, state string
	var reportSourceDigest string
	var oldMembers, oldEffective, oldAsset, oldTask int
	var oldSeverity, oldStatus, oldVerif, oldRetest string
	var oldStale bool
	var oldCompany sql.NullInt64
	err := tx.QueryRow(`SELECT group_kind, severity_mode, severity_rationale, state, report_source_digest,
       member_count, effective_member_count, COALESCE(severity,''), severity_confirmed_stale, company_id,
       asset_count, task_count, status_summary::text, verification_summary::text, retest_summary::text
FROM finding_cases WHERE id=$1`, caseID).Scan(&groupKind, &severityMode, &severityRationale, &state, &reportSourceDigest,
		&oldMembers, &oldEffective, &oldSeverity, &oldStale, &oldCompany, &oldAsset, &oldTask, &oldStatus, &oldVerif, &oldRetest)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrFindingCaseNotFound
	}
	if err != nil {
		return err
	}
	states, err := loadCaseMemberStatesTx(tx, caseID)
	if err != nil {
		return err
	}
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return err
	}
	memberCount := len(states)
	effectiveCount := 0
	byStatus := map[string]int{}
	byVerification := map[string]int{}
	var effectiveSeverities []string
	var firstSeen, lastSeen *time.Time
	for _, s := range states {
		st := strings.ToLower(strings.TrimSpace(s.Status))
		if st == "" {
			st = FindingPending
		}
		byStatus[st]++
		vs := strings.ToLower(strings.TrimSpace(s.VerificationStatus))
		if vs == "" {
			vs = "unverified"
		}
		byVerification[vs]++
		if !dismissesFindingDedup(st) {
			effectiveCount++
			effectiveSeverities = append(effectiveSeverities, s.Severity)
		}
		t := s.CreatedAt
		if firstSeen == nil || t.Before(*firstSeen) {
			cc := t
			firstSeen = &cc
		}
		if lastSeen == nil || t.After(*lastSeen) {
			cc := t
			lastSeen = &cc
		}
	}
	derived := maxFindingSeverity(effectiveSeverities)
	effectiveSeverity := derived
	confirmedStale := false
	if severityMode == SeverityModeCombinedConfirmed {
		var confirmed string
		if err := tx.QueryRow(`SELECT COALESCE(severity_confirmed_value,'') FROM finding_cases WHERE id=$1`, caseID).Scan(&confirmed); err != nil {
			return err
		}
		effectiveSeverity = confirmed
		if severityRank(derived) > severityRank(confirmed) {
			effectiveSeverity = derived
			confirmedStale = true
		}
	}

	retestSummary := map[string]int{}
	if memberCount > 0 {
		rows, err := tx.Query(`SELECT COALESCE(r.status,''), COALESCE(r.verdict,'')
FROM finding_retests r JOIN finding_case_members m ON m.finding_id = r.finding_id
WHERE m.case_id=$1`, caseID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var st, verdict string
			if err := rows.Scan(&st, &verdict); err != nil {
				rows.Close()
				return err
			}
			retestSummary[st]++
			if verdict != "" {
				retestSummary["verdict_"+verdict]++
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}

	digest := computeCaseDigest(states, rels, groupKind, severityMode, severityRationale)
	dirty := reportSourceDigest == "" || reportSourceDigest != digest
	taskCount := 0
	tasks := map[int64]bool{}
	for _, s := range states {
		if s.TaskID > 0 {
			tasks[s.TaskID] = true
		}
	}
	taskCount = len(tasks)
	var assetCount int
	var companyID sql.NullInt64
	if memberCount > 0 {
		if err := tx.QueryRow(`SELECT COUNT(DISTINCT fr.asset_ref_id)
FROM finding_asset_refs fr JOIN finding_case_members m ON m.finding_id = fr.finding_id
WHERE m.case_id=$1`, caseID).Scan(&assetCount); err != nil {
			return err
		}
		var companyCount int
		if err := tx.QueryRow(`SELECT COUNT(DISTINCT s.company_id), COALESCE(MIN(s.company_id), 0)
FROM finding_asset_refs fr
JOIN asset_refs ar ON ar.id = fr.asset_ref_id
JOIN asset_owner_scopes s ON s.id = ar.owner_scope_id
JOIN finding_case_members m ON m.finding_id = fr.finding_id
WHERE m.case_id=$1 AND s.kind='company' AND s.company_id IS NOT NULL`, caseID).Scan(&companyCount, &companyID); err != nil {
			return err
		}
		if companyCount != 1 {
			companyID = sql.NullInt64{}
		}
	}
	statusSummary := map[string]any{
		"total":     memberCount,
		"effective": effectiveCount,
		"by_status": byStatus,
		"status":    aggregateCaseStatus(states),
	}
	verificationSummary := map[string]any{"by_status": byVerification}
	newStatus := jsonString(statusSummary)
	newVerif := jsonString(verificationSummary)
	newRetest := jsonString(retestSummary)
	if memberCount == oldMembers && effectiveCount == oldEffective && effectiveSeverity == oldSeverity &&
		confirmedStale == oldStale &&
		assetCount == oldAsset && taskCount == oldTask && companyID == oldCompany &&
		newStatus == oldStatus && newVerif == oldVerif && newRetest == oldRetest && !dirty {
		return nil
	}
	_, err = tx.Exec(`UPDATE finding_cases SET
member_count=$2, effective_member_count=$3, severity=$4,
first_seen_at=$5, last_seen_at=$6,
status_summary=$7::jsonb, verification_summary=$8::jsonb, retest_summary=$9::jsonb,
report_dirty=$10, severity_confirmed_stale=$11, asset_count=$12, task_count=$13, company_id=$14,
report_status = CASE WHEN $10 AND report_mode='auto' AND report_status <> 'generating' THEN 'queued' ELSE report_status END,
version=version+1, recomputed_at=now(), updated_at=now()
WHERE id=$1`, caseID, memberCount, effectiveCount, effectiveSeverity, firstSeen, lastSeen,
		newStatus, newVerif, newRetest, dirty, confirmedStale, assetCount, taskCount, companyID)
	return err
}

// ---------------------------------------------------------------------------
// Closure snapshot
// ---------------------------------------------------------------------------

// writeFindingCaseClosureTx snapshots the CURRENT full graph (members and
// relations, still including any member about to be removed) before the caller
// deletes anything. Idempotent per case.
func writeFindingCaseClosureTx(tx *sql.Tx, caseID int64, reason, actor string, removedFindingID, mergedInto, splitFrom *int64) error {
	var title, summary, groupKind, severityMode, severity string
	var reportVersion int64
	err := tx.QueryRow(`SELECT COALESCE(title,''), COALESCE(summary,''), COALESCE(group_kind,'legacy'),
       COALESCE(severity_mode,'derived_max'), COALESCE(severity,''), COALESCE(report_version,0)
FROM finding_cases WHERE id=$1`, caseID).Scan(&title, &summary, &groupKind, &severityMode, &severity, &reportVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	members, err := caseMembersTx(tx, caseID)
	if err != nil {
		return err
	}
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO finding_case_closures
(case_id, reason, actor, removed_finding_id, merged_into_case_id, split_from_case_id, members, relations, group_kind, severity_mode, severity, report_version)
VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9,$10,$11,$12)
ON CONFLICT (case_id) DO NOTHING`, caseID, reason, actor, removedFindingID, mergedInto, splitFrom,
		jsonString(members), jsonString(rels), groupKind, severityMode, severity, reportVersion)
	return err
}

// ---------------------------------------------------------------------------
// Global loaders
// ---------------------------------------------------------------------------

func (d *DB) GetFindingCaseByID(caseID int64) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, ErrFindingCaseNotFound
	}
	c := &FindingCase{}
	var primary, splitFrom, restoredFrom sql.NullInt64
	var firstSeen, lastSeen sql.NullTime
	var confirmedAt, generatedAt sql.NullTime
	var companyID sql.NullInt64
	err := d.QueryRow(`SELECT id, COALESCE(task_id,0), title, summary, severity, report, report_version, state,
       created_by, created_at, updated_at,
       COALESCE(root_cause,''), primary_finding_id, COALESCE(group_kind,'legacy'), COALESCE(relation_summary,''),
       COALESCE(severity_mode,'derived_max'), COALESCE(severity_confirmed_value,''), severity_confirmed_stale,
       COALESCE(severity_rationale,''), COALESCE(severity_confirmed_by,''), severity_confirmed_at,
       COALESCE(report_mode,'auto'), report_dirty, COALESCE(report_status,'none'), COALESCE(report_source_digest,''),
       report_generated_at, COALESCE(report_generated_by,''), COALESCE(report_last_error,''),
       COALESCE(version,1), COALESCE(member_count,0), COALESCE(effective_member_count,0),
       COALESCE(asset_count,0), COALESCE(task_count,0), company_id,
       first_seen_at, last_seen_at, split_from_case_id, restored_from_case_id
FROM finding_cases WHERE id=$1`, caseID).Scan(&c.ID, &c.TaskID, &c.Title, &c.Summary, &c.Severity, &c.Report, &c.ReportVersion, &c.State,
		&c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
		&c.RootCause, &primary, &c.GroupKind, &c.RelationSummary,
		&c.SeverityMode, &c.SeverityConfirmedValue, &c.SeverityConfirmedStale,
		&c.SeverityRationale, &c.SeverityConfirmedBy, &confirmedAt,
		&c.ReportMode, &c.ReportDirty, &c.ReportStatus, &c.ReportSourceDigest,
		&generatedAt, &c.ReportGeneratedBy, &c.ReportLastError,
		&c.Version, &c.MemberCount, &c.EffectiveMemberCount,
		&c.AssetCount, &c.TaskCount, &companyID,
		&firstSeen, &lastSeen, &splitFrom, &restoredFrom)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrFindingCaseNotFound
	}
	if err != nil {
		return nil, err
	}
	if primary.Valid {
		v := primary.Int64
		c.PrimaryFindingID = &v
	}
	if splitFrom.Valid {
		v := splitFrom.Int64
		c.SplitFromCaseID = &v
	}
	if restoredFrom.Valid {
		v := restoredFrom.Int64
		c.RestoredFromCaseID = &v
	}
	if firstSeen.Valid {
		v := firstSeen.Time
		c.FirstSeenAt = &v
	}
	if lastSeen.Valid {
		v := lastSeen.Time
		c.LastSeenAt = &v
	}
	if confirmedAt.Valid {
		v := confirmedAt.Time
		c.SeverityConfirmedAt = &v
	}
	if generatedAt.Valid {
		v := generatedAt.Time
		c.ReportGeneratedAt = &v
	}
	if companyID.Valid {
		v := companyID.Int64
		c.CompanyID = &v
	}
	members, err := d.Query(`SELECT m.finding_id, COALESCE(f.vulnclass,''), COALESCE(f.name,''), COALESCE(f.severity,''),
       COALESCE(f.summary,''), COALESCE(f.status,'pending'), COALESCE(f.verification_status,''), m.added_by, m.added_at
FROM finding_case_members m JOIN findings f ON f.id = m.finding_id
WHERE m.case_id=$1 ORDER BY m.finding_id`, caseID)
	if err != nil {
		return nil, err
	}
	for members.Next() {
		var m FindingCaseMember
		if err := members.Scan(&m.FindingID, &m.VulnClass, &m.Name, &m.Severity, &m.Summary, &m.Status, &m.VerificationStatus, &m.AddedBy, &m.AddedAt); err != nil {
			members.Close()
			return nil, err
		}
		c.Members = append(c.Members, m)
	}
	if err := members.Err(); err != nil {
		members.Close()
		return nil, err
	}
	members.Close()
	if rels, err := loadCaseRelationsTx(d, caseID); err == nil {
		c.Relations = rels
	}
	if c.State == FindingCaseDissolved {
		cl := &FindingCaseClosure{}
		var removed, merged, split sql.NullInt64
		var membersText, relationsText string
		err := d.QueryRow(`SELECT case_id, reason, actor, closed_at, removed_finding_id, merged_into_case_id, split_from_case_id,
       members::text, relations::text, group_kind, severity_mode, severity, report_version
FROM finding_case_closures WHERE case_id=$1`, caseID).Scan(&cl.CaseID, &cl.Reason, &cl.Actor, &cl.ClosedAt, &removed, &merged, &split,
			&membersText, &relationsText, &cl.GroupKind, &cl.SeverityMode, &cl.Severity, &cl.ReportVersion)
		if err == nil {
			cl.Members = json.RawMessage(membersText)
			cl.Relations = json.RawMessage(relationsText)
			if removed.Valid {
				v := removed.Int64
				cl.RemovedFindingID = &v
			}
			if merged.Valid {
				v := merged.Int64
				cl.MergedIntoCaseID = &v
			}
			if split.Valid {
				v := split.Int64
				cl.SplitFromCaseID = &v
			}
			c.Closure = cl
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	events, err := d.Query(`SELECT id, case_id, event_type, actor, detail, created_at
FROM finding_case_events WHERE case_id=$1 ORDER BY id DESC LIMIT 50`, caseID)
	if err != nil {
		return nil, err
	}
	for events.Next() {
		var ev FindingCaseEvent
		var raw []byte
		if err := events.Scan(&ev.ID, &ev.CaseID, &ev.EventType, &ev.Actor, &raw, &ev.CreatedAt); err != nil {
			events.Close()
			return nil, err
		}
		_ = json.Unmarshal(raw, &ev.Detail)
		c.Events = append(c.Events, ev)
	}
	if err := events.Err(); err != nil {
		events.Close()
		return nil, err
	}
	events.Close()
	reviews, err := d.Query(`SELECT id, case_id, COALESCE(finding_id,0), decision, reason, root_cause_evidence, reviewer, created_at
FROM finding_case_reviews WHERE case_id=$1 ORDER BY id DESC LIMIT 50`, caseID)
	if err != nil {
		return nil, err
	}
	for reviews.Next() {
		var r FindingCaseReview
		if err := reviews.Scan(&r.ID, &r.CaseID, &r.FindingID, &r.Decision, &r.Reason, &r.RootCauseEvidence, &r.Reviewer, &r.CreatedAt); err != nil {
			reviews.Close()
			return nil, err
		}
		c.Reviews = append(c.Reviews, r)
	}
	if err := reviews.Err(); err != nil {
		reviews.Close()
		return nil, err
	}
	reviews.Close()
	return c, nil
}

// ListGlobalFindingCasesForTask returns cases whose origin task is taskID or
// that currently contain a member finding from that task.
func (d *DB) ListGlobalFindingCasesForTask(taskID int64, limit int) ([]*FindingCase, error) {
	if taskID <= 0 {
		return nil, fmt.Errorf("%w: task id is required", ErrFindingCaseInvalid)
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.Query(`SELECT c.id FROM finding_cases c
WHERE c.task_id=$1 OR EXISTS (
    SELECT 1 FROM finding_case_members m JOIN findings f ON f.id = m.finding_id
    WHERE m.case_id = c.id AND f.task_id = $1)
ORDER BY c.id DESC LIMIT $2`, taskID, limit)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]*FindingCase, 0, len(ids))
	for _, id := range ids {
		c, err := d.GetFindingCaseByID(id)
		if err != nil {
			if errors.Is(err, ErrFindingCaseNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Events (origin task may be NULL for global operations)
// ---------------------------------------------------------------------------

func insertGlobalFindingCaseEventTx(tx *sql.Tx, caseID int64, originTask sql.NullInt64, eventType, actor string, detail map[string]any) error {
	raw := []byte("{}")
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	_, err := tx.Exec(`INSERT INTO finding_case_events(case_id, task_id, event_type, actor, detail) VALUES ($1,$2,$3,$4,$5)`,
		caseID, originTask, eventType, actor, string(raw))
	return err
}

func caseOriginTaskTx(tx *sql.Tx, caseID int64) (sql.NullInt64, error) {
	var t sql.NullInt64
	err := tx.QueryRow(`SELECT task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&t)
	return t, err
}

// ---------------------------------------------------------------------------
// Create / merge / transform operations
// ---------------------------------------------------------------------------

type caseFindingBasic struct {
	ID       int64
	TaskID   int64
	Severity string
	Status   string
	Name     string
	Vuln     string
	Summary  string
}

func loadCaseFindingBasicsTx(tx *sql.Tx, ids []int64) (map[int64]caseFindingBasic, error) {
	out := map[int64]caseFindingBasic{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(`SELECT id, COALESCE(task_id,0), COALESCE(severity,''), COALESCE(status,'pending'),
       COALESCE(name,''), COALESCE(vulnclass,''), COALESCE(summary,'')
FROM findings WHERE id = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f caseFindingBasic
		if err := rows.Scan(&f.ID, &f.TaskID, &f.Severity, &f.Status, &f.Name, &f.Vuln, &f.Summary); err != nil {
			return nil, err
		}
		out[f.ID] = f
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var missing []string
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			missing = append(missing, fmt.Sprint(id))
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: finding ids %s not found", ErrFindingNotFound, strings.Join(missing, ", "))
	}
	return out, nil
}

func sharedOriginTask(basics map[int64]caseFindingBasic, ids []int64) sql.NullInt64 {
	var task int64
	for i, id := range ids {
		t := basics[id].TaskID
		if t <= 0 {
			return sql.NullInt64{}
		}
		if i == 0 {
			task = t
		} else if task != t {
			return sql.NullInt64{}
		}
	}
	if task <= 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: task, Valid: true}
}

// CreateGlobalFindingCase creates a relation-driven issue from >= 2 findings.
// The relation graph must connect every member.
func (d *DB) CreateGlobalFindingCase(actor, title, summary string, findingIDs []int64, relations []FindingCaseRelationInput) (*FindingCase, error) {
	return d.createGlobalFindingCaseInternal(actor, title, summary, findingIDs, relations, false, 0)
}

func (d *DB) createGlobalFindingCaseInternal(actor, title, summary string, findingIDs []int64, relations []FindingCaseRelationInput, allowLegacy bool, legacyTaskID int64) (*FindingCase, error) {
	ids, err := distinctPositiveIDs(findingIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) < 2 {
		return nil, fmt.Errorf("%w: a finding case needs at least two distinct findings", ErrFindingCaseInvalid)
	}
	if len(ids) > FindingCaseMaxMemberBatch {
		return nil, fmt.Errorf("%w: at most %d findings may be handled in one request", ErrFindingCaseInvalid, FindingCaseMaxMemberBatch)
	}
	actor = strings.TrimSpace(actor)
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	keys, err := loadIdentityLockKeysTx(tx, ids)
	if err != nil {
		return nil, err
	}
	if err := lockFindingIdentityKeysTx(tx, keys); err != nil {
		return nil, err
	}
	basics, err := loadCaseFindingBasicsTx(tx, ids)
	if err != nil {
		return nil, err
	}
	origin := sharedOriginTask(basics, ids)
	if legacyTaskID > 0 {
		if _, err := loadCaseFindingRowsTx(tx, legacyTaskID, ids); err != nil {
			return nil, err
		}
		origin = sql.NullInt64{Int64: legacyTaskID, Valid: true}
	}
	if err := checkGlobalCaseBlocksTx(tx, ids); err != nil {
		return nil, err
	}
	if err := validateCaseCompanyConsistencyTx(tx, ids); err != nil {
		return nil, err
	}
	memberCases, err := memberCaseIDsTx(tx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if cid, exists := memberCases[id]; exists {
			return nil, fmt.Errorf("%w: finding %d is already a member of case %d; merge into that case instead", ErrFindingCaseConflict, id, cid)
		}
	}
	memberSet := map[int64]bool{}
	for _, id := range ids {
		memberSet[id] = true
	}
	normalized := make([]FindingCaseRelationInput, 0, len(relations))
	for _, in := range relations {
		n, err := normalizeRelationInputWithLegacy(in, memberSet, allowLegacy)
		if err != nil {
			return nil, err
		}
		if n.RelationKind == CaseRelationFingerprintDuplicate && !allowLegacy {
			return nil, fmt.Errorf("%w: fingerprint_duplicate edges are derived automatically", ErrFindingCaseInvalid)
		}
		normalized = append(normalized, n)
	}
	if len(normalized) == 0 {
		return nil, fmt.Errorf("%w: at least one relation is required to group findings", ErrFindingCaseInvalid)
	}
	comps := connectedComponents(ids, inputRelationEdges(normalized))
	if len(comps) != 1 {
		return nil, fmt.Errorf("%w: selected relations do not connect all members into one issue", ErrFindingCaseInvalid)
	}
	title = normalizeCaseText(title, findingCaseMaxTitle)
	summary = normalizeCaseText(summary, findingCaseMaxText)
	if title == "" {
		first := basics[ids[0]]
		title = normalizeCaseText(strings.TrimSpace(first.Name+" "+first.Vuln), findingCaseMaxTitle)
		if title == "" {
			title = "Finding case"
		}
	}
	if summary == "" {
		summary = normalizeCaseText(basics[ids[0]].Summary, findingCaseMaxText)
	}
	primary := ids[0]
	var caseID int64
	err = tx.QueryRow(`INSERT INTO finding_cases(task_id, title, summary, severity, created_by, group_kind, primary_finding_id,
       report_mode, report_status, report_version, report_dirty)
VALUES ($1,$2,$3,'',$4,$5,$6,$7,$8,0,true) RETURNING id`,
		origin, title, summary, actor, CaseGroupMixed, primary, ReportModeAuto, ReportStatusNone).Scan(&caseID)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		matchKind := "manual"
		for _, r := range normalized {
			if r.FindingA == id || r.FindingB == id {
				matchKind = r.RelationKind
				break
			}
		}
		role := "member"
		if id == primary {
			role = "primary"
		}
		if _, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind)
VALUES ($1,$2,$3,$4,$5)`, caseID, id, actor, role, matchKind); err != nil {
			return nil, err
		}
	}
	for _, in := range normalized {
		source := CaseSourceManual
		if in.RelationKind == CaseRelationFingerprintDuplicate {
			source = CaseSourceAutoFingerprint
		}
		if in.RelationKind == CaseRelationLegacyManual {
			source = CaseSourceLegacy
		}
		if _, err := insertCaseRelationTx(tx, caseID, in, source, actor); err != nil {
			return nil, err
		}
	}
	// Derive group_kind from persisted relations and recompute caches.
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET group_kind=$2 WHERE id=$1`, caseID, deriveGroupKind(rels)); err != nil {
		return nil, err
	}
	if _, err := syncFingerprintProjectionTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "created", actor, map[string]any{"finding_ids": ids}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// MergeIntoGlobalFindingCase adds findings (with relations tying them to the
// existing member graph) to an active case.
func (d *DB) MergeIntoGlobalFindingCase(caseID int64, findingIDs []int64, relations []FindingCaseRelationInput, actor string) (*FindingCase, error) {
	return d.mergeIntoGlobalFindingCaseInternal(caseID, findingIDs, relations, actor, false)
}

func (d *DB) mergeIntoGlobalFindingCaseInternal(caseID int64, findingIDs []int64, relations []FindingCaseRelationInput, actor string, allowLegacy bool) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, fmt.Errorf("%w: case id is required", ErrFindingCaseInvalid)
	}
	candidates, err := distinctPositiveIDs(findingIDs)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("%w: at least one finding id is required", ErrFindingCaseInvalid)
	}
	if len(candidates) > FindingCaseMaxMemberBatch {
		return nil, fmt.Errorf("%w: at most %d findings may be handled in one request", ErrFindingCaseInvalid, FindingCaseMaxMemberBatch)
	}
	actor = strings.TrimSpace(actor)
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	keys, err := loadIdentityLockKeysTx(tx, candidates)
	if err != nil {
		return nil, err
	}
	if err := lockFindingIdentityKeysTx(tx, keys); err != nil {
		return nil, err
	}
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state string
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state != FindingCaseActive {
		return nil, fmt.Errorf("%w: case %d is %s; create a new case instead of merging into a dissolved case", ErrFindingCaseConflict, caseID, state)
	}
	existing, err := caseMembersTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	existingSet := map[int64]bool{}
	for _, id := range existing {
		existingSet[id] = true
	}
	memberCases, err := memberCaseIDsTx(tx, candidates)
	if err != nil {
		return nil, err
	}
	var added []int64
	for _, id := range candidates {
		if cid, exists := memberCases[id]; exists {
			if cid == caseID {
				continue
			}
			return nil, fmt.Errorf("%w: finding %d already belongs to case %d; one finding can belong to only one case", ErrFindingCaseConflict, id, cid)
		}
		added = append(added, id)
	}
	if len(added) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return d.GetFindingCaseByID(caseID)
	}
	all := append(append([]int64{}, existing...), added...)
	all, _ = distinctPositiveIDs(all)
	if _, err := loadCaseFindingBasicsTx(tx, added); err != nil {
		return nil, err
	}
	if err := checkGlobalCaseBlocksTx(tx, all); err != nil {
		return nil, err
	}
	if err := validateCaseCompanyConsistencyTx(tx, all); err != nil {
		return nil, err
	}
	memberSet := map[int64]bool{}
	for _, id := range all {
		memberSet[id] = true
	}
	normalized := make([]FindingCaseRelationInput, 0, len(relations))
	for _, in := range relations {
		n, err := normalizeRelationInputWithLegacy(in, memberSet, allowLegacy)
		if err != nil {
			return nil, err
		}
		if n.RelationKind == CaseRelationFingerprintDuplicate && !allowLegacy {
			return nil, fmt.Errorf("%w: fingerprint_duplicate edges are derived automatically", ErrFindingCaseInvalid)
		}
		normalized = append(normalized, n)
	}
	existingRels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	edges := relationEdges(existingRels)
	edges = append(edges, inputRelationEdges(normalized)...)
	if len(connectedComponents(all, edges)) != 1 {
		return nil, fmt.Errorf("%w: added findings must be connected to the existing members by at least one relation", ErrFindingCaseInvalid)
	}
	for _, id := range added {
		matchKind := "manual"
		for _, r := range normalized {
			if r.FindingA == id || r.FindingB == id {
				matchKind = r.RelationKind
				break
			}
		}
		if _, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind)
VALUES ($1,$2,$3,'member',$4)`, caseID, id, actor, matchKind); err != nil {
			return nil, err
		}
	}
	for _, in := range normalized {
		source := CaseSourceManual
		if in.RelationKind == CaseRelationFingerprintDuplicate {
			source = CaseSourceAutoFingerprint
		}
		if in.RelationKind == CaseRelationLegacyManual {
			source = CaseSourceLegacy
		}
		if _, err := insertCaseRelationTx(tx, caseID, in, source, actor); err != nil {
			return nil, err
		}
	}
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET group_kind=$2 WHERE id=$1`, caseID, deriveGroupKind(rels)); err != nil {
		return nil, err
	}
	if _, err := syncFingerprintProjectionTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "merged", actor, map[string]any{"added_finding_ids": added}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// AddFindingCaseRelation adds one relation edge between two current members.
func (d *DB) AddFindingCaseRelation(caseID int64, in FindingCaseRelationInput, actor string) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, fmt.Errorf("%w: case id is required", ErrFindingCaseInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state string
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state != FindingCaseActive {
		return nil, fmt.Errorf("%w: case %d is %s", ErrFindingCaseConflict, caseID, state)
	}
	members, err := caseMembersTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	memberSet := map[int64]bool{}
	for _, id := range members {
		memberSet[id] = true
	}
	n, err := normalizeRelationInput(in, memberSet)
	if err != nil {
		return nil, err
	}
	if in.RelationKind == CaseRelationFingerprintDuplicate || n.RelationKind == CaseRelationFingerprintDuplicate {
		return nil, fmt.Errorf("%w: fingerprint_duplicate edges are derived automatically", ErrFindingCaseInvalid)
	}
	id, err := insertCaseRelationTx(tx, caseID, n, CaseSourceManual, actor)
	if err != nil {
		return nil, err
	}
	if id == 0 {
		// Already present: idempotent.
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return d.GetFindingCaseByID(caseID)
	}
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET group_kind=$2 WHERE id=$1`, caseID, deriveGroupKind(rels)); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "relation_added", actor, map[string]any{
		"finding_a": n.FindingA, "finding_b": n.FindingB, "relation_kind": n.RelationKind,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// RemoveFindingCaseRelation deletes a relation edge, refusing to break the
// connectivity of an active case.
func (d *DB) RemoveFindingCaseRelation(caseID, relationID int64, actor string) (*FindingCase, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state, kind string
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state != FindingCaseActive {
		return nil, fmt.Errorf("%w: case %d is %s", ErrFindingCaseConflict, caseID, state)
	}
	if err := tx.QueryRow(`SELECT relation_kind FROM finding_case_relations WHERE id=$1 AND case_id=$2`, relationID, caseID).Scan(&kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: relation %d not found", ErrFindingCaseNotFound, relationID)
		}
		return nil, err
	}
	if kind == CaseRelationFingerprintDuplicate {
		return nil, fmt.Errorf("%w: fingerprint_duplicate edges are derived automatically", ErrFindingCaseInvalid)
	}
	if _, err := tx.Exec(`DELETE FROM finding_case_relations WHERE id=$1 AND case_id=$2`, relationID, caseID); err != nil {
		return nil, err
	}
	members, err := caseMembersTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	if len(members) >= 2 && len(connectedComponents(members, relationEdges(rels))) != 1 {
		return nil, fmt.Errorf("%w: removing relation %d would disconnect the issue; split it instead", ErrFindingCaseConflict, relationID)
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET group_kind=$2 WHERE id=$1`, caseID, deriveGroupKind(rels)); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "relation_removed", actor, map[string]any{"relation_id": relationID}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// DissolveFindingCase snapshots the closure and releases all members.
func (d *DB) DissolveFindingCase(caseID int64, actor, reason string) (*FindingCase, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state string
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state == FindingCaseDissolved {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return d.GetFindingCaseByID(caseID)
	}
	if err := writeFindingCaseClosureTx(tx, caseID, "dissolved", actor, nil, nil, nil); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1`, caseID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM finding_case_relations WHERE case_id=$1`, caseID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET state=$2, primary_finding_id=NULL, updated_at=now() WHERE id=$1`, caseID, FindingCaseDissolved); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "dissolved", actor, map[string]any{"reason": reason}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// DetachFindingFromCaseGlobal removes one member, writes permanent global
// blockers against the remaining members, handles the duplicate identity layer
// and either dissolves, auto-splits or recomputes the case.
func (d *DB) DetachFindingFromCaseGlobal(caseID, findingID int64, reason, actor string) (*FindingCase, error) {
	if caseID <= 0 || findingID <= 0 {
		return nil, fmt.Errorf("%w: case and finding ids are required", ErrFindingCaseInvalid)
	}
	reason = normalizeCaseText(reason, findingCaseMaxNote)
	if reason == "" {
		return nil, fmt.Errorf("%w: reason is required to detach a finding from a case", ErrFindingCaseInvalid)
	}
	actor = strings.TrimSpace(actor)
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	// Identity locks first (sorted), then the issue lock.
	if keys, err := loadIdentityLockKeysTx(tx, []int64{findingID}); err == nil {
		if err := lockFindingIdentityKeysTx(tx, keys); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state string
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state != FindingCaseActive {
		return nil, fmt.Errorf("%w: case %d is %s", ErrFindingCaseConflict, caseID, state)
	}
	members, err := caseMembersTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(members, findingID) {
		return nil, fmt.Errorf("%w: finding %d is not a member of case %d", ErrFindingCaseConflict, findingID, caseID)
	}
	var remaining []int64
	for _, id := range members {
		if id != findingID {
			remaining = append(remaining, id)
		}
	}
	for _, other := range remaining {
		if err := insertGlobalBlockTx(tx, findingID, other, reason, actor); err != nil {
			return nil, err
		}
		if origin.Valid && origin.Int64 > 0 {
			a, b := normalizePair(findingID, other)
			if _, err := tx.Exec(`INSERT INTO finding_case_blocks(task_id, finding_a, finding_b, reason, created_by)
VALUES ($1,$2,$3,$4,$5) ON CONFLICT (task_id, finding_a, finding_b) DO NOTHING`, origin.Int64, a, b, reason, actor); err != nil {
				return nil, err
			}
		}
	}
	// Identity layer handling (§5.4).
	detachedID, err := loadIdentityRowTx(tx, findingID)
	if err != nil {
		return nil, err
	}
	if detachedID.DuplicateOf.Valid {
		if _, err := tx.Exec(`UPDATE findings SET dedup_bypass=TRUE, duplicate_of=NULL WHERE id=$1`, findingID); err != nil {
			return nil, err
		}
	} else if detachedID.DedupKey != "" {
		var promoted int64
		for _, other := range remaining {
			root, err := canonicalRootTx(tx, other)
			if err != nil {
				return nil, err
			}
			if root != findingID {
				continue
			}
			var status string
			if err := tx.QueryRow(`SELECT COALESCE(status,'pending') FROM findings WHERE id=$1`, other).Scan(&status); err != nil {
				return nil, err
			}
			if dismissesFindingDedup(status) {
				continue
			}
			if promoted == 0 {
				promoted = other
			} else {
				var cProm, cOther time.Time
				_ = tx.QueryRow(`SELECT created_at FROM findings WHERE id=$1`, promoted).Scan(&cProm)
				_ = tx.QueryRow(`SELECT created_at FROM findings WHERE id=$1`, other).Scan(&cOther)
				if cOther.Before(cProm) {
					promoted = other
				}
			}
		}
		if promoted > 0 {
			if _, err := tx.Exec(`UPDATE findings SET dedup_key='' WHERE id=$1 AND dedup_key=$2`, findingID, detachedID.DedupKey); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`UPDATE findings SET duplicate_of=NULL, dedup_key=$2 WHERE id=$1`, promoted, detachedID.DedupKey); err != nil {
				return nil, err
			}
			if err := reparentFindingDescendants(tx, findingID, promoted); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`UPDATE findings SET dedup_key='' WHERE id=$1 AND dedup_key=$2`, findingID, detachedID.DedupKey); err != nil {
				return nil, err
			}
		}
	}
	// Compute the remaining graph's components BEFORE deleting the member so a
	// dissolving detach can snapshot the full graph (removed member included)
	// into the closure.
	relsBefore, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	var remainingEdges [][2]int64
	for _, r := range relsBefore {
		if r.FindingA == findingID || r.FindingB == findingID {
			continue
		}
		remainingEdges = append(remainingEdges, [2]int64{r.FindingA, r.FindingB})
	}
	comps := connectedComponents(remaining, remainingEdges)
	maxComp := 0
	for _, comp := range comps {
		if len(comp) > maxComp {
			maxComp = len(comp)
		}
	}
	// Snapshot closure BEFORE deleting the detached member when this dissolves.
	if len(remaining) < 2 || maxComp < 2 {
		removed := findingID
		if err := writeFindingCaseClosureTx(tx, caseID, "dissolved", actor, &removed, nil, nil); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1`, caseID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM finding_case_relations WHERE case_id=$1`, caseID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE finding_cases SET state=$2, primary_finding_id=NULL, updated_at=now() WHERE id=$1`, caseID, FindingCaseDissolved); err != nil {
			return nil, err
		}
		if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "detached", actor, map[string]any{
			"finding_id": findingID, "reason": reason, "blocked_with": remaining,
		}); err != nil {
			return nil, err
		}
		if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "dissolved", actor, map[string]any{
			"reason": "no connected component with at least two members remains", "released_finding_ids": remaining,
		}); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return d.GetFindingCaseByID(caseID)
	}
	if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1 AND finding_id=$2`, caseID, findingID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "detached", actor, map[string]any{
		"finding_id": findingID, "reason": reason, "blocked_with": remaining,
	}); err != nil {
		return nil, err
	}
	// Detect whether the remaining graph is still connected.
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	remainingComps := connectedComponents(remaining, relationEdges(rels))
	if len(remainingComps) > 1 {
		if err := d.autoSplitComponentsTx(tx, caseID, origin, actor, remainingComps, rels); err != nil {
			return nil, err
		}
	} else {
		// Promote a new primary if the detached member was the primary.
		if _, err := tx.Exec(`UPDATE finding_cases SET primary_finding_id=$2 WHERE id=$1 AND primary_finding_id=$3`, caseID, remaining[0], findingID); err != nil {
			return nil, err
		}
		if _, err := syncFingerprintProjectionTx(tx, caseID); err != nil {
			return nil, err
		}
		if err := recomputeFindingCaseTx(tx, caseID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

type identityRow struct {
	ID          int64
	Fingerprint string
	DedupKey    string
	DuplicateOf sql.NullInt64
	Bypass      bool
}

func loadIdentityRowTx(tx *sql.Tx, id int64) (identityRow, error) {
	var r identityRow
	err := tx.QueryRow(`SELECT id, COALESCE(fingerprint,''), COALESCE(dedup_key,''), duplicate_of, dedup_bypass FROM findings WHERE id=$1`, id).
		Scan(&r.ID, &r.Fingerprint, &r.DedupKey, &r.DuplicateOf, &r.Bypass)
	return r, err
}

// autoSplitComponentsTx keeps the largest component in caseID and moves every
// other component (>=2 members) into a fresh case carrying split_from_case_id.
// Single-member components are released with an event (no single-member case).
func (d *DB) autoSplitComponentsTx(tx *sql.Tx, caseID int64, origin sql.NullInt64, actor string, comps [][]int64, rels []FindingCaseRelation) error {
	// Choose the component to keep: largest; tie breaker: contains current primary, then smallest min id.
	var primary sql.NullInt64
	_ = tx.QueryRow(`SELECT primary_finding_id FROM finding_cases WHERE id=$1`, caseID).Scan(&primary)
	keepIdx := 0
	for i, comp := range comps {
		if len(comp) > len(comps[keepIdx]) {
			keepIdx = i
		} else if len(comp) == len(comps[keepIdx]) && primary.Valid && slices.Contains(comp, primary.Int64) && !slices.Contains(comps[keepIdx], primary.Int64) {
			keepIdx = i
		}
	}
	if len(comps[keepIdx]) < 2 {
		// No component can remain an active issue (every component has a single
		// member): release all members and dissolve the case instead of leaving
		// a one-member active case behind.
		if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1`, caseID); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM finding_case_relations WHERE case_id=$1`, caseID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE finding_cases SET state=$2, primary_finding_id=NULL, updated_at=now() WHERE id=$1`, caseID, FindingCaseDissolved); err != nil {
			return err
		}
		return insertGlobalFindingCaseEventTx(tx, caseID, origin, "dissolved", actor, map[string]any{
			"reason": "no connected component with at least two members remains",
		})
	}
	keepSet := map[int64]bool{}
	for _, id := range comps[keepIdx] {
		keepSet[id] = true
	}
	// Release members outside the kept component (deleting cascades relations).
	var released []int64
	for i, comp := range comps {
		if i == keepIdx {
			continue
		}
		for _, id := range comp {
			released = append(released, id)
		}
	}
	if len(released) > 0 {
		if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1 AND finding_id = ANY($2::bigint[])`, caseID, released); err != nil {
			return err
		}
	}
	// Recreate the kept component's internal relations that might have been cascaded.
	for _, r := range rels {
		if keepSet[r.FindingA] && keepSet[r.FindingB] {
			input := FindingCaseRelationInput{FindingA: r.FindingA, FindingB: r.FindingB, RelationKind: r.RelationKind,
				Direction: r.Direction, Rationale: r.Rationale, Confidence: r.Confidence}
			if _, err := insertCaseRelationTx(tx, caseID, input, r.Source, r.CreatedBy); err != nil {
				return err
			}
		}
	}
	if _, err := syncFingerprintProjectionTx(tx, caseID); err != nil {
		return err
	}
	if err := recomputeFindingCaseTx(tx, caseID); err != nil {
		return err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "auto_split", actor, map[string]any{
		"kept_finding_ids": comps[keepIdx], "released_finding_ids": released,
	}); err != nil {
		return err
	}
	var newCaseIDs []int64
	for i, comp := range comps {
		if i == keepIdx || len(comp) < 2 {
			continue
		}
		var newID int64
		err := tx.QueryRow(`INSERT INTO finding_cases(task_id, title, summary, severity, created_by, group_kind, primary_finding_id,
       report_mode, report_status, report_version, report_dirty, split_from_case_id)
SELECT $1, title, summary, '', $2, group_kind, $3, $4, $5, 0, true, $6 FROM finding_cases WHERE id=$7 RETURNING id`,
			origin, actor, comp[0], ReportModeAuto, ReportStatusNone, caseID, caseID).Scan(&newID)
		if err != nil {
			return err
		}
		for _, id := range comp {
			role := "member"
			if id == comp[0] {
				role = "primary"
			}
			if _, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind)
VALUES ($1,$2,$3,$4,'manual')`, newID, id, actor, role); err != nil {
				return err
			}
		}
		for _, r := range rels {
			if slices.Contains(comp, r.FindingA) && slices.Contains(comp, r.FindingB) {
				input := FindingCaseRelationInput{FindingA: r.FindingA, FindingB: r.FindingB, RelationKind: r.RelationKind,
					Direction: r.Direction, Rationale: r.Rationale, Confidence: r.Confidence}
				if _, err := insertCaseRelationTx(tx, newID, input, r.Source, r.CreatedBy); err != nil {
					return err
				}
			}
		}
		if _, err := syncFingerprintProjectionTx(tx, newID); err != nil {
			return err
		}
		if err := recomputeFindingCaseTx(tx, newID); err != nil {
			return err
		}
		if err := insertGlobalFindingCaseEventTx(tx, newID, origin, "auto_split_created", actor, map[string]any{
			"from_case_id": caseID, "finding_ids": comp,
		}); err != nil {
			return err
		}
		newCaseIDs = append(newCaseIDs, newID)
	}
	if len(newCaseIDs) > 0 {
		if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "auto_split", actor, map[string]any{"new_case_ids": newCaseIDs}); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Severity confirmation
// ---------------------------------------------------------------------------

// ConfirmFindingCaseSeverity sets combined_confirmed severity. The confirmed
// value must not be lower than the current derived_max, and rationale and
// confirmer are mandatory.
func (d *DB) ConfirmFindingCaseSeverity(caseID int64, severity, rationale, actor string) (*FindingCase, error) {
	severity = strings.ToLower(strings.TrimSpace(severity))
	if !ValidSeverity(severity) {
		return nil, fmt.Errorf("%w: severity must be critical, high, medium or low", ErrFindingCaseInvalid)
	}
	rationale = normalizeCaseText(rationale, findingCaseMaxNote)
	if rationale == "" {
		return nil, fmt.Errorf("%w: severity_rationale is required", ErrFindingCaseInvalid)
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return nil, fmt.Errorf("%w: confirmer is required", ErrFindingCaseInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state, derived string
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, task_id, COALESCE(severity,'') FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &origin, &derived); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state != FindingCaseActive {
		return nil, fmt.Errorf("%w: case %d is %s", ErrFindingCaseConflict, caseID, state)
	}
	states, err := loadCaseMemberStatesTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	var eff []string
	for _, s := range states {
		if !dismissesFindingDedup(strings.ToLower(strings.TrimSpace(s.Status))) {
			eff = append(eff, s.Severity)
		}
	}
	derivedMax := maxFindingSeverity(eff)
	if severityRank(severity) < severityRank(derivedMax) {
		return nil, fmt.Errorf("%w: confirmed severity %s cannot be lower than derived max %s", ErrFindingCaseInvalid, severity, derivedMax)
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET severity_mode=$2, severity_confirmed_value=$3, severity_confirmed_stale=FALSE,
       severity_rationale=$4, severity_confirmed_by=$5, severity_confirmed_at=now(), version=version+1, updated_at=now() WHERE id=$1`,
		caseID, SeverityModeCombinedConfirmed, severity, rationale, actor); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "severity_confirmed", actor, map[string]any{
		"severity": severity, "rationale": rationale,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// ResetFindingCaseSeverity returns the case to derived_max severity.
func (d *DB) ResetFindingCaseSeverity(caseID int64, actor string) (*FindingCase, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET severity_mode=$2, severity_confirmed_value='', severity_confirmed_stale=FALSE,
       severity_rationale='', severity_confirmed_by='', severity_confirmed_at=NULL, version=version+1, updated_at=now()
WHERE id=$1`, caseID, SeverityModeDerivedMax); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "severity_reset", actor, nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}
