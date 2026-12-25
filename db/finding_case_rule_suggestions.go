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

// FindingCaseRuleAutoAcceptSettingKey toggles automatic acceptance of
// deterministic rule suggestions. AI suggestions are never auto-accepted.
const FindingCaseRuleAutoAcceptSettingKey = "finding_case_rule_auto_accept"

// Cursor keys of the two deterministic rule scans. They live in settings so
// the worker and a manual API run share the same fair rotation: each pass
// continues after the last group the previous pass handled and wraps to the
// newest group when it reaches the end of the ordering.
const (
	findingCaseRuleCursorKey          = "finding_case_rule_scan_cursor_v1"
	findingCaseCompositeRuleCursorKey = "finding_case_composite_rule_scan_cursor_v1"
)

// FindingCaseRuleCursor is the keyset position of the same-asset/vulnclass
// rule scan. Groups are ordered by (newest finding created_at, asset_ref_id,
// lower(vulnclass)) descending; a pass takes only groups strictly after this
// position.
type FindingCaseRuleCursor struct {
	MaxCreatedAt time.Time `json:"max_created_at"`
	AssetRefID   int64     `json:"asset_ref_id"`
	VulnClass    string    `json:"vulnclass,omitempty"`
}

// FindingCaseCompositeRuleCursor is the keyset position of the composite rule
// scan, ordered by (newest finding created_at, asset_ref_id) descending.
type FindingCaseCompositeRuleCursor struct {
	MaxCreatedAt time.Time `json:"max_created_at"`
	AssetRefID   int64     `json:"asset_ref_id"`
}

type FindingCaseRuleRunResult struct {
	Candidates   int `json:"candidates"`
	// Created / AutoAccepted cover the base (same-asset, same-vulnclass) rule
	// pass only. Composite suggestions are reported separately below and are
	// never auto-accepted.
	Created             int                             `json:"created"`
	AutoAccepted        int                             `json:"auto_accepted"`
	Expired             int                             `json:"expired"`
	Skipped             int                             `json:"skipped"`
	CursorWrapped       bool                            `json:"cursor_wrapped"`
	RuleCursor          *FindingCaseRuleCursor          `json:"rule_cursor,omitempty"`
	CompositeScanned    int                             `json:"composite_scanned"`
	CompositeCandidates int                             `json:"composite_candidates"`
	CompositeCreated    int                             `json:"composite_created"`
	CompositeSkipped    int                             `json:"composite_skipped"`
	CompositeWrapped    bool                            `json:"composite_wrapped"`
	CompositeCursor     *FindingCaseCompositeRuleCursor `json:"composite_cursor,omitempty"`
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

// withFindingCaseRuleScanLock serializes rule-scan passes (the background
// worker and a manual API run) so two passes cannot read the same cursor and
// produce overlapping windows. The session lock is pinned to one connection;
// the pass itself keeps using the pool.
func (d *DB) withFindingCaseRuleScanLock(fn func() error) error {
	ctx := context.Background()
	conn, err := d.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, "finding_case_rule_scan"); err != nil {
		return err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, "finding_case_rule_scan")
	}()
	return fn()
}

func (d *DB) loadFindingCaseRuleCursor() (*FindingCaseRuleCursor, error) {
	raw, ok, err := d.GetSetting(findingCaseRuleCursorKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var c FindingCaseRuleCursor
	if json.Unmarshal([]byte(raw), &c) != nil || c.AssetRefID <= 0 || c.MaxCreatedAt.IsZero() {
		return nil, nil // corrupt cursor: start again from the newest group
	}
	return &c, nil
}

func (d *DB) saveFindingCaseRuleCursor(c *FindingCaseRuleCursor) error {
	if c == nil {
		_, err := d.Exec(`DELETE FROM settings WHERE key=$1`, findingCaseRuleCursorKey)
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return d.SetSetting(findingCaseRuleCursorKey, string(raw))
}

func (d *DB) loadFindingCaseCompositeRuleCursor() (*FindingCaseCompositeRuleCursor, error) {
	raw, ok, err := d.GetSetting(findingCaseCompositeRuleCursorKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var c FindingCaseCompositeRuleCursor
	if json.Unmarshal([]byte(raw), &c) != nil || c.AssetRefID <= 0 || c.MaxCreatedAt.IsZero() {
		return nil, nil
	}
	return &c, nil
}

func (d *DB) saveFindingCaseCompositeRuleCursor(c *FindingCaseCompositeRuleCursor) error {
	if c == nil {
		_, err := d.Exec(`DELETE FROM settings WHERE key=$1`, findingCaseCompositeRuleCursorKey)
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return d.SetSetting(findingCaseCompositeRuleCursorKey, string(raw))
}

// RunFindingCaseRuleSuggestions scans deterministic merge candidates (same
// vulnclass on the same asset reference) and records pending rule suggestions.
// Rejected or expired suggestions with the same input digest are not re-raised
// (CreateFindingCaseSuggestion returns the existing row).
//
// Both scans rotate through their full candidate ordering with a persisted
// keyset cursor: a pass handles at most limit groups after the previous
// position and wraps to the newest group at the end. Fixed head groups (for
// example pending/rejected suggestions that stay in the window forever) can
// therefore no longer starve older candidates.
func (d *DB) RunFindingCaseRuleSuggestions(limit int) (*FindingCaseRuleRunResult, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	autoAccept, err := d.FindingCaseRuleAutoAccept()
	if err != nil {
		return nil, err
	}
	res := &FindingCaseRuleRunResult{}
	err = d.withFindingCaseRuleScanLock(func() error {
		var maxIDBefore int64
		if err := d.QueryRow(`SELECT COALESCE(MAX(id),0) FROM finding_case_suggestions`).Scan(&maxIDBefore); err != nil {
			return err
		}
		if err := d.runFindingCaseBaseRulePass(res, limit, autoAccept, maxIDBefore); err != nil {
			return err
		}
		return d.runFindingCaseCompositeRulePass(res, maxIDBefore, limit)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

type findingCaseRuleCandidate struct {
	assetRefID int64
	vulnclass  string
	ids        []int64
	sortTS     time.Time
}

// queryFindingCaseRuleCandidates returns the next window of groups after
// cursor (nil: from the newest group). The ordering is
// (MAX(f.created_at), asset_ref_id, lower(vulnclass)) descending, so the
// traversal is stable even when several groups share the same timestamp.
func (d *DB) queryFindingCaseRuleCandidates(cursor *FindingCaseRuleCursor, limit int) ([]findingCaseRuleCandidate, error) {
	var cursorTS any
	var cursorRef int64
	var cursorVuln string
	if cursor != nil {
		cursorTS = cursor.MaxCreatedAt
		cursorRef = cursor.AssetRefID
		cursorVuln = cursor.VulnClass
	}
	rows, err := d.Query(`SELECT fr.asset_ref_id, lower(f.vulnclass),
       array_to_json(array_agg(DISTINCT f.id ORDER BY f.id))::text,
       MAX(f.created_at)
FROM findings f
JOIN finding_asset_refs fr ON fr.finding_id = f.id
WHERE f.duplicate_of IS NULL
  AND COALESCE(f.dedup_bypass,false)=false
  AND lower(COALESCE(f.status,'pending')) NOT IN ('false_positive','ignored','duplicate')
  AND COALESCE(f.vulnclass,'') <> ''
GROUP BY fr.asset_ref_id, lower(f.vulnclass)
HAVING COUNT(DISTINCT f.id) >= 2
  AND ($2::timestamptz IS NULL
       OR MAX(f.created_at) < $2::timestamptz
       OR (MAX(f.created_at) = $2::timestamptz AND fr.asset_ref_id < $3::bigint)
       OR (MAX(f.created_at) = $2::timestamptz AND fr.asset_ref_id = $3::bigint AND lower(f.vulnclass) < $4::text))
ORDER BY MAX(f.created_at) DESC, fr.asset_ref_id DESC, lower(f.vulnclass) DESC
LIMIT $1`, limit, cursorTS, cursorRef, cursorVuln)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []findingCaseRuleCandidate
	for rows.Next() {
		var c findingCaseRuleCandidate
		var idsText string
		if err := rows.Scan(&c.assetRefID, &c.vulnclass, &idsText, &c.sortTS); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(idsText), &c.ids); err != nil {
			return nil, err
		}
		if len(c.ids) >= 2 {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// runFindingCaseBaseRulePass handles the next window of same-asset/vulnclass
// groups. An existing cursor that has reached the end wraps to the newest
// group, so every candidate is revisited in bounded passes.
func (d *DB) runFindingCaseBaseRulePass(res *FindingCaseRuleRunResult, limit int, autoAccept bool, maxIDBefore int64) error {
	cursor, err := d.loadFindingCaseRuleCursor()
	if err != nil {
		return err
	}
	candidates, err := d.queryFindingCaseRuleCandidates(cursor, limit)
	if err != nil {
		return err
	}
	if len(candidates) == 0 && cursor != nil {
		candidates, err = d.queryFindingCaseRuleCandidates(nil, limit)
		if err != nil {
			return err
		}
		res.CursorWrapped = true
	}
	res.Candidates = len(candidates)
	for _, c := range candidates {
		sg, created, err := d.processFindingCaseRuleCandidate(c, maxIDBefore)
		if err != nil {
			return err
		}
		if sg == nil {
			res.Skipped++
			continue
		}
		if created {
			res.Created++
		} else {
			res.Skipped++
		}
		// Auto-accept only a deterministic base rule row: a pending rule row
		// from an earlier pass (or one created now). A pre-existing AI row (or
		// any different proposal) must never be accepted without a human, even
		// if it shares finding IDs.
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
	var next *FindingCaseRuleCursor
	if len(candidates) > 0 {
		last := candidates[len(candidates)-1]
		next = &FindingCaseRuleCursor{MaxCreatedAt: last.sortTS, AssetRefID: last.assetRefID, VulnClass: last.vulnclass}
	}
	if err := d.saveFindingCaseRuleCursor(next); err != nil {
		return err
	}
	res.RuleCursor = next
	return nil
}

// processFindingCaseRuleCandidate turns one group into at most one suggestion.
// It looks at every member of the group (never just the first six), proposes
// all standalone members, and merges them into the group's single existing
// case when there is one. A group whose members all belong to cases, or that
// spans several cases, produces nothing. sg is nil when nothing is proposed;
// created reports whether this pass inserted a new suggestion row.
func (d *DB) processFindingCaseRuleCandidate(c findingCaseRuleCandidate, maxIDBefore int64) (*FindingCaseSuggestion, bool, error) {
	memberCases, err := d.findingMemberCaseMap(c.ids)
	if err != nil {
		return nil, false, err
	}
	var standalone []int64
	caseSet := map[int64]bool{}
	for _, id := range c.ids {
		if cid, ok := memberCases[id]; ok {
			caseSet[cid] = true
		} else {
			standalone = append(standalone, id)
		}
	}
	if len(standalone) == 0 || len(caseSet) > 1 {
		return nil, false, nil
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
				return nil, false, nil
			}
			return nil, false, err
		}
		others = append(others, anchor)
		others = append(others, standalone[1:]...)
	} else {
		others = append(others, standalone[1:]...)
	}
	if len(others) == 0 {
		return nil, false, nil
	}
	allIDs := append([]int64{standalone[0]}, others...)
	keys, err := findingCompanyKeysQ(d, allIDs)
	if err != nil {
		return nil, false, err
	}
	first := keys[standalone[0]]
	if strings.HasPrefix(first, "multi:") {
		return nil, false, nil
	}
	for _, id := range others {
		if strings.HasPrefix(keys[id], "multi:") || keys[id] != first {
			return nil, false, nil
		}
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
			return nil, false, nil
		}
		return nil, false, err
	}
	// CreateFindingCaseSuggestion returns the existing row when the same input
	// digest was already recorded (pending, rejected or expired); only rows
	// inserted by this pass count as created.
	return sg, sg.ID > maxIDBefore, nil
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
