package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// UpdateMCPHealth stores the connect error redacted and capped, so the admin
// page (and any read path) never expose server URL credentials or unbounded
// third-party text.
func TestUpdateMCPHealthSanitizesStoredError(t *testing.T) {
	pg := openToolsPG(t)
	id, err := pg.SaveMCP(&db.MCPServer{
		Name:      fmt.Sprintf("t-health-redact-%d", time.Now().UnixNano()),
		Transport: "http",
		URL:       "https://user:secret@mcp.example.com/mcp?token=abc123",
		Enabled:   false,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteMCP(id) })

	raw := `connect: Post "https://user:secret@mcp.example.com/mcp?token=abc123": dial tcp: i/o timeout api_key=sk-live-xyz ` + strings.Repeat("z", 400)
	if err := pg.UpdateMCPHealth(id, false, raw); err != nil {
		t.Fatal(err)
	}
	list, err := pg.ListMCP()
	if err != nil {
		t.Fatal(err)
	}
	var got *db.MCPServer
	for _, m := range list {
		if m.ID == id {
			got = m
		}
	}
	if got == nil || got.LastConnectErr == nil {
		t.Fatal("last_connect_err was not stored")
	}
	stored := *got.LastConnectErr
	for _, leak := range []string{"secret", "abc123", "sk-live-xyz"} {
		if strings.Contains(stored, leak) {
			t.Fatalf("stored error leaks %q: %s", leak, stored)
		}
	}
	if !strings.Contains(stored, "https://mcp.example.com/mcp") {
		t.Fatalf("host/path should remain: %s", stored)
	}
	if n := len([]rune(stored)); n > 241 {
		t.Fatalf("stored error not capped: %d runes", n)
	}
}
