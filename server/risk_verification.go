package server

import (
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
	riskVerifyCheckTLSCert,
}

func normalizeRiskVerifyChecks(raw []string) ([]string, error) {
	requested := map[string]bool{}
	for _, item := range raw {
		check := strings.TrimSpace(item)
		if check == "" {
			continue
		}
		found := false
		for _, allowed := range riskVerifyCheckOrder {
			if check == allowed {
				found = true
				break
			}
		}
		if !found {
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
	cfg := loadRiskReviewConfig()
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
	if mode != "detect_only" {
		writeErr(w, http.StatusUnprocessableEntity, "mode must be detect_only; template_scan is not enabled in this release")
		return
	}
	checks, err := normalizeRiskVerifyChecks(body.Checks)
	if err != nil {
		riskWriteDBError(w, err)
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
	var suggestionID *int64
	if body.SuggestionID > 0 {
		v := body.SuggestionID
		suggestionID = &v
	}
	// Reuse an existing queued/running request for the same match before
	// enforcing the global concurrency ceiling, so retries stay idempotent.
	if existing, err := store.GetActiveRiskVerificationRequestByMatch(r.Context(), matchID); err != nil {
		riskWriteDBError(w, err)
		return
	} else if existing != nil {
		writeJSON(w, http.StatusOK, existing)
		return
	}
	activeCount, err := store.CountActiveRiskVerificationRequests(r.Context())
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if activeCount >= cfg.verifyMaxRunning {
		writeErr(w, http.StatusConflict, "verification concurrency limit reached")
		return
	}
	req, err := store.CreateRiskVerificationRequest(r.Context(), db.RiskVerificationRequestInput{
		MatchID: matchID, SuggestionID: suggestionID, RequestedBy: riskPrincipalID(s, r),
		Mode: mode, Checks: checks, IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		Deadline: time.Now().UTC().Add(cfg.verifyDeadline), MaxActive: cfg.verifyMaxRunning,
	})
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if req.TaskID != nil {
		writeJSON(w, http.StatusOK, req)
		return
	}
	taskID, err := s.spawnRiskVerificationTask(r.Context(), req, facts[0], cfg)
	if err != nil {
		_ = store.FailRiskVerificationRequest(r.Context(), req.ID, "task_create_failed", err.Error())
		writeErr(w, http.StatusInternalServerError, "failed to create verification task: "+err.Error())
		return
	}
	req, err = store.GetRiskVerificationRequest(r.Context(), req.ID)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, req)
	_ = taskID
}

func (s *Server) spawnRiskVerificationTask(ctx context.Context, req *db.RiskVerificationRequest, facts db.RiskReviewFacts, cfg riskReviewConfig) (int64, error) {
	store := s.m.PG().RiskCalendar()
	name := fmt.Sprintf("风险验证 · %s · %s", facts.CVEID, riskVerifyFirstNonEmpty(facts.DisplayName, facts.AssetURL, facts.AssetIP))
	description := fmt.Sprintf("Restricted read-only verification for %s (%s). Checks: %s.",
		facts.CVEID, req.Mode, strings.Join(req.Checks, ", "))
	goal := fmt.Sprintf("Verify CVE %s on the single matched asset with the server-side verification allowlist; the model has no tools in this task.", facts.CVEID)
	var companyIDs []int64
	if req.CompanyID > 0 {
		companyIDs = []int64{req.CompanyID}
	}
	targetGate := false
	timeout := int(cfg.verifyDeadline.Seconds()) + 60
	t, err := s.m.CreateTaskWithOptions(description, goal, db.TaskCreateOptions{
		Name: name, CompanyIDs: companyIDs, TimeoutSeconds: timeout, TaskMode: db.TaskModeRiskVerify,
		CreatedByUserID: riskPrincipalIDFromCtxValue(req.RequestedBy), TargetGate: &targetGate,
	})
	if err != nil {
		return 0, err
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || taskID <= 0 {
		return 0, fmt.Errorf("invalid verification task id %q", t.ID)
	}
	if err := store.AttachTaskToRiskVerificationRequest(ctx, req.ID, taskID); err != nil {
		return taskID, err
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
		if won, err := s.m.SetTaskStatusGuarded(strconv.FormatInt(*current.TaskID, 10), "failed", "cancelled_by_user"); err != nil {
			log.Printf("[risk-verify] cancel task %d: %v", *current.TaskID, err)
		} else if won {
			go s.reconcileConcurrency()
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
		s.riskVerifyRunning = map[string]bool{}
	}
	if s.riskVerifyRunning[t.ID] {
		s.riskVerifyMu.Unlock()
		return
	}
	s.riskVerifyRunning[t.ID] = true
	s.riskVerifyMu.Unlock()
	defer func() {
		s.riskVerifyMu.Lock()
		delete(s.riskVerifyRunning, t.ID)
		s.riskVerifyMu.Unlock()
	}()
	s.runRiskVerifyTask(s.ctx, t)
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
	req, err := store.GetRiskVerificationRequestByTaskID(ctx, taskID)
	if err != nil {
		log.Printf("[risk-verify] task %s: request lookup failed: %v", t.ID, err)
		s.failRiskVerifyTask(t, "request_lookup_failed", err.Error())
		return
	}
	if req.Status != "queued" && req.Status != "running" {
		return
	}
	target, err := store.GetRiskVerificationTarget(ctx, req.ID)
	if err != nil {
		s.failRiskVerifyTask(t, "target_lookup_failed", err.Error())
		_ = store.FailRiskVerificationRequest(context.Background(), req.ID, "tool_error", "target lookup failed")
		return
	}
	targetURL, err := riskVerifyTargetURL(target)
	if err != nil {
		_ = store.FailRiskVerificationRequest(context.Background(), req.ID, "tool_error", err.Error())
		s.failRiskVerifyTask(t, "target_unresolved", err.Error())
		return
	}
	checks := make([]db.RiskVerificationCheck, 0, len(target.Checks))
	fetched := false
	var probe *riskVerifyProbe
	if len(target.Checks) > 0 {
		for _, check := range target.Checks {
			status, err := store.RiskVerificationRequestStatus(ctx, req.ID)
			if err != nil || status != "running" {
				return
			}
			if check == riskVerifyCheckTLSCert {
				checks = append(checks, riskVerifyTLSCertCheck(ctx, targetURL))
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
	if status, err := store.RiskVerificationRequestStatus(ctx, req.ID); err != nil || status != "running" {
		return
	}
	summary := buildRiskVerifySummary(checks)
	evidence := db.RiskVerificationObservationEvidence{Checks: checks, Summary: summary}
	if _, err := store.UpsertRiskVerificationObservation(ctx, req.ID, map[string]any{
		"checks": checks, "summary": summary,
	}); err != nil {
		if errors.Is(err, db.ErrRiskVerificationState) {
			return
		}
		s.failRiskVerifyTask(t, "observation_write_failed", err.Error())
		_ = store.FailRiskVerificationRequest(context.Background(), req.ID, "tool_error", err.Error())
		return
	}
	_ = evidence
	s.engine.emitActivity(t, db.Activity{Worker: "risk-verify", Kind: "result", Summary: truncateActivityText(summary, 500), Detail: summary})
	if won, err := s.m.SetTaskStatusGuarded(t.ID, "done", ""); err != nil {
		log.Printf("[risk-verify] task %s: failed to persist done: %v", t.ID, err)
	} else if won {
		go s.reconcileConcurrency()
	}
	s.reconcileRiskVerificationRequest(context.Background(), req.ID)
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
		Proxy:                 http.ProxyFromEnvironment,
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
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("verification target address %s is not allowed", ip.String())
	}
	return nil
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
		for _, ref := range expired {
			if ref.TaskID > 0 {
				r.s.markRiskVerifyTaskTerminal(ref.TaskID, "failed", "deadline_exceeded")
			}
		}
	}
	terminal, err := store.ListRiskVerificationTerminalTasks(ctx)
	if err != nil {
		log.Printf("[risk-verify] terminal list: %v", err)
		return
	}
	for _, item := range terminal {
		r.s.reconcileRiskVerificationRequest(ctx, item.RequestID)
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
		return
	}
	obs, err := store.GetRiskVerificationObservation(ctx, req.ID)
	if err != nil {
		_ = store.FailRiskVerificationRequest(ctx, req.ID, "no_valid_observation", "no aggregated verification observation was written")
		return
	}
	result, level, err := db.AggregateRiskVerificationObservation(obs.Evidence)
	if err != nil {
		_ = store.FailRiskVerificationRequest(ctx, req.ID, "no_valid_observation", err.Error())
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
