package db

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// findingCompanyKeysTx returns a per-finding ownership scope key derived from
// finding_asset_refs -> asset_refs -> asset_owner_scopes (kind='company').
//
//	""            -> the finding has no company-owned asset reference
//	"company:<id>" -> every company-owned asset reference belongs to company id
//	"multi:<id>"  -> the finding spans more than one company (cannot be grouped)
//
// The key is a business-consistency token, not an ACL: company filters remain
// query filters and role permissions remain the only read control.
func findingCompanyKeysTx(tx *sql.Tx, ids []int64) (map[int64]string, error) {
	return findingCompanyKeysQ(tx, ids)
}

func findingCompanyKeysQ(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, ids []int64) (map[int64]string, error) {
	keys := make(map[int64]string, len(ids))
	for _, id := range ids {
		keys[id] = ""
	}
	if len(ids) == 0 {
		return keys, nil
	}
	rows, err := q.Query(`SELECT fr.finding_id, s.company_id
FROM finding_asset_refs fr
JOIN asset_refs ar ON ar.id = fr.asset_ref_id
JOIN asset_owner_scopes s ON s.id = ar.owner_scope_id
WHERE fr.finding_id = ANY($1::bigint[]) AND s.kind='company' AND s.company_id IS NOT NULL`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sets := map[int64]map[int64]bool{}
	for rows.Next() {
		var findingID, companyID int64
		if err := rows.Scan(&findingID, &companyID); err != nil {
			return nil, err
		}
		if sets[findingID] == nil {
			sets[findingID] = map[int64]bool{}
		}
		sets[findingID][companyID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, set := range sets {
		switch len(set) {
		case 0:
			keys[id] = ""
		case 1:
			for companyID := range set {
				keys[id] = "company:" + strconv.FormatInt(companyID, 10)
			}
		default:
			keys[id] = "multi:" + strconv.FormatInt(id, 10)
		}
	}
	return keys, nil
}

// validateCaseCompanyConsistencyTx enforces the grouping invariant: all
// members are unassigned, or all members belong to exactly the same single
// company. Mixed / multi-company selections are rejected.
func validateCaseCompanyConsistencyTx(tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	keys, err := findingCompanyKeysTx(tx, ids)
	if err != nil {
		return err
	}
	first := keys[ids[0]]
	if strings.HasPrefix(first, "multi:") {
		return fmt.Errorf("%w: finding %s spans more than one company and cannot be grouped", ErrFindingCaseConflict, strings.TrimPrefix(first, "multi:"))
	}
	for _, id := range ids[1:] {
		if keys[id] != first {
			return fmt.Errorf("%w: findings belong to different company scopes; all members must be unassigned or belong to the same single company", ErrFindingCaseConflict)
		}
	}
	return nil
}

// splitByCompanyScopeTx auto-splits an active case whose members no longer
// share one company scope (for example after asset ownership changed). It
// returns true when a split/dissolve happened.
func (d *DB) splitByCompanyScopeTx(tx *sql.Tx, caseID int64, origin sql.NullInt64, actor string, members []int64, rels []FindingCaseRelation) (bool, error) {
	if len(members) < 2 {
		return false, nil
	}
	keys, err := findingCompanyKeysTx(tx, members)
	if err != nil {
		return false, err
	}
	uniform := true
	for _, id := range members[1:] {
		if keys[id] != keys[members[0]] {
			uniform = false
			break
		}
	}
	if uniform {
		return false, nil
	}
	byKey := map[string][]int64{}
	for _, id := range members {
		byKey[keys[id]] = append(byKey[keys[id]], id)
	}
	var comps [][]int64
	for _, group := range byKey {
		comps = append(comps, connectedComponents(group, relationEdges(rels))...)
	}
	sort.Slice(comps, func(i, j int) bool { return comps[i][0] < comps[j][0] })
	if err := d.autoSplitComponentsTx(tx, caseID, origin, actor, comps, rels); err != nil {
		return false, err
	}
	return true, nil
}

// computeFindingCaseDigestTx returns the digest of the current generation
// inputs of a case inside an open transaction.
func computeFindingCaseDigestTx(tx *sql.Tx, caseID int64) (string, error) {
	var groupKind, severityMode, severityRationale string
	if err := tx.QueryRow(`SELECT COALESCE(group_kind,'legacy'), COALESCE(severity_mode,'derived_max'), COALESCE(severity_rationale,'')
FROM finding_cases WHERE id=$1`, caseID).Scan(&groupKind, &severityMode, &severityRationale); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrFindingCaseNotFound
		}
		return "", err
	}
	states, err := loadCaseMemberStatesTx(tx, caseID)
	if err != nil {
		return "", err
	}
	rels, err := loadCaseRelationsTx(tx, caseID)
	if err != nil {
		return "", err
	}
	retestDigest, err := loadCaseRetestDigestTx(tx, caseID)
	if err != nil {
		return "", err
	}
	return computeCaseDigest(states, rels, groupKind, severityMode, severityRationale, retestDigest), nil
}

// findProjectionTargetCaseTx resolves the active issue a fresh duplicate
// observation should join:
//  1. the active case of the canonical root, if any;
//  2. otherwise the unique active case that already contains a duplicate of
//     the root (more than one candidate means "do not guess").
func findProjectionTargetCaseTx(tx *sql.Tx, root int64) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT m.case_id FROM finding_case_members m
JOIN finding_cases c ON c.id = m.case_id
WHERE m.finding_id=$1 AND c.state='active' ORDER BY m.case_id LIMIT 1`, root).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	rows, err := tx.Query(`SELECT DISTINCT m.case_id FROM finding_case_members m
JOIN finding_cases c ON c.id = m.case_id
JOIN findings f ON f.id = m.finding_id
WHERE f.duplicate_of=$1 AND COALESCE(f.dedup_bypass,false)=false AND c.state='active'
ORDER BY m.case_id LIMIT 2`, root)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var cid int64
		if err := rows.Scan(&cid); err != nil {
			return 0, err
		}
		ids = append(ids, cid)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	return 0, nil
}

// markFindingDedupBypassTx makes a blocked duplicate visible as an independent
// finding instead of hiding it behind the canonical identity.
func markFindingDedupBypassTx(tx *sql.Tx, findingID int64) error {
	_, err := tx.Exec(`UPDATE findings SET dedup_bypass=TRUE, duplicate_of=NULL WHERE id=$1`, findingID)
	return err
}

// projectFindingDuplicateCaseTx projects a freshly inserted fingerprint
// duplicate into its canonical's issue group (or creates a dedup issue with
// both). It runs in the same transaction as the finding insert so a failed
// projection never leaves an unowned observation behind.
//
// Business-rule outcomes (permanent block, company-scope mismatch, ambiguous
// target) are handled without failing the ingestion: the observation stays
// standalone (and, for a blocked pair, forced independent).
func projectFindingDuplicateCaseTx(tx *sql.Tx, findingID int64) error {
	var dupOf sql.NullInt64
	var bypass bool
	var status string
	if err := tx.QueryRow(`SELECT duplicate_of, COALESCE(dedup_bypass,false), COALESCE(status,'pending')
FROM findings WHERE id=$1`, findingID).Scan(&dupOf, &bypass, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if !dupOf.Valid || dupOf.Int64 <= 0 || bypass || dismissesFindingDedup(strings.ToLower(strings.TrimSpace(status))) {
		return nil
	}
	root, err := canonicalRootTx(tx, findingID)
	if err != nil {
		return err
	}
	if root <= 0 || root == findingID {
		return nil
	}
	var rootStatus string
	if err := tx.QueryRow(`SELECT COALESCE(status,'pending') FROM findings WHERE id=$1`, root).Scan(&rootStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if dismissesFindingDedup(strings.ToLower(strings.TrimSpace(rootStatus))) {
		return nil
	}
	blocks, err := blockedPairsTx(tx, []int64{root, findingID})
	if err != nil {
		return err
	}
	if len(blocks) > 0 {
		return markFindingDedupBypassTx(tx, findingID)
	}
	memberships, err := memberCaseIDsTx(tx, []int64{findingID})
	if err != nil {
		return err
	}
	if cid, exists := memberships[findingID]; exists && cid > 0 {
		return nil
	}
	target, err := findProjectionTargetCaseTx(tx, root)
	if err != nil {
		return err
	}
	if target == 0 {
		return createDedupFindingCaseTx(tx, root, findingID)
	}
	if err := lockFindingIssueTx(tx, target); err != nil {
		return err
	}
	var state string
	if err := tx.QueryRow(`SELECT state FROM finding_cases WHERE id=$1`, target).Scan(&state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if state != FindingCaseActive {
		return nil
	}
	existing, err := caseMembersTx(tx, target)
	if err != nil {
		return err
	}
	inCase := map[int64]bool{}
	for _, id := range existing {
		inCase[id] = true
	}
	if inCase[findingID] {
		return nil
	}
	// A block between the new observation and any member keeps it out.
	for _, id := range existing {
		blocked, err := blockedPairsTx(tx, []int64{id, findingID})
		if err != nil {
			return err
		}
		if len(blocked) > 0 {
			return markFindingDedupBypassTx(tx, findingID)
		}
	}
	all := append(append([]int64{}, existing...), findingID)
	if err := validateCaseCompanyConsistencyTx(tx, all); err != nil {
		if errors.Is(err, ErrFindingCaseConflict) {
			return nil
		}
		return err
	}
	res, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,'system','member','fingerprint','同指纹重复观测')
ON CONFLICT (finding_id) DO NOTHING`, target, findingID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	a, b := normalizePair(root, findingID)
	if _, err := tx.Exec(`INSERT INTO finding_case_relations(case_id, finding_a, finding_b, relation_kind, direction, confidence, rationale, source, created_by)
VALUES ($1,$2,$3,'fingerprint_duplicate','none',1,'同指纹重复观测','auto_fingerprint','system')
ON CONFLICT (case_id, finding_a, finding_b, relation_kind) DO NOTHING`, target, a, b); err != nil {
		return err
	}
	origin, err := caseOriginTaskTx(tx, target)
	if err != nil {
		return err
	}
	if err := insertGlobalFindingCaseEventTx(tx, target, origin, "member_auto_added", "system", map[string]any{
		"finding_id": findingID, "canonical_id": root, "reason": "fingerprint_duplicate",
	}); err != nil {
		return err
	}
	if _, err := syncFingerprintProjectionTx(tx, target); err != nil {
		return err
	}
	return recomputeFindingCaseTx(tx, target)
}

// createDedupFindingCaseTx creates a new dedup issue for a canonical root and
// one fresh duplicate observation.
func createDedupFindingCaseTx(tx *sql.Tx, root, duplicateID int64) error {
	if err := validateCaseCompanyConsistencyTx(tx, []int64{root, duplicateID}); err != nil {
		if errors.Is(err, ErrFindingCaseConflict) {
			return nil
		}
		return err
	}
	var taskID sql.NullInt64
	var name, vulnclass, summ string
	if err := tx.QueryRow(`SELECT COALESCE(task_id,0), COALESCE(name,''), COALESCE(vulnclass,''), COALESCE(summary,'')
FROM findings WHERE id=$1`, root).Scan(&taskID, &name, &vulnclass, &summ); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	issueTitle := strings.TrimSpace(strings.TrimSpace(name) + " " + strings.TrimSpace(vulnclass))
	if issueTitle == "" {
		issueTitle = "Issue"
	}
	issueTitle = normalizeCaseText(issueTitle, findingCaseMaxTitle)
	summ = normalizeCaseText(summ, findingCaseMaxText)
	var caseID int64
	if err := tx.QueryRow(`INSERT INTO finding_cases(task_id, title, summary, severity, created_by, group_kind, primary_finding_id,
       report_mode, report_status, report_version, report_dirty)
VALUES (NULLIF($1,0),$2,$3,'','system','dedup',$4,'auto','none',0,true) RETURNING id`,
		taskID.Int64, issueTitle, summ, root).Scan(&caseID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,'system','primary','fingerprint','同指纹重复观测'), ($1,$3,'system','member','fingerprint','同指纹重复观测')`,
		caseID, root, duplicateID); err != nil {
		return err
	}
	a, b := normalizePair(root, duplicateID)
	if _, err := tx.Exec(`INSERT INTO finding_case_relations(case_id, finding_a, finding_b, relation_kind, direction, confidence, rationale, source, created_by)
VALUES ($1,$2,$3,'fingerprint_duplicate','none',1,'同指纹重复观测','auto_fingerprint','system')
ON CONFLICT (case_id, finding_a, finding_b, relation_kind) DO NOTHING`, caseID, a, b); err != nil {
		return err
	}
	if err := insertGlobalFindingCaseEventTx(tx, caseID, taskID, "created", "system", map[string]any{
		"finding_ids": []int64{root, duplicateID}, "group_kind": CaseGroupDedup, "reason": "fingerprint_duplicate",
	}); err != nil {
		return err
	}
	return recomputeFindingCaseTx(tx, caseID)
}
