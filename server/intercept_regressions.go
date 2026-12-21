package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

func (s *Server) interceptListRegressionSamples(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	q := r.URL.Query()
	ruleID, _ := strconv.ParseInt(q.Get("rule_id"), 10, 64)
	label := strings.TrimSpace(q.Get("label"))
	samples, err := pg.ListInterceptRegressionSamples(ruleID, label, atoiDefault(q.Get("limit"), 100))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"samples": samples})
}

func (s *Server) interceptCreateRegressionSample(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		PendingID int64  `json:"pending_id"`
		RuleID    *int64 `json:"rule_id"`
		Label     string `json:"label"`
		ToolName  string `json:"tool_name"`
		Input     string `json:"input"`
		Note      string `json:"note"`
		Source    string `json:"source"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	label := strings.TrimSpace(req.Label)
	if !db.ValidRegressionLabel(label) {
		writeErr(w, 400, "label must be should_block, false_positive, legit_allow or danger_baseline")
		return
	}
	if utf8Len(req.Note) > 500 {
		writeErr(w, 400, "note is too long")
		return
	}
	toolName := strings.TrimSpace(req.ToolName)
	input := req.Input
	source := strings.TrimSpace(req.Source)
	ruleID := req.RuleID
	if req.PendingID > 0 {
		pending, err := pg.LoadInterceptPendingSample(req.PendingID)
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "pending approval not found")
			return
		}
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		toolName = pending.ToolName
		input = pending.Input
		if ruleID == nil {
			ruleID = pending.RuleID
		}
		if source == "" {
			source = "pending"
		}
	}
	if source == "" {
		source = "manual"
	}
	input = strings.TrimSpace(input)
	if input == "" {
		writeErr(w, 400, "sample input cannot be empty")
		return
	}
	if utf8Len(input) > 16000 {
		writeErr(w, 400, "sample input is too long")
		return
	}
	if ruleID != nil {
		if *ruleID <= 0 {
			ruleID = nil
		} else if !s.regressionRuleExists(pg, *ruleID) {
			writeErr(w, 404, "rule not found")
			return
		}
	}
	actor := s.approvalActor(r, clientIP(r, s.trustedProxies))
	sample, inserted, err := pg.CreateInterceptRegressionSample(r.Context(), db.InterceptRegressionSample{
		RuleID:    ruleID,
		Label:     label,
		ToolName:  toolName,
		Input:     intercept.RedactRegressionInput(input),
		Note:      strings.TrimSpace(req.Note),
		Source:    source,
		CreatedBy: actor.Username,
		Redacted:  true,
	})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"sample": sample, "duplicate": !inserted})
}

func (s *Server) interceptDeleteRegressionSample(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad sample id")
		return
	}
	deleted, err := pg.DeleteInterceptRegressionSample(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !deleted {
		writeErr(w, 404, "sample not found")
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": id})
}

func (s *Server) regressionRuleExists(pg *db.DB, id int64) bool {
	rules, err := pg.ListInterceptRules()
	if err != nil {
		return false
	}
	for i := range rules {
		if rules[i].ID == id {
			return true
		}
	}
	return false
}

func utf8Len(s string) int {
	return len([]rune(s))
}
