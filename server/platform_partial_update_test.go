package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// update_custom_tool only changes the fields the caller passed: omitted
// description/schema/agents/deferred/kind/exec/enabled keep their stored value
// instead of being reset to empty/default.
func TestUpdateCustomToolKeepsOmittedFields(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	pg := s.m.PG()
	const key = "t_partial_upd"
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM tools WHERE key=$1`, key) })
	create, update := s.toolCreateCustomTool(), s.toolUpdateCustomTool()
	run := func(label, op, body string) (string, bool) {
		t.Helper()
		tool := create
		if op == "update" {
			tool = update
		}
		res, err := tool.Call(context.Background(), json.RawMessage(body), nil)
		if err != nil {
			t.Fatalf("%s: Go error %v", label, err)
		}
		return res.Flatten(), res.IsError
	}
	if out, isErr := run("create", "create", `{"key":"t_partial_upd","description":"desc one","kind":"command","exec":{"command":"echo hi"},"schema":{"type":"object","properties":{"q":{"type":"string"}}},"agents":["worker","planner"],"deferred":true}`); isErr {
		t.Fatalf("create: %s", out)
	}
	if out, isErr := run("disable", "update", `{"key":"t_partial_upd","enabled":false}`); isErr {
		t.Fatalf("update enabled: %s", out)
	}
	got, err := pg.GetTool(key)
	if err != nil || got == nil {
		t.Fatalf("GetTool: %v %v", got, err)
	}
	if got.Enabled {
		t.Error("enabled was not updated to false")
	}
	if got.Description != "desc one" {
		t.Errorf("description was reset: %q", got.Description)
	}
	if len(got.Agents) != 2 || got.Agents[0] != "worker" || got.Agents[1] != "planner" {
		t.Errorf("agents were reset: %v", got.Agents)
	}
	if !got.Deferred {
		t.Error("deferred was reset")
	}
	if got.Kind != "command" || !strings.Contains(string(got.Exec), "echo hi") {
		t.Errorf("kind/exec were reset: kind=%q exec=%s", got.Kind, got.Exec)
	}
	if !strings.Contains(string(got.Schema), `"q"`) {
		t.Errorf("schema was reset: %s", got.Schema)
	}

	// An explicit empty agents array unbinds every agent; the rest stays.
	if out, isErr := run("unbind", "update", `{"key":"t_partial_upd","agents":[]}`); isErr {
		t.Fatalf("update agents: %s", out)
	}
	got, _ = pg.GetTool(key)
	if len(got.Agents) != 0 {
		t.Errorf("explicit empty agents did not unbind: %v", got.Agents)
	}
	if got.Description != "desc one" || got.Kind != "command" {
		t.Errorf("unrelated fields changed on agents update: %+v", got)
	}

	// Changing kind to a callable kind without exec is refused rather than
	// silently carrying an incompatible exec over.
	if out, isErr := run("kind-without-exec", "update", `{"key":"t_partial_upd","kind":"http"}`); !isErr {
		t.Fatalf("kind change without exec must fail: %s", out)
	}
	if got, _ = pg.GetTool(key); got.Kind != "command" {
		t.Errorf("refused update changed kind to %q", got.Kind)
	}
	if out, isErr := run("kind-with-exec", "update", `{"key":"t_partial_upd","kind":"http","exec":{"method":"GET","url":"http://127.0.0.1:9/x"}}`); isErr {
		t.Fatalf("kind change with exec: %s", out)
	}
	if got, _ = pg.GetTool(key); got.Kind != "http" || !strings.Contains(string(got.Exec), "127.0.0.1:9") {
		t.Errorf("kind/exec not updated: kind=%q exec=%s", got.Kind, got.Exec)
	}
}

// update_mcp only changes the fields the caller passed: omitted connection
// fields, credentials and timeout keep their stored value, a masked env value
// sent back unchanged keeps the secret, and a missing id is an error.
func TestUpdateMCPKeepsOmittedFields(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	pg := s.m.PG()
	name := fmt.Sprintf("t-partial-mcp-%d", time.Now().UnixNano())
	const rawEnv = `{"API_KEY":"secret-value","EMPTY":""}`
	id, err := pg.SaveMCP(&db.MCPServer{
		Name: name, Transport: "http", URL: "http://127.0.0.1:9/mcp",
		Args: json.RawMessage(`["-y","x"]`), Env: json.RawMessage(rawEnv),
		Enabled: true, Insecure: true, TrustedExternal: true, TimeoutSeconds: 45,
	})
	if err != nil {
		t.Fatalf("SaveMCP: %v", err)
	}
	t.Cleanup(func() { _ = pg.DeleteMCP(id) })
	create, update := s.toolCreateMCP(), s.toolUpdateMCP()
	find := func() *db.MCPServer {
		t.Helper()
		all, err := pg.ListMCP()
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range all {
			if m.ID == id {
				return m
			}
		}
		t.Fatalf("mcp %d disappeared", id)
		return nil
	}

	res, err := update.Call(context.Background(), json.RawMessage(fmt.Sprintf(`{"id":%d,"enabled":false}`, id)), nil)
	if err != nil || res.IsError {
		t.Fatalf("update enabled: %s %v", res.Flatten(), err)
	}
	got := find()
	if got.Enabled {
		t.Error("enabled was not updated to false")
	}
	if got.Name != name || got.Transport != "http" || got.URL != "http://127.0.0.1:9/mcp" {
		t.Errorf("connection fields were reset: %+v", got)
	}
	if canonicalMCPArgs(got.Args) != canonicalMCPArgs(json.RawMessage(`["-y","x"]`)) {
		t.Errorf("args were reset: %s", got.Args)
	}
	if !strings.Contains(string(got.Env), "secret-value") {
		t.Errorf("env/credentials were cleared: %s", got.Env)
	}
	if !got.Insecure {
		t.Error("insecure was reset")
	}
	if got.TimeoutSeconds != 45 {
		t.Errorf("timeout was reset to %d, want 45", got.TimeoutSeconds)
	}
	if !got.TrustedExternal {
		t.Error("trusted_external was reset by an unrelated partial update")
	}
	res, err = update.Call(context.Background(), json.RawMessage(fmt.Sprintf(`{"id":%d,"trusted_external":false}`, id)), nil)
	if err != nil || res.IsError {
		t.Fatalf("update trusted_external: %s %v", res.Flatten(), err)
	}
	got = find()
	if got.TrustedExternal || got.Enabled || !got.Insecure || got.TimeoutSeconds != 45 {
		t.Errorf("trusted_external partial update changed unrelated fields: %+v", got)
	}

	// A masked env placeholder sent back unchanged keeps the stored secret.
	res, err = update.Call(context.Background(), json.RawMessage(fmt.Sprintf(`{"id":%d,"env":{"API_KEY":%q,"EMPTY":""}}`, id, maskedSecret("secret-value"))), nil)
	if err != nil || res.IsError {
		t.Fatalf("update masked env: %s %v", res.Flatten(), err)
	}
	if got = find(); !strings.Contains(string(got.Env), "secret-value") {
		t.Errorf("masked env replaced the stored secret: %s", got.Env)
	}

	// Unknown id is refused instead of reporting success.
	res, err = update.Call(context.Background(), json.RawMessage(`{"id":2147483000,"enabled":false}`), nil)
	if err != nil || !res.IsError {
		t.Fatalf("unknown id must be an error result: %s %v", res.Flatten(), err)
	}

	// create_mcp still requires name and transport.
	res, err = create.Call(context.Background(), json.RawMessage(`{"name":"only-name"}`), nil)
	if err != nil || !res.IsError {
		t.Fatalf("create without transport must fail: %s %v", res.Flatten(), err)
	}
	unassignedName := fmt.Sprintf("unassigned-%d", time.Now().UnixNano())
	res, err = create.Call(context.Background(), json.RawMessage(fmt.Sprintf(`{"name":%q,"transport":"http","url":"https://mcp.example.test"}`, unassignedName)), nil)
	if err != nil || res.IsError {
		t.Fatalf("create_mcp: %s %v", res.Flatten(), err)
	}
	t.Cleanup(func() {
		if all, listErr := pg.ListMCP(); listErr == nil {
			for _, m := range all {
				if m.Name == unassignedName {
					_ = pg.DeleteMCP(m.ID)
				}
			}
		}
	})
	if got := res.Flatten(); !strings.Contains(got, "created, not assigned") {
		t.Fatalf("create_mcp must disclose that the server is not assigned: %q", got)
	}
}
