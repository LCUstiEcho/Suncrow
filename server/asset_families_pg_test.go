package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// PG test: needs a PostgreSQL database (SUNCROW_PG_DSN); skipped without one.
// It seeds one root-domain family and checks the list/detail HTTP contracts the
// asset UI consumes.
func TestAssetFamilyAPIPG(t *testing.T) {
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
	root := fmt.Sprintf("family-api-%d.example", seed)
	host := "app." + root
	ip := "203.0.113.91"
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("family-api-company-%d", seed), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE root_domain=$1 OR domain=$1 OR ip=$2`, root, ip)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})

	as := d.Assets()
	if _, err := as.WithSource(db.AssetProvenanceInput{
		SourceKind: db.AssetSourceScan, SourceRef: "task:1",
	}).UpsertRootDomain(db.UpsertRootDomainReq{Domain: root}); err != nil {
		t.Fatal(err)
	}
	if _, err := as.WithSource(db.AssetProvenanceInput{
		SourceKind: db.AssetSourceFOFA, SourceRef: "fofa:run:1",
	}).UpsertHTTPService(db.UpsertHTTPServiceReq{
		URL: "https://" + host, IP: ip, PageTitle: "Family API",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE assets SET company_id=$1, company_source='explicit'
WHERE root_domain=$2 OR domain=$2 OR (type='ip' AND ip=$3)`, companyID, root, ip); err != nil {
		t.Fatal(err)
	}

	s := &Server{m: &Manager{pg: d}, jwtKey: []byte("asset-family-api-test-key")}
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	list := get(fmt.Sprintf("/api/assets/families?company_id=%d&q=%s", companyID, root))
	if list.Code != http.StatusOK {
		t.Fatalf("families: %d %s", list.Code, list.Body)
	}
	var listBody struct {
		Total    int                     `json:"total"`
		Families []db.AssetFamilySummary `json:"families"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listBody); err != nil {
		t.Fatal(err)
	}
	if listBody.Total != 1 || len(listBody.Families) != 1 {
		t.Fatalf("families payload = %s", list.Body)
	}
	family := listBody.Families[0]
	if family.RootDomain != root || family.RootDomainCount != 1 || family.SubdomainCount != 1 ||
		family.ServiceCount != 1 || family.IPCount != 1 || family.Total != 3 {
		t.Fatalf("family summary = %+v", family)
	}

	detail := get(fmt.Sprintf("/api/assets/family?company_id=%d&root_domain=%s", companyID, root))
	if detail.Code != http.StatusOK {
		t.Fatalf("family detail: %d %s", detail.Code, detail.Body)
	}
	var detailBody struct {
		Family db.AssetFamilyDetail `json:"family"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &detailBody); err != nil {
		t.Fatal(err)
	}
	if detailBody.Family.RootDomain != root || detailBody.Family.Total != 3 ||
		detailBody.Family.IPCount != 1 || len(detailBody.Family.Sources) == 0 {
		t.Fatalf("family detail = %+v", detailBody.Family)
	}

	bad := get("/api/assets/family?root_domain=..")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid root: %d %s", bad.Code, bad.Body)
	}
}
