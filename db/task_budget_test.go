package db

import "testing"

func TestEffectiveTaskBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  TaskBudgetConfig
		want [2]int64
	}{
		{
			name: "inherits both defaults",
			cfg:  TaskBudgetConfig{DefaultTokens: 500_000, DefaultTurns: 40},
			want: [2]int64{500_000, 40},
		},
		{
			name: "positive override wins",
			cfg:  TaskBudgetConfig{OverrideTokens: 2_000_000, OverrideTurns: 80, DefaultTokens: 500_000, DefaultTurns: 40},
			want: [2]int64{2_000_000, 80},
		},
		{
			name: "minus one is explicitly unlimited",
			cfg:  TaskBudgetConfig{OverrideTokens: -1, OverrideTurns: -1, DefaultTokens: 500_000, DefaultTurns: 40},
			want: [2]int64{0, 0},
		},
		{
			name: "zero defaults are unlimited",
			cfg:  TaskBudgetConfig{},
			want: [2]int64{0, 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens, turns := tc.cfg.EffectiveTaskBudget()
			if got := [2]int64{tokens, turns}; got != tc.want {
				t.Fatalf("EffectiveTaskBudget() = %v, want %v", got, tc.want)
			}
		})
	}
}
