package server

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

func writeRiskTemplateFile(t *testing.T, root, relative, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRiskPOCTemplateIndexParsesCVEIDs(t *testing.T) {
	root := t.TempDir()
	oldRoot := riskPOCTemplateRoot
	riskPOCTemplateRoot = root
	resetRiskPOCTemplateIndexForTest()
	t.Cleanup(func() {
		riskPOCTemplateRoot = oldRoot
		resetRiskPOCTemplateIndexForTest()
	})
	writeRiskTemplateFile(t, root, "http/cves/2021/CVE-2021-41773.yaml",
		"id: CVE-2021-41773\n\ninfo:\n  name: apache path traversal\n")
	writeRiskTemplateFile(t, root, "http/cves/2022/CVE-2022-22965.yaml",
		"id: 'cve-2022-22965' # spring4shell\n")
	writeRiskTemplateFile(t, root, "http/technologies/nginx.yaml", "id: nginx-detect\n")
	writeRiskTemplateFile(t, root, "http/technologies/readme.txt", "id: CVE-2099-0001\n")

	ids, indexed, reason := riskPOCTemplateIndex()
	if reason != "" {
		t.Fatalf("unexpected reason %q", reason)
	}
	if indexed != 3 {
		t.Fatalf("indexed files=%d, want 3", indexed)
	}
	if !ids["CVE-2021-41773"] || !ids["CVE-2022-22965"] {
		t.Fatalf("CVE ids missing: %v", ids)
	}
	if len(ids) != 2 || ids["NGINX-DETECT"] || ids["CVE-2099-0001"] {
		t.Fatalf("unexpected ids: %v", ids)
	}
	if count := riskPOCTemplateIndexedCount(); count != 3 {
		t.Fatalf("indexed count=%d", count)
	}
}

func TestRiskPOCTemplateIndexReportsMissingRoot(t *testing.T) {
	oldRoot := riskPOCTemplateRoot
	riskPOCTemplateRoot = filepath.Join(t.TempDir(), "missing-templates")
	resetRiskPOCTemplateIndexForTest()
	t.Cleanup(func() {
		riskPOCTemplateRoot = oldRoot
		resetRiskPOCTemplateIndexForTest()
	})
	ids, indexed, reason := riskPOCTemplateIndex()
	if reason != "template_index_unavailable" || indexed != 0 || len(ids) != 0 {
		t.Fatalf("ids=%v indexed=%d reason=%q", ids, indexed, reason)
	}
}

func TestRiskPOCScopeForFacts(t *testing.T) {
	scope, err := riskPOCScopeForFacts(db.RiskReviewFacts{
		AssetURL: "https://app.example.test/path?q=1", AssetIP: "203.0.113.10", AssetPort: 443,
	})
	if err != nil || !reflect.DeepEqual(scope.URLs, []string{"https://app.example.test/path?q=1"}) || len(scope.IPs) != 0 {
		t.Fatalf("asset url scope=%+v err=%v", scope, err)
	}
	scope, err = riskPOCScopeForFacts(db.RiskReviewFacts{AssetIP: "203.0.113.10", AssetPort: 8443})
	if err != nil || !reflect.DeepEqual(scope.URLs, []string{"https://203.0.113.10:8443"}) {
		t.Fatalf("ip 8443 scope=%+v err=%v", scope, err)
	}
	scope, err = riskPOCScopeForFacts(db.RiskReviewFacts{AssetIP: "203.0.113.10"})
	if err != nil || !reflect.DeepEqual(scope.URLs, []string{"http://203.0.113.10:80"}) {
		t.Fatalf("ip default port scope=%+v err=%v", scope, err)
	}
	if _, err := riskPOCScopeForFacts(db.RiskReviewFacts{}); err == nil {
		t.Fatal("facts without host must not produce a scope")
	}
}

func TestRiskPOCProfileIDPrefersEnabledLatestVersion(t *testing.T) {
	profiles := []scan.Profile{
		{ID: 1, Name: riskPOCReservedProfile, Enabled: true, Version: 1},
		{ID: 2, Name: riskPOCReservedProfile, Enabled: true, Version: 3},
		{ID: 3, Name: riskPOCReservedProfile, Enabled: false, Version: 9},
		{ID: 4, Name: "web-baseline", Enabled: true, Version: 10},
	}
	id, ok := riskPOCProfileID(profiles)
	if !ok || id != 2 {
		t.Fatalf("profile id=%d ok=%v, want 2/true", id, ok)
	}
	if _, ok := riskPOCProfileID([]scan.Profile{{ID: 5, Name: riskPOCReservedProfile, Enabled: false}}); ok {
		t.Fatal("disabled profile must not be selected")
	}
}

func TestRiskBatchIdempotencyKey(t *testing.T) {
	if got := riskBatchIdempotencyKey("  ", 7); got != "" {
		t.Fatalf("empty key=%q", got)
	}
	if got := riskBatchIdempotencyKey(" run-1 ", 7); got != "batch:run-1:7" {
		t.Fatalf("derived key=%q", got)
	}
}

func TestRiskTemplateUnavailableErrorMarkers(t *testing.T) {
	for _, message := range []string{
		"no templates provided",
		"No matching templates found",
		"template not found: CVE-2099-0001",
		"could not find template",
		"no templates were loaded",
	} {
		if !riskTemplateUnavailableError(message) {
			t.Fatalf("expected template-unavailable marker for %q", message)
		}
	}
	for _, message := range []string{"connection refused", "context deadline exceeded", ""} {
		if riskTemplateUnavailableError(message) {
			t.Fatalf("unexpected template-unavailable marker for %q", message)
		}
	}
}

func TestRiskPOCDispatchFailureCodeMapping(t *testing.T) {
	if got := riskPOCDispatchFailureCode("job_start_failed", "local scan node is not registered/disabled"); got != "scan_node_unavailable" {
		t.Fatalf("local node mapping=%q", got)
	}
	if got := riskPOCDispatchFailureCode("job_start_failed", "boom"); got != "job_start_failed" {
		t.Fatalf("generic mapping=%q", got)
	}
	if got := riskPOCDispatchFailureCode("company_authorization_missing", ""); got != "company_authorization_missing" {
		t.Fatalf("authorization mapping=%q", got)
	}
}

func TestRiskPOCJobNameReflectsBatchedTemplates(t *testing.T) {
	if got := riskPOCJobName([]string{"CVE-2021-41773"}, "app.example.test"); got != "风险 POC · CVE-2021-41773 · app.example.test" {
		t.Fatalf("single template name=%q", got)
	}
	if got := riskPOCJobName([]string{"CVE-2021-41773", "CVE-2022-22965"}, "app.example.test"); got != "风险 POC · 2 个 CVE · app.example.test" {
		t.Fatalf("batched template name=%q", got)
	}
}

func TestRiskVerificationPlanKeepsAllowlistAndDefaults(t *testing.T) {
	checks := riskAutoVerificationChecks(`{"goal":"x","checks":["http_fingerprint","evil","version_probe"]}`)
	if strings.Join(checks, ",") != "http_fingerprint,version_probe" {
		t.Fatalf("allowlisted checks=%v", checks)
	}
	plan := RiskVerificationPlanView{
		Source: "default", Mode: "detect_only", ReadOnlyChecks: checks,
	}
	if plan.Mode != "detect_only" || len(plan.ReadOnlyChecks) != 2 {
		t.Fatalf("plan=%+v", plan)
	}
}
