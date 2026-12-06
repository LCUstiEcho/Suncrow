package server

import (
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestQuotaAlertsForThresholdsAndUnlimitedWindows(t *testing.T) {
	p := &db.LLMProfile{ID: 42, Name: "OpenCode Go"}
	quota := llmQuotaCheck{
		Status: llmCheckOK,
		Windows: []llmQuotaWindow{
			{Name: "5 hours", Used: 79},
			{Name: "Week", Used: 85, Span: "week"},
			{Name: "Month", Used: 95},
			{Name: "Unlimited", Used: 100, Unlimited: true},
		},
	}
	alerts := quotaAlertsFor(p, quota)
	if len(alerts) != 2 {
		t.Fatalf("alerts = %+v, want one 80%% and one 90%% alert", alerts)
	}
	if alerts[0].threshold != 80 || alerts[0].window != "Week" || alerts[0].used != 85 {
		t.Fatalf("first alert = %+v, want Week at 80%% threshold", alerts[0])
	}
	if alerts[1].threshold != 90 || alerts[1].window != "Month" || alerts[1].used != 95 {
		t.Fatalf("second alert = %+v, want Month at 90%% threshold", alerts[1])
	}
	for _, alert := range alerts {
		if !strings.HasPrefix(alert.dedupeKey, "llm-quota:42:") {
			t.Fatalf("dedupe key %q does not include the profile id", alert.dedupeKey)
		}
	}
}

func TestQuotaAlertsForBalanceAndUnsupported(t *testing.T) {
	p := &db.LLMProfile{ID: 7, Name: "Balance only"}
	alerts := quotaAlertsFor(p, llmQuotaCheck{
		Status:  llmCheckOK,
		Balance: &llmBalanceCheck{Amount: 0, Currency: "CNY", Display: "¥0.00"},
	})
	if len(alerts) != 1 || alerts[0].balance != "¥0.00" || !strings.HasPrefix(alerts[0].dedupeKey, "llm-balance:7:") {
		t.Fatalf("balance alerts = %+v, want one exhausted balance alert", alerts)
	}
	if got := quotaAlertsFor(p, llmQuotaCheck{Status: llmCheckUnsupported, Balance: &llmBalanceCheck{Amount: 0}}); got != nil {
		t.Fatalf("unsupported quota produced alerts: %+v", got)
	}
	if got := quotaAlertsFor(p, llmQuotaCheck{
		Status:  llmCheckOK,
		Balance: &llmBalanceCheck{Amount: 0, Display: "¥0.00"},
		Windows: []llmQuotaWindow{{Name: "Month", Used: 20}},
	}); got != nil {
		t.Fatalf("zero cash balance with an available window produced alerts: %+v", got)
	}
}
