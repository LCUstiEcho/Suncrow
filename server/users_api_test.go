package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAdminUsersAPIAndForcedPasswordChange(t *testing.T) {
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
	mk := func(name, role, password string) (*db.User, string) {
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
		rec := doAPI(t, h, http.MethodPost, "/api/auth/login", "", fmt.Sprintf(`{"username":%q,"password":%q}`, name, password))
		if rec.Code != http.StatusOK {
			t.Fatalf("login %s = %d %s", name, rec.Code, rec.Body.String())
		}
		var out struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
			t.Fatalf("login %s response = %s", name, rec.Body.String())
		}
		return u, out.Token
	}

	admin, adminToken := mk(fmt.Sprintf("admin-%d", suffix), db.UserRoleAdmin, "admin-pass-1")
	_, operatorToken := mk(fmt.Sprintf("operator-%d", suffix), db.UserRoleOperator, "operator-pass-1")
	if rec := doAPI(t, h, http.MethodGet, "/api/admin/users", operatorToken, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("operator list users = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doAPI(t, h, http.MethodGet, "/api/admin/users", adminToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("admin list users = %d %s", rec.Code, rec.Body.String())
	}

	createdName := fmt.Sprintf("created-%d", suffix)
	body := fmt.Sprintf(`{"username":%q,"display_name":"Created","role":"operator"}`, createdName)
	rec := doAPI(t, h, http.MethodPost, "/api/admin/users", adminToken, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create user = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		User              db.User `json:"user"`
		TemporaryPassword string  `json:"temporary_password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.User.ID == 0 || created.TemporaryPassword == "" {
		t.Fatalf("create response = %s, %v", rec.Body.String(), err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM users WHERE id=$1`, created.User.ID) })

	identityPath := fmt.Sprintf("/api/admin/users/%d/identities", created.User.ID)
	linkBody := `{"provider_id":"microsoft:00000000-0000-0000-0000-000000000001","subject":"object-id"}`
	linked := doAPI(t, h, http.MethodPost, identityPath, adminToken, linkBody)
	if linked.Code != http.StatusCreated || !strings.Contains(linked.Body.String(), `"subject":"object-id"`) {
		t.Fatalf("link identity = %d %s", linked.Code, linked.Body.String())
	}
	if duplicate := doAPI(t, h, http.MethodPost, identityPath, adminToken, linkBody); duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate identity = %d %s, want 409", duplicate.Code, duplicate.Body.String())
	}
	detail := doAPI(t, h, http.MethodGet, fmt.Sprintf("/api/admin/users/%d", created.User.ID), adminToken, "")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"provider_id":"microsoft:`) {
		t.Fatalf("user detail identities = %d %s", detail.Code, detail.Body.String())
	}
	var detailOut struct {
		Identities []db.UserIdentity `json:"identities"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &detailOut); err != nil || len(detailOut.Identities) != 1 {
		t.Fatalf("user detail identity payload = %s, %v", detail.Body.String(), err)
	}
	unlink := doAPI(t, h, http.MethodDelete,
		fmt.Sprintf("%s/%d", identityPath, detailOut.Identities[0].ID), adminToken, "")
	if unlink.Code != http.StatusNoContent {
		t.Fatalf("unlink identity = %d %s", unlink.Code, unlink.Body.String())
	}

	changes := doAPI(t, h, http.MethodGet,
		"/api/admin/audit?scope=user&target="+createdName+"&limit=100", adminToken, "")
	if changes.Code != http.StatusOK {
		t.Fatalf("user audit = %d %s", changes.Code, changes.Body.String())
	}
	var changeOut struct {
		Events []db.UserAuditEvent `json:"events"`
	}
	if err := json.Unmarshal(changes.Body.Bytes(), &changeOut); err != nil {
		t.Fatal(err)
	}
	if len(changeOut.Events) == 0 {
		t.Fatalf("user audit returned no events: %s", changes.Body.String())
	}
	for _, event := range changeOut.Events {
		if !strings.HasPrefix(event.Action, "user.") {
			t.Fatalf("user audit leaked %q for target %q", event.Action, event.Target)
		}
	}

	login := doAPI(t, h, http.MethodPost, "/api/auth/login", "",
		fmt.Sprintf(`{"username":%q,"password":%q}`, createdName, created.TemporaryPassword))
	if login.Code != http.StatusOK || !strings.Contains(login.Body.String(), `"must_change_password":true`) {
		t.Fatalf("temporary login = %d %s", login.Code, login.Body.String())
	}
	var loginOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &loginOut); err != nil || loginOut.Token == "" {
		t.Fatal(err)
	}

	blocked := doAPI(t, h, http.MethodGet, "/api/stats", loginOut.Token, "")
	if blocked.Code != http.StatusForbidden || !strings.Contains(blocked.Body.String(), `"code":"password_change_required"`) {
		t.Fatalf("forced-change route = %d %s", blocked.Code, blocked.Body.String())
	}
	if me := doAPI(t, h, http.MethodGet, "/api/auth/me", loginOut.Token, ""); me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"permissions"`) {
		t.Fatalf("me during forced change = %d %s", me.Code, me.Body.String())
	}

	change := doAPI(t, h, http.MethodPost, "/api/auth/change-password", loginOut.Token,
		fmt.Sprintf(`{"old_password":%q,"new_password":"changed-pass-1"}`, created.TemporaryPassword))
	if change.Code != http.StatusOK {
		t.Fatalf("forced change = %d %s", change.Code, change.Body.String())
	}
	me := doAPI(t, h, http.MethodGet, "/api/auth/me", loginOut.Token, "")
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"must_change_password":false`) {
		t.Fatalf("me after change = %d %s", me.Code, me.Body.String())
	}
	if stats := doAPI(t, h, http.MethodGet, "/api/stats", loginOut.Token, ""); stats.Code != http.StatusOK {
		t.Fatalf("stats after change = %d %s", stats.Code, stats.Body.String())
	}

	patched := doAPI(t, h, http.MethodPatch, "/api/auth/me", loginOut.Token, `{"display_name":"Renamed","email":"r@example.com"}`)
	if patched.Code != http.StatusOK || !strings.Contains(patched.Body.String(), `"display_name":"Renamed"`) {
		t.Fatalf("patch me = %d %s", patched.Code, patched.Body.String())
	}
	profileAudit := doAPI(t, h, http.MethodGet,
		"/api/admin/audit?scope=user&action=user.profile_update&target="+createdName+"&limit=100", adminToken, "")
	if profileAudit.Code != http.StatusOK {
		t.Fatalf("profile audit = %d %s", profileAudit.Code, profileAudit.Body.String())
	}
	var profileAuditOut struct {
		Events []db.UserAuditEvent `json:"events"`
	}
	if err := json.Unmarshal(profileAudit.Body.Bytes(), &profileAuditOut); err != nil {
		t.Fatal(err)
	}
	if len(profileAuditOut.Events) == 0 || len(profileAuditOut.Events[0].Before) == 0 || len(profileAuditOut.Events[0].After) == 0 {
		t.Fatalf("profile audit did not record before/after: %+v", profileAuditOut.Events)
	}

	second := doAPI(t, h, http.MethodPost, "/api/auth/login", "",
		fmt.Sprintf(`{"username":%q,"password":"changed-pass-1"}`, createdName))
	var secondOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondOut); err != nil || secondOut.Token == "" {
		t.Fatalf("second login = %s", second.Body.String())
	}
	revoked := doAPI(t, h, http.MethodPost, "/api/auth/sessions/revoke-others", loginOut.Token, "")
	if revoked.Code != http.StatusOK || !strings.Contains(revoked.Body.String(), `"revoked":1`) {
		t.Fatalf("revoke others = %d %s", revoked.Code, revoked.Body.String())
	}
	if rec := doAPI(t, h, http.MethodGet, "/api/auth/me", secondOut.Token, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other session after revoke = %d, want 401", rec.Code)
	}
	third := doAPI(t, h, http.MethodPost, "/api/auth/login", "",
		fmt.Sprintf(`{"username":%q,"password":"changed-pass-1"}`, createdName))
	var thirdOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(third.Body.Bytes(), &thirdOut); err != nil || thirdOut.Token == "" {
		t.Fatalf("third login = %s", third.Body.String())
	}
	sessionList := doAPI(t, h, http.MethodGet, fmt.Sprintf("/api/admin/users/%d/sessions", created.User.ID), adminToken, "")
	if sessionList.Code != http.StatusOK {
		t.Fatalf("admin list sessions = %d %s", sessionList.Code, sessionList.Body.String())
	}
	var sessionsOut struct {
		Sessions []db.UserSession `json:"sessions"`
	}
	if err := json.Unmarshal(sessionList.Body.Bytes(), &sessionsOut); err != nil || len(sessionsOut.Sessions) == 0 {
		t.Fatalf("admin sessions = %s, %v", sessionList.Body.String(), err)
	}
	adminRevoke := doAPI(t, h, http.MethodDelete,
		fmt.Sprintf("/api/admin/users/%d/sessions/%s", created.User.ID, sessionsOut.Sessions[0].ID), adminToken, "")
	if adminRevoke.Code != http.StatusNoContent {
		t.Fatalf("admin revoke session = %d %s", adminRevoke.Code, adminRevoke.Body.String())
	}
	sessionAudit := doAPI(t, h, http.MethodGet,
		"/api/admin/audit?scope=user&action=user.session_revoke&target="+createdName+"&limit=100", adminToken, "")
	if sessionAudit.Code != http.StatusOK {
		t.Fatalf("session audit = %d %s", sessionAudit.Code, sessionAudit.Body.String())
	}
	var sessionAuditOut struct {
		Events []db.UserAuditEvent `json:"events"`
	}
	if err := json.Unmarshal(sessionAudit.Body.Bytes(), &sessionAuditOut); err != nil {
		t.Fatal(err)
	}
	if len(sessionAuditOut.Events) == 0 || sessionAuditOut.Events[0].Target != createdName {
		t.Fatalf("session audit target = %+v, want %q", sessionAuditOut.Events, createdName)
	}
	if rec := doAPI(t, h, http.MethodGet, "/api/auth/sessions", loginOut.Token, ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"current":true`) {
		t.Fatalf("sessions = %d %s", rec.Code, rec.Body.String())
	}

	if rec := doAPI(t, h, http.MethodPost, fmt.Sprintf("/api/admin/users/%d/disable", admin.ID), adminToken, ""); rec.Code != http.StatusConflict {
		t.Fatalf("self disable = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if rec := doAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", admin.ID), adminToken, `{"role":"operator"}`); rec.Code != http.StatusConflict {
		t.Fatalf("self role change = %d %s, want 409", rec.Code, rec.Body.String())
	}
	selfProfile := doAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", admin.ID), adminToken, `{"display_name":"Admin Renamed"}`)
	if selfProfile.Code != http.StatusOK || !strings.Contains(selfProfile.Body.String(), `"display_name":"Admin Renamed"`) {
		t.Fatalf("self profile update = %d %s", selfProfile.Code, selfProfile.Body.String())
	}
}

func doAPI(t *testing.T, h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, reader)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestAdminUsersAPIValidatesInputAndWritesAudit(t *testing.T) {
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
	adminName := fmt.Sprintf("audit-admin-%d", suffix)
	hash, err := bcrypt.GenerateFromPassword([]byte("admin-pass-1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := m.pg.CreateUser(db.NewUser{
		Username: adminName, DisplayName: adminName, PasswordHash: string(hash), Role: db.UserRoleAdmin,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM users WHERE id=$1`, admin.ID) })
	loginRec := doAPI(t, h, http.MethodPost, "/api/auth/login", "",
		fmt.Sprintf(`{"username":%q,"password":"admin-pass-1"}`, adminName))
	var loginOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginOut); err != nil || loginOut.Token == "" {
		t.Fatalf("login = %d %s", loginRec.Code, loginRec.Body.String())
	}
	adminToken := loginOut.Token

	createdName := fmt.Sprintf("audit-target-%d", suffix)
	rec := doAPI(t, h, http.MethodPost, "/api/admin/users", adminToken,
		fmt.Sprintf(`{"username":%q,"display_name":"Target","role":"operator"}`, createdName))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create user = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("create user Cache-Control = %q, want no-store", got)
	}
	var created struct {
		User db.User `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.User.ID == 0 {
		t.Fatalf("create payload = %s, %v", rec.Body.String(), err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM users WHERE id=$1`, created.User.ID) })
	userPath := fmt.Sprintf("/api/admin/users/%d", created.User.ID)

	for _, body := range []string{
		`{"email":"not-an-email"}`,
		fmt.Sprintf(`{"display_name":%q}`, strings.Repeat("x", 129)),
		`{"role":"root"}`,
	} {
		bad := doAPI(t, h, http.MethodPatch, userPath, adminToken, body)
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %s = %d %s, want 400", body, bad.Code, bad.Body.String())
		}
	}

	patched := doAPI(t, h, http.MethodPatch, userPath, adminToken,
		`{"display_name":"Target Renamed","email":"target@example.com","role":"viewer"}`)
	if patched.Code != http.StatusOK || !strings.Contains(patched.Body.String(), `"role":"viewer"`) ||
		!strings.Contains(patched.Body.String(), `"display_name":"Target Renamed"`) {
		t.Fatalf("PATCH user = %d %s", patched.Code, patched.Body.String())
	}
	for _, action := range []string{"user.update", "user.role_change"} {
		auditRec := doAPI(t, h, http.MethodGet,
			"/api/admin/audit?scope=user&action="+action+"&target="+createdName+"&limit=10", adminToken, "")
		if auditRec.Code != http.StatusOK || !strings.Contains(auditRec.Body.String(), `"action":"`+action+`"`) {
			t.Fatalf("audit %s = %d %s", action, auditRec.Code, auditRec.Body.String())
		}
	}

	resetRec := doAPI(t, h, http.MethodPost, userPath+"/reset-password", adminToken, "")
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset password = %d %s", resetRec.Code, resetRec.Body.String())
	}
	if got := resetRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("reset password Cache-Control = %q, want no-store", got)
	}
}
