package db

import "testing"

func TestNormalizeDeclaredDomainScope(t *testing.T) {
	cases := []struct {
		name    string
		kind    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "bare label", kind: "root_domain", input: "111", wantErr: true},
		{name: "bare label subdomain", kind: "subdomain", input: "111", wantErr: true},
		{name: "invalid characters", kind: "root_domain", input: "bad_value", wantErr: true},
		{name: "ip is not a domain", kind: "root_domain", input: "198.51.100.10", wantErr: true},
		{name: "bare public suffix", kind: "root_domain", input: "co.uk", wantErr: true},
		{name: "root domain", kind: "root_domain", input: "example.com", want: "example.com"},
		{name: "root domain from subdomain", kind: "root_domain", input: "a.example.com", want: "example.com"},
		{name: "root domain from url", kind: "root_domain", input: "https://a.example.com/path", want: "example.com"},
		{name: "root domain wildcard", kind: "root_domain", input: "*.example.com", want: "example.com"},
		{name: "internal root domain", kind: "root_domain", input: "example.test", want: "example.test"},
		{name: "subdomain", kind: "subdomain", input: "api.example.com", want: "api.example.com"},
		{name: "subdomain from url", kind: "subdomain", input: "https://api.example.com/path", want: "api.example.com"},
		{name: "subdomain wildcard rejected", kind: "subdomain", input: "*.example.com", wantErr: true},
		{name: "internal subdomain", kind: "subdomain", input: "api.example.test", want: "api.example.test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeDeclaredDomainScope(tc.kind, tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("normalizeDeclaredDomainScope(%q, %q) = %q, want error", tc.kind, tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeDeclaredDomainScope(%q, %q): %v", tc.kind, tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("normalizeDeclaredDomainScope(%q, %q) = %q, want %q", tc.kind, tc.input, got, tc.want)
			}
		})
	}
}

// TestOperatorScopeRejectsMalformedDomain pins the API/DB boundary: the UI can
// validate early, but a direct API caller must not be able to declare "111" as
// a root domain or subdomain.
func TestOperatorScopeRejectsMalformedDomain(t *testing.T) {
	d, assets, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	task, err := d.CreateTask("operator scope domain validation", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "task", d.DeleteTask(task.ID)) })

	for _, kind := range []string{"root_domain", "subdomain"} {
		if ts, err := assets.AddOperatorScope(task.ID, kind, "111", "test"); err == nil {
			t.Fatalf("AddOperatorScope(%q, 111) = %+v, want error", kind, ts)
		}
	}
	ts, err := assets.AddOperatorScope(task.ID, "root_domain", "a.Sub.Example.com", "test")
	if err != nil {
		t.Fatalf("valid root domain: %v", err)
	}
	if ts.Domain != "example.com" {
		t.Fatalf("root domain normalized to %q, want example.com", ts.Domain)
	}
}

func TestCoverageEnabledWithoutTask(t *testing.T) {
	on, err := (&AssetStore{}).CoverageEnabled(0)
	if err != nil || !on {
		t.Fatalf("enabled=%v err=%v", on, err)
	}
}

func TestCoverageEnabledMissingRowStaysOn(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	on, err := d.Assets().CoverageEnabled(9_000_000_000_001)
	if err != nil || !on {
		t.Fatalf("missing task: enabled=%v err=%v, want enabled with no error", on, err)
	}
}

func TestCoverageEnabledQueryErrorStaysOn(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	on, err := d.Assets().CoverageEnabled(1)
	if err == nil || !on {
		t.Fatalf("failed query: enabled=%v err=%v, want enabled and the error", on, err)
	}
}

// TestStripHostPort covers the ip:port / [ipv6]:port stripping used by the
// ip/cidr scope path so a target like "10.0.188.136:3000" no longer 404s.
func TestStripHostPort(t *testing.T) {
	cases := []struct{ in, want string }{
		{"10.0.188.136:3000", "10.0.188.136"},       // the reported IP case
		{"10.0.188.136", "10.0.188.136"},            // bare IPv4 unchanged
		{"[2001:db8::1]:8080", "2001:db8::1"},       // bracketed IPv6 + port
		{"2001:db8::1", "2001:db8::1"},              // bare IPv6 unchanged (has colons)
		{" 1.2.3.4:80 ", "1.2.3.4"},                 // trims surrounding space
		{"example.com:443", "example.com"},          // domain + port → bare host
		{"api.example.com:8080", "api.example.com"}, // subdomain + port
		{"example.com", "example.com"},              // bare domain unchanged
	}
	for _, c := range cases {
		if got := stripHostPort(c.in); got != c.want {
			t.Errorf("stripHostPort(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
