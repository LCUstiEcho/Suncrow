package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// resetFindingCaseRuleScanCursors clears both rule-scan cursors for the test
// and restores the previous values afterwards. The cursors are global settings
// shared with the background worker, so a test that asserts the first window
// must start from the top of the ordering.
func resetFindingCaseRuleScanCursors(t *testing.T, d *DB) {
	t.Helper()
	for _, key := range []string{findingCaseRuleCursorKey, findingCaseCompositeRuleCursorKey} {
		prev, ok, err := d.GetSetting(key)
		if err != nil {
			t.Fatal(err)
		}
		k := key
		t.Cleanup(func() {
			if ok {
				_ = d.SetSetting(k, prev)
			} else {
				_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, k)
			}
		})
		if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, key); err != nil {
			t.Fatal(err)
		}
	}
}

func setFindingCaseRuleAutoAcceptForTest(t *testing.T, d *DB, enabled bool) {
	t.Helper()
	prev, err := d.FindingCaseRuleAutoAccept()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetFindingCaseRuleAutoAccept(enabled); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.SetFindingCaseRuleAutoAccept(prev) })
}

// A group may hold more than six findings. The first six being grouped must
// not hide the seventh and eighth: the rule scan looks at every standalone
// member and proposes merging the tail into the existing case.
func TestFindingCaseRuleTailMembersNotStarved(t *testing.T) {
	d := newFindingCaseTestDB(t)
	resetFindingCaseRuleScanCursors(t, d)
	setFindingCaseRuleAutoAcceptForTest(t, d, false)
	_, _, task, refID := phase3IssueFixture(t, d, "rule-tail")
	stamp := time.Now().UnixNano()
	vuln := fmt.Sprintf("tail-vuln-%d", stamp)
	ids := make([]int64, 0, 8)
	for i := 0; i < 8; i++ {
		id, err := d.AddFinding(task.ID, 0, vuln, fmt.Sprintf("tail finding %d", i), SeverityHigh,
			"summary", fmt.Sprintf("tail-evidence-%d-%d", stamp, i), "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
		if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, refID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	var relations []FindingCaseRelationInput
	for _, id := range ids[1:6] {
		relations = append(relations, FindingCaseRelationInput{FindingA: ids[0], FindingB: id, RelationKind: CaseRelationSameRootCause})
	}
	c, err := d.CreateGlobalFindingCase("tester", "", "", ids[:6], relations)
	if err != nil {
		t.Fatalf("group the first six findings: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, c.ID) })

	if _, err := d.RunFindingCaseRuleSuggestions(50); err != nil {
		t.Fatalf("rule pass: %v", err)
	}
	var sgID int64
	if err := d.QueryRow(`SELECT id FROM finding_case_suggestions
WHERE source='rule' AND state='pending' AND relation_kind=$1 AND finding_id=$2 AND target_case_id=$3`,
		CaseRelationSameRootCause, ids[6], c.ID).Scan(&sgID); err != nil {
		t.Fatalf("no suggestion for the 7th/8th finding: %v", err)
	}
	if _, err := d.DecideFindingCaseSuggestion(sgID, true, "tester", "merge the tail members"); err != nil {
		t.Fatalf("accept tail suggestion: %v", err)
	}
	if got, err := d.FindingCaseIDForFinding(ids[7]); err != nil || got != c.ID {
		t.Fatalf("8th finding not merged into case %d: got %d err=%v", c.ID, got, err)
	}
}

func TestFindingCaseRuleCursorRotatesThroughOldestGroups(t *testing.T) {
	d := newFindingCaseTestDB(t)
	resetFindingCaseRuleScanCursors(t, d)
	setFindingCaseRuleAutoAcceptForTest(t, d, false)
	_, _, task, refID := phase3IssueFixture(t, d, "rule-cursor")
	stamp := time.Now().UnixNano()
	const groups = 60
	// Future timestamps keep these groups at the top of the global ordering so
	// the windows below are deterministic on a shared test database.
	base := time.Now().Add(time.Hour)
	ids := make([][2]int64, groups)
	vulns := make([]string, groups)
	allIDs := make([]int64, 0, groups*2)
	for g := 0; g < groups; g++ {
		vuln := fmt.Sprintf("cursor-fair-%d-%02d", stamp, g)
		vulns[g] = vuln
		ts := base.Add(time.Duration(g) * time.Second)
		for k := 0; k < 2; k++ {
			id, err := d.AddFinding(task.ID, 0, vuln, fmt.Sprintf("cursor finding %d-%d", g, k), SeverityHigh,
				"summary", fmt.Sprintf("cursor-evidence-%d-%d-%d", stamp, g, k), "worker", nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
			if _, err := d.Exec(`UPDATE findings SET created_at=$2 WHERE id=$1`, id, ts); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, refID); err != nil {
				t.Fatal(err)
			}
			ids[g][k] = id
			allIDs = append(allIDs, id)
		}
	}
	// The 50 newest groups already have a rejected suggestion: they keep
	// satisfying the HAVING clause but must not keep the window to themselves.
	for g := 10; g < groups; g++ {
		v := vulns[g]
		rationale := normalizeCaseText(fmt.Sprintf("Rule same_asset_vulnclass: vulnclass %s appears on asset_ref #%d", v, refID), findingCaseMaxNote)
		chain, err := json.Marshal([]map[string]any{{"rule": "same_asset_vulnclass", "asset_ref_id": refID, "vulnclass": v}})
		if err != nil {
			t.Fatal(err)
		}
		sg, err := d.CreateFindingCaseSuggestion("rule", SuggestionActionMerge, ids[g][0], []int64{ids[g][1]}, 0,
			CaseRelationSameRootCause, rationale, 0.6, chain, "", "", CaseGroupSameRootCause, "", 0)
		if err != nil {
			t.Fatalf("seed rejected suggestion %d: %v", g, err)
		}
		if _, err := d.DecideFindingCaseSuggestion(sg.ID, false, "tester", "already reviewed"); err != nil {
			t.Fatalf("reject suggestion %d: %v", g, err)
		}
	}
	countRule := func() int {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM finding_case_suggestions
WHERE source='rule' AND relation_kind=$1 AND finding_id = ANY($2::bigint[])`,
			CaseRelationSameRootCause, allIDs).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := countRule(); got != 50 {
		t.Fatalf("seeded suggestions = %d, want 50", got)
	}

	// Pass 1: the newest 50 groups are already rejected and dedup to no new row.
	res1, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatal(err)
	}
	if res1.CursorWrapped {
		t.Fatal("first pass wrapped with 60 groups present")
	}
	if got := countRule(); got != 50 {
		t.Fatalf("first pass created suggestions for already-rejected groups: %d", got)
	}

	// Pass 2 continues strictly after the cursor: the 10 oldest groups are
	// processed instead of the same 50 head groups again.
	res2, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatal(err)
	}
	if res2.CursorWrapped {
		t.Fatal("second pass wrapped before visiting the remaining groups")
	}
	if got := countRule(); got != 60 {
		t.Fatalf("after the second pass suggestions = %d, want 60 (tail groups processed)", got)
	}
	var oldestState string
	if err := d.QueryRow(`SELECT state FROM finding_case_suggestions
WHERE source='rule' AND relation_kind=$1 AND finding_id=$2`, CaseRelationSameRootCause, ids[0][0]).Scan(&oldestState); err != nil {
		t.Fatalf("oldest group has no suggestion after cursor rotation: %v", err)
	}
	if oldestState != SuggestionStatePending {
		t.Fatalf("oldest group suggestion state = %q, want pending", oldestState)
	}

	// Bounded passes eventually wrap to the newest group without duplicating
	// any suggestion.
	wrapped := false
	for i := 0; i < 20 && !wrapped; i++ {
		res, err := d.RunFindingCaseRuleSuggestions(50)
		if err != nil {
			t.Fatal(err)
		}
		wrapped = res.CursorWrapped
	}
	if !wrapped {
		t.Fatal("rule cursor never wrapped to the newest group")
	}
	if got := countRule(); got != 60 {
		t.Fatalf("suggestions after wrap = %d, want 60 (no duplicates)", got)
	}
}

func TestFindingCaseCompositeRuleCursorRotatesThroughOldestRefs(t *testing.T) {
	d := newFindingCaseTestDB(t)
	resetFindingCaseRuleScanCursors(t, d)
	setFindingCaseRuleAutoAcceptForTest(t, d, false)
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("rule-comp-cursor-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	task := newFindingCaseTask(t, d, TaskModeGoal)
	const groups = 60
	base := time.Now().Add(2 * time.Hour)
	enabler := make([]int64, groups)
	impact := make([]int64, groups)
	allIDs := make([]int64, 0, groups*2)
	for g := 0; g < groups; g++ {
		refID := assetPlaneTestRef(t, d, scope.ID, "external", "test_ref", fmt.Sprintf("rule-comp-cursor-%d-%d", stamp, g), fmt.Sprintf("Rule Comp %d", g))
		ts := base.Add(time.Duration(g) * time.Second)
		mk := func(vuln, role string) int64 {
			id, err := d.AddFinding(task.ID, 0, vuln, fmt.Sprintf("composite %s %d", role, g), SeverityMedium,
				"summary", fmt.Sprintf("comp-evidence-%d-%d-%s", stamp, g, role), "worker", nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = d.DeleteFinding(id) })
			if _, err := d.Exec(`UPDATE findings SET created_at=$2 WHERE id=$1`, id, ts); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(`INSERT INTO finding_asset_refs(finding_id, asset_ref_id, source_kind) VALUES ($1,$2,'test')`, id, refID); err != nil {
				t.Fatal(err)
			}
			return id
		}
		enabler[g] = mk(fmt.Sprintf("information_disclosure cursor %d-%d", stamp, g), "enabler")
		impact[g] = mk(fmt.Sprintf("remote code execution cursor %d-%d", stamp, g), "impact")
		allIDs = append(allIDs, enabler[g], impact[g])
	}
	countComposite := func(ids ...int64) int {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM finding_case_suggestions
WHERE source='rule' AND relation_kind=$1 AND finding_id = ANY($2::bigint[])`,
			CaseRelationComposite, ids).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	res1, err := d.RunFindingCaseRuleSuggestions(50)
	if err != nil {
		t.Fatal(err)
	}
	if res1.CompositeScanned != 50 || res1.CompositeCreated != 50 {
		t.Fatalf("first composite pass scanned=%d created=%d, want 50/50", res1.CompositeScanned, res1.CompositeCreated)
	}
	// Composite creation is reported only in CompositeCreated; the base-rule
	// Created / AutoAccepted counters must not absorb it (§5.31).
	if res1.Created != 0 || res1.AutoAccepted != 0 {
		t.Fatalf("composite pass leaked into base-rule counters: created=%d auto_accepted=%d", res1.Created, res1.AutoAccepted)
	}
	if got := countComposite(impact[0], enabler[0]); got != 0 {
		t.Fatalf("oldest composite ref was handled before its turn: %d", got)
	}

	// The second pass continues past the head: all 10 remaining refs, including
	// the oldest one, get their suggestion.
	if _, err := d.RunFindingCaseRuleSuggestions(50); err != nil {
		t.Fatal(err)
	}
	if got := countComposite(impact[0], enabler[0]); got != 1 {
		t.Fatalf("oldest composite ref suggestion count = %d, want 1", got)
	}
	if got := countComposite(allIDs...); got != 60 {
		t.Fatalf("composite suggestions for the test refs = %d, want 60", got)
	}

	wrapped := false
	for i := 0; i < 20 && !wrapped; i++ {
		res, err := d.RunFindingCaseRuleSuggestions(50)
		if err != nil {
			t.Fatal(err)
		}
		wrapped = res.CompositeWrapped
	}
	if !wrapped {
		t.Fatal("composite cursor never wrapped to the newest ref")
	}
	if got := countComposite(allIDs...); got != 60 {
		t.Fatalf("composite suggestions after wrap = %d, want 60 (no duplicates)", got)
	}
}
