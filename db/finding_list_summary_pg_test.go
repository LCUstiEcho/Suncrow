package db

import (
	"fmt"
	"testing"
	"time"
)

func TestFindingSummaryPageKeepsTrafficAndDropsDetailReads(t *testing.T) {
	d, err := Open(scratchDSN(t, "finding_list_summary"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	vulnClass := fmt.Sprintf("__finding-summary-%d__", time.Now().UnixNano())
	findingID, err := d.AddFinding(0, 0, vulnClass, "Summary List Finding", "high",
		"short summary", "long evidence that is detail only", "tester", nil)
	if err != nil {
		t.Fatalf("add finding: %v", err)
	}
	if _, err := d.Exec(`UPDATE findings SET verification_note='detail note',
counterevidence='counter', confidence_rationale='reason', report='detail report'
WHERE id=$1`, findingID); err != nil {
		t.Fatalf("seed detail fields: %v", err)
	}
	for position := 0; position < 2; position++ {
		snapshotID := fmt.Sprintf("summary-test-%d-%d", findingID, position)
		if _, err := d.Exec(`INSERT INTO traffic_evidence_snapshots(
id, source_traffic_id, captured_at, url, method, status, content_type,
req_head, resp_head, req_hash, resp_hash, req_len, resp_len)
VALUES($1,$1,1,'https://example.test/','GET',200,'','','','hash','hash',0,0)`, snapshotID); err != nil {
			t.Fatalf("insert snapshot: %v", err)
		}
		if _, err := d.Exec(`INSERT INTO finding_traffic_bindings(finding_id, snapshot_id, position)
VALUES($1,$2,$3)`, findingID, snapshotID, position); err != nil {
			t.Fatalf("bind traffic: %v", err)
		}
	}

	page, total, err := d.ListFindingSummariesPage(FindingFilter{VulnClass: vulnClass}, 1, 20)
	if err != nil {
		t.Fatalf("summary page: %v", err)
	}
	if total != 1 || len(page) != 1 {
		t.Fatalf("summary page total/size = %d/%d", total, len(page))
	}
	row := page[0]
	if row.ID != findingID || row.TrafficCount != 2 || row.Summary != "short summary" ||
		row.VerificationStatus != "unverified" {
		t.Fatalf("summary row = %#v", row)
	}

	full, fullTotal, err := d.ListFindingsPage(FindingFilter{VulnClass: vulnClass}, 1, 20)
	if err != nil || fullTotal != total || len(full) != 1 {
		t.Fatalf("full list = %d/%d / %v", fullTotal, len(full), err)
	}
	if full[0].Evidence == "" || full[0].VerificationNote == "" || full[0].TrafficCount != row.TrafficCount {
		t.Fatalf("detail query unexpectedly empty or lost traffic: %#v", full[0])
	}
}
