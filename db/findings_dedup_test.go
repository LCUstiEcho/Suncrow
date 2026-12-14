package db

import (
	"fmt"
	"testing"
	"time"
)

func TestFindingFingerprintCrossTaskIdentity(t *testing.T) {
	assets := []int64{42, 7}
	base := findingFingerprint("XSS", "Reflected XSS in search", "high",
		"payload reflected", "GET https://App.Example/search?q=1 returned 200", assets, 1)
	same := findingFingerprint("xss", "reflected  xss in search", "HIGH",
		"different summary", "GET https://app.example/search?q=2 returned 200", []int64{7, 42}, 99)
	if base != same {
		t.Fatalf("same identity must ignore task, case, query string and asset order:\n%s\n%s", base, same)
	}

	rescored := findingFingerprint("XSS", "Possible reflected cross-site scripting in the search parameter", "low",
		"payload reflected", "GET https://app.example/search?q=3 returned 200", assets, 1)
	if base != rescored {
		t.Fatalf("severity and report-style wording must not split identity:\n%s\n%s", base, rescored)
	}

	otherAsset := findingFingerprint("XSS", "Reflected XSS in search", "high",
		"payload reflected", "GET https://app.example/search?q=1", []int64{42, 8}, 1)
	if base == otherAsset {
		t.Fatal("different asset sets must not share an identity")
	}

	otherPath := findingFingerprint("XSS", "Reflected XSS in search", "high",
		"payload reflected", "GET https://app.example/admin?q=1", assets, 1)
	if base == otherPath {
		t.Fatal("different evidence paths must not share an identity")
	}

	noAssetTaskA := findingFingerprint("XSS", "Reflected XSS", "high", "s", "e", nil, 1)
	noAssetTaskB := findingFingerprint("XSS", "Reflected XSS", "high", "s", "e", nil, 2)
	if noAssetTaskA == noAssetTaskB {
		t.Fatal("unowned findings must not merge across tasks")
	}
}

func TestAddFindingDeduplicatesAcrossTasks(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	taskA, err := d.CreateTask("finding dedup A", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(taskA.ID)
	taskB, err := d.CreateTask("finding dedup B", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(taskB.ID)

	class := fmt.Sprintf("dedup-%d", time.Now().UnixNano())
	assets := []int64{999000777}
	first, err := d.AddFinding(taskA.ID, 0, class, "Reflected XSS", SeverityHigh,
		"payload reflected", "GET https://app.example/search?q=1", "worker", assets)
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.AddFinding(taskB.ID, 0, class, "Reflected XSS", SeverityHigh,
		"payload reflected elsewhere", "GET https://app.example/search?q=2", "worker", assets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM findings WHERE id IN ($1,$2)`, first, second)
	})
	if first == second {
		t.Fatal("duplicate observation must keep its own row")
	}
	dup, err := d.GetFinding(second)
	if err != nil {
		t.Fatal(err)
	}
	if dup.DuplicateOf == nil || *dup.DuplicateOf != first {
		t.Fatalf("duplicate_of = %v, want %d", dup.DuplicateOf, first)
	}
	canonical, err := d.GetFinding(first)
	if err != nil {
		t.Fatal(err)
	}
	if canonical.DuplicateOf != nil {
		t.Fatalf("canonical row points at %v", canonical.DuplicateOf)
	}

	items, total, err := d.ListFindingsPage(FindingFilter{VulnClass: class}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != first {
		t.Fatalf("default list = total %d items %+v, want only canonical %d", total, items, first)
	}
	all, allTotal, err := d.ListFindingsPage(FindingFilter{VulnClass: class, IncludeDuplicates: true}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if allTotal != 2 || len(all) != 2 {
		t.Fatalf("include duplicates = total %d items %+v", allTotal, all)
	}
}
