package postex

import "testing"

func TestClassifyExactAllowlistAndFailClosed(t *testing.T) {
	tests := []struct {
		command  string
		wantTier string
		approval bool
	}{
		{"whoami", "L1", false},
		{"  whoami  ", "L1", false},
		{"ls -la", "L2", false},
		{"ps aux", "L2", false},
		{"whoami; id", "L4", true},
		{"whoami && id", "L4", true},
		{"whoami | id", "L4", true},
		{"`id`", "L4", true},
		{"$(id)", "L4", true},
		{"whoami\nid", "L4", true},
		{"cat /etc/passwd", "L4", true},
		{"whoami extra", "L4", true},
		{"", "L4", true},
	}
	for _, tc := range tests {
		got := Classify(tc.command)
		if got.Tier != tc.wantTier {
			t.Errorf("Classify(%q).Tier = %q, want %q (%s)", tc.command, got.Tier, tc.wantTier, got.Reason)
		}
		if got.RequiresApproval() != tc.approval {
			t.Errorf("Classify(%q).RequiresApproval() = %v, want %v", tc.command, got.RequiresApproval(), tc.approval)
		}
		if got.Reason == "" {
			t.Errorf("Classify(%q) returned an empty reason", tc.command)
		}
	}
}
