package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/guard"
	"github.com/LCUstiEcho/suncrow/intercept"
	"github.com/LCUstiEcho/suncrow/llmrec"
	"github.com/LCUstiEcho/suncrow/sandbox"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

// judgeWorkerLane is the usage-ledger "worker" label for intercept fallback-judge
// calls, so judge spend can be queried apart from the worker/planner/main lanes.
const judgeWorkerLane = "judge"

// chatGuard returns a guard wired with the manager's interceptor, used for chat
// conversations. Called once per applyLLM so a new LLM config always gets a fresh guard.
func (s *Server) chatGuard() *guard.Guard {
	return guard.NewWithInterceptor(s.m.interceptor)
}

// wireInterceptReviewer installs the LLM fallback judge into the interceptor. The
// judge runs only on tool calls that matched no rule (see intercept.Judge). It
// resolves the configured judge profile (0 → active/default), builds a provider,
// runs a one-shot JSON classification with an explanation for every verdict.
func (s *Server) wireInterceptReviewer() {
	s.m.interceptor.SetReviewer(func(ctx context.Context, profileID int64, prompt string, input intercept.ReviewInput) (intercept.Decision, error) {
		prov, profileID, err := s.judgeProvider(profileID)
		if err != nil {
			return intercept.Decision{ProfileID: profileID}, err
		}
		// Tag this call's usage as the "judge" lane so the config page can report
		// how much the fallback approval has spent, separate from model profiles.
		ctx = llmrec.WithWorker(ctx, judgeWorkerLane)
		text, err := reviewCompletion(ctx, prov, prompt, input)
		if err != nil {
			return intercept.Decision{ProfileID: profileID}, err
		}
		v := intercept.ParseVerdict(text)
		if v.Action == "" {
			return intercept.Decision{ProfileID: profileID}, fmt.Errorf("invalid model verdict format: it must contain the decision, actual action, consequence if successful, and matched rule")
		}
		return intercept.Decision{Action: v.Action, Message: v.Reason, ProfileID: profileID}, nil
	})
	// Closed mode: one call answers every question; intercept parses and decides.
	s.m.interceptor.SetCompleter(func(ctx context.Context, profileID int64, system, user string) (string, int64, error) {
		prov, profileID, err := s.judgeProvider(profileID)
		if err != nil {
			return "", profileID, err
		}
		ctx = llmrec.WithWorker(ctx, judgeWorkerLane)
		text, err := streamCollectText(ctx, prov, system, user, closedJudgeMaxTokens)
		return text, profileID, err
	})
}

// closedJudgeMaxTokens bounds the closed-question reply: eight short answers
// with one evidence line of at most 200 characters each.
const closedJudgeMaxTokens = 1536

// judgeProvider resolves the judge profile (0 → active/default) to a provider.
func (s *Server) judgeProvider(profileID int64) (llm.Provider, int64, error) {
	if profileID == 0 {
		if p, err := s.m.pg.ActiveProfile(); err == nil && p != nil {
			profileID = p.ID
		}
	}
	if profileID == 0 {
		return nil, 0, fmt.Errorf("no usable judge model is configured")
	}
	prov, _, ok := s.providerForProfile(profileID)
	if !ok {
		return nil, profileID, fmt.Errorf("judge model profile %d is unavailable", profileID)
	}
	return prov, profileID, nil
}

func reviewCompletion(ctx context.Context, prov llm.Provider, prompt string, input intercept.ReviewInput) (string, error) {
	user, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	return streamCollectText(ctx, prov, prompt, string(user), 1024)
}

// streamCollectText runs a single non-streaming-style completion (thinking off,
// low temperature, bounded output) and returns the concatenated text. The
// budget includes the explanation and complete closing JSON delimiters.
func streamCollectText(ctx context.Context, prov llm.Provider, system, user string, maxTokens int) (string, error) {
	temp := 0.0
	req := llm.CompletionRequest{
		System:      []string{system},
		Messages:    []llm.Message{llm.UserText(user)},
		MaxTokens:   maxTokens,
		Temperature: &temp,
		Thinking:    "disabled",
	}
	var sb strings.Builder
	for ev, err := range prov.Stream(ctx, req) {
		if err != nil {
			return "", err
		}
		if ev.Type == llm.SETextDelta {
			sb.WriteString(ev.Text)
		}
	}
	return sb.String(), nil
}

// --- intercept rule CRUD ---

func (s *Server) interceptListRules(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	rules, err := pg.ListInterceptRules()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if rules == nil {
		rules = []db.InterceptRule{}
	}
	writeJSON(w, 200, map[string]any{"rules": rules})
}

func (s *Server) interceptInsights(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	days := atoiDefault(r.URL.Query().Get("days"), 7)
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}
	insights, err := pg.GetInterceptInsights(days)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, insights)
}

func (s *Server) interceptRevisionInsights(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	days := atoiDefault(r.URL.Query().Get("days"), 30)
	items, err := pg.GetInterceptRevisionInsights(days)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"days": days, "revisions": items})
}

// interceptPosture reports effective guardrail configuration and possible
// drift between the database revision and this process's rule cache. It is
// read-only: drift is shown for operators, never auto-repaired.
func (s *Server) interceptPosture(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	rev, err := pg.GetPolicyRevision()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	rules, err := pg.ListInterceptRules()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	counts := map[string]int{"total": len(rules), "enabled": 0, "deny": 0, "ask": 0, "allow": 0, "always_allow": 0, "expired": 0}
	byRisk := map[string]int{}
	now := time.Now()
	for _, rule := range rules {
		if rule.Enabled {
			counts["enabled"]++
		}
		switch rule.Action {
		case "deny":
			counts["deny"]++
		case "ask":
			counts["ask"]++
		case "allow":
			counts["allow"]++
		}
		if rule.Source == "always-allow" {
			counts["always_allow"]++
		}
		if rule.ExpiresAt != nil && !rule.ExpiresAt.After(now) {
			counts["expired"]++
		}
		level := rule.RiskLevel
		if level == "" {
			level = "medium"
		}
		byRisk[level]++
	}
	cacheRev := s.m.interceptor.CachePolicyRevision()
	judge := s.m.interceptor.GetJudgeConfig()
	tuning := s.m.interceptor.GetAutoTuningConfig()
	controls := s.m.interceptor.GetRuntimeControls()
	writeJSON(w, 200, map[string]any{
		"policy_revision":         rev,
		"cache_policy_revision":   cacheRev,
		"cache_drift":             cacheRev != 0 && cacheRev != rev,
		"sandbox_env":             os.Getenv("SUNCROW_SANDBOX"),
		"egress_mode_env":         os.Getenv("EGRESS_MODE"),
		"api_docs_guard_enabled":  intercept.APIDocsGuardEnabled(),
		"api_docs_ttl_seconds":    int(intercept.APIDocsTTL().Seconds()),
		"repeat_approval_ttl":     tuning.RepeatApprovalTTLSeconds,
		"llm_judge_enabled":       judge.Enabled,
		"pause_auto_approval":     controls.PauseAutoApproval,
		"pause_llm_auto_allow":    controls.PauseLLMAutoAllow,
		"pending_max_per_scope":   controls.PendingMaxPerScope,
		"pending_max_global":      controls.PendingMaxGlobal,
		"pending_rate_per_minute": controls.PendingRatePerMinute,
		"rule_counts":             counts,
		"risk_distribution":       byRisk,
	})
}

func (s *Server) interceptGetAutoTuning(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.m.interceptor.GetAutoTuningConfig())
}

func (s *Server) interceptSetAutoTuning(w http.ResponseWriter, r *http.Request) {
	var req intercept.AutoTuningConfig
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.m.interceptor.SetAutoTuningConfig(req, s.ruleChange(r, "auto-tuning update")); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, s.m.interceptor.GetAutoTuningConfig())
}

func (s *Server) interceptGetRuntimeControls(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{"controls": s.m.interceptor.GetRuntimeControls()}
	if pg := s.m.PG(); pg != nil {
		events, err := pg.ListGuardrailLimitEvents(25)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		resp["recent_limit_events"] = events
	}
	writeJSON(w, 200, resp)
}

func (s *Server) interceptSetRuntimeControls(w http.ResponseWriter, r *http.Request) {
	var req struct {
		intercept.RuntimeControls
		Reason string `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	before := s.m.interceptor.GetRuntimeControls()
	started := s.m.interceptor.PauseStartedAt()
	controls, err := s.m.interceptor.SetRuntimeControls(req.RuntimeControls, s.ruleChange(r, req.Reason))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	resp := map[string]any{"controls": controls}
	if before.PauseAutoApproval && !controls.PauseAutoApproval && !started.IsZero() {
		if pg := s.m.PG(); pg != nil {
			impact, err := pg.GuardrailImpactSince(started)
			if err == nil {
				resp["resume_summary"] = impact
			}
		}
	}
	writeJSON(w, 200, resp)
}

func (s *Server) interceptGuardrailChanges(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeJSON(w, 200, map[string]any{"changes": []db.GuardrailChangeLogRow{}})
		return
	}
	changes, err := pg.ListGuardrailChanges(atoiDefault(r.URL.Query().Get("limit"), 100))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"changes": changes})
}

func (s *Server) interceptCreateRule(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req interceptRuleReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := validateInterceptRuleReq(req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	rule, err := pg.CreateInterceptRule(req.Name, req.MatchTarget, req.MatchType, req.Pattern, req.Action, req.Message, req.RiskLevel, req.Priority, req.Enabled, req.TimeoutEnabled, req.TimeoutSeconds, req.TimeoutAction, s.ruleChange(r, req.Reason))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, rule)
}

func (s *Server) interceptUpdateRule(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad rule id")
		return
	}
	var req interceptRuleReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := validateInterceptRuleReq(req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.checkRuleRegressionChange(pg, id, req); err != nil {
		if errors.Is(err, errRuleRegressionFailed) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "candidate pattern fails guardrail regression samples; rule was not changed",
				"code":  "regression_failed",
			})
		} else if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "rule not found")
		} else {
			writeErr(w, 400, err.Error())
		}
		return
	}
	rule, err := pg.UpdateInterceptRuleChecked(id, req.Name, req.MatchTarget, req.MatchType, req.Pattern, req.Action, req.Message, req.RiskLevel, req.Priority, req.Enabled, req.TimeoutEnabled, req.TimeoutSeconds, req.TimeoutAction, req.ExpectedVersion, s.ruleChange(r, req.Reason))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusConflict, "rule changed since it was loaded; refresh and retry")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, rule)
}

type interceptPreviewItem struct {
	PendingID int64  `json:"pending_id,omitempty"`
	ToolName  string `json:"tool_name"`
	Input     string `json:"input"`
	Matched   bool   `json:"matched"`
	OldMatch  bool   `json:"old_matched"`
	Change    string `json:"change"`
}

func (s *Server) interceptPreviewRule(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad rule id")
		return
	}
	var req struct {
		Pattern string `json:"pattern"`
		Days    int    `json:"days"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Days < 1 {
		req.Days = 30
	}
	if req.Days > 90 {
		req.Days = 90
	}
	rules, err := pg.ListInterceptRules()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var rule *db.InterceptRule
	for i := range rules {
		if rules[i].ID == id {
			rule = &rules[i]
			break
		}
	}
	if rule == nil {
		writeErr(w, 404, "rule not found")
		return
	}
	matcher, err := intercept.PreviewRulePattern(*rule, req.Pattern)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	samples, err := pg.ListInterceptPromptSamples(rule.ID, req.Days, 20)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	regressionSamples, err := pg.ListInterceptRegressionSamples(rule.ID, "", 500)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	regression, err := intercept.EvaluateRuleRegressions(*rule, req.Pattern, regressionSamples)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var oldMatcher func(string, []byte) bool
	if strings.TrimSpace(rule.Pattern) != "" {
		if m, err := intercept.PreviewRulePattern(*rule, rule.Pattern); err == nil {
			oldMatcher = m
		}
	}
	items := make([]interceptPreviewItem, 0, len(samples))
	matched := 0
	diff := map[string]int{"old_matched": 0, "new_matched": 0, "unchanged_matched": 0, "reduced": 0, "added": 0, "unchanged_missed": 0}
	for _, sample := range samples {
		oldHit := oldMatcher != nil && oldMatcher(sample.ToolName, sample.Input)
		hit := matcher(sample.ToolName, sample.Input)
		if hit {
			matched++
		}
		change := "unchanged_missed"
		switch {
		case oldHit && hit:
			change = "unchanged_matched"
		case oldHit && !hit:
			change = "reduced"
		case !oldHit && hit:
			change = "added"
		}
		if oldHit {
			diff["old_matched"]++
		}
		if hit {
			diff["new_matched"]++
		}
		diff[change]++
		items = append(items, interceptPreviewItem{
			PendingID: sample.PendingID,
			ToolName:  sample.ToolName,
			Input:     truncateText(string(sample.Input), 600),
			Matched:   hit,
			OldMatch:  oldHit,
			Change:    change,
		})
	}
	writeJSON(w, 200, map[string]any{
		"total": len(items), "matched": matched, "missed": len(items) - matched, "items": items,
		"diff": diff, "regression": regression,
	})
}

var errRuleRegressionFailed = errors.New("regression samples failed")

// checkRuleRegressionChange blocks a pattern/match-type change that breaks a
// saved danger baseline or should-block sample. Only previewed, deterministic
// rule patterns are evaluated; stateful api_docs rules are skipped.
func (s *Server) checkRuleRegressionChange(pg *db.DB, id int64, req interceptRuleReq) error {
	rules, err := pg.ListInterceptRules()
	if err != nil {
		return err
	}
	var current *db.InterceptRule
	for i := range rules {
		if rules[i].ID == id {
			current = &rules[i]
			break
		}
	}
	if current == nil {
		return sql.ErrNoRows
	}
	patternChanged := req.Pattern != current.Pattern || req.MatchType != current.MatchType
	if !patternChanged || current.MatchTarget == intercept.APIDocsMatchTarget || req.MatchTarget == intercept.APIDocsMatchTarget {
		return nil
	}
	samples, err := pg.ListInterceptRegressionSamples(id, "", 500)
	if err != nil {
		return err
	}
	candidate := *current
	candidate.Pattern = req.Pattern
	candidate.MatchType = req.MatchType
	candidate.MatchTarget = req.MatchTarget
	eval, err := intercept.EvaluateRuleRegressionsForChange(*current, candidate, samples)
	if err != nil {
		return err
	}
	if !eval.SafeToApply {
		return errRuleRegressionFailed
	}
	return nil
}

func (s *Server) interceptDeleteRule(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad rule id")
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = decode(w, r, &req)
	if err := pg.DeleteInterceptRule(id, s.ruleChange(r, req.Reason)); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"deleted": id})
}

func (s *Server) interceptToggleRule(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad rule id")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := pg.ToggleInterceptRule(id, req.Enabled); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"ok": true, "enabled": req.Enabled})
}

// interceptSetRuleRepeatable toggles explicit repeat-approval eligibility.
// Enabling requires a reason and is always audited as its own rule version.
func (s *Server) interceptSetRuleRepeatable(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad rule id")
		return
	}
	var req struct {
		Repeatable bool   `json:"repeatable"`
		Reason     string `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Repeatable && strings.TrimSpace(req.Reason) == "" {
		writeErr(w, 400, "a reason is required when enabling repeat approval")
		return
	}
	rule, err := pg.SetInterceptRuleRepeatable(id, req.Repeatable, s.ruleChange(r, req.Reason))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "rule not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, rule)
}

func (s *Server) interceptRuleVersions(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad rule id")
		return
	}
	limit := atoiDefault(r.URL.Query().Get("limit"), 50)
	versions, err := pg.ListInterceptRuleVersions(id, limit)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	rev, err := pg.GetPolicyRevision()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"versions": versions, "policy_revision": rev})
}

// interceptRuleRollback saves a historical snapshot as a new version after
// checking the expected current version. History is append-only.
func (s *Server) interceptRuleRollback(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad rule id")
		return
	}
	var req struct {
		VersionID       int64  `json:"version_id"`
		ExpectedVersion int    `json:"expected_version"`
		Reason          string `json:"reason"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.VersionID <= 0 {
		writeErr(w, 400, "version_id must be positive")
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		writeErr(w, 400, "a reason is required to roll back a rule")
		return
	}
	rule, err := pg.RestoreInterceptRuleVersion(id, req.VersionID, req.ExpectedVersion, s.ruleChange(r, req.Reason))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusConflict, "rule or version changed; refresh and retry")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, rule)
}

// ruleChange attributes a rule edit to the authenticated operator.
func (s *Server) ruleChange(r *http.Request, reason string) db.RuleChange {
	actor := s.approvalActor(r, clientIP(r, s.trustedProxies))
	return db.RuleChange{Actor: actor.Username, Source: actor.Source, Reason: strings.TrimSpace(reason)}
}

// --- pending (ask) ---

// interceptPendingDTO is a pending row plus its risk score. The embedded row
// keeps every existing JSON field; the score is computed on read, never stored.
type interceptPendingDTO struct {
	db.InterceptPending
	Risk intercept.RiskReport `json:"risk"`
}

func pendingDTO(p db.InterceptPending, rule *db.InterceptRule) interceptPendingDTO {
	risk := intercept.ScoreRisk(p.ToolName, p.ToolInput)
	if rule != nil {
		risk = intercept.ApplyRuleRisk(risk, rule.RiskLevel, rule.Name)
	}
	return interceptPendingDTO{InterceptPending: p, Risk: risk}
}

func (s *Server) interceptListPending(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	pending, err := pg.ListPendingIntercepts()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	rules, err := pg.ListInterceptRules()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ruleByID := make(map[int64]db.InterceptRule, len(rules))
	for _, rule := range rules {
		ruleByID[rule.ID] = rule
	}
	out := make([]interceptPendingDTO, 0, len(pending))
	for _, p := range pending {
		var rule *db.InterceptRule
		if p.RuleID != nil {
			if matched, ok := ruleByID[*p.RuleID]; ok {
				rule = &matched
			}
		}
		out = append(out, pendingDTO(p, rule))
	}
	writeJSON(w, 200, map[string]any{"pending": out})
}

func (s *Server) interceptGetOne(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad pending id")
		return
	}
	p, err := pg.GetInterceptPending(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if p == nil {
		writeErr(w, 404, "not found")
		return
	}
	var rule *db.InterceptRule
	if p.RuleID != nil {
		rule, err = pg.GetInterceptRule(*p.RuleID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	writeJSON(w, 200, pendingDTO(*p, rule))
}

func (s *Server) interceptListTaskItems(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	taskID := r.PathValue("taskID")
	if taskID == "" {
		writeErr(w, 400, "bad task id")
		return
	}
	q := r.URL.Query()
	filter, err := interceptFilterParams(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if q.Get("page") == "" && q.Get("size") == "" && filter == (db.InterceptApprovalFilter{}) {
		items, err := pg.ListTaskIntercepts(taskID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if items == nil {
			items = []db.InterceptApprovalRow{}
		}
		writeJSON(w, 200, map[string]any{"items": items, "total": len(items)})
		return
	}
	page, size := interceptPageParams(q)
	items, total, err := pg.ListTaskInterceptsPage(taskID, page, size, filter)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if items == nil {
		items = []db.InterceptApprovalRow{}
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": size})
}

func (s *Server) interceptHistory(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	q := r.URL.Query()
	filter, err := interceptFilterParams(q)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if q.Get("page") == "" && q.Get("size") == "" && filter == (db.InterceptApprovalFilter{}) {
		items, err := pg.ListAllIntercepts(200)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if items == nil {
			items = []db.InterceptApprovalRow{}
		}
		writeJSON(w, 200, map[string]any{"items": items, "total": len(items)})
		return
	}
	page, size := interceptPageParams(q)
	items, total, err := pg.ListAllInterceptsPage(page, size, filter)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if items == nil {
		items = []db.InterceptApprovalRow{}
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": size})
}

func interceptFilterParams(q url.Values) (db.InterceptApprovalFilter, error) {
	filter := db.InterceptApprovalFilter{Status: q.Get("status"), DecisionSource: q.Get("decision_source"), DecidedBy: q.Get("decided_by")}
	switch filter.Status {
	case "", "pending", "allowed", "denied", "timeout":
	default:
		return filter, fmt.Errorf("status must be pending, allowed, denied or timeout")
	}
	switch filter.DecisionSource {
	case "", "model", "rule", "target", "grant", "pin", "exempt", "unknown", "repeat":
	default:
		return filter, fmt.Errorf("decision_source must be model, rule, target, grant, pin, exempt, repeat or unknown")
	}
	switch filter.DecidedBy {
	case "", "human", "rule", "model", "system", "auto":
	default:
		return filter, fmt.Errorf("decided_by must be human, rule, model, system or auto")
	}
	return filter, nil
}

func interceptPageParams(q url.Values) (int, int) {
	page := atoiDefault(q.Get("page"), 1)
	size := atoiDefault(q.Get("size"), 20)
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size
}

func (s *Server) interceptDecide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad pending id")
		return
	}
	var req struct {
		Decision string `json:"decision"` // "allowed" | "denied"
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Decision != "allowed" && req.Decision != "denied" {
		writeErr(w, 400, "decision must be allowed or denied")
		return
	}
	actor := s.approvalActor(r, clientIP(r, s.trustedProxies))
	if err := s.rejectAccessSelfApproval(id, actor.Username); err != nil {
		writeErr(w, 403, err.Error())
		return
	}
	if err := s.checkL5AccessApproval(id, s.requestPrincipal(r).Permissions(), req.Decision == "allowed"); err != nil {
		writeErr(w, 403, err.Error())
		return
	}
	// On a target request "allowed" pins the addresses the request displayed.
	// Every human decision records who took it and from where.
	if err := s.m.interceptor.DecideWithActor(id, req.Decision == "allowed", actor); err != nil {
		if errors.Is(err, intercept.ErrAlreadyDecided) {
			writeErr(w, 409, err.Error())
			return
		}
		if errors.Is(err, db.ErrTargetPinEmpty) {
			// Refused, not failed: the request stays open and nothing was pinned.
			writeErr(w, 422, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	if s.accessDB() != nil {
		_ = s.accessDB().OnApprovalResolved(r.Context(), id)
	}
	resp := map[string]any{"ok": true}
	if req.Decision == "allowed" && s.sandboxMode == sandbox.ModeRequired {
		resp["sandbox_egress_note"] = sandboxGateApprovalNote
	}
	writeJSON(w, 200, resp)
}

// maxBatchDecide bounds one batch decision request.

const sandboxGateApprovalNote = "Target-gate approval clears the tool approval gate only; in SUNCROW_SANDBOX=required mode, worker egress still requires an operator-approved Task Scope entry (POST /api/tasks/{id}/scope) or task allow rule."

const maxBatchDecide = 100

type batchDecideResult struct {
	ID    int64  `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type batchHighRiskItem struct {
	ID        int64  `json:"id"`
	RuleID    *int64 `json:"rule_id,omitempty"`
	RuleName  string `json:"rule_name,omitempty"`
	RiskLevel string `json:"risk_level"`
	ToolName  string `json:"tool_name"`
	CallRisk  string `json:"call_risk"`
}

// batchConfirmationDigest binds a high-risk batch confirmation to the exact
// requested ids and their current row metadata. Any change to the selection,
// status, rule version or policy revision invalidates the digest.
func batchConfirmationDigest(rows []db.InterceptPending, policyRevision int64) string {
	sorted := append([]db.InterceptPending(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	var sb strings.Builder
	fmt.Fprintf(&sb, "rev:%d\n", policyRevision)
	for _, p := range sorted {
		ruleID := int64(0)
		if p.RuleID != nil {
			ruleID = *p.RuleID
		}
		versionID := int64(0)
		if p.RuleVersionID != nil {
			versionID = *p.RuleVersionID
		}
		fmt.Fprintf(&sb, "%d:%s:%d:%d:%s\n", p.ID, p.Status, ruleID, versionID, p.ToolName)
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}

// interceptBatchDecide applies one human decision to several pending requests.
// Each id goes through the same Interceptor.Decide as the single decide route,
// with the same approver and address: target pins, the decided_by=human audit
// and the waiter wake-up are identical. One id failing (already decided, empty
// target pin) is reported for that id and does not stop the others.
func (s *Server) interceptBatchDecide(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs           []int64 `json:"ids"`
		Decision      string  `json:"decision"` // "allowed" | "denied"
		ConfirmDigest string  `json:"confirm_digest,omitempty"`
		DryRun        bool    `json:"dry_run,omitempty"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Decision != "allowed" && req.Decision != "denied" {
		writeErr(w, 400, "decision must be allowed or denied")
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxBatchDecide {
		writeErr(w, 400, fmt.Sprintf("ids must list between 1 and %d pending ids", maxBatchDecide))
		return
	}
	seen := make(map[int64]bool, len(req.IDs))
	ids := make([]int64, 0, len(req.IDs))
	for _, id := range req.IDs {
		if id <= 0 {
			writeErr(w, 400, fmt.Sprintf("bad pending id %d", id))
			return
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	actor := s.approvalActor(r, clientIP(r, s.trustedProxies))
	approver := actor.Username
	approverRole := s.requestPrincipal(r).Permissions()
	if req.Decision == "allowed" && s.m != nil && s.m.pg != nil {
		var pendingRows []db.InterceptPending
		var highRisk []batchHighRiskItem
		for _, id := range ids {
			p, err := s.m.pg.GetInterceptPending(id)
			if err != nil || p == nil || p.Status != "pending" {
				continue
			}
			pendingRows = append(pendingRows, *p)
			risk := intercept.ScoreRisk(p.ToolName, p.ToolInput)
			item := batchHighRiskItem{
				ID: p.ID, RuleID: p.RuleID, ToolName: p.ToolName,
				RiskLevel: "", CallRisk: risk.Level,
			}
			high := risk.Level == "high"
			if p.RuleID != nil {
				if rule, err := s.m.pg.GetInterceptRule(*p.RuleID); err == nil && rule != nil {
					item.RuleName = rule.Name
					item.RiskLevel = rule.RiskLevel
					if rule.RiskLevel == "high" || rule.RiskLevel == "critical" {
						high = true
					}
				}
			}
			if high {
				highRisk = append(highRisk, item)
			}
		}
		if len(highRisk) > 0 {
			rev, err := s.m.pg.GetPolicyRevision()
			if err != nil {
				writeErr(w, 500, "could not read guardrail policy revision: "+err.Error())
				return
			}
			digest := batchConfirmationDigest(pendingRows, rev)
			if req.DryRun {
				writeJSON(w, 200, map[string]any{
					"dry_run":            true,
					"needs_confirmation": true,
					"confirm_digest":     digest,
					"policy_revision":    rev,
					"high_risk":          highRisk,
					"decided":            0,
					"failed":             0,
					"results":            []batchDecideResult{},
				})
				return
			}
			if req.ConfirmDigest == "" {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":              "high-risk approvals require explicit confirmation",
					"needs_confirmation": true,
					"confirm_digest":     digest,
					"policy_revision":    rev,
					"high_risk":          highRisk,
				})
				return
			}
			if req.ConfirmDigest != digest {
				writeErr(w, http.StatusConflict, "pending set or policy changed since confirmation; review the summary again")
				return
			}
		}
	}
	if req.DryRun {
		writeJSON(w, 200, map[string]any{
			"dry_run":            true,
			"needs_confirmation": false,
			"high_risk":          []batchHighRiskItem{},
			"decided":            0,
			"failed":             0,
			"results":            []batchDecideResult{},
		})
		return
	}
	results := make([]batchDecideResult, 0, len(ids))
	decided := 0
	for _, id := range ids {
		res := batchDecideResult{ID: id, OK: true}
		if err := s.rejectAccessSelfApproval(id, approver); err != nil {
			res.OK, res.Error = false, err.Error()
		} else if err := s.checkL5AccessApproval(id, approverRole, req.Decision == "allowed"); err != nil {
			res.OK, res.Error = false, err.Error()
		} else if err := s.m.interceptor.DecideWithActor(id, req.Decision == "allowed", actor); err != nil {
			res.OK, res.Error = false, err.Error()
		} else {
			decided++
		}
		results = append(results, res)
	}
	resp := map[string]any{"decided": decided, "failed": len(ids) - decided, "results": results}
	if decided > 0 && s.accessDB() != nil {
		_, _ = s.accessDB().ReconcilePostexApprovals(r.Context())
	}
	if req.Decision == "allowed" && decided > 0 && s.sandboxMode == sandbox.ModeRequired {
		resp["sandbox_egress_note"] = sandboxGateApprovalNote
	}
	writeJSON(w, 200, resp)
}

// rejectAccessSelfApproval prevents a requester from approving their own
// Access action. The check runs before Decide, so the approval page never
// shows "allowed" for an action the reconciler will later deny.
func (s *Server) rejectAccessSelfApproval(pendingID int64, approver string) error {
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil
	}
	p, err := s.m.pg.GetInterceptPending(pendingID)
	if err != nil || p == nil || !strings.HasPrefix(p.ToolName, "access_") {
		return nil
	}
	var in struct {
		Requester string `json:"requester"`
	}
	if len(p.ToolInput) > 0 {
		_ = json.Unmarshal(p.ToolInput, &in)
	}
	if in.Requester != "" && in.Requester == approver {
		return errors.New("requester cannot approve their own Access action")
	}
	return nil
}

// checkL5AccessApproval enforces the design's L5 ApprovePolicy gate. Denials
// need only the base approval capability.
// shortcut: explicit reason and typed confirmation remain UI-only; DecideWithActor takes no reason yet.
func (s *Server) checkL5AccessApproval(pendingID int64, role perm.Perm, allow bool) error {
	if !allow || s == nil || s.m == nil || s.m.pg == nil {
		return nil
	}
	p, err := s.m.pg.GetInterceptPending(pendingID)
	if err != nil || p == nil || !strings.HasPrefix(p.ToolName, "access_") {
		return nil
	}
	var in struct {
		ApprovalL5 bool   `json:"approval_l5"`
		RiskTier   string `json:"risk_tier"`
	}
	if len(p.ToolInput) > 0 {
		_ = json.Unmarshal(p.ToolInput, &in)
	}
	if (in.ApprovalL5 || strings.EqualFold(in.RiskTier, "L5")) && !role.Has(perm.ApprovePolicy) {
		return errors.New("L5 Access approval requires ApprovePolicy")
	}
	return nil
}

// alwaysAllowPriority places "always allow" rules below every default and
// manual rule, so any deny or ask rule that matches the same call wins.
const alwaysAllowPriority = -1000

// The reserved range is owned by the always-allow endpoint. Manual rules are
// rejected here so they can never squat on or collide with generated rules.
const (
	alwaysAllowReservedMin = -2000
	alwaysAllowReservedMax = -900
)

// interceptAlwaysAllow creates an argv allow rule from a pending Bash request.
// The command always comes from the stored row, so a caller cannot choose what
// gets allowed. Body fields only select preview, expiry and high-impact
// confirmation. The request itself stays pending.
func (s *Server) interceptAlwaysAllow(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad pending id")
		return
	}
	p, err := pg.GetInterceptPending(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if p == nil {
		writeErr(w, 404, "not found")
		return
	}
	if p.Status != "pending" {
		writeErr(w, 409, "the request is no longer pending")
		return
	}
	prefix, err := intercept.AlwaysAllowPrefix(p.ToolName, p.ToolInput)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	pattern, _ := json.Marshal(prefix)
	var opts struct {
		Preview          bool   `json:"preview"`
		Confirm          bool   `json:"confirm"`
		ConfirmPrefix    string `json:"confirm_prefix"`
		ExpiresInSeconds int64  `json:"expires_in_seconds"`
	}
	if r.Body != nil {
		if err := decode(w, r, &opts); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if opts.ExpiresInSeconds < 0 || opts.ExpiresInSeconds > 30*24*3600 {
		writeErr(w, 400, "expires_in_seconds must be between 0 and 2592000")
		return
	}
	var expiresAt *time.Time
	if opts.ExpiresInSeconds > 0 {
		t := time.Now().Add(time.Duration(opts.ExpiresInSeconds) * time.Second)
		expiresAt = &t
	}
	risk := intercept.ScoreRisk(p.ToolName, p.ToolInput)
	ruleName := "always-allow: " + strings.Join(prefix, " ")
	preview := map[string]any{
		"prefix": prefix, "pattern": string(pattern), "rule_name": ruleName,
		"priority": alwaysAllowPriority, "source": "always-allow",
		"call_risk": risk, "high_impact": risk.Level == "high",
		"expires_at": expiresAt, "scope": "global",
	}
	if opts.Preview {
		writeJSON(w, 200, preview)
		return
	}
	if risk.Level == "high" && (!opts.Confirm || opts.ConfirmPrefix != strings.Join(prefix, " ")) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":              "high-impact always-allow requires confirm=true and the exact confirm_prefix",
			"needs_confirmation": true,
			"preview":            preview,
		})
		return
	}
	rules, err := pg.ListInterceptRules()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for _, rule := range rules {
		if rule.MatchType != "argv" || rule.Action != "allow" || !rule.Enabled || rule.MatchTarget != "tool_input" {
			continue
		}
		if rule.ExpiresAt != nil && !rule.ExpiresAt.After(time.Now()) {
			continue
		}
		if tokens, err := intercept.ParseArgvPattern(rule.Pattern); err == nil && slices.Equal(tokens, prefix) {
			writeJSON(w, 200, map[string]any{"rule": rule, "created": false})
			return
		}
	}
	change := s.ruleChange(r, "always-allow created from pending approval #"+strconv.FormatInt(id, 10))
	rule, err := pg.CreateAlwaysAllowRule(ruleName, string(pattern), alwaysAllowPriority, change.Actor, expiresAt, change)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.m.interceptor.Invalidate()
	writeJSON(w, 200, map[string]any{"rule": rule, "created": true, "preview": preview})
}

// --- target pins (hosts a human approved for one task or one conversation) ---

// taskPinScope resolves {id} to the pin scope of an existing task.
func (s *Server) taskPinScope(w http.ResponseWriter, r *http.Request) (db.TargetScopeRef, bool) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad task id")
		return db.TargetScopeRef{}, false
	}
	if _, ok := s.m.Task(strconv.FormatInt(id, 10)); !ok {
		writeErr(w, 404, "task not found")
		return db.TargetScopeRef{}, false
	}
	return db.TargetScopeRef{TaskID: id}, true
}

func (s *Server) taskListTargetPins(w http.ResponseWriter, r *http.Request) {
	if scope, ok := s.taskPinScope(w, r); ok {
		s.listTargetPins(w, scope)
	}
}

func (s *Server) taskRevokeTargetPin(w http.ResponseWriter, r *http.Request) {
	if scope, ok := s.taskPinScope(w, r); ok {
		s.revokeTargetPin(w, r, scope)
	}
}

func (s *Server) convListTargetPins(w http.ResponseWriter, r *http.Request) {
	if _, c, ok := s.convByID(w, r); ok {
		s.listTargetPins(w, db.TargetScopeRef{ConversationID: c.ID})
	}
}

func (s *Server) convRevokeTargetPin(w http.ResponseWriter, r *http.Request) {
	if _, c, ok := s.convByID(w, r); ok {
		s.revokeTargetPin(w, r, db.TargetScopeRef{ConversationID: c.ID})
	}
}

// listTargetPins returns every pin of the scope, in any state, newest first.
func (s *Server) listTargetPins(w http.ResponseWriter, scope db.TargetScopeRef) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	pins, err := pg.ListTargetPins(scope)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"pins": pins})
}

// revokeTargetPin revokes pin {pid} of the scope. The next call to that host
// asks again. Revoking a pin that is no longer active changes nothing.
func (s *Server) revokeTargetPin(w http.ResponseWriter, r *http.Request, scope db.TargetScopeRef) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	pid, ok := pathInt(r, "pid")
	if !ok {
		writeErr(w, 400, "bad pin id")
		return
	}
	pin, err := pg.RevokeTargetPin(scope, pid)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if pin == nil {
		writeErr(w, 404, "pin not found")
		return
	}
	writeJSON(w, 200, pin)
}

// --- target-gate exemptions (hosts that need no target approval, global) ---

// targetGateGetExemptions returns the stored exemption list with its digest,
// and the exemptions derived from the configuration (LLM gateways, search
// backend, platform proxies), which are computed and cannot be edited.
func (s *Server) targetGateGetExemptions(w http.ResponseWriter, r *http.Request) {
	list, digest, err := s.m.interceptor.Exemptions()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if list == nil {
		list = []db.TargetExemption{}
	}
	writeJSON(w, 200, map[string]any{"exemptions": list, "digest": digest, "derived": s.m.interceptor.DerivedExemptions()})
}

// targetGateSetExemptions replaces the stored exemption list. Entries are an
// exact host and port. The change is appended to the exemption log with the
// approver of the session.
func (s *Server) targetGateSetExemptions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Exemptions []db.TargetExemption `json:"exemptions"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	list, digest, err := s.m.interceptor.SetExemptions(req.Exemptions, s.approver(r))
	if err != nil {
		if errors.Is(err, intercept.ErrInvalidExemption) {
			writeErr(w, 400, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"exemptions": list, "digest": digest})
}

// targetGateExemptionHistory returns the most recent changes of the exemption
// list, newest first.
func (s *Server) targetGateExemptionHistory(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	changes, err := pg.ListTargetExemptionLog(100)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"changes": changes})
}

// --- tool-config (global tool interception scope) ---

// interceptGetToolConfig returns the list of tool names that are currently
// configured to enter the intercept rule system.
func (s *Server) interceptGetToolConfig(w http.ResponseWriter, r *http.Request) {
	tools, err := s.m.interceptor.GetEnabledTools()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"enabled_tools": tools})
}

// interceptSetToolConfig replaces the list of tool names that should enter
// the intercept rule system.
func (s *Server) interceptSetToolConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EnabledTools []string `json:"enabled_tools"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.EnabledTools == nil {
		req.EnabledTools = []string{}
	}
	if err := s.m.interceptor.SetEnabledTools(req.EnabledTools, s.ruleChange(r, "enabled tools update")); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// --- LLM fallback judge config (global model fallback) ---

// interceptGetJudgeConfig returns the resolved judge configuration. Prompt is the
// effective prompt (built-in template when unset), so the UI can prefill it.
func (s *Server) interceptGetJudgeConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.m.interceptor.GetJudgeConfig())
}

// interceptSetJudgeConfig persists the judge configuration.
func (s *Server) interceptSetJudgeConfig(w http.ResponseWriter, r *http.Request) {
	var req intercept.JudgeConfig
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	switch req.FailAction {
	case "allow", "ask", "deny":
	default:
		writeErr(w, 400, "fail_action must be allow, ask or deny")
		return
	}
	switch req.Mode {
	case "", intercept.JudgeModeClosed, intercept.JudgeModeFreeform:
	default:
		writeErr(w, 400, "mode must be closed or freeform")
		return
	}
	switch req.AskTimeoutAction {
	case "allow", "deny":
	default:
		writeErr(w, 400, "ask_timeout_action must be allow or deny")
		return
	}
	if err := s.m.interceptor.SetJudgeConfig(req, s.ruleChange(r, "judge configuration update")); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// interceptJudgeUsage returns the fallback judge's cumulative token spend plus a
// recent daily series, for the config page. ?days bounds the daily series (default 30).
func (s *Server) interceptJudgeUsage(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeJSON(w, 200, db.JudgeUsage{Daily: []db.JudgeDayUsage{}})
		return
	}
	days := atoiDefault(r.URL.Query().Get("days"), 30)
	usage, err := pg.JudgeUsageStats(days)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, usage)
}

// --- helpers ---

type interceptRuleReq struct {
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	Priority        int    `json:"priority"`
	MatchTarget     string `json:"match_target"`
	MatchType       string `json:"match_type"`
	Pattern         string `json:"pattern"`
	Action          string `json:"action"`
	RiskLevel       string `json:"risk_level"`
	Message         string `json:"message"`
	TimeoutEnabled  bool   `json:"timeout_enabled"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	TimeoutAction   string `json:"timeout_action"`
	ExpectedVersion int    `json:"expected_version"`
	Reason          string `json:"reason"`
}

func validateInterceptRuleReq(req interceptRuleReq) error {
	if req.Name == "" {
		return fmt.Errorf("name cannot be empty")
	}
	switch req.MatchTarget {
	case "tool_name", "tool_input":
	case "api_docs":
		if req.MatchType != "regex" {
			return fmt.Errorf("an api_docs rule matches spec URLs with a regex")
		}
	default:
		return fmt.Errorf("match_target must be tool_name, tool_input or api_docs")
	}
	switch req.MatchType {
	case "string", "regex":
	case "argv":
		if req.MatchTarget != "tool_input" {
			return fmt.Errorf("an argv rule matches tool_input (the Bash command)")
		}
		tokens, err := intercept.ParseArgvPattern(req.Pattern)
		if err != nil {
			return fmt.Errorf("invalid argv pattern: %w", err)
		}
		if req.Action == "allow" {
			if err := intercept.CheckArgvAllow(tokens); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("match_type must be string, regex or argv")
	}
	if req.Pattern == "" {
		return fmt.Errorf("pattern cannot be empty")
	}
	switch req.Action {
	case "allow", "deny", "ask":
	default:
		return fmt.Errorf("action must be allow, deny or ask")
	}
	switch req.RiskLevel {
	case "", "low", "medium", "high", "critical":
	default:
		return fmt.Errorf("risk_level must be low, medium, high or critical")
	}
	if req.MatchType == "regex" {
		if _, err := regexp.Compile(req.Pattern); err != nil {
			return fmt.Errorf("pattern is not a valid regular expression: %w", err)
		}
	}
	if req.Priority >= alwaysAllowReservedMin && req.Priority <= alwaysAllowReservedMax {
		return fmt.Errorf("priority %d is reserved for always-allow rules", req.Priority)
	}
	level := req.RiskLevel
	if level == "" {
		level = "medium"
	}
	if req.Action == "ask" && req.TimeoutEnabled && req.TimeoutAction == "allow" &&
		(level == "high" || level == "critical") {
		return fmt.Errorf("high/critical risk ask rules cannot use timeout_action=allow")
	}
	return nil
}

func (s *Server) interceptDetail(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad approval id")
		return
	}
	detail, err := pg.GetInterceptDetail(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if detail == nil {
		writeErr(w, 404, "not found")
		return
	}
	// The "always allow" button label: the prefix the endpoint would allow,
	// derived here so the UI never parses the command.
	out := struct {
		*db.InterceptDetail
		AlwaysAllowPrefix string `json:"always_allow_prefix,omitempty"`
	}{InterceptDetail: detail}
	if detail.Status == "pending" {
		if prefix, err := intercept.AlwaysAllowPrefix(detail.ToolName, detail.ToolInput); err == nil {
			out.AlwaysAllowPrefix = strings.Join(prefix, " ")
		}
	}
	writeJSON(w, 200, out)
}

// The navigation endpoint returns only the original call and its paired result.
func (s *Server) interceptExecution(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad approval id")
		return
	}
	target, err := pg.GetInterceptExecution(id)
	if errors.Is(err, db.ErrInterceptTaskDeleted) || errors.Is(err, db.ErrInterceptSessionDeleted) {
		writeErr(w, http.StatusGone, err.Error())
		return
	}
	if errors.Is(err, db.ErrInterceptExecutionUnavailable) {
		writeErr(w, 409, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if target == nil {
		// Conversation deletion cascades approval rows. A stale source link still
		// carries its conversation ID, allowing a precise message without retaining
		// deleted conversations or changing their deletion semantics.
		if convID, parseErr := strconv.ParseInt(r.URL.Query().Get("conversation"), 10, 64); parseErr == nil && convID > 0 {
			conv, getErr := pg.GetConversation(convID)
			if getErr != nil {
				writeErr(w, 500, getErr.Error())
				return
			}
			if conv == nil {
				writeErr(w, http.StatusGone, "The conversation has been deleted")
				return
			}
		}
		writeErr(w, 404, "The approval record has been deleted or does not exist")
		return
	}
	writeJSON(w, 200, map[string]any{"conversation_id": target.ConversationID, "task_id": target.TaskID, "session": target.Session, "seq": target.Seq, "items": activityDTOs(target.Items)})
}
