package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/scan"
)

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

func TestApplyScanNodeEndpointHealth(t *testing.T) {
	s := &Server{scanPublicURL: "https://panel.example.com/"}
	remote := &scan.Node{Kind: scan.NodeKindRemote, ControlPlaneURL: "http://10.0.0.5:8787"}
	health := scan.NodeHealth{}
	s.applyScanNodeEndpointHealth(remote, &health)
	if health.ExpectedControlPlaneURL != "https://panel.example.com" {
		t.Fatalf("expected endpoint = %q", health.ExpectedControlPlaneURL)
	}
	if !health.ControlPlaneDrift {
		t.Fatal("remote node should be reported as drifting")
	}

	remote.ControlPlaneURL = "https://panel.example.com/"
	health = scan.NodeHealth{}
	s.applyScanNodeEndpointHealth(remote, &health)
	if health.ControlPlaneDrift {
		t.Fatal("matching endpoints should not drift")
	}

	remote.ControlPlaneURL = ""
	health = scan.NodeHealth{}
	s.applyScanNodeEndpointHealth(remote, &health)
	if health.ControlPlaneDrift {
		t.Fatal("a node that has not reported an endpoint should not drift")
	}

	local := &scan.Node{Kind: scan.NodeKindLocal, ControlPlaneURL: "http://127.0.0.1:8787"}
	health = scan.NodeHealth{}
	s.applyScanNodeEndpointHealth(local, &health)
	if health.ExpectedControlPlaneURL != "" || health.ControlPlaneDrift {
		t.Fatalf("local node got migration health: %+v", health)
	}
}
