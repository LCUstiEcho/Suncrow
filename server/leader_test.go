package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAdvisoryKeyIsStableAndDistinct(t *testing.T) {
	if got, want := advisoryKey("scan-schedule-scheduler"), advisoryKey("scan-schedule-scheduler"); got != want {
		t.Fatalf("advisoryKey is not deterministic: %d != %d", got, want)
	}
	if advisoryKey("scan-schedule-scheduler") == advisoryKey("fofa-refresh-scheduler") {
		t.Fatal("distinct role names must use distinct advisory keys")
	}
}

func TestControlPlaneHAEnabled(t *testing.T) {
	for _, value := range []string{"1", "true", "TRUE", "yes", "on"} {
		t.Setenv("SUNCROW_CONTROL_PLANE_HA", value)
		if !controlPlaneHAEnabled() {
			t.Fatalf("SUNCROW_CONTROL_PLANE_HA=%q should enable HA", value)
		}
	}
	for _, value := range []string{"", "0", "false", "off", "no"} {
		t.Setenv("SUNCROW_CONTROL_PLANE_HA", value)
		if controlPlaneHAEnabled() {
			t.Fatalf("SUNCROW_CONTROL_PLANE_HA=%q should keep local mode", value)
		}
	}
}

func TestSingletonRegistrySnapshotIsSorted(t *testing.T) {
	r := newSingletonRegistry()
	r.register([]string{"zeta", "alpha"})
	r.setLeader(true, time.Unix(100, 0))
	r.setRole("zeta", false)
	snapshot := r.snapshot()
	if len(snapshot) != 2 {
		t.Fatalf("snapshot length = %d, want 2", len(snapshot))
	}
	if snapshot[0]["name"] != "alpha" || snapshot[1]["name"] != "zeta" {
		t.Fatalf("snapshot is not sorted: %+v", snapshot)
	}
	if snapshot[0]["leader"] != true || snapshot[1]["leader"] != false {
		t.Fatalf("snapshot leadership mismatch: %+v", snapshot)
	}
	if !r.isLeader() {
		t.Fatal("registry should report the group as leader")
	}
	r.setLeader(false, time.Time{})
	if r.isLeader() {
		t.Fatal("registry should report the group as follower")
	}
}

func TestControlPlaneStatusHandler(t *testing.T) {
	registry := newSingletonRegistry()
	registry.register([]string{"scan-schedule-scheduler"})
	registry.setLeader(true, time.Unix(200, 0))
	s := &Server{instanceID: "panel-test", startedAt: time.Unix(100, 0), singletons: registry}
	rec := httptest.NewRecorder()
	s.getControlPlane(rec, httptest.NewRequest("GET", "/api/system/control-plane", nil))

	var body struct {
		InstanceID  string           `json:"instance_id"`
		StartedAt   string           `json:"started_at"`
		Leader      bool             `json:"leader"`
		LeaderSince string           `json:"leader_since"`
		Roles       []map[string]any `json:"roles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.InstanceID != "panel-test" {
		t.Fatalf("instance_id = %q", body.InstanceID)
	}
	if body.StartedAt != time.Unix(100, 0).UTC().Format(time.RFC3339) {
		t.Fatalf("started_at = %q", body.StartedAt)
	}
	if !body.Leader || body.LeaderSince != time.Unix(200, 0).UTC().Format(time.RFC3339) {
		t.Fatalf("leader = %v since %q", body.Leader, body.LeaderSince)
	}
	if len(body.Roles) != 1 || body.Roles[0]["leader"] != true {
		t.Fatalf("roles = %+v", body.Roles)
	}
}

func TestSingletonAdvisoryLockExcludesOtherConnections(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = m.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	key := advisoryKey(fmt.Sprintf("leader-test-%d", time.Now().UnixNano()))
	first, err := m.pg.Conn(ctx)
	if err != nil {
		t.Fatalf("first connection: %v", err)
	}
	defer first.Close()
	second, err := m.pg.Conn(ctx)
	if err != nil {
		t.Fatalf("second connection: %v", err)
	}
	defer second.Close()

	try := func(conn *sql.Conn) bool {
		var ok bool
		if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&ok); err != nil {
			t.Fatalf("try lock: %v", err)
		}
		return ok
	}
	if !try(first) {
		t.Fatal("first connection should acquire the lock")
	}
	if try(second) {
		t.Fatal("second connection must not acquire a held lock")
	}
	if _, err := first.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, key); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if !try(second) {
		t.Fatal("second connection should acquire the lock after release")
	}
	if _, err := second.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, key); err != nil {
		t.Fatalf("cleanup unlock: %v", err)
	}
}
