package server

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestRiskVerifyCheckAllowlistIncludesNuclei(t *testing.T) {
	checks, err := normalizeRiskVerifyChecks(nil)
	if err != nil || !reflect.DeepEqual(checks, []string{riskVerifyCheckHTTPFingerprint, riskVerifyCheckVersionProbe}) {
		t.Fatalf("default checks=%v err=%v", checks, err)
	}
	checks, err = normalizeRiskVerifyChecks([]string{riskVerifyCheckTLSCert, riskVerifyCheckNucleiTech})
	if err != nil || !reflect.DeepEqual(checks, []string{riskVerifyCheckNucleiTech, riskVerifyCheckTLSCert}) {
		t.Fatalf("nuclei+tls checks=%v err=%v", checks, err)
	}
	if _, err := normalizeRiskVerifyChecks([]string{riskVerifyCheckTLSCert}); err == nil {
		t.Fatal("tls_cert alone must be rejected")
	}
	if _, err := normalizeRiskVerifyChecks([]string{"http_fingerprint", "user_template"}); err == nil {
		t.Fatal("unknown check must be rejected")
	}
}

func TestRiskAutoVerificationChecksFiltersAndNormalisesPlan(t *testing.T) {
	got := riskAutoVerificationChecks(`{"goal":"x","checks":["tls_cert","nuclei_tech","evil_template"]}`)
	want := []string{riskVerifyCheckNucleiTech, riskVerifyCheckTLSCert}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan checks=%v want=%v", got, want)
	}
	got = riskAutoVerificationChecks(`{"goal":"x","checks":["tls_cert"]}`)
	want = []string{riskVerifyCheckHTTPFingerprint, riskVerifyCheckTLSCert}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tls-only plan checks=%v want=%v", got, want)
	}
	got = riskAutoVerificationChecks("")
	want = []string{riskVerifyCheckHTTPFingerprint, riskVerifyCheckVersionProbe}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty plan checks=%v want=%v", got, want)
	}
}

func TestRiskVerifyNucleiTemplateAllowlist(t *testing.T) {
	root := t.TempDir()
	oldRoot := riskVerifyNucleiTemplateRoot
	riskVerifyNucleiTemplateRoot = root
	t.Cleanup(func() { riskVerifyNucleiTemplateRoot = oldRoot })
	for _, relative := range []string{
		"http/technologies/nginx/nginx-version.yaml",
		"http/technologies/apache/apache-detect.yaml",
		"http/technologies/microsoft/microsoft-iis-version.yaml",
		"http/technologies/php-detect.yaml",
	} {
		full := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("id: test\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	target := &db.RiskVerificationTarget{ServiceProduct: "nginx", WebServer: "nginx"}
	files := riskVerifyNucleiTemplateFiles(target)
	if len(files) == 0 || filepath.Base(files[0]) != "nginx-version.yaml" {
		t.Fatalf("nginx template selection=%v", files)
	}
	unknown := &db.RiskVerificationTarget{ServiceProduct: "custom-app"}
	fallback := riskVerifyNucleiTemplateFiles(unknown)
	if len(fallback) != 4 {
		t.Fatalf("fallback templates=%v", fallback)
	}
	if _, ok := riskVerifyNucleiTemplateFile("../outside.yaml"); ok {
		t.Fatal("path traversal must never resolve")
	}
}

func TestRiskRuleAutoCloseEligibility(t *testing.T) {
	if !riskRuleAutoCloseEligible(&riskRuleSuggestion{RuleID: "linked_finding_open", Verdict: "already_covered"}) {
		t.Fatal("linked_finding_open should be auto-close eligible")
	}
	if !riskRuleAutoCloseEligible(&riskRuleSuggestion{RuleID: "linked_finding_resolved", Verdict: "already_covered"}) {
		t.Fatal("linked_finding_resolved should be auto-close eligible")
	}
	for _, rule := range []*riskRuleSuggestion{
		nil,
		{RuleID: "exact_version_cpe", Verdict: "likely_affected"},
		{RuleID: "weak_product_match", Verdict: "needs_verification"},
		{RuleID: "linked_finding_open", Verdict: "needs_verification"},
	} {
		if riskRuleAutoCloseEligible(rule) {
			t.Fatalf("rule %+v must not be auto-closed", rule)
		}
	}
}
