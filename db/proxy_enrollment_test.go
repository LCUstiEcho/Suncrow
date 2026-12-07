package db

import "testing"

func TestEqualProxyLabels(t *testing.T) {
	cases := []struct {
		name string
		a    map[string]string
		b    map[string]string
		want bool
	}{
		{name: "equal", a: map[string]string{"network": "office"}, b: map[string]string{"network": "office"}, want: true},
		{name: "different value", a: map[string]string{"network": "office"}, b: map[string]string{"network": "factory"}, want: false},
		{name: "missing key", a: map[string]string{"network": "office"}, b: map[string]string{}, want: false},
		{name: "extra key", a: map[string]string{}, b: map[string]string{"network": "office"}, want: false},
		{name: "both empty", a: map[string]string{}, b: map[string]string{}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := equalProxyLabels(tc.a, tc.b); got != tc.want {
				t.Fatalf("equalProxyLabels(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}
