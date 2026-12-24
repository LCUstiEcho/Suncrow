package db

import (
	"strconv"
	"testing"
)

func TestGlobalFindingCaseListFiltersAndStats(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "list1")
	f2 := addCaseTestFinding(t, d, task.ID, "list2")
	f3 := addCaseTestFinding(t, d, task.ID, "list3")
	f4 := addCaseTestFinding(t, d, task.ID, "list4")

	c1, err := d.CreateGlobalFindingCase("alice", "Alpha issue", "first", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatalf("create c1: %v", err)
	}
	c2, err := d.CreateGlobalFindingCase("alice", "Beta issue", "second", []int64{f3, f4}, []FindingCaseRelationInput{
		{FindingA: f3, FindingB: f4, RelationKind: CaseRelationComposite, Rationale: "chain step"},
	})
	if err != nil {
		t.Fatalf("create c2: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM finding_cases WHERE id = ANY($1::bigint[])`, []int64{c1.ID, c2.ID})
	})
	if _, err := d.Exec(`UPDATE finding_cases SET severity='critical' WHERE id=$1`, c1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE finding_cases SET severity='low' WHERE id=$1`, c2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET verification_status='verified', status='confirmed', vulnclass='filter-vulnclass' WHERE id=$1`, f2); err != nil {
		t.Fatal(err)
	}

	list, total, err := d.ListFindingCasesGlobalFiltered(FindingCaseListFilter{State: "active", Query: "Alpha"})
	if err != nil {
		t.Fatalf("filtered list: %v", err)
	}
	if total != 1 || len(list) != 1 || list[0].ID != c1.ID {
		t.Fatalf("query filter total=%d items=%d", total, len(list))
	}
	if len(list[0].Members) != 2 || len(list[0].Relations) != 1 {
		t.Fatalf("batch summary members=%d relations=%d", len(list[0].Members), len(list[0].Relations))
	}
	unfiltered, _, err := d.ListFindingCasesGlobalFiltered(FindingCaseListFilter{State: "active", Limit: 200})
	if err != nil {
		t.Fatalf("unfiltered list: %v", err)
	}
	for _, c := range unfiltered {
		if c.ID == c1.ID && (c.MatchedMemberCount != 2 || c.MatchedObservationCount != 2) {
			t.Fatalf("unfiltered matched counts=%d/%d, want 2/2", c.MatchedMemberCount, c.MatchedObservationCount)
		}
	}

	byMember, _, err := d.ListFindingCasesGlobalFiltered(FindingCaseListFilter{State: "active", Query: "list1"})
	if err != nil {
		t.Fatalf("member query filter: %v", err)
	}
	if len(byMember) != 1 || byMember[0].ID != c1.ID || byMember[0].MatchedMemberCount != 1 {
		t.Fatalf("member query matched=%d items=%d", byMember[0].MatchedMemberCount, len(byMember))
	}

	findCase := func(items []*FindingCase, id int64) *FindingCase {
		for _, item := range items {
			if item.ID == id {
				return item
			}
		}
		return nil
	}
	for _, tc := range []struct {
		name   string
		filter FindingCaseListFilter
	}{
		{"verification", FindingCaseListFilter{State: "active", VerificationStatus: "verified"}},
		{"vulnclass", FindingCaseListFilter{State: "active", VulnClass: "filter-vulnclass"}},
		{"status", FindingCaseListFilter{State: "active", Status: "confirmed"}},
		{"task", FindingCaseListFilter{State: "active", TaskID: strconv.FormatInt(task.ID, 10)}},
	} {
		got, _, err := d.ListFindingCasesGlobalFiltered(tc.filter)
		if err != nil {
			t.Fatalf("%s filter: %v", tc.name, err)
		}
		c := findCase(got, c1.ID)
		if c == nil {
			t.Fatalf("%s filter did not return issue with matching member", tc.name)
		}
		wantMatched := 1
		if tc.name == "task" {
			wantMatched = 2
		}
		if c.MatchedMemberCount != wantMatched {
			t.Fatalf("%s filter matched=%d, want %d", tc.name, c.MatchedMemberCount, wantMatched)
		}
	}
	unassigned, _, err := d.ListFindingCasesGlobalFiltered(FindingCaseListFilter{State: "active", TaskID: FindingUnassignedTask})
	if err != nil {
		t.Fatalf("unassigned task filter: %v", err)
	}
	if findCase(unassigned, c1.ID) != nil {
		t.Fatalf("task-linked issue returned by unassigned task filter")
	}
	stFiltered, err := d.FindingCaseGlobalStatsFiltered(FindingCaseListFilter{VulnClass: "filter-vulnclass"})
	if err != nil {
		t.Fatalf("vulnclass stats: %v", err)
	}
	if stFiltered.GroupedIssueCount != 1 || stFiltered.StandaloneIssueCount != 0 {
		t.Fatalf("vulnclass stats did not count the matching issue: %+v", stFiltered)
	}

	byKind, _, err := d.ListFindingCasesGlobalFiltered(FindingCaseListFilter{State: "active", GroupKind: CaseGroupComposite})
	if err != nil {
		t.Fatalf("group kind filter: %v", err)
	}
	for _, c := range byKind {
		if c.ID == c1.ID {
			t.Fatalf("same_root_cause issue leaked into composite filter")
		}
	}
	if len(byKind) == 0 || byKind[0].ID != c2.ID {
		t.Fatalf("composite filter did not return newest composite issue")
	}

	bySev, _, err := d.ListFindingCasesGlobalFiltered(FindingCaseListFilter{State: "active", Severity: "critical", Query: "Alpha"})
	if err != nil || len(bySev) != 1 || bySev[0].ID != c1.ID {
		t.Fatalf("severity filter err=%v items=%d", err, len(bySev))
	}

	sorted, _, err := d.ListFindingCasesGlobalFiltered(FindingCaseListFilter{State: "active", Sort: "members", Limit: 10})
	if err != nil || len(sorted) == 0 {
		t.Fatalf("sort by members err=%v items=%d", err, len(sorted))
	}

	st, err := d.FindingCaseGlobalStatsFiltered(FindingCaseListFilter{Query: "Alpha"})
	if err != nil {
		t.Fatalf("filtered stats: %v", err)
	}
	if st.GroupedIssueCount != 1 || st.ObservationCount != 2 || st.IssueCount != st.GroupedIssueCount+st.StandaloneIssueCount {
		t.Fatalf("unexpected filtered stats: %+v", st)
	}
	if st.BySeverity["critical"] != 1 {
		t.Fatalf("by_severity=%v, want critical=1", st.BySeverity)
	}
	all, err := d.FindingCaseGlobalStats()
	if err != nil {
		t.Fatalf("global stats: %v", err)
	}
	if all.IssueCount != all.GroupedIssueCount+all.StandaloneIssueCount || all.ObservationCount < all.UniqueObservationCount {
		t.Fatalf("inconsistent global stats: %+v", all)
	}
}

func TestGlobalFindingCaseReportClaimAndRetry(t *testing.T) {
	d := newFindingCaseTestDB(t)
	task := newFindingCaseTask(t, d, TaskModeGoal)
	f1 := addCaseTestFinding(t, d, task.ID, "claim1")
	f2 := addCaseTestFinding(t, d, task.ID, "claim2")
	c, err := d.CreateGlobalFindingCase("alice", "Claim issue", "", []int64{f1, f2}, []FindingCaseRelationInput{
		{FindingA: f1, FindingB: f2, RelationKind: CaseRelationSameRootCause},
	})
	if err != nil {
		t.Fatalf("create case: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM finding_cases WHERE id=$1`, c.ID)
	})

	if err := d.QueueFindingCaseReport(c.ID); err != nil {
		t.Fatalf("queue report: %v", err)
	}
	// Claim picks the oldest updated_at first; pin our case to the front so
	// unrelated queued rows in the shared test database cannot win the race.
	if _, err := d.Exec(`UPDATE finding_cases SET updated_at = TIMESTAMPTZ '2000-01-01' WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := d.ClaimFindingCaseReportJob("tok-1", 600)
	if err != nil {
		t.Fatalf("claim report job: %v", err)
	}
	if claimed != c.ID {
		t.Fatalf("claimed case=%d, want %d", claimed, c.ID)
	}
	got, err := d.GetFindingCaseByID(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReportStatus != ReportStatusGenerating {
		t.Fatalf("report_status=%q, want generating", got.ReportStatus)
	}

	if err := d.FailFindingCaseReportGeneration(c.ID, "tok-1", "boom"); err != nil {
		t.Fatalf("fail generation: %v", err)
	}
	got, _ = d.GetFindingCaseByID(c.ID)
	if got.ReportStatus != ReportStatusFailed {
		t.Fatalf("report_status=%q, want failed", got.ReportStatus)
	}
	// Backoff: a fresh failure is not immediately claimable.
	if id, err := d.ClaimFindingCaseReportJob("tok-2", 600); err != nil {
		t.Fatalf("claim during backoff: %v", err)
	} else if id == c.ID {
		t.Fatalf("case claimed again before backoff elapsed")
	}
	if _, err := d.Exec(`UPDATE finding_cases SET report_last_attempt_at = now() - interval '5 minutes' WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE finding_cases SET updated_at = TIMESTAMPTZ '2000-01-01' WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err = d.ClaimFindingCaseReportJob("tok-2", 600)
	if err != nil {
		t.Fatalf("claim after backoff: %v", err)
	}
	if claimed != c.ID {
		t.Fatalf("claimed after backoff=%d, want %d", claimed, c.ID)
	}
	// Lease expiry reclaims a stuck generation.
	if _, err := d.Exec(`UPDATE finding_cases SET report_generation_started_at = now() - interval '10 minutes' WHERE id=$1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := d.ReclaimStaleFindingCaseReports(60); err != nil {
		t.Fatalf("reclaim stale: %v", err)
	} else if n == 0 {
		t.Fatalf("reclaim stale affected 0 rows")
	}
	got, _ = d.GetFindingCaseByID(c.ID)
	if got.ReportStatus != ReportStatusFailed {
		t.Fatalf("report_status after reclaim=%q, want failed", got.ReportStatus)
	}
}
