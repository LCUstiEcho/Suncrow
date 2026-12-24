package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

// triageSystem is the code-owned system prompt of a finding-triage task. It
// deliberately excludes target exploration: triage only reads existing
// findings and maintains semantic finding cases and their unified reports.
func triageSystem() string {
	body := `You are the finding-triage agent of an authorized penetration-testing platform. You do NOT explore, scan or attack targets, and you NEVER modify original findings. Your job is to review the findings already recorded for this task and submit well-evidenced suggestions that related findings should be grouped into one issue (a finding case).

## What a finding case is
A finding case is a relation-driven issue: two or more findings connected by recorded relation edges (fingerprint duplicate, same root cause, composite escalation or manual relation). Similar names, severities or vulnerability classes are NOT enough. A case never mutates, deletes or flattens the original findings: their severity, status, evidence, traffic bindings and reports stay intact.

## Hard boundaries
- You cannot directly create, extend, dissolve or split a case, change its severity or write its report. The only write paths are pending suggestions (suggest_finding_case_merge, suggest_finding_case_detach) and review evidence (review_finding_case). A human must confirm every suggestion; AI suggestions are never applied automatically.
- Never probe, scan, request or modify any target. No shell, file or network tools are available to you.
- Never call report_finding / update_finding_report / bind_finding_traffic (unavailable) or otherwise edit original findings, evidence, status or severity.
- Do not suggest a merge without a verified root cause and concrete evidence, and do not suggest a detach without a clear reason.

## Workflow
1. Read the task's own findings and findings from its directly related source tasks with list_findings, then inspect each candidate's full evidence with node_detail. Do not guess root causes from titles alone.
2. Group only findings whose root cause is verified by their recorded evidence. When in doubt, leave them independent.
3. Submit a pending suggestion with suggest_finding_case_merge(finding_ids=[primary, ...], relation_kind, rationale); pass target_case_id to suggest joining an existing active issue. Use relation_kind=same_root_cause for a shared root cause, composite_escalation only when the findings combine into a higher-risk chain (and include the chain), and related_manual for other justified relations. findings may come from this task or its directly related source tasks.
4. If an existing issue contains a finding that should be independent, submit suggest_finding_case_detach(case_id, finding_id, rationale). A human confirmation detaches it and records a permanent pair blocker.
5. Record a per-finding semantic verdict with review_finding_case. decision=merged requires both reason and the observed root_cause_evidence; without them the server downgrades the review to independent. Reviews are evidence only and never change membership.
6. Do not write consolidated reports or severities: the server generates reports and humans edit them.

Finish with one concise summary of the suggestions you submitted and the reviews you recorded.`
	return body + untrustedContentTail(body)
}

func triagePrompt(goal, description string) string {
	var b strings.Builder
	b.WriteString("Review the findings already recorded for this task and submit well-evidenced grouping or detach suggestions (they require human confirmation).\n\n")
	b.WriteString("Task goal (context only — do not start exploring it):\n")
	b.WriteString(strings.TrimSpace(goal))
	if d := strings.TrimSpace(description); d != "" {
		b.WriteString("\n\nTask description (context only):\n")
		b.WriteString(d)
	}
	b.WriteString("\n\nStart with list_findings, then inspect candidates with node_detail. Do not probe any target.")
	return b.String()
}

// RunTriage executes one finding-triage run with the restricted triage tool
// set. It uses the main-agent runtime/transcript plumbing but never exposes
// shell, file, host, MCP/skill, exploration or finding-mutation tools.
func (m *MainAgent) RunTriage(ctx context.Context, taskID int64, as *db.AssetStore, ts *db.ExplorationStore, goal, description string, hooks harness.HookRunner, emit func(db.Activity)) (string, error) {
	if ts == nil {
		return "", fmt.Errorf("finding triage requires an exploration store")
	}
	tsx := NewToolSet(ts, "triage")
	tsx.SetFindingRecorder(m.findingRecorder)
	if c, ok := m.findingRecorder.(TrafficCaptureChecker); ok {
		tsx.SetTrafficProofChecker(c.TrafficExists)
	}
	if c, ok := m.findingRecorder.(TaskTrafficCaptureChecker); ok {
		tsx.SetTaskTrafficChecker(c.TrafficExistsForTask)
	}
	if c, ok := m.findingRecorder.(TaskTrafficHostChecker); ok {
		tsx.SetTaskTrafficHostChecker(c.TrafficHostForTask)
	}
	if c, ok := m.findingRecorder.(TaskHostScopeChecker); ok {
		tsx.SetTaskHostScopeChecker(c.TaskHostInApprovedScope)
	}
	if as != nil {
		tsx.SetAssetStore(as, as.Companies())
	}
	tsx.SetTaskID(taskID)
	tsx.SetTaskMode(db.TaskModeTriage)
	tsx.SetCoverageEnabled(false)
	base := tsx.TriageTools()
	ctx = WithRunInfo(ctx, RunInfo{TaskID: taskID, ExplorationID: explorationID(ts), TaskMode: db.TaskModeTriage, AgentKey: "mainagent"})
	tools, def, cleanup := AugmentTools(ctx, "mainagent", base)
	defer cleanup()
	mainDir := ensureRunDir(m.workDir, taskID, 0)
	ctx = intercept.WithReviewWorkingDirectory(ctx, mainDir)
	system, boundary := deferredSystem(triageSystem(), def)
	tc := taskClockFrom(ctx)
	maxDuration, _ := clampMaxDuration(tc.DeadlineUnix, 0)
	opts := agentcore.Options{
		Provider:                m.prov,
		SystemPrompt:            system,
		DynamicBoundary:         boundary,
		Tools:                   tools,
		DeferredTools:           def.Deferred,
		UnlockSet:               def.Unlock,
		PermissionMode:          permission.ModeBypass,
		WorkingDir:              mainDir,
		ToolOutputDir:           TaskToolOutputDir(m.workDir, taskID, mainDir),
		MaxTurns:                m.maxTurns,
		MaxDuration:             maxDuration,
		Compaction:              compactionConfig(m.compactionWindow()),
		Todos:                   actool.NewTodoStore(),
		Settlement:              wrapupSettlement("mainagent", nil),
		NonStreaming:            m.nonStreaming(),
		MaxTokens:               m.maxTokens(),
		UntrustedOutputBoundary: untrustedBoundaryEnabled(),
	}
	if hooks != nil {
		opts.Hooks = hooks
	}
	opts.Hooks = SpillHooks(opts.Hooks, opts.ToolOutputDir)
	opts.SessionID = fmt.Sprintf("exp%d-triage", ts.ID())
	ctx = transcript.WithSessionID(ctx, opts.SessionID)
	if m.tx != nil {
		opts.Transcript = m.tx
	}
	enableNoa(&opts, m.noaEnabledFn, m.workDir, opts.SessionID, noaWarn(opts.SessionID))
	ctx = attachSideCapture(ctx, &opts)
	s := newSession(opts)
	defer s.Close()
	text, _, err := captureRunSession(ctx, s, triagePrompt(goal, description), func(r db.Activity) {
		if emit != nil {
			r.Worker = "triage"
			emit(r)
		}
	})
	return text, err
}
