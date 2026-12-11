package server

import "testing"

func TestEnrollmentBinaryNames(t *testing.T) {
	tests := []struct {
		channel string
		linux   string
		windows string
	}{
		{"modern", "./suncrow-runner", `.\suncrow-runner.exe`},
		{"legacy", "./suncrow-runner-legacy", `.\suncrow-runner-legacy.exe`},
		{"", "./suncrow-runner", `.\suncrow-runner.exe`},
	}
	for _, tt := range tests {
		linux, windows := enrollmentBinaryNames(tt.channel)
		if linux != tt.linux || windows != tt.windows {
			t.Fatalf("channel %q = (%q, %q), want (%q, %q)",
				tt.channel, linux, windows, tt.linux, tt.windows)
		}
	}
}
