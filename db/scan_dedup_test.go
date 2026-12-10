package db

import "testing"

func TestScanCandidateFingerprintIgnoresQueryValues(t *testing.T) {
	first := `{"matched-at":"https://app.example.com/admin?id=1","template-id":"sqli"}`
	second := `{"matched-at":"https://app.example.com/admin?id=2","template-id":"sqli"}`
	a := scanCandidateFingerprint(7, "nuclei", "high", "SQL injection", "https://app.example.com", "vulnerability", "sqli", []byte(first))
	b := scanCandidateFingerprint(7, "nuclei", "high", "SQL injection", "https://app.example.com", "vulnerability", "sqli", []byte(second))
	if a != b {
		t.Fatalf("query-string variants must share a fingerprint: %s != %s", a, b)
	}
}

func TestScanCandidateFingerprintSeparatesIdentity(t *testing.T) {
	data := []byte(`{"matched-at":"https://app.example.com/admin","template-id":"sqli"}`)
	base := scanCandidateFingerprint(7, "nuclei", "high", "SQL injection", "https://app.example.com", "vulnerability", "sqli", data)
	cases := map[string]string{
		"company":  scanCandidateFingerprint(8, "nuclei", "high", "SQL injection", "https://app.example.com", "vulnerability", "sqli", data),
		"asset":    scanCandidateFingerprint(7, "nuclei", "high", "SQL injection", "https://other.example.com", "vulnerability", "sqli", data),
		"engine":   scanCandidateFingerprint(7, "ffuf", "high", "SQL injection", "https://app.example.com", "vulnerability", "sqli", data),
		"category": scanCandidateFingerprint(7, "nuclei", "high", "SQL injection", "https://app.example.com", "takeover", "sqli", data),
		"template": scanCandidateFingerprint(7, "nuclei", "high", "SQL injection", "https://app.example.com", "vulnerability", "xss", []byte(`{"matched-at":"https://app.example.com/admin","template-id":"xss"}`)),
	}
	for name, got := range cases {
		if got == base {
			t.Errorf("%s change must alter the fingerprint", name)
		}
	}
}
