package db

import (
	"strings"
	"testing"
)

func TestSanitizeMCPConnectErrorRedactsSecretsAndCaps(t *testing.T) {
	raw := "Post \"https://user:p%40ss@mcp.example.com/mcp?token=abc123&x=1#frag\": dial tcp: i/o timeout token=supersecret password=hunter2 "
	got := SanitizeMCPConnectError(raw)
	for _, leak := range []string{"user", "p%40ss", "abc123", "supersecret", "hunter2", "frag"} {
		if strings.Contains(got, leak) {
			t.Fatalf("sanitized text still leaks %q: %s", leak, got)
		}
	}
	if !strings.Contains(got, "https://mcp.example.com/mcp") {
		t.Fatalf("host/path should stay readable: %s", got)
	}
	if !strings.Contains(got, "token=[redacted]") || !strings.Contains(got, "password=[redacted]") {
		t.Fatalf("credential key/value not redacted: %s", got)
	}
	long := strings.Repeat("x", 600)
	capped := SanitizeMCPConnectError(long)
	if n := len([]rune(capped)); n != mcpTextMaxRunes+1 {
		t.Fatalf("capped length = %d, want %d (+ ellipsis)", n, mcpTextMaxRunes+1)
	}
	if got := SanitizeMCPConnectError("  "); got != "connect failed" {
		t.Fatalf("empty error = %q", got)
	}
}
