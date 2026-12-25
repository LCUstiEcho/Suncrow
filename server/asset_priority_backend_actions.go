package server

import (
	"context"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// priorityBackendActionInput describes one backend-initiated verification
// outcome that should land in asset_entry_action_log. Backend runners execute
// outside the agent tool wrapper, so without this bridge their observations,
// failures and POC confirmations would never cool down or refresh an entry's
// priority.
type priorityBackendActionInput struct {
	AssetRefID        int64
	RawURL            string
	ServiceKey        string
	TaskID            *int64
	ActionID          string
	ActionType        string
	CheckCategories   []string
	Result            string
	ExecutedAt        time.Time
	EvidenceIDs       []any
	NewFactCount      int
	NewCandidateCount int
	NewFindingCount   int
	ErrorText         string
}

func (s *Server) recordPriorityBackendAction(in priorityBackendActionInput) {
	if s == nil || s.m == nil || s.m.pg == nil || in.AssetRefID <= 0 {
		return
	}
	as := s.assetStore()
	if as == nil {
		return
	}
	ids, err := as.ResolveExternalPriorityAssetRefs(0, []int64{in.AssetRefID})
	if err != nil {
		log.Printf("[asset-priority] resolve external ref %d for backend action: %v", in.AssetRefID, err)
		return
	}
	if len(ids) == 0 {
		return
	}
	assetID := ids[0]
	kind, key, err := as.ResolveAssetPriorityEntryKey(assetID, in.RawURL, in.ServiceKey)
	if err != nil {
		log.Printf("[asset-priority] resolve entry key asset=%d: %v", assetID, err)
		kind, key = "asset", "self"
	}
	executedAt := in.ExecutedAt
	if executedAt.IsZero() {
		executedAt = time.Now().UTC()
	}
	_, err = as.RecordAssetEntryAction(db.AssetEntryActionInput{
		ActionID: in.ActionID, AssetID: assetID, EntryKind: kind, EntryKey: key,
		TaskID: in.TaskID, ActionType: in.ActionType, CheckCategories: in.CheckCategories,
		Result: in.Result, ExecutedAt: &executedAt, NewEvidenceIDs: in.EvidenceIDs,
		NewFactCount: in.NewFactCount, NewCandidateCount: in.NewCandidateCount,
		NewFindingCount: in.NewFindingCount, ErrorText: in.ErrorText,
	})
	if err != nil {
		log.Printf("[asset-priority] record backend action %s asset=%d: %v", in.ActionID, assetID, err)
	}
}

// priorityBackendServiceKey builds the normalized host:port/protocol entry key
// for a host-and-port target. It returns "" when either part is missing.
func priorityBackendServiceKey(host string, port int, protocol string) string {
	host = strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if host == "" || port <= 0 || port > 65535 {
		return ""
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		protocol = "tcp"
	}
	return net.JoinHostPort(host, strconv.Itoa(port)) + "/" + protocol
}

// priorityBackendFailureResult maps a verification error code to the result
// values accepted by the action log.
func priorityBackendFailureResult(code string) string {
	lower := strings.ToLower(strings.TrimSpace(code))
	switch {
	case strings.Contains(lower, "rate") || strings.Contains(lower, "throttl") || strings.Contains(lower, "429"):
		return "rate_limited"
	case strings.Contains(lower, "auth") || strings.Contains(lower, "policy") || strings.Contains(lower, "denied") ||
		strings.Contains(lower, "forbidden") || strings.Contains(lower, "scope") || strings.Contains(lower, "blocked") ||
		strings.Contains(lower, "cancel") || strings.Contains(lower, "disabled") || strings.Contains(lower, "unsupported"):
		return "blocked"
	default:
		return "failed"
	}
}

func priorityVerifyCheckCategories(checks []string) []string {
	out := []string{"finding_evidence"}
	seen := map[string]bool{"finding_evidence": true}
	add := func(values ...string) {
		for _, value := range values {
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			out = append(out, value)
		}
	}
	for _, check := range checks {
		switch strings.ToLower(strings.TrimSpace(check)) {
		case riskVerifyCheckHTTPFingerprint:
			add("http_profile", "status", "headers")
		case riskVerifyCheckVersionProbe:
			add("service_fingerprint", "version", "product")
		case riskVerifyCheckNucleiTech:
			add("technology", "vulnerability_template")
		case riskVerifyCheckTLSCert:
			add("tls")
		}
	}
	return out
}

// recordRiskVerifySuccess writes the action for a request that produced a
// read-only verification observation.
func (s *Server) recordRiskVerifySuccess(req *db.RiskVerificationRequest, target *db.RiskVerificationTarget, observationID int64) {
	if req == nil || target == nil {
		return
	}
	s.recordPriorityBackendAction(priorityBackendActionInput{
		AssetRefID: req.AssetRefID,
		RawURL:     target.URL, ServiceKey: priorityBackendServiceKey(target.IP, target.Port, "tcp"),
		TaskID: req.TaskID, ActionID: fmt.Sprintf("risk-verify:request:%d", req.ID),
		ActionType: "review_finding_evidence", CheckCategories: priorityVerifyCheckCategories(target.Checks),
		Result: "success", ExecutedAt: time.Now().UTC(),
		EvidenceIDs: []any{observationID}, NewFactCount: 1,
	})
}

// recordRiskVerifyFailure writes the action for a request that ended without
// an observation. The target lookup is best effort so the action can still be
// scoped to the matched entry when the request row is readable.
func (s *Server) recordRiskVerifyFailure(ctx context.Context, req *db.RiskVerificationRequest, code, message string) {
	if req == nil {
		return
	}
	var target *db.RiskVerificationTarget
	if s != nil && s.m != nil && s.m.pg != nil {
		if tgt, err := s.m.PG().RiskCalendar().GetRiskVerificationTarget(ctx, req.ID); err == nil {
			target = tgt
		}
	}
	in := priorityBackendActionInput{
		AssetRefID: req.AssetRefID, TaskID: req.TaskID,
		ActionID:   fmt.Sprintf("risk-verify:request:%d", req.ID),
		ActionType: "review_finding_evidence", CheckCategories: []string{"finding_evidence"},
		Result: priorityBackendFailureResult(code), ExecutedAt: time.Now().UTC(),
		ErrorText: strings.TrimSpace(code + ": " + message),
	}
	if target != nil {
		in.RawURL = target.URL
		in.ServiceKey = priorityBackendServiceKey(target.IP, target.Port, "tcp")
		in.CheckCategories = priorityVerifyCheckCategories(target.Checks)
	}
	s.recordPriorityBackendAction(in)
}

// recordRiskValidationOutcome writes the action for one POC validation job.
// result must be one of the action-log result values.
func (s *Server) recordRiskValidationOutcome(job *db.RiskValidationJob, facts *db.RiskReviewFacts, result string, candidateID int64, code, message string) {
	if job == nil {
		return
	}
	in := priorityBackendActionInput{
		AssetRefID: job.AssetRefID, ActionID: fmt.Sprintf("risk-poc:validation:%d", job.ID),
		ActionType:      "review_finding_evidence",
		CheckCategories: []string{"finding_evidence", "vulnerability_template", "poc_validation"},
		Result:          result, ExecutedAt: time.Now().UTC(),
	}
	if facts != nil {
		in.RawURL = facts.AssetURL
		in.ServiceKey = priorityBackendServiceKey(facts.AssetIP, facts.AssetPort, "tcp")
	}
	if result == "success" {
		in.NewFactCount = 1
		if candidateID > 0 {
			in.NewCandidateCount = 1
			in.EvidenceIDs = []any{candidateID}
		}
	}
	if code != "" || message != "" {
		in.ErrorText = strings.TrimSpace(strings.TrimSpace(code) + ": " + strings.TrimSpace(message))
	}
	s.recordPriorityBackendAction(in)
}
