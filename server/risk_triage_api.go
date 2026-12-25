package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

func riskPrincipalID(s *Server, r *http.Request) *int64 {
	if p := s.requestPrincipal(r); p != nil && p.User != nil && p.User.ID > 0 {
		id := p.User.ID
		return &id
	}
	return nil
}

func riskPathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	return id, err == nil && id > 0
}

func riskWriteDBError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrRiskMatchNotFound),
		errors.Is(err, db.ErrRiskReviewSuggestionNotFound),
		errors.Is(err, db.ErrRiskReviewRunNotFound),
		errors.Is(err, db.ErrRiskVerificationNotFound),
		errors.Is(err, db.ErrRiskValidationNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrRiskRevisionConflict),
		errors.Is(err, db.ErrRiskReviewSuggestionMismatch),
		errors.Is(err, db.ErrRiskReviewSuggestionState),
		errors.Is(err, db.ErrRiskReviewSuggestionStale),
		errors.Is(err, db.ErrRiskReviewRunState),
		errors.Is(err, db.ErrRiskVerificationState),
		errors.Is(err, db.ErrRiskVerificationLimit),
		errors.Is(err, db.ErrRiskValidationState),
		errors.Is(err, db.ErrRiskValidationLimit):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrRiskReviewInvalidInput):
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, db.ErrRiskInvalidTransition), errors.Is(err, db.ErrRiskEvidenceReference),
		errors.Is(err, db.ErrRiskFindingAssetMismatch):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) listRiskMatches(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	q := r.URL.Query()
	filter := db.RiskIntelQueueFilter{
		State:         strings.TrimSpace(q.Get("state")),
		Evidence:      strings.TrimSpace(q.Get("evidence")),
		Exploit:       strings.TrimSpace(q.Get("exploitability")),
		Query:         strings.TrimSpace(q.Get("q")),
		ReviewVerdict: strings.TrimSpace(q.Get("review_verdict")),
		ReviewStatus:  strings.TrimSpace(q.Get("review_status")),
		Strength:      strings.ToLower(strings.TrimSpace(q.Get("strength"))),
	}
	switch filter.Strength {
	case "", "reliable", db.RiskMatchStrengthStrong, db.RiskMatchStrengthMedium, db.RiskMatchStrengthWeak:
	default:
		writeErr(w, http.StatusBadRequest, "strength must be reliable, strong, medium or weak")
		return
	}
	if raw := strings.ToLower(strings.TrimSpace(q.Get("severity"))); raw != "" {
		switch raw {
		case "critical", "high", "medium", "low":
			filter.Severity = raw
		default:
			writeErr(w, http.StatusBadRequest, "severity must be critical, high, medium or low")
			return
		}
	}
	if raw := strings.ToLower(strings.TrimSpace(q.Get("kev"))); raw != "" {
		switch raw {
		case "1", "true":
			filter.KEVOnly = true
		case "0", "false":
			filter.KEVOnly = false
		default:
			writeErr(w, http.StatusBadRequest, "kev must be true or false")
			return
		}
	}
	if raw := strings.TrimSpace(q.Get("min_epss")); raw != "" {
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil || value < 0 || value > 1 {
			writeErr(w, http.StatusBadRequest, "min_epss must be between 0 and 1")
			return
		}
		filter.MinEPSS = value
	}
	if raw := strings.TrimSpace(q.Get("company_id")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			writeErr(w, http.StatusBadRequest, "invalid company_id")
			return
		}
		filter.CompanyID = value
	}
	if raw := strings.TrimSpace(q.Get("asset_ref_id")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid asset_ref_id")
			return
		}
		filter.AssetRefID = value
	}
	filter.Limit, _ = strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	filter.Offset, _ = strconv.Atoi(strings.TrimSpace(q.Get("offset")))
	if raw := strings.TrimSpace(q.Get("linked")); raw != "" {
		var linked bool
		switch raw {
		case "1", "true":
			linked = true
		case "0", "false":
			linked = false
		default:
			writeErr(w, http.StatusBadRequest, "linked must be true or false")
			return
		}
		filter.Linked = &linked
	}
	page, err := pg.RiskCalendar().ListQueue(r.Context(), filter)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// GET /api/assets/{id}/risk-intel exposes the same queue item facts from the
// asset detail without making operators reverse-search the calendar. External
// assets are resolved through their unified asset_ref; directory-plane assets
// use /api/scan/risk/matches?asset_ref_id=... directly.
func (s *Server) assetRiskIntel(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	id, ok := riskPathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	var refID int64
	err := pg.QueryRowContext(r.Context(), `
SELECT id FROM asset_refs
WHERE plane='external' AND local_id=$1
ORDER BY archived_at NULLS FIRST, id LIMIT 1`, id).Scan(&refID)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusOK, &db.RiskIntelQueuePage{
			Items: []db.RiskIntelQueueItem{}, Counts: map[string]int{}, StrengthCounts: map[string]int{},
		})
		return
	}
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	page, err := pg.RiskCalendar().ListQueue(r.Context(), db.RiskIntelQueueFilter{
		AssetRefID: refID, Limit: 20,
	})
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) getRiskMatch(w http.ResponseWriter, r *http.Request) {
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
	detail, err := pg.RiskCalendar().GetMatch(r.Context(), id)
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	cfg := s.loadRiskReviewConfig()
	facts, err := pg.RiskCalendar().RiskReviewFacts(r.Context(), []int64{id})
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	var plan *RiskVerificationPlanView
	if len(facts) > 0 {
		value, err := s.riskVerificationPlanFor(r.Context(), cfg, facts[0])
		if err != nil {
			riskWriteDBError(w, err)
			return
		}
		plan = &value
	}
	writeJSON(w, http.StatusOK, struct {
		*db.RiskIntelMatchDetail
		AvailableChecks  []string                  `json:"available_checks"`
		VerifyEnabled    bool                      `json:"verify_enabled"`
		POCEnabled       bool                      `json:"poc_enabled"`
		VerificationPlan *RiskVerificationPlanView `json:"verification_plan,omitempty"`
	}{
		RiskIntelMatchDetail: detail,
		AvailableChecks:      riskReviewAllowedChecks,
		VerifyEnabled:        cfg.verifyEnabled,
		POCEnabled:           cfg.pocEnabled,
		VerificationPlan:     plan,
	})
}

func (s *Server) transitionRiskMatchTriage(w http.ResponseWriter, r *http.Request) {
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
		State    string `json:"state"`
		Reason   string `json:"reason"`
		Revision int64  `json:"revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	match, err := pg.RiskCalendar().TransitionTriage(r.Context(), id, body.Revision, strings.TrimSpace(body.State), body.Reason, riskPrincipalID(s, r))
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	wakeRiskReviewSweep()
	writeJSON(w, http.StatusOK, match)
}

func (s *Server) updateRiskMatchEvidence(w http.ResponseWriter, r *http.Request) {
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
		EvidenceLevel       string `json:"evidence_level"`
		ExploitabilityState string `json:"exploitability_state"`
		ReferenceKind       string `json:"reference_kind"`
		ReferenceID         int64  `json:"reference_id"`
		Reason              string `json:"reason"`
		Revision            int64  `json:"revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	match, err := pg.RiskCalendar().UpdateEvidence(r.Context(), id, body.Revision, db.RiskIntelEvidenceInput{
		EvidenceLevel: body.EvidenceLevel, ExploitabilityState: body.ExploitabilityState,
		ReferenceKind: body.ReferenceKind, ReferenceID: body.ReferenceID, Reason: body.Reason,
	}, riskPrincipalID(s, r))
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	wakeRiskReviewSweep()
	writeJSON(w, http.StatusOK, match)
}

func (s *Server) linkRiskMatchFinding(w http.ResponseWriter, r *http.Request) {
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
		FindingID      int64  `json:"finding_id"`
		Note           string `json:"note"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	link, err := pg.RiskCalendar().LinkFinding(r.Context(), id, body.FindingID, body.Note, body.IdempotencyKey, riskPrincipalID(s, r))
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) createFindingFromRiskMatch(w http.ResponseWriter, r *http.Request) {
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
		TaskID         int64  `json:"task_id"`
		Note           string `json:"note"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	link, err := pg.RiskCalendar().CreateFindingFromRisk(r.Context(), id, body.TaskID, body.Note, body.IdempotencyKey, riskPrincipalID(s, r))
	if err != nil {
		riskWriteDBError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, link)
}
