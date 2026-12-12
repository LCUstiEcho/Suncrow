package link

import "testing"

func TestNormalizeEndpoint(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"https://panel.example.com", "https://panel.example.com", true},
		{"https://panel.example.com/", "https://panel.example.com", true},
		{"https://10.0.0.5:8443", "https://10.0.0.5:8443", true},
		{"http://10.0.0.5:8443", "", false},
		{"https://user:pass@panel.example.com", "", false},
		{"https://panel.example.com/agent", "", false},
		{"https://panel.example.com?x=1", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := NormalizeEndpoint(tc.raw)
		if tc.ok && err != nil {
			t.Errorf("NormalizeEndpoint(%q) = %v, want nil", tc.raw, err)
			continue
		}
		if !tc.ok {
			if err == nil {
				t.Errorf("NormalizeEndpoint(%q) = %q, want an error", tc.raw, got)
			}
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeEndpoint(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
