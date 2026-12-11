package linkclient

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LCUstiEcho/suncrow/link"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

func TestAuthenticateBridgeConnAcceptsCredential(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	go func() {
		_, _ = client.Write(append(
			sandbox.EncodeBridgeAuth("sc_egress_ok"), []byte("CONNECT example.com:443 HTTP/1.1\r\n")...,
		))
		_ = client.Close()
	}()
	reader, err := authenticateBridgeConn(server, "sc_egress_ok")
	if err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != "CONNECT example.com:443 HTTP/1.1\r\n" {
		t.Fatalf("payload after prelude = %q", rest)
	}
}

func TestAuthenticateBridgeConnRejectsWrongCredential(t *testing.T) {
	for _, want := range []string{"", "sc_egress_expected"} {
		server, client := net.Pipe()
		go func() {
			_, _ = client.Write(sandbox.EncodeBridgeAuth("sc_egress_other"))
			_ = client.Close()
		}()
		if _, err := authenticateBridgeConn(server, want); err == nil {
			t.Fatalf("credential %q was accepted", want)
		}
		_ = server.Close()
	}
}

func TestAuthenticateBridgeConnRejectsLegacyClient(t *testing.T) {
	server, client := net.Pipe()
	go func() {
		_, _ = client.Write([]byte("CONNECT example.com:443 HTTP/1.1\r\n"))
		_ = client.Close()
	}()
	_ = server.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := authenticateBridgeConn(server, "sc_egress_token"); err == nil {
		t.Fatal("a client without a prelude was accepted")
	}
	_ = server.Close()
}

func TestBridgeManagerTokenForTaskFollowsLifecycle(t *testing.T) {
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-token", TaskID: "77",
		CompanyID: 7, ScopeRevision: 1,
		Token:     "sc_egress_token_" + uuid.NewString(),
		ExpiresAt: time.Now().Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	m := newBridgeManager(
		t.Context(), nil, testIdentity("worker"), registry, "127.0.0.1:0", "", t.TempDir(),
	)
	if m == nil {
		t.Fatal("bridge manager was not created")
	}
	defer m.close()
	if _, err := m.start("77"); err != nil {
		t.Fatal(err)
	}
	if got := m.tokenForTask("77"); got != grant.Token {
		t.Fatalf("token = %q, want the grant token", got)
	}
	if got := m.tokenForTask("78"); got != "" {
		t.Fatalf("unknown task token = %q", got)
	}
	m.stopReservation(grant.ReservationID)
	if got := m.tokenForTask("77"); got != "" {
		t.Fatalf("token survived bridge stop: %q", got)
	}
}
