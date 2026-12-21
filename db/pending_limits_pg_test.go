package db

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

func saveDBSetting(t *testing.T, d *DB, key string) {
	t.Helper()
	prev, ok, err := d.GetSetting(key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if ok {
			_, _ = d.Exec(`UPDATE settings SET value=$2 WHERE key=$1`, key, prev)
		} else {
			_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, key)
		}
	})
}

func TestPendingAdmissionLimitsPG(t *testing.T) {
	dsn, _, err := DSN()
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	d, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, key := range []string{
		"intercept_pending_max_per_scope",
		"intercept_pending_max_global",
		"intercept_pending_rate_per_minute",
	} {
		saveDBSetting(t, d, key)
	}
	if err := d.SetSetting("intercept_pending_max_per_scope", "2"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSetting("intercept_pending_max_global", "1000"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSetting("intercept_pending_rate_per_minute", "100"); err != nil {
		t.Fatal(err)
	}

	scope := fmt.Sprintf("pending-limit-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM intercept_pending WHERE task_id LIKE $1`, scope+"%")
	})
	first, err := d.CreateInterceptPending(0, 0, scope, "agent", "Bash", []byte(`{"command":"id"}`), "ask")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateInterceptPending(0, 0, scope, "agent", "Bash", []byte(`{"command":"id"}`), "ask"); err != nil {
		t.Fatal(err)
	}
	_, err = d.CreateInterceptPending(0, 0, scope, "agent", "Bash", []byte(`{"command":"id"}`), "ask")
	var limitErr *PendingLimitError
	if !errors.As(err, &limitErr) || limitErr.Kind != "scope_queue" || limitErr.Current != 2 || limitErr.Limit != 2 {
		t.Fatalf("third pending = %v, want scope_queue 2/2", err)
	}
	if err := d.DecideInterceptPending(first, "allowed"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateInterceptPending(0, 0, scope, "agent", "Bash", []byte(`{"command":"id"}`), "ask"); err != nil {
		t.Fatalf("after resolving one pending row: %v", err)
	}

	rateScope := scope + "-rate"
	if err := d.SetSetting("intercept_pending_max_per_scope", "100"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSetting("intercept_pending_rate_per_minute", "2"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := d.CreateInterceptPending(0, 0, rateScope, "agent", "Bash", []byte(`{"command":"id"}`), "ask"); err != nil {
			t.Fatal(err)
		}
	}
	_, err = d.CreateInterceptPending(0, 0, rateScope, "agent", "Bash", []byte(`{"command":"id"}`), "ask")
	limitErr = nil
	if !errors.As(err, &limitErr) || limitErr.Kind != "rate" || limitErr.RetryAfterSec <= 0 {
		t.Fatalf("rate-limited pending = %v, want rate error with retry", err)
	}
}

func TestGuardrailConfigChangeAuditPG(t *testing.T) {
	dsn, _, err := DSN()
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	d, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	const key = "intercept_pending_max_global"
	saveDBSetting(t, d, key)
	var prev string
	err = d.QueryRow(`SELECT value FROM settings WHERE key=$1`, key).Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	next := "4321"
	if prev == next {
		next = "4322"
	}
	beforeRev, err := d.GetPolicyRevision()
	if err != nil {
		t.Fatal(err)
	}
	marker := fmt.Sprintf("audit-%d", time.Now().UnixNano())
	if err := d.GuardrailConfigChange(t.Context(), GuardrailChange{
		Category: "test", ObjectKey: marker, Actor: "tester", Source: "unit", Reason: "limit adjustment",
	}, map[string]string{key: next}); err != nil {
		t.Fatal(err)
	}
	afterRev, err := d.GetPolicyRevision()
	if err != nil {
		t.Fatal(err)
	}
	if afterRev != beforeRev+1 {
		t.Fatalf("revision %d -> %d, want +1", beforeRev, afterRev)
	}
	changes, err := d.ListGuardrailChanges(20)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) == 0 || changes[0].Reason != "limit adjustment" || changes[0].Actor != "tester" ||
		changes[0].After[key] != next {
		t.Fatalf("latest guardrail audit = %+v", changes)
	}
}
