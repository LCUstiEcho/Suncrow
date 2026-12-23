package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// archiveFindingCaseSidecar is the format-4 companion of the archived
// findings table. It captures, inside the same REPEATABLE READ snapshot as the
// findings rows, which issues those observations belonged to and why.
//
// It is a record of intent, not of authority: on restore the sidecar is
// re-validated against current blocks, company scope, connectivity and
// membership before anything is re-attached. A dissolved or vanished issue is
// never resurrected; it turns into a pending suggestion instead.
type archiveFindingCaseSidecar struct {
	Version int                      `json:"version"`
	Cases   []archiveFindingCaseRef  `json:"cases"`
	Blocks  []archiveFindingBlockRef `json:"blocks"`
}

type archiveFindingCaseRef struct {
	CaseID        int64                 `json:"case_id"`
	GroupKind     string                `json:"group_kind"`
	SeverityMode  string                `json:"severity_mode"`
	Severity      string                `json:"severity"`
	ReportVersion int64                 `json:"report_version"`
	Members       []int64               `json:"members"`
	ArchivedIDs   []int64               `json:"archived_member_ids"`
	Relations     []FindingCaseRelation `json:"relations"`
}

type archiveFindingBlockRef struct {
	A      int64  `json:"a"`
	B      int64  `json:"b"`
	Reason string `json:"reason"`
}

// snapshotFindingCaseSidecarTx collects the issue sidecar of one task inside
// the caller's read-only snapshot transaction.
func (d *DB) snapshotFindingCaseSidecarTx(tx *sql.Tx, taskID int64) (json.RawMessage, error) {
	rows, err := tx.Query(`SELECT id FROM findings WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	var archivedIDs []int64
	inArchived := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		archivedIDs = append(archivedIDs, id)
		inArchived[id] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(archivedIDs) == 0 {
		return nil, nil
	}
	caseRows, err := tx.Query(`SELECT DISTINCT c.id FROM finding_cases c
JOIN finding_case_members m ON m.case_id = c.id
WHERE m.finding_id = ANY($1::bigint[]) AND c.state='active'
ORDER BY c.id`, archivedIDs)
	if err != nil {
		return nil, err
	}
	var caseIDs []int64
	for caseRows.Next() {
		var id int64
		if err := caseRows.Scan(&id); err != nil {
			caseRows.Close()
			return nil, err
		}
		caseIDs = append(caseIDs, id)
	}
	if err := caseRows.Err(); err != nil {
		caseRows.Close()
		return nil, err
	}
	caseRows.Close()
	sidecar := archiveFindingCaseSidecar{Version: 1}
	allMembers := map[int64]bool{}
	for _, caseID := range caseIDs {
		ref := archiveFindingCaseRef{CaseID: caseID}
		if err := tx.QueryRow(`SELECT COALESCE(group_kind,'legacy'), COALESCE(severity_mode,'derived_max'),
       COALESCE(severity,''), COALESCE(report_version,0)
FROM finding_cases WHERE id=$1`, caseID).Scan(&ref.GroupKind, &ref.SeverityMode, &ref.Severity, &ref.ReportVersion); err != nil {
			return nil, err
		}
		members, err := caseMembersTx(tx, caseID)
		if err != nil {
			return nil, err
		}
		ref.Members = members
		for _, id := range members {
			allMembers[id] = true
			if inArchived[id] {
				ref.ArchivedIDs = append(ref.ArchivedIDs, id)
			}
		}
		rels, err := loadCaseRelationsTx(tx, caseID)
		if err != nil {
			return nil, err
		}
		ref.Relations = rels
		sidecar.Cases = append(sidecar.Cases, ref)
	}
	if len(allMembers) > 0 {
		memberIDs := make([]int64, 0, len(allMembers))
		for id := range allMembers {
			memberIDs = append(memberIDs, id)
		}
		sort.Slice(memberIDs, func(i, j int) bool { return memberIDs[i] < memberIDs[j] })
		blockRows, err := tx.Query(`SELECT finding_a, finding_b, COALESCE(reason,'')
FROM finding_case_blocks_global
WHERE finding_a = ANY($1::bigint[]) AND finding_b = ANY($1::bigint[])
ORDER BY finding_a, finding_b`, memberIDs)
		if err != nil {
			return nil, err
		}
		for blockRows.Next() {
			var b archiveFindingBlockRef
			if err := blockRows.Scan(&b.A, &b.B, &b.Reason); err != nil {
				blockRows.Close()
				return nil, err
			}
			sidecar.Blocks = append(sidecar.Blocks, b)
		}
		if err := blockRows.Err(); err != nil {
			blockRows.Close()
			return nil, err
		}
		blockRows.Close()
	}
	raw, err := json.Marshal(sidecar)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// clearArchivedFindingIdentity strips observation-layer identity facts from
// archived finding rows before they are inserted. The archived dedup_key may
// now be owned by a promoted duplicate or a newer observation, and an archived
// duplicate_of may point at a row that no longer exists; restoration therefore
// rebuilds identity from `fingerprint` (plus the preserved dedup_bypass flag).
func clearArchivedFindingIdentity(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || rawRowCount(raw) == 0 {
		return raw, nil
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		row["dedup_key"] = json.RawMessage(`""`)
		row["duplicate_of"] = json.RawMessage(`null`)
	}
	return json.Marshal(rows)
}

// parseArchivedFindingIDs returns the finding ids carried by an archive's
// findings payload (ids are preserved on restore, never remapped).
func parseArchivedFindingIDs(raw json.RawMessage) ([]int64, error) {
	if len(raw) == 0 || rawRowCount(raw) == 0 {
		return nil, nil
	}
	var rows []struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.ID > 0 {
			ids = append(ids, row.ID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// rebuildRestoredFindingIdentities re-enters restored findings into the live
// fingerprint identity layer. Rows are processed in id order so the result is
// deterministic; a restored row becomes canonical when its fingerprint key is
// free, otherwise it becomes a duplicate pointing at the current holder.
func rebuildRestoredFindingIdentities(tx *sql.Tx, ids []int64) error {
	for _, id := range ids {
		var fingerprint, status string
		var bypass bool
		if err := tx.QueryRow(`SELECT COALESCE(fingerprint,''), COALESCE(dedup_bypass,false), COALESCE(status,'pending')
FROM findings WHERE id=$1`, id).Scan(&fingerprint, &bypass, &status); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if bypass || fingerprint == "" || dismissesFindingDedup(strings.ToLower(strings.TrimSpace(status))) {
			continue
		}
		if _, err := restoreFindingDedupKey(tx, id, fingerprint); err != nil {
			return err
		}
	}
	return nil
}

// restoreFindingCaseSidecarTx re-attaches restored observations to their
// original active issues where that is still valid, and otherwise records a
// pending merge suggestion instead of silently resurrecting an old issue.
func restoreFindingCaseSidecarTx(tx *sql.Tx, raw json.RawMessage, restoredIDs []int64) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var sidecar archiveFindingCaseSidecar
	if err := json.Unmarshal(raw, &sidecar); err != nil {
		return fmt.Errorf("decode issue sidecar: %w", err)
	}
	restoredSet := map[int64]bool{}
	for _, id := range restoredIDs {
		restoredSet[id] = true
	}
	for _, b := range sidecar.Blocks {
		if !restoredSet[b.A] && !restoredSet[b.B] {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO finding_case_blocks_global(finding_a, finding_b, reason, created_by)
SELECT $1, $2, $3, 'archive-restore'
WHERE EXISTS (SELECT 1 FROM findings WHERE id=$1) AND EXISTS (SELECT 1 FROM findings WHERE id=$2)
ON CONFLICT (finding_a, finding_b) DO NOTHING`, b.A, b.B, b.Reason); err != nil {
			return err
		}
	}
	for _, c := range sidecar.Cases {
		if err := restoreArchivedCaseMembersTx(tx, c, restoredSet); err != nil {
			return err
		}
	}
	return nil
}

func restoreArchivedCaseMembersTx(tx *sql.Tx, c archiveFindingCaseRef, restoredSet map[int64]bool) error {
	var pending []int64
	for _, id := range c.ArchivedIDs {
		if !restoredSet[id] {
			continue
		}
		// A finding marked dedup_bypass was explicitly forced independent
		// (for example after a detach). Restoring the archive keeps that
		// decision: never auto re-attach it and never queue a merge suggestion.
		var bypass bool
		if err := tx.QueryRow(`SELECT COALESCE(dedup_bypass,false) FROM findings WHERE id=$1`, id).Scan(&bypass); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if bypass {
			continue
		}
		var existingCase int64
		err := tx.QueryRow(`SELECT case_id FROM finding_case_members WHERE finding_id=$1`, id).Scan(&existingCase)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		pending = append(pending, id)
	}
	if len(pending) == 0 {
		return nil
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i] < pending[j] })
	var state string
	err := tx.QueryRow(`SELECT state FROM finding_cases WHERE id=$1`, c.CaseID).Scan(&state)
	active := err == nil && state == FindingCaseActive
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !active {
		for _, id := range pending {
			if err := suggestRestoreFindingCaseTx(tx, id, c, restoredSet); err != nil {
				return err
			}
		}
		return nil
	}
	if err := lockFindingIssueTx(tx, c.CaseID); err != nil {
		return err
	}
	attached := false
	for {
		existing, err := caseMembersTx(tx, c.CaseID)
		if err != nil {
			return err
		}
		inCase := map[int64]bool{}
		for _, id := range existing {
			inCase[id] = true
		}
		if len(existing) == 0 {
			// The source issue was emptied by the archive (its members were
			// physically removed) but the recompute worker has not dissolved
			// it yet. Re-seed from a connected group of restored candidates.
			seed := restoreSeedForCase(c, pending)
			if seed == 0 {
				break
			}
			res, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,'archive-restore','member','restore','归档恢复') ON CONFLICT (finding_id) DO NOTHING`, c.CaseID, seed)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				break
			}
			attached = true
			var rest []int64
			for _, id := range pending {
				if id != seed {
					rest = append(rest, id)
				}
			}
			pending = rest
			continue
		}
		var still []int64
		progressed := false
		for _, id := range pending {
			if inCase[id] {
				continue
			}
			ok, err := tryAttachRestoredMemberTx(tx, c, id, existing)
			if err != nil {
				return err
			}
			if ok {
				attached = true
				progressed = true
			} else {
				still = append(still, id)
			}
		}
		pending = still
		if !progressed {
			break
		}
	}
	for _, id := range pending {
		if err := suggestRestoreFindingCaseTx(tx, id, c, restoredSet); err != nil {
			return err
		}
	}
	if attached {
		origin, err := caseOriginTaskTx(tx, c.CaseID)
		if err != nil {
			return err
		}
		if err := insertGlobalFindingCaseEventTx(tx, c.CaseID, origin, "archive_restored", "archive-restore", map[string]any{
			"restored_finding_ids": c.ArchivedIDs,
		}); err != nil {
			return err
		}
		if _, err := syncFingerprintProjectionTx(tx, c.CaseID); err != nil {
			return err
		}
		if err := recomputeFindingCaseTx(tx, c.CaseID); err != nil {
			return err
		}
	}
	return nil
}

// tryAttachRestoredMemberTx re-attaches one restored observation when it still
// connects to the issue through a recorded relation and passes the permanent
// block and company-scope checks.
func tryAttachRestoredMemberTx(tx *sql.Tx, c archiveFindingCaseRef, id int64, existing []int64) (bool, error) {
	inExisting := map[int64]bool{}
	for _, other := range existing {
		inExisting[other] = true
	}
	if inExisting[id] {
		return true, nil
	}
	for _, other := range existing {
		blocked, err := blockedPairsTx(tx, []int64{id, other})
		if err != nil {
			return false, err
		}
		if len(blocked) > 0 {
			return false, nil
		}
	}
	all := append(append([]int64{}, existing...), id)
	if err := validateCaseCompanyConsistencyTx(tx, all); err != nil {
		if errors.Is(err, ErrFindingCaseConflict) {
			return false, nil
		}
		return false, err
	}
	var edges []FindingCaseRelation
	for _, r := range c.Relations {
		if r.FindingA == id && inExisting[r.FindingB] {
			edges = append(edges, r)
		} else if r.FindingB == id && inExisting[r.FindingA] {
			edges = append(edges, r)
		}
	}
	if len(edges) == 0 {
		return false, nil
	}
	res, err := tx.Exec(`INSERT INTO finding_case_members(case_id, finding_id, added_by, role, match_kind, reason)
VALUES ($1,$2,'archive-restore','member',$3,'归档恢复')
ON CONFLICT (finding_id) DO NOTHING`, c.CaseID, id, edges[0].RelationKind)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	for _, r := range edges {
		a, b := r.FindingA, r.FindingB
		if _, err := tx.Exec(`INSERT INTO finding_case_relations(case_id, finding_a, finding_b, relation_kind, direction, confidence, rationale, source, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'archive-restore')
ON CONFLICT (case_id, finding_a, finding_b, relation_kind) DO NOTHING`,
			c.CaseID, a, b, r.RelationKind, r.Direction, r.Confidence, r.Rationale, r.Source); err != nil {
			return false, err
		}
	}
	return true, nil
}

// suggestRestoreFindingCaseTx records a pending merge suggestion for a
// restored observation that cannot be re-attached automatically (its old issue
// dissolved/vanished, or the current membership no longer validates it).
func suggestRestoreFindingCaseTx(tx *sql.Tx, findingID int64, c archiveFindingCaseRef, restoredSet map[int64]bool) error {
	var others []int64
	for _, other := range c.Members {
		if other == findingID {
			continue
		}
		var exists, bypass bool
		if err := tx.QueryRow(`SELECT TRUE, COALESCE(dedup_bypass,false) FROM findings WHERE id=$1`, other).Scan(&exists, &bypass); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if exists && !bypass {
			others = append(others, other)
		}
	}
	if len(others) == 0 {
		return nil
	}
	relationKind := CaseRelationSameRootCause
	for _, r := range c.Relations {
		if r.FindingA != findingID && r.FindingB != findingID {
			continue
		}
		if r.RelationKind == CaseRelationFingerprintDuplicate || r.RelationKind == CaseRelationLegacyManual {
			continue
		}
		relationKind = r.RelationKind
		break
	}
	digest, err := suggestionInputDigestTx(tx, SuggestionActionMerge, "rule", relationKind, c.GroupKind, "", findingID, others, 0)
	if err != nil {
		return err
	}
	var existing int64
	err = tx.QueryRow(`SELECT id FROM finding_case_suggestions
WHERE state='pending' AND action='merge' AND finding_id=$1 AND input_digest=$2 AND target_case_id IS NULL
LIMIT 1`, findingID, digest).Scan(&existing)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	rationale := fmt.Sprintf("归档恢复：原问题 #%d 已解散或当前校验不通过，确认后重新归并", c.CaseID)
	_, err = tx.Exec(`INSERT INTO finding_case_suggestions
(action, finding_id, other_finding_ids, proposed_group_kind, relation_kind, confidence, rationale, chain, source, input_digest)
VALUES ('merge',$1,$2,$3,$4,0.5,$5,'[]'::jsonb,'rule',$6)`,
		findingID, others, c.GroupKind, relationKind, rationale, digest)
	return err
}

// restoreSeedForCase picks the first member of the largest connected group of
// restored candidates (needs at least two members to seed an issue).
func restoreSeedForCase(c archiveFindingCaseRef, pending []int64) int64 {
	inPending := map[int64]bool{}
	for _, id := range pending {
		inPending[id] = true
	}
	var edges [][2]int64
	for _, r := range c.Relations {
		if inPending[r.FindingA] && inPending[r.FindingB] {
			edges = append(edges, [2]int64{r.FindingA, r.FindingB})
		}
	}
	comps := connectedComponents(pending, edges)
	var best []int64
	for _, comp := range comps {
		if len(comp) < 2 {
			continue
		}
		if best == nil || len(comp) > len(best) || (len(comp) == len(best) && comp[0] < best[0]) {
			best = comp
		}
	}
	if len(best) == 0 {
		return 0
	}
	return best[0]
}
