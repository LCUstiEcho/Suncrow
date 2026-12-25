package server

import (
	"reflect"
	"testing"
)

func TestPriorityBackendFailureResultMapping(t *testing.T) {
	cases := map[string]string{
		"rate_limited":               "rate_limited",
		"upstream_throttled":         "rate_limited",
		"authorization_check_failed": "blocked",
		"policy_denied":              "blocked",
		"target_binding_changed":     "failed",
		"job_cancelled":              "blocked",
		"template_unavailable":       "failed",
		"observation_write_failed":   "failed",
		"task_timeout":               "failed",
		"":                           "failed",
	}
	for code, want := range cases {
		if got := priorityBackendFailureResult(code); got != want {
			t.Errorf("priorityBackendFailureResult(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestPriorityVerifyCheckCategories(t *testing.T) {
	got := priorityVerifyCheckCategories([]string{
		riskVerifyCheckHTTPFingerprint, riskVerifyCheckVersionProbe,
		riskVerifyCheckNucleiTech, riskVerifyCheckTLSCert, "unknown_legacy_check",
	})
	want := []string{
		"finding_evidence", "http_profile", "status", "headers",
		"service_fingerprint", "version", "product",
		"technology", "vulnerability_template", "tls",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("categories = %v, want %v", got, want)
	}
	if got := priorityVerifyCheckCategories(nil); !reflect.DeepEqual(got, []string{"finding_evidence"}) {
		t.Fatalf("empty checks categories = %v", got)
	}
}

func TestPriorityBackendServiceKey(t *testing.T) {
	if got := priorityBackendServiceKey("Example.COM", 8443, ""); got != "example.com:8443/tcp" {
		t.Fatalf("service key = %q", got)
	}
	if got := priorityBackendServiceKey("2001:db8::1", 443, "tcp"); got != "[2001:db8::1]:443/tcp" {
		t.Fatalf("ipv6 service key = %q", got)
	}
	if got := priorityBackendServiceKey("", 443, "tcp"); got != "" {
		t.Fatalf("empty host key = %q", got)
	}
	if got := priorityBackendServiceKey("example.com", 0, "tcp"); got != "" {
		t.Fatalf("zero port key = %q", got)
	}
}
