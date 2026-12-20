package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/traffic"
)

// recordCoverage writes one coverage-ledger entry (db/coverage_ledger.go). It is a
// coverage-only tool: dropped from the tool list when the task's coverage_enabled
// is false, and its handler refuses to write in that case. Missing evidence or
// reason is accepted and surfaced as a gap (warn, do not block).
func (t *ToolSet) recordCoverage() actool.CoreTool {
	return writeTool(
		"record_coverage",
		"Record what you examined on a surface for one risk class (use the goal's vulnclass as risk_area when it applies). A declaration alone is audit history and never advances the frontier. To confirm verified_clean after a negative test, first record_fact with outcome=negative, test_dimension equal to this risk area, and an observation_scope whose host exactly matches the surface with no path/method/actor/status/untested dimensions, then cite that server-provenanced tool_output fact as test_fact_id. To mark a reported vulnerability, cite the proof-valid finding_id. not_applicable cannot be assigned by a worker; ask the operator for a waiver.",
		obj(map[string]any{
			"surface":            str("what was examined: a URL, endpoint, parameter, host or feature"),
			"risk_area":          str("risk class, e.g. sqli, xss, idor"),
			"outcome":            map[string]any{"type": "string", "enum": []string{db.OutcomeReported, db.OutcomeNoIssueFound, db.OutcomeRuledOut, db.OutcomeNotApplicable, db.OutcomeNeedsFollowUp}, "description": "result for this surface and risk class"},
			"evidence":           str("optional audit text; use test_fact_id or finding_id for the server-verified reference that can advance the frontier"),
			"reason":             str("required for ruled_out and not_applicable: why"),
			"test_fact_id":       idp("optional task-local fact id that proves this specified negative test; required before no_issue_found or ruled_out can mark the frontier verified_clean"),
			"finding_id":         idp("optional proof-valid finding id of this task; required before reported can mark the frontier vulnerable"),
			"discovery_artifact": map[string]any{"type": "object", "description": "required when declaring a route space exhausted: {wordlist_run:{wordlist,entries_tested,discovered}, nested_paths:[...], parameters_tested:[...], method_matrix:[...], static_docs_js_reviewed:[...]}"},
		}, "surface", "risk_area", "outcome"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			if err := t.refuseInTriage("record_coverage"); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if t.coverageDisabled {
				return actool.Errorf("record_coverage is disabled: the coverage feature is off for this task"), nil
			}
			if t.as == nil || t.taskID <= 0 {
				return actool.Errorf("record_coverage requires a task context"), nil
			}
			var raw struct {
				db.CoverageEntry
				DiscoveryArtifact *DiscoveryArtifact `json:"discovery_artifact"`
			}
			if err := json.Unmarshal(in, &raw); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			e := raw.CoverageEntry
			e.Outcome = strings.ToLower(strings.TrimSpace(e.Outcome))
			e.Surface = db.NormalizeCoverageField(e.Surface)
			e.RiskArea = db.NormalizeRiskArea(e.RiskArea)
			e.Evidence = db.NormalizeCoverageField(e.Evidence)
			e.Reason = db.NormalizeCoverageField(e.Reason)
			e.Worker, e.IntentID = t.worker, t.ownerNode
			exhaustClaim := isRouteDiscoveryRiskArea(e.RiskArea) && (e.Outcome == db.OutcomeNoIssueFound || e.Outcome == db.OutcomeRuledOut)
			needDiscoveryFact := raw.DiscoveryArtifact != nil || exhaustClaim
			if needDiscoveryFact {
				if raw.DiscoveryArtifact == nil {
					return actool.Errorf(missingDiscoveryCoverageError(nil).Error()), nil
				}
				if missing := raw.DiscoveryArtifact.MissingChecks(); len(missing) > 0 {
					return actool.Errorf("discovery_artifact incomplete; missing: " + strings.Join(missing, "; ")), nil
				}
				if strings.TrimSpace(e.Evidence) == "" {
					e.Evidence = raw.DiscoveryArtifact.CompactSummary()
				}
			}
			// Validate every distinct cited traffic id in the finalized coverage
			// claim (including an auto-built discovery summary) before creating
			// an exploration fact or writing coverage ledger/history rows.
			if coverageOutcomeClosesCell(e.Outcome) {
				if err := t.checkCitedTraffic(ctx, e.Evidence, e.Reason); err != nil {
					return actool.Errorf(err.Error()), nil
				}
			}
			confirmedState, unverifiedNote, err := t.confirmCoverageFrontierState(ctx, e)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			e.ConfirmedState = confirmedState
			if confirmedState != "" && strings.TrimSpace(e.Evidence) == "" {
				switch {
				case e.TestFactID > 0:
					e.Evidence = fmt.Sprintf("fact %d", e.TestFactID)
				case e.FindingID > 0:
					e.Evidence = fmt.Sprintf("finding %d", e.FindingID)
				}
			}
			if needDiscoveryFact {
				if _, ferr := recordDiscoveryCoverageFact(t.ts, t.ownerNode, e.Surface, *raw.DiscoveryArtifact); ferr != nil {
					return actool.Errorf(ferr.Error()), nil
				}
			}
			if err := t.as.RecordCoverage(t.taskID, e); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			gaps := db.BuildCoverageLedger([]db.CoverageEntry{e}, nil, db.CoverageCompleteness{}).Gaps
			message := "recorded"
			if confirmedState != "" {
				message += "; coverage frontier set to " + confirmedState
			} else if unverifiedNote != "" {
				message += "; recorded only as an unverified claim and the frontier stays unchanged: " + unverifiedNote
			}
			if len(gaps) > 0 {
				message += "; counted as a ledger gap: " + gaps[0].Kind
			}
			return actool.Text(message), nil
		})
}

// coverageCompletionBlock enforces task_mode=coverage: goal completion is
// refused while any seeded frontier cell is still untested or running. A
// goal-mode task (the default) is unaffected. Operator waivers move cells to
// waived, which satisfies the gate without erasing their audit history.
func (t *ToolSet) coverageCompletionBlock() error {
	if t == nil || t.as == nil || t.taskID <= 0 {
		return nil
	}
	if t.coverageDisabled {
		mode := t.taskMode
		if mode == "" {
			var err error
			mode, err = t.as.TaskMode(t.taskID)
			if err != nil {
				return fmt.Errorf("goal completion blocked (fail-closed): cannot determine task mode while the coverage feature is disabled: %w", err)
			}
		}
		if mode == db.TaskModeCoverage {
			return fmt.Errorf("goal completion blocked: task_mode=coverage but the coverage feature is disabled for this task; enable coverage or switch the task to goal mode before completing")
		}
		return nil
	}
	gate, err := t.as.CoverageGateState(t.taskID)
	if err != nil {
		return fmt.Errorf("goal completion blocked (fail-closed): coverage frontier unavailable: %w", err)
	}
	if !gate.Blocked {
		return nil
	}
	if gate.Uncovered == 0 {
		reason := gate.Reason
		if reason == "" {
			reason = "coverage frontier is incomplete"
		}
		return fmt.Errorf("goal completion blocked: coverage frontier is incomplete: %s. Configure operator-approved scope and goal risk areas within the frontier limits, or switch the task out of coverage mode.", reason)
	}
	parts := make([]string, 0, len(gate.Sample))
	for _, c := range gate.Sample {
		parts = append(parts, fmt.Sprintf("%s @ %s (%s)", c.RiskArea, c.Surface, c.Actor))
	}
	more := ""
	if gate.Uncovered > len(gate.Sample) {
		more = fmt.Sprintf(" (+%d more)", gate.Uncovered-len(gate.Sample))
	}
	if gate.Reason != "" {
		more += "; additionally the frontier is incomplete: " + gate.Reason
	}
	return fmt.Errorf("goal completion blocked: coverage mode has %d uncovered frontier cell(s): %s%s. Record coverage with record_coverage for each surface and risk area, or ask the operator to waive specific cells with a reason via POST /api/tasks/%d/coverage/waiver",
		gate.Uncovered, strings.Join(parts, "; "), more, t.taskID)
}

func coverageOutcomeClosesCell(outcome string) bool {
	switch outcome {
	case db.OutcomeReported, db.OutcomeNoIssueFound, db.OutcomeRuledOut, db.OutcomeNotApplicable:
		return true
	default:
		return false
	}
}

// confirmCoverageFrontierState derives the only frontier state the server may
// apply for this declaration. A worker outcome by itself never advances a cell.
func (t *ToolSet) confirmCoverageFrontierState(ctx context.Context, e db.CoverageEntry) (state, unverifiedNote string, err error) {
	switch e.Outcome {
	case db.OutcomeNoIssueFound, db.OutcomeRuledOut:
		if e.TestFactID <= 0 {
			return "", "no test_fact_id was supplied; a free-text or traffic-only declaration does not prove this specified negative test", nil
		}
		if err := t.verifyCoverageTestFact(e); err != nil {
			return "", "", err
		}
		return db.FrontierVerifiedClean, "", nil
	case db.OutcomeReported:
		if e.FindingID <= 0 {
			return "", "no finding_id was supplied; reported alone does not prove a vulnerability", nil
		}
		if err := t.verifyCoverageFinding(ctx, e); err != nil {
			return "", "", err
		}
		return db.FrontierVulnerable, "", nil
	case db.OutcomeNeedsFollowUp:
		return db.FrontierUntested, "", nil
	case db.OutcomeNotApplicable:
		return "", "a worker cannot assign the authoritative out_of_scope state; ask the operator to waive the cell with a reason", nil
	default:
		return "", "", nil
	}
}

// verifyCoverageTestFact requires a task-local fact whose declared negative test
// is actually tied to a recorded tool_result. Its structured scope must exactly
// cover the addressed frontier cell, so an endpoint result cannot close a host.
func (t *ToolSet) verifyCoverageTestFact(e db.CoverageEntry) error {
	if t.ts == nil {
		return fmt.Errorf("cannot verify test fact %d: exploration store is unavailable", e.TestFactID)
	}
	node, err := t.ts.GetNode(e.TestFactID)
	if err != nil {
		return fmt.Errorf("cannot verify test fact %d: %w", e.TestFactID, err)
	}
	if node == nil || node.Kind != db.KindFact {
		return fmt.Errorf("test_fact_id %d is not a fact in this task", e.TestFactID)
	}
	if node.State != "confirmed" {
		return fmt.Errorf("test_fact_id %d is not a confirmed fact (state=%q)", e.TestFactID, node.State)
	}
	var payload struct {
		Source               string `json:"source"`
		Provenance           string `json:"provenance"`
		Confidence           string `json:"confidence"`
		TestDimension        string `json:"test_dimension"`
		Evidence             string `json:"evidence"`
		ProvenanceActivityID int64  `json:"provenance_activity_id"`
	}
	if err := json.Unmarshal(node.Payload, &payload); err != nil {
		return fmt.Errorf("test fact %d has an unreadable payload: %w", e.TestFactID, err)
	}
	outcome, scope := decodePayloadScope(node.Payload)
	provenance := strings.ToLower(strings.TrimSpace(payload.Provenance))
	source := strings.ToLower(strings.TrimSpace(payload.Source))
	confidence := strings.ToLower(strings.TrimSpace(payload.Confidence))
	outcome = strings.ToLower(strings.TrimSpace(outcome))
	if provenance != factProvenanceRecorded ||
		source != factSourceToolOutput ||
		confidence != "observed" ||
		outcome != "negative" {
		return fmt.Errorf("test fact %d is not a server-provenanced observed tool_output negative result (provenance=%q source=%q confidence=%q outcome=%q)", e.TestFactID, payload.Provenance, payload.Source, payload.Confidence, outcome)
	}
	if db.NormalizeRiskArea(payload.TestDimension) != db.NormalizeRiskArea(e.RiskArea) {
		return fmt.Errorf("test fact %d test_dimension %q does not match risk_area %q", e.TestFactID, db.NormalizeRiskArea(payload.TestDimension), db.NormalizeRiskArea(e.RiskArea))
	}
	expectedSurface := db.CoverageEvidenceSurface(e.Surface)
	if expectedSurface == "" {
		return fmt.Errorf("surface %q cannot address an exact coverage frontier cell", e.Surface)
	}
	if scope == nil || db.CoverageEvidenceSurface(scope.Host) != expectedSurface {
		return fmt.Errorf("test fact %d observation_scope.host does not exactly match coverage surface %q", e.TestFactID, expectedSurface)
	}
	if scope.Path != "" || scope.Method != "" || scope.Actor != "" || scope.StatusCode != nil || len(scope.UntestedDimensions) > 0 {
		return fmt.Errorf("test fact %d is scoped to one path/method/actor/status or still lists untested dimensions, so it cannot close the whole %q cell", e.TestFactID, expectedSurface)
	}
	if payload.ProvenanceActivityID <= 0 {
		return fmt.Errorf("test fact %d has no recorded tool_result activity", e.TestFactID)
	}
	ok, err := t.ts.ActivityMatchesProvenance(payload.ProvenanceActivityID, false)
	if err != nil {
		return fmt.Errorf("cannot verify test fact %d activity (fail-closed): %w", e.TestFactID, err)
	}
	if !ok {
		return fmt.Errorf("test fact %d is not backed by a matching recorded tool_result in this task", e.TestFactID)
	}
	quoted, fits := factQuotedLines(payload.Evidence)
	if !fits || len(quoted) == 0 {
		return fmt.Errorf("test fact %d has no bounded verbatim evidence lines to verify", e.TestFactID)
	}
	holds, err := t.ts.ToolResultContainsQuotedLines(payload.ProvenanceActivityID, quoted)
	if err != nil {
		return fmt.Errorf("cannot verify test fact %d evidence (fail-closed): %w", e.TestFactID, err)
	}
	if !holds {
		return fmt.Errorf("test fact %d evidence does not quote its recorded tool_result", e.TestFactID)
	}
	rec, err := t.ts.RecordedToolResult(payload.ProvenanceActivityID)
	if err != nil {
		return fmt.Errorf("cannot classify test fact %d tool result (fail-closed): %w", e.TestFactID, err)
	}
	if dec := classifyRecordedToolObservation(rec, quoted); dec.Trust != evidenceTrustedStructured {
		return fmt.Errorf("test fact %d tool result is not a trusted structured observation: %s", e.TestFactID, dec.Reason)
	}
	return nil
}

func (t *ToolSet) verifyCoverageFinding(ctx context.Context, e db.CoverageEntry) error {
	if t.ts == nil {
		return fmt.Errorf("cannot verify finding %d: exploration store is unavailable", e.FindingID)
	}
	check := t.taskTrafficChecker
	if check == nil {
		if c, ok := t.findingRecorder.(TaskTrafficCaptureChecker); ok {
			check = c.TrafficExistsForTask
		}
	}
	proof, err := t.ts.VerifyFindingProofForCoverage(ctx, t.taskID, e.FindingID, e.Surface, e.RiskArea, check)
	if err != nil {
		return fmt.Errorf("cannot verify finding %d for coverage (fail-closed): %w", e.FindingID, err)
	}
	if proof == nil || !proof.Proven {
		reason := "finding proof is unavailable"
		if proof != nil && proof.Reason != "" {
			reason = proof.Reason
		}
		return fmt.Errorf("finding %d cannot mark this coverage cell vulnerable: %s; bind verified task traffic matching its asset and ensure the finding risk class matches %q", e.FindingID, reason, e.RiskArea)
	}
	return nil
}

// checkCitedTraffic refuses a coverage-closing outcome whose evidence or reason
// cites a traffic id that is not recorded and owned by this task. Text citing
// no traffic id is left unchanged. When an id is cited, a missing task context,
// a missing checker, a failed lookup, or a false result all fail closed.
func (t *ToolSet) checkCitedTraffic(ctx context.Context, texts ...string) error {
	var ids []string
	seen := map[string]struct{}{}
	for _, text := range texts {
		for _, id := range traffic.CitedExchangeIDs(text) {
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	taskID := t.taskID
	if taskID <= 0 {
		taskID = RunInfoFrom(ctx).TaskID
	}
	var check func(context.Context, int64, string) (bool, error)
	switch {
	case t.taskTrafficChecker != nil:
		check = t.taskTrafficChecker
	case t.findingRecorder != nil:
		if c, ok := t.findingRecorder.(TaskTrafficCaptureChecker); ok {
			check = c.TrafficExistsForTask
		}
	}
	if taskID <= 0 {
		return fmt.Errorf("cannot verify cited traffic id %s: task context is missing", ids[0])
	}
	if check == nil {
		return fmt.Errorf("cannot verify cited traffic id %s: no task traffic checker is available", ids[0])
	}
	for _, id := range ids {
		ok, err := check(ctx, taskID, id)
		if err != nil {
			return fmt.Errorf("cannot verify cited traffic id %s: %w", id, err)
		}
		if !ok {
			return fmt.Errorf("evidence cites traffic id %s, which is not recorded for this task; cite a traffic id captured for this task", id)
		}
	}
	return nil
}

// coverageLedgerBlock is the planner's compact ledger line for one round: counters
// plus the top gaps, absent when the feature is off or nothing was recorded yet. On
// a wrap-up round (task timeout or budget) it lists the remaining gaps instead (up
// to plannerWrapupMaxGaps), since an unexamined class must not read as clean in the
// final judgment. The gap lines carry agent-reported text, so they are framed with
// env (the round's data envelope); the code-owned header and counters are not.
func (t *ToolSet) coverageLedgerBlock(wrapup bool, env dataEnvelope) string {
	if t.coverageDisabled || t.as == nil || t.taskID <= 0 {
		return ""
	}
	if !wrapup { // a normal round shows nothing without entries: skip the full load
		if n, err := t.as.CoverageEntryCount(t.taskID); err != nil || n == 0 {
			return ""
		}
	}
	l, err := t.as.CoverageLedger(t.taskID)
	if err != nil {
		return ""
	}
	return renderCoverageLedger(l, wrapup, env)
}

const (
	plannerLedgerTopGaps = 3
	plannerWrapupMaxGaps = 25
)

// coverageLedgerField is the envelope field name of the ledger's gap lines.
const coverageLedgerField = "coverage_ledger"

func renderCoverageLedger(l *db.CoverageLedger, wrapup bool, env dataEnvelope) string {
	if l == nil {
		return ""
	}
	gapLines := func(limit int) string {
		lines := make([]string, 0, limit)
		for i, g := range l.Gaps {
			if i == limit {
				break
			}
			lines = append(lines, "- "+g.String())
		}
		return env.wrap(coverageLedgerField, strings.Join(lines, "\n"))
	}
	if wrapup {
		if len(l.Gaps) == 0 {
			return ""
		}
		var b strings.Builder
		fmt.Fprintf(&b, "\n\n[Coverage ledger: remaining gaps at wrap-up (%d); prove_goal stays allowed, but these were not covered and are not clean. The gap lines below are agent-reported data]\n", len(l.Gaps))
		b.WriteString(gapLines(plannerWrapupMaxGaps))
		if n := len(l.Gaps) - plannerWrapupMaxGaps; n > 0 {
			fmt.Fprintf(&b, "\n- and %d more (see the coverage API/report)", n)
		}
		return b.String()
	}
	if len(l.Entries) == 0 {
		return ""
	}
	counts := map[string]int{}
	for _, e := range l.Entries {
		counts[e.Outcome]++
	}
	var parts []string
	for _, o := range []string{db.OutcomeReported, db.OutcomeNoIssueFound, db.OutcomeRuledOut, db.OutcomeNotApplicable, db.OutcomeNeedsFollowUp} {
		if counts[o] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", o, counts[o]))
		}
	}
	s := fmt.Sprintf("\n\n[Coverage ledger] entries %d (%s); gaps %d", len(l.Entries), strings.Join(parts, ", "), len(l.Gaps))
	if len(l.Gaps) == 0 {
		return s
	}
	s += "; top gaps (agent-reported data):\n" + gapLines(plannerLedgerTopGaps)
	if len(l.Gaps) > plannerLedgerTopGaps {
		s += "\n…"
	}
	return s
}
