package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestCreateCompanyWithAuthorizationPG(t *testing.T) {
	skipWithoutDSN(t)
	h := newScanAPIHarness(t)
	pg := h.s.m.PG()
	stamp := time.Now().UnixNano()
	name := fmt.Sprintf("risk-auth-company-%d", stamp)
	ref := fmt.Sprintf("SOW-%d", stamp)

	rec, out := h.do(http.MethodPost, "/api/companies", h.token, map[string]any{
		"name":  name,
		"scope": []any{},
		"authorization": map[string]any{
			"confirmed": true, "authorized_by": "Security Lead",
			"authorization_ref": ref, "duration_days": 30,
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create company with authorization: %d %s", rec.Code, rec.Body.String())
	}
	companyID := int64(out["id"].(float64))
	authorizationID, _ := out["authorization_id"].(float64)
	if companyID <= 0 || authorizationID <= 0 {
		t.Fatalf("response missing ids: %v", out)
	}
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = pg.Companies().DeleteCompanyWithAssets(companyID, true)
	})

	rec, summary := h.do(http.MethodGet, fmt.Sprintf("/api/scan/risk/review/summary?company_id=%d", companyID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary: %d %s", rec.Code, rec.Body.String())
	}
	auth, _ := summary["company_authorization"].(map[string]any)
	if auth == nil || auth["state"] != "active" || auth["authorization_ref"] != ref {
		t.Fatalf("summary company_authorization=%v", summary["company_authorization"])
	}
	endsAt, _ := auth["ends_at"].(string)
	if endsAt == "" {
		t.Fatalf("active authorization must expose ends_at: %v", auth)
	}

	// Invalid authorization payloads must be rejected before any company row exists.
	invalidCases := []struct {
		name string
		auth map[string]any
	}{
		{"unconfirmed", map[string]any{"confirmed": false, "authorized_by": "x", "authorization_ref": "r"}},
		{"missing authorizer", map[string]any{"confirmed": true, "authorization_ref": "r"}},
		{"missing reference", map[string]any{"confirmed": true, "authorized_by": "x"}},
		{"duration out of range", map[string]any{"confirmed": true, "authorized_by": "x", "authorization_ref": "r", "duration_days": 400}},
	}
	for index, tc := range invalidCases {
		invalidName := fmt.Sprintf("risk-auth-invalid-%d-%d", stamp, index)
		rec, _ := h.do(http.MethodPost, "/api/companies", h.token, map[string]any{
			"name": invalidName, "scope": []any{}, "authorization": tc.auth,
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		var count int
		if err := pg.QueryRow(`SELECT COUNT(*) FROM companies WHERE name=$1`, invalidName).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("%s: company row must not be created", tc.name)
		}
	}

	// Without the authorization block the company is still created, and the
	// summary reports a missing window instead of pretending it is authorized.
	plainName := fmt.Sprintf("risk-auth-plain-%d", stamp)
	rec, out = h.do(http.MethodPost, "/api/companies", h.token, map[string]any{
		"name": plainName, "scope": []any{},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create plain company: %d %s", rec.Code, rec.Body.String())
	}
	plainID := int64(out["id"].(float64))
	t.Cleanup(func() { _, _ = pg.Companies().DeleteCompanyWithAssets(plainID, true) })
	if _, exists := out["authorization_id"]; exists {
		t.Fatalf("plain company must not report authorization_id: %v", out)
	}
	rec, summary = h.do(http.MethodGet, fmt.Sprintf("/api/scan/risk/review/summary?company_id=%d", plainID), h.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain summary: %d %s", rec.Code, rec.Body.String())
	}
	auth, _ = summary["company_authorization"].(map[string]any)
	if auth == nil || auth["state"] != "missing" {
		t.Fatalf("plain company authorization=%v", summary["company_authorization"])
	}
}

func seedRiskBatchMatch(t *testing.T, h *scanAPIHarness, label string, withAuth bool) (companyID, matchID int64) {
	t.Helper()
	pg := h.s.m.PG()
	ctx := context.Background()
	stamp := time.Now().UnixNano()
	companyID, _, err := pg.Companies().UpsertCompany(fmt.Sprintf("risk-batch-%s-%d", label, stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	cveID := fmt.Sprintf("CVE-2099-%s-%d", label, stamp)
	host := fmt.Sprintf("%s-%d.risk-batch.example", label, stamp)
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = pg.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = pg.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, cveID)
		_, _ = pg.Companies().DeleteCompanyWithAssets(companyID, true)
	})
	var assetID int64
	if err := pg.QueryRow(`
INSERT INTO assets(type, domain, root_domain, company_id, url, port, service_type)
VALUES ('service',$2,'risk-batch.example',$1,$3,443,'http')
RETURNING id`, companyID, host, "https://"+host).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	var refID int64
	if err := pg.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1 AND kind='service'`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Exec(`
INSERT INTO company_scope(company_id, kind, domain, raw, reason, approved_by_operator)
VALUES ($1, 'domain', 'risk-batch.example', 'risk-batch.example', 'test', TRUE)`, companyID); err != nil {
		t.Fatal(err)
	}
	if withAuth {
		now := time.Now().UTC()
		if _, err := pg.Authorizations().Create(ctx, companyID, db.CompanyAuthorizationCreate{
			AuthorizedBy: "Security Lead", AuthorizationRef: fmt.Sprintf("BATCH-%s-%d", label, stamp),
			StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour),
		}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	store := pg.RiskCalendar()
	if err := store.UpsertRiskCVE(ctx, db.RiskCVEWrite{
		CVEID: cveID, Title: "Synthetic batch verification", Description: "test",
		Vendor: "Synthetic", Product: "Gateway", Severity: "high", CVSS: 8.8, Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceRiskCVEMatches(ctx, cveID, "test-v1", []db.RiskIntelMatch{{
		AssetRefID: refID, AssetID: assetID, CompanyID: companyID, Reasons: []string{"cpe_exact_version"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := pg.QueryRow(`SELECT id FROM risk_intel_matches WHERE cve_id=$1 AND asset_ref_id=$2`, cveID, refID).Scan(&matchID); err != nil {
		t.Fatal(err)
	}
	return companyID, matchID
}

func TestRiskBatchVerificationOutcomesPG(t *testing.T) {
	skipWithoutDSN(t)
	h := newScanAPIHarness(t)
	pg := h.s.m.PG()
	ctx := context.Background()
	if err := pg.SetBool(settingRiskVerifyEnabled, true); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetBool(settingRiskPOCEnabled, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM settings WHERE key = ANY($1::text[])`,
			"{risk_verify_enabled,risk_poc_enabled}")
	})

	authorizedCompany, authorizedMatch := seedRiskBatchMatch(t, h, "auth", true)
	_, unauthorizedMatch := seedRiskBatchMatch(t, h, "noauth", false)
	_, closedMatch := seedRiskBatchMatch(t, h, "closed", true)
	_, inactiveMatch := seedRiskBatchMatch(t, h, "inactive", true)
	_, _ = authorizedCompany, authorizedMatch

	store := pg.RiskCalendar()
	cfg := h.s.loadRiskReviewConfig()
	if !cfg.verifyEnabled || cfg.pocEnabled {
		t.Fatalf("config verify=%v poc=%v", cfg.verifyEnabled, cfg.pocEnabled)
	}

	queued := h.s.createRiskVerificationBatchItem(ctx, cfg, authorizedMatch, riskVerificationKindReadOnly, nil, "")
	if queued.Outcome != "queued" || queued.VerificationID <= 0 || len(queued.Checks) == 0 || queued.Mode == "" {
		t.Fatalf("authorized read-only item=%+v", queued)
	}
	reused := h.s.createRiskVerificationBatchItem(ctx, cfg, authorizedMatch, riskVerificationKindReadOnly, nil, "")
	if reused.Outcome != "reused" || reused.VerificationID != queued.VerificationID {
		t.Fatalf("active request must be reused: %+v", reused)
	}
	blocked := h.s.createRiskVerificationBatchItem(ctx, cfg, unauthorizedMatch, riskVerificationKindReadOnly, nil, "")
	if blocked.Outcome != "blocked" || blocked.ReasonCode != "company_authorization_missing" {
		t.Fatalf("unauthorized item=%+v", blocked)
	}
	closed := h.s.createRiskVerificationBatchItem(ctx, cfg, closedMatch, riskVerificationKindReadOnly, nil, "")
	if closed.Outcome != "queued" {
		t.Fatalf("closed fixture should start queued: %+v", closed)
	}

	// Triage ignored/closed maps to triage_closed rather than match_inactive.
	detail, err := store.GetMatch(ctx, closedMatch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionTriage(ctx, closedMatch, detail.Match.Revision, "closed", "test closed", nil); err != nil {
		t.Fatal(err)
	}
	closed = h.s.createRiskVerificationBatchItem(ctx, cfg, closedMatch, riskVerificationKindReadOnly, nil, "")
	if closed.Outcome != "skipped" || closed.ReasonCode != "triage_closed" {
		t.Fatalf("closed match item=%+v", closed)
	}

	// An inactive match (rematch cleared it) is reported as match_inactive.
	if _, err := pg.ExecContext(ctx, `UPDATE risk_intel_matches SET active=FALSE, cleared_at=now() WHERE id=$1`, inactiveMatch); err != nil {
		t.Fatal(err)
	}
	inactive := h.s.createRiskVerificationBatchItem(ctx, cfg, inactiveMatch, riskVerificationKindReadOnly, nil, "")
	if inactive.Outcome != "skipped" || inactive.ReasonCode != "match_inactive" {
		t.Fatalf("inactive match item=%+v", inactive)
	}

	// POC stays opt-in: disabled switch first, then missing template.
	pocDisabled := h.s.createRiskVerificationBatchItem(ctx, cfg, authorizedMatch, riskVerificationKindPOC, nil, "")
	if pocDisabled.Outcome != "skipped" || pocDisabled.ReasonCode != "poc_disabled" {
		t.Fatalf("poc disabled item=%+v", pocDisabled)
	}
	cfg.pocEnabled = true
	oldRoot := riskPOCTemplateRoot
	riskPOCTemplateRoot = t.TempDir()
	resetRiskPOCTemplateIndexForTest()
	t.Cleanup(func() {
		riskPOCTemplateRoot = oldRoot
		resetRiskPOCTemplateIndexForTest()
	})
	pocMissing := h.s.createRiskVerificationBatchItem(ctx, cfg, authorizedMatch, riskVerificationKindPOC, nil, "")
	if pocMissing.Outcome != "skipped" || pocMissing.ReasonCode != "template_not_found" {
		t.Fatalf("poc missing template item=%+v", pocMissing)
	}

	// HTTP contract: confirm_scope and level are validated, ids are deduplicated.
	rec, _ := h.do(http.MethodPost, "/api/scan/risk/verifications/batch", h.token, map[string]any{
		"match_ids": []int64{authorizedMatch}, "level": "read_only", "confirm_scope": false,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unconfirmed batch: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = h.do(http.MethodPost, "/api/scan/risk/verifications/batch", h.token, map[string]any{
		"match_ids": []int64{authorizedMatch}, "level": "bogus", "confirm_scope": true,
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid level batch: %d %s", rec.Code, rec.Body.String())
	}
	rec, out := h.do(http.MethodPost, "/api/scan/risk/verifications/batch", h.token, map[string]any{
		"match_ids": []int64{authorizedMatch, authorizedMatch, unauthorizedMatch},
		"level":     "read_only", "confirm_scope": true, "idempotency_key": "batch-test",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch endpoint: %d %s", rec.Code, rec.Body.String())
	}
	summary, _ := out["summary"].(map[string]any)
	if summary == nil || summary["requested"].(float64) != 2 || summary["reused"].(float64) != 1 ||
		summary["blocked"].(float64) != 1 {
		t.Fatalf("batch summary=%v body=%s", summary, rec.Body.String())
	}
	items, _ := out["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("batch items=%d", len(items))
	}
}
