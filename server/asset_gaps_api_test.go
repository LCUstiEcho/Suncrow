package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func gapTestUserToken(t *testing.T, d *db.DB, jwtKey []byte, role string) string {
	t.Helper()
	suffix := fmt.Sprintf("%s-%d", role, time.Now().UnixNano())
	user, err := d.CreateUser(db.NewUser{Username: "gap-" + suffix, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	sessionID := "gap-session-" + suffix
	expiresAt := time.Now().Add(time.Hour)
	if _, err := d.CreateSession(sessionID, user.ID, expiresAt, "test", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	token, err := signUserJWT(jwtKey, user.ID, sessionID, expiresAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM user_sessions WHERE user_id=$1`, user.ID)
		_, _ = d.Exec(`DELETE FROM users WHERE id=$1`, user.ID)
	})
	return token
}

func TestListAssetCollectionGapsOwnerScopeAuthPG(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	jwtKey := []byte("asset-gaps-owner-scope-test-key")
	s := &Server{m: &Manager{pg: d}, jwtKey: jwtKey}
	h := s.Handler()

	viewerToken := gapTestUserToken(t, d, jwtKey, db.UserRoleViewer)
	operatorToken := gapTestUserToken(t, d, jwtKey, db.UserRoleOperator)

	unassignedScope, err := d.AssetPlanes().ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatalf("resolve unassigned scope: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name, nkey) VALUES($1,$2) RETURNING id`,
		"gap-scope-"+suffix, "gap-scope-"+suffix).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})
	if _, err := d.Exec(`INSERT INTO asset_owner_scopes(kind, company_id) VALUES('company',$1) ON CONFLICT DO NOTHING`, companyID); err != nil {
		t.Fatal(err)
	}
	companyScope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatalf("resolve company scope: %v", err)
	}

	gapCode := "test_gap_" + suffix
	insertGap := func(scopeID int64, name string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`
INSERT INTO asset_collection_gaps(owner_scope_id, plane, entity_kind, entity_name, gap_code, reason_category, suggested_action)
VALUES($1, 'intranet', 'host', $2, $3, 'not_collected', 'complete')
RETURNING id`, scopeID, name, gapCode).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	companyGapID := insertGap(companyScope.ID, "company-host.example")
	unassignedGapID := insertGap(unassignedScope.ID, "unassigned-internal-host")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_collection_gaps WHERE gap_code=$1`, gapCode)
	})

	get := func(token, rawQuery string) (int, db.AssetCollectionGapPage) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/asset-gaps?"+rawQuery, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var page db.AssetCollectionGapPage
		if rec.Code == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatalf("decode gaps page: %v body=%s", err, rec.Body)
			}
		}
		return rec.Code, page
	}
	hasItem := func(page db.AssetCollectionGapPage, id int64) bool {
		for _, it := range page.Items {
			if it.ID == id {
				return true
			}
		}
		return false
	}

	code, _ := get(viewerToken, "owner_scope=unassigned")
	if code != 403 {
		t.Fatalf("viewer unassigned owner_scope status = %d, want 403", code)
	}

	code, page := get(viewerToken, "gap_code="+gapCode)
	if code != 200 {
		t.Fatalf("viewer default gaps status = %d, want 200", code)
	}
	if !hasItem(page, companyGapID) || hasItem(page, unassignedGapID) {
		t.Fatalf("viewer default items = %+v, want company gap only", page.Items)
	}
	if page.Counts["open"] != 1 {
		t.Fatalf("viewer default counts = %+v, want open=1", page.Counts)
	}

	code, page = get(viewerToken, fmt.Sprintf("company_id=%d&gap_code=%s", companyID, gapCode))
	if code != 200 || !hasItem(page, companyGapID) || hasItem(page, unassignedGapID) {
		t.Fatalf("viewer company_id query code=%d items=%+v", code, page.Items)
	}

	code, page = get(viewerToken, "company_id=999999999&gap_code="+gapCode)
	if code != 200 || page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("viewer missing company scope code=%d total=%d, want empty result not unfiltered list", code, page.Total)
	}

	code, page = get(operatorToken, "owner_scope=unassigned&gap_code="+gapCode)
	if code != 200 || !hasItem(page, unassignedGapID) || hasItem(page, companyGapID) {
		t.Fatalf("operator unassigned query code=%d items=%+v", code, page.Items)
	}

	code, page = get(operatorToken, "gap_code="+gapCode)
	if code != 200 || !hasItem(page, companyGapID) || !hasItem(page, unassignedGapID) {
		t.Fatalf("operator default query should keep seeing both scopes: code=%d items=%+v", code, page.Items)
	}
}
