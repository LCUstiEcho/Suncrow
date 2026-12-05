package server

import (
	"context"
	"net/netip"
	"testing"
)

// A Clash/Mihomo fake-IP resolver answers every model host with an address in
// 198.18.0.0/15. The opt-in lets an HTTPS domain endpoint dial that answer while
// keeping IP literals and plain HTTP under the strict guard.
func TestLLMModelsTrustFakeIPForDomainEndpoint(t *testing.T) {
	t.Setenv(LLMPrivateEndpointsEnv, "")
	t.Setenv(LLMTrustFakeIPEnv, "")

	s := &Server{modelLookupIP: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.18.0.247")}, nil
	}}
	if _, err := newModelURLGuard(s).validateURL(context.Background(), "https://opencode.ai/inference/go/openai/v1", "endpoint"); err == nil {
		t.Fatal("fake-IP domain allowed without the opt-in")
	}

	t.Setenv(LLMTrustFakeIPEnv, "1")
	guard := newModelURLGuard(s)
	if _, err := guard.validateURL(context.Background(), "https://opencode.ai/inference/go/openai/v1", "endpoint"); err != nil {
		t.Fatalf("fake-IP HTTPS domain refused: %v", err)
	}
	if err := guard.blockDial("tcp", "198.18.0.247:443", nil); err != nil {
		t.Fatalf("fake-IP dial refused after validation: %v", err)
	}

	// The opt-in is for names, not for addresses or plain HTTP.
	if _, err := guard.validateURL(context.Background(), "https://198.18.0.247/v1", "endpoint"); err == nil {
		t.Fatal("fake-IP literal allowed")
	}
	if _, err := guard.validateURL(context.Background(), "http://opencode.ai/inference/go/openai/v1", "endpoint"); err == nil {
		t.Fatal("fake-IP plain HTTP allowed")
	}
}
