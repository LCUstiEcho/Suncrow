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

// ---------------------------------------------------------------------------
// Case -> case merge, split, metadata updates
// ---------------------------------------------------------------------------

// CreateLegacyFindingCase keeps the old task-panel creation flow working: all
// findings must belong to taskID and the missing relation metadata is recorded
// as legacy_manual star edges.
func (d *DB) CreateLegacyFindingCase(taskID int64, title, summary, actor string, findingIDs []int64) (*FindingCase, error) {
	if taskID <= 0 {
		return nil, fmt.Errorf("%w: task id is required", ErrFindingCaseInvalid)
	}
	ids, err := distinctPositiveIDs(findingIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) < 2 {
		return nil, fmt.Errorf("%w: a finding case needs at least two distinct findings", ErrFindingCaseInvalid)
	}
	anchor := ids[0]
	rels := make([]FindingCaseRelationInput, 0, len(ids)-1)
	for _, id := range ids[1:] {
		rels = append(rels, FindingCaseRelationInput{
			FindingA: anchor, FindingB: id, RelationKind: CaseRelationLegacyManual,
			Direction: "none", Rationale: "旧任务面板创建",
		})
	}
	return d.createGlobalFindingCaseInternal(actor, title, summary, ids, rels, true, taskID)
}

// MergeIntoGlobalFindingCaseLegacy keeps the old merge request (finding ids
// only) working by writing legacy_manual edges to the current anchor member.
func (d *DB) MergeIntoGlobalFindingCaseLegacy(caseID int64, findingIDs []int64, actor string) (*FindingCase, error) {
	current, err := d.GetFindingCaseByID(caseID)
	if err != nil {
		return nil, err
	}
	anchor := int64(0)
	if current.PrimaryFindingID != nil {
		anchor = *current.PrimaryFindingID
	}
	if anchor == 0 {
		for _, m := range current.Members {
			if anchor == 0 || m.FindingID < anchor {
				anchor = m.FindingID
			}
		}
	}
	if anchor == 0 {
		return nil, fmt.Errorf("%w: case %d has no members to anchor legacy relations", ErrFindingCaseConflict, caseID)
	}
	ids, err := distinctPositiveIDs(findingIDs)
	if err != nil {
		return nil, err
	}
	rels := make([]FindingCaseRelationInput, 0, len(ids))
	for _, id := range ids {
		rels = append(rels, FindingCaseRelationInput{
			FindingA: anchor, FindingB: id, RelationKind: CaseRelationLegacyManual,
			Direction: "none", Rationale: "旧任务面板合并",
		})
	}
	return d.mergeIntoGlobalFindingCaseInternal(caseID, findingIDs, rels, actor, true)
}

// MergeFindingCases folds sourceCaseID into targetCaseID. Source members and
// internal relations move to the target, the source is closed with a closure
// snapshot (merged_into_case_id = target), and the target is recomputed.
func (d *DB) MergeFindingCases(targetCaseID, sourceCaseID int64, relations []FindingCaseRelationInput, actor string) (*FindingCase, error) {
	if targetCaseID <= 0 || sourceCaseID <= 0 {
		return nil, fmt.Errorf("%w: target and source case ids are required", ErrFindingCaseInvalid)
	}
	if targetCaseID == sourceCaseID {
		return nil, fmt.Errorf("%w: cannot merge a case into itself", ErrFindingCaseInvalid)
	}
	actor = strings.TrimSpace(actor)
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	// Identity locks first (sorted), then issue locks (sorted by id).
	var preMembers []int64
	var preMembersJSON string
	if err := tx.QueryRow(`SELECT COALESCE(array_to_json(array_agg(finding_id ORDER BY finding_id)), '[]'::json)::text FROM finding_case_members WHERE case_id=$1`, sourceCaseID).Scan(&preMembersJSON); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(preMembersJSON), &preMembers); err != nil {
		return nil, err
	}
	keys, err := loadIdentityLockKeysTx(tx, preMembers)
	if err != nil {
		return nil, err
	}
	if err := lockFindingIdentityKeysTx(tx, keys); err != nil {
		return nil, err
	}
	if err := lockFindingIssueTx(tx, targetCaseID, sourceCaseID); err != nil {
		return nil, err
	}
	var targetState, sourceState string
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, task_id FROM finding_cases WHERE id=$1`, targetCaseID).Scan(&targetState, &origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if targetState != FindingCaseActive {
		return nil, fmt.Errorf("%w: target case %d is %s", ErrFindingCaseConflict, targetCaseID, targetState)
	}
	if err := tx.QueryRow(`SELECT state FROM finding_cases WHERE id=$1`, sourceCaseID).Scan(&sourceState); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if sourceState != FindingCaseActive {
		return nil, fmt.Errorf("%w: source case %d is %s", ErrFindingCaseConflict, sourceCaseID, sourceState)
	}
	targetMembers, err := caseMembersTx(tx, targetCaseID)
	if err != nil {
		return nil, err
	}
	sourceMembers, err := caseMembersTx(tx, sourceCaseID)
	if err != nil {
		return nil, err
	}
	if len(sourceMembers) == 0 {
		return nil, fmt.Errorf("%w: source case %d has no members", ErrFindingCaseConflict, sourceCaseID)
	}
	all, _ := distinctPositiveIDs(append(append([]int64{}, targetMembers...), sourceMembers...))
	if err := checkGlobalCaseBlocksTx(tx, all); err != nil {
		return nil, err
	}
	if err := validateCaseCompanyConsistencyTx(tx, all); err != nil {
		return nil, err
	}
	targetSet := map[int64]bool{}
	for _, id := range targetMembers {
		targetSet[id] = true
	}
	sourceSet := map[int64]bool{}
	for _, id := range sourceMembers {
		sourceSet[id] = true
	}
	memberSet := map[int64]bool{}
	for _, id := range all {
		memberSet[id] = true
	}
	normalized := make([]FindingCaseRelationInput, 0, len(relations))
	crossEdge := false
	for _, in := range relations {
		n, err := normalizeRelationInput(in, memberSet)
		if err != nil {
			return nil, err
		}
		if n.RelationKind == CaseRelationFingerprintDuplicate {
			return nil, fmt.Errorf("%w: fingerprint_duplicate edges are derived automatically", ErrFindingCaseInvalid)
		}
		if (targetSet[n.FindingA] && sourceSet[n.FindingB]) || (sourceSet[n.FindingA] && targetSet[n.FindingB]) {
			crossEdge = true
		}
		normalized = append(normalized, n)
	}
	if !crossEdge {
		return nil, fmt.Errorf("%w: merging two issues requires at least one cross-issue relation edge", ErrFindingCaseInvalid)
	}
	sourceRels, err := loadCaseRelationsTx(tx, sourceCaseID)
	if err != nil {
		return nil, err
	}
	// Snapshot the full source graph before anything moves.
	if err := writeFindingCaseClosureTx(tx, sourceCaseID, "merge", actor, nil, &targetCaseID, nil); err != nil {
		return nil, err
	}
	// Move members: the UNIQUE(finding_id) constraint requires deleting the
	// source membership rows before inserting into the target.
	if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1 AND finding_id = ANY($2::bigint[])`, sourceCaseID, sourceMembers); err != nil {
		return nil, err
	}
	for _, id := range sourceMembers {
		role := "member"
		if _, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,$3,$4,'legacy',$5)`, targetCaseID, id, actor, role, "merged from case "+fmt.Sprint(sourceCaseID)); err != nil {
			return nil, err
		}
	}
	// Internal source relations follow their members.
	for _, r := range sourceRels {
		in := FindingCaseRelationInput{FindingA: r.FindingA, FindingB: r.FindingB, RelationKind: r.RelationKind,
			Direction: r.Direction, Rationale: r.Rationale, Confidence: r.Confidence}
		if _, err := insertCaseRelationTx(tx, targetCaseID, in, r.Source, r.CreatedBy); err != nil {
			return nil, err
		}
	}
	for _, n := range normalized {
		if _, err := insertCaseRelationTx(tx, targetCaseID, n, CaseSourceManual, actor); err != nil {
			return nil, err
		}
	}
	rels, err := loadCaseRelationsTx(tx, targetCaseID)
	if err != nil {
		return nil, err
	}
	if len(connectedComponents(all, relationEdges(rels))) != 1 {
		return nil, fmt.Errorf("%w: merged issue would not be connected by relations", ErrFindingCaseInvalid)
	}
	// A confirmed escalation on either side must be re-confirmed after merge.
	if _, err := tx.Exec(`UPDATE finding_cases SET state=$2, primary_finding_id=NULL, updated_at=now() WHERE id=$1`,
		sourceCaseID, FindingCaseDissolved); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET
group_kind=$2, severity_mode=$3, severity_confirmed_value='', severity_confirmed_stale=FALSE,
severity_rationale='', severity_confirmed_by='', severity_confirmed_at=NULL, updated_at=now()
WHERE id=$1`, targetCaseID, deriveGroupKind(rels), SeverityModeDerivedMax); err != nil {
		return nil, err
	}
	if _, err := syncFingerprintProjectionTx(tx, targetCaseID); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, targetCaseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, sourceCaseID, origin, "merged_into", actor, map[string]any{
		"target_case_id": targetCaseID,
	}); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, targetCaseID, origin, "case_merged", actor, map[string]any{
		"source_case_id":    sourceCaseID,
		"moved_finding_ids": sourceMembers,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(targetCaseID)
}

// SplitFindingCaseMembers moves a connected subset of members into a new issue
// (split_from_case_id = source). The source either stays connected, is
// auto-split into connected components, or dissolves when fewer than two
// members remain.
func (d *DB) SplitFindingCaseMembers(caseID int64, findingIDs []int64, relations []FindingCaseRelationInput, actor string) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, fmt.Errorf("%w: case id is required", ErrFindingCaseInvalid)
	}
	subset, err := distinctPositiveIDs(findingIDs)
	if err != nil {
		return nil, err
	}
	if len(subset) < 2 {
		return nil, fmt.Errorf("%w: a split issue needs at least two findings", ErrFindingCaseInvalid)
	}
	actor = strings.TrimSpace(actor)
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	keys, err := loadIdentityLockKeysTx(tx, subset)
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
	subsetSet := map[int64]bool{}
	for _, id := range subset {
		if !memberSet[id] {
			return nil, fmt.Errorf("%w: finding %d is not a member of case %d", ErrFindingCaseConflict, id, caseID)
		}
		subsetSet[id] = true
	}
	if len(subset) >= len(members) {
		return nil, fmt.Errorf("%w: cannot split every member out of the issue", ErrFindingCaseInvalid)
	}
	existingRels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	normalized := make([]FindingCaseRelationInput, 0, len(relations))
	for _, in := range relations {
		n, err := normalizeRelationInput(in, subsetSet)
		if err != nil {
			return nil, err
		}
		if n.RelationKind == CaseRelationFingerprintDuplicate {
			return nil, fmt.Errorf("%w: fingerprint_duplicate edges are derived automatically", ErrFindingCaseInvalid)
		}
		normalized = append(normalized, n)
	}
	// The subset must be connected on its own using inherited + supplied edges.
	var subsetEdges [][2]int64
	for _, r := range existingRels {
		if subsetSet[r.FindingA] && subsetSet[r.FindingB] {
			subsetEdges = append(subsetEdges, [2]int64{r.FindingA, r.FindingB})
		}
	}
	subsetEdges = append(subsetEdges, inputRelationEdges(normalized)...)
	if len(connectedComponents(subset, subsetEdges)) != 1 {
		return nil, fmt.Errorf("%w: the selected findings are not connected by relations; add a relation first", ErrFindingCaseInvalid)
	}
	var remaining []int64
	for _, id := range members {
		if !subsetSet[id] {
			remaining = append(remaining, id)
		}
	}
	// Determine whether the remaining source graph can still form an active
	// issue (>= 2 connected members) BEFORE deleting anything, so a dissolving
	// split can snapshot the full source graph (subset included) into closure.
	var remainingEdges [][2]int64
	for _, r := range existingRels {
		if subsetSet[r.FindingA] || subsetSet[r.FindingB] {
			continue
		}
		remainingEdges = append(remainingEdges, [2]int64{r.FindingA, r.FindingB})
	}
	remainingComps := connectedComponents(remaining, remainingEdges)
	remMax := 0
	for _, comp := range remainingComps {
		if len(comp) > remMax {
			remMax = len(comp)
		}
	}
	remDissolves := len(remaining) < 2 || remMax < 2
	if remDissolves {
		if err := writeFindingCaseClosureTx(tx, caseID, "split", actor, nil, nil, nil); err != nil {
			return nil, err
		}
	}
	// Membership is globally unique per finding: remove the subset from the
	// source before attaching it to the new issue.
	if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1 AND finding_id = ANY($2::bigint[])`, caseID, subset); err != nil {
		return nil, err
	}
	// Create the new issue carrying the subset's internal relations.
	var newCaseID int64
	err = tx.QueryRow(`INSERT INTO finding_cases(task_id, title, summary, severity, created_by, group_kind,
       report_mode, report_status, report_version, report_dirty, split_from_case_id)
SELECT task_id, title, summary, '', $2, group_kind, $3, $4, 0, true, $1
FROM finding_cases WHERE id=$1 RETURNING id`, caseID, actor, ReportModeAuto, ReportStatusNone).Scan(&newCaseID)
	if err != nil {
		return nil, err
	}
	for _, id := range subset {
		role := "member"
		if id == subset[0] {
			role = "primary"
		}
		if _, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,$3,$4,'manual',$5)`, newCaseID, id, actor, role, "split from case "+fmt.Sprint(caseID)); err != nil {
			return nil, err
		}
	}
	for _, r := range existingRels {
		if subsetSet[r.FindingA] && subsetSet[r.FindingB] {
			in := FindingCaseRelationInput{FindingA: r.FindingA, FindingB: r.FindingB, RelationKind: r.RelationKind,
				Direction: r.Direction, Rationale: r.Rationale, Confidence: r.Confidence}
			if _, err := insertCaseRelationTx(tx, newCaseID, in, r.Source, r.CreatedBy); err != nil {
				return nil, err
			}
		}
	}
	for _, n := range normalized {
		if _, err := insertCaseRelationTx(tx, newCaseID, n, CaseSourceManual, actor); err != nil {
			return nil, err
		}
	}
	newRels, err := loadCaseRelationsTx(tx, newCaseID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET group_kind=$2, primary_finding_id=$3 WHERE id=$1`,
		newCaseID, deriveGroupKind(newRels), subset[0]); err != nil {
		return nil, err
	}
	if _, err := syncFingerprintProjectionTx(tx, newCaseID); err != nil {
		return nil, err
	}
	if err := recomputeFindingCaseTx(tx, newCaseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, newCaseID, origin, "split_created", actor, map[string]any{
		"from_case_id": caseID, "finding_ids": subset,
	}); err != nil {
		return nil, err
	}
	// Now remove the subset from the source issue.
	if remDissolves {
		if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1`, caseID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM finding_case_relations WHERE case_id=$1`, caseID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE finding_cases SET state=$2, primary_finding_id=NULL, updated_at=now() WHERE id=$1`, caseID, FindingCaseDissolved); err != nil {
			return nil, err
		}
		if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "split", actor, map[string]any{
			"new_case_id": newCaseID, "moved_finding_ids": subset, "dissolved": true,
		}); err != nil {
			return nil, err
		}
	} else {
		rels, err := loadCaseRelationsTx(tx, caseID)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE finding_cases SET primary_finding_id=COALESCE(primary_finding_id, $2) WHERE id=$1`, caseID, remaining[0]); err != nil {
			return nil, err
		}
		comps := connectedComponents(remaining, relationEdges(rels))
		if len(comps) > 1 {
			if err := d.autoSplitComponentsTx(tx, caseID, origin, actor, comps, rels); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`UPDATE finding_cases SET group_kind=$2 WHERE id=$1`, caseID, deriveGroupKind(rels)); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`UPDATE finding_cases SET primary_finding_id=NULL WHERE id=$1 AND primary_finding_id NOT IN (
SELECT finding_id FROM finding_case_members WHERE case_id=$1)`, caseID); err != nil {
				return nil, err
			}
			if _, err := syncFingerprintProjectionTx(tx, caseID); err != nil {
				return nil, err
			}
			if err := recomputeFindingCaseTx(tx, caseID); err != nil {
				return nil, err
			}
		}
		if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "split", actor, map[string]any{
			"new_case_id": newCaseID, "moved_finding_ids": subset,
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(newCaseID)
}

// FindingCaseMetaPatch carries the manual metadata fields of an issue.
type FindingCaseMetaPatch struct {
	Title            *string `json:"title"`
	Summary          *string `json:"summary"`
	RootCause        *string `json:"root_cause"`
	RelationSummary  *string `json:"relation_summary"`
	PrimaryFindingID *int64  `json:"primary_finding_id"`
}

// UpdateFindingCaseMeta writes manual metadata fields with optimistic locking
// on finding_cases.version. Severity and report are handled by their own APIs.
func (d *DB) UpdateFindingCaseMeta(caseID, expectedVersion int64, patch FindingCaseMetaPatch, actor string) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, fmt.Errorf("%w: case id is required", ErrFindingCaseInvalid)
	}
	if expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version is required", ErrFindingCaseInvalid)
	}
	actor = strings.TrimSpace(actor)
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state string
	var version int64
	var origin sql.NullInt64
	var title, summary, rootCause, relationSummary string
	var primary sql.NullInt64
	if err := tx.QueryRow(`SELECT state, version, task_id, title, summary, root_cause, relation_summary, primary_finding_id
FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &version, &origin, &title, &summary, &rootCause, &relationSummary, &primary); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state != FindingCaseActive {
		return nil, fmt.Errorf("%w: case %d is %s", ErrFindingCaseConflict, caseID, state)
	}
	if version != expectedVersion {
		return nil, fmt.Errorf("%w: expected case version %d, current version is %d", ErrFindingCaseVersionConflict, expectedVersion, version)
	}
	changed := false
	if patch.Title != nil {
		title = normalizeCaseText(*patch.Title, findingCaseMaxTitle)
		changed = true
	}
	if patch.Summary != nil {
		summary = normalizeCaseText(*patch.Summary, findingCaseMaxText)
		changed = true
	}
	if patch.RootCause != nil {
		rootCause = normalizeCaseText(*patch.RootCause, findingCaseMaxText)
		changed = true
	}
	if patch.RelationSummary != nil {
		relationSummary = normalizeCaseText(*patch.RelationSummary, findingCaseMaxText)
		changed = true
	}
	if patch.PrimaryFindingID != nil {
		want := *patch.PrimaryFindingID
		if want == 0 {
			primary = sql.NullInt64{}
		} else {
			var isMember bool
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM finding_case_members WHERE case_id=$1 AND finding_id=$2)`, caseID, want).Scan(&isMember); err != nil {
				return nil, err
			}
			if !isMember {
				return nil, fmt.Errorf("%w: primary_finding_id %d is not a member of case %d", ErrFindingCaseInvalid, want, caseID)
			}
			primary = sql.NullInt64{Int64: want, Valid: true}
		}
		changed = true
	}
	if !changed {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return d.GetFindingCaseByID(caseID)
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET title=$2, summary=$3, root_cause=$4, relation_summary=$5,
primary_finding_id=$6, version=version+1, updated_at=now() WHERE id=$1`,
		caseID, title, summary, rootCause, relationSummary, primary); err != nil {
		return nil, err
	}
	if primary.Valid {
		if _, err := tx.Exec(`UPDATE finding_case_members SET role='member' WHERE case_id=$1 AND role='primary' AND finding_id<>$2`, caseID, primary.Int64); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE finding_case_members SET role='primary' WHERE case_id=$1 AND finding_id=$2`, caseID, primary.Int64); err != nil {
			return nil, err
		}
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "meta_updated", actor, map[string]any{
		"title": title, "root_cause": rootCause, "primary_finding_id": primary,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// RecordFindingCaseReviewGlobal records a per-finding review verdict without
// changing membership. Reviews keep a finding_ref + snapshot so they survive a
// physical finding deletion.
func (d *DB) RecordFindingCaseReviewGlobal(caseID, findingID int64, decision, reason, rootCauseEvidence, reviewer string) (*FindingCaseReview, error) {
	if caseID <= 0 || findingID <= 0 {
		return nil, fmt.Errorf("%w: case and finding ids are required", ErrFindingCaseInvalid)
	}
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision == "" {
		decision = FindingCaseDecisionIndependent
	}
	if decision != FindingCaseDecisionMerged && decision != FindingCaseDecisionIndependent {
		return nil, fmt.Errorf("%w: decision must be merged or independent", ErrFindingCaseInvalid)
	}
	reason = normalizeCaseText(reason, findingCaseMaxNote)
	rootCauseEvidence = normalizeCaseText(rootCauseEvidence, findingCaseMaxText)
	reviewer = strings.TrimSpace(reviewer)
	if decision == FindingCaseDecisionMerged && (reason == "" || rootCauseEvidence == "") {
		decision = FindingCaseDecisionIndependent
		if reason == "" {
			reason = "insufficient evidence: reason and root_cause_evidence are required to merge"
		}
	}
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
	var member bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM finding_case_members WHERE case_id=$1 AND finding_id=$2)`, caseID, findingID).Scan(&member); err != nil {
		return nil, err
	}
	if !member {
		return nil, fmt.Errorf("%w: finding %d is not a member of case %d", ErrFindingCaseConflict, findingID, caseID)
	}
	var snapshot sql.NullString
	_ = tx.QueryRow(`SELECT json_build_object('id', id, 'name', COALESCE(name,''), 'vulnclass', COALESCE(vulnclass,''),
       'severity', COALESCE(severity,''), 'fingerprint', COALESCE(fingerprint,''), 'task_id', task_id)::text
FROM findings WHERE id=$1`, findingID).Scan(&snapshot)
	var review FindingCaseReview
	err = tx.QueryRow(`INSERT INTO finding_case_reviews(case_id, task_id, finding_id, finding_ref, finding_snapshot, decision, reason, root_cause_evidence, reviewer)
VALUES ($1,$2,$3,$3,COALESCE($4::jsonb,'{}'::jsonb),$5,$6,$7,$8) RETURNING id, created_at`,
		caseID, origin, findingID, snapshot, decision, reason, rootCauseEvidence, reviewer).Scan(&review.ID, &review.CreatedAt)
	if err != nil {
		return nil, err
	}
	review.CaseID, review.FindingID = caseID, findingID
	review.Decision, review.Reason, review.RootCauseEvidence, review.Reviewer = decision, reason, rootCauseEvidence, reviewer
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "review_recorded", reviewer, map[string]any{
		"finding_id": findingID, "decision": decision,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &review, nil
}

// ---------------------------------------------------------------------------
// Global list + stats
// ---------------------------------------------------------------------------

// ListFindingCasesGlobal lists issues newest-first with optional state filter.
func (d *DB) ListFindingCasesGlobal(state string, limit, offset int) ([]*FindingCase, int, error) {
	state = strings.ToLower(strings.TrimSpace(state))
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	where := ""
	args := []any{}
	if state != "" {
		where = " WHERE state=$1"
		args = append(args, state)
	}
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_cases`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := d.Query(`SELECT id FROM finding_cases`+where+fmt.Sprintf(" ORDER BY COALESCE(last_seen_at, updated_at) DESC, id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	out := make([]*FindingCase, 0, len(ids))
	for _, id := range ids {
		c, err := d.GetFindingCaseByID(id)
		if err != nil {
			if errors.Is(err, ErrFindingCaseNotFound) {
				continue
			}
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, nil
}

// FindingCaseGlobalStats summarizes issue counts. The legacy findings stats
// endpoint keeps its observation-only meaning.
type FindingCaseGlobalStats struct {
	IssueCount            int            `json:"issue_count"`
	GroupedIssueCount     int            `json:"grouped_issue_count"`
	StandaloneIssueCount  int            `json:"standalone_issue_count"`
	ObservationCount      int            `json:"observation_count"`
	UniqueObservationCount int           `json:"unique_observation_count"`
	BySeverity            map[string]int `json:"by_severity"`
}

func (d *DB) FindingCaseGlobalStats() (*FindingCaseGlobalStats, error) {
	st := &FindingCaseGlobalStats{BySeverity: map[string]int{}}
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_cases WHERE state='active'`).Scan(&st.GroupedIssueCount); err != nil {
		return nil, err
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM findings f
WHERE f.duplicate_of IS NULL AND NOT EXISTS (SELECT 1 FROM finding_case_members m WHERE m.finding_id = f.id)`).Scan(&st.StandaloneIssueCount); err != nil {
		return nil, err
	}
	st.IssueCount = st.GroupedIssueCount + st.StandaloneIssueCount
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_case_members m JOIN finding_cases c ON c.id=m.case_id WHERE c.state='active'`).Scan(&st.ObservationCount); err != nil {
		return nil, err
	}
	var standaloneObs int
	if err := d.QueryRow(`SELECT COUNT(*) FROM findings f
WHERE f.duplicate_of IS NULL AND NOT EXISTS (SELECT 1 FROM finding_case_members m WHERE m.finding_id = f.id)`).Scan(&standaloneObs); err != nil {
		return nil, err
	}
	st.ObservationCount += standaloneObs
	var uniqueObs int
	if err := d.QueryRow(`SELECT COUNT(*) FROM findings f JOIN finding_case_members m ON m.finding_id=f.id
JOIN finding_cases c ON c.id=m.case_id
WHERE c.state='active' AND f.duplicate_of IS NULL`).Scan(&uniqueObs); err != nil {
		return nil, err
	}
	st.UniqueObservationCount = uniqueObs + standaloneObs
	rows, err := d.Query(`SELECT COALESCE(severity,''), COUNT(*) FROM finding_cases WHERE state='active' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sev string
		var n int
		if err := rows.Scan(&sev, &n); err != nil {
			return nil, err
		}
		if sev == "" {
			sev = "unrated"
		}
		st.BySeverity[sev] += n
	}
	return st, rows.Err()
}

// ---------------------------------------------------------------------------
// Report versions, translations and lease-based generation state
// ---------------------------------------------------------------------------

type FindingCaseReportVersion struct {
	ID             int64           `json:"id"`
	CaseID         int64           `json:"case_id"`
	Version        int64           `json:"version"`
	Report         string          `json:"report"`
	SourceDigest   string          `json:"source_digest"`
	SourceSnapshot json.RawMessage `json:"source_snapshot,omitempty"`
	Generator      string          `json:"generator"`
	Model          string          `json:"model,omitempty"`
	PromptVersion  string          `json:"prompt_version,omitempty"`
	CreatedBy      string          `json:"created_by,omitempty"`
	Note           string          `json:"note,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	ReportZH       string          `json:"report_zh,omitempty"`
}

func findingCaseNextReportVersionTx(tx *sql.Tx, caseID int64) (int64, error) {
	var cur, maxVersion int64
	if err := tx.QueryRow(`SELECT COALESCE(report_version,0) FROM finding_cases WHERE id=$1`, caseID).Scan(&cur); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrFindingCaseNotFound
		}
		return 0, err
	}
	if err := tx.QueryRow(`SELECT COALESCE(MAX(version),0) FROM finding_case_report_versions WHERE case_id=$1`, caseID).Scan(&maxVersion); err != nil {
		return 0, err
	}
	if maxVersion > cur {
		cur = maxVersion
	}
	return cur + 1, nil
}

// UpdateFindingCaseReportManual stores a manual report edit as a new immutable
// version (report_mode=manual) with optimistic locking on report_version.
func (d *DB) UpdateFindingCaseReportManual(caseID, expectedVersion int64, report, actor, note string) (*FindingCase, error) {
	if caseID <= 0 || expectedVersion < 0 {
		return nil, fmt.Errorf("%w: case id and expected_report_version are required", ErrFindingCaseInvalid)
	}
	if len([]rune(report)) > findingCaseMaxBody {
		return nil, fmt.Errorf("%w: report too long (max %d)", ErrFindingCaseInvalid, findingCaseMaxBody)
	}
	report = strings.TrimSpace(report)
	actor = strings.TrimSpace(actor)
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	var state, digest string
	var cur int64
	var origin sql.NullInt64
	if err := tx.QueryRow(`SELECT state, COALESCE(report_version,0), COALESCE(report_source_digest,''), task_id
FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &cur, &digest, &origin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFindingCaseNotFound
		}
		return nil, err
	}
	if state != FindingCaseActive {
		return nil, fmt.Errorf("%w: case %d is %s", ErrFindingCaseConflict, caseID, state)
	}
	if cur != expectedVersion {
		return nil, fmt.Errorf("%w: expected report version %d, current version is %d", ErrFindingCaseVersionConflict, expectedVersion, cur)
	}
	next, err := findingCaseNextReportVersionTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	digest, err = computeFindingCaseDigestTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO finding_case_report_versions(case_id, version, report, source_digest, generator, created_by, note)
VALUES ($1,$2,$3,$4,'manual-edit',$5,$6)`, caseID, next, report, digest, actor, normalizeCaseText(note, findingCaseMaxNote)); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET report=$2, report_version=$3, report_mode='manual', report_status='ready',
report_dirty=FALSE, report_source_digest=$4, report_zh='', report_generated_at=now(), report_generated_by='manual-edit', report_last_error='',
report_retry_count=0, report_generation_token='', report_generation_started_at=NULL, version=version+1, updated_at=now()
WHERE id=$1`, caseID, report, next, digest); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "report_updated", actor, map[string]any{
		"expected_version": expectedVersion, "new_version": next, "mode": ReportModeManual,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// RestoreFindingCaseReportVersion creates a new current version copying an old
// immutable version body.
func (d *DB) RestoreFindingCaseReportVersion(caseID, version int64, actor string) (*FindingCase, error) {
	if caseID <= 0 || version <= 0 {
		return nil, fmt.Errorf("%w: case id and version are required", ErrFindingCaseInvalid)
	}
	actor = strings.TrimSpace(actor)
	old, err := d.GetFindingCaseReportVersion(caseID, version, "")
	if err != nil {
		return nil, err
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
	next, err := findingCaseNextReportVersionTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	digest, err := computeFindingCaseDigestTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	note := fmt.Sprintf("restored from version %d", version)
	if _, err := tx.Exec(`INSERT INTO finding_case_report_versions(case_id, version, report, source_digest, generator, created_by, note)
VALUES ($1,$2,$3,$4,'restore',$5,$6)`, caseID, next, old.Report, digest, actor, note); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET report=$2, report_version=$3, report_mode='manual', report_status='ready',
report_dirty=FALSE, report_source_digest=$4, report_zh='', report_generated_at=now(), report_generated_by='restore', report_last_error='',
report_retry_count=0, report_generation_token='', report_generation_started_at=NULL, version=version+1, updated_at=now()
WHERE id=$1`, caseID, old.Report, next, digest); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "report_restored", actor, map[string]any{
		"version": next, "restored_from": version,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// ListFindingCaseReportVersions returns version metadata (newest first).
func (d *DB) ListFindingCaseReportVersions(caseID int64) ([]*FindingCaseReportVersion, error) {
	rows, err := d.Query(`SELECT id, case_id, version, source_digest, source_snapshot, generator, model, prompt_version,
       created_by, note, created_at, CASE WHEN length(report) > 0 THEN true ELSE false END
FROM finding_case_report_versions WHERE case_id=$1 ORDER BY version DESC`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*FindingCaseReportVersion
	for rows.Next() {
		v := &FindingCaseReportVersion{}
		var snap []byte
		var hasBody bool
		if err := rows.Scan(&v.ID, &v.CaseID, &v.Version, &v.SourceDigest, &snap, &v.Generator, &v.Model,
			&v.PromptVersion, &v.CreatedBy, &v.Note, &v.CreatedAt, &hasBody); err != nil {
			return nil, err
		}
		v.SourceSnapshot = snap
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetFindingCaseReportVersion returns a version with optional translation.
func (d *DB) GetFindingCaseReportVersion(caseID, version int64, lang string) (*FindingCaseReportVersion, error) {
	v := &FindingCaseReportVersion{}
	var snap []byte
	err := d.QueryRow(`SELECT id, case_id, version, report, source_digest, source_snapshot, generator, model, prompt_version,
       created_by, note, created_at
FROM finding_case_report_versions WHERE case_id=$1 AND version=$2`, caseID, version).Scan(
		&v.ID, &v.CaseID, &v.Version, &v.Report, &v.SourceDigest, &snap, &v.Generator, &v.Model,
		&v.PromptVersion, &v.CreatedBy, &v.Note, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: report version %d not found", ErrFindingCaseNotFound, version)
	}
	if err != nil {
		return nil, err
	}
	v.SourceSnapshot = snap
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang != "" && lang != "en" {
		var body string
		if err := d.QueryRow(`SELECT body FROM finding_case_report_translations WHERE version_id=$1 AND lang=$2`, v.ID, lang).Scan(&body); err == nil {
			v.ReportZH = body
		}
	}
	return v, nil
}

// PutFindingCaseReportTranslation caches a translation for one immutable
// report version.
func (d *DB) PutFindingCaseReportTranslation(versionID int64, lang, body, generator, model, promptVersion string) error {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if versionID <= 0 || lang == "" {
		return fmt.Errorf("%w: version id and lang are required", ErrFindingCaseInvalid)
	}
	_, err := d.Exec(`INSERT INTO finding_case_report_translations(version_id, lang, report_hash, body, generator, model, prompt_version)
VALUES ($1,$2,md5($3),$3,$4,$5,$6)
ON CONFLICT (version_id, lang) DO UPDATE SET body=EXCLUDED.body, report_hash=EXCLUDED.report_hash,
generator=EXCLUDED.generator, model=EXCLUDED.model, prompt_version=EXCLUDED.prompt_version`, versionID, lang, body, generator, model, promptVersion)
	return err
}

// CreateFindingCaseReportVersion stores an auto-generated (or restored) report
// as a new immutable version and updates the case's current pointer.
func (d *DB) CreateFindingCaseReportVersion(caseID int64, report, sourceDigest, generator, model, promptVersion, actor string, snapshotJSON []byte) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, fmt.Errorf("%w: case id is required", ErrFindingCaseInvalid)
	}
	if len([]rune(report)) > findingCaseMaxBody {
		return nil, fmt.Errorf("%w: report too long (max %d)", ErrFindingCaseInvalid, findingCaseMaxBody)
	}
	report = strings.TrimSpace(report)
	if snapshotJSON == nil {
		snapshotJSON = []byte("{}")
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
	next, err := findingCaseNextReportVersionTx(tx, caseID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO finding_case_report_versions(case_id, version, report, source_digest, source_snapshot, generator, model, prompt_version, created_by)
VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7,$8,$9)`, caseID, next, report, sourceDigest, string(snapshotJSON), generator, model, promptVersion, actor); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET report=$2, report_version=$3, report_status='ready', report_dirty=FALSE,
report_source_digest=$4, report_zh='', report_generated_at=now(), report_generated_by=$5, report_last_error='',
report_retry_count=0, report_generation_token='', report_generation_started_at=NULL, version=version+1, updated_at=now()
WHERE id=$1`, caseID, report, next, sourceDigest, generator); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "report_generated", actor, map[string]any{
		"version": next, "generator": generator,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// ---------------------------------------------------------------------------
// Report generation queue (lease based single-flight)
// ---------------------------------------------------------------------------

// QueueFindingCaseReport marks an active case as queued for report generation.
func (d *DB) QueueFindingCaseReport(caseID int64) error {
	res, err := d.Exec(`UPDATE finding_cases SET report_status='queued', report_last_error='', report_retry_count=0, updated_at=now()
WHERE id=$1 AND state='active' AND report_status <> 'generating'`, caseID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists bool
		if err := d.QueryRow(`SELECT EXISTS (SELECT 1 FROM finding_cases WHERE id=$1 AND state='active')`, caseID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrFindingCaseNotFound
		}
	}
	return nil
}

// ClaimFindingCaseReportJob leases one queued (or expired generating) case.
// It returns nil when nothing is claimable.
func (d *DB) ClaimFindingCaseReportJob(token string, leaseSeconds int) (int64, error) {
	if leaseSeconds <= 0 {
		leaseSeconds = 600
	}
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	var id int64
	err = tx.QueryRow(`SELECT id FROM finding_cases
WHERE state='active' AND (
    report_status='queued'
    OR (report_status='failed' AND report_retry_count < 3
        AND COALESCE(report_last_attempt_at, now() - interval '1 day') < now() - (power(2, report_retry_count) * interval '1 minute'))
    OR (report_status='generating' AND COALESCE(report_generation_started_at, now() - interval '1 hour') < now() - ($2::int * interval '1 second'))
)
ORDER BY updated_at
FOR UPDATE SKIP LOCKED LIMIT 1`, leaseSeconds).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET report_status='generating', report_generation_token=$2, report_generation_started_at=now(),
report_last_attempt_at=now(), updated_at=now() WHERE id=$1`, id, token); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// ReclaimStaleFindingCaseReports marks expired generations as failed so they
// can be retried.
func (d *DB) ReclaimStaleFindingCaseReports(leaseSeconds int) (int64, error) {
	if leaseSeconds <= 0 {
		leaseSeconds = 600
	}
	res, err := d.Exec(`UPDATE finding_cases SET report_status='failed', report_last_error='generation lease expired',
report_generation_token='', report_generation_started_at=NULL
WHERE state='active' AND report_status='generating' AND COALESCE(report_generation_started_at, now() - interval '1 hour') < now() - ($1::int * interval '1 second')`, leaseSeconds)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// FailFindingCaseReportGeneration records a failed generation attempt.
func (d *DB) FailFindingCaseReportGeneration(caseID int64, token, message string) error {
	_, err := d.Exec(`UPDATE finding_cases SET report_status='failed', report_last_error=$3,
report_retry_count=report_retry_count+1, report_generation_token='', report_generation_started_at=NULL
WHERE id=$1 AND report_status='generating' AND report_generation_token=$2`, caseID, token, normalizeCaseText(message, 1000))
	return err
}

// ---------------------------------------------------------------------------
// Recompute queue consumer / reconciler
// ---------------------------------------------------------------------------

// reconcileFindingCaseTx repairs one case: dissolves <2 member cases, splits a
// disconnected graph and recomputes derived caches.
func (d *DB) reconcileFindingCaseTx(tx *sql.Tx, caseID int64, actor string) error {
	var state string
	var origin sql.NullInt64
	err := tx.QueryRow(`SELECT state, task_id FROM finding_cases WHERE id=$1`, caseID).Scan(&state, &origin)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state != FindingCaseActive {
		return nil
	}
	members, err := caseMembersTx(tx, caseID)
	if err != nil {
		return err
	}
	if len(members) < 2 {
		if len(members) > 0 {
			if err := writeFindingCaseClosureTx(tx, caseID, "dissolved", actor, nil, nil, nil); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM finding_case_members WHERE case_id=$1`, caseID); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM finding_case_relations WHERE case_id=$1`, caseID); err != nil {
				return err
			}
			if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "dissolved", actor, map[string]any{
				"reason": "fewer than two members remain",
			}); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE finding_cases SET state=$2, primary_finding_id=NULL, member_count=0,
effective_member_count=0, status_summary='{}'::jsonb, verification_summary='{}'::jsonb, retest_summary='{}'::jsonb,
severity='', version=version+1, updated_at=now() WHERE id=$1`, caseID, FindingCaseDissolved)
		return err
	}
	if _, err := syncFingerprintProjectionTx(tx, caseID); err != nil {
		return err
	}
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return err
	}
	if split, err := d.splitByCompanyScopeTx(tx, caseID, origin, actor, members, rels); err != nil {
		return err
	} else if split {
		return nil
	}
	comps := connectedComponents(members, relationEdges(rels))
	if len(comps) > 1 {
		return d.autoSplitComponentsTx(tx, caseID, origin, actor, comps, rels)
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET group_kind=$2 WHERE id=$1`, caseID, deriveGroupKind(rels)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE finding_cases SET primary_finding_id=NULL WHERE id=$1 AND primary_finding_id IS NOT NULL
AND primary_finding_id NOT IN (SELECT finding_id FROM finding_case_members WHERE case_id=$1)`, caseID); err != nil {
		return err
	}
	return recomputeFindingCaseTx(tx, caseID)
}

// ConsumeFindingCaseRecomputeQueue drains up to limit queued case recomputes.
func (d *DB) ConsumeFindingCaseRecomputeQueue(limit int) (int, error) {
	if limit <= 0 {
		limit = 50
	}
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`DELETE FROM finding_case_recompute_queue WHERE case_id IN (
SELECT case_id FROM finding_case_recompute_queue ORDER BY requested_at LIMIT $1 FOR UPDATE SKIP LOCKED
) RETURNING case_id`, limit)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, id := range ids {
		if err := lockFindingIssueTx(tx, id); err != nil {
			return 0, err
		}
		if err := d.reconcileFindingCaseTx(tx, id, "system"); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// ---------------------------------------------------------------------------
// Startup backfill (idempotent, versioned via settings)
// ---------------------------------------------------------------------------

const findingCaseBackfillSetting = "finding_case_backfill_version"
const findingCaseBackfillVersion = 1

// repairFindingCaseGlobal migrates legacy severity overrides and projects
// duplicate_of identities into issue groups. Safe to run repeatedly.
func (d *DB) repairFindingCaseGlobal(ctx context.Context) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var version int
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(value,''),'0')::int FROM settings WHERE key=$1`, findingCaseBackfillSetting).Scan(&version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if version >= findingCaseBackfillVersion {
		return nil
	}
	// 1) Legacy severity override -> combined_confirmed.
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(severity,''), COALESCE(severity_mode,'derived_max')
FROM finding_cases WHERE state='active'`)
	if err != nil {
		return err
	}
	type legacySev struct {
		id   int64
		sev  string
		mode string
	}
	var cases []legacySev
	for rows.Next() {
		var c legacySev
		if err := rows.Scan(&c.id, &c.sev, &c.mode); err != nil {
			rows.Close()
			return err
		}
		cases = append(cases, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, c := range cases {
		if c.mode == SeverityModeCombinedConfirmed {
			continue
		}
		states, err := loadCaseMemberStatesTx(tx, c.id)
		if err != nil {
			return err
		}
		var eff []string
		for _, s := range states {
			if !dismissesFindingDedup(strings.ToLower(strings.TrimSpace(s.Status))) {
				eff = append(eff, s.Severity)
			}
		}
		derived := maxFindingSeverity(eff)
		if ValidSeverity(strings.ToLower(strings.TrimSpace(c.sev))) && severityRank(c.sev) > severityRank(derived) {
			if _, err := tx.ExecContext(ctx, `UPDATE finding_cases SET severity_mode=$2, severity_confirmed_value=$3,
severity_rationale=$4, severity_confirmed_by='migration', severity_confirmed_at=now() WHERE id=$1`,
				c.id, SeverityModeCombinedConfirmed, strings.ToLower(strings.TrimSpace(c.sev)),
				"迁移自旧版本人工设置，待补充依据"); err != nil {
				return err
			}
		}
		if err := recomputeFindingCaseTx(tx, c.id); err != nil {
			return err
		}
	}
	// 2) duplicate_of -> dedup issue groups.
	dupRows, err := tx.QueryContext(ctx, `SELECT COALESCE(duplicate_of,0) AS root_id,
       array_to_json(array_agg(id ORDER BY id))::text AS dup_ids
FROM findings
WHERE duplicate_of IS NOT NULL AND COALESCE(dedup_bypass,false)=false
GROUP BY COALESCE(duplicate_of,0) ORDER BY 1`)
	if err != nil {
		return err
	}
	type dupGroup struct {
		root int64
		dups []int64
	}
	var groups []dupGroup
	for dupRows.Next() {
		var g dupGroup
		var dupsJSON string
		if err := dupRows.Scan(&g.root, &dupsJSON); err != nil {
			dupRows.Close()
			return err
		}
		if err := json.Unmarshal([]byte(dupsJSON), &g.dups); err != nil {
			dupRows.Close()
			return err
		}
		groups = append(groups, g)
	}
	if err := dupRows.Err(); err != nil {
		dupRows.Close()
		return err
	}
	dupRows.Close()
	for _, g := range groups {
		if g.root <= 0 {
			continue
		}
		var rootStatus string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(status,'pending') FROM findings WHERE id=$1`, g.root).Scan(&rootStatus); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if dismissesFindingDedup(strings.ToLower(strings.TrimSpace(rootStatus))) {
			continue
		}
		memberships, err := memberCaseIDsTx(tx, append([]int64{g.root}, g.dups...))
		if err != nil {
			return err
		}
		targetCase := memberships[g.root]
		if targetCase > 0 {
			var st string
			if err := tx.QueryRowContext(ctx, `SELECT state FROM finding_cases WHERE id=$1`, targetCase).Scan(&st); err != nil {
				return err
			}
			if st != FindingCaseActive {
				targetCase = 0
			}
		}
		for _, dup := range g.dups {
			if cid, exists := memberships[dup]; exists && cid > 0 {
				continue
			}
			blocks, err := blockedPairsTx(tx, []int64{g.root, dup})
			if err != nil {
				return err
			}
			if len(blocks) > 0 {
				// Permanently blocked pair: force the duplicate to be visible as
				// an independent finding instead of hidden behind duplicate_of.
				if _, err := tx.ExecContext(ctx, `UPDATE findings SET dedup_bypass=TRUE, duplicate_of=NULL WHERE id=$1`, dup); err != nil {
					return err
				}
				continue
			}
			if targetCase == 0 {
				var newID int64
				if err := tx.QueryRowContext(ctx, `INSERT INTO finding_cases(task_id, title, summary, severity, created_by,
group_kind, primary_finding_id, report_mode, report_status, report_version, report_dirty)
SELECT f.task_id, COALESCE(NULLIF(TRIM(COALESCE(f.name,'') || ' ' || COALESCE(f.vulnclass,'')),''),'Issue'),
       COALESCE(f.summary,''), '', 'migration', 'dedup', $1, 'auto', 'none', 0, true
FROM findings f WHERE f.id=$1 RETURNING id`, g.root).Scan(&newID); err != nil {
					return err
				}
				targetCase = newID
				if _, err := tx.ExecContext(ctx, `INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,'migration','primary','fingerprint','同指纹重复观测')`, targetCase, g.root); err != nil {
					return err
				}
				memberships[g.root] = targetCase
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,'migration','member','fingerprint','同指纹重复观测')`, targetCase, dup); err != nil {
				return err
			}
			memberships[dup] = targetCase
			a, b := normalizePair(g.root, dup)
			if _, err := tx.ExecContext(ctx, `INSERT INTO finding_case_relations(case_id, finding_a, finding_b, relation_kind, direction, confidence, rationale, source, created_by)
VALUES ($1,$2,$3,'fingerprint_duplicate','none',1,'同指纹重复观测','auto_fingerprint','migration')
ON CONFLICT (case_id, finding_a, finding_b, relation_kind) DO NOTHING`, targetCase, a, b); err != nil {
				return err
			}
		}
		if targetCase > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE finding_cases SET group_kind=$2 WHERE id=$1`,
				targetCase, CaseGroupDedup); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value, updated_at) VALUES ($1,$2,now())
ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, findingCaseBackfillSetting, fmt.Sprint(findingCaseBackfillVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// ReconcileAllFindingCases repairs every active issue (caches, connectivity,
// projections). Used by admin "recompute" entry points and reconciliation.
func (d *DB) ReconcileAllFindingCases() (int, error) {
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`SELECT id FROM finding_cases WHERE state='active' ORDER BY id`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, id := range ids {
		if err := lockFindingIssueTx(tx, id); err != nil {
			return 0, err
		}
		if err := d.reconcileFindingCaseTx(tx, id, "system"); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// RecomputeFindingCase recomputes one case (admin/repair entry point).
func (d *DB) RecomputeFindingCase(caseID int64) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, ErrFindingCaseNotFound
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockFindingIssueTx(tx, caseID); err != nil {
		return nil, err
	}
	if err := d.reconcileFindingCaseTx(tx, caseID, "system"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// SetFindingCaseReportModeAuto switches a manual report back to auto mode
// (without overwriting the current body immediately).
func (d *DB) SetFindingCaseReportModeAuto(caseID int64, actor string) (*FindingCase, error) {
	if caseID <= 0 {
		return nil, ErrFindingCaseNotFound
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
	if _, err := tx.Exec(`UPDATE finding_cases SET report_mode='auto',
report_status=CASE WHEN report_dirty THEN 'queued' ELSE report_status END,
report_last_error='', report_retry_count=0, version=version+1, updated_at=now() WHERE id=$1`, caseID); err != nil {
		return nil, err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, origin, "report_auto_enabled", actor, nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetFindingCaseByID(caseID)
}

// FindingCaseCurrentDigest returns the digest of the current inputs (members +
// relations + derived mode fields). It equals report_source_digest when the
// stored report was generated from the current inputs.
func (d *DB) FindingCaseCurrentDigest(caseID int64) (string, error) {
	var groupKind, severityMode, severityRationale string
	if err := d.QueryRow(`SELECT COALESCE(group_kind,'legacy'), COALESCE(severity_mode,'derived_max'), COALESCE(severity_rationale,'')
FROM finding_cases WHERE id=$1`, caseID).Scan(&groupKind, &severityMode, &severityRationale); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrFindingCaseNotFound
		}
		return "", err
	}
	states, err := loadCaseMemberStatesTx(d, caseID)
	if err != nil {
		return "", err
	}
	rels, err := loadCaseRelationsTx(d, caseID)
	if err != nil {
		return "", err
	}
	return computeCaseDigest(states, rels, groupKind, severityMode, severityRationale), nil
}

