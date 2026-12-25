package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

const (
	riskVerificationKindReadOnly = "read_only"
	riskVerificationKindPOC      = "poc"
	riskBatchMaxMatches          = 200
	riskPOCMaxTemplatesPerJob    = 20
	riskVerifyMaxRequestsPerTask = 20
)

var (
	riskPOCReservedProfile = "risk-poc-verify"
	riskCVETemplatePattern = regexp.MustCompile(`(?i)^CVE-\d{4}-\d+$`)
	riskTemplateIDLine     = regexp.MustCompile(`(?i)^\s*id\s*:\s*["']?(CVE-\d{4}-\d+)["']?\s*(?:#.*)?$`)
)

type RiskVerificationPlanView struct {
	Source               string   `json:"source"`
	SuggestionID         int64    `json:"suggestion_id,omitempty"`
	Mode                 string   `json:"mode"`
	ReadOnlyChecks       []string `json:"read_only_checks"`
	PocAvailable         bool     `json:"poc_available"`
	PocTemplateID        string   `json:"poc_template_id,omitempty"`
	PocUnavailableReason string   `json:"poc_unavailable_reason,omitempty"`
}

type riskVerificationBatchRequest struct {
	MatchIDs       []int64 `json:"match_ids"`
	Level          string  `json:"level"`
	ConfirmScope   bool    `json:"confirm_scope"`
	IdempotencyKey string  `json:"idempotency_key"`
}

type riskVerificationBatchSummary struct {
	Requested   int `json:"requested"`
	Queued      int `json:"queued"`
	Reused      int `json:"reused"`
	Blocked     int `json:"blocked"`
	Skipped     int `json:"skipped"`
	RateLimited int `json:"rate_limited"`
}

type riskVerificationBatchItem struct {
	MatchID        int64    `json:"match_id"`
	CVEID          string   `json:"cve_id,omitempty"`
	AssetName      string   `json:"asset_name,omitempty"`
	Outcome        string   `json:"outcome"`
	Kind           string   `json:"kind"`
	VerificationID int64    `json:"verification_id,omitempty"`
	ValidationID   int64    `json:"validation_id,omitempty"`
	ScanJobID      int64    `json:"scan_job_id,omitempty"`
	Mode           string   `json:"mode,omitempty"`
	Checks         []string `json:"checks,omitempty"`
	TemplateID     string   `json:"template_id,omitempty"`
	ReasonCode     string   `json:"reason_code,omitempty"`
	Error          string   `json:"error,omitempty"`
}

type riskVerificationBatchResponse struct {
	Summary riskVerificationBatchSummary `json:"summary"`
	Items   []riskVerificationBatchItem  `json:"items"`
}

type riskPOCTemplateIndexCache struct {
	sync.Mutex
	root      string
	loadedAt  time.Time
	ids       map[string]bool
	indexed   int
	lastError string
}

var (
	riskPOCTemplateRoot       = "/opt/nuclei-templates"
	riskPOCTemplateIndexTTL   = 5 * time.Minute
	riskPOCTemplateIndexState riskPOCTemplateIndexCache
)

func resetRiskPOCTemplateIndexForTest() {
	riskPOCTemplateIndexState.Lock()
	riskPOCTemplateIndexState.loadedAt = time.Time{}
	riskPOCTemplateIndexState.root = ""
	riskPOCTemplateIndexState.ids = nil
	riskPOCTemplateIndexState.indexed = 0
	riskPOCTemplateIndexState.lastError = ""
	riskPOCTemplateIndexState.Unlock()
}

func riskPOCTemplateIndex() (ids map[string]bool, indexed int, reason string) {
	root := filepath.Clean(strings.TrimSpace(riskPOCTemplateRoot))
	cache := &riskPOCTemplateIndexState
	cache.Lock()
	if cache.root == root && len(cache.ids) > 0 &&
		time.Since(cache.loadedAt) < riskPOCTemplateIndexTTL {
		ids, indexed = cache.ids, cache.indexed
		cache.Unlock()
		return ids, indexed, ""
	}
	cache.Unlock()
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		cache.Lock()
		cache.root, cache.ids, cache.indexed = root, map[string]bool{}, 0
		cache.loadedAt, cache.lastError = time.Now(), "template root is unavailable"
		ids = cache.ids
		cache.Unlock()
		return ids, 0, "template_index_unavailable"
	}
	found := map[string]bool{}
	files := 0
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil || entry.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".yaml" && ext != ".yml" {
			return nil
		}
		files++
		file, err := os.Open(path)
		if err != nil {
			return nil
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), 64<<10)
		for scanner.Scan() {
			match := riskTemplateIDLine.FindStringSubmatch(scanner.Text())
			if len(match) == 2 {
				found[strings.ToUpper(strings.TrimSpace(match[1]))] = true
				break
			}
		}
		_ = file.Close()
		return nil
	})
	cache.Lock()
	cache.root, cache.ids, cache.indexed, cache.loadedAt, cache.lastError = root, found, files, time.Now(), ""
	cache.Unlock()
	if files == 0 {
		return found, 0, "template_index_unavailable"
	}
	return found, files, ""
}

func riskPOCTemplateIndexedCount() int {
	_, indexed, _ := riskPOCTemplateIndex()
	return indexed
}

func (s *Server) riskVerificationPlanFor(ctx context.Context, cfg riskReviewConfig, facts db.RiskReviewFacts) (RiskVerificationPlanView, error) {
	view := RiskVerificationPlanView{Source: "default", Mode: "detect_only", ReadOnlyChecks: []string{riskVerifyCheckHTTPFingerprint, riskVerifyCheckVersionProbe}}
	suggestions, err := s.m.PG().RiskCalendar().ListRiskReviewSuggestions(ctx, facts.MatchID, facts.StoredDigest)
	if err != nil {
		return view, err
	}
	var chosen *db.RiskReviewSuggestion
	for i := range suggestions {
		item := &suggestions[i]
		if item.Status != "active" || item.Stale {
			continue
		}
		if chosen == nil || (item.Source == db.RiskReviewSourceAI && chosen.Source != db.RiskReviewSourceAI) {
			chosen = item
		}
		if item.Source == db.RiskReviewSourceAI {
			break
		}
	}
	if chosen != nil {
		view.Source = chosen.Source
		view.SuggestionID = chosen.ID
		if chosen.VerificationPlan != nil {
			raw, _ := json.Marshal(chosen.VerificationPlan)
			view.ReadOnlyChecks = riskAutoVerificationChecks(string(raw))
		} else {
			view.ReadOnlyChecks = riskAutoVerificationChecks("")
		}
	}
	for _, check := range view.ReadOnlyChecks {
		if check == riskVerifyCheckNucleiTech {
			view.Mode = "template_scan"
			break
		}
	}
	cveID := strings.ToUpper(strings.TrimSpace(facts.CVEID))
	if riskCVETemplatePattern.MatchString(cveID) {
		view.PocTemplateID = cveID
	}
	switch {
	case !cfg.pocEnabled:
		view.PocUnavailableReason = "poc_disabled"
	case facts.Plane != scan.AssetPlaneExternal:
		view.PocUnavailableReason = "plane_unsupported"
	case view.PocTemplateID == "":
		view.PocUnavailableReason = "template_not_found"
	default:
		ids, _, reason := riskPOCTemplateIndex()
		if reason != "" {
			view.PocUnavailableReason = reason
		} else if !ids[view.PocTemplateID] {
			view.PocUnavailableReason = "template_not_found"
		} else {
			view.PocAvailable = true
		}
	}
	return view, nil
}

func riskBatchIdempotencyKey(key string, matchID int64) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	return fmt.Sprintf("batch:%s:%d", key, matchID)
}

func riskActiveValidationForMatch(jobs []db.RiskValidationJob, matchID int64) *db.RiskValidationJob {
	for i := range jobs {
		if jobs[i].MatchID == matchID && (jobs[i].Status == "queued" || jobs[i].Status == "running") {
			return &jobs[i]
		}
	}
	return nil
}

func riskBatchResultItem(facts *db.RiskReviewFacts, level, outcome, reason string) riskVerificationBatchItem {
	item := riskVerificationBatchItem{Outcome: outcome, Kind: level, ReasonCode: reason}
	if facts != nil {
		item.MatchID = facts.MatchID
		item.CVEID = facts.CVEID
		item.AssetName = riskVerifyFirstNonEmpty(facts.DisplayName, facts.AssetURL, facts.AssetIP)
	}
	return item
}

func (s *Server) createRiskVerificationBatchItem(
	ctx context.Context, cfg riskReviewConfig, matchID int64, level string, requestedBy *int64,
	idempotencyKey string,
) riskVerificationBatchItem {
	store := s.m.PG().RiskCalendar()
	factsList, err := store.RiskReviewFacts(ctx, []int64{matchID})
	if err != nil {
		return riskVerificationBatchItem{MatchID: matchID, Outcome: "blocked", Kind: level, ReasonCode: "authorization_check_failed", Error: err.Error()}
	}
	if len(factsList) == 0 {
		return riskVerificationBatchItem{MatchID: matchID, Outcome: "skipped", Kind: level, ReasonCode: "match_inactive"}
	}
	facts := factsList[0]
	if !facts.Active {
		return riskBatchResultItem(&facts, level, "skipped", "match_inactive")
	}
	if facts.TriageState == "ignored" || facts.TriageState == "closed" {
		return riskBatchResultItem(&facts, level, "skipped", "triage_closed")
	}
	if level == riskVerificationKindPOC && facts.Plane != scan.AssetPlaneExternal {
		return riskBatchResultItem(&facts, level, "skipped", "plane_unsupported")
	}
	plan, err := s.riskVerificationPlanFor(ctx, cfg, facts)
	if err != nil {
		return riskBatchResultItem(&facts, level, "blocked", "authorization_check_failed")
	}
	if level == riskVerificationKindReadOnly {
		existing, err := store.GetActiveRiskVerificationRequestByMatch(ctx, matchID)
		if err != nil {
			return riskBatchResultItem(&facts, level, "blocked", "authorization_check_failed")
		}
		if existing != nil {
			item := riskBatchResultItem(&facts, level, "reused", "")
			item.VerificationID = existing.ID
			item.Mode = existing.Mode
			item.Checks = existing.Checks
			return item
		}
	} else {
		jobs, err := store.ListRiskValidationJobsByMatch(ctx, matchID, 10)
		if err != nil {
			return riskBatchResultItem(&facts, level, "blocked", "authorization_check_failed")
		}
		if existing := riskActiveValidationForMatch(jobs, matchID); existing != nil {
			item := riskBatchResultItem(&facts, level, "reused", "")
			item.VerificationID = existing.ID
			item.ValidationID = existing.ID
			item.TemplateID = existing.TemplateID
			if existing.ScanJobID != nil {
				item.ScanJobID = *existing.ScanJobID
			}
			return item
		}
		if !cfg.pocEnabled {
			return riskBatchResultItem(&facts, level, "skipped", "poc_disabled")
		}
		if !plan.PocAvailable {
			reason := plan.PocUnavailableReason
			if reason == "template_index_unavailable" {
				reason = "template_not_found"
			}
			if reason == "" {
				reason = "template_not_found"
			}
			return riskBatchResultItem(&facts, level, "skipped", reason)
		}
	}
	allowed, reason, err := s.riskVerificationAuthorizationDecision(ctx, facts.CompanyID, facts)
	if err != nil {
		return riskBatchResultItem(&facts, level, "blocked", "authorization_check_failed")
	}
	if !allowed {
		return riskBatchResultItem(&facts, level, "blocked", reason)
	}
	deadline := time.Now().UTC().Add(cfg.verifyDeadline)
	itemKey := riskBatchIdempotencyKey(idempotencyKey, matchID)
	if level == riskVerificationKindReadOnly {
		var suggestionID *int64
		if plan.SuggestionID > 0 {
			value := plan.SuggestionID
			suggestionID = &value
		}
		req, created, err := store.CreateRiskVerificationRequestWithResult(ctx, db.RiskVerificationRequestInput{
			MatchID: matchID, SuggestionID: suggestionID, RequestedBy: requestedBy,
			Mode: plan.Mode, Checks: plan.ReadOnlyChecks, IdempotencyKey: itemKey,
			Deadline: deadline, MaxQueued: cfg.verifyMaxQueued,
		})
		if errors.Is(err, db.ErrRiskVerificationLimit) {
			return riskBatchResultItem(&facts, level, "rate_limited", "queue_full")
		}
		if err != nil {
			return riskBatchResultItem(&facts, level, "blocked", "verification_create_failed")
		}
		outcome := "reused"
		if created {
			outcome = "queued"
		}
		item := riskBatchResultItem(&facts, level, outcome, "")
		item.VerificationID = req.ID
		item.Mode = req.Mode
		item.Checks = req.Checks
		return item
	}
	var suggestionID *int64
	if plan.SuggestionID > 0 {
		value := plan.SuggestionID
		suggestionID = &value
	}
	job, created, err := store.CreateRiskValidationJob(ctx, db.RiskValidationJobInput{
		MatchID: matchID, SuggestionID: suggestionID, TemplateID: plan.PocTemplateID,
		RequestedBy: requestedBy, IdempotencyKey: itemKey, Deadline: deadline,
		MaxQueued: cfg.verifyMaxQueued,
	})
	if errors.Is(err, db.ErrRiskValidationLimit) {
		return riskBatchResultItem(&facts, level, "rate_limited", "queue_full")
	}
	if err != nil {
		return riskBatchResultItem(&facts, level, "blocked", "verification_create_failed")
	}
	outcome := "reused"
	if created {
		outcome = "queued"
	}
	item := riskBatchResultItem(&facts, level, outcome, "")
	item.VerificationID = job.ID
	item.ValidationID = job.ID
	item.TemplateID = job.TemplateID
	return item
}

func (s *Server) createRiskVerificationBatch(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	var body riskVerificationBatchRequest
	if !riskReviewJSONBody(w, r, &body) {
		return
	}
	if !body.ConfirmScope {
		writeErr(w, http.StatusUnprocessableEntity, "confirm_scope must be true")
		return
	}
	level := strings.ToLower(strings.TrimSpace(body.Level))
	if level != riskVerificationKindReadOnly && level != riskVerificationKindPOC {
		writeErr(w, http.StatusUnprocessableEntity, "level must be read_only or poc")
		return
	}
	if len(body.MatchIDs) == 0 || len(body.MatchIDs) > riskBatchMaxMatches {
		writeErr(w, http.StatusUnprocessableEntity, "match_ids must contain between 1 and 200 ids")
		return
	}
	seen := map[int64]bool{}
	matchIDs := make([]int64, 0, len(body.MatchIDs))
	for _, id := range body.MatchIDs {
		if id <= 0 {
			writeErr(w, http.StatusUnprocessableEntity, "match_ids must contain positive ids")
			return
		}
		if !seen[id] {
			seen[id] = true
			matchIDs = append(matchIDs, id)
		}
	}
	key := strings.TrimSpace(body.IdempotencyKey)
	if key == "" {
		key = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if len(key) > 200 {
		writeErr(w, http.StatusUnprocessableEntity, "idempotency_key is too long")
		return
	}
	cfg := s.loadRiskReviewConfig()
	if level == riskVerificationKindReadOnly && !cfg.verifyEnabled {
		response := riskVerificationBatchResponse{Items: make([]riskVerificationBatchItem, 0, len(matchIDs))}
		for _, id := range matchIDs {
			response.Items = append(response.Items, riskVerificationBatchItem{
				MatchID: id, Outcome: "blocked", Kind: level, ReasonCode: "risk_verification_disabled",
			})
		}
		response.Summary.Requested = len(response.Items)
		response.Summary.Blocked = len(response.Items)
		writeJSON(w, http.StatusOK, response)
		return
	}
	response := riskVerificationBatchResponse{Items: make([]riskVerificationBatchItem, 0, len(matchIDs))}
	for _, matchID := range matchIDs {
		if r.Context().Err() != nil {
			break
		}
		item := s.createRiskVerificationBatchItem(r.Context(), cfg, matchID, level, riskPrincipalID(s, r), key)
		response.Items = append(response.Items, item)
		switch item.Outcome {
		case "queued":
			response.Summary.Queued++
		case "reused":
			response.Summary.Reused++
		case "blocked":
			response.Summary.Blocked++
		case "skipped":
			response.Summary.Skipped++
		case "rate_limited":
			response.Summary.RateLimited++
		}
	}
	response.Summary.Requested = len(response.Items)
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) createRiskPOCVerification(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	matchID, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid risk match id")
		return
	}
	var body struct {
		ConfirmScope   bool   `json:"confirm_scope"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if !riskReviewJSONBody(w, r, &body) {
		return
	}
	if !body.ConfirmScope {
		writeErr(w, http.StatusUnprocessableEntity, "confirm_scope must be true")
		return
	}
	key := strings.TrimSpace(body.IdempotencyKey)
	if key == "" {
		key = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	cfg := s.loadRiskReviewConfig()
	item := s.createRiskVerificationBatchItem(r.Context(), cfg, matchID, riskVerificationKindPOC, riskPrincipalID(s, r), key)
	if item.Outcome != "queued" && item.Outcome != "reused" {
		writeJSON(w, http.StatusConflict, item)
		return
	}
	job, err := pg.RiskCalendar().GetRiskValidationJob(r.Context(), item.ValidationID)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	status := http.StatusOK
	if item.Outcome == "queued" {
		status = http.StatusCreated
	}
	writeJSON(w, status, job)
}

func (s *Server) getRiskValidationJob(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid validation id")
		return
	}
	job, err := pg.RiskCalendar().GetRiskValidationJob(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) cancelRiskValidationJob(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid validation id")
		return
	}
	store := pg.RiskCalendar()
	current, err := store.GetRiskValidationJob(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	job, err := store.CancelRiskValidationJob(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	if current.ScanJobID != nil && *current.ScanJobID > 0 {
		active, countErr := store.CountActiveRiskValidationJobsForScanJob(r.Context(), *current.ScanJobID)
		if countErr != nil {
			log.Printf("[risk-verify] check shared POC scan job %d: %v", *current.ScanJobID, countErr)
		} else if active == 0 {
			if err := pg.Scans().CancelScanJob(*current.ScanJobID); err != nil && !errors.Is(err, db.ErrScanJobState) {
				log.Printf("[risk-verify] cancel POC scan job %d: %v", *current.ScanJobID, err)
			}
		}
	}
	writeJSON(w, http.StatusOK, job)
}

func riskPOCProfileID(profiles []scan.Profile) (int64, bool) {
	var selected *scan.Profile
	for i := range profiles {
		profile := &profiles[i]
		if profile.Name != riskPOCReservedProfile || !profile.Enabled {
			continue
		}
		if selected == nil || profile.Version > selected.Version {
			selected = profile
		}
	}
	if selected == nil {
		return 0, false
	}
	return selected.ID, true
}

func riskPOCScopeForFacts(facts db.RiskReviewFacts) (scan.Scope, error) {
	if raw := strings.TrimSpace(facts.AssetURL); raw != "" {
		if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" &&
			(parsed.Scheme == "http" || parsed.Scheme == "https") {
			return scan.Scope{URLs: []string{parsed.String()}}, nil
		}
	}
	host := riskReviewHost(facts)
	if host == "" {
		return scan.Scope{}, errors.New("matched asset has no host")
	}
	port := facts.AssetPort
	if port <= 0 {
		port = 80
	}
	scheme := "http"
	if port == 443 || port == 8443 {
		scheme = "https"
	}
	return scan.Scope{URLs: []string{fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, strconv.Itoa(port)))}}, nil
}

func riskPOCDispatchFailureCode(code, message string) string {
	switch code {
	case "risk_verification_disabled":
		return "risk_verification_disabled"
	case "poc_disabled":
		return "poc_disabled"
	case "risk_match_inactive":
		return "match_inactive"
	case "company_scope_missing", "company_authorization_missing", "approved_scope_missing",
		"target_unresolved", "target_outside_approved_scope", "authorization_check_failed",
		"target_binding_changed", "company_binding_changed":
		return code
	case "template_unavailable":
		return "template_unavailable"
	}
	if strings.Contains(strings.ToLower(message), "local scan node") {
		return "scan_node_unavailable"
	}
	return code
}

type riskPOCAuthDecision struct {
	allowed bool
	code    string
	err     error
}

type riskPOCDispatchItem struct {
	job      *db.RiskValidationJob
	facts    db.RiskReviewFacts
	template string
}

type riskPOCDispatchGroup struct {
	key         string
	companyID   int64
	assetRefID  int64
	scope       scan.Scope
	items       []riskPOCDispatchItem
	templates   []string
	templateSet map[string]bool
}

func riskPOCGroupKey(companyID, assetRefID int64) string {
	return fmt.Sprintf("%d:%d", companyID, assetRefID)
}

func riskPOCJobName(templates []string, asset string) string {
	if len(templates) == 1 {
		return fmt.Sprintf("风险 POC · %s · %s", templates[0], asset)
	}
	return fmt.Sprintf("风险 POC · %d 个 CVE · %s", len(templates), asset)
}

func (s *Server) failRiskValidationJobs(ctx context.Context, store *db.RiskCalendarStore, ids []int64, code, message string) {
	for _, id := range ids {
		if err := store.FailRiskValidationJob(ctx, id, code, message); err != nil {
			log.Printf("[risk-verify] fail POC validation %d: %v", id, err)
			continue
		}
		if job, err := store.GetRiskValidationJob(ctx, id); err == nil {
			s.recordRiskValidationOutcome(job, nil, priorityBackendFailureResult(code), 0, code, message)
		}
	}
}

// failRiskValidationJob persists one validation failure and records the
// matching entry action so a blocked or broken POC run participates in the
// priority cooldown exactly once.
func (s *Server) failRiskValidationJob(ctx context.Context, store *db.RiskCalendarStore, job *db.RiskValidationJob, facts *db.RiskReviewFacts, code, message string) {
	if job == nil {
		return
	}
	if err := store.FailRiskValidationJob(ctx, job.ID, code, message); err != nil {
		log.Printf("[risk-verify] fail POC validation %d: %v", job.ID, err)
		return
	}
	s.recordRiskValidationOutcome(job, facts, priorityBackendFailureResult(code), 0, code, message)
}

func (s *Server) dispatchRiskValidationJobs(ctx context.Context, cfg riskReviewConfig) error {
	if !cfg.pocEnabled {
		return nil
	}
	store := s.m.PG().RiskCalendar()
	running, err := store.CountRunningRiskValidationJobs(ctx)
	if err != nil {
		return err
	}
	free := cfg.pocMaxRunning - running
	if free <= 0 {
		return nil
	}
	claimed, err := store.ClaimRiskValidationJobsByGroup(ctx, free, riskPOCMaxTemplatesPerJob)
	if err != nil {
		return err
	}
	if len(claimed) == 0 {
		return nil
	}
	profiles, err := s.m.PG().Scans().ListScanProfiles()
	if err != nil {
		return err
	}
	profileID, profileOK := riskPOCProfileID(profiles)
	if !profileOK {
		for _, job := range claimed {
			s.failRiskValidationJob(ctx, store, job, nil, "profile_unavailable", "risk-poc-verify profile is unavailable")
		}
		return nil
	}

	matchIDs := make([]int64, 0, len(claimed))
	for _, job := range claimed {
		matchIDs = append(matchIDs, job.MatchID)
	}
	factsList, factsErr := store.RiskReviewFacts(ctx, matchIDs)
	factsByMatch := make(map[int64]db.RiskReviewFacts, len(factsList))
	for _, facts := range factsList {
		factsByMatch[facts.MatchID] = facts
	}
	templateIDs, _, indexReason := riskPOCTemplateIndex()
	groups := make([]*riskPOCDispatchGroup, 0, free)
	groupIndex := map[string]*riskPOCDispatchGroup{}
	authCache := map[string]riskPOCAuthDecision{}

	for _, job := range claimed {
		if ctx.Err() != nil {
			return nil
		}
		if factsErr != nil {
			s.failRiskValidationJob(ctx, store, job, nil, "authorization_check_failed", "matched risk facts could not be loaded before dispatch")
			continue
		}
		facts, ok := factsByMatch[job.MatchID]
		if !ok {
			s.failRiskValidationJob(ctx, store, job, nil, "match_inactive", "matched risk is unavailable before dispatch")
			continue
		}
		if !facts.Active || facts.TriageState == "ignored" || facts.TriageState == "closed" ||
			facts.AssetRefID != job.AssetRefID || (job.CompanyID > 0 && facts.CompanyID != job.CompanyID) {
			s.failRiskValidationJob(ctx, store, job, &facts, "match_inactive", "matched risk changed before dispatch")
			continue
		}
		if facts.Plane != scan.AssetPlaneExternal {
			s.failRiskValidationJob(ctx, store, job, &facts, "plane_unsupported", "POC validation only supports external assets")
			continue
		}
		templateID := strings.ToUpper(strings.TrimSpace(job.TemplateID))
		if indexReason != "" || !templateIDs[templateID] {
			message := "the server template index no longer contains " + job.TemplateID
			if indexReason != "" {
				message = indexReason
			}
			s.failRiskValidationJob(ctx, store, job, &facts, "template_unavailable", message)
			continue
		}
		key := riskPOCGroupKey(facts.CompanyID, facts.AssetRefID)
		auth, cached := authCache[key]
		if !cached {
			allowed, code, authErr := s.riskVerificationAuthorizationDecision(ctx, facts.CompanyID, facts)
			auth = riskPOCAuthDecision{allowed: allowed, code: code, err: authErr}
			authCache[key] = auth
		}
		if auth.err != nil {
			s.failRiskValidationJob(ctx, store, job, &facts, "authorization_check_failed", auth.err.Error())
			continue
		}
		if !auth.allowed {
			s.failRiskValidationJob(ctx, store, job, &facts, riskPOCDispatchFailureCode(auth.code, ""), "authorization no longer allows POC dispatch")
			continue
		}
		group := groupIndex[key]
		if group == nil {
			scope, scopeErr := riskPOCScopeForFacts(facts)
			if scopeErr != nil {
				s.failRiskValidationJob(ctx, store, job, &facts, "target_unresolved", scopeErr.Error())
				continue
			}
			group = &riskPOCDispatchGroup{
				key: key, companyID: facts.CompanyID, assetRefID: facts.AssetRefID, scope: scope,
				templateSet: map[string]bool{},
			}
			groupIndex[key] = group
			groups = append(groups, group)
		}
		group.items = append(group.items, riskPOCDispatchItem{job: job, facts: facts, template: templateID})
		if !group.templateSet[templateID] {
			group.templateSet[templateID] = true
			group.templates = append(group.templates, templateID)
		}
	}

	for _, group := range groups {
		if ctx.Err() != nil {
			return nil
		}
		if len(group.items) == 0 {
			continue
		}
		jobIDs := make([]int64, 0, len(group.items))
		groupMatchIDs := make([]int64, 0, len(group.items))
		items := make([]map[string]any, 0, len(group.items))
		for _, item := range group.items {
			jobIDs = append(jobIDs, item.job.ID)
			groupMatchIDs = append(groupMatchIDs, item.job.MatchID)
			items = append(items, map[string]any{
				"match_id": item.job.MatchID, "validation_id": item.job.ID,
				"cve_id": item.job.CVEID, "template_id": item.template,
			})
		}
		first := group.items[0]
		assetLabel := riskVerifyFirstNonEmpty(first.facts.DisplayName, first.facts.AssetURL, first.facts.AssetIP)
		scopeRaw, _ := json.Marshal(group.scope)
		refRaw, _ := json.Marshal(map[string]any{
			"match_id": first.job.MatchID, "asset_ref_id": group.assetRefID, "cve_id": first.job.CVEID,
			"match_ids": groupMatchIDs, "template_ids": group.templates,
		})
		optionsRaw, _ := json.Marshal(map[string]any{
			"risk_poc": map[string]any{
				"cve_id": first.job.CVEID, "template_id": first.template,
				"template_ids": group.templates, "match_ids": groupMatchIDs, "items": items,
			},
		})
		scanJob, err := s.m.PG().Scans().CreateScanJob(db.CreateScanJobReq{
			CompanyID: group.companyID, AssetPlane: scan.AssetPlaneExternal,
			ProfileID: profileID, Name: riskPOCJobName(group.templates, assetLabel), TargetSource: scan.TargetSourceRiskMatch,
			Scope: scopeRaw, TargetSourceRef: refRaw, Options: optionsRaw,
			NodePlacement: scan.NodePlacementLocalOnly,
		})
		if err != nil {
			s.failRiskValidationJobs(ctx, store, jobIDs, "job_create_failed", err.Error())
			continue
		}
		if err := store.AttachScanJobToRiskValidations(ctx, jobIDs, scanJob.ID, profileID); err != nil {
			_ = s.m.PG().Scans().CancelScanJob(scanJob.ID)
			s.failRiskValidationJobs(ctx, store, jobIDs, "job_create_failed", err.Error())
			continue
		}
		if _, err := s.m.PG().Scans().StartScanJob(scanJob.ID); err != nil {
			_ = s.m.PG().Scans().CancelScanJob(scanJob.ID)
			s.failRiskValidationJobs(ctx, store, jobIDs, riskPOCDispatchFailureCode("job_start_failed", err.Error()), err.Error())
			log.Printf("[risk-verify] POC validation scan start failed for %d validation(s): %v", len(jobIDs), err)
		}
	}
	return nil
}

func riskTemplateUnavailableError(message string) bool {
	message = strings.ToLower(message)
	for _, marker := range []string{
		"no templates provided", "no template provided", "no matching template",
		"template not found", "could not find template", "no templates were loaded",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func (s *Server) reconcileRiskValidationJob(ctx context.Context, validationID int64) {
	store := s.m.PG().RiskCalendar()
	job, err := store.GetRiskValidationJob(ctx, validationID)
	if err != nil || job.Status != "running" || job.ScanJobID == nil {
		return
	}
	state, err := store.GetRiskValidationScanState(ctx, validationID)
	if err != nil {
		return
	}
	factsList, err := store.RiskReviewFacts(ctx, []int64{job.MatchID})
	if err != nil {
		_ = store.FailRiskValidationJob(ctx, job.ID, "result_lookup_failed", err.Error())
		s.recordRiskValidationOutcome(job, nil, "failed", 0, "result_lookup_failed", err.Error())
		return
	}
	hosts := []string{}
	if len(factsList) > 0 {
		hosts = []string{riskReviewHost(factsList[0]), factsList[0].AssetURL, factsList[0].AssetIP}
	}
	candidateID, candidateErr := store.HasRiskValidationCandidate(ctx, *job.ScanJobID, job.CVEID, hosts)
	if candidateErr != nil {
		_ = store.FailRiskValidationJob(ctx, job.ID, "result_lookup_failed", candidateErr.Error())
		s.recordRiskValidationOutcome(job, nil, "failed", 0, "result_lookup_failed", candidateErr.Error())
		return
	}
	result, level, code, note := "inconclusive", "", "", ""
	switch {
	case candidateID > 0:
		result, level = "confirmed", "exploited"
		note = fmt.Sprintf("nuclei template %s matched on the authorized target (candidate %d)", job.CVEID, candidateID)
	case state.ScanStatus == scan.JobStatusCompleted && state.FailedWorkItems == 0:
		result = "not_reproduced"
		note = fmt.Sprintf("scan job %d completed without a %s match on the target", state.ScanJobID, job.CVEID)
	case riskTemplateUnavailableError(state.ScanError + " " + state.FailedWorkError):
		code = "template_unavailable"
		note = "the scan node did not have a runnable template for " + job.CVEID
	case state.ScanStatus == scan.JobStatusCancelled:
		code = "job_cancelled"
	case state.ScanStatus == scan.JobStatusPartial || state.FailedWorkItems > 0:
		code = "job_partial"
	default:
		code = "job_failed"
	}
	if _, err := store.CompleteRiskValidationJob(ctx, job.ID, result, level, note); err != nil {
		if !errors.Is(err, db.ErrRiskValidationState) {
			log.Printf("[risk-verify] complete POC validation %d: %v", job.ID, err)
		}
		return
	}
	if code != "" {
		_, _ = s.m.PG().ExecContext(ctx, `
UPDATE risk_validation_jobs SET error_code=$1, error=$2 WHERE id=$3 AND error_code=''`,
			code, truncateRunesLocal(note, 1000), job.ID)
	}
	var matchedFacts *db.RiskReviewFacts
	if len(factsList) > 0 {
		matchedFacts = &factsList[0]
	}
	switch result {
	case "confirmed":
		s.recordRiskValidationOutcome(job, matchedFacts, "success", candidateID, "", note)
	case "not_reproduced":
		s.recordRiskValidationOutcome(job, matchedFacts, "success_no_new_info", 0, "", "")
	default:
		s.recordRiskValidationOutcome(job, matchedFacts, priorityBackendFailureResult(code), 0, code, note)
	}
	if _, changed, err := store.ApplyRiskValidationJobEvidence(ctx, job.ID); err != nil {
		log.Printf("[risk-verify] apply POC evidence validation %d: %v", job.ID, err)
	} else if changed {
		log.Printf("[risk-verify] POC validation %d updated evidence for match %d", job.ID, job.MatchID)
	}
}

func (s *Server) dispatchRiskVerifications(ctx context.Context, cfg riskReviewConfig) error {
	if !cfg.verifyEnabled {
		return nil
	}
	store := s.m.PG().RiskCalendar()
	running, err := store.CountActiveRiskVerificationRequests(ctx)
	if err != nil {
		return err
	}
	free := cfg.verifyMaxRunning - running
	if free <= 0 {
		return nil
	}
	claimed, err := store.ClaimRiskVerificationRequestsByGroup(ctx, free, riskVerifyMaxRequestsPerTask)
	if err != nil {
		return err
	}
	if len(claimed) == 0 {
		return nil
	}
	matchIDs := make([]int64, 0, len(claimed))
	for _, req := range claimed {
		matchIDs = append(matchIDs, req.MatchID)
	}
	factsList, factsErr := store.RiskReviewFacts(ctx, matchIDs)
	factsByMatch := make(map[int64]db.RiskReviewFacts, len(factsList))
	for _, facts := range factsList {
		factsByMatch[facts.MatchID] = facts
	}
	groups := make([]*riskVerifyDispatchGroup, 0, free)
	groupIndex := map[string]*riskVerifyDispatchGroup{}
	for _, req := range claimed {
		if ctx.Err() != nil {
			return nil
		}
		if req.Status != "running" {
			continue
		}
		if factsErr != nil {
			_ = store.FailRiskVerificationRequest(ctx, req.ID, "authorization_check_failed", "matched risk is unavailable before dispatch")
			continue
		}
		facts, ok := factsByMatch[req.MatchID]
		if !ok {
			_ = store.FailRiskVerificationRequest(ctx, req.ID, "authorization_check_failed", "matched risk is unavailable before dispatch")
			continue
		}
		if facts.AssetRefID != req.AssetRefID || (req.CompanyID > 0 && facts.CompanyID != req.CompanyID) {
			_ = store.FailRiskVerificationRequest(ctx, req.ID, "target_binding_changed", "matched risk changed before dispatch")
			continue
		}
		allowed, code, checkErr := s.riskVerificationExecutionAllowed(ctx, req)
		if checkErr != nil {
			_ = store.FailRiskVerificationRequest(ctx, req.ID, "authorization_check_failed", checkErr.Error())
			continue
		}
		if !allowed {
			_ = store.FailRiskVerificationRequest(ctx, req.ID, code, "verification is no longer allowed")
			continue
		}
		key := fmt.Sprintf("%d:%d", facts.CompanyID, facts.AssetRefID)
		group := groupIndex[key]
		if group == nil {
			group = &riskVerifyDispatchGroup{
				companyID: facts.CompanyID, assetRefID: facts.AssetRefID,
				assetLabel: riskVerifyFirstNonEmpty(facts.DisplayName, facts.AssetURL, facts.AssetIP),
			}
			groupIndex[key] = group
			groups = append(groups, group)
		}
		group.requests = append(group.requests, req)
	}
	for _, group := range groups {
		if ctx.Err() != nil {
			return nil
		}
		if len(group.requests) == 0 {
			continue
		}
		if _, err := s.spawnRiskVerificationTask(ctx, group.requests, group.assetLabel, cfg); err != nil {
			for _, req := range group.requests {
				_ = store.FailRiskVerificationRequest(ctx, req.ID, "task_create_failed", err.Error())
			}
			log.Printf("[risk-verify] dispatch %d request(s) for asset %d: %v", len(group.requests), group.assetRefID, err)
		}
	}
	return nil
}

type riskVerifyDispatchGroup struct {
	companyID  int64
	assetRefID int64
	assetLabel string
	requests   []*db.RiskVerificationRequest
}

func (s *Server) riskPOCQueueStats(ctx context.Context) (queued, running int) {
	store := s.m.PG().RiskCalendar()
	queued, _ = store.CountQueuedRiskValidationJobs(ctx)
	running, _ = store.CountRunningRiskValidationJobs(ctx)
	return queued, running
}
