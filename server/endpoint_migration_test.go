package server

import "testing"

func TestAgentWelcomeAdvertisesConfiguredEndpoint(t *testing.T) {
	s := &Server{agentPublicURL: "https://panel.example.com:8443/"}
	got := s.agentWelcome("session-1")
	if got.Endpoint != "https://panel.example.com:8443" {
		t.Fatalf("welcome endpoint = %q", got.Endpoint)
	}
	if got.Type != "welcome" || got.SessionID != "session-1" {
		t.Fatalf("welcome fields changed: %+v", got)
	}
}

func TestAgentWelcomeOmitsUnsetOrInvalidEndpoint(t *testing.T) {
	for _, raw := range []string{"", "http://panel.example.com:8443", "https://panel.example.com/agent"} {
		s := &Server{agentPublicURL: raw}
		if got := s.agentWelcome("session-1").Endpoint; got != "" {
			t.Errorf("agentPublicURL=%q advertised %q", raw, got)
		}
	}
}

func TestScanControlPlaneAdvert(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "0")
	cases := []struct {
		configured string
		want       string
	}{
		{"https://suncrow.example.com/", "https://suncrow.example.com"},
		{"http://10.1.2.3:8787", "http://10.1.2.3:8787"},
		{"http://suncrow.local:8787", "http://suncrow.local:8787"},
		{"http://suncrow:8787", "http://suncrow:8787"},
		{"http://8.8.8.8:8787", ""},
		{"http://suncrow.example.com", ""},
		{"https://suncrow.example.com/?x=1", ""},
		{"https://user:pass@suncrow.example.com", ""},
		{"", ""},
	}
	for _, tc := range cases {
		s := &Server{scanPublicURL: tc.configured}
		if got := s.scanControlPlaneAdvert(); got != tc.want {
			t.Errorf("scanControlPlaneAdvert(%q) = %q, want %q", tc.configured, got, tc.want)
		}
	}
}

func TestScanControlPlaneAdvertInsecureOverride(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "1")
	s := &Server{scanPublicURL: "http://8.8.8.8:8787"}
	if got := s.scanControlPlaneAdvert(); got != "http://8.8.8.8:8787" {
		t.Fatalf("override advert = %q", got)
	}
}
