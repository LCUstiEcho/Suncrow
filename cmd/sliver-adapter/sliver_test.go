//go:build linux

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/bishopfox/sliver/protobuf/clientpb"
)

func TestBeaconTiming(t *testing.T) {
	tests := []struct {
		name         string
		intervalNS   int64
		jitterNS     int64
		wantSeconds  int64
		wantJitterPc int64
	}{
		{name: "no jitter", intervalNS: 5_000_000_000, wantSeconds: 5},
		{name: "thirty percent", intervalNS: 5_000_000_000, jitterNS: 1_500_000_000, wantSeconds: 5, wantJitterPc: 30},
		{name: "clamp to one hundred", intervalNS: 5_000_000_000, jitterNS: 9_000_000_000, wantSeconds: 5, wantJitterPc: 100},
		{name: "empty interval", jitterNS: 1_000_000_000},
		{name: "negative", intervalNS: -1, jitterNS: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			seconds, percent := beaconTiming(test.intervalNS, test.jitterNS)
			if seconds != test.wantSeconds || percent != test.wantJitterPc {
				t.Fatalf("beaconTiming() = (%d, %d), want (%d, %d)", seconds, percent, test.wantSeconds, test.wantJitterPc)
			}
		})
	}
}

func TestJobSnapshotMirrorsGetJobs(t *testing.T) {
	job := &clientpb.Job{
		ID:          7,
		Name:        "https-prod",
		Description: "company listener",
		Protocol:    "https",
		Port:        443,
		Domains:     []string{"c2.example.test"},
		ProfileName: "prod-profile",
	}
	got := jobSnapshot(job)
	if got.ExternalJobID != "7" || got.Name != "https-prod" || got.Protocol != "https" ||
		got.Port != 443 || got.ProfileName != "prod-profile" {
		t.Fatalf("jobSnapshot() = %+v", got)
	}
	if len(got.Domains) != 1 || got.Domains[0] != "c2.example.test" {
		t.Fatalf("domains = %#v", got.Domains)
	}
	job.Domains[0] = "mutated"
	if got.Domains[0] != "c2.example.test" {
		t.Fatal("jobSnapshot aliases the Sliver job domains")
	}
}

func makeTestTLSBundle(t *testing.T, dnsNames []string, ips []net.IP) (credentialBundle, *x509.Certificate, string) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "multiplayer"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafCert, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "test-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	clientKeyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	bundle := credentialBundle{
		Cert:  string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER})),
		Key:   string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: clientKeyDER})),
		CA:    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		Token: "test-token",
	}
	sum := sha256.Sum256(leafDER)
	return bundle, leafCert, hex.EncodeToString(sum[:])
}

func TestSliverTLSConfigVerification(t *testing.T) {
	bundle, leafNoSAN, fingerprint := makeTestTLSBundle(t, nil, nil)
	verify := func(t *testing.T, serverName string, bundle credentialBundle, mode, fingerprint string, rawCert []byte) error {
		t.Helper()
		cfg, err := buildTLSConfig(serverName, bundle, mode, fingerprint)
		if err != nil {
			t.Fatalf("buildTLSConfig: %v", err)
		}
		return cfg.VerifyPeerCertificate([][]byte{rawCert}, nil)
	}

	t.Run("verify trusts the Sliver bundle CA without hostname matching", func(t *testing.T) {
		if err := verify(t, "sliver-server", bundle, "verify", "", leafNoSAN.Raw); err != nil {
			t.Fatalf("verify = %v", err)
		}
	})

	t.Run("pinned accepts matching fingerprint", func(t *testing.T) {
		if err := verify(t, "sliver-server", bundle, "pinned", fingerprint, leafNoSAN.Raw); err != nil {
			t.Fatalf("pinned = %v", err)
		}
	})

	t.Run("pinned rejects mismatched fingerprint", func(t *testing.T) {
		wrongBytes := []byte(fingerprint)
		if wrongBytes[len(wrongBytes)-1] == '0' {
			wrongBytes[len(wrongBytes)-1] = '1'
		} else {
			wrongBytes[len(wrongBytes)-1] = '0'
		}
		wrong := string(wrongBytes)
		if err := verify(t, "sliver-server", bundle, "pinned", wrong, leafNoSAN.Raw); err == nil {
			t.Fatal("pinned TLS accepted a mismatched fingerprint")
		}
	})

	t.Run("verify accepts Sliver SAN multiplayer for another endpoint host", func(t *testing.T) {
		sliverBundle, sliverLeaf, _ := makeTestTLSBundle(t, []string{"multiplayer"}, nil)
		if err := verify(t, "sliver-server", sliverBundle, "verify", "", sliverLeaf.Raw); err != nil {
			t.Fatalf("Sliver SAN trust = %v", err)
		}
	})

	t.Run("verify rejects certificate from another CA", func(t *testing.T) {
		_, otherLeaf, _ := makeTestTLSBundle(t, nil, nil)
		if err := verify(t, "sliver-server", bundle, "verify", "", otherLeaf.Raw); err == nil {
			t.Fatal("verify accepted a certificate from another CA")
		}
	})
}
