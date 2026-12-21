package db

import "testing"

func TestInterceptReportPG(t *testing.T) {
	dsn, _, err := DSN()
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	d, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	report, err := d.GetInterceptReport(7)
	if err != nil {
		t.Fatal(err)
	}
	if report.Days != 7 || report.RegressionByLabel == nil || report.PendingTotal < 0 ||
		report.PendingOldestAgeSeconds < 0 || report.LimitEvents < 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.NoisyRules != len(report.TopNoisy) && report.NoisyRules > 5 {
		t.Fatalf("top noisy list should cap at 5: noisy=%d top=%d", report.NoisyRules, len(report.TopNoisy))
	}
}
