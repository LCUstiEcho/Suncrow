package db

import (
	"testing"
)

func TestOpenPortsForTargetsTxFiltersProtocol(t *testing.T) {
	d, as, _ := testSetup(t)
	t.Cleanup(func() { _ = d.Close() })
	const ip = "198.51.100.77"
	t.Cleanup(func() { d.Exec(`DELETE FROM assets WHERE type='ip' AND ip=$1`, ip) })
	if _, err := d.Exec(`DELETE FROM assets WHERE type='ip' AND ip=$1`, ip); err != nil {
		t.Fatal(err)
	}

	if _, err := as.UpsertIP(UpsertIPReq{
		IP: ip,
		OpenPorts: []PortService{
			{Port: 53, Protocol: "tcp", Service: "domain"},
			{Port: 53, Protocol: "udp", Service: "domain"},
			{Port: 161, Protocol: "udp", Service: "snmp"},
			{Port: 443, Protocol: "tcp", Service: "https"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := d.QueryRow(`SELECT cardinality(open_ports) FROM assets WHERE type='ip' AND ip=$1`, ip).Scan(&count); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := d.QueryRow(`SELECT array_to_json(open_ports)::text FROM assets WHERE type='ip' AND ip=$1`, ip).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if count != 4 {
		t.Fatalf("open_ports count = %d, want 4 (tcp/udp 53 must not collapse): %s", count, raw)
	}

	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	tcp, err := openPortsForTargetsTx(tx, []string{ip}, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	if tcp[ip] != "53,443" {
		t.Fatalf("tcp ports = %q, want 53,443", tcp[ip])
	}
	udp, err := openPortsForTargetsTx(tx, []string{ip}, "udp")
	if err != nil {
		t.Fatal(err)
	}
	if udp[ip] != "53,161" {
		t.Fatalf("udp ports = %q, want 53,161", udp[ip])
	}
	both, err := openPortsForTargetsTx(tx, []string{ip}, "both")
	if err != nil {
		t.Fatal(err)
	}
	if both[ip] != "53,161,443" {
		t.Fatalf("both ports = %q, want 53,161,443", both[ip])
	}
}
