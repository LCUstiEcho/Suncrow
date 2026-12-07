package linkclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
)

func TestBridgeStartFailsWhenMappingCannotBeWritten(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(dataDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: time.Now().Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	m := newBridgeManager(
		context.Background(), nil, testIdentity("worker"), registry, "127.0.0.1:0", "", dataDir,
	)
	if m == nil {
		t.Fatal("bridge manager was not created")
	}
	if _, err := m.start("42"); err == nil {
		t.Fatal("start succeeded although the mapping file could not be written")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.bridges) != 0 {
		t.Fatalf("failed bridge is still tracked: %+v", m.bridges)
	}
}

func TestBridgeStartWritesTaskMapping(t *testing.T) {
	dataDir := t.TempDir()
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: time.Now().Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	m := newBridgeManager(
		context.Background(), nil, testIdentity("worker"), registry, "127.0.0.1:0", "", dataDir,
	)
	if m == nil {
		t.Fatal("bridge manager was not created")
	}
	defer m.close()
	if _, err := m.start("42"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "egress", "42.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		TaskID    string `json:"task_id"`
		ProxyURL  string `json:"proxy_url"`
		Socks5URL string `json:"socks5_url"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if record.TaskID != "42" {
		t.Fatalf("task_id = %q", record.TaskID)
	}
	if !strings.HasPrefix(record.ProxyURL, "http://127.0.0.1:") ||
		!strings.HasPrefix(record.Socks5URL, "socks5://127.0.0.1:") {
		t.Fatalf("bridge URLs = %q / %q", record.ProxyURL, record.Socks5URL)
	}
}

func TestBridgeStartUsesAdvertisedHost(t *testing.T) {
	dataDir := t.TempDir()
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: time.Now().Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	m := newBridgeManager(
		context.Background(), nil, testIdentity("worker"), registry,
		"0.0.0.0:0", "host.docker.internal", dataDir,
	)
	if m == nil {
		t.Fatal("bridge manager was not created")
	}
	defer m.close()
	if _, err := m.start("42"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "egress", "42.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		ProxyURL  string `json:"proxy_url"`
		Socks5URL string `json:"socks5_url"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(record.ProxyURL, "http://host.docker.internal:") ||
		!strings.HasPrefix(record.Socks5URL, "socks5://host.docker.internal:") {
		t.Fatalf("bridge URLs = %q / %q", record.ProxyURL, record.Socks5URL)
	}
}

func TestNormalizeBridgeAdvertise(t *testing.T) {
	for _, tc := range []struct {
		in    string
		want  string
		error bool
	}{
		{in: "", want: ""},
		{in: "host.docker.internal", want: "host.docker.internal"},
		{in: "172.17.0.1", want: "172.17.0.1"},
		{in: "[fd00::1]", want: "fd00::1"},
		{in: "host.docker.internal:8080", error: true},
		{in: "http://host.docker.internal", error: true},
	} {
		got, err := normalizeBridgeAdvertise(tc.in)
		if tc.error {
			if err == nil {
				t.Errorf("normalizeBridgeAdvertise(%q) = %q, want error", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("normalizeBridgeAdvertise(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestBridgeRejectsInvalidAdvertiseAtStart(t *testing.T) {
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: time.Now().Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	m := newBridgeManager(
		context.Background(), nil, testIdentity("worker"), registry,
		"127.0.0.1:0", "host.docker.internal:8080", t.TempDir(),
	)
	if m == nil {
		t.Fatal("bridge manager was not created")
	}
	if _, err := m.start("42"); err == nil || !strings.Contains(err.Error(), "misconfigured") {
		t.Fatalf("start with invalid advertise = %v, want a configuration error", err)
	}
}

func TestBridgeStartRestoresMissingMapping(t *testing.T) {
	dataDir := t.TempDir()
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: time.Now().Add(time.Hour), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	m := newBridgeManager(
		context.Background(), nil, testIdentity("worker"), registry, "127.0.0.1:0", "", dataDir,
	)
	if m == nil {
		t.Fatal("bridge manager was not created")
	}
	defer m.close()
	if _, err := m.start("42"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dataDir, "egress", "42.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := m.start("42"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("mapping was not restored: %v", err)
	}
}

func TestBridgeExpiryRemovesMapping(t *testing.T) {
	dataDir := t.TempDir()
	registry := newReservationRegistry()
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, ReservationID: "res-1", TaskID: "42",
		CompanyID: 7, ScopeRevision: 3,
		Token:     "sc_egress_testtoken0000000000000000000000",
		ExpiresAt: time.Now().Add(150 * time.Millisecond), ScopeCIDRs: []string{"10.10.0.0/16"},
	}
	if err := registry.installWorkerGrant(grant, testIdentity("worker")); err != nil {
		t.Fatal(err)
	}
	m := newBridgeManager(
		context.Background(), nil, testIdentity("worker"), registry, "127.0.0.1:0", "", dataDir,
	)
	if m == nil {
		t.Fatal("bridge manager was not created")
	}
	if _, err := m.start("42"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dataDir, "egress", "42.json")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			m.mu.Lock()
			tracked := len(m.bridges)
			m.mu.Unlock()
			if tracked != 0 {
				t.Fatalf("expired bridge is still tracked: %+v", m.bridges)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("expired bridge did not remove its mapping file")
}
