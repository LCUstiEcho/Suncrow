package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	maxFindingCaseRequestBytes = 2 << 20
	maxFindingCaseSmallBytes   = 256 << 10
)

// findingDTOStandaloneID returns the standalone findings-table id carried by a
// FindingDTO. Task-node rows use ID as the exploration node id, so ID must never
// be used as a fallback: it could collide with an unrelated standalone finding.
func findingDTOStandaloneID(d FindingDTO) int64 {
	raw := strings.TrimSpace(d.FindingID)
	if raw == "" {
		return 0
	}
	id, _ := strconv.ParseInt(raw, 10, 64)
	return id
}

func (s *Server) findingCaseIDsByIds(ids []int64) map[int64]int64 {
	if s == nil || s.m == nil || s.m.pg == nil || len(ids) == 0 {
		return nil
	}
	cases, err := s.m.pg.FindingCaseIDsByFindingIDs(ids)
	if err != nil {
		log.Printf("[finding-case] batch lookup: %v", err)
		return nil
	}
	return cases
}

// attachFindingCaseIDs fills FindingCaseID for a DTO batch with one DB query.
func (s *Server) attachFindingCaseIDs(dtos []FindingDTO) {
	if len(dtos) == 0 {
		return
	}
	ids := make([]int64, 0, len(dtos))
	for _, d := range dtos {
		if id := findingDTOStandaloneID(d); id > 0 {
			ids = append(ids, id)
		}
	}
	cases := s.findingCaseIDsByIds(ids)
	if len(cases) == 0 {
		return
	}
	for i := range dtos {
		if id := findingDTOStandaloneID(dtos[i]); id > 0 {
			if caseID := cases[id]; caseID > 0 {
				dtos[i].FindingCaseID = i64s(caseID)
			}
		}
	}
}

func (s *Server) attachFindingCaseID(dto *FindingDTO) {
	if dto == nil {
		return
	}
	id := findingDTOStandaloneID(*dto)
	if id <= 0 {
		return
	}
	if cases := s.findingCaseIDsByIds([]int64{id}); cases[id] > 0 {
		dto.FindingCaseID = i64s(cases[id])
	}
}

func parseFindingCaseID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue(name)), 10, 64)
	return id, err == nil && id > 0
}

func decodeFindingCaseBody(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := decode(w, r, dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		}
		return false
	}
	return true
}

func (s *Server) findingCaseActor(r *http.Request) string {
	if p := s.requestPrincipal(r); p != nil && p.User != nil && strings.TrimSpace(p.User.Username) != "" {
		return p.User.Username
	}
	if actor := strings.TrimSpace(s.approver(r)); actor != "" {
		return actor
	}
	return "operator"
}

func (s *Server) auditFindingCase(r *http.Request, action string, taskID, caseID int64, after map[string]any) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	actor := s.findingCaseActor(r)
	var userID *int64
	if p := s.requestPrincipal(r); p != nil && p.User != nil && p.User.ID > 0 {
		id := p.User.ID
		userID = &id
	}
	if after == nil {
		after = map[string]any{}
	}
	after["task_id"] = taskID
	after["case_id"] = caseID
	_ = s.m.pg.RecordUserAudit(userID, actor, action, fmt.Sprintf("finding_case:%d", caseID), nil, after, clientIP(r, s.trustedProxies))
}

func writeFindingCaseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrFindingCaseVersionConflict), errors.Is(err, db.ErrFindingCaseConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrFindingCaseNotFound), errors.Is(err, db.ErrFindingNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrFindingCaseInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) findingCasesReady(w http.ResponseWriter) bool {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return false
	}
	return true
}

type findingCaseRelationBody struct {
	FindingA     int64    `json:"finding_a"`
	FindingB     int64    `json:"finding_b"`
	RelationKind string   `json:"relation_kind"`
	Direction    string   `json:"direction"`
	Rationale    string   `json:"rationale"`
	Confidence   *float64 `json:"confidence"`
}

func relationInputs(in []findingCaseRelationBody) []db.FindingCaseRelationInput {
	out := make([]db.FindingCaseRelationInput, 0, len(in))
	for _, r := range in {
		out = append(out, db.FindingCaseRelationInput{
			FindingA: r.FindingA, FindingB: r.FindingB, RelationKind: r.RelationKind,
			Direction: r.Direction, Rationale: r.Rationale, Confidence: r.Confidence,
		})
	}
	return out
}

// ---------------------------------------------------------------------------
// Global issue endpoints
// ---------------------------------------------------------------------------

func (s *Server) listGlobalFindingCases(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	q := r.URL.Query()
	filter := findingCaseListFilterFromQuery(q)
	items, total, err := s.m.pg.ListFindingCasesGlobalFiltered(filter)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  filter.Limit,
		"offset": filter.Offset,
	})
}

func (s *Server) globalFindingCaseStats(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	st, err := s.m.pg.FindingCaseGlobalStatsFiltered(findingCaseListFilterFromQuery(r.URL.Query()))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// findingCaseListFilterFromQuery parses the shared issue-list / stats filter.
// Unknown enum values are passed through and simply match nothing.
func findingCaseListFilterFromQuery(q url.Values) db.FindingCaseListFilter {
	f := db.FindingCaseListFilter{
		State:              q.Get("state"),
		Severity:           q.Get("severity"),
		GroupKind:          q.Get("group_kind"),
		ReportState:        q.Get("report_state"),
		Status:             normFilter(q.Get("status")),
		VerificationStatus: normFilter(q.Get("verification_status")),
		VulnClass:          normFilter(q.Get("vulnclass")),
		TaskID:             normFilter(q.Get("task_id")),
		Query:              q.Get("q"),
		Sort:               q.Get("sort"),
		Limit:              findingPaginationParam(q.Get("limit"), 50, 200),
	}
	if raw := strings.TrimSpace(q.Get("company")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			f.CompanyID = v
		}
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			f.Offset = v
		}
	}
	return f
}

func (s *Server) createGlobalFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	var body struct {
		Title      string                    `json:"title"`
		Summary    string                    `json:"summary"`
		FindingIDs []int64                   `json:"finding_ids"`
		Relations  []findingCaseRelationBody `json:"relations"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseRequestBytes) {
		return
	}
	actor := s.findingCaseActor(r)
	c, err := s.m.pg.CreateGlobalFindingCase(actor, body.Title, body.Summary, body.FindingIDs, relationInputs(body.Relations))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.create", c.TaskID, c.ID, map[string]any{
		"finding_ids": body.FindingIDs,
		"title":       c.Title,
	})
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) getFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	c, err := s.m.pg.GetFindingCaseByID(caseID)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) mergeIntoFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		FindingIDs   []int64                   `json:"finding_ids"`
		Relations    []findingCaseRelationBody `json:"relations"`
		SourceCaseID int64                     `json:"source_case_id"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseRequestBytes) {
		return
	}
	actor := s.findingCaseActor(r)
	var (
		c   *db.FindingCase
		err error
	)
	switch {
	case body.SourceCaseID > 0:
		c, err = s.m.pg.MergeFindingCases(caseID, body.SourceCaseID, relationInputs(body.Relations), actor)
	case len(body.Relations) == 0:
		// Legacy panel request: findings only -> legacy_manual edges to the anchor.
		c, err = s.m.pg.MergeIntoGlobalFindingCaseLegacy(caseID, body.FindingIDs, actor)
	default:
		c, err = s.m.pg.MergeIntoGlobalFindingCase(caseID, body.FindingIDs, relationInputs(body.Relations), actor)
	}
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.merge", c.TaskID, caseID, map[string]any{
		"finding_ids":    body.FindingIDs,
		"source_case_id": body.SourceCaseID,
	})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) detachFindingCaseMember(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		FindingID int64  `json:"finding_id"`
		Reason    string `json:"reason"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	if body.FindingID <= 0 {
		writeErr(w, http.StatusBadRequest, "finding_id is required")
		return
	}
	if strings.TrimSpace(body.Reason) == "" {
		writeErr(w, http.StatusBadRequest, "reason is required to detach a finding")
		return
	}
	c, err := s.m.pg.DetachFindingFromCaseGlobal(caseID, body.FindingID, body.Reason, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.detach", c.TaskID, caseID, map[string]any{
		"finding_id": body.FindingID,
		"reason":     strings.TrimSpace(body.Reason),
		"state":      c.State,
	})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) dissolveFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
			return
		}
	}
	c, err := s.m.pg.DissolveFindingCase(caseID, s.findingCaseActor(r), body.Reason)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.dissolve", c.TaskID, caseID, map[string]any{"state": c.State})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) splitFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		FindingIDs []int64                   `json:"finding_ids"`
		Relations  []findingCaseRelationBody `json:"relations"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseRequestBytes) {
		return
	}
	c, err := s.m.pg.SplitFindingCaseMembers(caseID, body.FindingIDs, relationInputs(body.Relations), s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.split", c.TaskID, c.ID, map[string]any{
		"source_case_id": caseID,
		"finding_ids":    body.FindingIDs,
	})
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) patchFindingCaseMeta(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		ExpectedVersion  int64   `json:"expected_version"`
		Title            *string `json:"title"`
		Summary          *string `json:"summary"`
		RootCause        *string `json:"root_cause"`
		RelationSummary  *string `json:"relation_summary"`
		PrimaryFindingID *int64  `json:"primary_finding_id"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	if body.Title == nil && body.Summary == nil && body.RootCause == nil && body.RelationSummary == nil && body.PrimaryFindingID == nil {
		writeErr(w, http.StatusBadRequest, "at least one metadata field must be provided")
		return
	}
	c, err := s.m.pg.UpdateFindingCaseMeta(caseID, body.ExpectedVersion, db.FindingCaseMetaPatch{
		Title: body.Title, Summary: body.Summary, RootCause: body.RootCause,
		RelationSummary: body.RelationSummary, PrimaryFindingID: body.PrimaryFindingID,
	}, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.meta_update", c.TaskID, caseID, map[string]any{"version": c.Version})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) confirmFindingCaseSeverity(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		Severity  string `json:"severity"`
		Rationale string `json:"rationale"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	c, err := s.m.pg.ConfirmFindingCaseSeverity(caseID, body.Severity, body.Rationale, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.severity_confirm", c.TaskID, caseID, map[string]any{
		"severity": c.Severity, "rationale": strings.TrimSpace(body.Rationale),
	})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) resetFindingCaseSeverity(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	c, err := s.m.pg.ResetFindingCaseSeverity(caseID, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.severity_reset", c.TaskID, caseID, map[string]any{"severity": c.Severity})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) addFindingCaseRelation(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body findingCaseRelationBody
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	c, err := s.m.pg.AddFindingCaseRelation(caseID, relationInputs([]findingCaseRelationBody{body})[0], s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.relation_add", c.TaskID, caseID, map[string]any{
		"finding_a": body.FindingA, "finding_b": body.FindingB, "relation_kind": body.RelationKind,
	})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) removeFindingCaseRelation(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	relationID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("relation_id")), 10, 64)
	if err != nil || relationID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid relation id")
		return
	}
	c, err := s.m.pg.RemoveFindingCaseRelation(caseID, relationID, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.relation_remove", c.TaskID, caseID, map[string]any{"relation_id": relationID})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) reviewFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		FindingID         int64  `json:"finding_id"`
		Decision          string `json:"decision"`
		Reason            string `json:"reason"`
		RootCauseEvidence string `json:"root_cause_evidence"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	if body.FindingID <= 0 {
		writeErr(w, http.StatusBadRequest, "finding_id is required")
		return
	}
	decision := strings.ToLower(strings.TrimSpace(body.Decision))
	if decision != db.FindingCaseDecisionMerged && decision != db.FindingCaseDecisionIndependent {
		writeErr(w, http.StatusBadRequest, "decision must be merged or independent")
		return
	}
	c, err := s.m.pg.GetFindingCaseByID(caseID)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	review, err := s.m.pg.RecordFindingCaseReviewGlobal(caseID, body.FindingID, decision, body.Reason, body.RootCauseEvidence, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.review", c.TaskID, caseID, map[string]any{
		"finding_id":          body.FindingID,
		"decision":            review.Decision,
		"requested":           decision,
		"downgraded":          decision != review.Decision,
		"root_cause_provided": strings.TrimSpace(body.RootCauseEvidence) != "",
	})
	writeJSON(w, http.StatusOK, review)
}

// updateFindingCaseReport keeps the legacy combined patch body
// (expected_version + title/summary/severity/report) working while the new
// report-only body (expected_report_version + report) writes a new immutable
// report version.
func (s *Server) updateFindingCaseReport(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	var body struct {
		ExpectedVersion       *int64  `json:"expected_version"`
		ExpectedReportVersion *int64  `json:"expected_report_version"`
		Title                 *string `json:"title"`
		Summary               *string `json:"summary"`
		Severity              *string `json:"severity"`
		Report                *string `json:"report"`
		Note                  *string `json:"note"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseRequestBytes) {
		return
	}
	if body.Title == nil && body.Summary == nil && body.Severity == nil && body.Report == nil {
		writeErr(w, http.StatusBadRequest, "at least one of title, summary, severity or report must be provided")
		return
	}
	actor := s.findingCaseActor(r)
	current, err := s.m.pg.GetFindingCaseByID(caseID)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	if body.Report != nil {
		expected := current.ReportVersion
		if body.ExpectedReportVersion != nil {
			expected = *body.ExpectedReportVersion
		} else if body.ExpectedVersion != nil {
			expected = *body.ExpectedVersion
		} else {
			writeErr(w, http.StatusBadRequest, "expected_report_version is required")
			return
		}
		if expected < 0 {
			writeErr(w, http.StatusBadRequest, "expected_report_version must not be negative")
			return
		}
		note := ""
		if body.Note != nil {
			note = *body.Note
		}
		current, err = s.m.pg.UpdateFindingCaseReportManual(caseID, expected, *body.Report, actor, note)
		if err != nil {
			writeFindingCaseError(w, err)
			return
		}
	}
	if body.Title != nil || body.Summary != nil {
		patch := db.FindingCaseMetaPatch{}
		if body.Title != nil {
			patch.Title = body.Title
		}
		if body.Summary != nil {
			patch.Summary = body.Summary
		}
		current, err = s.m.pg.UpdateFindingCaseMeta(caseID, current.Version, patch, actor)
		if err != nil {
			writeFindingCaseError(w, err)
			return
		}
	}
	if body.Severity != nil {
		want := strings.ToLower(strings.TrimSpace(*body.Severity))
		if want != "" && want != strings.ToLower(strings.TrimSpace(current.Severity)) {
			current, err = s.m.pg.ConfirmFindingCaseSeverity(caseID, want, "manual report panel", actor)
			if err != nil {
				writeFindingCaseError(w, err)
				return
			}
		}
	}
	s.auditFindingCase(r, "finding_case.report_update", current.TaskID, caseID, map[string]any{
		"report_version": current.ReportVersion,
		"title":          current.Title,
		"severity":       current.Severity,
	})
	writeJSON(w, http.StatusOK, current)
}

func (s *Server) generateFindingCaseReport(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	if _, err := s.m.pg.GetFindingCaseByID(caseID); err != nil {
		writeFindingCaseError(w, err)
		return
	}
	if err := s.m.pg.QueueFindingCaseReport(caseID); err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.report_generate", 0, caseID, map[string]any{"status": db.ReportStatusQueued})
	writeJSON(w, http.StatusAccepted, map[string]any{"status": db.ReportStatusQueued})
}

func (s *Server) restoreAutoFindingCaseReport(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	c, err := s.m.pg.SetFindingCaseReportModeAuto(caseID, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) listFindingCaseReportVersions(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	if _, err := s.m.pg.GetFindingCaseByID(caseID); err != nil {
		writeFindingCaseError(w, err)
		return
	}
	items, err := s.m.pg.ListFindingCaseReportVersions(caseID)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getFindingCaseReportVersion(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	version, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("version")), 10, 64)
	if err != nil || version <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid report version")
		return
	}
	lang := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
	v, err := s.m.pg.GetFindingCaseReportVersion(caseID, version, lang)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	if (lang == "zh" || lang == "zh-cn" || lang == "zh-hans") && strings.TrimSpace(v.ReportZH) == "" && strings.TrimSpace(v.Report) != "" {
		if provider, _, ok := s.globalProvider(); ok {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), findingReportZHMaxTimeout)
			translated, terr := translateFindingReport(ctx, provider, v.Report)
			cancel()
			if terr != nil {
				log.Printf("[finding-case] translate report version %d/%d: %v", caseID, version, terr)
			} else if perr := s.m.pg.PutFindingCaseReportTranslation(v.ID, lang, translated, "auto-ai", "", ""); perr != nil {
				log.Printf("[finding-case] persist report translation: %v", perr)
			} else {
				v.ReportZH = translated
			}
		}
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) restoreFindingCaseReportVersion(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	version, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("version")), 10, 64)
	if err != nil || version <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid report version")
		return
	}
	c, err := s.m.pg.RestoreFindingCaseReportVersion(caseID, version, s.findingCaseActor(r))
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.report_restore", c.TaskID, caseID, map[string]any{
		"restored_from": version, "report_version": c.ReportVersion,
	})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) recomputeFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	c, err := s.m.pg.RecomputeFindingCase(caseID)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) getFindingCaseReconcile(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	last, err := s.m.pg.LastFindingCaseReconcile()
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	repairs, err := s.m.pg.ListFindingCaseReconcileRepairs(50)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"last": last, "repairs": repairs})
}

func (s *Server) runFindingCaseReconcile(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	limit := findingPaginationParam(r.URL.Query().Get("limit"), 200, 1000)
	res, err := s.m.pg.ReconcileFindingCases(limit)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.reconcile_run", 0, 0, map[string]any{
		"checked": res.Checked, "repaired": res.Repaired, "splits": res.Splits, "dissolved": res.Dissolved,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) getFindingCaseAssetTree(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	caseID, ok := parseFindingCaseID(r, "case_id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid finding case id")
		return
	}
	tree, err := s.m.pg.BuildFindingCaseAssetTree(caseID)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tree)
}

func (s *Server) batchFindingCaseAction(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	var body struct {
		Action  string  `json:"action"`
		CaseIDs []int64 `json:"case_ids"`
		Reason  string  `json:"reason"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	res, err := s.m.pg.BatchFindingCaseAction(body.Action, body.CaseIDs, s.findingCaseActor(r), body.Reason)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.batch_"+res.Action, 0, 0, map[string]any{
		"requested": res.Requested, "succeeded": res.Succeeded, "failed": res.Failed,
	})
	writeJSON(w, http.StatusOK, res)
}

// ---------------------------------------------------------------------------
// Suggestions (rule / AI proposals; never applied automatically when AI)
// ---------------------------------------------------------------------------

func (s *Server) listFindingCaseSuggestions(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	limit := findingPaginationParam(r.URL.Query().Get("limit"), 50, 200)
	items, err := s.m.pg.ListFindingCaseSuggestions(state, limit)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) runFindingCaseRuleSuggestions(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	res, err := s.m.pg.RunFindingCaseRuleSuggestions(limit)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.rule_suggestions_run", 0, 0, map[string]any{
		"candidates": res.Candidates, "created": res.Created, "auto_accepted": res.AutoAccepted,
		"composite_candidates": res.CompositeCandidates, "composite_created": res.CompositeCreated,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) getFindingCaseRuleSettings(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	enabled, err := s.m.pg.FindingCaseRuleAutoAccept()
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"auto_accept": enabled})
}

func (s *Server) setFindingCaseRuleSettings(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	var body struct {
		AutoAccept bool `json:"auto_accept"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	if err := s.m.pg.SetFindingCaseRuleAutoAccept(body.AutoAccept); err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.rule_settings_update", 0, 0, map[string]any{"auto_accept": body.AutoAccept})
	writeJSON(w, http.StatusOK, map[string]any{"auto_accept": body.AutoAccept})
}

func (s *Server) decideFindingCaseSuggestion(w http.ResponseWriter, r *http.Request, accept bool) {
	if !s.findingCasesReady(w) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid suggestion id")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
			return
		}
	}
	sg, err := s.m.pg.DecideFindingCaseSuggestion(id, accept, s.findingCaseActor(r), body.Reason)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sg)
}

func (s *Server) acceptFindingCaseSuggestion(w http.ResponseWriter, r *http.Request) {
	s.decideFindingCaseSuggestion(w, r, true)
}

func (s *Server) rejectFindingCaseSuggestion(w http.ResponseWriter, r *http.Request) {
	s.decideFindingCaseSuggestion(w, r, false)
}

// ---------------------------------------------------------------------------
// Legacy task-scoped endpoints (kept for the old task panel)
// ---------------------------------------------------------------------------

func (s *Server) listFindingCases(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok || t == nil {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid task id")
		return
	}
	limit := findingPaginationParam(r.URL.Query().Get("limit"), 50, 200)
	cases, err := s.m.pg.ListGlobalFindingCasesForTask(taskID, limit)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	for _, c := range cases {
		c.TaskID = taskID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"task_id": i64s(taskID),
		"items":   cases,
	})
}

func (s *Server) createFindingCase(w http.ResponseWriter, r *http.Request) {
	if !s.findingCasesReady(w) {
		return
	}
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok || t == nil {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	taskID, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid task id")
		return
	}
	var body struct {
		FindingIDs []int64 `json:"finding_ids"`
		Title      string  `json:"title"`
		Summary    string  `json:"summary"`
		Severity   string  `json:"severity"`
	}
	if !decodeFindingCaseBody(w, r, &body, maxFindingCaseSmallBytes) {
		return
	}
	c, err := s.m.pg.CreateFindingCase(taskID, body.Title, body.Summary, body.Severity, s.findingCaseActor(r), body.FindingIDs)
	if err != nil {
		writeFindingCaseError(w, err)
		return
	}
	s.auditFindingCase(r, "finding_case.create", taskID, c.ID, map[string]any{
		"finding_ids": body.FindingIDs,
		"title":       c.Title,
	})
	writeJSON(w, http.StatusCreated, c)
}
