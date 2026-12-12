package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestMCPInitializeAndToolsList(t *testing.T) {
	s := &Server{}
	call := func(method string, params any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": method, "params": params,
		})
		req := httptest.NewRequest(http.MethodPost, mcpServerPath, bytes.NewReader(body))
		rec := httptest.NewRecorder()
		s.mcpServer(rec, req)
		return rec
	}

	rec := call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"clientInfo":      map[string]any{"name": "test", "version": "1"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize status = %d, body = %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Mcp-Session-Id") == "" {
		t.Fatal("initialize did not return Mcp-Session-Id")
	}
	var init struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
		Error *mcpRPCError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &init); err != nil {
		t.Fatal(err)
	}
	if init.Error != nil {
		t.Fatalf("initialize error = %+v", init.Error)
	}
	if init.Result.ProtocolVersion != "2025-03-26" {
		t.Fatalf("protocolVersion = %q", init.Result.ProtocolVersion)
	}
	if init.Result.ServerInfo.Name != "suncrow" || init.Result.Capabilities.Tools == nil {
		t.Fatalf("initialize result = %+v", init.Result)
	}

	rec = call("tools/list", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list status = %d, body = %s", rec.Code, rec.Body)
	}
	var list struct {
		Result struct {
			Tools []mcpToolDef `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Result.Tools) < 10 {
		t.Fatalf("tool count = %d, want at least 10", len(list.Result.Tools))
	}
	names := map[string]bool{}
	for _, tool := range list.Result.Tools {
		names[tool.Name] = true
		if tool.InputSchema["type"] != "object" {
			t.Fatalf("tool %s inputSchema = %+v", tool.Name, tool.InputSchema)
		}
	}
	for _, want := range []string{
		"suncrow_list_companies", "suncrow_search_assets", "suncrow_get_asset_context",
		"suncrow_list_scan_jobs", "suncrow_get_scan_job", "suncrow_list_findings", "suncrow_get_finding",
	} {
		if !names[want] {
			t.Fatalf("missing tool %s", want)
		}
	}

	unsupported := call("initialize", map[string]any{"protocolVersion": "1999-01-01"})
	var negotiated struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal(unsupported.Body.Bytes(), &negotiated); err != nil {
		t.Fatal(err)
	}
	if negotiated.Result.ProtocolVersion != mcpDefaultProtocol {
		t.Fatalf("fallback protocol = %q", negotiated.Result.ProtocolVersion)
	}

}

func TestMCPNotificationHasNoBody(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodPost, mcpServerPath, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	rec := httptest.NewRecorder()
	s.mcpServer(rec, req)
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("notification = %d %q", rec.Code, rec.Body.String())
	}
}

func TestMCPSanitizeRedactsAndTruncates(t *testing.T) {
	long := strings.Repeat("x", mcpMaxStringRunes+20)
	text, normalized, err := mcpEncodeResult(map[string]any{
		"password": "super-secret",
		"nested": map[string]any{
			"access_token": "token-value",
			"ok":           "visible",
		},
		"long": long,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "super-secret") || strings.Contains(text, "token-value") {
		t.Fatalf("secret leaked: %s", text)
	}
	if !strings.Contains(text, `"password":"***"`) || !strings.Contains(text, `"access_token":"***"`) {
		t.Fatalf("secrets not redacted: %s", text)
	}
	if len([]rune(normalized.(map[string]any)["long"].(string))) <= mcpMaxStringRunes {
		t.Fatalf("long value was not truncated")
	}
}

// PG test: needs SUNCROW_PG_DSN; skipped without a database.
func TestMCPReadOnlyToolsPG(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	seed := time.Now().UnixNano()
	root := fmt.Sprintf("mcp-read-%d.example", seed)
	host := "app." + root
	ip := "203.0.113.93"
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("mcp-read-company-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE root_domain=$1 OR domain=$1 OR ip=$2`, root, ip)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})

	as := d.Assets()
	rootID, err := as.WithSource(db.AssetProvenanceInput{
		SourceKind: db.AssetSourceScan, SourceRef: "mcp:test",
	}).UpsertRootDomain(db.UpsertRootDomainReq{Domain: root})
	if err != nil {
		t.Fatal(err)
	}
	serviceID, err := as.WithSource(db.AssetProvenanceInput{
		SourceKind: db.AssetSourceScan, SourceRef: "mcp:test",
	}).UpsertHTTPService(db.UpsertHTTPServiceReq{
		URL: "https://" + host, IP: ip, PageTitle: "MCP test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE assets SET company_id=$1, company_source='explicit',
		auth=ARRAY[$3::jsonb]
		WHERE id = ANY($2)`, companyID, []int64{rootID, serviceID},
		`{"type":"basic","username":"demo","password":"mcp-plain-secret"}`); err != nil {
		t.Fatal(err)
	}

	s := &Server{m: &Manager{pg: d}, jwtKey: []byte("mcp-read-only-test-key")}
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}

	rpc := func(token, method string, params any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 7, "method": method, "params": params,
		})
		req := httptest.NewRequest(http.MethodPost, mcpServerPath, bytes.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	callTool := func(name string, args any) (string, bool) {
		rec := rpc(token, "tools/call", map[string]any{"name": name, "arguments": args})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", name, rec.Code, rec.Body)
		}
		var env struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
			Error *mcpRPCError `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Error != nil {
			t.Fatalf("%s rpc error = %+v", name, env.Error)
		}
		if len(env.Result.Content) == 0 {
			t.Fatalf("%s returned no content: %s", name, rec.Body)
		}
		return env.Result.Content[0].Text, env.Result.IsError
	}

	unauth := rpc("", "initialize", map[string]any{"protocolVersion": mcpDefaultProtocol})
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauth.Code)
	}

	text, isErr := callTool("suncrow_list_companies", map[string]any{"search": fmt.Sprintf("mcp-read-company-%d", seed)})
	if isErr {
		t.Fatalf("list companies error: %s", text)
	}
	var companies struct {
		Count     int `json:"count"`
		Companies []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"companies"`
	}
	if err := json.Unmarshal([]byte(text), &companies); err != nil {
		t.Fatal(err)
	}
	if companies.Count != 1 || companies.Companies[0].ID != companyID {
		t.Fatalf("companies = %s", text)
	}

	text, isErr = callTool("suncrow_search_assets", map[string]any{
		"company_id": companyID, "type": "root_domain",
	})
	if isErr {
		t.Fatalf("search assets error: %s", text)
	}
	var assets struct {
		Total  int `json:"total"`
		Assets []struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
			Auth []struct {
				Password string `json:"password"`
			} `json:"auth"`
		} `json:"assets"`
	}
	if err := json.Unmarshal([]byte(text), &assets); err != nil {
		t.Fatal(err)
	}
	if assets.Total != 1 || len(assets.Assets) != 1 || assets.Assets[0].ID != rootID {
		t.Fatalf("root assets = %s", text)
	}

	text, isErr = callTool("suncrow_search_assets", map[string]any{
		"company_id": companyID, "type": "service",
	})
	if isErr {
		t.Fatalf("search service error: %s", text)
	}
	if strings.Contains(text, "mcp-plain-secret") {
		t.Fatalf("service asset leaked auth secret: %s", text)
	}
	if !strings.Contains(text, `"password":"***"`) {
		t.Fatalf("service asset auth was not redacted: %s", text)
	}
	if err := json.Unmarshal([]byte(text), &assets); err != nil {
		t.Fatal(err)
	}
	if assets.Total != 1 || len(assets.Assets) != 1 || assets.Assets[0].ID != serviceID {
		t.Fatalf("service assets = %s", text)
	}

	text, isErr = callTool("suncrow_get_asset_context", map[string]any{"id": serviceID})
	if isErr {
		t.Fatalf("asset context error: %s", text)
	}
	var contextOut struct {
		Count  int `json:"count"`
		Assets []struct {
			Asset struct {
				ID int64 `json:"id"`
			} `json:"asset"`
			Collection struct {
				AssetID int64 `json:"asset_id"`
			} `json:"collection"`
			Gaps []string `json:"gaps"`
		} `json:"assets"`
	}
	if err := json.Unmarshal([]byte(text), &contextOut); err != nil {
		t.Fatal(err)
	}
	if contextOut.Count != 1 || contextOut.Assets[0].Asset.ID != serviceID ||
		contextOut.Assets[0].Collection.AssetID != serviceID {
		t.Fatalf("asset context = %s", text)
	}

	text, isErr = callTool("suncrow_not_a_tool", map[string]any{})
	if !isErr || !strings.Contains(text, "unknown tool") {
		t.Fatalf("unknown tool = %s, isError=%v", text, isErr)
	}

	req := httptest.NewRequest(http.MethodGet, mcpServerPath, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST, DELETE" {
		t.Fatalf("GET = %d, Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
}
