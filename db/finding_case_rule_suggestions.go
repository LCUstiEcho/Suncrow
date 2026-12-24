package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// FindingCaseRuleAutoAcceptSettingKey toggles automatic acceptance of
// deterministic rule suggestions. AI suggestions are never auto-accepted.
const FindingCaseRuleAutoAcceptSettingKey = "finding_case_rule_auto_accept"

type FindingCaseRuleRunResult struct {
	Candidates          int `json:"candidates"`
	Created             int `json:"created"`
	AutoAccepted        int `json:"auto_accepted"`
	Expired             int `json:"expired"`
	CompositeCandidates int `json:"composite_candidates"`
	CompositeCreated    int `json:"composite_created"`
}

func (d *DB) FindingCaseRuleAutoAccept() (bool, error) {
	v, ok, err := d.GetSetting(FindingCaseRuleAutoAcceptSettingKey)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes":
		return true, nil
	}
	return false, nil
}

func (d *DB) SetFindingCaseRuleAutoAccept(enabled bool) error {
	value := "0"
	if enabled {
		value = "1"
	}
	return d.SetSetting(FindingCaseRuleAutoAcceptSettingKey, value)
}

// RunFindingCaseRuleSuggestions scans deterministic merge candidates (same
// vulnclass on the same asset reference) and records pending rule suggestions.
// Rejected or expired suggestions with the same input digest are not re-raised
// (CreateFindingCaseSuggestion returns the existing row).
func (d *DB) RunFindingCaseRuleSuggestions(limit int) (*FindingCaseRuleRunResult, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	autoAccept, err := d.FindingCaseRuleAutoAccept()
	if err != nil {
		return nil, err
	}
	res := &FindingCaseRuleRunResult{}
	rows, err := d.Query(`SELECT fr.asset_ref_id, lower(f.vulnclass),
       array_to_json(array_agg(DISTINCT f.id ORDER BY f.id))::text
FROM findings f
JOIN finding_asset_refs fr ON fr.finding_id = f.id
WHERE f.duplicate_of IS NULL
  AND COALESCE(f.dedup_bypass,false)=false
  AND lower(COALESCE(f.status,'pending')) NOT IN ('false_positive','ignored','duplicate')
  AND COALESCE(f.vulnclass,'') <> ''
GROUP BY fr.asset_ref_id, lower(f.vulnclass)
HAVING COUNT(DISTINCT f.id) >= 2
ORDER BY MAX(f.created_at) DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		assetRefID int64
		vulnclass  string
		ids        []int64
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		var idsText string
		if err := rows.Scan(&c.assetRefID, &c.vulnclass, &idsText); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal([]byte(idsText), &c.ids); err != nil {
			rows.Close()
			return nil, err
		}
		if len(c.ids) >= 2 {
			candidates = append(candidates, c)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	res.Candidates = len(candidates)

	var maxIDBefore int64
	if err := d.QueryRow(`SELECT COALESCE(MAX(id),0) FROM finding_case_suggestions`).Scan(&maxIDBefore); err != nil {
		return nil, err
	}
	for _, c := range candidates {
		ids := c.ids
		if len(ids) > 6 {
			ids = ids[:6]
		}
		memberCases, err := d.findingMemberCaseMap(ids)
		if err != nil {
			return nil, err
		}
		var standalone []int64
		caseSet := map[int64]bool{}
		for _, id := range ids {
			if cid, ok := memberCases[id]; ok {
				caseSet[cid] = true
			} else {
				standalone = append(standalone, id)
			}
		}
		if len(standalone) == 0 || len(caseSet) > 1 {
			continue
		}
		var targetCaseID int64
		var others []int64
		if len(caseSet) == 1 {
			for cid := range caseSet {
				targetCaseID = cid
			}
			anchor, err := d.findingCaseAnchor(targetCaseID)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrFindingCaseNotFound) {
					continue
				}
				return nil, err
			}
			others = append(others, anchor)
			others = append(others, standalone[1:]...)
		} else {
			others = append(others, standalone[1:]...)
		}
		if len(others) == 0 {
			continue
		}
		allIDs := append([]int64{standalone[0]}, others...)
		keys, err := findingCompanyKeysQ(d, allIDs)
		if err != nil {
			return nil, err
		}
		first := keys[standalone[0]]
		if strings.HasPrefix(first, "multi:") {
			continue
		}
		consistent := true
		for _, id := range others {
			if strings.HasPrefix(keys[id], "multi:") || keys[id] != first {
				consistent = false
				break
			}
		}
		if !consistent {
			continue
		}
		rationale := normalizeCaseText(fmt.Sprintf("Rule same_asset_vulnclass: vulnclass %s appears on asset_ref #%d", c.vulnclass, c.assetRefID), findingCaseMaxNote)
		chain, _ := json.Marshal([]map[string]any{{
			"rule":         "same_asset_vulnclass",
			"asset_ref_id": c.assetRefID,
			"vulnclass":    c.vulnclass,
		}})
		sg, err := d.CreateFindingCaseSuggestion("rule", SuggestionActionMerge, standalone[0], others, targetCaseID,
			CaseRelationSameRootCause, rationale, 0.6, chain, "", "", CaseGroupSameRootCause, "", 0)
		if err != nil {
			// Candidate became invalid between scan and insert (membership,
			// block or company scope changed); skip it without aborting the pass.
			if errors.Is(err, ErrFindingCaseConflict) || errors.Is(err, ErrFindingCaseInvalid) ||
				errors.Is(err, ErrFindingNotFound) {
				continue
			}
			return nil, err
		}
		// CreateFindingCaseSuggestion returns the existing row when the same
		// input digest was already recorded (pending, rejected or expired);
		// only rows inserted by this pass count as created.
		if sg.ID > maxIDBefore {
			res.Created++
		}
		// Auto-accept only the deterministic base rule row created by this
		// pass. A pre-existing AI row (or any different proposal) must never
		// be accepted without a human, even if it shares finding IDs.
		if autoAccept && sg.State == SuggestionStatePending && sg.Source == "rule" &&
			sg.RelationKind == CaseRelationSameRootCause && sg.ProposedGroupKind == CaseGroupSameRootCause {
			if _, err := d.DecideFindingCaseSuggestion(sg.ID, true, "rule-auto", "auto-accepted rule suggestion"); err != nil {
				_, _ = d.Exec(`UPDATE finding_case_suggestions SET state='expired', decided_by='rule-auto', decided_at=now(),
decision_reason=$2 WHERE id=$1 AND state='pending'`, sg.ID, normalizeCaseText(err.Error(), findingCaseMaxNote))
				res.Expired++
				continue
			}
			res.AutoAccepted++
		}
	}
	if err := d.runFindingCaseCompositeRulePass(res, maxIDBefore, limit); err != nil {
		return nil, err
	}
	return res, nil
}

func (d *DB) findingMemberCaseMap(ids []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	rows, err := d.Query(`SELECT finding_id, case_id FROM finding_case_members WHERE finding_id = ANY($1::bigint[])`, ids)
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

func (d *DB) findingCaseAnchor(caseID int64) (int64, error) {
	var primary sql.NullInt64
	err := d.QueryRow(`SELECT primary_finding_id, state FROM finding_cases WHERE id=$1`, caseID).Scan(&primary, new(string))
	if err != nil {
		return 0, err
	}
	if primary.Valid && primary.Int64 > 0 {
		return primary.Int64, nil
	}
	var anchor int64
	err = d.QueryRow(`SELECT finding_id FROM finding_case_members WHERE case_id=$1 ORDER BY finding_id LIMIT 1`, caseID).Scan(&anchor)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrFindingCaseNotFound
	}
	return anchor, err
}
