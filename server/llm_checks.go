package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

const (
	llmCheckUnchecked   = "unchecked"
	llmCheckOK          = "ok"
	llmCheckError       = "error"
	llmCheckUnsupported = "unsupported"
)

type llmConnectionCheck struct {
	Status    string     `json:"status"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	LatencyMS int64      `json:"latency_ms,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// llmVisionCheck is the real image probe of a profile: OK means the endpoint
// accepted one image content block and answered with text. It does not claim
// OCR accuracy, and a text-only Connection check never implies it.
type llmVisionCheck struct {
	Status    string     `json:"status"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	LatencyMS int64      `json:"latency_ms,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type llmAgentCheck struct {
	Status    string     `json:"status"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	LatencyMS int64      `json:"latency_ms,omitempty"`
	ToolCalls int        `json:"tool_calls,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type llmBalanceCheck struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency,omitempty"`
	Display  string  `json:"display"`
}

type llmQuotaWindow struct {
	Name      string     `json:"name"`
	Used      float64    `json:"used"`
	ResetsAt  *time.Time `json:"resets_at,omitempty"`
	Span      string     `json:"span,omitempty"`
	Display   string     `json:"display,omitempty"`
	Amount    *float64   `json:"amount,omitempty"`
	Limit     *float64   `json:"limit,omitempty"`
	Unit      string     `json:"unit,omitempty"`
	Unlimited bool       `json:"unlimited,omitempty"`
	Text      bool       `json:"text,omitempty"`
	Aside     bool       `json:"aside,omitempty"`
}

type llmQuotaCheck struct {
	Status    string           `json:"status"`
	CheckedAt *time.Time       `json:"checked_at,omitempty"`
	Plan      string           `json:"plan,omitempty"`
	Balance   *llmBalanceCheck `json:"balance,omitempty"`
	Windows   []llmQuotaWindow `json:"windows,omitempty"`
	Note      string           `json:"note,omitempty"`
	SeeAt     string           `json:"see_at,omitempty"`
	Error     string           `json:"error,omitempty"`
}

type llmProviderCheck struct {
	ProfileID  int64              `json:"-"`
	ID         string             `json:"profile_id"`
	Connection llmConnectionCheck `json:"connection"`
	Agent      llmAgentCheck      `json:"agent"`
	Quota      llmQuotaCheck      `json:"quota"`
	Vision     llmVisionCheck     `json:"vision"`
}

func emptyLLMProviderCheck(profileID int64) llmProviderCheck {
	return llmProviderCheck{
		ProfileID: profileID,
		ID:        i64s(profileID),
		Connection: llmConnectionCheck{
			Status: llmCheckUnchecked,
		},
		Agent: llmAgentCheck{
			Status: llmCheckUnchecked,
		},
		Quota: llmQuotaCheck{
			Status: llmCheckUnchecked,
		},
		Vision: llmVisionCheck{
			Status: llmCheckUnchecked,
		},
	}
}

func (s *Server) pgListLLMChecks(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	records, err := pg.LoadLLMProviderChecks(nil)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	checks := make([]llmProviderCheck, 0, len(records))
	for _, rec := range records {
		var check llmProviderCheck
		if err := json.Unmarshal(rec.Result, &check); err != nil {
			continue
		}
		check.ProfileID = rec.ProfileID
		check.ID = i64s(rec.ProfileID)
		normalizeLLMCheck(&check)
		checks = append(checks, check)
	}
	writeJSON(w, 200, map[string]any{"checks": checks})
}

func (s *Server) pgRunLLMChecks(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var body struct {
		IDs  []int64 `json:"ids"`
		Mode string  `json:"mode"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "both"
	}
	if mode != "both" && mode != "connection" && mode != "agent" && mode != "quota" && mode != "vision" {
		writeErr(w, 400, `mode must be "both", "connection", "agent", "quota" or "vision"`)
		return
	}
	if len(body.IDs) > 100 {
		writeErr(w, 400, "at most 100 profiles can be checked in one request")
		return
	}

	profiles, err := s.llmCheckProfiles(pg, body.IDs)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if len(profiles) == 0 {
		writeJSON(w, 200, map[string]any{"checks": []llmProviderCheck{}})
		return
	}

	records, err := pg.LoadLLMProviderChecks(profileIDs(profiles))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	previous := make(map[int64]llmProviderCheck, len(records))
	for _, rec := range records {
		var check llmProviderCheck
		if json.Unmarshal(rec.Result, &check) == nil {
			normalizeLLMCheck(&check)
			previous[rec.ProfileID] = check
		}
	}

	results := make([]llmProviderCheck, len(profiles))
	index := make(map[int64]int, len(profiles))
	for i, p := range profiles {
		index[p.ID] = i
	}
	jobs := make(chan *db.LLMProfile)
	var wg sync.WaitGroup
	workers := min(4, len(profiles))
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				check := previous[p.ID]
				if check.ID == "" {
					check = emptyLLMProviderCheck(p.ID)
				}
				if mode == "both" || mode == "connection" {
					check.Connection = s.checkLLMConnection(r.Context(), p)
				}
				if mode == "agent" {
					check.Agent = s.checkLLMAgent(r.Context(), p)
					// A successful probe completed a real chat turn, emitted a
					// tool call, consumed its result and continued. Recording
					// that as Chat OK avoids a second completion just to prove
					// the same route works.
					if check.Agent.Status == llmCheckOK {
						check.Connection = llmConnectionCheck{
							Status:    llmCheckOK,
							CheckedAt: check.Agent.CheckedAt,
							LatencyMS: check.Agent.LatencyMS,
						}
					}
				}
				if mode == "both" || mode == "quota" {
					check.Quota = s.checkLLMQuota(r.Context(), p)
					s.llmQuota.Observe(p.ID, check.Quota)
				}
				if mode == "vision" {
					check.Vision = s.checkLLMVision(r.Context(), p)
					if check.Vision.Status == llmCheckOK {
						current, loadErr := pg.ProfileByID(p.ID)
						if loadErr != nil {
							check.Vision.Status = llmCheckError
							check.Vision.Error = "the profile could not be re-read after the vision probe"
							log.Printf("[llm-check] profile %d: re-read after vision check: %v", p.ID, loadErr)
						} else if !sameVisionProfile(p, current) {
							check.Vision.Status = llmCheckError
							check.Vision.Error = "the profile changed while the vision check was running; run it again"
						} else if err := pg.SetLLMProfileSupportsVision(p.ID, true); err != nil {
							check.Vision.Status = llmCheckError
							check.Vision.Error = "the image probe passed but its capability could not be saved"
							log.Printf("[llm-check] profile %d: record vision capability: %v", p.ID, err)
						}
					}
				}
				check.ProfileID = p.ID
				check.ID = i64s(p.ID)
				normalizeLLMCheck(&check)
				if raw, err := json.Marshal(check); err == nil {
					if err := pg.SaveLLMProviderCheck(p.ID, raw); err != nil {
						log.Printf("[llm-check] persist profile %d: %v", p.ID, err)
					}
				}
				results[index[p.ID]] = check
			}
		}()
	}
	for _, p := range profiles {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	writeJSON(w, 200, map[string]any{"checks": results})
}

func (s *Server) llmCheckProfiles(pg *db.DB, ids []int64) ([]*db.LLMProfile, error) {
	if len(ids) > 0 {
		seen := make(map[int64]bool, len(ids))
		out := make([]*db.LLMProfile, 0, len(ids))
		for _, id := range ids {
			if id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			p, err := pg.ProfileByID(id)
			if err != nil {
				return nil, err
			}
			if p != nil {
				out = append(out, p)
			}
		}
		return out, nil
	}
	list, err := pg.ListProfiles()
	if err != nil {
		return nil, err
	}
	out := make([]*db.LLMProfile, 0, len(list))
	for _, p := range list {
		full, err := pg.ProfileByID(p.ID)
		if err != nil {
			return nil, err
		}
		if full != nil {
			out = append(out, full)
		}
	}
	return out, nil
}

func profileIDs(profiles []*db.LLMProfile) []int64 {
	out := make([]int64, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, p.ID)
	}
	return out
}

func normalizeLLMCheck(check *llmProviderCheck) {
	if check.Connection.Status == "" {
		check.Connection.Status = llmCheckUnchecked
	}
	if check.Agent.Status == "" {
		check.Agent.Status = llmCheckUnchecked
	}
	if check.Quota.Status == "" {
		check.Quota.Status = llmCheckUnchecked
	}
	if check.Vision.Status == "" {
		check.Vision.Status = llmCheckUnchecked
	}
}

func checkErrorText(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	if len(text) > 1200 {
		text = text[:1200] + "…"
	}
	return text
}

func (s *Server) checkLLMConnection(ctx context.Context, p *db.LLMProfile) llmConnectionCheck {
	now := time.Now().UTC()
	fail := func(msg string) llmConnectionCheck {
		return llmConnectionCheck{Status: llmCheckError, CheckedAt: &now, Error: msg}
	}
	cfg, err := s.llmCheckConfig(ctx, p)
	if err != nil {
		return fail(err.Error())
	}
	latency, _, err := agent.TestConnection(ctx, cfg)
	if err != nil {
		return fail(checkErrorText(err))
	}
	return llmConnectionCheck{
		Status:    llmCheckOK,
		CheckedAt: &now,
		LatencyMS: latency.Milliseconds(),
	}
}

func (s *Server) checkLLMAgent(ctx context.Context, p *db.LLMProfile) llmAgentCheck {
	now := time.Now().UTC()
	fail := func(msg string) llmAgentCheck {
		return llmAgentCheck{Status: llmCheckError, CheckedAt: &now, Error: msg}
	}
	cfg, err := s.llmCheckConfig(ctx, p)
	if err != nil {
		return fail(err.Error())
	}
	result, err := agent.TestAgentConnection(ctx, cfg)
	if err != nil {
		check := fail(checkErrorText(err))
		check.LatencyMS = result.Latency.Milliseconds()
		check.ToolCalls = result.ToolCalls
		return check
	}
	return llmAgentCheck{
		Status:    llmCheckOK,
		CheckedAt: &now,
		LatencyMS: result.Latency.Milliseconds(),
		ToolCalls: result.ToolCalls,
	}
}

func (s *Server) llmCheckConfig(ctx context.Context, p *db.LLMProfile) (agent.Config, error) {
	cfg := agent.ConfigFrom(p.Format, p.Model, p.BaseURL, p.APIKey, p.Proxy)
	cfg.RatePerSecond, cfg.RatePerMinute = p.RatePerSecond, p.RatePerMinute
	cfg.ThinkingType, cfg.ReasoningEffort = p.ThinkingType, p.ReasoningEffort
	cfg.Stream = p.Streaming
	cfg.MaxTokensField = p.MaxTokensField
	cfg.SessionHeaderKey = strings.TrimSpace(p.SessionHeaderKey)
	cfg.UserAgent = strings.TrimSpace(p.UserAgent)
	cfg.CustomHeaders = p.CustomHeaders
	if p.ContextWindowK > 0 {
		cfg.ContextWindowK = min(p.ContextWindowK, 1000)
	}
	ua, err := agent.ValidateUserAgent(cfg.UserAgent)
	if err != nil {
		return cfg, err
	}
	cfg.UserAgent = ua
	if cfg.NeedsAPIKey() && strings.TrimSpace(cfg.APIKey) == "" {
		return cfg, errors.New("No API key configured")
	}
	if _, err := agent.ParseBedrockGatewayHeaders(cfg.CustomHeaders); err != nil {
		return cfg, err
	}
	if err := s.checkModelRoute(ctx, cfg); err != nil {
		return cfg, err
	}
	return s.guardModelConfig(cfg), nil
}

type llmQuotaData struct {
	Plan    string
	Balance *llmBalanceCheck
	Windows []llmQuotaWindow
	Note    string
}

type llmQuotaAdapter struct {
	URL     string
	RawAuth bool
	Read    func([]byte) (llmQuotaData, error)
	SeeAt   string
	Note    string
}

func (s *Server) checkLLMQuota(ctx context.Context, p *db.LLMProfile) llmQuotaCheck {
	now := time.Now().UTC()
	if p.Format != "ollama" && strings.TrimSpace(p.APIKey) == "" {
		return llmQuotaCheck{Status: llmCheckError, CheckedAt: &now, Error: "No API key configured"}
	}
	adapter, ok := quotaAdapterFor(p)
	if !ok {
		return llmQuotaCheck{
			Status:    llmCheckUnsupported,
			CheckedAt: &now,
			Note:      "This provider does not expose a public balance or quota endpoint.",
		}
	}
	if adapter.URL == "" {
		return llmQuotaCheck{
			Status:    llmCheckUnsupported,
			CheckedAt: &now,
			Note:      adapter.Note,
			SeeAt:     adapter.SeeAt,
		}
	}
	raw, err := s.fetchLLMQuota(ctx, p, &adapter)
	if err != nil {
		return llmQuotaCheck{Status: llmCheckError, CheckedAt: &now, Error: checkErrorText(err)}
	}
	data, err := adapter.Read(raw)
	if err != nil {
		return llmQuotaCheck{Status: llmCheckError, CheckedAt: &now, Error: checkErrorText(err)}
	}
	if data.Balance == nil && len(data.Windows) == 0 && data.Note == "" {
		return llmQuotaCheck{
			Status:    llmCheckUnsupported,
			CheckedAt: &now,
			Plan:      data.Plan,
			Note:      "The endpoint returned no balance or usage windows for this key.",
			SeeAt:     adapter.SeeAt,
		}
	}
	return llmQuotaCheck{
		Status:    llmCheckOK,
		CheckedAt: &now,
		Plan:      data.Plan,
		Balance:   data.Balance,
		Windows:   data.Windows,
		Note:      data.Note,
		SeeAt:     adapter.SeeAt,
	}
}

func (s *Server) fetchLLMQuota(ctx context.Context, p *db.LLMProfile, adapter *llmQuotaAdapter) ([]byte, error) {
	guard := newModelURLGuard(s)
	if _, err := guard.validateURL(ctx, adapter.URL, "balance endpoint"); err != nil {
		return nil, err
	}
	proxy := strings.TrimSpace(p.Proxy)
	var proxyURL *url.URL
	if proxy != "" {
		u, err := guard.validateURL(ctx, proxy, "proxy")
		if err != nil {
			return nil, err
		}
		proxyURL = u
	}
	transport := s.modelTransport(guard, proxyURL)
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: sameOriginModelRedirects{guard: guard}.CheckRedirect,
		Timeout:       20 * time.Second,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adapter.URL, nil)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(p.APIKey)
	if key != "" {
		if adapter.RawAuth {
			req.Header.Set("Authorization", key)
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "en-US,en")
	if ua := strings.TrimSpace(p.UserAgent); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if strings.EqualFold(req.URL.Hostname(), "opencode.ai") {
		id := uuid.NewString()
		req.Header.Set("x-opencode-session", id)
		req.Header.Set("x-opencode-session-id", id)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if readErr != nil {
		return nil, readErr
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		message := llmVendorMessage(body)
		if message == "" {
			message = http.StatusText(res.StatusCode)
		}
		return nil, fmt.Errorf("%s returned HTTP %d: %s", req.URL.Hostname(), res.StatusCode, message)
	}
	return body, nil
}

func llmVendorMessage(body []byte) string {
	var r map[string]any
	if json.Unmarshal(body, &r) != nil {
		return ""
	}
	for _, key := range []string{"error", "message", "msg"} {
		switch v := r[key].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		case map[string]any:
			if s, _ := v["message"].(string); strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func quotaAdapterFor(p *db.LLMProfile) (llmQuotaAdapter, bool) {
	base := strings.TrimSpace(p.BaseURL)
	if base == "" {
		base = agent.ConfigFrom(p.Format, p.Model, "", "", "").BaseURL
	}
	u, err := url.Parse(base)
	if err != nil {
		return llmQuotaAdapter{}, false
	}
	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(u.Path)

	switch host {
	case "api.deepseek.com":
		return llmQuotaAdapter{URL: "https://api.deepseek.com/user/balance", Read: readDeepSeekBalance}, true
	case "api.moonshot.cn":
		return llmQuotaAdapter{URL: "https://api.moonshot.cn/v1/users/me/balance", Read: readKimiBalance("CNY", "¥")}, true
	case "api.moonshot.ai":
		return llmQuotaAdapter{URL: "https://api.moonshot.ai/v1/users/me/balance", Read: readKimiBalance("USD", "$")}, true
	case "openrouter.ai":
		return llmQuotaAdapter{URL: "https://openrouter.ai/api/v1/credits", Read: readOpenRouterBalance}, true
	case "api.stepfun.com":
		if strings.Contains(path, "/step_plan/") {
			return llmQuotaAdapter{
				Note:  "StepFun's plan usage is only shown after signing in to its console.",
				SeeAt: "https://platform.stepfun.com/interface-key",
			}, true
		}
		return llmQuotaAdapter{URL: "https://api.stepfun.com/v1/accounts", Read: readStepFunBalance("CNY", "¥")}, true
	case "api.stepfun.ai":
		if strings.Contains(path, "/step_plan/") {
			return llmQuotaAdapter{
				Note:  "StepFun's plan usage is only shown after signing in to its console.",
				SeeAt: "https://platform.stepfun.ai/interface-key",
			}, true
		}
		return llmQuotaAdapter{URL: "https://api.stepfun.ai/v1/accounts", Read: readStepFunBalance("USD", "$")}, true
	case "api.commandcode.ai":
		return llmQuotaAdapter{URL: "https://api.commandcode.ai/alpha/billing/credits", Read: readCommandCode}, true
	case "api-inference.modelscope.cn", "modelscope.cn":
		return llmQuotaAdapter{URL: "https://modelscope.cn/openapi/v1/magicubes/balance", Read: readModelScopeBalance}, true
	case "ollama.com":
		return llmQuotaAdapter{URL: "https://ollama.com/api/balance", Read: readOllamaQuota}, true
	case "api.xiaomimimo.com":
		return llmQuotaAdapter{URL: "https://api.xiaomimimo.com/v1/platform/balance", Read: readXiaomiBalance}, true
	case "token-plan-cn.xiaomimimo.com", "token-plan-sgp.xiaomimimo.com", "token-plan-ams.xiaomimimo.com":
		return llmQuotaAdapter{URL: "https://" + host + "/v1/platform/token_plan", Read: readXiaomiTokenPlan}, true
	case "aihubmix.com":
		return llmQuotaAdapter{URL: "https://aihubmix.com/dashboard/billing/remain", Read: readAiHubMixBalance}, true
	case "opencode.ai":
		if strings.Contains(path, "/go/") {
			return llmQuotaAdapter{URL: "https://opencode.ai/zen/go/v1/usage", Read: readOpenCodeGo}, true
		}
		return llmQuotaAdapter{
			Note:  "OpenCode Zen does not expose account credit balance to API keys.",
			SeeAt: "https://opencode.ai/console",
		}, true
	case "open.bigmodel.cn", "api.z.ai":
		if strings.Contains(path, "/api/coding/") {
			return llmQuotaAdapter{URL: "https://" + host + "/api/monitor/usage/quota/limit", RawAuth: true, Read: readZhipuPlan}, true
		}
		sign, currency := "¥", "CNY"
		if host == "api.z.ai" {
			sign, currency = "$", "USD"
		}
		return llmQuotaAdapter{URL: "https://" + host + "/api/biz/account/query-customer-account-report", Read: readZhipuBalance(sign, currency)}, true
	case "api.minimaxi.com", "api.minimax.cn", "api.minimax.io":
		return llmQuotaAdapter{URL: "https://" + host + "/v1/token_plan/remains", Read: readMiniMaxPlan}, true
	case "api.kimi.com", "api.kimi.ai":
		if strings.Contains(path, "/coding") {
			return llmQuotaAdapter{URL: "https://" + host + "/coding/v1/usages", Read: readKimiCode}, true
		}
	case "api.synthetic.new":
		return llmQuotaAdapter{URL: "https://api.synthetic.new/v2/quotas", Read: readSyntheticPlan}, true
	case "api.siliconflow.cn", "api.siliconflow.com":
		return llmQuotaAdapter{
			Note:  "SiliconFlow retired its balance API; balance and vouchers are shown in its cloud console.",
			SeeAt: "https://cloud.siliconflow.cn",
		}, true
	}
	return llmQuotaAdapter{}, false
}

func jsonNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

func moneyDisplay(sign string, amount float64) string {
	return sign + strconv.FormatFloat(amount, 'f', 2, 64)
}

func currencyDisplay(code string) string {
	switch strings.ToUpper(code) {
	case "CNY", "RMB":
		return "¥"
	case "USD":
		return "$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	default:
		if code != "" {
			return strings.ToUpper(code) + " "
		}
		return ""
	}
}

func readDeepSeekBalance(body []byte) (llmQuotaData, error) {
	var r struct {
		Infos []struct {
			Currency string `json:"currency"`
			Total    any    `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	type amount struct {
		currency string
		amount   float64
	}
	var amounts []amount
	for _, info := range r.Infos {
		if n, ok := jsonNumber(info.Total); ok {
			amounts = append(amounts, amount{currency: strings.ToUpper(info.Currency), amount: n})
		}
	}
	if len(amounts) == 0 {
		return llmQuotaData{}, errors.New("no balance in the reply")
	}
	sort.SliceStable(amounts, func(i, j int) bool {
		if (amounts[i].amount > 0) != (amounts[j].amount > 0) {
			return amounts[i].amount > 0
		}
		return amounts[i].currency < amounts[j].currency
	})
	parts := make([]string, 0, len(amounts))
	for _, a := range amounts {
		parts = append(parts, moneyDisplay(currencyDisplay(a.currency), a.amount))
	}
	return llmQuotaData{Balance: &llmBalanceCheck{
		Amount: amounts[0].amount, Currency: amounts[0].currency, Display: strings.Join(parts, " · "),
	}}, nil
}

func readKimiBalance(currency, sign string) func([]byte) (llmQuotaData, error) {
	return func(body []byte) (llmQuotaData, error) {
		var r struct {
			Data struct {
				Available any `json:"available_balance"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return llmQuotaData{}, err
		}
		n, ok := jsonNumber(r.Data.Available)
		if !ok {
			return llmQuotaData{}, errors.New("no balance in the reply")
		}
		return llmQuotaData{Balance: &llmBalanceCheck{Amount: n, Currency: currency, Display: moneyDisplay(sign, n)}}, nil
	}
}

func readOpenRouterBalance(body []byte) (llmQuotaData, error) {
	var r struct {
		Data struct {
			Credits any `json:"total_credits"`
			Usage   any `json:"total_usage"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	credits, ok := jsonNumber(r.Data.Credits)
	if !ok {
		return llmQuotaData{}, errors.New("no credits in the reply")
	}
	used, _ := jsonNumber(r.Data.Usage)
	left := credits - used
	return llmQuotaData{Balance: &llmBalanceCheck{Amount: left, Currency: "USD", Display: moneyDisplay("$", left)}}, nil
}

func readStepFunBalance(currency, sign string) func([]byte) (llmQuotaData, error) {
	return func(body []byte) (llmQuotaData, error) {
		var r struct {
			Balance any `json:"balance"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return llmQuotaData{}, err
		}
		n, ok := jsonNumber(r.Balance)
		if !ok {
			return llmQuotaData{}, errors.New("no balance in the reply")
		}
		return llmQuotaData{Balance: &llmBalanceCheck{Amount: n, Currency: currency, Display: moneyDisplay(sign, n)}}, nil
	}
}

func readModelScopeBalance(body []byte) (llmQuotaData, error) {
	var r struct {
		Data struct {
			Available any `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	n, ok := jsonNumber(r.Data.Available)
	if !ok {
		return llmQuotaData{}, errors.New("no balance in the reply")
	}
	return llmQuotaData{Balance: &llmBalanceCheck{
		Amount: n, Currency: "credits", Display: strconv.FormatFloat(n, 'f', -1, 64) + " 魔粒",
	}}, nil
}

func readAiHubMixBalance(body []byte) (llmQuotaData, error) {
	var r struct {
		Remain any `json:"total_usage"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	n, ok := jsonNumber(r.Remain)
	if !ok {
		return llmQuotaData{}, errors.New("no balance in the reply")
	}
	if n < 0 || n == 100_000_000 {
		return llmQuotaData{}, errors.New("this key has no spending limit; use an account management key or set a key limit in AiHubMix")
	}
	return llmQuotaData{Balance: &llmBalanceCheck{Amount: n, Currency: "USD", Display: moneyDisplay("$", n)}}, nil
}

func readXiaomiBalance(body []byte) (llmQuotaData, error) {
	var r struct {
		Infos []struct {
			Currency string `json:"currency"`
			Total    any    `json:"total_available"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	var first *llmBalanceCheck
	var displays []string
	for _, info := range r.Infos {
		n, ok := jsonNumber(info.Total)
		if !ok {
			continue
		}
		code := strings.ToUpper(info.Currency)
		display := moneyDisplay(currencyDisplay(code), n)
		displays = append(displays, display)
		if first == nil {
			first = &llmBalanceCheck{Amount: n, Currency: code, Display: display}
		}
	}
	if first == nil {
		return llmQuotaData{}, errors.New("no balance in the reply")
	}
	first.Display = strings.Join(displays, " · ")
	return llmQuotaData{Balance: first}, nil
}

func readZhipuBalance(sign, currency string) func([]byte) (llmQuotaData, error) {
	return func(body []byte) (llmQuotaData, error) {
		var r struct {
			Data *struct {
				Available any `json:"availableBalance"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return llmQuotaData{}, err
		}
		if r.Data == nil {
			return llmQuotaData{}, errors.New("the account report has no data")
		}
		n, ok := jsonNumber(r.Data.Available)
		if !ok {
			return llmQuotaData{}, errors.New("the account report has no available balance")
		}
		return llmQuotaData{Balance: &llmBalanceCheck{Amount: n, Currency: currency, Display: moneyDisplay(sign, n)}}, nil
	}
}

func readOllamaQuota(body []byte) (llmQuotaData, error) {
	var r struct {
		Included *struct {
			Balance   any `json:"balance_usd"`
			Allowance any `json:"allowance_usd"`
			Period    *struct {
				From  string `json:"from"`
				Until string `json:"until"`
			} `json:"period"`
			Session *struct {
				Remaining any    `json:"remaining_percent"`
				ResetsAt  string `json:"resets_at"`
			} `json:"session"`
			Weekly *struct {
				Remaining any    `json:"remaining_percent"`
				ResetsAt  string `json:"resets_at"`
			} `json:"weekly"`
		} `json:"included"`
		Purchased *struct {
			Balance any `json:"balance_usd"`
		} `json:"purchased"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	var out llmQuotaData
	if r.Purchased != nil {
		if n, ok := jsonNumber(r.Purchased.Balance); ok {
			out.Balance = &llmBalanceCheck{Amount: n, Currency: "USD", Display: moneyDisplay("$", n)}
		}
	}
	if r.Included == nil {
		return out, nil
	}
	addLimit := func(name string, span time.Duration, left any, reset string) {
		n, ok := jsonNumber(left)
		if !ok {
			return
		}
		w := llmQuotaWindow{Name: name, Used: 100 - max(0, min(100, n)), Span: span.String()}
		if t, err := time.Parse(time.RFC3339, reset); err == nil {
			w.ResetsAt = &t
		}
		out.Windows = append(out.Windows, w)
	}
	if session := r.Included.Session; session != nil {
		addLimit("Session limit", 0, session.Remaining, session.ResetsAt)
	}
	if weekly := r.Included.Weekly; weekly != nil {
		addLimit("Weekly", 7*24*time.Hour, weekly.Remaining, weekly.ResetsAt)
	}
	allowance, aok := jsonNumber(r.Included.Allowance)
	left, lok := jsonNumber(r.Included.Balance)
	if aok && lok && allowance > 0 {
		used := max(0, min(allowance, allowance-left))
		w := llmQuotaWindow{
			Name: "Allowance", Used: min(100, used/allowance*100),
			Amount: float64Ptr(used), Limit: float64Ptr(allowance), Unit: "USD",
			Display: moneyDisplay("$", used) + " / " + moneyDisplay("$", allowance),
		}
		if p := r.Included.Period; p != nil {
			if until, err := time.Parse(time.RFC3339, p.Until); err == nil {
				w.ResetsAt = &until
				if from, err := time.Parse(time.RFC3339, p.From); err == nil && until.After(from) {
					w.Span = until.Sub(from).String()
					if days := until.Sub(from).Hours() / 24; days >= 27 && days <= 32 {
						w.Name = "Month"
					}
				}
			}
		}
		out.Windows = append(out.Windows, w)
	}
	return out, nil
}

func readOpenCodeGo(body []byte) (llmQuotaData, error) {
	type window struct {
		Percent  *float64 `json:"percent"`
		ResetsAt string   `json:"resetsAt"`
	}
	var r struct {
		Usage map[string]window `json:"usage"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	var out llmQuotaData
	for _, spec := range []struct {
		key, name string
		span      time.Duration
	}{
		{"rolling", "5 hours", 5 * time.Hour},
		{"weekly", "7 days", 7 * 24 * time.Hour},
		{"monthly", "Month", 30 * 24 * time.Hour},
	} {
		w, ok := r.Usage[spec.key]
		if !ok || w.Percent == nil {
			continue
		}
		item := llmQuotaWindow{Name: spec.name, Used: max(0, min(100, *w.Percent)), Span: spec.span.String()}
		if t, err := time.Parse(time.RFC3339, w.ResetsAt); err == nil && item.Used > 0 {
			item.ResetsAt = &t
		}
		out.Windows = append(out.Windows, item)
	}
	if len(out.Windows) == 0 {
		return llmQuotaData{}, errors.New("OpenCode Go returned no rolling, weekly or monthly window")
	}
	return out, nil
}

func readZhipuPlan(body []byte) (llmQuotaData, error) {
	var r struct {
		Success *bool  `json:"success"`
		Msg     string `json:"msg"`
		Data    *struct {
			Level  string `json:"level"`
			Limits []struct {
				Type          string   `json:"type"`
				Unit          int      `json:"unit"`
				Number        int      `json:"number"`
				Percentage    *float64 `json:"percentage"`
				NextResetTime int64    `json:"nextResetTime"`
			} `json:"limits"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	if r.Success != nil && !*r.Success || r.Data == nil {
		if r.Msg != "" {
			return llmQuotaData{}, errors.New(r.Msg)
		}
		return llmQuotaData{}, errors.New("no plan in the reply")
	}
	out := llmQuotaData{Plan: r.Data.Level}
	for _, limit := range r.Data.Limits {
		w := llmQuotaWindow{}
		if limit.Percentage != nil {
			w.Used = max(0, min(100, *limit.Percentage))
		}
		if limit.NextResetTime > 0 {
			t := time.UnixMilli(limit.NextResetTime)
			w.ResetsAt = &t
		}
		switch {
		case strings.EqualFold(limit.Type, "TIME_LIMIT"):
			w.Name, w.Aside = "MCP · Month", true
		case limit.Unit == 3:
			n := max(limit.Number, 5)
			w.Name, w.Span = fmt.Sprintf("%d hours", n), (time.Duration(n) * time.Hour).String()
		case limit.Unit == 6:
			w.Name, w.Span = "7 days", (7 * 24 * time.Hour).String()
		default:
			w.Name = "Allowance"
		}
		out.Windows = append(out.Windows, w)
	}
	return out, nil
}

func readMiniMaxPlan(body []byte) (llmQuotaData, error) {
	type bucket struct {
		Model      string   `json:"model_name"`
		Start      int64    `json:"start_time"`
		End        int64    `json:"end_time"`
		Left       *float64 `json:"current_interval_remaining_percent"`
		Status     int      `json:"current_interval_status"`
		WeekStart  int64    `json:"weekly_start_time"`
		WeekEnd    int64    `json:"weekly_end_time"`
		WeekLeft   *float64 `json:"current_weekly_remaining_percent"`
		WeekStatus int      `json:"current_weekly_status"`
	}
	var r struct {
		Remains []bucket `json:"model_remains"`
		Base    *struct {
			Code int    `json:"status_code"`
			Msg  string `json:"status_msg"`
		} `json:"base_resp"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	if r.Base == nil {
		return llmQuotaData{}, errors.New("no plan in the reply")
	}
	if r.Base.Code != 0 {
		if r.Base.Msg != "" {
			return llmQuotaData{}, errors.New(r.Base.Msg)
		}
		return llmQuotaData{}, fmt.Errorf("MiniMax said %d", r.Base.Code)
	}
	at := func(n int64) time.Time {
		if n < 1e12 {
			return time.Unix(n, 0)
		}
		return time.UnixMilli(n)
	}
	var out llmQuotaData
	for _, b := range r.Remains {
		name := strings.TrimSpace(b.Model)
		if name == "" || b.Status == 3 && b.WeekStatus == 3 {
			continue
		}
		general := strings.EqualFold(name, "general")
		for _, spec := range []struct {
			left   *float64
			status int
			start  int64
			end    int64
			name   string
			span   time.Duration
		}{
			{b.Left, b.Status, b.Start, b.End, "", 0},
			{b.WeekLeft, b.WeekStatus, b.WeekStart, b.WeekEnd, "7 days", 7 * 24 * time.Hour},
		} {
			if spec.status == 3 || spec.left == nil && spec.status != 2 {
				continue
			}
			w := llmQuotaWindow{Name: spec.name, Used: 100, Span: spec.span.String()}
			if spec.status != 2 {
				w.Used = 100 - max(0, min(100, *spec.left))
			}
			if spec.start > 0 && spec.end > spec.start {
				w.Span = at(spec.end).Sub(at(spec.start)).String()
			}
			if spec.end > 0 {
				t := at(spec.end)
				w.ResetsAt = &t
			}
			if w.Name == "" {
				if spec.span > 0 {
					w.Name = quotaSpanName(spec.span)
				} else if d, err := time.ParseDuration(w.Span); err == nil && d > 0 {
					w.Name = quotaSpanName(d)
				} else {
					w.Name = "Allowance"
				}
			}
			if !general {
				w.Name = strings.ToUpper(name[:1]) + name[1:] + " · " + w.Name
				w.Aside = true
			}
			out.Windows = append(out.Windows, w)
		}
	}
	return out, nil
}

func readKimiCode(body []byte) (llmQuotaData, error) {
	type row map[string]any
	var r struct {
		Usage  row            `json:"usage"`
		Usages map[string]row `json:"usages"`
		Limits []struct {
			Window row `json:"window"`
			Detail row `json:"detail"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	out := llmQuotaData{}
	resetOf := func(v any) *time.Time {
		switch x := v.(type) {
		case string:
			if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
				return &t
			}
		}
		if n, ok := jsonNumber(v); ok && n > 0 {
			t := time.Unix(int64(n), 0)
			if n > 1e11 {
				t = time.UnixMilli(int64(n))
			}
			return &t
		}
		return nil
	}
	ratioWindow := func(key, name string, span time.Duration) {
		d := r.Usages[key]
		if d == nil {
			return
		}
		ratio, ok := jsonNumber(d["used_ratio"])
		if !ok {
			return
		}
		w := llmQuotaWindow{Name: name, Used: max(0, min(100, ratio*100)), Span: span.String()}
		for _, k := range []string{"reset_time", "resetTime", "reset_at", "resetAt"} {
			if t := resetOf(d[k]); t != nil {
				w.ResetsAt = t
				break
			}
		}
		out.Windows = append(out.Windows, w)
	}
	ratioWindow("limit_5h", "5 hours", 5*time.Hour)
	ratioWindow("limit_7d", "7 days", 7*24*time.Hour)
	ratioWindow("limit_month_total", "Month", 30*24*time.Hour)
	if len(out.Windows) == 0 {
		ratioWindow("limit_month_code", "Month", 30*24*time.Hour)
	}
	if limit, ok := jsonNumber(r.Usage["limit"]); ok && limit > 0 {
		used, uok := jsonNumber(r.Usage["used"])
		if !uok {
			if left, lok := jsonNumber(r.Usage["remaining"]); lok {
				used, uok = limit-left, true
			}
		}
		if uok && len(out.Windows) == 0 {
			w := llmQuotaWindow{Name: "7 days", Used: max(0, min(100, used/limit*100)), Span: (7 * 24 * time.Hour).String()}
			for _, k := range []string{"resetTime", "reset_time", "resetAt", "reset_at"} {
				if t := resetOf(r.Usage[k]); t != nil {
					w.ResetsAt = t
					break
				}
			}
			out.Windows = append(out.Windows, w)
		}
	}
	if len(out.Windows) == 0 {
		for _, limit := range r.Limits {
			d := limit.Detail
			if d == nil {
				d = limit.Window
			}
			maxValue, ok := jsonNumber(d["limit"])
			if !ok || maxValue <= 0 {
				continue
			}
			used, uok := jsonNumber(d["used"])
			if !uok {
				left, lok := jsonNumber(d["remaining"])
				if !lok {
					continue
				}
				used = maxValue - left
			}
			duration, _ := jsonNumber(limit.Window["duration"])
			unit, _ := limit.Window["timeUnit"].(string)
			span := time.Duration(duration) * time.Minute
			switch {
			case strings.Contains(unit, "HOUR"):
				span = time.Duration(duration) * time.Hour
			case strings.Contains(unit, "DAY"):
				span = time.Duration(duration) * 24 * time.Hour
			case strings.Contains(unit, "WEEK"):
				span = time.Duration(duration) * 7 * 24 * time.Hour
			case strings.Contains(unit, "MONTH"):
				span = time.Duration(duration) * 30 * 24 * time.Hour
			}
			w := llmQuotaWindow{Name: quotaSpanName(span), Used: max(0, min(100, used/maxValue*100)), Span: span.String()}
			for _, k := range []string{"resetTime", "reset_time", "resetAt", "reset_at"} {
				if t := resetOf(d[k]); t != nil {
					w.ResetsAt = t
					break
				}
			}
			out.Windows = append(out.Windows, w)
		}
	}
	if len(out.Windows) == 0 {
		return llmQuotaData{}, errors.New("Kimi Code returned no usage windows")
	}
	return out, nil
}

func readSyntheticPlan(body []byte) (llmQuotaData, error) {
	type counter struct {
		Limit    *float64 `json:"limit"`
		Requests *float64 `json:"requests"`
		RenewsAt string   `json:"renewsAt"`
	}
	var r struct {
		PlanWeeklyLimit *struct {
			PercentRemaining *float64 `json:"percentRemaining"`
			NextRegenAt      string   `json:"nextRegenAt"`
		} `json:"planWeeklyLimit"`
		RollingFiveHourLimit *struct {
			Remaining  *float64 `json:"remaining"`
			Max        *float64 `json:"max"`
			NextTickAt string   `json:"nextTickAt"`
			Limited    bool     `json:"limited"`
		} `json:"rollingFiveHourLimit"`
		WeeklyTokenLimit *struct {
			PercentRemaining *float64 `json:"percentRemaining"`
			NextRegenAt      string   `json:"nextRegenAt"`
		} `json:"weeklyTokenLimit"`
		Subscription *counter `json:"subscription"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	parseTime := func(v string) *time.Time {
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(v)); err == nil {
			return &t
		}
		return nil
	}
	var out llmQuotaData
	if l := r.PlanWeeklyLimit; l != nil && l.PercentRemaining != nil {
		w := llmQuotaWindow{Name: "7 days", Used: max(0, min(100, 100-*l.PercentRemaining)), Span: (7 * 24 * time.Hour).String()}
		if w.Used > 0 {
			w.ResetsAt = parseTime(l.NextRegenAt)
		}
		out.Windows = append(out.Windows, w)
	} else {
		if l := r.RollingFiveHourLimit; l != nil && l.Max != nil && *l.Max > 0 {
			used := 100.0
			if !l.Limited && l.Remaining != nil {
				used = max(0, min(100, ((*l.Max-*l.Remaining) / *l.Max * 100)))
			}
			w := llmQuotaWindow{Name: "5 hours", Used: used, Span: (5 * time.Hour).String()}
			if used > 0 {
				w.ResetsAt = parseTime(l.NextTickAt)
			}
			out.Windows = append(out.Windows, w)
		}
		if l := r.WeeklyTokenLimit; l != nil && l.PercentRemaining != nil {
			w := llmQuotaWindow{Name: "7 days", Used: max(0, min(100, 100-*l.PercentRemaining)), Span: (7 * 24 * time.Hour).String()}
			if w.Used > 0 {
				w.ResetsAt = parseTime(l.NextRegenAt)
			}
			out.Windows = append(out.Windows, w)
		}
	}
	if len(out.Windows) == 0 && r.Subscription != nil && r.Subscription.Limit != nil && *r.Subscription.Limit > 0 {
		requests := 0.0
		if r.Subscription.Requests != nil {
			requests = max(0, *r.Subscription.Requests)
		}
		w := llmQuotaWindow{
			Name: "5 hours", Used: min(100, requests / *r.Subscription.Limit * 100),
			Span: (5 * time.Hour).String(), Amount: float64Ptr(requests), Limit: r.Subscription.Limit,
			Unit: "requests", ResetsAt: parseTime(r.Subscription.RenewsAt),
		}
		out.Windows = append(out.Windows, w)
	}
	if len(out.Windows) == 0 {
		return llmQuotaData{}, errors.New("Synthetic returned no active quota windows")
	}
	return out, nil
}

func readXiaomiTokenPlan(body []byte) (llmQuotaData, error) {
	var r struct {
		Plan   string `json:"plan_code"`
		Period struct {
			Start string `json:"start_at"`
			End   string `json:"end_at"`
		} `json:"period"`
		Quota struct {
			Total any `json:"total_credits"`
			Used  any `json:"used_credits"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	total, tok := jsonNumber(r.Quota.Total)
	used, uok := jsonNumber(r.Quota.Used)
	if !tok || !uok || total <= 0 {
		return llmQuotaData{}, errors.New("no token plan quota in the reply")
	}
	w := llmQuotaWindow{
		Name: "Credits", Used: min(100, max(0, used)/total*100),
		Amount: float64Ptr(max(0, used)), Limit: float64Ptr(total), Unit: "credits",
		Display: strconv.FormatFloat(max(0, used), 'f', -1, 64) + " / " + strconv.FormatFloat(total, 'f', -1, 64) + " credits",
	}
	const layout = "2006-01-02 15:04:05"
	start, startErr := time.ParseInLocation(layout, strings.TrimSpace(r.Period.Start), time.UTC)
	end, endErr := time.ParseInLocation(layout, strings.TrimSpace(r.Period.End), time.UTC)
	if endErr == nil {
		w.ResetsAt = &end
	}
	if startErr == nil && endErr == nil && end.After(start) {
		w.Span = end.Sub(start).String()
	}
	return llmQuotaData{Plan: r.Plan, Windows: []llmQuotaWindow{w}}, nil
}

func readCommandCode(body []byte) (llmQuotaData, error) {
	type commandWindow struct {
		Used    any `json:"used"`
		Cap     any `json:"cap"`
		ResetAt any `json:"resetAt"`
	}
	var r struct {
		Credits struct {
			PlanID    string `json:"planId"`
			Monthly   any    `json:"monthlyCredits"`
			Purchased any    `json:"purchasedCredits"`
			Free      any    `json:"freeCredits"`
		} `json:"credits"`
		Windows *struct {
			FiveHour *commandWindow `json:"fiveHour"`
			Weekly   *commandWindow `json:"weekly"`
		} `json:"windowLimits"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return llmQuotaData{}, err
	}
	parseReset := func(v any) *time.Time {
		if s, ok := v.(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return &t
			}
		}
		n, ok := jsonNumber(v)
		if !ok || n <= 0 {
			return nil
		}
		if n < 1e12 {
			n *= 1000
		}
		t := time.UnixMilli(int64(n))
		return &t
	}
	planName, planMonthly, planUnits := commandCodePlan(r.Credits.PlanID)
	out := llmQuotaData{Plan: planName}
	add := func(w *commandWindow, name string, span time.Duration) {
		if w == nil {
			return
		}
		used, uok := jsonNumber(w.Used)
		limit, lok := jsonNumber(w.Cap)
		if !uok || !lok || limit <= 0 {
			return
		}
		out.Windows = append(out.Windows, llmQuotaWindow{
			Name: name, Used: max(0, min(100, used/limit*100)), Span: span.String(),
			Amount: float64Ptr(max(0, used)), Limit: float64Ptr(limit), Unit: "credits",
			ResetsAt: parseReset(w.ResetAt),
		})
	}
	if r.Windows != nil {
		add(r.Windows.FiveHour, "5 hours", 5*time.Hour)
		add(r.Windows.Weekly, "7 days", 7*24*time.Hour)
	}
	monthly, mok := jsonNumber(r.Credits.Monthly)
	purchased, _ := jsonNumber(r.Credits.Purchased)
	free, _ := jsonNumber(r.Credits.Free)
	monthly, purchased, free = max(0, monthly), max(0, purchased), max(0, free)
	if planMonthly > 0 && (mok || purchased > 0 || free > 0) {
		pool := max(planMonthly, monthly)
		w := llmQuotaWindow{Name: "Credits", Used: min(100, max(0, pool-monthly)/pool*100)}
		if planUnits {
			w.Unit = "credits"
			w.Display = strconv.FormatFloat(pool-monthly, 'f', -1, 64) + " / " + strconv.FormatFloat(pool, 'f', -1, 64) + " credits"
			if extra := purchased + free; extra > 0 {
				w.Display += " + " + moneyDisplay("$", extra) + " extra"
			}
			w.Amount, w.Limit = float64Ptr(pool-monthly), float64Ptr(pool)
		} else {
			left := monthly + purchased + free
			pool = max(planMonthly, monthly) + purchased + free
			w.Used = min(100, max(0, pool-left)/pool*100)
			w.Unit = "USD"
			w.Display = moneyDisplay("$", pool-left) + " / " + moneyDisplay("$", pool)
			w.Amount, w.Limit = float64Ptr(pool-left), float64Ptr(pool)
		}
		out.Windows = append(out.Windows, w)
	}
	extra := purchased + free
	if extra > 0 {
		out.Balance = &llmBalanceCheck{Amount: extra, Currency: "USD", Display: moneyDisplay("$", extra) + " extra"}
	}
	if len(out.Windows) == 0 && out.Balance == nil {
		left := monthly + purchased + free
		if left > 0 {
			out.Balance = &llmBalanceCheck{Amount: left, Currency: "USD", Display: moneyDisplay("$", left)}
		}
	}
	if len(out.Windows) == 0 && out.Balance == nil {
		return llmQuotaData{}, errors.New("Command Code returned no plan windows or balance")
	}
	return out, nil
}

func commandCodePlan(id string) (string, float64, bool) {
	id = strings.ReplaceAll(strings.ToLower(id), "_", "-")
	for _, plan := range []struct {
		prefix, name string
		monthly      float64
		units        bool
	}{
		{"individual-provider", "Provider", 0, false},
		{"individual-pro-v1", "Pro", 80, true},
		{"individual-goat", "GOAT", 70, true},
		{"individual-ultra", "Ultra", 300, false},
		{"individual-max", "Max", 150, false},
		{"individual-pro", "Pro", 30, true},
		{"individual-go", "Go", 10, true},
		{"teams-pro", "Teams Pro", 40, false},
	} {
		if strings.HasPrefix(id, plan.prefix) {
			return plan.name, plan.monthly, plan.units
		}
	}
	return "", 0, false
}

func float64Ptr(v float64) *float64 { return &v }

func quotaSpanName(span time.Duration) string {
	switch {
	case span <= 0:
		return "Allowance"
	case span == 30*24*time.Hour:
		return "Month"
	case span > 24*time.Hour && span%(24*time.Hour) == 0:
		return fmt.Sprintf("%d days", span/(24*time.Hour))
	case span >= time.Hour && span%time.Hour == 0:
		return fmt.Sprintf("%d hours", span/time.Hour)
	case span > 0:
		return fmt.Sprintf("%d minutes", span/time.Minute)
	default:
		return "Allowance"
	}
}
