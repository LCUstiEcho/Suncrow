package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestICPLookupUpdatesRootDomain(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("domain"); got != "icp-test.example.com" {
			t.Fatalf("domain = %q", got)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"domain":"icp-test.example.com","icp":"京ICP备99999999号-1","unitName":"Example ICP Co."}}`))
	}))
	defer provider.Close()

	h := newScanAPIHarness(t)
	suffix := time.Now().UnixNano()
	companyID, _, err := h.s.m.pg.Companies().UpsertCompany(fmt.Sprintf("icp-%d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.m.pg.Companies().DeleteCompany(companyID) })
	domain := "icp-test.example.com"
	if _, err := h.s.m.pg.Exec(`
INSERT INTO assets(type, domain, root_domain, company_id, company_source)
VALUES ('root_domain', $1, $1, $2, 'explicit')`, domain, companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE domain=$1`, domain)
	})

	rec, _ := h.do(http.MethodPut, "/api/asset-sources/icp/config", h.token, map[string]any{
		"enabled":  true,
		"base_url": provider.URL + "/lookup?domain={domain}",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("config: %d %s", rec.Code, rec.Body.String())
	}

	rec, out := h.do(http.MethodPost, "/api/asset-sources/icp/lookup", h.token, map[string]any{
		"company_id": companyID,
		"import":     true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("lookup: %d %s", rec.Code, rec.Body.String())
	}
	if got := int(out["updated"].(float64)); got != 1 {
		t.Fatalf("updated = %d, body=%s", got, rec.Body.String())
	}
	var icp string
	if err := h.s.m.pg.QueryRow(`SELECT icp FROM assets WHERE domain=$1`, domain).Scan(&icp); err != nil {
		t.Fatal(err)
	}
	if icp != "京ICP备99999999号-1" {
		t.Fatalf("icp = %q", icp)
	}

	rec, out = h.do(http.MethodPost, "/api/asset-sources/icp/import", h.token, map[string]any{
		"company_id": companyID,
		"overwrite":  true,
		"records":    []map[string]any{{"domain": domain, "icp": "京ICP备11111111号-2"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("manual import: %d %s", rec.Code, rec.Body.String())
	}
	if got := int(out["updated"].(float64)); got != 1 {
		t.Fatalf("manual updated = %d", got)
	}
	if err := h.s.m.pg.QueryRow(`SELECT icp FROM assets WHERE domain=$1`, domain).Scan(&icp); err != nil {
		t.Fatal(err)
	}
	if icp != "京ICP备11111111号-2" {
		t.Fatalf("icp after manual import = %q", icp)
	}
}
