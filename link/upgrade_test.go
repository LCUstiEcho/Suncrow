package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

func TestUpgradeAndYamuxHello(t *testing.T) {
	ca, err := LoadOrCreateCA(filepath.Join(t.TempDir(), "agent-ca"))
	if err != nil {
		t.Fatal(err)
	}
	serverCert, _, err := ca.IssueServerCertificate([]string{"localhost"}, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, issued, err := ca.IssueClientCertificate(&clientKey.PublicKey, "runner-test", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	clientTLS, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: issued.Raw}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
	)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agent/link" {
			http.NotFound(w, r)
			return
		}
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client cert required", http.StatusUnauthorized)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		if _, err := fmt.Fprintf(rw,
			"HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n",
			UpgradeProtocol); err != nil {
			done <- err
			return
		}
		if err := rw.Flush(); err != nil {
			done <- err
			return
		}
		cfg := yamux.DefaultConfig()
		cfg.LogOutput = io.Discard
		session, err := yamux.Server(conn, cfg)
		if err != nil {
			done <- err
			return
		}
		defer session.Close()
		stream, err := session.AcceptStream()
		if err != nil {
			done <- err
			return
		}
		defer stream.Close()
		var hello Hello
		if err := json.NewDecoder(stream).Decode(&hello); err != nil {
			done <- err
			return
		}
		if err := json.NewEncoder(stream).Encode(Welcome{Type: "welcome", Protocol: ProtocolVersion, HeartbeatSeconds: 1}); err != nil {
			done <- err
			return
		}
		var hb Heartbeat
		if err := json.NewDecoder(stream).Decode(&hb); err != nil {
			done <- err
			return
		}
		if hello.AgentID != "runner-test" || hb.Type != "heartbeat" {
			done <- fmt.Errorf("unexpected hello=%+v heartbeat=%+v", hello, hb)
			return
		}
		done <- nil
	}))
	ts.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.VerifyClientCertIfGiven,
		ClientCAs:    poolWith(ca),
		NextProtos:   []string{"http/1.1"},
	}
	ts.Config.ErrorLog = log.New(io.Discard, "", 0)
	ts.StartTLS()
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := DialUpgrade(ctx, ts.URL, TLSClientConfig{
		CAPEM:       ca.CertPEM(),
		CAPin:       ca.Fingerprint(),
		Certificate: clientTLS,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	session, err := yamux.Client(conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stream, err := session.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	enc := json.NewEncoder(stream)
	dec := json.NewDecoder(stream)
	if err := enc.Encode(Hello{Type: "hello", Protocol: ProtocolVersion, AgentID: "runner-test", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	var welcome Welcome
	if err := dec.Decode(&welcome); err != nil {
		t.Fatal(err)
	}
	if welcome.Type != "welcome" {
		t.Fatalf("welcome = %+v", welcome)
	}
	if err := enc.Encode(Heartbeat{Type: "heartbeat"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	other, err := LoadOrCreateCA(filepath.Join(t.TempDir(), "other-ca"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DialUpgrade(ctx, ts.URL, TLSClientConfig{
		CAPEM:       ca.CertPEM(),
		CAPin:       other.Fingerprint(),
		Certificate: clientTLS,
	}); err == nil {
		t.Fatal("upgrade accepted the wrong pinned CA")
	}
}

func poolWith(ca *CA) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(ca.Certificate())
	return pool
}
