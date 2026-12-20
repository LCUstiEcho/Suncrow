package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestRiskVerificationObservationUpsertSerializesWithCancel proves the
// observation upsert locks the request row before checking its status: a
// cancel transaction holding the row lock blocks the upsert, and once the
// cancel commits the upsert is rejected instead of writing an observation for
// a terminal request.
func TestRiskVerificationObservationUpsertSerializesWithCancel(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_verification_obs_cancel"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := newRiskTriageFixture(t, d, "vobs")
	store := d.RiskCalendar()
	ctx := context.Background()
	req, err := store.CreateRiskVerificationRequest(ctx, RiskVerificationRequestInput{MatchID: f.matchID, Mode: "detect_only"})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
UPDATE risk_verification_requests
SET status='cancelled', cancel_requested_at=now(), error_code='cancelled_by_user',
    error='cancelled by operator', finished_at=now()
WHERE id=$1`, req.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := store.UpsertRiskVerificationObservation(ctx, req.ID, map[string]any{"summary": "late"})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("observation upsert must wait for the request row lock, returned %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrRiskVerificationState) {
			t.Fatalf("late observation upsert err=%v, want ErrRiskVerificationState", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("observation upsert did not wake after cancel committed")
	}
	if _, err := store.GetRiskVerificationObservation(ctx, req.ID); !errors.Is(err, ErrRiskVerificationNotFound) {
		t.Fatalf("cancelled request must not have an observation, err=%v", err)
	}
}
