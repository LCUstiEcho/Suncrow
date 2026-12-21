package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

func riskReviewJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return true
	}
	if err := json.Unmarshal(body, dst); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func riskReviewQueryCompanyID(r *http.Request) (int64, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("company_id"))
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, false
	}
	return value, true
}

func riskVerificationGateState(cfg riskReviewConfig, gate db.RiskVerificationGate, active int) (string, string) {
	if !cfg.verifyEnabled {
		return "disabled", "risk_verification_disabled"
	}
	if !cfg.verifyAuto {
		return "auto_disabled", "auto_verification_disabled"
	}
	if gate.Candidates == 0 {
		return "idle", "no_candidates"
	}
	if gate.ScopeReady == 0 {
		for _, reason := range []string{
			"company_scope_missing",
			"company_authorization_missing",
			"approved_scope_missing",
		} {
			if gate.Blocked[reason] > 0 {
				return "blocked", reason
			}
		}
		return "blocked", "verification_prerequisite_missing"
	}
	if active >= cfg.verifyMaxRunning {
		return "rate_limited", "concurrency_limit"
	}
	return "ready", ""
}

func (s *Server) riskReviewSummary(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	companyID, ok := riskReviewQueryCompanyID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid company_id")
		return
	}
	summary, err := pg.RiskCalendar().RiskReviewSummary(r.Context(), companyID)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	cfg := s.loadRiskReviewConfig()
	activeVerifications := summary.Metrics.VerificationsQueued + summary.Metrics.VerificationsRunning
	gateState, gateReason := riskVerificationGateState(cfg, summary.VerificationGate, activeVerifications)
	pocQueued, pocRunning := s.riskPOCQueueStats(r.Context())
	var companyAuthorization *db.CompanyAuthorizationStatus
	if companyID > 0 {
		if status, err := pg.Authorizations().Status(r.Context(), companyID); err == nil {
			companyAuthorization = &status
		} else {
			log.Printf("[risk-review] company authorization status: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"verdict_counts":  summary.VerdictCounts,
		"stale":           summary.Stale,
		"outdated":        summary.Outdated,
		"active":          summary.Active,
		"recent_runs":     summary.Runs,
		"budget_used":     summary.BudgetUsed,
		"budget_limit":    cfg.dailyLimit,
		"ai_enabled":      cfg.aiEnabled,
		"rule_auto_apply": cfg.ruleAutoApply,
		"verify_enabled":  cfg.verifyEnabled,
		"verify_auto":     cfg.verifyAuto,
		"poc_enabled":     cfg.pocEnabled,
		"metrics":         summary.Metrics,
		"verification_queue": map[string]any{
			"queued":      summary.Metrics.VerificationsQueued,
			"running":     summary.Metrics.VerificationsRunning,
			"capacity":    cfg.verifyMaxRunning,
			"queue_limit": cfg.verifyMaxQueued,
		},
		"poc": map[string]any{
			"enabled":           cfg.pocEnabled,
			"templates_indexed": riskPOCTemplateIndexedCount(),
			"queued":            pocQueued,
			"running":           pocRunning,
			"capacity":          cfg.pocMaxRunning,
		},
		"company_authorization": companyAuthorization,
		"verification_gate": map[string]any{
			"state":             gateState,
			"reason_code":       gateReason,
			"candidate_count":   summary.VerificationGate.Candidates,
			"scope_ready_count": summary.VerificationGate.ScopeReady,
			"blocked":           summary.VerificationGate.Blocked,
			"active_count":      activeVerifications,
			"max_running":       cfg.verifyMaxRunning,
		},
	})
}

func (s *Server) createRiskReviewRun(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	cfg := s.loadRiskReviewConfig()
	if !cfg.aiEnabled {
		writeErr(w, http.StatusConflict, "risk AI review is disabled")
		return
	}
	var body struct {
		CompanyID    int64   `json:"company_id"`
		MatchIDs     []int64 `json:"match_ids"`
		Mode         string  `json:"mode"`
		Limit        int     `json:"limit"`
		Language     string  `json:"language"`
		RetryOfRunID int64   `json:"retry_of_run_id"`
	}
	if !riskReviewJSONBody(w, r, &body) {
		return
	}
	trigger := "manual"
	var retryOf *int64
	if body.RetryOfRunID > 0 {
		original, err := pg.RiskCalendar().GetRiskReviewRun(r.Context(), body.RetryOfRunID)
		if err != nil {
			riskWriteDBError(w, err)
			return
		}
		retryIDs, err := pg.RiskCalendar().RiskReviewRetryMatchIDs(r.Context(), original.ID)
		if err != nil {
			riskWriteDBError(w, err)
			return
		}
		if len(retryIDs) == 0 {
			writeErr(w, http.StatusUnprocessableEntity, "the original run has no failed or rejected matches to retry")
			return
		}
		retryOf = &original.ID
		trigger = "retry"
		body.MatchIDs = retryIDs
		body.Mode = "ids"
		if body.CompanyID == 0 {
			body.CompanyID = original.CompanyID
		}
		if strings.TrimSpace(body.Language) == "" {
			body.Language = original.Language
		}
		body.Limit = len(retryIDs)
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		if len(body.MatchIDs) > 0 {
			mode = "ids"
		} else {
			mode = "pending"
		}
	}
	if mode != "pending" && mode != "ids" {
		writeErr(w, http.StatusUnprocessableEntity, "mode must be pending or ids")
		return
	}
	if len(body.MatchIDs) > db.RiskReviewMaxIDsPerRun {
		writeErr(w, http.StatusUnprocessableEntity, "too many match_ids")
		return
	}
	if mode == "ids" {
		if len(body.MatchIDs) == 0 {
			writeErr(w, http.StatusUnprocessableEntity, "match_ids is required for mode ids")
			return
		}
		facts, err := pg.RiskCalendar().RiskReviewFacts(r.Context(), body.MatchIDs)
		if err != nil {
			riskWriteDBError(w, err)
			return
		}
		known := make(map[int64]bool, len(facts))
		for _, f := range facts {
			known[f.MatchID] = true
		}
		for _, id := range body.MatchIDs {
			if !known[id] {
				writeErr(w, http.StatusUnprocessableEntity, "match_ids contains an unknown or out-of-scope match")
				return
			}
		}
	}
	language := strings.TrimSpace(body.Language)
	if language == "" {
		language = cfg.language
	}
	run, err := pg.RiskCalendar().CreateRiskReviewRun(r.Context(), db.RiskReviewRunInput{
		CompanyID: body.CompanyID, Trigger: trigger, Mode: mode, RequestedBy: riskPrincipalID(s, r),
		MatchIDs: body.MatchIDs, Language: language, RulesetVersion: db.RiskReviewRulesetVersion,
		PromptVersion: db.RiskReviewPromptVersion, RetryOf: retryOf,
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")), Limit: body.Limit,
	})
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) getRiskReviewRun(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid run id")
		return
	}
	run, err := pg.RiskCalendar().GetRiskReviewRun(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) cancelRiskReviewRun(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid run id")
		return
	}
	run, err := pg.RiskCalendar().CancelRiskReviewRun(r.Context(), id, riskPrincipalID(s, r))
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) rerunRiskMatchReview(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid risk match id")
		return
	}
	var body struct {
		Language  string `json:"language"`
		RulesOnly bool   `json:"rules_only"`
	}
	if !riskReviewJSONBody(w, r, &body) {
		return
	}
	store := pg.RiskCalendar()
	facts, err := store.RiskReviewFacts(r.Context(), []int64{id})
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if len(facts) == 0 {
		writeErr(w, http.StatusNotFound, "risk match not found")
		return
	}
	digest := facts[0].Digest()
	if err := store.UpdateRiskReviewFactsSnapshot(r.Context(), id, digest); err != nil {
		riskWriteDBError(w, err)
		return
	}
	cfg := s.loadRiskReviewConfig()
	var saved *db.RiskReviewSuggestion
	if rule := evaluateRiskReviewRules(facts[0]); rule != nil {
		saved, err = store.SaveRiskReviewSuggestion(r.Context(), riskRuleSuggestionInput(facts[0], digest, rule))
		if err != nil {
			riskWriteDBError(w, err)
			return
		}
	}
	var runID int64
	if cfg.aiEnabled && !body.RulesOnly {
		language := strings.TrimSpace(body.Language)
		if language == "" {
			language = cfg.language
		}
		run, err := store.CreateRiskReviewRun(r.Context(), db.RiskReviewRunInput{
			CompanyID: facts[0].CompanyID, Trigger: "manual", Mode: "ids", RequestedBy: riskPrincipalID(s, r),
			MatchIDs: []int64{id}, Language: language, RulesetVersion: db.RiskReviewRulesetVersion,
			PromptVersion: db.RiskReviewPromptVersion, Limit: 1,
		})
		if err != nil {
			riskWriteDBError(w, err)
			return
		}
		runID = run.ID
	}
	detail, err := store.GetMatch(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"match": detail.Match, "review_suggestions": detail.Suggestions,
		"rule_suggestion": saved, "run_id": runID,
	})
}

func (s *Server) acceptRiskMatchReview(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid risk match id")
		return
	}
	var body struct {
		SuggestionID     int64  `json:"suggestion_id"`
		ExpectedRevision int64  `json:"expected_revision"`
		State            string `json:"state"`
		Reason           string `json:"reason"`
	}
	if !riskReviewJSONBody(w, r, &body) {
		return
	}
	if body.SuggestionID <= 0 || body.ExpectedRevision <= 0 {
		writeErr(w, http.StatusUnprocessableEntity, "suggestion_id and expected_revision are required")
		return
	}
	result, err := pg.RiskCalendar().AcceptRiskReviewSuggestion(r.Context(), id, body.SuggestionID, body.ExpectedRevision, body.State, body.Reason, riskPrincipalID(s, r))
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) dismissRiskMatchReview(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid risk match id")
		return
	}
	var body struct {
		SuggestionID int64  `json:"suggestion_id"`
		Reason       string `json:"reason"`
	}
	if !riskReviewJSONBody(w, r, &body) {
		return
	}
	if body.SuggestionID <= 0 {
		writeErr(w, http.StatusUnprocessableEntity, "suggestion_id is required")
		return
	}
	suggestion, err := pg.RiskCalendar().DismissRiskReviewSuggestion(r.Context(), id, body.SuggestionID, riskPrincipalID(s, r), body.Reason)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "suggestion": suggestion})
}

var _ = errors.Is
