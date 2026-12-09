package linkclient

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

func testIdentity(mode string) *Identity {
	return &Identity{ExecutionMode: mode, CompanyID: 7}
}

func testPrepare(token string, now time.Time) link.EgressPrepare {
	return link.EgressPrepare{
		Type: link.ControlEgressPrepare, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3, ScopeCIDRs: []string{"10.10.0.0/16"},
		TokenHash: link.TokenHash(token), ExpiresAt: now.Add(time.Hour), MaxStreams: 2,
	}
}

func testProxyRequest(token string, revision int64) link.ProxyRequest {
	return link.ProxyRequest{
		V: 1, Purpose: link.ProxyPurposeTaskEgress, TaskID: "42",
		EgressToken: token, ScopeRevision: revision, CompanyID: 7,
		Scheme: "http-connect", Host: "10.10.1.5", Port: 443,
		ScopeCIDRs: []string{"10.10.0.0/16"},
		Deadline:   time.Now().Add(time.Minute), RequestID: "req-1",
	}
}

func TestTunnelReservationAcquire(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	token := "sc_egress_testtoken0000000000000000000000"
	if err := registry.installTunnelReservation(testPrepare(token, now), testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	req := testProxyRequest(token, 3)
	res, err := registry.acquire(req, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.TaskID != "42" || res.Active != 1 {
		t.Fatalf("reservation = %+v", res)
	}
	if _, err := registry.acquire(req, now); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate request_id = %v, want rejection", err)
	}
	req.RequestID = "req-2"
	if _, err := registry.acquire(req, now); err != nil {
		t.Fatalf("second stream: %v", err)
	}
	req.RequestID = "req-3"
	if _, err := registry.acquire(req, now); err == nil || !strings.Contains(err.Error(), "capacity") {
		t.Fatalf("capacity = %v, want rejection", err)
	}
	registry.releaseStream(res)
	req.RequestID = "req-4"
	if _, err := registry.acquire(req, now); err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
}

func TestTunnelReservationRejectsWrongRevisionAndToken(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	token := "sc_egress_testtoken0000000000000000000000"
	if err := registry.installTunnelReservation(testPrepare(token, now), testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.acquire(testProxyRequest(token, 4), now); err == nil ||
		!strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale revision = %v", err)
	}
	if _, err := registry.acquire(testProxyRequest("sc_egress_wrong000000000000000000000000", 3), now); err == nil ||
		!strings.Contains(err.Error(), "token") {
		t.Fatalf("wrong token = %v", err)
	}
}

func TestTunnelReservationRejectsCompanyMismatch(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	msg := testPrepare("sc_egress_testtoken0000000000000000000000", now)
	if err := registry.installTunnelReservation(msg, testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	req := testProxyRequest("sc_egress_testtoken0000000000000000000000", 3)
	req.CompanyID = 8
	if _, err := registry.acquire(req, now); err == nil || !strings.Contains(err.Error(), "company") {
		t.Fatalf("company mismatch = %v", err)
	}
}

func TestTunnelReservationRejectsLowerRevision(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	token := "sc_egress_testtoken0000000000000000000000"
	higher := testPrepare(token, now)
	higher.ScopeRevision = 5
	if err := registry.installTunnelReservation(higher, testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	lower := testPrepare(token, now.Add(2*time.Hour))
	lower.ScopeRevision = 4
	lower.TokenHash = link.TokenHash("sc_egress_othertoken000000000000000000000")
	if err := registry.installTunnelReservation(lower, testIdentity("tunnel")); err == nil ||
		!strings.Contains(err.Error(), "older") {
		t.Fatalf("lower revision = %v, want rejection", err)
	}
	res, err := registry.acquire(testProxyRequest(token, 5), now)
	if err != nil {
		t.Fatalf("installed revision was not preserved: %v", err)
	}
	if res.Revision != 5 {
		t.Fatalf("revision = %d, want 5", res.Revision)
	}
}

func TestTunnelReservationRejectsChangedContentAtSameRevision(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	msg := testPrepare("sc_egress_testtoken0000000000000000000000", now)
	if err := registry.installTunnelReservation(msg, testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	changed := msg
	changed.TokenHash = link.TokenHash("sc_egress_othertoken000000000000000000000")
	if err := registry.installTunnelReservation(changed, testIdentity("tunnel")); err == nil ||
		!strings.Contains(err.Error(), "different content") {
		t.Fatalf("same revision changed token = %v, want rejection", err)
	}
	changed = msg
	changed.ScopeCIDRs = []string{"192.0.2.0/24"}
	if err := registry.installTunnelReservation(changed, testIdentity("tunnel")); err == nil ||
		!strings.Contains(err.Error(), "different content") {
		t.Fatalf("same revision changed scope = %v, want rejection", err)
	}
}

func TestTunnelReservationRejectsMalformedTokenHash(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	msg := testPrepare("sc_egress_testtoken0000000000000000000000", now)
	msg.TokenHash = strings.Repeat("z", 64)
	if err := registry.installTunnelReservation(msg, testIdentity("tunnel")); err == nil ||
		!strings.Contains(err.Error(), "token hash") {
		t.Fatalf("malformed token hash = %v, want rejection", err)
	}
}

func TestTunnelReservationRejectsOversizedStreamCount(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	msg := testPrepare("sc_egress_testtoken0000000000000000000000", now)
	msg.MaxStreams = 65
	if err := registry.installTunnelReservation(msg, testIdentity("tunnel")); err == nil ||
		!strings.Contains(err.Error(), "max_streams") {
		t.Fatalf("oversized max_streams = %v, want rejection", err)
	}
}

func TestWorkerGrant(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	token := "sc_egress_testtoken0000000000000000000000"
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3, Token: token,
		ExpiresAt: now.Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	got, ok := registry.workerGrantForTask("42")
	if !ok || got.Token != token || got.Revision != 3 {
		t.Fatalf("grant = %+v ok=%v", got, ok)
	}
	registry.release("res-1")
	if _, ok := registry.workerGrantForTask("42"); ok {
		t.Fatal("released grant is still visible")
	}
}

func TestWorkerGrantRejectsLowerRevision(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	higher := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-5", TaskID: "42",
		CompanyID: 7, ScopeRevision: 5,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: now.Add(2 * time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(higher, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	lower := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-4", TaskID: "42",
		CompanyID: 7, ScopeRevision: 4,
		Token:     "sc_egress_othertoken000000000000000000000",
		ExpiresAt: now.Add(time.Hour), ScopeCIDRs: []string{"192.0.2.0/24"},
	}
	if err := registry.installWorkerGrant(lower, testIdentity("worker")); err == nil ||
		!strings.Contains(err.Error(), "older") {
		t.Fatalf("lower revision = %v, want rejection", err)
	}
	got, ok := registry.workerGrantForTask("42")
	if !ok || got.ID != "res-5" || got.Revision != 5 {
		t.Fatalf("installed grant was not preserved: %+v ok=%v", got, ok)
	}
}

func TestWorkerGrantRejectsChangedContentAtSameRevision(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: now.Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	changed := grant
	changed.Token = "sc_egress_othertoken000000000000000000000"
	if err := registry.installWorkerGrant(changed, testIdentity("worker")); err == nil ||
		!strings.Contains(err.Error(), "different content") {
		t.Fatalf("same revision changed token = %v, want rejection", err)
	}
	changed = grant
	changed.ExpiresAt = now.Add(2 * time.Hour)
	if err := registry.installWorkerGrant(changed, testIdentity("worker")); err == nil ||
		!strings.Contains(err.Error(), "different content") {
		t.Fatalf("same revision changed expiry = %v, want rejection", err)
	}
}

func TestWorkerReservationRejectedWithoutBridge(t *testing.T) {
	panel, agent := net.Pipe()
	defer panel.Close()
	defer agent.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry := newReservationRegistry()
	writer := &controlWriter{conn: agent, enc: json.NewEncoder(agent)}
	go serveControlMessages(
		ctx, json.NewDecoder(agent), testIdentity("worker"), registry, writer, nil,
		newActiveProxyRegistry(), nil,
	)

	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, RequestID: "req-bridge-missing",
		ReservationID: "res-1", TaskID: "42", CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: time.Now().Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := json.NewEncoder(panel).Encode(grant); err != nil {
		t.Fatal(err)
	}
	_ = panel.SetReadDeadline(time.Now().Add(5 * time.Second))
	var ack link.EgressAck
	if err := json.NewDecoder(panel).Decode(&ack); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ack.Error, "egress-listen") {
		t.Fatalf("ack error = %q, want a missing --egress-listen error", ack.Error)
	}
	if _, ok := registry.workerGrantForTask("42"); ok {
		t.Fatal("worker grant was installed even though no bridge exists")
	}
}

func TestTunnelScopeUpdateMovesRevisionAndClosesActiveStream(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	token := "sc_egress_testtoken0000000000000000000000"
	if err := registry.installTunnelReservation(testPrepare(token, now), testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	tracker := newActiveProxyRegistry()
	agentSide, taskSide := net.Pipe()
	defer taskSide.Close()
	tracker.add("42", &activeProxyTarget{
		host: "10.10.1.5", port: 443,
		resolved: netip.MustParseAddr("10.10.1.5"), conn: agentSide,
	})

	msg := link.ScopeUpdate{
		Type: link.ControlScopeUpdate, TaskID: "42", CompanyID: 7,
		ScopeRevision: 4, ScopeCIDRs: []string{"10.20.0.0/16"},
	}
	outcome, err := registry.updateTunnelScope(msg, testIdentity("tunnel"))
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.applied || outcome.revision != 4 {
		t.Fatalf("outcome = %+v", outcome)
	}
	policy, err := sandbox.NewEgressPolicy("42", nil, msg.ScopeCIDRs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if closed := tracker.closeOutOfScope("42", policy); closed != 1 {
		t.Fatalf("closed streams = %d, want 1", closed)
	}
	_ = taskSide.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := taskSide.Read(make([]byte, 1)); err == nil {
		t.Fatal("out-of-scope connection stayed open")
	}
	if _, err := registry.acquire(testProxyRequest(token, 3), now); err == nil {
		t.Fatal("old revision was still accepted")
	}
	req := testProxyRequest(token, 4)
	req.ScopeCIDRs = msg.ScopeCIDRs
	if _, err := registry.acquire(req, now); err != nil {
		t.Fatalf("new revision was rejected: %v", err)
	}
}

func TestTunnelScopeUpdateIsIdempotentAndStalenessIsReported(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	token := "sc_egress_testtoken0000000000000000000000"
	if err := registry.installTunnelReservation(testPrepare(token, now), testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	msg := link.ScopeUpdate{
		Type: link.ControlScopeUpdate, TaskID: "42", CompanyID: 7,
		ScopeRevision: 4, ScopeCIDRs: []string{"10.20.0.0/16"},
	}
	if outcome, err := registry.updateTunnelScope(msg, testIdentity("tunnel")); err != nil || !outcome.applied {
		t.Fatalf("first apply = %+v, %v", outcome, err)
	}
	if outcome, err := registry.updateTunnelScope(msg, testIdentity("tunnel")); err != nil || !outcome.applied {
		t.Fatalf("idempotent apply = %+v, %v", outcome, err)
	}
	msg.ScopeRevision = 3
	msg.ScopeCIDRs = []string{"10.10.0.0/16"}
	outcome, err := registry.updateTunnelScope(msg, testIdentity("tunnel"))
	if err != nil {
		t.Fatal(err)
	}
	if outcome.applied || outcome.revision != 4 {
		t.Fatalf("stale outcome = %+v, want revision 4 and applied=false", outcome)
	}
	res, err := registry.acquire(func() link.ProxyRequest {
		req := testProxyRequest(token, 4)
		req.ScopeCIDRs = []string{"10.20.0.0/16"}
		return req
	}(), now)
	if err != nil || res.Revision != 4 {
		t.Fatalf("stale update rewound policy: res=%+v err=%v", res, err)
	}
}

func TestWorkerScopeUpdateRefreshesGrant(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3, ScopeCIDRs: []string{"10.10.0.0/16"},
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: now.Add(time.Hour),
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	msg := link.ScopeUpdate{
		Type: link.ControlScopeUpdate, TaskID: "42", CompanyID: 7,
		ScopeRevision: 4, ScopeDomains: []string{"example.com"}, ScopeCIDRs: []string{"10.20.0.0/16"},
	}
	if outcome, err := registry.updateWorkerScope(msg, testIdentity("worker")); err != nil || !outcome.applied {
		t.Fatalf("apply = %+v, %v", outcome, err)
	}
	updated, ok := registry.workerGrantForTask("42")
	if !ok {
		t.Fatal("grant disappeared")
	}
	if updated.Revision != 4 || len(updated.Domains) != 1 || updated.Domains[0] != "example.com" {
		t.Fatalf("grant = %+v", updated)
	}
	msg.ScopeRevision = 2
	msg.ScopeDomains = nil
	msg.ScopeCIDRs = []string{"10.10.0.0/16"}
	outcome, err := registry.updateWorkerScope(msg, testIdentity("worker"))
	if err != nil || outcome.applied || outcome.revision != 4 {
		t.Fatalf("stale = %+v, %v", outcome, err)
	}
}
