package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LCUstiEcho/suncrow/db"
)

func scratchRuntimeServerDSN(t *testing.T) string {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("SUNCROW_PG_DSN"))
	if raw == "" {
		t.Skip("SUNCROW_PG_DSN is not set")
	}
	parsed, err := url.Parse(raw)
	if err != nil || strings.Trim(parsed.Path, "/") == "" {
		t.Skip("SUNCROW_PG_DSN has no database name")
	}
	databaseName := "suncrow_scope_runtime_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	adminURL := *parsed
	adminURL.Path = "/postgres"
	admin, err := sql.Open("pgx", adminURL.String())
	if err != nil {
		t.Skipf("open PostgreSQL admin connection: %v", err)
	}
	if err := admin.Ping(); err != nil {
		admin.Close()
		db.SkipPGUnavailable(t, err)
	}
	if _, err := admin.Exec(`CREATE DATABASE ` + databaseName); err != nil {
		admin.Close()
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP DATABASE IF EXISTS ` + databaseName + ` WITH (FORCE)`)
		admin.Close()
	})
	parsed.Path = "/" + databaseName
	return parsed.String()
}

func TestTaskScopeAddReportsLiveApplyFailure(t *testing.T) {
	t.Setenv("SUNCROW_PG_DSN", scratchRuntimeServerDSN(t))
	fixture := newCompanyEgressFixture(t)
	tag := "scope-runtime-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	var companyID int64
	if err := fixture.pg.QueryRow(
		`INSERT INTO companies(name, nkey) VALUES ($1, $2) RETURNING id`, tag, tag,
	).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fixture.pg.Companies().DeleteCompany(companyID) })
	if _, err := fixture.pg.Exec(`
INSERT INTO company_authorizations(company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now() - interval '1 hour', now() + interval '1 hour')`,
		companyID, tag); err != nil {
		t.Fatal(err)
	}
	task, err := fixture.pg.CreateTaskWithOptions(tag, "scope runtime", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fixture.pg.DeleteTask(task.ID) })
	fixture.m.mu.Lock()
	fixture.m.tasks[strconv.FormatInt(task.ID, 10)] = &Task{ID: strconv.FormatInt(task.ID, 10), ExpID: task.ExplorationID}
	fixture.m.mu.Unlock()
	t.Cleanup(func() {
		fixture.m.mu.Lock()
		delete(fixture.m.tasks, strconv.FormatInt(task.ID, 10))
		fixture.m.mu.Unlock()
	})
	if _, err := fixture.pg.Exec(`
INSERT INTO task_scope(task_id, kind, net, source, approved_by_operator)
VALUES ($1, 'cidr', '10.20.0.0/16', 'manual', true)`, task.ID); err != nil {
		t.Fatal(err)
	}
	workerID, tunnelID := uuid.NewString(), uuid.NewString()
	for _, runner := range []struct {
		id, name, mode, capabilities string
	}{
		{workerID, tag + "-worker", "worker", `["exec","taskfs","egress"]`},
		{tunnelID, tag + "-tunnel", "tunnel", `["proxy"]`},
	} {
		if _, err := fixture.pg.Exec(`
INSERT INTO runners(id, name, company_id, status, desired_state, execution_mode, capabilities, capacity)
VALUES ($1, $2, $3, 'online', 'active', $4, $5::jsonb, 4)`,
			runner.id, runner.name, companyID, runner.mode, runner.capabilities); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = fixture.pg.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
	})
	if _, err := fixture.pg.Exec(`
UPDATE tasks
SET company_id=$1, runner_id=$2, egress_runner_id=$3, egress_company_id=$1,
    execution_state='assigned', scope_revision=1
WHERE id=$4`, companyID, workerID, tunnelID, task.ID); err != nil {
		t.Fatal(err)
	}
	reservationID := uuid.NewString()
	if _, err := fixture.pg.Exec(`
INSERT INTO runner_egress_reservations
    (reservation_id, task_id, company_id, worker_runner_id, tunnel_runner_id,
     scope_revision, scope_snapshot, token_hash, expires_at, max_streams)
VALUES ($1, $2, $3, $4, $5, 1, '{"domains":[],"cidrs":["10.20.0.0/16"]}'::jsonb,
        repeat('a', 64), now() + interval '1 hour', 16)`,
		reservationID, task.ID, companyID, workerID, tunnelID); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]any{
		"kind": "cidr", "value": "10.40.0.0/16", "reason": "operator expansion",
	})
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/x/scope", bytes.NewReader(body))
	request.SetPathValue("id", strconv.FormatInt(task.ID, 10))
	response := httptest.NewRecorder()
	fixture.s.taskScopeAdd(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("scope add status = %d body=%s; want 409 when live apply fails", response.Code, response.Body.String())
	}
	var failure struct {
		ScopeSaved     bool `json:"scope_saved"`
		RuntimeApplied bool `json:"runtime_applied"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
		t.Fatalf("decode failure response: %v body=%s", err, response.Body.String())
	}
	if !failure.ScopeSaved || failure.RuntimeApplied {
		t.Fatalf("failure flags = %+v, want saved/per-runtime-unapplied", failure)
	}
	var saved int
	if err := fixture.pg.QueryRow(`
SELECT count(*) FROM task_scope
WHERE task_id=$1 AND kind='cidr' AND net='10.40.0.0/16'::cidr
  AND approved_by_operator=true`, task.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved != 1 {
		t.Fatalf("approved scope row saved=%d, want 1", saved)
	}
	var state, reservationStatus string
	if err := fixture.pg.QueryRow(`SELECT execution_state FROM tasks WHERE id=$1`, task.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if err := fixture.pg.QueryRow(
		`SELECT status FROM runner_egress_reservations WHERE reservation_id=$1`, reservationID,
	).Scan(&reservationStatus); err != nil {
		t.Fatal(err)
	}
	if state != "paused_scope_update" || reservationStatus != "revoked" {
		t.Fatalf("after live apply failure state=%q reservation=%q; want fail-closed pause", state, reservationStatus)
	}
}
