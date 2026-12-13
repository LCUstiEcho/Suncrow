package db

import (
	"testing"
)

func TestAuthAuditFiltersSummaryAndCursor(t *testing.T) {
	_, d := openScratch(t, "auth_audit")

	record := func(actor, action, target, ip string, after map[string]any) {
		t.Helper()
		if err := d.RecordUserAudit(nil, actor, action, target, nil, after, ip); err != nil {
			t.Fatal(err)
		}
	}
	record("anonymous", "auth.login_failed", "alice", "203.0.113.5", map[string]any{"reason": "invalid_credentials"})
	record("alice", "auth.login", "alice", "203.0.113.5", map[string]any{"result": "success"})
	record("alice", "auth.logout", "alice", "203.0.113.6", map[string]any{"result": "success"})
	record("alice", "auth.password_change", "alice", "203.0.113.6", map[string]any{"result": "success"})
	record("admin", "user.update", "alice", "127.0.0.1", map[string]any{"role": "operator"})

	auth, err := d.ListUserAudit(UserAuditFilter{AuthOnly: true})
	if err != nil || len(auth) != 4 {
		t.Fatalf("auth-only events = %d, %v; want 4", len(auth), err)
	}
	for _, e := range auth {
		if e.Before != nil {
			t.Errorf("event %d before = %s, want NULL", e.ID, e.Before)
		}
		if len(e.After) == 0 {
			t.Errorf("event %d after is empty", e.ID)
		}
	}
	changes, err := d.ListUserAudit(UserAuditFilter{UserOnly: true})
	if err != nil || len(changes) != 1 || changes[0].Action != "user.update" {
		t.Fatalf("user-only events = %+v, %v; want one user.update", changes, err)
	}
	byQuery, err := d.ListUserAudit(UserAuditFilter{AuthOnly: true, Query: "ali"})
	if err != nil || len(byQuery) != 4 {
		t.Fatalf("query events = %d, %v; want 4", len(byQuery), err)
	}
	byIP, err := d.ListUserAudit(UserAuditFilter{AuthOnly: true, RemoteAddr: "203.0.113.5"})
	if err != nil || len(byIP) != 2 {
		t.Fatalf("ip events = %d, %v; want 2", len(byIP), err)
	}
	failures, err := d.ListUserAudit(UserAuditFilter{AuthOnly: true, Action: "auth.login_failed"})
	if err != nil || len(failures) != 1 || failures[0].Target != "alice" {
		t.Fatalf("failure events = %+v, %v", failures, err)
	}

	summary, err := d.SummarizeAuthAudit(UserAuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if summary.SignIns != 1 || summary.Failures != 1 || summary.UniqueIPs != 1 {
		t.Fatalf("summary = %+v; want 1 sign-in, 1 failure, 1 IP", summary)
	}

	first, err := d.ListUserAudit(UserAuditFilter{AuthOnly: true, Limit: 2})
	if err != nil || len(first) != 2 {
		t.Fatalf("first page = %d, %v", len(first), err)
	}
	second, err := d.ListUserAudit(UserAuditFilter{
		AuthOnly: true,
		Limit:    2,
		Before:   first[len(first)-1].OccurredAt,
		BeforeID: first[len(first)-1].ID,
	})
	if err != nil || len(second) != 2 {
		t.Fatalf("second page = %d, %v; want 2", len(second), err)
	}
	for _, a := range first {
		for _, b := range second {
			if a.ID == b.ID {
				t.Fatalf("cursor returned event %d twice", a.ID)
			}
		}
	}
}
