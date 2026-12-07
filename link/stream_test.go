package link

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
)

func validProbe(now time.Time) ProxyRequest {
	return ProxyRequest{
		V: 1, Purpose: ProxyPurposeReachability, CompanyID: 7,
		Scheme: "http-connect", Host: "10.10.1.5", Port: 443,
		ScopeCIDRs: []string{"10.10.0.0/16"},
		Deadline:   now.Add(5 * time.Second), RequestID: "req-1",
	}
}

func TestStreamHeaderRoundTrip(t *testing.T) {
	now := time.Now()
	var buf bytes.Buffer
	if err := WriteStreamHeader(&buf, StreamKindProxy, validProbe(now)); err != nil {
		t.Fatal(err)
	}
	header, err := ReadStreamHeader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	req, err := DecodeProxyRequest(header, now)
	if err != nil {
		t.Fatal(err)
	}
	if req.CompanyID != 7 || req.Host != "10.10.1.5" || req.RequestID != "req-1" {
		t.Fatalf("decoded request = %+v", req)
	}
}

func TestReadStreamHeaderRejectsBadMagic(t *testing.T) {
	var header [12]byte
	copy(header[0:4], "NOPE")
	header[4] = StreamVersion
	header[5] = StreamKindProxy
	binary.BigEndian.PutUint32(header[8:12], 2)
	_, err := ReadStreamHeader(bytes.NewReader(header[:]))
	if !errors.Is(err, ErrProtocol) || !strings.Contains(err.Error(), "magic") {
		t.Fatalf("ReadStreamHeader = %v, want bad magic", err)
	}
}

func TestReadStreamHeaderRejectsOversizedJSON(t *testing.T) {
	var header [12]byte
	copy(header[0:4], StreamMagic)
	header[4] = StreamVersion
	header[5] = StreamKindProxy
	binary.BigEndian.PutUint32(header[8:12], maxStreamHeaderJSON+1)
	_, err := ReadStreamHeader(bytes.NewReader(header[:]))
	if !errors.Is(err, ErrProtocol) || !strings.Contains(err.Error(), "length") {
		t.Fatalf("ReadStreamHeader = %v, want length rejection", err)
	}
}

func TestDecodeProxyRequestRejectsTaskCredentials(t *testing.T) {
	now := time.Now()
	for _, mutate := range []func(*ProxyRequest){
		func(r *ProxyRequest) { r.TaskID = "task-1" },
		func(r *ProxyRequest) { r.EgressToken = "egress-token" },
	} {
		req := validProbe(now)
		mutate(&req)
		var buf bytes.Buffer
		if err := WriteStreamHeader(&buf, StreamKindProxy, req); err != nil {
			t.Fatal(err)
		}
		header, err := ReadStreamHeader(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeProxyRequest(header, now); !errors.Is(err, ErrProtocol) {
			t.Fatalf("DecodeProxyRequest = %v, want protocol rejection", err)
		}
	}
}

func TestDecodeProxyRequestRejectsBadDeadline(t *testing.T) {
	now := time.Now()
	for _, deadline := range []time.Time{now.Add(-time.Second), now.Add(31 * time.Second)} {
		req := validProbe(now)
		req.Deadline = deadline
		var buf bytes.Buffer
		if err := WriteStreamHeader(&buf, StreamKindProxy, req); err != nil {
			t.Fatal(err)
		}
		header, err := ReadStreamHeader(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeProxyRequest(header, now); !errors.Is(err, ErrProtocol) {
			t.Fatalf("deadline %s: DecodeProxyRequest = %v, want rejection", deadline, err)
		}
	}
}

func TestDecodeProxyRequestRejectsEmptyScope(t *testing.T) {
	now := time.Now()
	req := validProbe(now)
	req.ScopeCIDRs = nil
	var buf bytes.Buffer
	if err := WriteStreamHeader(&buf, StreamKindProxy, req); err != nil {
		t.Fatal(err)
	}
	header, err := ReadStreamHeader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeProxyRequest(header, now); !errors.Is(err, ErrProtocol) {
		t.Fatalf("DecodeProxyRequest = %v, want empty-scope rejection", err)
	}
}

func validTaskProxy(now time.Time) ProxyRequest {
	return ProxyRequest{
		V: 1, Purpose: ProxyPurposeTaskEgress, TaskID: "42",
		EgressToken:   "sc_egress_abcdefghijklmnopqrstuvwxyz0123456789",
		ScopeRevision: 17, CompanyID: 7, Scheme: "http-connect",
		Host: "10.10.1.5", Port: 443, ScopeCIDRs: []string{"10.10.0.0/16"},
		Deadline: now.Add(time.Minute), RequestID: "req-task-1",
	}
}

func TestDecodeAnyProxyRequestAcceptsTaskEgress(t *testing.T) {
	now := time.Now()
	var buf bytes.Buffer
	if err := WriteStreamHeader(&buf, StreamKindProxy, validTaskProxy(now)); err != nil {
		t.Fatal(err)
	}
	header, err := ReadStreamHeader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	req, err := DecodeAnyProxyRequest(header, now)
	if err != nil {
		t.Fatal(err)
	}
	if req.Purpose != ProxyPurposeTaskEgress || req.TaskID != "42" || req.ScopeRevision != 17 {
		t.Fatalf("decoded task request = %+v", req)
	}
}

func TestTaskProxyRejectsMissingReservationFields(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		edit func(*ProxyRequest)
	}{
		{"task", func(r *ProxyRequest) { r.TaskID = "" }},
		{"token", func(r *ProxyRequest) { r.EgressToken = "" }},
		{"revision", func(r *ProxyRequest) { r.ScopeRevision = 0 }},
		{"deadline", func(r *ProxyRequest) { r.Deadline = now.Add(10 * time.Minute) }},
		{"scheme", func(r *ProxyRequest) { r.Scheme = "http" }},
		{"scope", func(r *ProxyRequest) { r.ScopeCIDRs = nil }},
	}
	for _, tc := range cases {
		req := validTaskProxy(now)
		tc.edit(&req)
		if err := req.ValidateTaskProxy(now); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: ValidateTaskProxy = %v, want ErrProtocol", tc.name, err)
		}
	}
}

func TestDecodeEgressOpen(t *testing.T) {
	now := time.Now()
	body := EgressOpenRequest{
		V: 1, TaskID: "42", EgressToken: "sc_egress_abcdefghijklmnopqrstuvwxyz0123456789",
		ScopeRevision: 17, CompanyID: 7, Protocol: "auto",
		Deadline: now.Add(time.Minute), RequestID: "egress-1",
	}
	var buf bytes.Buffer
	if err := WriteStreamHeader(&buf, StreamKindEgress, body); err != nil {
		t.Fatal(err)
	}
	header, err := ReadStreamHeader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	req, err := DecodeEgressOpen(header, now)
	if err != nil {
		t.Fatal(err)
	}
	if req.TaskID != "42" || req.Protocol != "auto" {
		t.Fatalf("decoded egress request = %+v", req)
	}
	body.Protocol = "ftp"
	buf.Reset()
	if err := WriteStreamHeader(&buf, StreamKindEgress, body); err != nil {
		t.Fatal(err)
	}
	header, _ = ReadStreamHeader(&buf)
	if _, err := DecodeEgressOpen(header, now); !errors.Is(err, ErrProtocol) {
		t.Fatalf("DecodeEgressOpen accepted an invalid protocol: %v", err)
	}
}
