package db

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func TestApplyDHCPLeaseSnapshots(t *testing.T) {
	d, err := Open(scratchDSN(t, "dhcp_leases"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store, scope, _ := newADPlaneTestScope(t, d, "DHCP")

	makeHost := func(key, name string) int64 {
		t.Helper()
		refID := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", key, name)
		if _, err := d.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state)
VALUES ($1,$2,$3,$4,'workgroup')`, refID, scope.ID, key, name); err != nil {
			t.Fatal(err)
		}
		return refID
	}
	hostA := makeHost("dhcp-host-a", "DHCPA")
	hostB := makeHost("dhcp-host-b", "DHCPB")

	var networkScopeID int64
	if err := d.QueryRow(`
INSERT INTO network_scopes(owner_scope_id, scope_key, name, scope_kind)
VALUES ($1,'lab-dhcp','Lab DHCP','manual')
RETURNING id`, scope.ID).Scan(&networkScopeID); err != nil {
		t.Fatal(err)
	}

	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	tp := func(value time.Time) *time.Time { return &value }
	src := assetplane.SourceRuntime{ID: 61, SourceKind: "dhcp_lease"}
	lease := func(id, ip, mac string, from, to time.Time, extra map[string]any) assetplane.DHCPLease {
		return assetplane.DHCPLease{
			LeaseID: id, IPAddress: ip, MACAddress: mac, Hostname: "dhcp-client",
			NetworkScopeID: networkScopeID, ValidFrom: tp(from), ValidTo: tp(to), Extra: extra,
		}
	}

	first := lease("lease-1", "10.20.0.10", "aa:bb:cc:dd:ee:01", base, base.Add(2*time.Hour), map[string]any{
		"password": "plain-secret", "api_token": "token-secret", "safe": "visible",
	})
	result, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostA, src, &assetplane.DHCPLeaseSnapshot{
		Full: true, StartedAt: base, Leases: []assetplane.DHCPLease{first},
	})
	if err != nil {
		t.Fatalf("apply initial DHCP lease: %v", err)
	}
	if result.Counts["dhcp_lease"] != 1 {
		t.Fatalf("dhcp counts=%v, want 1", result.Counts)
	}

	var (
		addressID int64
		mac       string
		validTo   time.Time
		sourceRef string
	)
	if err := d.QueryRow(`
SELECT id, mac_address, valid_to, source_ref
FROM intranet_host_addresses
WHERE owner_scope_id=$1 AND host_ref_id=$2 AND ip_address=$3::inet AND valid_to > $4::timestamptz`,
		scope.ID, hostA, "10.20.0.10", base).Scan(&addressID, &mac, &validTo, &sourceRef); err != nil {
		t.Fatal(err)
	}
	if mac != "aa:bb:cc:dd:ee:01" || !validTo.Equal(base.Add(2*time.Hour)) {
		t.Fatalf("initial lease mac=%q valid_to=%v", mac, validTo)
	}
	if !strings.HasPrefix(sourceRef, "dhcp_lease_lease:") {
		t.Fatalf("lease source_ref=%q", sourceRef)
	}

	// Renewing the same lease updates the active occupancy row in place.
	renewed := lease("lease-1", "10.20.0.10", "AA:BB:CC:DD:EE:01", base.Add(15*time.Minute), base.Add(4*time.Hour), nil)
	if _, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostA, src, &assetplane.DHCPLeaseSnapshot{
		Full: true, StartedAt: base.Add(20 * time.Minute), Leases: []assetplane.DHCPLease{renewed},
	}); err != nil {
		t.Fatalf("renew DHCP lease: %v", err)
	}
	var (
		activeRows int
		renewedTo  time.Time
		renewedMac string
	)
	if err := d.QueryRow(`
SELECT count(*), MAX(valid_to), MAX(mac_address)
FROM intranet_host_addresses
WHERE owner_scope_id=$1 AND host_ref_id=$2 AND ip_address=$3::inet AND valid_to > $4::timestamptz`,
		scope.ID, hostA, "10.20.0.10", base.Add(20*time.Minute)).Scan(&activeRows, &renewedTo, &renewedMac); err != nil {
		t.Fatal(err)
	}
	if activeRows != 1 || !renewedTo.Equal(base.Add(4*time.Hour)) || renewedMac != "AA:BB:CC:DD:EE:01" {
		t.Fatalf("renewed lease rows=%d valid_to=%v mac=%q", activeRows, renewedTo, renewedMac)
	}

	// Reusing the address on another host closes the previous occupancy rather
	// than overwriting its history.
	reused := lease("lease-2", "10.20.0.10", "aa:bb:cc:dd:ee:02", base.Add(30*time.Minute), base.Add(90*time.Minute), nil)
	if _, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostB, src, &assetplane.DHCPLeaseSnapshot{
		Full: true, StartedAt: base.Add(30 * time.Minute), Leases: []assetplane.DHCPLease{reused},
	}); err != nil {
		t.Fatalf("reuse DHCP lease on host B: %v", err)
	}
	var hostAClosedAt time.Time
	if err := d.QueryRow(`
SELECT valid_to FROM intranet_host_addresses
WHERE id=$1`, addressID).Scan(&hostAClosedAt); err != nil {
		t.Fatal(err)
	}
	if !hostAClosedAt.Equal(base.Add(30 * time.Minute)) {
		t.Fatalf("host A occupancy closed at %v, want %v", hostAClosedAt, base.Add(30*time.Minute))
	}
	var activeTotal int
	if err := d.QueryRow(`
SELECT count(*) FROM intranet_host_addresses
WHERE owner_scope_id=$1 AND ip_address=$2::inet AND valid_to > $3::timestamptz`,
		scope.ID, "10.20.0.10", base.Add(30*time.Minute)).Scan(&activeTotal); err != nil {
		t.Fatal(err)
	}
	if activeTotal != 1 {
		t.Fatalf("active IP occupancies=%d, want 1", activeTotal)
	}

	// A full empty snapshot closes remaining active DHCP leases while leaving
	// their history in place.
	staleResult, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostB, src, &assetplane.DHCPLeaseSnapshot{
		Full: true, StartedAt: base.Add(45 * time.Minute), Leases: nil,
	})
	if err != nil {
		t.Fatalf("apply full empty DHCP snapshot: %v", err)
	}
	if staleResult.Stale != 1 {
		t.Fatalf("stale leases=%d, want 1", staleResult.Stale)
	}
	var historyRows int
	if err := d.QueryRow(`
SELECT count(*) FROM intranet_host_addresses
WHERE owner_scope_id=$1 AND ip_address=$2::inet`,
		scope.ID, "10.20.0.10").Scan(&historyRows); err != nil {
		t.Fatal(err)
	}
	if historyRows != 2 {
		t.Fatalf("address history rows=%d, want 2", historyRows)
	}

	// Sensitive extra values are dropped before reaching observations.
	var evidenceText string
	if err := d.QueryRow(`
SELECT COALESCE(string_agg(evidence::text, ' '), '')
FROM asset_observations
WHERE asset_ref_id=$1 AND method LIKE 'dhcp-lease:%'`, hostA).Scan(&evidenceText); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"plain-secret", "token-secret"} {
		if strings.Contains(evidenceText, secret) {
			t.Fatalf("DHCP observation leaked %q: %s", secret, evidenceText)
		}
	}
	if !strings.Contains(evidenceText, "visible") {
		t.Fatalf("DHCP observation lost safe extra: %s", evidenceText)
	}

	// Leases without an explicit network scope are still valid occupancies.
	if _, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostA, src, &assetplane.DHCPLeaseSnapshot{
		Full: false, StartedAt: base.Add(50 * time.Minute), Leases: []assetplane.DHCPLease{{
			LeaseID: "lease-unscoped", IPAddress: "10.20.0.20", MACAddress: "aa:bb:cc:dd:ee:03",
		}},
	}); err != nil {
		t.Fatalf("apply DHCP lease without network scope: %v", err)
	}

	// Invalid addresses and foreign network scopes are rejected.
	if _, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostA, src, &assetplane.DHCPLeaseSnapshot{
		Full: false, StartedAt: base.Add(time.Hour), Leases: []assetplane.DHCPLease{{
			IPAddress: "not-an-ip", NetworkScopeID: networkScopeID,
		}},
	}); err == nil {
		t.Fatal("expected invalid DHCP address to fail")
	}
	if _, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostA, src, &assetplane.DHCPLeaseSnapshot{
		Full: false, StartedAt: base.Add(time.Hour), Leases: []assetplane.DHCPLease{{
			IPAddress: "10.20.0.11", NetworkScopeID: 99999999,
		}},
	}); err == nil {
		t.Fatal("expected unknown network scope to fail")
	}
	if _, err := store.ApplyDHCPLeaseSnapshot(scope.ID, hostA, src, &assetplane.DHCPLeaseSnapshot{
		Full: false, StartedAt: base.Add(time.Hour), Leases: []assetplane.DHCPLease{{
			IPAddress: "10.20.0.12", ValidFrom: tp(base.Add(2 * time.Hour)), ValidTo: tp(base.Add(time.Hour)),
		}},
	}); err == nil {
		t.Fatal("expected valid_to before valid_from to fail")
	}

	// Hosts cannot be addressed through a different owner scope.
	store2, scope2, _ := newADPlaneTestScope(t, d, "DHCP Other")
	if _, err := store2.ApplyDHCPLeaseSnapshot(scope2.ID, hostA, src, &assetplane.DHCPLeaseSnapshot{
		Full: false, StartedAt: base.Add(time.Hour), Leases: []assetplane.DHCPLease{{
			IPAddress: "10.20.0.12",
		}},
	}); !errors.Is(err, ErrAssetPlaneNotFound) {
		t.Fatalf("cross-scope DHCP apply error=%v, want ErrAssetPlaneNotFound", err)
	}
}
