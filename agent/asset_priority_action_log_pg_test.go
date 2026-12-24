package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

type priorityProbeTool struct {
	name string
	run  func(context.Context, json.RawMessage) (actool.Result, error)
}

func (p *priorityProbeTool) Name() string                           { return p.name }
func (p *priorityProbeTool) Description() string                    { return "test probe" }
func (p *priorityProbeTool) Prompt() string                         { return "" }
func (p *priorityProbeTool) InputSchema() map[string]any            { return map[string]any{"type": "object"} }
func (p *priorityProbeTool) IsReadOnly(json.RawMessage) bool        { return false }
func (p *priorityProbeTool) IsConcurrencySafe(json.RawMessage) bool { return true }
func (p *priorityProbeTool) CheckPermissions(context.Context, json.RawMessage, acperm.Context) acperm.Decision {
	return acperm.Allowed()
}
func (p *priorityProbeTool) Call(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
	return p.run(ctx, in)
}

func TestToolExecutionWrapperRecordsEntryActionResults(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	store := d.Assets()
	stamp := time.Now().UnixNano()
	domain := fmt.Sprintf("tool-action-%d.example.test", stamp)
	assetURL := "https://" + domain + "/"
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$1) RETURNING id`, domain).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	var assetID int64
	if err := d.QueryRow(`
INSERT INTO assets(type, domain, root_domain, url, service_type, company_id, status_code, technologies)
VALUES ('subdomain', $1, $1, $2, 'http', $3, 200, ARRAY['nginx']) RETURNING id`,
		domain, assetURL, companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_entry_action_log WHERE asset_id=$1`, assetID)
		_, _ = d.Exec(`DELETE FROM asset_http_details WHERE asset_id=$1`, assetID)
		_, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})
	if _, err := d.Exec(`
INSERT INTO asset_http_details(asset_id, url, final_url, status_code, server, observed_at, source)
VALUES ($1, $2, $2, 200, 'nginx', now(), 'test')`, assetID, assetURL); err != nil {
		t.Fatalf("insert http observation: %v", err)
	}
	if _, err := RecomputeGlobalAssetPriorityByID(context.Background(), store, assetID); err != nil {
		t.Fatalf("initial recompute: %v", err)
	}

	ctx := WithRunInfo(context.Background(), RunInfo{TaskID: 0, AgentKey: "worker"})
	ctx = WithRunToolSet(ctx, &ToolSet{as: store})
	input := json.RawMessage(fmt.Sprintf(`{"asset_id":%d,"url":%q}`, assetID, assetURL))

	successTool := &priorityProbeTool{
		name: "mcp__scanner__http_probe",
		run: func(context.Context, json.RawMessage) (actool.Result, error) {
			if _, err := d.Exec(`UPDATE assets SET page_title='probe observed', updated_at=now() WHERE id=$1`, assetID); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return actool.Text(`{"status":"ok","observations":1}`), nil
		},
	}
	if _, err := withPriorityActionLogging(ctx, successTool).Call(ctx, input, nil); err != nil {
		t.Fatalf("success call: %v", err)
	}
	var kind, key, result string
	var facts int
	if err := d.QueryRow(`
SELECT entry_kind, entry_key, result, new_fact_count
FROM asset_entry_action_log WHERE asset_id=$1 ORDER BY action_log_id DESC LIMIT 1`, assetID).
		Scan(&kind, &key, &result, &facts); err != nil {
		t.Fatalf("read success log: %v", err)
	}
	if result != "success" || kind != "web_endpoint" || key != assetURL || facts < 1 {
		t.Fatalf("success log kind=%q key=%q result=%q facts=%d", kind, key, result, facts)
	}
	if _, err := RecomputeGlobalAssetPriorityByID(context.Background(), store, assetID); err != nil {
		t.Fatalf("post-action recompute: %v", err)
	}
	var cooldownScore *float64
	var components []byte
	if err := d.QueryRow(`
SELECT es.priority_score, es.components_json
FROM asset_entry_scores es JOIN asset_refs ar ON ar.id=es.asset_ref_id
WHERE ar.plane='external' AND ar.local_id=$1 AND es.entry_kind='web_endpoint' AND es.entry_key=$2`,
		assetID, assetURL).Scan(&cooldownScore, &components); err != nil {
		t.Fatalf("read entry score: %v", err)
	}
	_ = components

	noInfoTool := &priorityProbeTool{
		name: "mcp__scanner__http_probe",
		run: func(context.Context, json.RawMessage) (actool.Result, error) {
			return actool.Text(`{"status":"ok"}`), nil
		},
	}
	if _, err := withPriorityActionLogging(ctx, noInfoTool).Call(ctx, input, nil); err != nil {
		t.Fatalf("no-info call: %v", err)
	}
	if err := d.QueryRow(`SELECT result FROM asset_entry_action_log WHERE asset_id=$1 ORDER BY action_log_id DESC LIMIT 1`, assetID).Scan(&result); err != nil {
		t.Fatal(err)
	}
	if result != "success_no_new_info" {
		t.Fatalf("no-info result=%q, want success_no_new_info", result)
	}

	blockedTool := &priorityProbeTool{
		name: "mcp__scanner__nmap_scan",
		run: func(context.Context, json.RawMessage) (actool.Result, error) {
			return actool.Errorf("target is outside the approved task scope"), nil
		},
	}
	if _, err := withPriorityActionLogging(ctx, blockedTool).Call(ctx, input, nil); err != nil {
		t.Fatalf("blocked call: %v", err)
	}
	var errText string
	if err := d.QueryRow(`SELECT result, error_text FROM asset_entry_action_log WHERE asset_id=$1 ORDER BY action_log_id DESC LIMIT 1`, assetID).Scan(&result, &errText); err != nil {
		t.Fatal(err)
	}
	if result != "blocked" || !strings.Contains(strings.ToLower(errText), "scope") {
		t.Fatalf("blocked result=%q error=%q", result, errText)
	}

	failedTool := &priorityProbeTool{
		name: "mcp__scanner__service_scan",
		run: func(context.Context, json.RawMessage) (actool.Result, error) {
			return actool.Errorf("dial tcp: connection refused"), nil
		},
	}
	if _, err := withPriorityActionLogging(ctx, failedTool).Call(ctx, input, nil); err != nil {
		t.Fatalf("failed call: %v", err)
	}
	if err := d.QueryRow(`SELECT result FROM asset_entry_action_log WHERE asset_id=$1 ORDER BY action_log_id DESC LIMIT 1`, assetID).Scan(&result); err != nil {
		t.Fatal(err)
	}
	if result != "failed" {
		t.Fatalf("failed result=%q", result)
	}

	var before int
	if err := d.QueryRow(`SELECT count(*) FROM asset_entry_action_log WHERE asset_id=$1`, assetID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	readTool := &priorityProbeTool{name: "list_assets", run: func(context.Context, json.RawMessage) (actool.Result, error) {
		return actool.Text(`{"assets":[]}`), nil
	}}
	if _, err := withPriorityActionLogging(ctx, readTool).Call(ctx, input, nil); err != nil {
		t.Fatalf("read call: %v", err)
	}
	var after int
	if err := d.QueryRow(`SELECT count(*) FROM asset_entry_action_log WHERE asset_id=$1`, assetID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("read-only tool wrote an action log: before=%d after=%d", before, after)
	}
}

func TestPriorityToolActionClassification(t *testing.T) {
	cases := []struct {
		tool   string
		input  string
		want   string
		wantOK bool
	}{
		{"report_finding", `{}`, "review_finding_evidence", true},
		{"create_scan_job", `{}`, "run_scan_job", true},
		{"ingest_asset_observations", `{}`, "ingest_observations", true},
		{"mcp__scanner__nmap_scan", `{}`, "refresh_service_fingerprint", true},
		{"mcp__browser__navigate", `{}`, "refresh_http_observation", true},
		{"Bash", `{"command":"curl -sI https://example.test/"}`, "refresh_http_observation", true},
		{"Bash", `{"command":"nmap -sV -oX out.xml 10.0.0.1"}`, "refresh_service_fingerprint", true},
		{"Bash", `{"command":"ls -la"}`, "", false},
		{"list_priority_entries", `{}`, "", false},
		{"list_scan_results", `{}`, "", false},
	}
	for _, tc := range cases {
		got, ok := classifyPriorityToolAction(tc.tool, json.RawMessage(tc.input))
		if ok != tc.wantOK || got.ActionType != tc.want {
			t.Fatalf("classify(%s, %s) = (%q, %v), want (%q, %v)", tc.tool, tc.input, got.ActionType, ok, tc.want, tc.wantOK)
		}
	}
}

func TestExtractPriorityTargetsFromScanScope(t *testing.T) {
	raw := json.RawMessage(`{"scope":{"urls":["https://example.test/login/"],"ips":["10.0.0.5"],"root_domains":["example.test"]},"asset_id":42,"asset_ref_ids":[7,8]}`)
	out := extractPriorityTargetsFromJSON(raw)
	if len(out.AssetIDs) != 1 || out.AssetIDs[0] != 42 {
		t.Fatalf("asset ids=%v", out.AssetIDs)
	}
	if len(out.RefIDs) != 2 {
		t.Fatalf("ref ids=%v", out.RefIDs)
	}
	if len(out.Targets) != 3 {
		t.Fatalf("targets=%+v, want 3", out.Targets)
	}
	var sawURL, sawHostPort bool
	for _, target := range out.Targets {
		if target.Kind == "url" && target.URL == "https://example.test/login" {
			sawURL = true
		}
		if target.Kind == "hostport" && target.HostPort == "10.0.0.5:80" {
			sawHostPort = false // plain IP is a host target, not host:port
		}
	}
	if !sawURL || sawHostPort {
		t.Fatalf("unexpected URL target parse: %+v", out.Targets)
	}
}
