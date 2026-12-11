package db

import "testing"

// report_zh is a cache tied to the exact English report body. Rewriting the
// report must clear it, and a slow translation may only land while its source
// body is still current.
func TestFindingReportZhLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	tk, err := d.CreateTask("finding report zh", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(tk.ID)
	rec, err := d.Exploration(tk.ExplorationID).RecordFinding(t.Context(), RecordFindingInput{
		TaskID: tk.ID, VulnClass: "IDOR", Severity: "high", Summary: "bilingual report", Worker: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteFinding(rec.FindingID)

	const first = "## Overview\n\nEnglish body one."
	if _, err := d.SetFindingReportVersionByNodeID(t.Context(), rec.NodeID, first, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := d.SetFindingReportZHIfReport(rec.FindingID, first, "## 概述\n\n第一版中文。"); err != nil || n != 1 {
		t.Fatalf("cache translation: n=%d err=%v", n, err)
	}
	got, err := d.GetFinding(rec.FindingID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Report != first || got.ReportZH != "## 概述\n\n第一版中文。" {
		t.Fatalf("round trip: report=%q zh=%q", got.Report, got.ReportZH)
	}

	// A translation produced from an older body must not overwrite the cache.
	if n, err := d.SetFindingReportZHIfReport(rec.FindingID, "stale body", "错误的中文"); err != nil || n != 0 {
		t.Fatalf("stale translation write: n=%d err=%v", n, err)
	}
	got, err = d.GetFinding(rec.FindingID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReportZH != "## 概述\n\n第一版中文。" {
		t.Fatalf("stale write changed translation: %q", got.ReportZH)
	}

	// Publishing a new English report invalidates the translation immediately.
	const second = "## Overview\n\nEnglish body two."
	if _, err := d.SetFindingReportVersionByNodeID(t.Context(), rec.NodeID, second, nil); err != nil {
		t.Fatal(err)
	}
	got, err = d.GetFinding(rec.FindingID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Report != second || got.ReportZH != "" {
		t.Fatalf("rewrite did not clear translation: report=%q zh=%q", got.Report, got.ReportZH)
	}
}
