package server

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAgentMCPToolWhitelistSurvivesVisibilityChanges(t *testing.T) {
	pg := openToolsPG(t)
	key := fmt.Sprintf("mcp_whitelist_%d", time.Now().UnixNano())
	agent, err := pg.CreateAgent(key, "MCP whitelist test", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteAgent(agent.Key) })
	saveServer := func(suffix string) int64 {
		t.Helper()
		id, err := pg.SaveMCP(&db.MCPServer{
			Name:      fmt.Sprintf("t-whitelist-%s-%d", suffix, time.Now().UnixNano()),
			Transport: "http", URL: "http://127.0.0.1:9/mcp", Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pg.DeleteMCP(id) })
		if err := pg.SaveMCPTools(id, []db.MCPTool{{Name: "read"}, {Name: "write"}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := saveServer("a"), saveServer("b")
	if err := pg.SetAgentVisibilityKind(agent.ID, "mcp", []int64{first, second}); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetAgentMCPToolWhitelist(agent.ID, first, []string{"read"}); err != nil {
		t.Fatal(err)
	}

	check := func(want map[int64][]string) {
		t.Helper()
		got, err := pg.AgentMCPToolWhitelists(agent.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("whitelists = %#v, want %#v", got, want)
		}
	}
	check(map[int64][]string{first: {"read"}})

	// Re-saving the server list must not broaden a whitelist back to the whole server.
	if err := pg.SetAgentVisibilityKind(agent.ID, "mcp", []int64{first, second}); err != nil {
		t.Fatal(err)
	}
	check(map[int64][]string{first: {"read"}})
	if err := pg.ToggleVisibility(agent.ID, "mcp", first, false); err != nil {
		t.Fatal(err)
	}
	check(map[int64][]string{})
	if err := pg.ToggleVisibility(agent.ID, "mcp", first, true); err != nil {
		t.Fatal(err)
	}
	check(map[int64][]string{first: {"read"}})

	// The editor sees the stored restriction even while the server is disabled.
	if err := pg.ToggleVisibility(agent.ID, "mcp", first, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := pg.AgentMCPToolWhitelistConfig(agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, map[int64][]string{first: {"read"}}) {
		t.Fatalf("config whitelist lost while disabled: %#v", cfg)
	}

	// Empty means the legacy whole-server grant.
	if err := pg.SetAgentMCPToolWhitelist(agent.ID, first, nil); err != nil {
		t.Fatal(err)
	}
	check(map[int64][]string{})
}
