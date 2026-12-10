package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

type scanAPIHarness struct {
	t     *testing.T
	s     *Server
	h     http.Handler
	token string
}

func newScanAPIHarness(t *testing.T) *scanAPIHarness {
	t.Helper()
	t.Setenv("SUNCROW_SCAN_ALLOW_UNPINNED", "1")
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = m.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	td := t.TempDir()
	s := New(ctx, m, td, td, td)
	t.Cleanup(func() { stopTestServer(t, s, cancel) })
	tok, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	return &scanAPIHarness{t: t, s: s, h: s.Handler(), token: tok}
}

func (h *scanAPIHarness) do(method, path, token string, body any) (*httptest.ResponseRecorder, map[string]any) {
	h.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestScanJobAndNodeAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("api-%d.example.com", suffix)
	rec, out := h.do(http.MethodPost, "/api/scan/jobs", h.token, map[string]any{
		"name": "api-mutation-test", "target_source": "manual",
		"scope":          map[string]any{"root_domains": []string{root}},
		"node_placement": "local_only",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create job: %d %s", rec.Code, rec.Body.String())
	}
	jobObj, _ := out["job"].(map[string]any)
	jobID := int64(jobObj["id"].(float64))
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM scan_jobs WHERE id=$1`, jobID) })
	rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan/jobs/%d/start", jobID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start job: %d %s", rec.Code, rec.Body.String())
	}

	rec, out = h.do(http.MethodGet, "/api/scan/nodes", h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes: %d %s", rec.Code, rec.Body.String())
	}
	nodes, _ := out["nodes"].([]any)
	if len(nodes) == 0 {
		t.Fatalf("no nodes: %s", rec.Body.String())
	}
	if auto, ok := out["auto_upgrade"].(map[string]any); !ok || auto["enabled"] == nil {
		t.Fatalf("auto_upgrade settings missing: %s", rec.Body.String())
	}
	var localID int64
	for _, raw := range nodes {
		node := raw.(map[string]any)
		if node["kind"] == scan.NodeKindLocal {
			localID = int64(node["id"].(float64))
		}
	}
	if localID == 0 {
		t.Fatal("local node missing")
	}
	instance := fmt.Sprintf("api-inst-%d", suffix)
	rec, _ = h.do(http.MethodPost, "/api/scan-node/v1/heartbeat", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("node heartbeat without node token = %d, want 401", rec.Code)
	}
	nodeToken := readLocalNodeToken(t, h.s.dataDir)
	rec, _ = h.do(http.MethodPost, "/api/scan-node/v1/heartbeat", nodeToken, map[string]any{
		"instance_id": instance, "status": "online", "version": "test",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("node heartbeat: %d %s", rec.Code, rec.Body.String())
	}
	rec, out = h.do(http.MethodPost, "/api/scan-node/v1/claim", nodeToken, map[string]any{
		"instance_id": instance, "limit": 1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	claims, _ := out["claims"].([]any)
	if len(claims) != 1 {
		t.Fatalf("claims = %s", rec.Body.String())
	}
	claim := claims[0].(map[string]any)
	work := claim["work_item"].(map[string]any)
	workID := int64(work["id"].(float64))
	epoch := int64(work["lease_epoch"].(float64))
	rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan-node/v1/work/%d/heartbeat", workID), nodeToken, map[string]any{
		"instance_id": instance,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("work heartbeat: %d %s", rec.Code, rec.Body.String())
	}
	sub := "www." + root
	rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan-node/v1/work/%d/result", workID), nodeToken, map[string]any{
		"work_item_id": workID, "lease_epoch": epoch, "node_instance_id": instance,
		"engine": "subfinder", "status": "succeeded",
		"observations": []map[string]any{{
			"kind": "subdomain", "asset_key": sub, "observed_at": time.Now().UTC(),
			"data":        map[string]any{"asset": map[string]any{"type": "subdomain", "domain": sub}},
			"record_hash": "api-hash-1",
		}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("result: %d %s", rec.Code, rec.Body.String())
	}
	rec, out = h.do(http.MethodGet, fmt.Sprintf("/api/scan/jobs/%d/observations", jobID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("observations: %d %s", rec.Code, rec.Body.String())
	}
	if total, _ := out["total"].(float64); total != 1 {
		t.Fatalf("observations total = %v", out["total"])
	}
	rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan-node/v1/work/%d/result", workID), nodeToken, map[string]any{
		"work_item_id": workID, "lease_epoch": epoch + 1, "node_instance_id": instance,
		"engine": "subfinder", "status": "succeeded",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale result = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteScanJobAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("delete-api-%d.example.com", suffix)
	rec, out := h.do(http.MethodPost, "/api/scan/jobs", h.token, map[string]any{
		"name": "delete-api-test", "target_source": "manual",
		"scope":          map[string]any{"root_domains": []string{root}},
		"node_placement": "local_only",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create job: %d %s", rec.Code, rec.Body.String())
	}
	jobID := int64(out["job"].(map[string]any)["id"].(float64))
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM scan_jobs WHERE id=$1`, jobID) })

	if rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan/jobs/%d/start", jobID), h.token, nil); rec.Code != http.StatusOK {
		t.Fatalf("start job: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ = h.do(http.MethodDelete, fmt.Sprintf("/api/scan/jobs/%d", jobID), h.token, nil); rec.Code != http.StatusConflict {
		t.Fatalf("delete active job = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan/jobs/%d/cancel", jobID), h.token, nil); rec.Code != http.StatusOK {
		t.Fatalf("cancel job: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ = h.do(http.MethodDelete, fmt.Sprintf("/api/scan/jobs/%d", jobID), h.token, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete cancelled job: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ = h.do(http.MethodGet, fmt.Sprintf("/api/scan/jobs/%d", jobID), h.token, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted job = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestScanNodeEgressLabelsAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("egress-api-%d.example.com", suffix)
	rec, out := h.do(http.MethodPost, "/api/scan/jobs", h.token, map[string]any{
		"name": "egress-api-test", "target_source": "manual",
		"scope":          map[string]any{"root_domains": []string{root}},
		"node_placement": "local_only",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create job: %d %s", rec.Code, rec.Body.String())
	}
	jobID := int64(out["job"].(map[string]any)["id"].(float64))
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM scan_jobs WHERE id=$1`, jobID) })
	if rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan/jobs/%d/start", jobID), h.token, nil); rec.Code != http.StatusOK {
		t.Fatalf("start job: %d %s", rec.Code, rec.Body.String())
	}
	rec, out = h.do(http.MethodGet, "/api/scan/nodes", h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes: %d %s", rec.Code, rec.Body.String())
	}
	var localID int64
	for _, raw := range out["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["kind"] == scan.NodeKindLocal {
			localID = int64(node["id"].(float64))
		}
	}
	if localID == 0 {
		t.Fatal("local node missing")
	}
	rec, out = h.do(http.MethodPut, fmt.Sprintf("/api/scan/nodes/%d/labels", localID), h.token, map[string]any{
		"labels": map[string]any{"egress": "proxy-a", "region": "hk"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update labels: %d %s", rec.Code, rec.Body.String())
	}
	if got := out["node"].(map[string]any)["labels"].(map[string]any)["egress"]; got != "proxy-a" {
		t.Fatalf("labels.egress = %v, want proxy-a", got)
	}
	rec, _ = h.do(http.MethodPut, fmt.Sprintf("/api/scan/nodes/%d/labels", localID), h.token, map[string]any{
		"labels": map[string]any{"egress": "bad label"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid egress label = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	instance := fmt.Sprintf("egress-api-inst-%d", suffix)
	nodeToken := readLocalNodeToken(t, h.s.dataDir)
	if rec, _ = h.do(http.MethodPost, "/api/scan-node/v1/heartbeat", nodeToken, map[string]any{
		"instance_id": instance, "status": "online", "version": "test",
	}); rec.Code != http.StatusOK {
		t.Fatalf("heartbeat: %d %s", rec.Code, rec.Body.String())
	}
	t.Setenv("SUNCROW_SCAN_REQUIRE_EGRESS", "1")
	rec, out = h.do(http.MethodPost, "/api/scan-node/v1/claim", nodeToken, map[string]any{
		"instance_id": instance, "limit": 1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("claim with proxy label: %d %s", rec.Code, rec.Body.String())
	}
	claims, _ := out["claims"].([]any)
	if len(claims) != 1 || claims[0].(map[string]any)["egress_label"] != "proxy-a" {
		t.Fatalf("claims = %s", rec.Body.String())
	}
	if rec, _ = h.do(http.MethodPut, fmt.Sprintf("/api/scan/nodes/%d/labels", localID), h.token, map[string]any{
		"labels": map[string]any{},
	}); rec.Code != http.StatusOK {
		t.Fatalf("clear labels: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = h.do(http.MethodPost, "/api/scan-node/v1/claim", nodeToken, map[string]any{
		"instance_id": instance, "limit": 1,
	})
	if rec.Code != http.StatusConflict || !bytes.Contains(rec.Body.Bytes(), []byte("egress_required")) {
		t.Fatalf("direct claim = %d %s, want 409 egress_required", rec.Code, rec.Body.String())
	}
}

func TestScanNodeTokenRotationAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	rec, out := h.do(http.MethodPost, "/api/scan/node-registration-tokens", h.token, map[string]any{
		"name_hint": "rotate-test", "ttl_seconds": 3600, "max_uses": 1,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create registration token: %d %s", rec.Code, rec.Body.String())
	}
	enrollToken := out["token"].(string)
	req := httptest.NewRequest(http.MethodPost, "/api/scan-node/v1/register", bytes.NewReader(mustJSONBody(t, map[string]any{
		"name": fmt.Sprintf("rotate-node-%d", suffix), "instance_id": fmt.Sprintf("rotate-inst-%d", suffix),
		"version": "test", "capabilities": map[string]any{"engines": []string{"subfinder"}},
	})))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Scan-Registration-Token", enrollToken)
	reg := httptest.NewRecorder()
	h.h.ServeHTTP(reg, req)
	if reg.Code != http.StatusCreated {
		t.Fatalf("register node: %d %s", reg.Code, reg.Body.String())
	}
	var regOut map[string]any
	_ = json.Unmarshal(reg.Body.Bytes(), &regOut)
	nodeObj := regOut["node"].(map[string]any)
	nodeID := int64(nodeObj["id"].(float64))
	oldToken := regOut["node_token"].(string)
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM scan_nodes WHERE id=$1`, nodeID) })

	rec, out = h.do(http.MethodPost, fmt.Sprintf("/api/scan/nodes/%d/rotate-token", nodeID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate token: %d %s", rec.Code, rec.Body.String())
	}
	newToken := out["node_token"].(string)
	if newToken == "" || newToken == oldToken {
		t.Fatalf("new token = %q old = %q", newToken, oldToken)
	}
	rec, _ = h.do(http.MethodPost, "/api/scan-node/v1/heartbeat", oldToken, map[string]any{
		"instance_id": fmt.Sprintf("rotate-inst-%d", suffix), "status": "online", "version": "test",
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token heartbeat = %d, want 401", rec.Code)
	}
	rec, _ = h.do(http.MethodPost, "/api/scan-node/v1/heartbeat", newToken, map[string]any{
		"instance_id": fmt.Sprintf("rotate-inst-%d", suffix), "status": "online", "version": "test",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("new token heartbeat = %d %s", rec.Code, rec.Body.String())
	}

	rec, out = h.do(http.MethodGet, "/api/scan/nodes", h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes: %d %s", rec.Code, rec.Body.String())
	}
	for _, raw := range out["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["kind"] == scan.NodeKindLocal {
			localID := int64(node["id"].(float64))
			rec, _ = h.do(http.MethodPost, fmt.Sprintf("/api/scan/nodes/%d/rotate-token", localID), h.token, nil)
			if rec.Code != http.StatusConflict {
				t.Fatalf("local token rotation = %d, want 409", rec.Code)
			}
			break
		}
	}
}

func mustJSONBody(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestScanScheduleAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	rec, out := h.do(http.MethodPost, "/api/scan/schedules", h.token, map[string]any{
		"name": "api-schedule-test", "scope": map[string]any{"root_domains": []string{fmt.Sprintf("sched-api-%d.example.com", suffix)}},
		"cron_expr": "0 2 * * *", "timezone": "Asia/Shanghai",
		"node_placement": "local_only", "grace_seconds": 120,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", rec.Code, rec.Body.String())
	}
	scObj, _ := out["schedule"].(map[string]any)
	id := int64(scObj["id"].(float64))
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM scan_schedules WHERE id=$1`, id) })
	if _, ok := scObj["next_run_at"]; !ok {
		t.Fatalf("schedule missing next_run_at: %v", scObj)
	}
	rec, out = h.do(http.MethodPost, fmt.Sprintf("/api/scan/schedules/%d/pause", id), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body.String())
	}
	if paused := out["schedule"].(map[string]any); paused["enabled"] != false {
		t.Fatalf("pause did not disable: %v", paused)
	}
	rec, out = h.do(http.MethodPost, fmt.Sprintf("/api/scan/schedules/%d/resume", id), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body.String())
	}
	rec, out = h.do(http.MethodPost, fmt.Sprintf("/api/scan/schedules/%d/run-now", id), h.token, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("run now: %d %s", rec.Code, rec.Body.String())
	}
	job := out["job"].(map[string]any)
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM scan_jobs WHERE id=$1`, int64(job["id"].(float64))) })
	rec, out = h.do(http.MethodGet, fmt.Sprintf("/api/scan/schedules/%d/runs", id), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("runs: %d %s", rec.Code, rec.Body.String())
	}
}

func readLocalNodeToken(t *testing.T, dataDir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dataDir, "scan-node-token"))
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.TrimSpace(b))
}
