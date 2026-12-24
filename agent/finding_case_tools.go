package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
)

const findingCaseAgentSuggestionPromptVersion = "agent-finding-case-suggestion-v1"

func (t *ToolSet) findingCaseDB() *db.DB {
	if t == nil || t.as == nil {
		return nil
	}
	return t.as.DB()
}

func (t *ToolSet) findingCaseReady() (*db.DB, error) {
	if t.taskID <= 0 {
		return nil, fmt.Errorf("finding cases require a task context")
	}
	d := t.findingCaseDB()
	if d == nil {
		return nil, fmt.Errorf("finding cases require the task database")
	}
	return d, nil
}

func (t *ToolSet) findingCaseListTool() actool.CoreTool {
	return t.readExpTool("list_finding_cases",
		"List finding issues visible to this task (groups of findings related by a recorded relation: fingerprint duplicate, same root cause, composite escalation or manual relation). Read-only.",
		obj(map[string]any{"limit": intp("maximum issues to return (default 50, max 200)")}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			d, err := t.findingCaseReady()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var a struct {
				Limit int `json:"limit"`
			}
			_ = json.Unmarshal(in, &a)
			cases, err := d.ListFindingCases(t.taskID, a.Limit)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{"cases": cases})
		})
}

func (t *ToolSet) findingCaseGetTool() actool.CoreTool {
	return t.readExpTool("get_finding_case",
		"Read one finding issue with its members, relation edges, consolidated report and report_version, status fields, recent audit events and per-finding reviews. Read-only.",
		obj(map[string]any{"case_id": idp("finding issue id")}, "case_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			d, err := t.findingCaseReady()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var a struct {
				CaseID int64 `json:"case_id"`
			}
			if err := json.Unmarshal(in, &a); err != nil || a.CaseID <= 0 {
				return actool.Errorf("case_id is required"), nil
			}
			c, err := d.GetFindingCase(t.taskID, a.CaseID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(c)
		})
}

// findingCaseReviewTool records a per-finding review verdict as evidence. It
// never changes membership, relations, severity or the consolidated report.
func (t *ToolSet) findingCaseReviewTool() actool.CoreTool {
	return t.writeExpTool("review_finding_case",
		"Record a per-finding semantic review for an issue member: decision merged or independent, with reason and the observed root_cause_evidence. Reviews are evidence only and never change membership. A merged decision without both reason and root-cause evidence is downgraded to independent.",
		obj(map[string]any{
			"case_id":             idp("finding issue id"),
			"finding_id":          idp("member finding id"),
			"decision":            map[string]any{"type": "string", "enum": []string{"merged", "independent"}, "description": "semantic verdict for this finding"},
			"reason":              str("why this finding belongs to / is independent of the issue"),
			"root_cause_evidence": str("observed evidence that the findings share (or differ in) root cause; required for decision=merged"),
		}, "case_id", "finding_id", "decision"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			d, err := t.findingCaseReady()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var a struct {
				CaseID            int64  `json:"case_id"`
				FindingID         int64  `json:"finding_id"`
				Decision          string `json:"decision"`
				Reason            string `json:"reason"`
				RootCauseEvidence string `json:"root_cause_evidence"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if a.CaseID <= 0 || a.FindingID <= 0 || strings.TrimSpace(a.Decision) == "" {
				return actool.Errorf("case_id, finding_id and decision are required"), nil
			}
			r, err := d.RecordFindingCaseReview(t.taskID, a.CaseID, a.FindingID, a.Decision, a.Reason, a.RootCauseEvidence, t.worker)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.notify != nil {
				t.notify()
			}
			return jsonResult(r)
		})
}

// findingCaseSuggestMergeTool records a pending merge suggestion. Agent output
// is never applied automatically: a human must accept it and the server
// re-validates blocks, company scope and connectivity at accept time.
func (t *ToolSet) findingCaseSuggestMergeTool() actool.CoreTool {
	return t.writeExpTool("suggest_finding_case_merge",
		"Submit a pending suggestion that two or more related findings should become one issue (or join an existing issue via target_case_id). This only records a suggestion; it does NOT change membership, relation edges, severity or reports. A human must confirm it. Provide the primary finding first in finding_ids, a relation_kind and a rationale grounded in observed evidence.",
		obj(map[string]any{
			"finding_ids":       map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "at least two finding ids; the first is the primary finding"},
			"target_case_id":    idp("optional: existing active issue id to extend; omit to suggest a new issue"),
			"relation_kind":     map[string]any{"type": "string", "enum": []string{"same_root_cause", "composite_escalation", "related_manual"}, "description": "kind of relation that justifies grouping (default same_root_cause)"},
			"rationale":         str("required: evidence-grounded reason these findings belong together"),
			"confidence":        map[string]any{"type": "number", "minimum": 0, "maximum": 1, "description": "optional confidence 0..1"},
			"chain":             map[string]any{"type": "array", "description": "optional composite chain JSON array of steps"},
			"proposed_severity": map[string]any{"type": "string", "enum": []string{"critical", "high", "medium", "low"}, "description": "optional: for composite_escalation, the severity the chain justifies (never lower than the highest member)"},
		}, "finding_ids", "rationale"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			d, err := t.findingCaseReady()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var a struct {
				FindingIDs   []int64         `json:"finding_ids"`
				TargetCaseID int64           `json:"target_case_id"`
				RelationKind string          `json:"relation_kind"`
				Rationale    string          `json:"rationale"`
				Confidence   float64         `json:"confidence"`
				Chain        json.RawMessage `json:"chain"`
				ProposedSev  string          `json:"proposed_severity"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if len(a.FindingIDs) < 2 {
				return actool.Errorf("finding_ids needs at least two findings"), nil
			}
			if strings.TrimSpace(a.Rationale) == "" {
				return actool.Errorf("rationale is required"), nil
			}
			var chain []byte
			if len(a.Chain) > 0 {
				chain = []byte(a.Chain)
			}
			groupKind := ""
			if strings.EqualFold(strings.TrimSpace(a.RelationKind), db.CaseRelationComposite) {
				groupKind = db.CaseGroupComposite
			}
			sg, err := d.CreateFindingCaseSuggestion("ai", db.SuggestionActionMerge, a.FindingIDs[0], a.FindingIDs[1:],
				a.TargetCaseID, a.RelationKind, a.Rationale, a.Confidence, chain, "", findingCaseAgentSuggestionPromptVersion,
				groupKind, a.ProposedSev, t.taskID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.notify != nil {
				t.notify()
			}
			return jsonResult(sg)
		})
}

// findingCaseSuggestDetachTool records a pending detach suggestion. Permanent
// blockers are only written when a human accepts the suggestion.
func (t *ToolSet) findingCaseSuggestDetachTool() actool.CoreTool {
	return t.writeExpTool("suggest_finding_case_detach",
		"Submit a pending suggestion that a finding should be detached from an issue. This only records a suggestion; it does NOT remove the member and does NOT create a permanent blocker. A human must confirm it.",
		obj(map[string]any{
			"case_id":    idp("issue id the finding currently belongs to"),
			"finding_id": idp("member finding id proposed for removal"),
			"rationale":  str("required: why this finding is independent of the remaining members"),
		}, "case_id", "finding_id", "rationale"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			d, err := t.findingCaseReady()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var a struct {
				CaseID    int64  `json:"case_id"`
				FindingID int64  `json:"finding_id"`
				Rationale string `json:"rationale"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if a.CaseID <= 0 || a.FindingID <= 0 || strings.TrimSpace(a.Rationale) == "" {
				return actool.Errorf("case_id, finding_id and rationale are required"), nil
			}
			sg, err := d.CreateFindingCaseSuggestion("ai", db.SuggestionActionDetach, a.FindingID, nil, a.CaseID,
				"", a.Rationale, 0, nil, "", findingCaseAgentSuggestionPromptVersion, "", "", t.taskID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.notify != nil {
				t.notify()
			}
			return jsonResult(sg)
		})
}

// FindingCaseTools returns the agent-facing finding-issue tools: read-only
// inspection, evidence reviews and suggestion-only write paths. There is no
// tool that directly changes membership, relation edges, severity, reports or
// permanent blockers.
func (t *ToolSet) FindingCaseTools() []actool.CoreTool {
	return []actool.CoreTool{
		t.findingCaseListTool(),
		t.findingCaseGetTool(),
		t.findingCaseReviewTool(),
		t.findingCaseSuggestMergeTool(),
		t.findingCaseSuggestDetachTool(),
	}
}

// findingCaseReadTools returns only the read-only finding-case tools for worker
// runs.
func (t *ToolSet) findingCaseReadTools() []actool.CoreTool {
	return []actool.CoreTool{t.findingCaseListTool(), t.findingCaseGetTool()}
}

// TriageTools is the complete tool set of a finding-triage task: read-only
// inspection of the existing task graph/findings plus finding-case review and
// suggestions. It contains no shell, file, network, scan, intent, fact or
// finding-mutation tools.
func (t *ToolSet) TriageTools() []actool.CoreTool {
	tools := []actool.CoreTool{
		t.graphOverview(), t.listFindings(), t.listFacts(), t.nodeDetail(),
		t.getWorkerOutput(), t.getWorkerTrace(), t.searchAllWorkerTraces(),
		t.listGoals(), t.listAssets(), t.getAssetContext(), t.knowledgeLookup(),
		t.leaseStatus(),
	}
	return append(tools, t.FindingCaseTools()...)
}

// TriageAllowedToolNames is the fail-closed allowlist applied by AugmentTools
// to every triage-mode run (including MCP/skill/host extras and DB binding
// injection).
func TriageAllowedToolNames() map[string]bool {
	ts := NewToolSet(nil, "")
	out := make(map[string]bool)
	for _, tool := range ts.TriageTools() {
		out[tool.Name()] = true
	}
	return out
}
