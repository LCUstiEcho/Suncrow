package db

import "testing"

func TestNormalizeAssetDomainRejectsAgentJunk(t *testing.T) {
	valid := map[string]string{
		" API.Example.COM. ": "api.example.com",
		"intranet":           "intranet",
		"10.0.0.7":           "10.0.0.7",
		"例子.测试":              "例子.测试",
	}
	for input, want := range valid {
		got, err := NormalizeAssetDomain(input)
		if err != nil || got != want {
			t.Fatalf("NormalizeAssetDomain(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{
		"",
		"N/A",
		"unknown",
		"https://example.com",
		"api example.com",
		"api.example.com/path",
		".example.com",
		"example..com",
		"-example.com",
		"<script>alert(1)</script>",
	} {
		if got, err := NormalizeAssetDomain(input); err == nil {
			t.Fatalf("NormalizeAssetDomain(%q) = %q, want an error", input, got)
		}
	}
}

func TestNormalizeAssetURLRejectsNonWebAndPlaceholderValues(t *testing.T) {
	for input, want := range map[string]string{
		" https://API.Example.com:8443/a/ ": "https://api.example.com:8443/a/",
		"http://10.0.0.7:8080":              "http://10.0.0.7:8080",
	} {
		got, err := NormalizeAssetURL(input)
		if err != nil || got != want {
			t.Fatalf("NormalizeAssetURL(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{
		"",
		"unknown",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"https://",
		"https://example.com/a b",
		"https://example.com:99999/",
	} {
		if got, err := NormalizeAssetURL(input); err == nil {
			t.Fatalf("NormalizeAssetURL(%q) = %q, want an error", input, got)
		}
	}
}

func TestSanitizeAssetTextAndLists(t *testing.T) {
	if got := SanitizeAssetText("  N/A  ", 80); got != "" {
		t.Fatalf("placeholder title = %q, want empty", got)
	}
	if got := SanitizeAssetText("Admin\u0000  console\n\nlogin", 80); got != "Admin console login" {
		t.Fatalf("sanitized title = %q", got)
	}
	if got := SanitizeAssetText("abcdef", 4); got != "abc…" {
		t.Fatalf("truncated title = %q", got)
	}
	got := SanitizeAssetStringList([]string{" Nginx ", "nginx", "N/A", "", "Vue"}, 8, 32)
	if len(got) != 2 || got[0] != "Nginx" || got[1] != "Vue" {
		t.Fatalf("SanitizeAssetStringList = %#v", got)
	}
}

func TestNormalizeHTTPMethod(t *testing.T) {
	if got, err := NormalizeHTTPMethod(" post "); err != nil || got != "POST" {
		t.Fatalf("NormalizeHTTPMethod = %q, %v", got, err)
	}
	if got, err := NormalizeHTTPMethod("m-search"); err != nil || got != "M-SEARCH" {
		t.Fatalf("custom method = %q, %v", got, err)
	}
	for _, input := range []string{"", "N/A", "GET /x", "unknown"} {
		if _, err := NormalizeHTTPMethod(input); err == nil {
			t.Fatalf("NormalizeHTTPMethod(%q) succeeded, want error", input)
		}
	}
}
