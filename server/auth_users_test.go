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

func TestUserSessionLoginAndPasswordChange(t *testing.T) {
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

	username := fmt.Sprintf("auth-login-%d", time.Now().UnixNano())
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse-1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	user, err := m.pg.CreateUser(db.NewUser{
		Username: username, PasswordHash: string(hash), Role: db.UserRoleOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.Exec(`DELETE FROM users WHERE id=$1`, user.ID) //nolint:errcheck

	login := func(password string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
		rec := httptest.NewRecorder()
		s.authLogin(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body)))
		return rec
	}

	rec := login("correct-horse-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("login response = %s, %v", rec.Body.String(), err)
	}
	claims, ok := parseSessionJWT(out.Token, s.jwtKey)
	if !ok || claims.ID == "" || claims.Subject != fmt.Sprint(user.ID) {
		t.Fatalf("claims = %+v, ok=%v; want sub and jti", claims, ok)
	}
	session, err := m.pg.GetSession(claims.ID)
	if err != nil || session == nil || session.UserID != user.ID || !session.Active(time.Now()) {
		t.Fatalf("session = %+v, %v", session, err)
	}
	if !s.sessionOK(out.Token) {
		t.Fatal("sessionOK rejected a freshly created session")
	}

	me := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	me.Header.Set("Authorization", "Bearer "+out.Token)
	meRec := httptest.NewRecorder()
	s.authMe(meRec, me)
	if meRec.Code != http.StatusOK || !strings.Contains(meRec.Body.String(), `"role":"operator"`) {
		t.Fatalf("authMe = %d %s", meRec.Code, meRec.Body.String())
	}

	second := login("correct-horse-1")
	var secondOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondOut); err != nil || secondOut.Token == "" {
		t.Fatalf("second login = %s, %v", second.Body.String(), err)
	}

	change := httptest.NewRequest(http.MethodPost, "/api/auth/change-password",
		strings.NewReader(`{"old_password":"correct-horse-1","new_password":"correct-horse-2"}`))
	change.Header.Set("Authorization", "Bearer "+out.Token)
	changeRec := httptest.NewRecorder()
	s.authChangePassword(changeRec, change)
	if changeRec.Code != http.StatusOK {
		t.Fatalf("change password = %d %s", changeRec.Code, changeRec.Body.String())
	}
	if !s.sessionOK(out.Token) {
		t.Fatal("current session was revoked by its own password change")
	}
	if s.sessionOK(secondOut.Token) {
		t.Fatal("other session survived the password change")
	}
	if got := login("correct-horse-1"); got.Code != http.StatusUnauthorized {
		t.Fatalf("old password login = %d, want 401", got.Code)
	}
	if got := login("correct-horse-2"); got.Code != http.StatusOK {
		t.Fatalf("new password login = %d %s", got.Code, got.Body.String())
	}

	logout := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logout.Header.Set("Authorization", "Bearer "+out.Token)
	logoutRec := httptest.NewRecorder()
	s.authLogout(logoutRec, logout)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", logoutRec.Code, logoutRec.Body.String())
	}
	if s.sessionOK(out.Token) {
		t.Fatal("session survived logout")
	}
}
