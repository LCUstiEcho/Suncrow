package server

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestReadDeepSeekBalance(t *testing.T) {
	got, err := readDeepSeekBalance([]byte(`{"balance_infos":[
		{"currency":"USD","total_balance":"1.25"},
		{"currency":"CNY","total_balance":"88.00"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Balance == nil || got.Balance.Display != "¥88.00 · $1.25" || got.Balance.Currency != "CNY" {
		t.Fatalf("balance = %+v", got.Balance)
	}
}

func TestReadOpenCodeGo(t *testing.T) {
	got, err := readOpenCodeGo([]byte(`{"usage":{
		"rolling":{"percent":0,"resetsAt":"2026-12-06T20:00:00.000Z"},
		"weekly":{"percent":62,"resetsAt":"2026-12-09T00:00:00.000Z"},
		"monthly":{"percent":100,"resetsAt":"2027-01-01T00:00:00.000Z"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Windows) != 3 {
		t.Fatalf("windows = %+v", got.Windows)
	}
	if got.Windows[0].Name != "5 hours" || got.Windows[0].ResetsAt != nil {
		t.Errorf("rolling = %+v", got.Windows[0])
	}
	if got.Windows[1].Used != 62 || got.Windows[1].ResetsAt == nil {
		t.Errorf("weekly = %+v", got.Windows[1])
	}
	if got.Windows[2].Name != "Month" || got.Windows[2].Used != 100 {
		t.Errorf("monthly = %+v", got.Windows[2])
	}
}

func TestReadCommandCodePlan(t *testing.T) {
	got, err := readCommandCode([]byte(`{
		"credits":{"planId":"individual-goat-monthly","monthlyCredits":41.2,"purchasedCredits":5,"freeCredits":1},
		"windowLimits":{"fiveHour":{"used":3.1,"cap":10,"resetAt":1790000000000},
		                "weekly":{"used":12,"cap":40,"resetAt":1790400000000}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan != "GOAT" || len(got.Windows) != 3 {
		t.Fatalf("plan=%q windows=%+v", got.Plan, got.Windows)
	}
	if got.Windows[0].Name != "5 hours" || got.Windows[0].Used != 31 {
		t.Errorf("five hour = %+v", got.Windows[0])
	}
	if got.Windows[2].Name != "Credits" || !strings.Contains(got.Windows[2].Display, "credits") {
		t.Errorf("credits = %+v", got.Windows[2])
	}
	if got.Balance == nil || got.Balance.Display != "$6.00 extra" {
		t.Errorf("balance = %+v", got.Balance)
	}
}

func TestReadZhipuPlan(t *testing.T) {
	got, err := readZhipuPlan([]byte(`{"success":true,"data":{"level":"pro","limits":[
		{"type":"TOKENS_LIMIT","unit":3,"number":5,"percentage":12,"nextResetTime":1758800000000},
		{"type":"TOKENS_LIMIT","unit":6,"number":1,"percentage":40,"nextResetTime":1759800000000},
		{"type":"TIME_LIMIT","unit":5,"number":1,"percentage":3,"nextResetTime":1760800000000}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan != "pro" || len(got.Windows) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got.Windows[0].Name != "5 hours" || got.Windows[0].Used != 12 || got.Windows[0].ResetsAt == nil {
		t.Errorf("five hour = %+v", got.Windows[0])
	}
	if got.Windows[1].Name != "7 days" || got.Windows[1].Used != 40 {
		t.Errorf("week = %+v", got.Windows[1])
	}
	if !got.Windows[2].Aside {
		t.Errorf("MCP window should be aside: %+v", got.Windows[2])
	}
}

func TestReadMiniMaxPlan(t *testing.T) {
	h := int64(3600 * 1000)
	start := int64(1790800000000)
	weekStart := int64(1790500000000)
	body := fmt.Sprintf(`{"model_remains":[
		{"model_name":"general","start_time":%d,"end_time":%d,
		 "current_interval_remaining_percent":72,"current_interval_status":1,
		 "weekly_start_time":%d,"weekly_end_time":%d,
		 "current_weekly_remaining_percent":90,"current_weekly_status":1},
		{"model_name":"video","current_interval_remaining_percent":40,"current_interval_status":2}],
		"base_resp":{"status_code":0,"status_msg":"success"}}`,
		start, start+5*h, weekStart, weekStart+168*h)
	got, err := readMiniMaxPlan([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Windows) != 3 {
		t.Fatalf("windows = %+v", got.Windows)
	}
	if got.Windows[0].Name != "5 hours" || got.Windows[0].Used != 28 {
		t.Errorf("five hour = %+v", got.Windows[0])
	}
	if got.Windows[1].Name != "7 days" || got.Windows[1].Used != 10 {
		t.Errorf("week = %+v", got.Windows[1])
	}
	if !got.Windows[2].Aside || got.Windows[2].Used != 100 {
		t.Errorf("video = %+v", got.Windows[2])
	}
}

func TestReadKimiCode(t *testing.T) {
	got, err := readKimiCode([]byte(`{"usages":{
		"limit_5h":{"used_ratio":0.4372,"reset_time":"2026-12-06T20:00:00Z"},
		"limit_7d":{"used_ratio":0.1,"reset_time":"2026-12-09T00:00:00Z"},
		"limit_month_total":{"used_ratio":0.25,"reset_time":"2027-01-01T00:00:00Z"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Windows) != 3 {
		t.Fatalf("windows = %+v", got.Windows)
	}
	if got.Windows[0].Name != "5 hours" || got.Windows[0].Used < 43.7 || got.Windows[0].Used > 43.8 {
		t.Errorf("five hour = %+v", got.Windows[0])
	}
	if got.Windows[2].Name != "Month" || got.Windows[2].Used != 25 {
		t.Errorf("month = %+v", got.Windows[2])
	}
}

func TestReadSyntheticPlan(t *testing.T) {
	got, err := readSyntheticPlan([]byte(`{
		"rollingFiveHourLimit":{"remaining":40,"max":100,"nextTickAt":"2026-12-06T20:00:00Z"},
		"weeklyTokenLimit":{"percentRemaining":75,"nextRegenAt":"2026-12-09T00:00:00Z"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Windows) != 2 || got.Windows[0].Used != 60 || got.Windows[1].Used != 25 {
		t.Fatalf("windows = %+v", got.Windows)
	}
}

func TestReadOllamaQuota(t *testing.T) {
	got, err := readOllamaQuota([]byte(`{
		"included":{"balance_usd":72.5,"allowance_usd":100,
			"period":{"from":"2026-11-01T00:00:00Z","until":"2026-12-01T00:00:00Z"}},
		"purchased":{"balance_usd":25}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Balance == nil || got.Balance.Display != "$25.00" {
		t.Errorf("balance = %+v", got.Balance)
	}
	if len(got.Windows) != 1 || got.Windows[0].Name != "Month" || math.Abs(got.Windows[0].Used-27.5) > 1e-9 {
		t.Errorf("windows = %+v", got.Windows)
	}
}

func TestReadXiaomiTokenPlan(t *testing.T) {
	got, err := readXiaomiTokenPlan([]byte(`{"plan_code":"pro",
		"period":{"start_at":"2026-09-21 23:59:59","end_at":"2027-09-21 23:59:59"},
		"quota":{"total_credits":10000000,"used_credits":1500000}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan != "pro" || len(got.Windows) != 1 || got.Windows[0].Used != 15 {
		t.Fatalf("got %+v", got)
	}
	if got.Windows[0].Display != "1500000 / 10000000 credits" || got.Windows[0].ResetsAt == nil {
		t.Errorf("window = %+v", got.Windows[0])
	}
}

func TestQuotaAdapterForKnownProviders(t *testing.T) {
	for _, tc := range []struct {
		base, url string
		raw       bool
	}{
		{"https://opencode.ai/inference/go/openai/v1", "https://opencode.ai/zen/go/v1/usage", false},
		{"https://api.commandcode.ai/v1", "https://api.commandcode.ai/alpha/billing/credits", false},
		{"https://open.bigmodel.cn/api/coding/paas/v4", "https://open.bigmodel.cn/api/monitor/usage/quota/limit", true},
		{"https://api.moonshot.cn/v1", "https://api.moonshot.cn/v1/users/me/balance", false},
		{"https://token-plan-sgp.xiaomimimo.com/v1", "https://token-plan-sgp.xiaomimimo.com/v1/platform/token_plan", false},
	} {
		p := &db.LLMProfile{Format: "openai", BaseURL: tc.base, Model: "m"}
		adapter, ok := quotaAdapterFor(p)
		if !ok || adapter.URL != tc.url || adapter.RawAuth != tc.raw {
			t.Errorf("%s: adapter=%+v ok=%v", tc.base, adapter, ok)
		}
	}
}

func TestFetchLLMQuotaUsesProfileHeaders(t *testing.T) {
	var gotAuth, gotSession, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotSession = r.Header.Get("x-opencode-session")
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	s := &Server{allowLoopbackModels: true}
	p := &db.LLMProfile{APIKey: "sk-test", UserAgent: "Suncrow/0.1"}
	adapter := &llmQuotaAdapter{URL: srv.URL, Read: func([]byte) (llmQuotaData, error) { return llmQuotaData{}, nil }}
	if _, err := s.fetchLLMQuota(context.Background(), p, adapter); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk-test" || gotUA != "Suncrow/0.1" {
		t.Fatalf("auth=%q session=%q ua=%q", gotAuth, gotSession, gotUA)
	}
}
