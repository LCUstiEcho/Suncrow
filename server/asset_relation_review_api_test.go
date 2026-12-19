package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestParseAssetListQueryRelationFilters(t *testing.T) {
	query, err := parseAssetListQuery(url.Values{
		"relation_kind": []string{"trusts"},
		"has_relation":  []string{"true"},
	})
	if err != nil {
		t.Fatalf("valid relation filters rejected: %v", err)
	}
	if query.relationKind != "trusts" || query.hasRelation == nil || !*query.hasRelation {
		t.Fatalf("parsed relation filters = kind=%q has=%v", query.relationKind, query.hasRelation)
	}
	query, err = parseAssetListQuery(url.Values{"has_relation": []string{"false"}})
	if err != nil || query.hasRelation == nil || *query.hasRelation {
		t.Fatalf("has_relation=false parsed as %+v, %v", query, err)
	}
	if _, err := parseAssetListQuery(url.Values{"relation_kind": []string{"not-a-kind"}}); err == nil ||
		err.Error() != "invalid_relation_kind" {
		t.Fatalf("invalid relation_kind err = %v", err)
	}
	if _, err := parseAssetListQuery(url.Values{"has_relation": []string{"sometimes"}}); err == nil ||
		err.Error() != "invalid_has_relation" {
		t.Fatalf("invalid has_relation err = %v", err)
	}
}

func TestAssetRelationLinksAndReviewHTTP(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	s := &Server{m: m}
	marker := fmt.Sprintf("relation-http-%d", time.Now().UnixNano())
	companies := m.pg.Companies()
	companyA, _, err := companies.UpsertCompany(marker+"-a", "")
	if err != nil {
		t.Fatal(err)
	}
	companyB, _, err := companies.UpsertCompany(marker+"-b", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, id := range []int64{companyA, companyB} {
			_, _ = companies.DeleteCompanyWithAssets(id, true)
		}
	})
	scopeA, err := m.pg.AssetPlanes().ResolveOwnerScope("", companyA, false)
	if err != nil {
		t.Fatal(err)
	}
	scopeB, err := m.pg.AssetPlanes().ResolveOwnerScope("", companyB, false)
	if err != nil {
		t.Fatal(err)
	}

	createAsset := func(companyID int64, suffix, displayName string) (int64, int64) {
		t.Helper()
		var assetID int64
		domain := marker + "-" + suffix + ".example.test"
		if err := m.pg.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_id, company_source)
VALUES ('subdomain',$1,$2,$3,'explicit') RETURNING id`, domain, domain, companyID).Scan(&assetID); err != nil {
			t.Fatal(err)
		}
		var refID int64
		if err := m.pg.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`UPDATE asset_refs SET display_name=$2 WHERE id=$1`, refID, displayName); err != nil {
			t.Fatal(err)
		}
		return assetID, refID
	}
	assetA, refA := createAsset(companyA, "a", "Visible A")
	_, refAOther := createAsset(companyA, "b", "Rejected A")
	_, refB := createAsset(companyB, "secret", "SECRET-CROSS-SCOPE-NAME")

	insertRelation := func(ownerScopeID, fromRef, toRef int64, kind, sourceID string) int64 {
		t.Helper()
		var relationID int64
		if err := m.pg.QueryRow(`
INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, source_kind, source_id, evidence)
VALUES ($1,$2,$3,$4,'http-test',$5,'{"secret":"must-not-leak"}'::jsonb) RETURNING id`,
			ownerScopeID, fromRef, toRef, kind, sourceID).Scan(&relationID); err != nil {
			t.Fatal(err)
		}
		return relationID
	}
	validRelation := insertRelation(scopeA.ID, refA, refAOther, "corresponds_to", "valid")
	dirtyRelation := insertRelation(scopeA.ID, refA, refB, "trusts", "dirty")

	request := func(method, target, body string, path map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		for key, value := range path {
			req.SetPathValue(key, value)
		}
		req = withPrincipal(req, &Principal{User: &db.User{ID: 1, Username: "operator", Role: db.UserRoleOperator}})
		rec := httptest.NewRecorder()
		switch {
		case strings.Contains(target, "/api/asset-planes/"):
			s.assetPlaneItemLinks(rec, req)
		case strings.Contains(target, "/api/assets/"):
			s.assetLinks(rec, req)
		default:
			s.reviewAssetRelation(rec, req)
		}
		return rec
	}

	linksRec := request(http.MethodGet, fmt.Sprintf("/api/assets/%d/links", assetA), "", map[string]string{
		"id": strconv.FormatInt(assetA, 10),
	})
	if linksRec.Code != http.StatusOK {
		t.Fatalf("external links status=%d body=%s", linksRec.Code, linksRec.Body.String())
	}
	if strings.Contains(linksRec.Body.String(), "SECRET-CROSS-SCOPE-NAME") ||
		strings.Contains(linksRec.Body.String(), "must-not-leak") {
		t.Fatalf("external links leaked dirty endpoint or evidence: %s", linksRec.Body.String())
	}
	var linksPayload db.AssetLinks
	if err := json.Unmarshal(linksRec.Body.Bytes(), &linksPayload); err != nil {
		t.Fatal(err)
	}
	if linksPayload.Counts.Relations != 1 || len(linksPayload.Relations) != 1 ||
		linksPayload.Relations[0].RelationID != validRelation {
		t.Fatalf("external links payload = %+v", linksPayload)
	}
	badLinksReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/assets/%d/links?include_rejected=maybe", assetA), nil)
	badLinksReq.SetPathValue("id", strconv.FormatInt(assetA, 10))
	badLinksReq = withPrincipal(badLinksReq, &Principal{User: &db.User{ID: 1, Username: "operator", Role: db.UserRoleOperator}})
	badLinksRec := httptest.NewRecorder()
	s.assetLinks(badLinksRec, badLinksReq)
	if badLinksRec.Code != http.StatusBadRequest || !strings.Contains(badLinksRec.Body.String(), "invalid_include_rejected") {
		t.Fatalf("invalid include_rejected status=%d body=%s", badLinksRec.Code, badLinksRec.Body.String())
	}

	createHost := func(scopeID int64, key, name string) int64 {
		t.Helper()
		var refID int64
		if err := m.pg.QueryRow(`INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
VALUES ($1,'intranet','host',$2,$3) RETURNING id`, scopeID, key, name).Scan(&refID); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`UPDATE asset_refs SET local_id=id WHERE id=$1`, refID); err != nil {
			t.Fatal(err)
		}
		if _, err := m.pg.Exec(`INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, join_state)
VALUES ($1,$2,$3,$4,'workgroup')`, refID, scopeID, key, name); err != nil {
			t.Fatal(err)
		}
		return refID
	}
	hostA := createHost(scopeA.ID, marker+"-host-a", "VISIBLE-HOST-A")
	hostB := createHost(scopeA.ID, marker+"-host-b", "VISIBLE-HOST-B")
	hostSecret := createHost(scopeB.ID, marker+"-host-secret", "SECRET-HOST-NAME")
	insertRelation(scopeA.ID, hostA, hostB, "corresponds_to", "host-valid")
	insertRelation(scopeA.ID, hostA, hostSecret, "corresponds_to", "host-dirty")
	planeLinksRec := request(http.MethodGet,
		fmt.Sprintf("/api/asset-planes/intranet/items/%d/links?company_id=%d", hostA, companyA), "",
		map[string]string{"plane": db.AssetPlaneIntranet, "refId": strconv.FormatInt(hostA, 10)})
	if planeLinksRec.Code != http.StatusOK {
		t.Fatalf("plane links status=%d body=%s", planeLinksRec.Code, planeLinksRec.Body.String())
	}
	if strings.Contains(planeLinksRec.Body.String(), "SECRET-HOST-NAME") ||
		strings.Contains(planeLinksRec.Body.String(), "must-not-leak") {
		t.Fatalf("plane links leaked dirty endpoint or evidence: %s", planeLinksRec.Body.String())
	}
	var planeLinks db.AssetLinks
	if err := json.Unmarshal(planeLinksRec.Body.Bytes(), &planeLinks); err != nil {
		t.Fatal(err)
	}
	if planeLinks.Counts.Relations != 1 || len(planeLinks.Relations) != 1 ||
		planeLinks.Relations[0].OtherRefID != hostB {
		t.Fatalf("plane links payload = %+v", planeLinks)
	}

	reviewPath := map[string]string{"id": strconv.FormatInt(validRelation, 10)}
	if rec := request(http.MethodPost, "/api/asset-relations/x/review", `{"decision":"maybe"}`, reviewPath); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "invalid_decision") {
		t.Fatalf("invalid decision status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPost, "/api/asset-relations/x/review", `{"decision":"reject"}`, reviewPath); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "review_reason_required") {
		t.Fatalf("reject without reason status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPost, "/api/asset-relations/x/review", `{"decision":"confirm"}`, reviewPath); rec.Code != http.StatusOK {
		t.Fatalf("confirm status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPost, "/api/asset-relations/x/review", `{"decision":"reject","reason":"false positive"}`, reviewPath); rec.Code != http.StatusOK {
		t.Fatalf("reject status=%d body=%s", rec.Code, rec.Body.String())
	}
	hiddenRec := request(http.MethodGet, fmt.Sprintf("/api/assets/%d/links", assetA), "", map[string]string{
		"id": strconv.FormatInt(assetA, 10),
	})
	var hidden db.AssetLinks
	if err := json.Unmarshal(hiddenRec.Body.Bytes(), &hidden); err != nil {
		t.Fatal(err)
	}
	if hidden.Counts.Relations != 0 || len(hidden.Relations) != 0 {
		t.Fatalf("rejected relation remained visible: %+v", hidden)
	}
	shownRec := request(http.MethodGet, fmt.Sprintf("/api/assets/%d/links?include_rejected=true", assetA), "", map[string]string{
		"id": strconv.FormatInt(assetA, 10),
	})
	var shown db.AssetLinks
	if err := json.Unmarshal(shownRec.Body.Bytes(), &shown); err != nil {
		t.Fatal(err)
	}
	if shown.Counts.Relations != 1 || len(shown.Relations) != 1 ||
		shown.Relations[0].ReviewState != "rejected" || shown.Relations[0].ReviewReason != "false positive" {
		t.Fatalf("include rejected payload = %+v", shown)
	}
	if rec := request(http.MethodPost, "/api/asset-relations/x/review", `{"decision":"confirm"}`,
		map[string]string{"id": strconv.FormatInt(dirtyRelation, 10)}); rec.Code != http.StatusNotFound {
		t.Fatalf("dirty relation review status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPost, "/api/asset-relations/x/review", `{"decision":"confirm"}`,
		map[string]string{"id": "999999999"}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing relation review status=%d body=%s", rec.Code, rec.Body.String())
	}
}
