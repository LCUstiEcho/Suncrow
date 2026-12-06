package server

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetScanHistoryAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("asset-history-%d.example.com", suffix)
	jobID, runID := createAPIScanDiffJob(t, h.s.m.pg, fmt.Sprintf("asset-history-job-%d", suffix))
	assetID, err := h.s.m.pg.Assets().WithSource(db.AssetProvenanceInput{
		SourceKind: db.AssetSourceScan,
		SourceRef:  fmt.Sprintf("scan_job:%d/run:%d", jobID, runID),
		Engine:     "subfinder",
	}).UpsertSubdomain(db.UpsertSubdomainReq{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	if _, err := h.s.m.pg.Exec(`
INSERT INTO scan_observations(job_id,run_id,kind,asset_key,observed_at,data,record_hash)
VALUES($1,$2,'subdomain',$3,now(),'{"value":1}'::jsonb,'api-history-1')`,
		jobID, runID, domain); err != nil {
		t.Fatal(err)
	}

	rec, out := h.do(http.MethodGet, fmt.Sprintf("/api/assets/%d/scan-history", assetID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("scan history: %d %s", rec.Code, rec.Body.String())
	}
	if total, _ := out["total"].(float64); total != 1 {
		t.Fatalf("total = %v, body=%s", out["total"], rec.Body.String())
	}
	items, _ := out["observations"].([]any)
	if len(items) != 1 {
		t.Fatalf("observations = %v", out["observations"])
	}
	item, _ := items[0].(map[string]any)
	if item["job_name"] == "" || item["run_id"].(float64) != float64(runID) {
		t.Fatalf("history item = %v", item)
	}

	if rec, _ = h.do(http.MethodGet, fmt.Sprintf("/api/assets/%d/scan-history", assetID+999999), h.token, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset = %d %s", rec.Code, rec.Body.String())
	}
	rec, out = h.do(http.MethodGet, fmt.Sprintf("/api/assets/%d", assetID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("asset detail: %d %s", rec.Code, rec.Body.String())
	}
	asset, _ := out["asset"].(map[string]any)
	if asset == nil || asset["id"].(float64) != float64(assetID) {
		t.Fatalf("asset detail = %v", out["asset"])
	}
	if rec, _ = h.do(http.MethodGet, fmt.Sprintf("/api/assets/%d", assetID+999999), h.token, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset detail = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAssetUnassignedAndTagsAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("asset-tags-%d.example.com", suffix)
	var id int64
	if err := h.s.m.pg.QueryRow(`
INSERT INTO assets(type, domain, technologies) VALUES ('root_domain',$1,'{nginx}') RETURNING id`, domain).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE id=$1`, id) })

	rec, out := h.do(http.MethodGet, "/api/assets?unassigned=1&type=root_domain&limit=200", h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("unassigned list: %d %s", rec.Code, rec.Body.String())
	}
	found := false
	for _, raw := range out["assets"].([]any) {
		if int64(raw.(map[string]any)["id"].(float64)) == id {
			found = true
		}
	}
	if !found {
		t.Fatalf("asset %d missing from unassigned list: %s", id, rec.Body.String())
	}
	rec, out = h.do(http.MethodPatch, fmt.Sprintf("/api/assets/%d/tags", id), h.token, map[string]any{
		"tags": []string{"staging", "Staging", "admin"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update tags: %d %s", rec.Code, rec.Body.String())
	}
	tags, _ := out["asset"].(map[string]any)["tags"].([]any)
	if len(tags) != 2 || tags[0] != "staging" || tags[1] != "admin" {
		t.Fatalf("tags = %v", tags)
	}
	rec, _ = h.do(http.MethodPatch, fmt.Sprintf("/api/assets/%d/tags", id), h.token, map[string]any{
		"tags": []string{string(make([]byte, 65))},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized tag = %d, want 400", rec.Code)
	}
}
