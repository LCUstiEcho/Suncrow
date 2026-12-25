package server

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/LCUstiEcho/suncrow/db"
)

func ruleTestFacts() db.RiskReviewFacts {
	return db.RiskReviewFacts{
		MatchID: 101, CVEID: "CVE-2099-0101", AssetRefID: 202, CompanyID: 303,
		Active: true, MatchReasons: []string{"cpe_exact_version"}, MatcherVersion: "risk-matcher-v1",
		EvidenceLevel: "fingerprint_matched", ExploitabilityState: "not_tested", TriageState: "pending_review",
		DisplayName: "secret-asset.example", CVETitle: "nginx issue", CVEDescription: "desc",
		Vendor: "f5", Product: "nginx", Severity: "high", CVSS: 7.5,
		ServiceProduct: "nginx", ServiceVersion: "1.18.0", WebServer: "nginx",
		AssetURL: "https://secret-asset.example:8443", AssetIP: "203.0.113.9", AssetPort: 8443,
	}
}

func TestEvaluateRiskReviewRulesTable(t *testing.T) {
	cases := []struct {
		name        string
		mutate      func(*db.RiskReviewFacts)
		wantRule    string
		wantVerdict string
	}{
		{"exact_version_cpe", func(f *db.RiskReviewFacts) {}, "exact_version_cpe", "likely_affected"},
		{"wildcard_without_version", func(f *db.RiskReviewFacts) {
			f.MatchReasons = []string{"cpe_product_wildcard"}
			f.ServiceVersion = ""
		}, "wildcard_cpe_without_version", "needs_verification"},
		{"weak_product_match", func(f *db.RiskReviewFacts) {
			f.MatchReasons = []string{"product_token_fallback"}
			f.ServiceVersion = ""
		}, "weak_product_match", "needs_verification"},
		{"product_fingerprint_without_version", func(f *db.RiskReviewFacts) {
			f.MatchReasons = []string{"product_name_fingerprint"}
			f.ServiceVersion = ""
		}, "product_fingerprint_without_version", "needs_verification"},
		{"linked_open_beats_fingerprint", func(f *db.RiskReviewFacts) {
			f.LinkedFindings = []db.RiskReviewFindingFact{{ID: 1, Status: "confirmed", Severity: "high"}}
		}, "linked_finding_open", "already_covered"},
		{"linked_resolved", func(f *db.RiskReviewFacts) {
			f.LinkedFindings = []db.RiskReviewFindingFact{{ID: 2, Status: "resolved", Severity: "medium"}}
		}, "linked_finding_resolved", "already_covered"},
		{"false_positive_is_not_covered", func(f *db.RiskReviewFacts) {
			f.LinkedFindings = []db.RiskReviewFindingFact{{ID: 3, Status: "false_positive", Severity: "low"}}
		}, "exact_version_cpe", "likely_affected"},
		{"duplicate_is_not_covered", func(f *db.RiskReviewFacts) {
			f.MatchReasons = []string{"product_token_fallback"}
			f.ServiceVersion = ""
			f.LinkedFindings = []db.RiskReviewFindingFact{{ID: 4, Status: "duplicate", Severity: "low"}}
		}, "weak_product_match", "needs_verification"},
		{"mixed_resolved_open_is_open", func(f *db.RiskReviewFacts) {
			f.LinkedFindings = []db.RiskReviewFindingFact{
				{ID: 5, Status: "resolved", Severity: "low"},
				{ID: 6, Status: "in_progress", Severity: "high"},
			}
		}, "linked_finding_open", "already_covered"},
		{"archived_asset_not_negative", func(f *db.RiskReviewFacts) {
			f.Archived = true
			f.MatchReasons = []string{"product_token_fallback"}
			f.ServiceVersion = ""
		}, "weak_product_match", "needs_verification"},
		{"no_rule_hit", func(f *db.RiskReviewFacts) {
			f.MatchReasons = []string{"something_else"}
		}, "", ""},
	}
	for _, tc := range cases {
		facts := ruleTestFacts()
		tc.mutate(&facts)
		got := evaluateRiskReviewRules(facts)
		if tc.wantRule == "" {
			if got != nil {
				t.Fatalf("%s: expected no rule, got %+v", tc.name, got)
			}
			continue
		}
		if got == nil || got.RuleID != tc.wantRule || got.Verdict != tc.wantVerdict {
			t.Fatalf("%s: got %+v want rule=%s verdict=%s", tc.name, got, tc.wantRule, tc.wantVerdict)
		}
		if tc.wantVerdict == "likely_not_applicable" {
			t.Fatalf("%s: rules must never produce likely_not_applicable", tc.name)
		}
	}
	inactive := ruleTestFacts()
	inactive.Active = false
	if got := evaluateRiskReviewRules(inactive); got != nil {
		t.Fatalf("inactive match must not produce a rule suggestion: %+v", got)
	}
}

func validAIModelJSON() string {
	return `{"items":[{"match_id":101,"verdict":"likely_affected","confidence":"medium","recommended_action":"verify","reason":"version fingerprint matches","missing_evidence":["patch level"],"citations":[{"kind":"match_reason","ref":"cpe_exact_version"},{"kind":"asset_field","ref":"service_version"}],"verification_plan":{"goal":"confirm version","checks":["tls_cert","version_probe","http_fingerprint","bogus"]}}]}`
}

func TestValidateRiskReviewOutputValidAndNormalised(t *testing.T) {
	valid, rejected, err := validateRiskReviewOutput(validAIModelJSON(), []db.RiskReviewFacts{ruleTestFacts()})
	if err != nil || len(rejected) != 0 || len(valid) != 1 {
		t.Fatalf("valid=%d rejected=%d err=%v", len(valid), len(rejected), err)
	}
	item := valid[0]
	if item.Verdict != "likely_affected" || item.Confidence != "medium" {
		t.Fatalf("item=%+v", item)
	}
	if item.Plan == nil || len(item.Plan.Checks) != 3 {
		t.Fatalf("plan should be whitelist-filtered in fixed order: %+v", item.Plan)
	}
	if item.Plan.Checks[0] != "http_fingerprint" || item.Plan.Checks[1] != "version_probe" || item.Plan.Checks[2] != "tls_cert" {
		t.Fatalf("plan check order=%v", item.Plan.Checks)
	}
	// A plan whose checks are all filtered out becomes nil.
	noChecks := `{"items":[{"match_id":101,"verdict":"needs_verification","confidence":"low","recommended_action":"verify","reason":"r","missing_evidence":[],"citations":[{"kind":"match_reason","ref":"cpe_exact_version"}],"verification_plan":{"goal":"g","checks":["nonsense"]}}]}`
	valid, rejected, err = validateRiskReviewOutput(noChecks, []db.RiskReviewFacts{ruleTestFacts()})
	if err != nil || len(rejected) != 0 || len(valid) != 1 || valid[0].Plan != nil {
		t.Fatalf("empty plan should normalise to nil: valid=%+v rejected=%v err=%v", valid, rejected, err)
	}
}

func TestValidateRiskReviewOutputProtocolErrors(t *testing.T) {
	facts := []db.RiskReviewFacts{ruleTestFacts()}
	cases := map[string]string{
		"invalid_json":       `not json`,
		"not_object":         `[]`,
		"extra_top_key":      `{"items":[],"extra":1}`,
		"missing_items":      `{}`,
		"items_not_array":    `{"items":{}}`,
		"wrong_count":        `{"items":[]}`,
		"missing_key":        `{"items":[{"match_id":101,"verdict":"needs_verification","confidence":"low","recommended_action":"verify","reason":"r","missing_evidence":[]}]}`,
		"unknown_key":        `{"items":[{"match_id":101,"verdict":"needs_verification","confidence":"low","recommended_action":"verify","reason":"r","missing_evidence":[],"citations":[{"kind":"match_reason","ref":"cpe_exact_version"}],"extra":1}]}`,
		"target_key":         `{"items":[{"match_id":101,"verdict":"needs_verification","confidence":"low","recommended_action":"verify","reason":"r","missing_evidence":[],"citations":[{"kind":"match_reason","ref":"cpe_exact_version"}],"verification_plan":{"goal":"g","checks":["http_fingerprint"],"target":"http://evil"}}]}`,
		"unknown_match":      `{"items":[{"match_id":999,"verdict":"needs_verification","confidence":"low","recommended_action":"verify","reason":"r","missing_evidence":[],"citations":[{"kind":"match_reason","ref":"cpe_exact_version"}]}]}`,
		"duplicate_match_id": `{"items":[{"match_id":101,"verdict":"needs_verification","confidence":"low","recommended_action":"verify","reason":"r","missing_evidence":[],"citations":[{"kind":"match_reason","ref":"cpe_exact_version"}]},{"match_id":101,"verdict":"needs_verification","confidence":"low","recommended_action":"verify","reason":"r","missing_evidence":[],"citations":[{"kind":"match_reason","ref":"cpe_exact_version"}]}]}`,
	}
	for name, text := range cases {
		valid, rejected, err := validateRiskReviewOutput(text, facts)
		if err == nil {
			t.Fatalf("%s: expected protocol error, got valid=%+v rejected=%+v", name, valid, rejected)
		}
		if _, ok := err.(*riskReviewProtocolError); !ok {
			t.Fatalf("%s: error type %T (%v)", name, err, err)
		}
	}
}

func TestValidateRiskReviewOutputItemLevelRejections(t *testing.T) {
	batch := []db.RiskReviewFacts{ruleTestFacts(), ruleTestFacts()}
	batch[1].MatchID = 102
	item := func(matchID int, verdict, confidence, action, reason string, citations string) string {
		return `{"match_id":` + itoa(matchID) + `,"verdict":"` + verdict + `","confidence":"` + confidence +
			`","recommended_action":"` + action + `","reason":"` + reason + `","missing_evidence":[],"citations":` + citations + `}`
	}
	good := item(101, "likely_affected", "medium", "verify", "ok", `[{"kind":"match_reason","ref":"cpe_exact_version"}]`)
	badEnum := item(102, "definitely_safe", "medium", "verify", "ok", `[{"kind":"match_reason","ref":"cpe_exact_version"}]`)
	valid, rejected, err := validateRiskReviewOutput(`{"items":[`+good+`,`+badEnum+`]}`, batch)
	if err != nil {
		t.Fatalf("item-level rejection must not fail the batch: %v", err)
	}
	if len(valid) != 1 || valid[0].Facts.MatchID != 101 {
		t.Fatalf("valid=%+v", valid)
	}
	if len(rejected) != 1 || rejected[0].MatchID != 102 || rejected[0].Code != "invalid_enum" {
		t.Fatalf("rejected=%+v", rejected)
	}

	rejectCases := map[string]string{
		"empty_reason":       item(101, "needs_verification", "low", "verify", "  ", `[{"kind":"match_reason","ref":"cpe_exact_version"}]`),
		"empty_citations":    item(101, "needs_verification", "low", "verify", "r", `[]`),
		"unknown_citation":   item(101, "needs_verification", "low", "verify", "r", `[{"kind":"match_reason","ref":"nope"}]`),
		"unknown_finding":    item(101, "already_covered", "low", "close", "r", `[{"kind":"finding","ref":"999"}]`),
		"not_applicable_neg": item(101, "likely_not_applicable", "low", "ignore", "r", `[{"kind":"finding","ref":"1"}]`),
		"url_citation":       item(101, "needs_verification", "low", "verify", "r", `[{"kind":"asset_field","ref":"url"}]`),
	}
	for name, text := range rejectCases {
		valid, rejected, err := validateRiskReviewOutput(`{"items":[`+text+`]}`, []db.RiskReviewFacts{ruleTestFacts()})
		if err != nil {
			t.Fatalf("%s: unexpected protocol error: %v", name, err)
		}
		if len(valid) != 0 || len(rejected) != 1 {
			t.Fatalf("%s: valid=%d rejected=%+v", name, len(valid), rejected)
		}
	}
	// likely_not_applicable is accepted when it cites a concrete fact.
	ok := item(101, "likely_not_applicable", "low", "ignore", "version differs", `[{"kind":"asset_field","ref":"service_version"}]`)
	if valid, rejected, err := validateRiskReviewOutput(`{"items":[`+ok+`]}`, []db.RiskReviewFacts{ruleTestFacts()}); err != nil || len(valid) != 1 || len(rejected) != 0 {
		t.Fatalf("negative with concrete fact should pass: %v %v %v", valid, rejected, err)
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	digits := []byte{}
	for v > 0 {
		digits = append([]byte{byte('0' + v%10)}, digits...)
		v /= 10
	}
	return string(digits)
}

func TestBuildRiskReviewEvidencePackMinimisesData(t *testing.T) {
	facts := ruleTestFacts()
	facts.LinkedFindings = []db.RiskReviewFindingFact{{ID: 9, Status: "confirmed", Severity: "high"}}
	facts.RecentEvidence = []db.RiskReviewEvidenceFact{{
		Kind: "observation", ID: 7,
		Conclusion: "banner 1.18.0 at https://secret-asset.example:8443/login from 203.0.113.9",
	}}
	redacted, err := buildRiskReviewEvidencePack(riskReviewConfig{}, "zh-CN", []db.RiskReviewFacts{facts})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-asset.example", "203.0.113.9", "8443"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("default evidence pack leaked %q: %s", secret, redacted)
		}
	}
	if !strings.Contains(redacted, `"task":"risk_review"`) || !strings.Contains(redacted, `"prompt_version":"`+db.RiskReviewPromptVersion+`"`) {
		t.Fatalf("pack missing protocol fields: %s", redacted)
	}
	withHost, err := buildRiskReviewEvidencePack(riskReviewConfig{sendIdentifiers: true}, "en-US", []db.RiskReviewFacts{facts})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withHost, "secret-asset.example") || strings.Contains(withHost, "203.0.113.9") {
		t.Fatalf("host-only opt-in failed: %s", withHost)
	}
	if strings.Contains(withHost, "https://secret-asset.example") || !strings.Contains(withHost, "banner 1.18.0") {
		t.Fatalf("evidence summary was not sanitized while keeping the safe fragment: %s", withHost)
	}
}

func TestRiskReviewRetryableProviderError(t *testing.T) {
	retryable := []string{
		"HTTP 500: upstream error",
		"status 503: service unavailable",
		"connection reset by peer",
		"unexpected EOF",
		"request timed out",
	}
	for _, text := range retryable {
		if !riskReviewRetryableProviderError(errors.New(text)) {
			t.Errorf("expected retryable: %q", text)
		}
	}
	permanent := []string{
		"HTTP 400: invalid request",
		"status 401: unauthorized",
		"HTTP 429: rate limit exceeded",
		"quota exhausted",
		"context length exceeded: too long",
		"HTTP 403: forbidden",
	}
	for _, text := range permanent {
		if riskReviewRetryableProviderError(errors.New(text)) {
			t.Errorf("expected non-retryable: %q", text)
		}
	}
}

type riskReviewTruncatingProvider struct {
	requests []llm.CompletionRequest
}

func (p *riskReviewTruncatingProvider) Complete(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.requests = append(p.requests, req)
	return llm.Message{Role: llm.RoleAssistant}, "length", llm.Usage{OutputTokens: 8192}, nil
}

func (p *riskReviewTruncatingProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		yield(llm.StreamEvent{}, errors.New("test expects complete"))
	}
}

func TestRiskReviewCallModelUsesLargerBudgetAndLeavesTruncationForSplit(t *testing.T) {
	provider := &riskReviewTruncatingProvider{}
	worker := &riskReviewWorker{}
	_, _, _, callErr, protocolErr := worker.callModel(
		context.Background(), provider, riskReviewConfig{}, "zh-CN", 1, []db.RiskReviewFacts{ruleTestFacts()},
	)
	if callErr != nil {
		t.Fatalf("callErr=%v", callErr)
	}
	if !riskProtocolErrorTruncated(protocolErr) {
		t.Fatalf("protocolErr=%T %v, want truncated protocol error", protocolErr, protocolErr)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("requests=%d, want 1: truncation must split instead of retrying the same batch", len(provider.requests))
	}
	if provider.requests[0].MaxTokens != riskReviewMaxOutputTokens {
		t.Fatalf("MaxTokens=%d, want %d", provider.requests[0].MaxTokens, riskReviewMaxOutputTokens)
	}
}

func TestRiskVerificationGateState(t *testing.T) {
	enabled := riskReviewConfig{verifyEnabled: true, verifyAuto: true, verifyMaxRunning: 1}
	cases := []struct {
		name       string
		cfg        riskReviewConfig
		gate       db.RiskVerificationGate
		active     int
		wantState  string
		wantReason string
	}{
		{"disabled", riskReviewConfig{}, db.RiskVerificationGate{Candidates: 1}, 0, "disabled", "risk_verification_disabled"},
		{"auto disabled", riskReviewConfig{verifyEnabled: true}, db.RiskVerificationGate{Candidates: 1}, 0, "auto_disabled", "auto_verification_disabled"},
		{"idle", enabled, db.RiskVerificationGate{}, 0, "idle", "no_candidates"},
		{"authorization missing", enabled, db.RiskVerificationGate{Candidates: 3, Blocked: map[string]int{"company_authorization_missing": 3}}, 0, "blocked", "company_authorization_missing"},
		{"approved scope missing", enabled, db.RiskVerificationGate{Candidates: 2, Blocked: map[string]int{"approved_scope_missing": 2}}, 0, "blocked", "approved_scope_missing"},
		{"rate limited", enabled, db.RiskVerificationGate{Candidates: 2, ScopeReady: 2}, 1, "rate_limited", "concurrency_limit"},
		{"ready", enabled, db.RiskVerificationGate{Candidates: 2, ScopeReady: 2}, 0, "ready", ""},
	}
	for _, tc := range cases {
		state, reason := riskVerificationGateState(tc.cfg, tc.gate, tc.active)
		if state != tc.wantState || reason != tc.wantReason {
			t.Fatalf("%s: got %s/%s want %s/%s", tc.name, state, reason, tc.wantState, tc.wantReason)
		}
	}
}

func TestNormalizeRiskVerifyChecks(t *testing.T) {
	checks, err := normalizeRiskVerifyChecks(nil)
	if err != nil || len(checks) != 2 || checks[0] != "http_fingerprint" || checks[1] != "version_probe" {
		t.Fatalf("default checks=%v err=%v", checks, err)
	}
	checks, err = normalizeRiskVerifyChecks([]string{"tls_cert", "http_fingerprint", "http_fingerprint"})
	if err != nil || len(checks) != 2 || checks[0] != "http_fingerprint" || checks[1] != "tls_cert" {
		t.Fatalf("dedup/order checks=%v err=%v", checks, err)
	}
	if _, err := normalizeRiskVerifyChecks([]string{"bash"}); err == nil {
		t.Fatal("non-allowlisted check must be rejected")
	}
	if _, err := normalizeRiskVerifyChecks([]string{"tls_cert"}); err == nil {
		t.Fatal("tls_cert alone must be rejected")
	}
}

func TestRiskVerifyTargetURLIsAssetDerived(t *testing.T) {
	got, err := riskVerifyTargetURL(&db.RiskVerificationTarget{URL: "https://example.test:8443/app", IP: "198.51.100.7", Port: 8443})
	if err != nil || got != "https://example.test:8443/app" {
		t.Fatalf("url target=%q err=%v", got, err)
	}
	got, err = riskVerifyTargetURL(&db.RiskVerificationTarget{IP: "198.51.100.7", Port: 8443})
	if err != nil || got != "https://198.51.100.7:8443" {
		t.Fatalf("ip target=%q err=%v", got, err)
	}
	got, err = riskVerifyTargetURL(&db.RiskVerificationTarget{IP: "198.51.100.7", Port: 80})
	if err != nil || got != "http://198.51.100.7:80" {
		t.Fatalf("http target=%q err=%v", got, err)
	}
	if _, err := riskVerifyTargetURL(&db.RiskVerificationTarget{}); err == nil {
		t.Fatal("empty target must fail")
	}
}

func TestRiskVerifyDialControlTable(t *testing.T) {
	blocked := []string{
		"127.0.0.1:80",
		"[::1]:443",
		"169.254.169.254:80",
		"[fe80::1]:443",
		"0.0.0.0:80",
		"[::]:80",
		"224.0.0.1:80",
		"[ff02::1]:80",
		"not-an-ip:80",
	}
	for _, address := range blocked {
		if err := riskVerifyDialControl("tcp", address, nil); err == nil {
			t.Errorf("expected %q to be blocked", address)
		}
	}
	allowed := []string{
		"10.0.0.5:80",
		"172.16.0.5:443",
		"192.168.1.10:8080",
		"100.64.0.1:80",
		"[fd00::1]:443",
		"198.51.100.7:443",
		"[2001:db8::1]:443",
	}
	for _, address := range allowed {
		if err := riskVerifyDialControl("tcp", address, nil); err != nil {
			t.Errorf("expected %q to be allowed, got %v", address, err)
		}
	}
}
