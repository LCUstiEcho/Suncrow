package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestRiskVerificationExecutionRechecksAuthorizationPG(t *testing.T) {
	skipWithoutDSN(t)
	t.Setenv("SUNCROW_RISK_VERIFY", "1")
	h := newScanAPIHarness(t)
	pg := h.s.m.PG()
	ctx := context.Background()
	stamp := time.Now().UnixNano()

	if err := pg.SetBool(settingRiskVerifyEnabled, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM settings WHERE key=$1`, settingRiskVerifyEnabled)
	})

	companyID, _, err := pg.Companies().UpsertCompany(fmt.Sprintf("risk-verify-auth-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	cveID := fmt.Sprintf("CVE-2099-verify-auth-%d", stamp)
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = pg.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = pg.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, cveID)
		_, _ = pg.Companies().DeleteCompanyWithAssets(companyID, true)
	})

	host := fmt.Sprintf("auth-%d.risk-verify.example", stamp)
	var assetID int64
	if err := pg.QueryRow(`
INSERT INTO assets(type, domain, root_domain, company_id, url, port, service_type)
VALUES ('service',$2,'risk-verify.example',$1,$3,443,'http')
RETURNING id`, companyID, host, "https://"+host).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	var refID int64
	if err := pg.QueryRow(`
SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1 AND kind='service'`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Exec(`
INSERT INTO company_scope(company_id, kind, domain, raw, reason, approved_by_operator)
VALUES ($1, 'domain', 'risk-verify.example', 'risk-verify.example', 'test', TRUE)`, companyID); err != nil {
		t.Fatal(err)
	}
	store := pg.RiskCalendar()
	if err := store.UpsertRiskCVE(ctx, db.RiskCVEWrite{
		CVEID: cveID, Title: "Synthetic verification authorization test", Description: "test",
		Vendor: "Synthetic", Product: "Gateway", Severity: "high", CVSS: 8.8, Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceRiskCVEMatches(ctx, cveID, "test-v1", []db.RiskIntelMatch{{
		AssetRefID: refID, AssetID: assetID, CompanyID: companyID, Reasons: []string{"cpe_exact_version"},
	}}); err != nil {
		t.Fatal(err)
	}
	var matchID int64
	if err := pg.QueryRow(`SELECT id FROM risk_intel_matches WHERE cve_id=$1 AND asset_ref_id=$2`, cveID, refID).Scan(&matchID); err != nil {
		t.Fatal(err)
	}
	req := &db.RiskVerificationRequest{MatchID: matchID, AssetRefID: refID, CompanyID: companyID}

	allowed, code, err := h.s.riskVerificationExecutionAllowed(ctx, req)
	if err != nil || allowed || code != "risk_verification_disabled" {
		t.Fatalf("disabled switch: allowed=%v code=%q err=%v", allowed, code, err)
	}
	if err := pg.SetBool(settingRiskVerifyEnabled, true); err != nil {
		t.Fatal(err)
	}
	rec, _ := h.do(http.MethodPost, fmt.Sprintf("/api/scan/risk/matches/%d/verification", matchID), h.token, map[string]any{
		"mode": "detect_only", "confirm_scope": true,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("manual create without authorization: %d %s", rec.Code, rec.Body.String())
	}
	now := time.Now().UTC()
	auth, err := pg.Authorizations().Create(ctx, companyID, db.CompanyAuthorizationCreate{
		AuthorizedBy: "test", AuthorizationRef: fmt.Sprintf("risk-verify-%d", stamp),
		StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	allowed, code, err = h.s.riskVerificationExecutionAllowed(ctx, req)
	if err != nil || !allowed || code != "" {
		t.Fatalf("authorized execution: allowed=%v code=%q err=%v", allowed, code, err)
	}
	if _, err := pg.Authorizations().Revoke(ctx, companyID, auth.ID, "test revoke", "test"); err != nil {
		t.Fatal(err)
	}
	allowed, code, err = h.s.riskVerificationExecutionAllowed(ctx, req)
	if err != nil || allowed || code != "company_authorization_missing" {
		t.Fatalf("revoked authorization: allowed=%v code=%q err=%v", allowed, code, err)
	}
}
