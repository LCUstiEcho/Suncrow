package db

import "testing"

func TestIsFakeResolverIP(t *testing.T) {
	cases := map[string]bool{
		"198.18.0.1":    true,
		"198.19.255.1":  true,
		"198.17.255.1":  false,
		"198.20.0.1":    false,
		"150.171.110.1": false,
		"2001:db8::1":   false,
		"":              false,
		"not-an-ip":     false,
	}
	for value, want := range cases {
		if got := IsFakeResolverIP(value); got != want {
			t.Fatalf("IsFakeResolverIP(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestStoredRecordValuesDropsPlaceholder(t *testing.T) {
	got := storedRecordValues([]string{
		"198.18.0.7",
		"150.171.110.10,198.19.0.9",
		"edge.example.net",
	})
	if len(got) != 2 || got[0] != "150.171.110.10" || got[1] != "edge.example.net" {
		t.Fatalf("storedRecordValues = %#v", got)
	}
}
