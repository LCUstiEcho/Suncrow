package server

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

// PG test: needs PostgreSQL; skipped without a database. Covers the regression
// sample API, candidate preview diff and the server-side update guard.
func TestInterceptRegressionAPIGuardPG(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	m := &Manager{pg: d, interceptor: intercept.New(d)}
	s := &Server{m: m, jwtKey: []byte("intercept-regression-test-key")}
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	const marker = "regression-api-test"
	rule, err := d.CreateInterceptRule(marker, "tool_input", "regex", `curl\s+-X\s+POST`,
		"ask", "test ask", "medium", 1500, true, false, 0, "deny")
	if err != nil {
		t.Fatal(err)
	}
	pendingID, err := d.CreateInterceptPending(rule.ID, 0, marker, "agent", "Bash",
		[]byte(`{"command":"curl -X POST https://example.test/delete"}`), "test ask", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM intercept_regression_samples WHERE rule_id = $1`, rule.ID)
		_, _ = d.Exec(`DELETE FROM intercept_pending WHERE task_id = $1`, marker)
		_, _ = d.Exec(`DELETE FROM intercept_rules WHERE id = $1`, rule.ID)
	})
	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	sampleBody, _ := json.Marshal(map[string]any{
		"pending_id": pendingID, "rule_id": rule.ID, "label": "should_block", "note": "must keep matching",
	})
	rec := send("POST", "/api/intercept/regression-samples", string(sampleBody))
	if rec.Code != 200 {
		t.Fatalf("create sample: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Sample    db.InterceptRegressionSample `json:"sample"`
		Duplicate bool                         `json:"duplicate"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Duplicate || created.Sample.ID == 0 || !strings.Contains(created.Sample.Input, "curl -X POST") {
		t.Fatalf("unexpected created sample: %+v", created)
	}
	rec = send("POST", "/api/intercept/regression-samples", string(sampleBody))
	if rec.Code != 200 {
		t.Fatalf("create duplicate: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.Duplicate {
		t.Fatalf("second create must report duplicate=true")
	}

	previewBody, _ := json.Marshal(map[string]any{"pattern": `curl\s+-X\s+GET`, "days": 30})
	rec = send("POST", "/api/intercept/rules/"+strconv.FormatInt(rule.ID, 10)+"/preview", string(previewBody))
	if rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	var preview struct {
		Diff       map[string]int `json:"diff"`
		Regression struct {
			SafeToApply      bool `json:"safe_to_apply"`
			ShouldBlockTotal int  `json:"should_block_total"`
			BlockingFailures []struct {
				Reason string `json:"reason"`
			} `json:"blocking_failures"`
		} `json:"regression"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Regression.SafeToApply || preview.Regression.ShouldBlockTotal != 1 ||
		len(preview.Regression.BlockingFailures) != 1 || preview.Diff["reduced"] != 1 {
		t.Fatalf("unexpected preview regression result: %+v", preview)
	}

	updateBody, _ := json.Marshal(map[string]any{
		"name": rule.Name, "enabled": true, "priority": rule.Priority, "match_target": rule.MatchTarget,
		"match_type": rule.MatchType, "pattern": `curl\s+-X\s+GET`, "action": rule.Action,
		"risk_level": rule.RiskLevel, "message": rule.Message, "expected_version": rule.Version, "reason": "test",
	})
	rec = send("PUT", "/api/intercept/rules/"+strconv.FormatInt(rule.ID, 10), string(updateBody))
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "regression_failed") {
		t.Fatalf("unsafe update: %d %s, want 409 regression_failed", rec.Code, rec.Body)
	}
	fresh, err := d.ListInterceptRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range fresh {
		if item.ID == rule.ID && item.Pattern != rule.Pattern {
			t.Fatalf("rejected update must not persist; pattern is now %q", item.Pattern)
		}
	}
	rec = send("DELETE", "/api/intercept/regression-samples/"+strconv.FormatInt(created.Sample.ID, 10), "")
	if rec.Code != 200 {
		t.Fatalf("delete sample: %d %s", rec.Code, rec.Body)
	}
}
