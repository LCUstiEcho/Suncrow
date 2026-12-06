package server

import "testing"

func TestNormalizeScanArtifactContentType(t *testing.T) {
	for _, tc := range []struct {
		raw, filename, want string
	}{
		{"image/png", "shot.bin", "image/png"},
		{"application/octet-stream", "shot.png", "image/png"},
		{"", "shot.png", "image/png"},
		{"text/plain; charset=utf-8", "notes.txt", "text/plain"},
		{"", "artifact.bin", "application/octet-stream"},
	} {
		if got := normalizeScanArtifactContentType(tc.raw, tc.filename); got != tc.want {
			t.Errorf("normalizeScanArtifactContentType(%q, %q) = %q, want %q",
				tc.raw, tc.filename, got, tc.want)
		}
	}
}
