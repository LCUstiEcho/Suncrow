package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAuthAuditRecordsAndServesEvents(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	td := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	prevOut := setupTokenOut
	setupTokenOut = io.Discard
	defer func() { setupTokenOut = prevOut }()
	s := New(ctx, m, td, td, td)
	defer stopTestServer(t, s, cancel)
	h := s.Handler()

	suffix := time.Now().UnixNano()
	mk := func(name, role, password string) *db.User {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		u, err := m.pg.CreateUser(db.NewUser{
			Username: name, DisplayName: name, PasswordHash: string(hash), Role: role,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM users WHERE id=$1`, u.ID) })
		return u
	}
	login := func(name, password string) string {
		rec := doAPI(t, h, http.MethodPost, "/api/auth/login", "",
			fmt.Sprintf(`{"username":%q,"password":%q}`, name, password))
		if rec.Code != http.StatusOK {
			t.Fatalf("login %s = %d %s", name, rec.Code, rec.Body.String())
		}
		var out struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
			t.Fatalf("login %s response = %s", name, rec.Body.String())
		}
		return out.Token
	}

	adminName := fmt.Sprintf("audit-admin-%d", suffix)
	operatorName := fmt.Sprintf("audit-operator-%d", suffix)
	mk(adminName, db.UserRoleAdmin, "admin-pass-1")
	mk(operatorName, db.UserRoleOperator, "operator-pass-1")
	adminToken := login(adminName, "admin-pass-1")

	if rec := doAPI(t, h, http.MethodPost, "/api/auth/login", "",
		fmt.Sprintf(`{"username":%q,"password":"wrong-pass"}`, operatorName)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d %s, want 401", rec.Code, rec.Body.String())
	}
	operatorToken := login(operatorName, "operator-pass-1")
	if rec := doAPI(t, h, http.MethodPost, "/api/auth/change-password", operatorToken,
		`{"old_password":"operator-pass-1","new_password":"operator-pass-2"}`); rec.Code != http.StatusOK {
		t.Fatalf("change password = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doAPI(t, h, http.MethodPost, "/api/auth/logout", operatorToken, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", rec.Code, rec.Body.String())
	}

	var out struct {
		Events     []db.UserAuditEvent `json:"events"`
		Summary    db.AuthAuditSummary `json:"summary"`
		NextCursor int64               `json:"next_cursor"`
	}
	rec := doAPI(t, h, http.MethodGet, "/api/admin/auth-audit?query="+operatorName+"&limit=100", adminToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("auth audit = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	actions := map[string]int{}
	for _, event := range out.Events {
		actions[event.Action]++
		if event.RemoteAddr == "" {
			t.Errorf("event %d has no remote address", event.ID)
		}
		if event.Action == "auth.login" || event.Action == "auth.login_failed" {
			var after struct {
				Method string `json:"method"`
			}
			if err := json.Unmarshal(event.After, &after); err != nil {
				t.Errorf("event %d after payload: %v", event.ID, err)
			} else if after.Method != "password" {
				t.Errorf("event %d method = %q, want password", event.ID, after.Method)
			}
		}
	}
	for _, want := range []string{"auth.login", "auth.login_failed", "auth.password_change", "auth.logout"} {
		if actions[want] != 1 {
			t.Errorf("%s count = %d, want 1 (events=%+v)", want, actions[want], out.Events)
		}
	}
	if out.Summary.SignIns != 1 || out.Summary.Failures != 1 || out.Summary.UniqueIPs < 1 {
		t.Errorf("summary = %+v; want 1 sign-in, 1 failure, at least 1 IP", out.Summary)
	}

	failures := doAPI(t, h, http.MethodGet,
		"/api/admin/auth-audit?query="+operatorName+"&result=failure", adminToken, "")
	if failures.Code != http.StatusOK {
		t.Fatalf("failure filter = %d %s", failures.Code, failures.Body.String())
	}
	var onlyFailed struct {
		Events []db.UserAuditEvent `json:"events"`
	}
	if err := json.Unmarshal(failures.Body.Bytes(), &onlyFailed); err != nil {
		t.Fatal(err)
	}
	if len(onlyFailed.Events) != 1 || onlyFailed.Events[0].Action != "auth.login_failed" {
		t.Fatalf("failure filter events = %+v", onlyFailed.Events)
	}

	page := doAPI(t, h, http.MethodGet, "/api/admin/auth-audit?limit=1", adminToken, "")
	if page.Code != http.StatusOK {
		t.Fatalf("first page = %d %s", page.Code, page.Body.String())
	}
	var first struct {
		Events     []db.UserAuditEvent `json:"events"`
		NextCursor int64               `json:"next_cursor"`
	}
	if err := json.Unmarshal(page.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Events) != 1 || first.NextCursor == 0 {
		t.Fatalf("first page = %+v", first)
	}
	next := doAPI(t, h, http.MethodGet, fmt.Sprintf(
		"/api/admin/auth-audit?limit=1&cursor=%d&before=%s",
		first.NextCursor, first.Events[0].OccurredAt.Format(time.RFC3339Nano)), adminToken, "")
	if next.Code != http.StatusOK {
		t.Fatalf("second page = %d %s", next.Code, next.Body.String())
	}
	var second struct {
		Events []db.UserAuditEvent `json:"events"`
	}
	if err := json.Unmarshal(next.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if len(second.Events) != 1 || second.Events[0].ID == first.Events[0].ID {
		t.Fatalf("second page = %+v; first id=%d", second.Events, first.Events[0].ID)
	}
}
