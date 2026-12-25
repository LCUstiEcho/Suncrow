package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	riskVerifyCheckHTTPFingerprint = "http_fingerprint"
	riskVerifyCheckVersionProbe    = "version_probe"
	riskVerifyCheckNucleiTech      = "nuclei_tech"
	riskVerifyCheckTLSCert         = "tls_cert"

	riskVerifyPerCheckTimeout = 15 * time.Second
	riskVerifyMaxBodyBytes    = 512 << 10
)

var riskVerifyCheckOrder = []string{
	riskVerifyCheckHTTPFingerprint,
	riskVerifyCheckVersionProbe,
	riskVerifyCheckNucleiTech,
	riskVerifyCheckTLSCert,
}

func riskVerifyCheckAllowed(check string) bool {
	for _, allowed := range riskVerifyCheckOrder {
		if check == allowed {
			return true
		}
	}
	return false
}

func normalizeRiskVerifyChecks(raw []string) ([]string, error) {
	requested := map[string]bool{}
	for _, item := range raw {
		check := strings.TrimSpace(item)
		if check == "" {
			continue
		}
		if !riskVerifyCheckAllowed(check) {
			return nil, fmt.Errorf("%w: check %q is not in the verification allowlist", db.ErrRiskReviewInvalidInput, check)
		}
		requested[check] = true
	}
	if len(requested) == 0 {
		requested[riskVerifyCheckHTTPFingerprint] = true
		requested[riskVerifyCheckVersionProbe] = true
	}
	if len(requested) == 1 && requested[riskVerifyCheckTLSCert] {
		return nil, fmt.Errorf("%w: tls_cert is informational and must be combined with an active check", db.ErrRiskReviewInvalidInput)
	}
	out := make([]string, 0, len(requested))
	for _, check := range riskVerifyCheckOrder {
		if requested[check] && len(out) < 6 {
			out = append(out, check)
		}
	}
	return out, nil
}

// createRiskVerification is POST /api/scan/risk/matches/{id}/verification.
func (s *Server) createRiskVerification(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	cfg := s.loadRiskReviewConfig()
	if !cfg.verifyEnabled {
		writeErr(w, http.StatusConflict, "risk verification is disabled")
		return
	}
	matchID, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid risk match id")
		return
	}
	var body struct {
		SuggestionID int64    `json:"suggestion_id"`
		Mode         string   `json:"mode"`
		Checks       []string `json:"checks"`
		ConfirmScope bool     `json:"confirm_scope"`
	}
	if !riskReviewJSONBody(w, r, &body) {
		return
	}
	if !body.ConfirmScope {
		writeErr(w, http.StatusUnprocessableEntity, "confirm_scope must be true")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "detect_only"
	}
	if mode != "detect_only" && mode != "template_scan" {
		writeErr(w, http.StatusUnprocessableEntity, "mode must be detect_only or template_scan")
		return
	}
	checks, err := normalizeRiskVerifyChecks(body.Checks)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if mode == "template_scan" && !containsRiskVerifyCheck(checks, riskVerifyCheckNucleiTech) {
		writeErr(w, http.StatusUnprocessableEntity, "template_scan requires the nuclei_tech check")
		return
	}
	store := pg.RiskCalendar()
	facts, err := store.RiskReviewFacts(r.Context(), []int64{matchID})
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if len(facts) == 0 {
		writeErr(w, http.StatusNotFound, "risk match not found")
		return
	}
	if !facts[0].Active {
		writeErr(w, http.StatusConflict, "risk match is not active")
		return
	}
	allowed, _, err := s.riskVerificationAuthorizationDecision(r.Context(), facts[0].CompanyID, facts[0])
	if err != nil {
		log.Printf("[risk-verify] authorization check for match %d: %v", matchID, err)
		writeErr(w, http.StatusInternalServerError, "risk verification authorization check failed")
		return
	}
	if !allowed {
		writeErr(w, http.StatusForbidden, "target is outside the active company authorization and approved scope")
		return
	}
	var suggestionID *int64
	if body.SuggestionID > 0 {
		v := body.SuggestionID
		suggestionID = &v
	}
	req, created, err := s.createRiskVerificationInternal(
		r.Context(), cfg, facts[0], suggestionID, riskPrincipalID(s, r), mode, checks,
		strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if !created {
		writeJSON(w, http.StatusOK, req)
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func containsRiskVerifyCheck(checks []string, target string) bool {
	for _, check := range checks {
		if check == target {
			return true
		}
	}
	return false
}

// createRiskVerificationInternal is shared by the manual API and the P3
// automatic verification policy. Callers must have already validated the
// target and scope confirmation semantics.
func (s *Server) createRiskVerificationInternal(
	ctx context.Context, cfg riskReviewConfig, facts db.RiskReviewFacts,
	suggestionID, requestedBy *int64, mode string, checks []string, idempotencyKey string,
) (*db.RiskVerificationRequest, bool, error) {
	store := s.m.PG().RiskCalendar()
	// Reuse an existing queued/running request for the same match before
	// enforcing the global concurrency ceiling, so retries stay idempotent.
	existing, err := store.GetActiveRiskVerificationRequestByMatch(ctx, facts.MatchID)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		return existing, false, nil
	}
	req, created, err := store.CreateRiskVerificationRequestWithResult(ctx, db.RiskVerificationRequestInput{
		MatchID: facts.MatchID, SuggestionID: suggestionID, RequestedBy: requestedBy,
		Mode: mode, Checks: checks, IdempotencyKey: idempotencyKey,
		Deadline: time.Now().UTC().Add(cfg.verifyDeadline), MaxQueued: cfg.verifyMaxQueued,
	})
	if err != nil {
		return nil, false, err
	}
	return req, created, nil
}

// runRiskAutoVerifications creates bounded, read-only verification requests for
// fresh high-signal suggestions. It requires an active company authorization
// window whose scope allows the matched host, and never re-verifies the same
// suggestion.
func (s *Server) runRiskAutoVerifications(ctx context.Context, cfg riskReviewConfig) error {
	if !cfg.verifyEnabled || !cfg.verifyAuto {
		return nil
	}
	store := s.m.PG().RiskCalendar()
	queuedCount, err := store.CountQueuedRiskVerificationRequests(ctx)
	if err != nil {
		return err
	}
	if queuedCount >= cfg.verifyMaxQueued {
		return nil
	}
	candidates, err := store.ListRiskAutoVerificationCandidates(ctx, 100)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return nil
		}
		if queuedCount >= cfg.verifyMaxQueued {
			break
		}
		existing, err := store.GetActiveRiskVerificationRequestByMatch(ctx, candidate.MatchID)
		if err != nil {
			return err
		}
		if existing != nil {
			continue
		}
		factsList, err := store.RiskReviewFacts(ctx, []int64{candidate.MatchID})
		if err != nil {
			return err
		}
		if len(factsList) == 0 || !factsList[0].Active {
			continue
		}
		allowed, err := s.riskVerificationAuthorizationAllows(ctx, candidate.CompanyID, factsList[0])
		if err != nil {
			return err
		}
		if !allowed {
			continue
		}
		suggestionID := candidate.SuggestionID
		req, created, err := s.createRiskVerificationInternal(
			ctx, cfg, factsList[0], &suggestionID, nil, "detect_only",
			riskAutoVerificationChecks(candidate.VerificationPlan), "",
		)
		if errors.Is(err, db.ErrRiskVerificationLimit) {
			break
		}
		if err != nil {
			log.Printf("[risk-review] auto verification for match %d: %v", candidate.MatchID, err)
			continue
		}
		if created {
			queuedCount++
			log.Printf("[risk-review] auto verification request %d created for match %d (suggestion %d, source %s)",
				req.ID, candidate.MatchID, candidate.SuggestionID, candidate.Source)
		}
	}
	return nil
}

func riskAutoVerificationChecks(planRaw string) []string {
	requested := map[string]bool{}
	if strings.TrimSpace(planRaw) != "" {
		var plan db.RiskReviewVerificationPlan
		if err := json.Unmarshal([]byte(planRaw), &plan); err == nil {
			for _, check := range plan.Checks {
				if riskVerifyCheckAllowed(check) {
					requested[check] = true
				}
			}
		}
	}
	if len(requested) == 0 {
		requested[riskVerifyCheckHTTPFingerprint] = true
		requested[riskVerifyCheckVersionProbe] = true
	}
	if len(requested) == 1 && requested[riskVerifyCheckTLSCert] {
		requested[riskVerifyCheckHTTPFingerprint] = true
	}
	out := make([]string, 0, len(requested))
	for _, check := range riskVerifyCheckOrder {
		if requested[check] {
			out = append(out, check)
		}
	}
	return out
}

func (s *Server) riskVerificationAuthorizationAllows(ctx context.Context, companyID int64, facts db.RiskReviewFacts) (bool, error) {
	allowed, _, err := s.riskVerificationAuthorizationDecision(ctx, companyID, facts)
	return allowed, err
}

func (s *Server) riskVerificationAuthorizationDecision(ctx context.Context, companyID int64, facts db.RiskReviewFacts) (bool, string, error) {
	if companyID <= 0 {
		return false, "company_scope_missing", nil
	}
	host := riskReviewHost(facts)
	if host == "" {
		return false, "target_unresolved", nil
	}
	// The effective target scope is the intersection of the active
	// authorization snapshot (upper bound) and the operator-approved
	// company_scope. An empty authorization snapshot falls back to the approved
	// company_scope, never to "any host". This is a company authorization rule
	// and does not involve proxy nodes.
	scopes, err := s.m.PG().CompanyAuthorizedScope(ctx, companyID)
	if errors.Is(err, db.ErrProxyAuthorizationMissing) {
		return false, "company_authorization_missing", nil
	}
	if errors.Is(err, db.ErrProxyScopeEmpty) {
		return false, "approved_scope_missing", nil
	}
	if err != nil {
		return false, "authorization_check_failed", err
	}
	if !db.ProxyScopeAllowsTarget(scopes, host) {
		return false, "target_outside_approved_scope", nil
	}
	return true, "", nil
}

// riskVerificationExecutionAllowed re-reads the live operator switches and
// authorization state. The create-time confirmation is not an execution lease:
// disabling verification, revoking the company window, moving the asset to an
// unauthorized host, or changing its company binding must stop queued/running
// work before the next probe.
func (s *Server) riskVerificationExecutionAllowed(ctx context.Context, req *db.RiskVerificationRequest) (bool, string, error) {
	if !s.loadRiskReviewConfig().verifyEnabled {
		return false, "risk_verification_disabled", nil
	}
	factsList, err := s.m.PG().RiskCalendar().RiskReviewFacts(ctx, []int64{req.MatchID})
	if err != nil {
		return false, "authorization_check_failed", err
	}
	if len(factsList) == 0 || !factsList[0].Active {
		return false, "risk_match_inactive", nil
	}
	facts := factsList[0]
	if facts.AssetRefID != req.AssetRefID {
		return false, "target_binding_changed", nil
	}
	if req.CompanyID > 0 && facts.CompanyID != req.CompanyID {
		return false, "company_binding_changed", nil
	}
	return s.riskVerificationAuthorizationDecision(ctx, facts.CompanyID, facts)
}

// spawnRiskVerificationTask creates one restricted task for a batch of
// read-only verification requests that belong to the same company and asset.
// The task is the audit/cancel container; each request still keeps its own
// observation, result and evidence write-back.
func (s *Server) spawnRiskVerificationTask(ctx context.Context, reqs []*db.RiskVerificationRequest, assetLabel string, cfg riskReviewConfig) (int64, error) {
	if len(reqs) == 0 {
		return 0, errors.New("no verification requests to dispatch")
	}
	store := s.m.PG().RiskCalendar()
	cves := make([]string, 0, len(reqs))
	seenCVE := map[string]bool{}
	checks := make([]string, 0, 6)
	seenCheck := map[string]bool{}
	ids := make([]int64, 0, len(reqs))
	for _, req := range reqs {
		ids = append(ids, req.ID)
		if cve := strings.TrimSpace(req.CVEID); cve != "" && !seenCVE[cve] {
			seenCVE[cve] = true
			cves = append(cves, cve)
		}
		for _, check := range req.Checks {
			if !seenCheck[check] {
				seenCheck[check] = true
				checks = append(checks, check)
			}
		}
	}
	name := ""
	if len(reqs) == 1 {
		cve := riskVerifyFirstNonEmpty(strings.TrimSpace(reqs[0].CVEID), "CVE")
		name = fmt.Sprintf("风险验证 · %s · %s", cve, assetLabel)
	} else {
		name = fmt.Sprintf("风险验证 · %d 个 CVE · %s", len(reqs), assetLabel)
	}
	description := fmt.Sprintf("Restricted read-only verification for %s (%s). Checks: %s.",
		riskVerifyFirstNonEmpty(strings.Join(cves, ", "), "matched risk"), reqs[0].Mode, strings.Join(checks, ", "))
	goal := fmt.Sprintf("Verify %d matched CVE(s) on one authorized asset with the server-side verification allowlist; the model has no tools in this task.", len(reqs))
	var companyIDs []int64
	if reqs[0].CompanyID > 0 {
		companyIDs = []int64{reqs[0].CompanyID}
	}
	targetGate := false
	timeout := int(cfg.verifyDeadline.Seconds()) + 60
	t, err := s.m.CreateTaskWithOptions(description, goal, db.TaskCreateOptions{
		Name: name, CompanyIDs: companyIDs, TimeoutSeconds: timeout, TaskMode: db.TaskModeRiskVerify,
		CreatedByUserID: riskPrincipalIDFromCtxValue(reqs[0].RequestedBy), TargetGate: &targetGate,
	})
	if err != nil {
		return 0, err
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || taskID <= 0 {
		return 0, fmt.Errorf("invalid verification task id %q", t.ID)
	}
	attached, err := store.AttachTaskToRiskVerificationRequests(ctx, ids, taskID)
	if err != nil {
		if won, markErr := s.m.SetTaskStatusGuarded(t.ID, "failed", "attach_request_failed"); markErr != nil {
			log.Printf("[risk-verify] task %s: failed to persist failed: %v", t.ID, markErr)
		} else if won {
			go s.reconcileConcurrency()
		}
		return taskID, err
	}
	if attached == 0 {
		if won, markErr := s.m.SetTaskStatusGuarded(t.ID, "failed", "requests_no_longer_active"); markErr != nil {
			log.Printf("[risk-verify] task %s: failed to persist failed: %v", t.ID, markErr)
		} else if won {
			go s.reconcileConcurrency()
		}
		return taskID, nil
	}
	if attached < len(ids) {
		log.Printf("[risk-verify] task %s: attached %d of %d requests; others became terminal before binding", t.ID, attached, len(ids))
	}
	s.launchTask(t, "", false)
	return taskID, nil
}

func riskPrincipalIDFromCtxValue(v *int64) *int64 {
	if v == nil {
		return nil
	}
	id := *v
	return &id
}

func riskVerifyFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (s *Server) getRiskVerification(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid verification id")
		return
	}
	req, err := pg.RiskCalendar().GetRiskVerificationRequest(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) cancelRiskVerification(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid verification id")
		return
	}
	current, err := pg.RiskCalendar().GetRiskVerificationRequest(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	req, err := pg.RiskCalendar().CancelRiskVerificationRequest(r.Context(), id, riskPrincipalID(s, r))
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if current.TaskID != nil && *current.TaskID > 0 {
		active, countErr := pg.RiskCalendar().CountActiveRiskVerificationRequestsForTask(r.Context(), *current.TaskID)
		if countErr != nil {
			log.Printf("[risk-verify] cancel task %d: count remaining requests: %v", *current.TaskID, countErr)
		} else if active == 0 {
			if won, err := s.m.SetTaskStatusGuarded(strconv.FormatInt(*current.TaskID, 10), "failed", "cancelled_by_user"); err != nil {
				log.Printf("[risk-verify] cancel task %d: %v", *current.TaskID, err)
			} else if won {
				go s.reconcileConcurrency()
			}
			s.cancelRiskVerifyTask(*current.TaskID)
		}
	}
	writeJSON(w, http.StatusOK, req)
}

// ---------------------------------------------------------------------------
// Restricted deterministic runner. It never calls an LLM or hands control to
// the planner/worker loops; targets come from the asset_ref only.
// ---------------------------------------------------------------------------

func (s *Server) startRiskVerifyTask(t *Task) {
	if t == nil || t.TaskMode != db.TaskModeRiskVerify {
		return
	}
	s.riskVerifyMu.Lock()
	if s.riskVerifyRunning == nil {
		s.riskVerifyRunning = map[string]context.CancelFunc{}
	}
	if _, running := s.riskVerifyRunning[t.ID]; running {
		s.riskVerifyMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.riskVerifyRunning[t.ID] = cancel
	s.riskVerifyMu.Unlock()
	defer func() {
		cancel()
		s.riskVerifyMu.Lock()
		delete(s.riskVerifyRunning, t.ID)
		s.riskVerifyMu.Unlock()
	}()
	s.runRiskVerifyTask(ctx, t)
}

// cancelRiskVerifyTask aborts the check currently in flight for a restricted
// verification task. The database and task status stay authoritative: the
// runner re-reads the request state before it writes any observation.
func (s *Server) cancelRiskVerifyTask(taskID int64) {
	if taskID <= 0 {
		return
	}
	s.riskVerifyMu.Lock()
	cancel := s.riskVerifyRunning[strconv.FormatInt(taskID, 10)]
	s.riskVerifyMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Server) runRiskVerifyTask(parent context.Context, t *Task) {
	if t == nil || s.m == nil || s.m.PG() == nil {
		return
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || taskID <= 0 {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	store := s.m.PG().RiskCalendar()
	reqs, err := store.ListRiskVerificationRequestsByTaskID(ctx, taskID)
	if err != nil {
		log.Printf("[risk-verify] task %s: request list failed: %v", t.ID, err)
		s.failRiskVerifyTask(t, "request_lookup_failed", err.Error())
		return
	}
	if len(reqs) == 0 {
		if !isTerminalStatus(t.lifecycleSnapshot().Status) {
			s.failRiskVerifyTask(t, "requests_no_longer_active", "no active verification requests remain for this task")
		}
		return
	}
	observedIDs := make([]int64, 0, len(reqs))
	failureCode := ""
	failureMessage := ""
	for _, req := range reqs {
		if ctx.Err() != nil || isTerminalStatus(t.lifecycleSnapshot().Status) {
			return
		}
		result := s.runRiskVerifyRequest(ctx, t, store, req)
		if result.observed {
			observedIDs = append(observedIDs, req.ID)
		}
		if result.failureCode != "" && failureCode == "" {
			failureCode = result.failureCode
			failureMessage = result.failureMessage
		}
	}
	if ctx.Err() != nil || isTerminalStatus(t.lifecycleSnapshot().Status) {
		return
	}
	if len(observedIDs) > 0 {
		s.completeRiskVerifyTask(t)
		for _, requestID := range observedIDs {
			s.reconcileRiskVerificationRequest(context.Background(), requestID)
		}
		return
	}
	if failureCode == "" {
		failureCode = s.riskVerifySkippedReason(ctx, store, reqs)
		failureMessage = "all verification requests ended before a read-only observation was written"
	}
	s.failRiskVerifyTask(t, failureCode, failureMessage)
}

type riskVerifyRequestResult struct {
	observed       bool
	failureCode    string
	failureMessage string
}

func (s *Server) runRiskVerifyRequest(
	ctx context.Context,
	t *Task,
	store *db.RiskCalendarStore,
	req *db.RiskVerificationRequest,
) riskVerifyRequestResult {
	status, err := store.RiskVerificationRequestStatus(ctx, req.ID)
	if err != nil {
		if ctx.Err() != nil {
			return riskVerifyRequestResult{}
		}
		return s.failRiskVerifyRequest(t, req, "status_lookup_failed", err.Error())
	}
	if status != "running" {
		return riskVerifyRequestResult{}
	}
	if allowed, code, message := s.riskVerificationRequestAllowed(ctx, t, req); !allowed {
		if ctx.Err() != nil {
			return riskVerifyRequestResult{}
		}
		return s.failRiskVerifyRequest(t, req, code, message)
	}
	target, err := store.GetRiskVerificationTarget(ctx, req.ID)
	if err != nil {
		if ctx.Err() != nil {
			return riskVerifyRequestResult{}
		}
		return s.failRiskVerifyRequest(t, req, "target_lookup_failed", err.Error())
	}
	targetURL, err := riskVerifyTargetURL(target)
	if err != nil {
		return s.failRiskVerifyRequest(t, req, "target_unresolved", err.Error())
	}
	checks := make([]db.RiskVerificationCheck, 0, len(target.Checks))
	fetched := false
	var probe *riskVerifyProbe
	if len(target.Checks) > 0 {
		for _, check := range target.Checks {
			if ctx.Err() != nil || isTerminalStatus(t.lifecycleSnapshot().Status) {
				return riskVerifyRequestResult{}
			}
			status, err := store.RiskVerificationRequestStatus(ctx, req.ID)
			if err != nil {
				if ctx.Err() != nil {
					return riskVerifyRequestResult{}
				}
				return s.failRiskVerifyRequest(t, req, "status_lookup_failed", err.Error())
			}
			if status != "running" {
				return riskVerifyRequestResult{}
			}
			if allowed, code, message := s.riskVerificationRequestAllowed(ctx, t, req); !allowed {
				if ctx.Err() != nil {
					return riskVerifyRequestResult{}
				}
				return s.failRiskVerifyRequest(t, req, code, message)
			}
			if check == riskVerifyCheckTLSCert {
				checks = append(checks, riskVerifyTLSCertCheck(ctx, targetURL))
				continue
			}
			if check == riskVerifyCheckNucleiTech {
				checks = append(checks, riskVerifyNucleiOutcome(ctx, check, target, targetURL))
				continue
			}
			if !fetched {
				probe = runRiskVerifyHTTPProbe(ctx, targetURL)
				fetched = true
			}
			switch check {
			case riskVerifyCheckHTTPFingerprint:
				checks = append(checks, riskVerifyFingerprintOutcome(check, target, probe))
			case riskVerifyCheckVersionProbe:
				checks = append(checks, riskVerifyVersionOutcome(check, target, probe))
			default:
				checks = append(checks, db.RiskVerificationCheck{Check: check, Outcome: "error"})
			}
		}
	}
	if ctx.Err() != nil || isTerminalStatus(t.lifecycleSnapshot().Status) {
		return riskVerifyRequestResult{}
	}
	status, err = store.RiskVerificationRequestStatus(ctx, req.ID)
	if err != nil {
		if ctx.Err() != nil {
			return riskVerifyRequestResult{}
		}
		return s.failRiskVerifyRequest(t, req, "status_lookup_failed", err.Error())
	}
	if status != "running" {
		return riskVerifyRequestResult{}
	}
	summary := buildRiskVerifySummary(checks)
	observationID, err := store.UpsertRiskVerificationObservation(ctx, req.ID, map[string]any{
		"checks": checks, "summary": summary,
	})
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, db.ErrRiskVerificationState) {
			return riskVerifyRequestResult{}
		}
		return s.failRiskVerifyRequest(t, req, "observation_write_failed", err.Error())
	}
	s.recordRiskVerifySuccess(req, target, observationID)
	s.engine.emitActivity(t, db.Activity{Worker: "risk-verify", Kind: "result", Summary: truncateActivityText(summary, 500), Detail: summary})
	return riskVerifyRequestResult{observed: true}
}

func (s *Server) riskVerificationRequestAllowed(ctx context.Context, t *Task, req *db.RiskVerificationRequest) (bool, string, string) {
	allowed, code, err := s.riskVerificationExecutionAllowed(ctx, req)
	if err == nil && allowed {
		return true, "", ""
	}
	message := "verification is no longer authorized: " + code
	if err != nil {
		if code == "" {
			code = "authorization_check_failed"
		}
		message = "verification authorization check failed: " + err.Error()
	}
	log.Printf("[risk-verify] task %s request %d stopped: %s", t.ID, req.ID, message)
	return false, code, message
}

func (s *Server) failRiskVerifyRequest(t *Task, req *db.RiskVerificationRequest, code, message string) riskVerifyRequestResult {
	if code == "" {
		code = "tool_error"
	}
	log.Printf("[risk-verify] task %s request %d failed (%s): %s", t.ID, req.ID, code, message)
	if err := s.m.PG().RiskCalendar().FailRiskVerificationRequest(context.Background(), req.ID, code, message); err != nil {
		log.Printf("[risk-verify] task %s request %d: persist failure: %v", t.ID, req.ID, err)
	}
	s.recordRiskVerifyFailure(context.Background(), req, code, message)
	s.engine.emitActivity(t, db.Activity{
		Worker: "risk-verify", Kind: "result", IsError: true,
		Summary: truncateActivityText(code, 500),
		Detail:  truncateActivityText(message, 2000),
	})
	return riskVerifyRequestResult{failureCode: code, failureMessage: message}
}

func (s *Server) riskVerifySkippedReason(ctx context.Context, store *db.RiskCalendarStore, reqs []*db.RiskVerificationRequest) string {
	for _, req := range reqs {
		current, err := store.GetRiskVerificationRequest(ctx, req.ID)
		if err != nil {
			continue
		}
		if current.ErrorCode != "" {
			return current.ErrorCode
		}
	}
	return "verification_not_executed"
}

func (s *Server) completeRiskVerifyTask(t *Task) {
	if won, err := s.m.SetTaskStatusGuarded(t.ID, "done", ""); err != nil {
		log.Printf("[risk-verify] task %s: failed to persist done: %v", t.ID, err)
	} else if won {
		go s.reconcileConcurrency()
	}
}

func (s *Server) failRiskVerifyTask(t *Task, code, message string) {
	s.engine.emitActivity(t, db.Activity{Worker: "risk-verify", Kind: "result", IsError: true, Summary: code, Detail: message})
	if won, err := s.m.SetTaskStatusGuarded(t.ID, "failed", code); err != nil {
		log.Printf("[risk-verify] task %s: failed to persist failed: %v", t.ID, err)
	} else if won {
		go s.reconcileConcurrency()
	}
}

type riskVerifyProbe struct {
	Err        error
	StatusCode int
	Status     string
	Headers    http.Header
	Body       string
	Title      string
	Server     string
}

func riskVerifyTargetURL(target *db.RiskVerificationTarget) (string, error) {
	if raw := strings.TrimSpace(target.URL); raw != "" {
		parsed, err := url.Parse(raw)
		if err == nil && parsed.Hostname() != "" && (parsed.Scheme == "http" || parsed.Scheme == "https") {
			return parsed.String(), nil
		}
	}
	host := strings.TrimSpace(target.IP)
	if host == "" {
		return "", errors.New("the matched asset has no resolvable URL, host or IP")
	}
	port := target.Port
	if port <= 0 {
		port = 80
	}
	scheme := "http"
	if port == 443 || port == 8443 {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, strconv.Itoa(port))), nil
}

func riskVerifyHTTPClient(host string) *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second, Control: riskVerifyDialControl}
	transport := &http.Transport{
		// Dial the validated target directly. With an ambient proxy Go hands
		// the proxy address to DialContext, so Control would check the proxy
		// instead of the target and the proxy would resolve the hostname.
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // read-only fingerprint of an authorized asset
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	return &http.Client{
		Timeout:   riskVerifyPerCheckTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if !strings.EqualFold(req.URL.Hostname(), host) {
				return errors.New("redirect left the matched asset host")
			}
			return nil
		},
	}
}

// riskVerifyDialControl keeps server-side verification away from loopback,
// link-local (including cloud metadata) and multicast destinations. Private
// RFC1918/CGNAT ranges stay allowed because they are normal enterprise assets.
func riskVerifyDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("verification target resolved to an invalid address")
	}
	if !riskVerifyIPAllowed(ip) {
		return fmt.Errorf("verification target address %s is not allowed", ip.String())
	}
	return nil
}

func riskVerifyIPAllowed(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	return true
}

func riskVerifyResolvedIPs(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
	if literal := net.ParseIP(host); literal != nil {
		if !riskVerifyIPAllowed(literal) {
			return nil, fmt.Errorf("verification target address %s is not allowed", literal.String())
		}
		return []net.IP{literal}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("verification target did not resolve")
	}
	out := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		if !riskVerifyIPAllowed(addr.IP) {
			return nil, fmt.Errorf("verification target address %s is not allowed", addr.IP.String())
		}
		out = append(out, addr.IP)
	}
	return out, nil
}

func runRiskVerifyHTTPProbe(ctx context.Context, targetURL string) *riskVerifyProbe {
	parsed, err := url.Parse(targetURL)
	if err != nil {
		return &riskVerifyProbe{Err: err}
	}
	client := riskVerifyHTTPClient(parsed.Hostname())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return &riskVerifyProbe{Err: err}
	}
	req.Header.Set("User-Agent", "Suncrow-RiskVerify/1.0 (read-only)")
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return &riskVerifyProbe{Err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, riskVerifyMaxBodyBytes))
	if err != nil && len(body) == 0 {
		return &riskVerifyProbe{Err: err, StatusCode: resp.StatusCode, Status: resp.Status, Headers: resp.Header}
	}
	return &riskVerifyProbe{
		StatusCode: resp.StatusCode, Status: resp.Status, Headers: resp.Header,
		Body: strings.ToLower(string(body)), Title: extractHTMLTitle(string(body)),
		Server: resp.Header.Get("Server"),
	}
}

func extractHTMLTitle(body string) string {
	lower := strings.ToLower(body)
	start := strings.Index(lower, "<title")
	if start < 0 {
		return ""
	}
	open := strings.Index(lower[start:], ">")
	if open < 0 {
		return ""
	}
	rest := body[start+open+1:]
	end := strings.Index(strings.ToLower(rest), "</title>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func riskVerifyProbeText(probe *riskVerifyProbe) string {
	if probe == nil {
		return ""
	}
	var builder strings.Builder
	builder.WriteString(strings.ToLower(probe.Status))
	builder.WriteString("\n")
	for key, values := range probe.Headers {
		builder.WriteString(strings.ToLower(key))
		builder.WriteString(": ")
		builder.WriteString(strings.ToLower(strings.Join(values, " ")))
		builder.WriteString("\n")
	}
	builder.WriteString(strings.ToLower(probe.Title))
	builder.WriteString("\n")
	builder.WriteString(probe.Body)
	return builder.String()
}

func riskVerifyProductTokens(target *db.RiskVerificationTarget) []string {
	seen := map[string]bool{}
	out := []string{}
	var add func(string)
	add = func(raw string) {
		token := strings.ToLower(strings.TrimSpace(raw))
		if len(token) < 3 || seen[token] {
			return
		}
		seen[token] = true
		out = append(out, token)
		if fields := strings.Fields(token); len(fields) > 1 {
			add(fields[0])
		}
	}
	add(target.CVEProduct)
	add(target.ServiceProduct)
	return out
}

func riskVerifyVersionToken(target *db.RiskVerificationTarget) string {
	return strings.ToLower(strings.TrimSpace(target.ServiceVersion))
}

func riskVerifyCheckOutcome(check string, outcome string, details map[string]any) db.RiskVerificationCheck {
	raw, _ := json.Marshal(details)
	return db.RiskVerificationCheck{Check: check, Outcome: outcome, Details: raw}
}

func riskVerifyFingerprintOutcome(check string, target *db.RiskVerificationTarget, probe *riskVerifyProbe) db.RiskVerificationCheck {
	if probe == nil || probe.Err != nil {
		return riskVerifyCheckOutcome(check, "unreachable", map[string]any{"error": riskVerifyErrCategory(probe)})
	}
	text := riskVerifyProbeText(probe)
	products := riskVerifyProductTokens(target)
	productMatched := false
	for _, token := range products {
		if strings.Contains(text, token) {
			productMatched = true
			break
		}
	}
	version := riskVerifyVersionToken(target)
	versionMatched := version != "" && strings.Contains(text, version)
	details := map[string]any{
		"status": probe.StatusCode, "server": truncateRunesLocal(probe.Server, 120),
		"product_matched": productMatched, "version_matched": versionMatched,
	}
	if productMatched && (version == "" || versionMatched) {
		return riskVerifyCheckOutcome(check, "matched_present", details)
	}
	if probe.StatusCode == http.StatusUnauthorized || probe.StatusCode == http.StatusForbidden ||
		probe.StatusCode == http.StatusTooManyRequests {
		return riskVerifyCheckOutcome(check, "blocked", details)
	}
	return riskVerifyCheckOutcome(check, "no_match", details)
}

func riskVerifyVersionOutcome(check string, target *db.RiskVerificationTarget, probe *riskVerifyProbe) db.RiskVerificationCheck {
	if probe == nil || probe.Err != nil {
		return riskVerifyCheckOutcome(check, "unreachable", map[string]any{"error": riskVerifyErrCategory(probe)})
	}
	version := riskVerifyVersionToken(target)
	if version == "" {
		return riskVerifyCheckOutcome(check, "no_match", map[string]any{"reason": "asset has no recorded version to probe"})
	}
	matched := strings.Contains(riskVerifyProbeText(probe), version)
	details := map[string]any{"status": probe.StatusCode, "version_matched": matched}
	if matched {
		return riskVerifyCheckOutcome(check, "matched_present", details)
	}
	return riskVerifyCheckOutcome(check, "no_match", details)
}

func riskVerifyErrCategory(probe *riskVerifyProbe) string {
	if probe == nil || probe.Err == nil {
		return ""
	}
	err := probe.Err
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "redirect"):
		return "redirect_rejected"
	case strings.Contains(message, "certificate"), strings.Contains(message, "tls"):
		return "tls_error"
	case strings.Contains(message, "connection refused"):
		return "connection_refused"
	case strings.Contains(message, "no such host"):
		return "dns_error"
	}
	return "request_error"
}

func riskVerifyTLSCertCheck(ctx context.Context, targetURL string) db.RiskVerificationCheck {
	parsed, err := url.Parse(targetURL)
	if err != nil || parsed.Scheme != "https" {
		return riskVerifyCheckOutcome(riskVerifyCheckTLSCert, "error", map[string]any{"reason": "target is not https"})
	}
	host := parsed.Hostname()
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second, Control: riskVerifyDialControl}
	tlsDialer := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{InsecureSkipVerify: true, ServerName: host}} //nolint:gosec
	conn, err := tlsDialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return riskVerifyCheckOutcome(riskVerifyCheckTLSCert, "unreachable", map[string]any{"error": err.Error()})
	}
	defer conn.Close()
	state := conn.(*tls.Conn).ConnectionState()
	details := map[string]any{"version": tlsVersionName(state.Version)}
	if len(state.PeerCertificates) > 0 {
		cert := state.PeerCertificates[0]
		details["subject"] = cert.Subject.CommonName
		details["issuer"] = cert.Issuer.CommonName
		details["not_after"] = cert.NotAfter.UTC().Format(time.RFC3339)
		details["dns_names"] = cert.DNSNames
	}
	return riskVerifyCheckOutcome(riskVerifyCheckTLSCert, "no_match", details)
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS10:
		return "TLS1.0"
	case tls.VersionTLS11:
		return "TLS1.1"
	case tls.VersionTLS12:
		return "TLS1.2"
	case tls.VersionTLS13:
		return "TLS1.3"
	}
	return fmt.Sprintf("0x%x", v)
}

// ---------------------------------------------------------------------------
// nuclei technology detection: a fixed, server-owned allowlist of read-only
// technology/version templates. User or model supplied template paths are
// never accepted.
// ---------------------------------------------------------------------------

type riskVerifyNucleiTemplate struct {
	Path     string
	Keywords []string
}

var riskVerifyNucleiTemplateRoot = "/opt/nuclei-templates"

var riskVerifyNucleiTemplates = []riskVerifyNucleiTemplate{
	{"http/technologies/nginx/nginx-version.yaml", []string{"nginx"}},
	{"http/technologies/apache/apache-detect.yaml", []string{"apache"}},
	{"http/technologies/apache/tomcat-detect.yaml", []string{"tomcat"}},
	{"http/technologies/microsoft/microsoft-iis-version.yaml", []string{"iis", "internet information"}},
	{"http/technologies/microsoft/ms-exchange-server.yaml", []string{"exchange"}},
	{"http/technologies/microsoft/microsoft-sharepoint-detect.yaml", []string{"sharepoint"}},
	{"http/technologies/wordpress-detect.yaml", []string{"wordpress"}},
	{"http/technologies/drupal-detect.yaml", []string{"drupal"}},
	{"http/technologies/joomla-detect.yaml", []string{"joomla"}},
	{"http/technologies/jenkins-detect.yaml", []string{"jenkins"}},
	{"http/technologies/jira-detect.yaml", []string{"jira"}},
	{"http/technologies/confluence-detect.yaml", []string{"confluence"}},
	{"http/technologies/spring-detect.yaml", []string{"spring"}},
	{"http/technologies/springboot-actuator.yaml", []string{"spring", "actuator"}},
	{"http/technologies/php-detect.yaml", []string{"php"}},
	{"http/technologies/django-detect.yaml", []string{"django"}},
	{"http/technologies/flask-detect.yaml", []string{"flask"}},
	{"http/technologies/weblogic-detect.yaml", []string{"weblogic"}},
	{"http/technologies/jboss-detect.yaml", []string{"jboss"}},
	{"http/technologies/harbor-detect.yaml", []string{"harbor"}},
	{"http/technologies/gitea-detect.yaml", []string{"gitea"}},
	{"http/technologies/nextcloud-detect.yaml", []string{"nextcloud"}},
	{"http/technologies/adfs-detect.yaml", []string{"adfs", "active directory federation"}},
	{"http/technologies/citrix-hypervisor-page.yaml", []string{"citrix"}},
	{"http/technologies/vmware/vmware-detect.yaml", []string{"vmware"}},
	{"http/technologies/proxmox-backup-server-detect.yaml", []string{"proxmox"}},
	{"http/technologies/kubernetes/kubernetes-version.yaml", []string{"kubernetes", "k8s"}},
	{"http/technologies/nexus-detect.yaml", []string{"nexus"}},
}

var riskVerifyNucleiFallbackTemplates = []string{
	"http/technologies/nginx/nginx-version.yaml",
	"http/technologies/apache/apache-detect.yaml",
	"http/technologies/microsoft/microsoft-iis-version.yaml",
	"http/technologies/php-detect.yaml",
}

func riskVerifyNucleiTemplateFile(relative string) (string, bool) {
	relative = filepath.Clean(strings.TrimSpace(relative))
	if relative == "" || relative == "." || filepath.IsAbs(relative) || strings.HasPrefix(relative, "..") {
		return "", false
	}
	root := filepath.Clean(riskVerifyNucleiTemplateRoot)
	full := filepath.Join(root, relative)
	rel, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return "", false
	}
	return full, true
}

func riskVerifyNucleiTemplateFiles(target *db.RiskVerificationTarget) []string {
	hay := strings.ToLower(strings.Join([]string{
		target.CVEProduct, target.ServiceProduct, target.WebServer, target.AppName,
		target.ServiceName, strings.Join(target.Technologies, " "),
	}, " "))
	out := make([]string, 0, 6)
	seen := map[string]bool{}
	add := func(relative string) {
		if len(out) >= 6 || seen[relative] {
			return
		}
		if full, ok := riskVerifyNucleiTemplateFile(relative); ok {
			seen[relative] = true
			out = append(out, full)
		}
	}
	for _, tpl := range riskVerifyNucleiTemplates {
		if len(out) >= 6 {
			break
		}
		for _, keyword := range tpl.Keywords {
			if keyword != "" && strings.Contains(hay, keyword) {
				add(tpl.Path)
				break
			}
		}
	}
	if len(out) == 0 {
		for _, relative := range riskVerifyNucleiFallbackTemplates {
			add(relative)
		}
	}
	return out
}

func riskVerifyNucleiEnv() []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	home := os.TempDir()
	env := []string{
		"PATH=" + path,
		"HOME=" + home,
		"TMPDIR=" + home,
		"XDG_CONFIG_HOME=" + home,
		"XDG_CACHE_HOME=" + home,
		"LANG=C",
		"LC_ALL=C",
	}
	for _, key := range []string{
		"SSL_CERT_FILE", "SSL_CERT_DIR",
		"NUCLEI_TEMPLATES_DIR", "DISABLE_NUCLEI_TEMPLATES_PUBLIC_DOWNLOAD",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
		"http_proxy", "https_proxy", "no_proxy", "all_proxy",
	} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func riskVerifyNucleiOutcome(ctx context.Context, check string, target *db.RiskVerificationTarget, targetURL string) db.RiskVerificationCheck {
	parsed, err := url.Parse(targetURL)
	if err != nil || parsed.Hostname() == "" {
		return riskVerifyCheckOutcome(check, "error", map[string]any{"reason": "target_unresolved"})
	}
	resolved, err := riskVerifyResolvedIPs(ctx, parsed.Hostname())
	if err != nil {
		return riskVerifyCheckOutcome(check, "error", map[string]any{
			"reason": "target_address_not_allowed", "error": riskVerifyErrCategory(&riskVerifyProbe{Err: err}),
		})
	}
	pinnedURL, hostHeader, sni, err := riskVerifyNucleiPinnedTarget(targetURL, resolved[0])
	if err != nil {
		return riskVerifyCheckOutcome(check, "error", map[string]any{"reason": "target_unresolved"})
	}
	templates := riskVerifyNucleiTemplateFiles(target)
	if len(templates) == 0 {
		return riskVerifyCheckOutcome(check, "error", map[string]any{"reason": "no_allowlisted_template"})
	}
	binary, err := exec.LookPath("nuclei")
	if err != nil {
		return riskVerifyCheckOutcome(check, "error", map[string]any{"reason": "nuclei_unavailable"})
	}
	runCtx, cancel := context.WithTimeout(ctx, riskVerifyPerCheckTimeout)
	defer cancel()
	args := []string{
		"-u", pinnedURL, "-jsonl", "-silent", "-no-color",
		"-no-interactsh", "-disable-update-check", "-disable-redirects",
		"-timeout", "10", "-retries", "1", "-rate-limit", "5", "-concurrency", "1",
	}
	if net.ParseIP(parsed.Hostname()) == nil {
		args = append(args, "-H", "Host: "+hostHeader)
		if sni != "" {
			args = append(args, "-sni", sni)
		}
	}
	for _, template := range templates {
		args = append(args, "-t", template)
	}
	cmd := exec.CommandContext(runCtx, binary, args...)
	cmd.Env = riskVerifyNucleiEnv()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	runErr := cmd.Run()
	matchedTemplates := []string{}
	matchCount := 0
	seenTemplate := map[string]bool{}
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event struct {
			TemplateID string `json:"template-id"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		matchCount++
		id := strings.TrimSpace(event.TemplateID)
		if id != "" && !seenTemplate[id] && len(matchedTemplates) < 20 {
			seenTemplate[id] = true
			matchedTemplates = append(matchedTemplates, id)
		}
	}
	if matchCount > 0 {
		return riskVerifyCheckOutcome(check, "matched_present", map[string]any{
			"templates_checked": len(templates),
			"match_count":       matchCount,
			"template_ids":      matchedTemplates,
		})
	}
	if runCtx.Err() == context.DeadlineExceeded {
		return riskVerifyCheckOutcome(check, "error", map[string]any{"reason": "timeout"})
	}
	if runErr != nil {
		return riskVerifyCheckOutcome(check, "error", map[string]any{"reason": "nuclei_failed"})
	}
	return riskVerifyCheckOutcome(check, "no_match", map[string]any{
		"templates_checked": len(templates),
		"match_count":       0,
	})
}

// riskVerifyNucleiPinnedTarget returns a URL whose host is the already
// validated IP. Host/SNI stay on the asset hostname so virtual hosting and TLS
// still work while nuclei cannot resolve the name a second time.
func riskVerifyNucleiPinnedTarget(targetURL string, ip net.IP) (string, string, string, error) {
	if ip == nil {
		return "", "", "", errors.New("verification target resolved to an invalid address")
	}
	parsed, err := url.Parse(targetURL)
	if err != nil || parsed.Hostname() == "" {
		return "", "", "", errors.New("verification target URL is invalid")
	}
	pinned := *parsed
	if port := parsed.Port(); port != "" {
		pinned.Host = net.JoinHostPort(ip.String(), port)
	} else if ip.To4() == nil {
		pinned.Host = "[" + ip.String() + "]"
	} else {
		pinned.Host = ip.String()
	}
	sni := ""
	if parsed.Scheme == "https" {
		sni = parsed.Hostname()
	}
	return pinned.String(), parsed.Host, sni, nil
}

func buildRiskVerifySummary(checks []db.RiskVerificationCheck) string {
	if len(checks) == 0 {
		return "no checks executed"
	}
	parts := make([]string, 0, len(checks))
	for _, check := range checks {
		parts = append(parts, check.Check+"="+check.Outcome)
	}
	return truncateRunesLocal(strings.Join(parts, "; "), 1000)
}

// ---------------------------------------------------------------------------
// Reconciler: terminal task status → request completion / failure → evidence.
// ---------------------------------------------------------------------------

type riskVerificationReaper struct{ s *Server }

func newRiskVerificationReaper(s *Server) *riskVerificationReaper {
	return &riskVerificationReaper{s: s}
}

func (r *riskVerificationReaper) Run(ctx context.Context) {
	if r.s == nil || r.s.m == nil || r.s.m.PG() == nil {
		return
	}
	ticker := time.NewTicker(riskReviewReaperTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		r.sweep(ctx)
	}
}

func (r *riskVerificationReaper) sweep(ctx context.Context) {
	store := r.s.m.PG().RiskCalendar()
	expired, err := store.ExpireRiskVerificationRequests(ctx)
	if err != nil {
		log.Printf("[risk-verify] expire: %v", err)
	} else {
		seenTasks := map[int64]bool{}
		for _, ref := range expired {
			if ref.TaskID <= 0 || seenTasks[ref.TaskID] {
				continue
			}
			seenTasks[ref.TaskID] = true
			active, countErr := store.CountActiveRiskVerificationRequestsForTask(ctx, ref.TaskID)
			if countErr != nil {
				log.Printf("[risk-verify] check expired task %d: %v", ref.TaskID, countErr)
				continue
			}
			if active > 0 {
				continue
			}
			r.s.markRiskVerifyTaskTerminal(ref.TaskID, "failed", "deadline_exceeded")
		}
	}
	expiredPOC, err := store.ExpireRiskValidationJobs(ctx)
	if err != nil {
		log.Printf("[risk-verify] expire POC: %v", err)
	} else {
		cancelledScanJobs := map[int64]bool{}
		for _, ref := range expiredPOC {
			if ref.ScanJobID <= 0 || cancelledScanJobs[ref.ScanJobID] {
				continue
			}
			active, countErr := store.CountActiveRiskValidationJobsForScanJob(ctx, ref.ScanJobID)
			if countErr != nil {
				log.Printf("[risk-verify] check expired POC scan job %d: %v", ref.ScanJobID, countErr)
				continue
			}
			if active > 0 {
				continue
			}
			cancelledScanJobs[ref.ScanJobID] = true
			if err := r.s.m.PG().Scans().CancelScanJob(ref.ScanJobID); err != nil && !errors.Is(err, db.ErrScanJobState) {
				log.Printf("[risk-verify] cancel expired POC scan job %d: %v", ref.ScanJobID, err)
			}
		}
	}
	terminal, err := store.ListRiskVerificationTerminalTasks(ctx)
	if err != nil {
		log.Printf("[risk-verify] terminal list: %v", err)
	} else {
		seenTasks := map[int64]bool{}
		for _, item := range terminal {
			if !seenTasks[item.TaskID] {
				seenTasks[item.TaskID] = true
				r.s.cancelRiskVerifyTask(item.TaskID)
			}
			r.s.reconcileRiskVerificationRequest(ctx, item.RequestID)
		}
	}
	validationStates, err := store.ListRiskValidationScanStates(ctx)
	if err != nil {
		log.Printf("[risk-verify] POC terminal list: %v", err)
	} else {
		for _, item := range validationStates {
			r.s.reconcileRiskValidationJob(ctx, item.ValidationID)
		}
	}
	cfg := r.s.loadRiskReviewConfig()
	if _, err := store.RequeueOrphanedRiskVerificationRequests(ctx); err != nil {
		log.Printf("[risk-verify] recover read-only dispatches: %v", err)
	}
	if _, err := store.RequeueOrphanedRiskValidationJobs(ctx); err != nil {
		log.Printf("[risk-verify] recover POC dispatches: %v", err)
	}
	if err := r.s.dispatchRiskVerifications(ctx, cfg); err != nil {
		log.Printf("[risk-verify] dispatch read-only: %v", err)
	}
	if err := r.s.dispatchRiskValidationJobs(ctx, cfg); err != nil {
		log.Printf("[risk-verify] dispatch POC: %v", err)
	}
}

func (s *Server) markRiskVerifyTaskTerminal(taskID int64, status, reason string) {
	if taskID <= 0 {
		return
	}
	if won, err := s.m.SetTaskStatusGuarded(strconv.FormatInt(taskID, 10), status, reason); err != nil {
		log.Printf("[risk-verify] task %d terminal %s: %v", taskID, status, err)
	} else if won {
		go s.reconcileConcurrency()
	}
	s.cancelRiskVerifyTask(taskID)
}

func (s *Server) reconcileRiskVerificationRequest(ctx context.Context, requestID int64) {
	if s == nil || s.m == nil || s.m.PG() == nil {
		return
	}
	store := s.m.PG().RiskCalendar()
	req, err := store.GetRiskVerificationRequest(ctx, requestID)
	if err != nil {
		return
	}
	if req.Status != "running" || req.TaskID == nil || *req.TaskID <= 0 {
		return
	}
	t, ok := s.m.Task(strconv.FormatInt(*req.TaskID, 10))
	if !ok {
		return
	}
	taskStatus := t.lifecycleSnapshot().Status
	if !isTerminalStatus(taskStatus) {
		return
	}
	if taskStatus != "done" {
		code := "task_failed"
		if taskStatus == "timeout" {
			code = "task_timeout"
		}
		_ = store.FailRiskVerificationRequest(ctx, req.ID, code, "verification task ended with status "+taskStatus)
		s.recordRiskVerifyFailure(ctx, req, code, "verification task ended with status "+taskStatus)
		return
	}
	obs, err := store.GetRiskVerificationObservation(ctx, req.ID)
	if err != nil {
		_ = store.FailRiskVerificationRequest(ctx, req.ID, "no_valid_observation", "no aggregated verification observation was written")
		s.recordRiskVerifyFailure(ctx, req, "no_valid_observation", "no aggregated verification observation was written")
		return
	}
	result, level, err := db.AggregateRiskVerificationObservation(obs.Evidence)
	if err != nil {
		_ = store.FailRiskVerificationRequest(ctx, req.ID, "no_valid_observation", err.Error())
		s.recordRiskVerifyFailure(ctx, req, "no_valid_observation", err.Error())
		return
	}
	var ev db.RiskVerificationObservationEvidence
	_ = json.Unmarshal(obs.Evidence, &ev)
	note := truncateRunesLocal(strings.TrimSpace(ev.Summary), 1000)
	if _, err := store.CompleteRiskVerificationRequest(ctx, req.ID, result, level, obs.ID, nil, note); err != nil {
		if !errors.Is(err, db.ErrRiskVerificationState) {
			log.Printf("[risk-verify] complete request %d: %v", req.ID, err)
		}
		return
	}
	if _, changed, err := store.ApplyRiskVerificationEvidence(ctx, req.ID); err != nil {
		log.Printf("[risk-verify] apply evidence request %d: %v", req.ID, err)
	} else if changed {
		log.Printf("[risk-verify] request %d updated evidence for match %d", req.ID, req.MatchID)
	}
}
