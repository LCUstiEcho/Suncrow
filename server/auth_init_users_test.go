package server

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// openScratchDBForTest creates an empty database with the full migration set
// for one test, so the users-mode first-run setup can be exercised without
// depending on (or changing) the shared test database's Suncrow account.
func openScratchDBForTest(t *testing.T, suffix string) *db.DB {
	t.Helper()
	base, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	u, err := url.Parse(base)
	if err != nil || strings.Trim(u.Path, "/") == "" {
		t.Skip("DSN has no database name — skipping")
	}
	name := fmt.Sprintf("%s_srv_%s_%d", strings.TrimPrefix(u.Path, "/"), suffix, time.Now().UnixNano())
	adminURL := *u
	adminURL.Path = "/postgres"
	conn, err := sql.Open("pgx", adminURL.String())
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`)
		conn.Close()
	})
	u.Path = "/" + name
	d, err := db.Open(u.String())
	if err != nil {
		t.Fatalf("open scratch database: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestAuthInitUsersWritesSetupAuditAndNoStore(t *testing.T) {
	d := openScratchDBForTest(t, "init")
	s := &Server{
		m:          &Manager{pg: d},
		jwtKey:     []byte("0123456789abcdef0123456789abcdef"),
		setupToken: "setup-ok",
	}
	body := `{"password":"correct horse battery","setup_token":"setup-ok"}`
	rec := httptest.NewRecorder()
	s.authInit(rec, httptest.NewRequest(http.MethodPost, "/api/auth/init", strings.NewReader(body)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"token"`) {
		t.Fatalf("auth init = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("auth init Cache-Control = %q, want no-store", got)
	}
	if s.setupToken != "" {
		t.Fatal("setup token was not cleared after a successful init")
	}

	var actor, action, target string
	var actorUserID sql.NullInt64
	if err := d.QueryRow(`SELECT actor_id, actor_user_id, action, target FROM audit_events WHERE action='auth.setup'`).
		Scan(&actor, &actorUserID, &action, &target); err != nil {
		t.Fatalf("auth.setup audit row: %v", err)
	}
	if actor != "Suncrow" || !actorUserID.Valid || target != "Suncrow" {
		t.Fatalf("auth.setup audit = actor %q, actor_user_id %v, target %q", actor, actorUserID, target)
	}
}
