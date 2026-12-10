package linkclient

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	pivotCertFile = "pivot-server.crt"
	pivotKeyFile  = "pivot-server.key"
	pivotCertTTL  = 365 * 24 * time.Hour
)

func loadOrCreatePivotCertificate(
	dataDir string, listenIP netip.Addr,
) (tls.Certificate, string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return tls.Certificate{}, "", errors.New("agent data dir is required for a pivot listener")
	}
	dir := filepath.Join(dataDir, "pivot")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("create pivot cert dir: %w", err)
	}
	certPath := filepath.Join(dir, pivotCertFile)
	keyPath := filepath.Join(dir, pivotKeyFile)
	if cert, err := loadPivotCertificate(certPath, keyPath); err == nil {
		return cert, pivotFingerprint(cert.Certificate[0]), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		// A corrupt or expired pair is regenerated rather than silently
		// disabling the listener. The new fingerprint is logged at startup.
		if !isPivotCertificateExpired(err) {
			return tls.Certificate{}, "", err
		}
	}
	cert, der, err := generatePivotCertificate(listenIP)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(cert.PrivateKey.(*ecdsa.PrivateKey))
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("marshal pivot key: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("write pivot key: %w", err)
	}
	if err := writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("write pivot cert: %w", err)
	}
	return cert, pivotFingerprint(der), nil
}

func loadPivotCertificate(certPath, keyPath string) (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return tls.Certificate{}, os.ErrNotExist
		}
		return tls.Certificate{}, fmt.Errorf("load pivot certificate: %w", err)
	}
	if len(cert.Certificate) == 0 {
		return tls.Certificate{}, errors.New("pivot certificate has no leaf")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse pivot certificate: %w", err)
	}
	if time.Now().After(leaf.NotAfter) {
		return tls.Certificate{}, errPivotCertificateExpired
	}
	cert.Leaf = leaf
	return cert, nil
}

var errPivotCertificateExpired = errors.New("pivot certificate has expired")

func isPivotCertificateExpired(err error) bool {
	return errors.Is(err, errPivotCertificateExpired)
}

func generatePivotCertificate(listenIP netip.Addr) (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("generate pivot key: %w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("generate pivot serial: %w", err)
	}
	now := time.Now()
	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	if listenIP.IsValid() && !listenIP.IsUnspecified() {
		ips = append(ips, net.IP(listenIP.AsSlice()))
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "suncrow-pivot"},
		NotBefore:    now.Add(-5 * time.Minute),
		NotAfter:     now.Add(pivotCertTTL),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost", "suncrow-pivot"},
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("create pivot certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("parse generated pivot certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, der, nil
}

func pivotFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// PivotFingerprint returns the pinned fingerprint this agent will present on
// its pivot listener, creating the persistent certificate on first use.
func PivotFingerprint(dataDir string) (string, error) {
	_, fingerprint, err := loadOrCreatePivotCertificate(dataDir, netip.Addr{})
	return fingerprint, err
}

func normalizePivotFingerprint(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.TrimPrefix(value, "sha256:")
	if len(value) != sha256.Size*2 {
		return "", errors.New("pivot certificate fingerprint must be sha256:<64 hex chars>")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", errors.New("pivot certificate fingerprint is not valid hex")
	}
	return value, nil
}

func pivotTLSClientConfig(fingerprint string) (*tls.Config, error) {
	normalized, err := normalizePivotFingerprint(fingerprint)
	if err != nil {
		return nil, err
	}
	expected, _ := hex.DecodeString(normalized)
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // replaced by the pinned fingerprint check below
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("pivot server presented no certificate")
			}
			leaf := state.PeerCertificates[0]
			now := time.Now()
			if now.Add(5*time.Minute).Before(leaf.NotBefore) || now.Add(-5*time.Minute).After(leaf.NotAfter) {
				return errors.New("pivot server certificate is outside its validity window")
			}
			sum := sha256.Sum256(leaf.Raw)
			if !hmac.Equal(sum[:], expected) {
				return errors.New("pivot server certificate fingerprint mismatch")
			}
			return nil
		},
	}, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
