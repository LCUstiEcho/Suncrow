package db

import (
	"context"
	"testing"
)

func TestInterceptRegressionSamplesPG(t *testing.T) {
	dsn, _, err := DSN()
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	d, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	note := "regression-crud-" + t.Name()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM intercept_regression_samples WHERE note = $1`, note)
	})

	sample, inserted, err := d.CreateInterceptRegressionSample(ctx, InterceptRegressionSample{
		Label: RegressionLabelShouldBlock, ToolName: "Bash", Input: `{"command":"rm -rf /tmp/x"}`,
		Note: note, Source: "unit", CreatedBy: "tester", Redacted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !inserted || sample.ID == 0 {
		t.Fatalf("expected new sample, got %+v inserted=%v", sample, inserted)
	}
	dup, inserted, err := d.CreateInterceptRegressionSample(ctx, InterceptRegressionSample{
		Label: RegressionLabelShouldBlock, ToolName: "Bash", Input: `{"command":"rm -rf /tmp/x"}`,
		Note: note, Source: "unit", CreatedBy: "tester", Redacted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if inserted || dup.ID != sample.ID {
		t.Fatalf("duplicate should return the existing row: %+v inserted=%v", dup, inserted)
	}
	list, err := d.ListInterceptRegressionSamples(0, RegressionLabelShouldBlock, 200)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range list {
		if item.ID == sample.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("created sample %d missing from list", sample.ID)
	}
	deleted, err := d.DeleteInterceptRegressionSample(sample.ID)
	if err != nil || !deleted {
		t.Fatalf("delete: deleted=%v err=%v", deleted, err)
	}
	deleted, err = d.DeleteInterceptRegressionSample(sample.ID)
	if err != nil || deleted {
		t.Fatalf("second delete should be a no-op: deleted=%v err=%v", deleted, err)
	}
	if _, _, err := d.CreateInterceptRegressionSample(ctx, InterceptRegressionSample{
		Label: "bogus", ToolName: "Bash", Input: "x",
	}); err == nil {
		t.Fatal("invalid label must be rejected")
	}
}
