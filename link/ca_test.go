package link

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestCAIssueAndParseAgentIdentity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agent-ca")
	ca, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ca.Fingerprint() != again.Fingerprint() {
		t.Fatalf("CA fingerprint changed: %s != %s", ca.Fingerprint(), again.Fingerprint())
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, cert, err := ca.IssueClientCertificate(&key.PublicKey, "runner-123", "office", 90*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(der) == 0 || cert == nil {
		t.Fatal("issued certificate is empty")
	}
	id, err := AgentIDFromCertificate(cert)
	if err != nil {
		t.Fatal(err)
	}
	if id != "runner-123" {
		t.Fatalf("agent id = %q, want runner-123", id)
	}
	if cert.SerialNumber == nil || CertificateSerial(cert) == "" {
		t.Fatal("certificate serial is empty")
	}
	if cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Fatalf("extended key usage = %v", cert.ExtKeyUsage)
	}
}

func TestServerChainPinsCA(t *testing.T) {
	ca, err := LoadOrCreateCA(filepath.Join(t.TempDir(), "agent-ca"))
	if err != nil {
		t.Fatal(err)
	}
	serverCert, cert, err := ca.IssueServerCertificate([]string{"panel.test"}, []net.IP{net.ParseIP("127.0.0.1")}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPinnedServer(serverCert.Certificate, ca.CertPEM(), ca.Fingerprint()); err != nil {
		t.Fatalf("verify pinned server: %v", err)
	}
	other, err := LoadOrCreateCA(filepath.Join(t.TempDir(), "other-ca"))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPinnedServer(serverCert.Certificate, ca.CertPEM(), other.Fingerprint()); err == nil {
		t.Fatal("server certificate verified against the wrong pinned CA")
	}
	if cert.DNSNames[0] != "panel.test" {
		t.Fatalf("server DNS names = %v", cert.DNSNames)
	}
}

func TestParseCSR(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "agent"},
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	csr, err := ParseCSR(csrPEM)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := csr.PublicKey.(*ecdsa.PublicKey); !ok {
		t.Fatalf("CSR public key = %T", csr.PublicKey)
	}
}

func TestTLSClientConfigRejectsMissingPin(t *testing.T) {
	if _, err := NewTLSClientConfig(TLSClientConfig{}); err == nil {
		t.Fatal("empty pin accepted")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: key}
	if _, err := NewTLSClientConfig(TLSClientConfig{CAPin: "sha256:abc", Certificate: cert}); err == nil {
		t.Fatal("short pin accepted")
	}
}
