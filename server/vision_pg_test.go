package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/llmrec"
	"github.com/LCUstiEcho/suncrow/vision"
)

func TestVisionProfileSaveRulesPG(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	ctx := t.Context()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())

	suffix := fmt.Sprintf("-%d", time.Now().UnixNano())
	name := "t-vision" + suffix
	t.Cleanup(func() {
		_, _ = m.pg.Exec("DELETE FROM llm_profiles WHERE name LIKE $1", "t-vision"+suffix+"%")
	})

	save := func(body map[string]any) (int, string, int64) {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/llm/profiles", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		s.pgSaveProfile(rec, req)
		var out struct {
			ID int64 `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, rec.Body.String(), out.ID
	}
	body := func(extra map[string]any) map[string]any {
		b := map[string]any{
			"name": name, "format": "openai", "base_url": "https://api.openai.com/v1",
			"model": "gpt-4o", "api_key": "sk-test-123456", "streaming": true,
		}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}

	if code, resp, _ := save(body(map[string]any{"supports_vision": true})); code != http.StatusBadRequest {
		t.Fatalf("creating with vision already on must be refused: HTTP %d %s", code, resp)
	}
	code, resp, id := save(body(nil))
	if code != http.StatusOK || id == 0 {
		t.Fatalf("create profile: HTTP %d %s", code, resp)
	}
	if code, _, _ := save(body(map[string]any{"id": id, "supports_vision": true})); code != http.StatusBadRequest {
		t.Fatalf("enabling vision by a plain save must be refused until the vision check passes: HTTP %d", code)
	}

	// The vision check is the only path that turns the flag on.
	if err := m.pg.SetLLMProfileSupportsVision(id, true); err != nil {
		t.Fatal(err)
	}
	if code, resp, _ := save(body(map[string]any{"id": id, "supports_vision": true})); code != http.StatusOK {
		t.Fatalf("unchanged save with the verified flag: HTTP %d %s", code, resp)
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || !p.SupportsVision {
		t.Fatal("verified flag was lost on an unchanged save")
	}
	if code, resp, _ := save(body(map[string]any{"id": id, "rate_per_second": 2})); code != http.StatusOK {
		t.Fatalf("save omitting supports_vision: HTTP %d %s", code, resp)
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || !p.SupportsVision {
		t.Fatal("a save that omits supports_vision must preserve the verified flag")
	}
	if code, resp, _ := save(body(map[string]any{"id": id, "user_agent": "vision-tests/2"})); code != http.StatusOK {
		t.Fatalf("save changing user agent: HTTP %d %s", code, resp)
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || p.SupportsVision {
		t.Fatal("changing the User-Agent must clear the verified vision flag")
	}
	if code, resp, _ := save(body(map[string]any{"id": id})); code != http.StatusOK {
		t.Fatalf("reset user agent: HTTP %d %s", code, resp)
	}
	if err := m.pg.SetLLMProfileSupportsVision(id, true); err != nil {
		t.Fatal(err)
	}
	if code, resp, _ := save(body(map[string]any{"id": id, "session_header_key": "X-Session-ID"})); code != http.StatusOK {
		t.Fatalf("save changing session header: HTTP %d %s", code, resp)
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || p.SupportsVision {
		t.Fatal("changing the session header must clear the verified vision flag")
	}
	if code, resp, _ := save(body(map[string]any{"id": id})); code != http.StatusOK {
		t.Fatalf("reset session header: HTTP %d %s", code, resp)
	}
	if err := m.pg.SetLLMProfileSupportsVision(id, true); err != nil {
		t.Fatal(err)
	}

	if code, resp, _ := save(body(map[string]any{"id": id, "model": "gpt-4.1", "supports_vision": true})); code != http.StatusOK {
		t.Fatalf("model change save: HTTP %d %s", code, resp)
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || p.SupportsVision {
		t.Fatal("changing the model must clear the verified vision flag")
	}

	if err := m.pg.SetLLMProfileSupportsVision(id, true); err != nil {
		t.Fatal(err)
	}
	if code, resp, _ := save(body(map[string]any{"id": id, "model": "gpt-4.1", "supports_vision": false})); code != http.StatusOK {
		t.Fatalf("turning the flag off: HTTP %d %s", code, resp)
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || p.SupportsVision {
		t.Fatal("saving supports_vision=false must turn it off")
	}

	// Cloning a key gives a new credential: it must not inherit the verification.
	if err := m.pg.SetLLMProfileSupportsVision(id, true); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"name": name + "-clone", "api_key": "sk-test-abcdef"})
	req := httptest.NewRequest(http.MethodPost, "/api/llm/profiles/"+strconv.FormatInt(id, 10)+"/keys", bytes.NewReader(raw))
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	rec := httptest.NewRecorder()
	s.pgAddProfileKey(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clone key: HTTP %d %s", rec.Code, rec.Body.String())
	}
	var added struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &added)
	if clone, _ := m.pg.ProfileByID(added.ID); clone == nil || clone.SupportsVision {
		t.Fatal("a cloned key must not inherit the vision verification")
	}
}

// visionFakeServer answers a chat/completions request and records what it got.
func visionFakeServer(t *testing.T, reply string) (*httptest.Server, *atomic.Int64, *atomic.Value) {
	t.Helper()
	var hits atomic.Int64
	var lastBody atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		lastBody.Store(body)
		if r.Header.Get("Authorization") == "" || r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits, &lastBody
}

// visionTestProfile saves one openai-format profile pointing at baseURL and
// deletes it (and its checks) when the test ends.
func visionTestProfile(t *testing.T, m *Manager, baseURL string) int64 {
	t.Helper()
	name := fmt.Sprintf("t-vision-check-%d", time.Now().UnixNano())
	id, err := m.pg.SaveProfile(&db.LLMProfile{
		Name: name, Format: "openai", BaseURL: baseURL, Model: "vision-test", APIKey: "sk-vision-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = m.pg.Exec("DELETE FROM llm_usage WHERE profile_name=$1", name)
		_, _ = m.pg.Exec("DELETE FROM llm_provider_checks WHERE profile_id=$1", id)
		_, _ = m.pg.Exec("DELETE FROM llm_profiles WHERE id=$1", id)
	})
	return id
}

func TestVisionCheckModeEnablesFlagPG(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	ctx := t.Context()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())

	srv, hits, lastBody := visionFakeServer(t,
		`{"choices":[{"message":{"content":"{\"color\":\"red\"}"}}],"usage":{"prompt_tokens":50,"completion_tokens":3}}`)
	t.Setenv(LLMPrivateEndpointsEnv, srv.Listener.Addr().String())
	id := visionTestProfile(t, m, srv.URL+"/v1")

	raw, _ := json.Marshal(map[string]any{"ids": []int64{id}, "mode": "vision"})
	req := httptest.NewRequest(http.MethodPost, "/api/llm/checks", bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	s.pgRunLLMChecks(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("vision check: HTTP %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Checks []llmProviderCheck `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Checks) != 1 {
		t.Fatalf("vision check response: %s err=%v", rec.Body.String(), err)
	}
	if out.Checks[0].Vision.Status != llmCheckOK {
		t.Fatalf("vision check status = %q error=%q, want ok", out.Checks[0].Vision.Status, out.Checks[0].Vision.Error)
	}
	if hits.Load() != 1 {
		t.Fatalf("fake endpoint hits = %d, want 1", hits.Load())
	}
	body, _ := lastBody.Load().(map[string]any)
	if body["stream"] != false || body["model"] != "vision-test" {
		t.Fatalf("probe body fields: %+v", body)
	}
	msgs, _ := body["messages"].([]any)
	user, _ := msgs[len(msgs)-1].(map[string]any)
	parts, _ := user["content"].([]any)
	imgPart, _ := parts[len(parts)-1].(map[string]any)
	imgURL, _ := imgPart["image_url"].(map[string]any)
	if u, _ := imgURL["url"].(string); !strings.HasPrefix(u, "data:image/png;base64,") {
		t.Fatalf("probe did not send an inline PNG: %v", imgPart)
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || !p.SupportsVision {
		t.Fatal("a passing vision check must record the verified capability")
	}
}

func TestVisionCheckRejectsTextOnlyProbePG(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	s := New(t.Context(), m, t.TempDir(), t.TempDir(), t.TempDir())
	srv, _, _ := visionFakeServer(t,
		`{"choices":[{"message":{"content":"I cannot see images"}}]}`)
	t.Setenv(LLMPrivateEndpointsEnv, srv.Listener.Addr().String())
	id := visionTestProfile(t, m, srv.URL+"/v1")

	raw, _ := json.Marshal(map[string]any{"ids": []int64{id}, "mode": "vision"})
	req := httptest.NewRequest(http.MethodPost, "/api/llm/checks", bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	s.pgRunLLMChecks(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("vision check: HTTP %d %s", rec.Code, rec.Body.String())
	}
	if p, _ := m.pg.ProfileByID(id); p == nil || p.SupportsVision {
		t.Fatal("a text-only refusal must not mark the profile as vision-capable")
	}
}

func TestVisionCheckUnsupportedFormatPG(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	name := fmt.Sprintf("t-vision-anthropic-%d", time.Now().UnixNano())
	id, err := m.pg.SaveProfile(&db.LLMProfile{
		Name: name, Format: "anthropic", BaseURL: "https://api.anthropic.com", Model: "claude-test", APIKey: "sk-ant-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec("DELETE FROM llm_profiles WHERE id=$1", id) })
	p, _ := m.pg.ProfileByID(id)
	check := New(t.Context(), m, t.TempDir(), t.TempDir(), t.TempDir()).checkLLMVision(t.Context(), p)
	if check.Status != llmCheckUnsupported || check.Error == "" {
		t.Fatalf("anthropic must be reported unsupported, got %+v", check)
	}
}

func TestExecuteVisionMetersUsagePG(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	ctx := t.Context()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())

	srv, hits, _ := visionFakeServer(t,
		`{"choices":[{"message":{"content":"{\"summary\":\"ok\"}"}}],"usage":{"prompt_tokens":140,"completion_tokens":9,"prompt_tokens_details":{"cached_tokens":20}}}`)
	t.Setenv(LLMPrivateEndpointsEnv, srv.Listener.Addr().String())
	id := visionTestProfile(t, m, srv.URL+"/v1")
	p, err := m.pg.ProfileByID(id)
	if err != nil || p == nil {
		t.Fatalf("profile: %v", err)
	}
	cfg, ok := s.loadProfileConfig(id)
	if !ok {
		t.Fatal("profile config did not build")
	}
	img, err := vision.Normalize(visionProbePNG())
	if err != nil {
		t.Fatal(err)
	}
	ri := agent.RunInfo{TaskID: 424242, IntentID: 9, AgentKey: "worker"}
	runCtx := agent.WithRunInfo(ctx, ri)
	var sinkUsage llm.Usage
	sinkCalls := 0
	runCtx = llmrec.WithUsageSink(runCtx, func(u llm.Usage) {
		sinkCalls++
		sinkUsage = u
	})

	out, err := s.executeVision(runCtx, ri, p, cfg, "inspect:text", "SYS", "USER", img, 100)
	if err != nil {
		t.Fatalf("executeVision: %v", err)
	}
	if out.Text != `{"summary":"ok"}` || hits.Load() != 1 {
		t.Fatalf("unexpected outcome: %+v hits=%d", out, hits.Load())
	}
	if sinkCalls != 1 || sinkUsage.InputTokens != 140 || sinkUsage.OutputTokens != 9 || sinkUsage.CacheReadTokens != 20 {
		t.Fatalf("usage sink saw %d calls, %+v", sinkCalls, sinkUsage)
	}
	var rows int
	var in, outTok int
	if err := m.pg.QueryRow(`SELECT count(*), COALESCE(max(input_tokens),0), COALESCE(max(output_tokens),0) FROM llm_usage WHERE task_id=$1 AND profile_name=$2`, "424242", p.Name).Scan(&rows, &in, &outTok); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || in != 140 || outTok != 9 {
		t.Fatalf("llm_usage rows=%d in=%d out=%d, want 1/140/9", rows, in, outTok)
	}
}
