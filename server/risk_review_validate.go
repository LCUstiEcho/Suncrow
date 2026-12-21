package server

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

type riskReviewValidatedItem struct {
	Facts             db.RiskReviewFacts
	Verdict           string
	Confidence        string
	RecommendedAction string
	Reason            string
	MissingEvidence   []string
	Citations         []db.RiskReviewCitation
	Plan              *db.RiskReviewVerificationPlan
}

type riskReviewRejectedItem struct {
	MatchID int64
	Code    string
}

type riskReviewProtocolError struct {
	Message   string
	Truncated bool
}

func (e *riskReviewProtocolError) Error() string { return e.Message }

func riskProtocolErrorf(format string, args ...any) error {
	return &riskReviewProtocolError{Message: fmt.Sprintf(format, args...)}
}

func riskProtocolErrorTruncated(err error) bool {
	protocolErr, ok := err.(*riskReviewProtocolError)
	return ok && protocolErr.Truncated
}

var riskReviewAllowedChecks = []string{"http_fingerprint", "version_probe", "nuclei_tech", "tls_cert"}

var riskReviewCVEFields = map[string]bool{
	"title": true, "description": true, "vendor": true, "product": true, "severity": true,
	"cvss": true, "epss": true, "kev": true, "kev_due_at": true, "cpes": true,
}

var riskReviewAssetFields = map[string]bool{
	"plane": true, "kind": true, "service_product": true, "service_version": true,
	"service_cpe": true, "technologies": true, "web_server": true, "app_name": true,
	"service_name": true, "archived": true,
}

var riskReviewItemKeys = map[string]bool{
	"match_id": true, "verdict": true, "confidence": true, "recommended_action": true,
	"reason": true, "missing_evidence": true, "citations": true, "verification_plan": true,
}

var riskReviewRequiredItemKeys = []string{
	"match_id", "verdict", "confidence", "recommended_action", "reason", "missing_evidence", "citations",
}

func extractRiskReviewJSON(text string) string {
	trimmed := strings.TrimSpace(text)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```JSON")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(strings.TrimSpace(trimmed), "```")
	trimmed = strings.TrimSpace(trimmed)
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start < 0 || end <= start {
		return ""
	}
	return trimmed[start : end+1]
}

func riskReviewJSONString(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", err
	}
	return s, nil
}

func validateRiskReviewOutput(text string, batch []db.RiskReviewFacts) ([]riskReviewValidatedItem, []riskReviewRejectedItem, error) {
	valid := []riskReviewValidatedItem{}
	rejected := []riskReviewRejectedItem{}
	payload := extractRiskReviewJSON(text)
	if payload == "" {
		return nil, nil, riskProtocolErrorf("model output is not a JSON object")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &top); err != nil {
		return nil, nil, riskProtocolErrorf("model output is not valid JSON: %v", err)
	}
	if len(top) != 1 {
		return nil, nil, riskProtocolErrorf("model output has unexpected top-level keys")
	}
	rawItems, ok := top["items"]
	if !ok {
		return nil, nil, riskProtocolErrorf("model output is missing items")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(rawItems, &items); err != nil {
		return nil, nil, riskProtocolErrorf("items must be an array")
	}
	byID := make(map[int64]db.RiskReviewFacts, len(batch))
	for _, facts := range batch {
		byID[facts.MatchID] = facts
	}
	if len(items) != len(batch) {
		return nil, nil, riskProtocolErrorf("items count %d does not match batch size %d", len(items), len(batch))
	}
	seen := make(map[int64]bool, len(batch))
	for index, rawItem := range items {
		var item map[string]json.RawMessage
		if err := json.Unmarshal(rawItem, &item); err != nil {
			return nil, nil, riskProtocolErrorf("item %d is not an object", index)
		}
		for key := range item {
			if !riskReviewItemKeys[key] {
				return nil, nil, riskProtocolErrorf("item %d has unexpected key %q", index, key)
			}
		}
		for _, key := range riskReviewRequiredItemKeys {
			if _, ok := item[key]; !ok {
				return nil, nil, riskProtocolErrorf("item %d is missing key %q", index, key)
			}
		}
		var matchID int64
		if err := json.Unmarshal(item["match_id"], &matchID); err != nil {
			return nil, nil, riskProtocolErrorf("item %d has an invalid match_id", index)
		}
		facts, exists := byID[matchID]
		if !exists {
			return nil, nil, riskProtocolErrorf("item %d references a match_id outside this batch", index)
		}
		if seen[matchID] {
			return nil, nil, riskProtocolErrorf("item %d repeats match_id %d", index, matchID)
		}
		seen[matchID] = true

		reason, err := riskReviewJSONString(item["reason"])
		if err != nil {
			return nil, nil, riskProtocolErrorf("item %d reason must be a string", index)
		}
		missing := []string{}
		if strings.TrimSpace(string(item["missing_evidence"])) != "null" {
			if err := json.Unmarshal(item["missing_evidence"], &missing); err != nil {
				return nil, nil, riskProtocolErrorf("item %d missing_evidence must be a string array", index)
			}
		}
		var rawCitations []json.RawMessage
		if err := json.Unmarshal(item["citations"], &rawCitations); err != nil {
			return nil, nil, riskProtocolErrorf("item %d citations must be an array", index)
		}
		var plan *db.RiskReviewVerificationPlan
		if rawPlan, ok := item["verification_plan"]; ok && strings.TrimSpace(string(rawPlan)) != "null" {
			var planMap map[string]json.RawMessage
			if err := json.Unmarshal(rawPlan, &planMap); err != nil {
				return nil, nil, riskProtocolErrorf("item %d verification_plan must be an object", index)
			}
			for key := range planMap {
				if key != "goal" && key != "checks" {
					return nil, nil, riskProtocolErrorf("item %d verification_plan has unexpected key %q", index, key)
				}
			}
			goal := ""
			if rawGoal, ok := planMap["goal"]; ok {
				if goal, err = riskReviewJSONString(rawGoal); err != nil {
					return nil, nil, riskProtocolErrorf("item %d verification_plan.goal must be a string", index)
				}
			}
			checks := []string{}
			if rawChecks, ok := planMap["checks"]; ok && strings.TrimSpace(string(rawChecks)) != "null" {
				if err := json.Unmarshal(rawChecks, &checks); err != nil {
					return nil, nil, riskProtocolErrorf("item %d verification_plan.checks must be a string array", index)
				}
			}
			requested := map[string]bool{}
			for _, check := range checks {
				requested[strings.TrimSpace(check)] = true
			}
			filtered := make([]string, 0, len(riskReviewAllowedChecks))
			for _, check := range riskReviewAllowedChecks {
				if requested[check] && len(filtered) < 6 {
					filtered = append(filtered, check)
				}
			}
			if len(filtered) > 0 {
				plan = &db.RiskReviewVerificationPlan{Goal: truncateRunesLocal(strings.TrimSpace(goal), 300), Checks: filtered}
			}
		}

		verdictRaw, vErr := riskReviewJSONString(item["verdict"])
		confidenceRaw, cErr := riskReviewJSONString(item["confidence"])
		actionRaw, aErr := riskReviewJSONString(item["recommended_action"])
		if vErr != nil || cErr != nil || aErr != nil ||
			!riskReviewVerdictAllowed(verdictRaw) || !riskReviewConfidenceAllowed(confidenceRaw) || !riskReviewActionAllowed(actionRaw) {
			rejected = append(rejected, riskReviewRejectedItem{MatchID: matchID, Code: "invalid_enum"})
			continue
		}
		if strings.TrimSpace(reason) == "" {
			rejected = append(rejected, riskReviewRejectedItem{MatchID: matchID, Code: "empty_reason"})
			continue
		}
		citations := make([]db.RiskReviewCitation, 0, len(rawCitations))
		citationInvalid := false
		hasFactCitation := false
		for _, rawCitation := range rawCitations {
			var cm map[string]json.RawMessage
			if err := json.Unmarshal(rawCitation, &cm); err != nil {
				citationInvalid = true
				break
			}
			for key := range cm {
				if key != "kind" && key != "ref" {
					citationInvalid = true
				}
			}
			kind, kErr := riskReviewJSONString(cm["kind"])
			if kErr != nil || citationInvalid {
				citationInvalid = true
				break
			}
			var ref db.RiskReviewRef
			if rErr := json.Unmarshal(cm["ref"], &ref); rErr != nil {
				citationInvalid = true
				break
			}
			refText := strings.TrimSpace(string(ref))
			validCitation := riskReviewCitationValid(facts, kind, refText)
			if !validCitation {
				citationInvalid = true
				break
			}
			switch kind {
			case "match_reason", "cve_field", "asset_field":
				hasFactCitation = true
			}
			citations = append(citations, db.RiskReviewCitation{Kind: kind, Ref: ref})
		}
		if len(rawCitations) == 0 || citationInvalid {
			rejected = append(rejected, riskReviewRejectedItem{MatchID: matchID, Code: "invalid_citation"})
			continue
		}
		if verdictRaw == "likely_not_applicable" && !hasFactCitation {
			rejected = append(rejected, riskReviewRejectedItem{MatchID: matchID, Code: "negative_without_fact"})
			continue
		}
		if len(missing) > 10 {
			missing = missing[:10]
		}
		for i := range missing {
			missing[i] = truncateRunesLocal(strings.TrimSpace(missing[i]), 200)
		}
		valid = append(valid, riskReviewValidatedItem{
			Facts: facts, Verdict: verdictRaw, Confidence: confidenceRaw, RecommendedAction: actionRaw,
			Reason:          truncateRunesLocal(strings.TrimSpace(reason), 800),
			MissingEvidence: missing, Citations: citations, Plan: plan,
		})
	}
	if len(seen) != len(batch) {
		return nil, nil, riskProtocolErrorf("items do not cover the whole batch")
	}
	return valid, rejected, nil
}

func riskReviewVerdictAllowed(v string) bool {
	switch v {
	case "likely_affected", "needs_verification", "likely_not_applicable", "already_covered":
		return true
	}
	return false
}

func riskReviewConfidenceAllowed(v string) bool {
	return v == "low" || v == "medium" || v == "high"
}

func riskReviewActionAllowed(v string) bool {
	switch v {
	case "verify", "close", "ignore", "link_finding", "none":
		return true
	}
	return false
}

func riskReviewCitationValid(facts db.RiskReviewFacts, kind, ref string) bool {
	switch kind {
	case "match_reason":
		for _, reason := range facts.MatchReasons {
			if reason == ref {
				return true
			}
		}
		return false
	case "cve_field":
		return riskReviewCVEFields[ref]
	case "asset_field":
		return riskReviewAssetFields[ref]
	case "finding":
		id, err := strconv.ParseInt(ref, 10, 64)
		if err != nil {
			return false
		}
		for _, f := range facts.LinkedFindings {
			if f.ID == id {
				return true
			}
		}
		return false
	case "observation", "retest":
		id, err := strconv.ParseInt(ref, 10, 64)
		if err != nil {
			return false
		}
		for _, ev := range facts.RecentEvidence {
			if ev.Kind == kind && ev.ID == id {
				return true
			}
		}
		return false
	}
	return false
}

func truncateRunesLocal(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
