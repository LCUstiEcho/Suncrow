package linkclient

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
)

func probeRequest(companyID int64) link.ProxyRequest {
	return link.ProxyRequest{
		V: 1, Purpose: link.ProxyPurposeReachability, CompanyID: companyID,
		Scheme: "http-connect", Host: "10.0.0.1", Port: 443,
		ScopeCIDRs: []string{"10.0.0.0/8"},
		Deadline:   time.Now().Add(5 * time.Second), RequestID: "probe-1",
	}
}

func TestServeProxyStreamRejectsForeignCompany(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		_ = link.WriteStreamHeader(client, link.StreamKindProxy, probeRequest(2))
	}()

	err := serveProxyStream(
		context.Background(), server, &Identity{CompanyID: 1},
		newReservationRegistry(), newActiveProxyRegistry(), nil, false,
	)
	if err == nil || !strings.Contains(err.Error(), "does not match agent company") {
		t.Fatalf("serveProxyStream = %v, want company mismatch", err)
	}
}

func TestServeProxyStreamRequiresIdentityCompany(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		_ = link.WriteStreamHeader(client, link.StreamKindProxy, probeRequest(1))
	}()

	err := serveProxyStream(
		context.Background(), server, &Identity{},
		newReservationRegistry(), newActiveProxyRegistry(), nil, false,
	)
	if err == nil || !strings.Contains(err.Error(), "no company binding") {
		t.Fatalf("serveProxyStream = %v, want missing company binding", err)
	}
}
