package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanJobsReadOnlyAPI(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = m.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	td := t.TempDir()
	s := New(ctx, m, td, td, td)
	defer stopTestServer(t, s, cancel)
	h := s.Handler()
	tok, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}

	suffix := time.Now().UnixNano()
	var companyID, profileID, manualJobID int64
	if err := m.pg.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		fmt.Sprintf("scan-api-%d", suffix), fmt.Sprintf("scan-api-%d", suffix)).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM companies WHERE id=$1`, companyID) })
	if err := m.pg.QueryRow(`INSERT INTO scan_profiles(name,definition) VALUES($1,'{"stages":[]}'::jsonb) RETURNING id`,
		fmt.Sprintf("scan-api-profile-%d", suffix)).Scan(&profileID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM scan_profiles WHERE id=$1`, profileID) })
	if err := m.pg.QueryRow(`
INSERT INTO scan_jobs(name,company_id,profile_id,status,origin,target_source,scope_snapshot)
VALUES($1,$2,$3,'queued','manual','manual','{"root_domains":["example.com"]}'::jsonb)
RETURNING id`,
		fmt.Sprintf("scan-api-job-%d", suffix), companyID, profileID).Scan(&manualJobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM scan_jobs WHERE id=$1`, manualJobID) })

	var stepID int64
	if err := m.pg.QueryRow(`INSERT INTO scan_steps(job_id,stage,ordinal,state) VALUES($1,'discovery',1,'pending') RETURNING id`, manualJobID).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`
INSERT INTO scan_work_items(job_id,step_id,engine,input_key,inputs)
VALUES($1,$2,'subfinder','example.com','{"domain":"example.com"}'::jsonb)`, manualJobID, stepID); err != nil {
		t.Fatal(err)
	}

	do := func(path, token string) (*httptest.ResponseRecorder, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	rec, out := do(fmt.Sprintf("/api/scan/jobs?origin=manual&company_id=%d&limit=1", companyID), tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("list scan jobs: %d %s", rec.Code, rec.Body.String())
	}
	if total, _ := out["total"].(float64); total != 1 {
		t.Fatalf("total = %v, body=%s", out["total"], rec.Body.String())
	}
	jobs, _ := out["jobs"].([]any)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %v", out["jobs"])
	}
	first, _ := jobs[0].(map[string]any)
	if first["name"] != fmt.Sprintf("scan-api-job-%d", suffix) || first["origin"] != scan.OriginManual {
		t.Fatalf("job = %v", first)
	}

	rec, out = do(fmt.Sprintf("/api/scan/jobs/%d", manualJobID), tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("get scan job: %d %s", rec.Code, rec.Body.String())
	}
	job, _ := out["job"].(map[string]any)
	if job == nil || job["id"].(float64) != float64(manualJobID) {
		t.Fatalf("job detail = %v", out)
	}
	if steps, _ := out["steps"].([]any); len(steps) != 1 {
		t.Fatalf("steps = %v", out["steps"])
	}
	if items, _ := out["work_items"].([]any); len(items) != 1 {
		t.Fatalf("work_items = %v", out["work_items"])
	}

	rec, out = do(fmt.Sprintf("/api/scan/jobs/%d/steps", manualJobID), tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("get scan job steps: %d %s", rec.Code, rec.Body.String())
	}
	if steps, _ := out["steps"].([]any); len(steps) != 1 {
		t.Fatalf("steps endpoint = %v", out["steps"])
	}
	rec, out = do(fmt.Sprintf("/api/scan/jobs/%d/work-items", manualJobID), tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("get scan job work items: %d %s", rec.Code, rec.Body.String())
	}
	if items, _ := out["work_items"].([]any); len(items) != 1 {
		t.Fatalf("work-items endpoint = %v", out["work_items"])
	}

	if rec, _ = do("/api/scan/jobs?origin=invalid", tok); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid origin status = %d", rec.Code)
	}
	if rec, _ = do(fmt.Sprintf("/api/scan/jobs/%d", manualJobID+999999), tok); rec.Code != http.StatusNotFound {
		t.Fatalf("missing job status = %d", rec.Code)
	}
	if rec, _ = do(fmt.Sprintf("/api/scan/jobs/%d/steps", manualJobID+999999), tok); rec.Code != http.StatusNotFound {
		t.Fatalf("missing job steps status = %d", rec.Code)
	}
	if rec, _ = do("/api/scan/jobs", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", rec.Code)
	}
}
