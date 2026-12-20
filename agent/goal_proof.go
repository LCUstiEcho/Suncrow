package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// verifyGoalEvidence is the single claim-level gate shared by prove_goal and
// by goal proof recomputation. Evidence being valid is not enough: it must
// satisfy this goal's server-checkable acceptance criterion (kind, host and
// the structured vulnclass/dimension), and the goal must carry one. Legacy or
// model-decomposed goals without an operator-authored criterion cannot be
// closed by an agent; only an operator can confirm them.
func (t *ToolSet) verifyGoalEvidence(ctx context.Context, goalNode, ev *db.Node) error {
	if goalNode == nil || goalNode.Kind != db.KindGoal {
		return errors.New("not a goal node")
	}
	if ev == nil || (ev.Kind != db.KindFact && ev.Kind != db.KindFinding) {
		return errors.New("evidence must be a fact or finding node of this task")
	}
	meta, err := db.GoalPayload(goalNode.Payload)
	if err != nil {
		return fmt.Errorf("goal payload is unreadable: %v", err)
	}
	// An operator confirmation is a completion decision in its own right and is
	// handled by RecomputeGoalProofs; it is never a wildcard that lets an
	// arbitrary evidence node be recorded as a machine-checked proof.
	acc := meta.Acceptance
	if acc == nil || strings.TrimSpace(acc.Kind) == "" {
		return errors.New("goal has no server-checkable acceptance criterion; an agent cannot close it and only an operator can confirm it")
	}
	host := canonicalEntityHost(acc.Host)
	if host == "" {
		return errors.New("goal acceptance criterion has no valid host")
	}
	switch strings.ToLower(strings.TrimSpace(acc.Kind)) {
	case db.GoalAcceptanceFinding:
		return t.verifyGoalFindingEvidence(ctx, goalNode, ev, acc, host)
	case db.GoalAcceptanceObservation:
		return t.verifyGoalObservationEvidence(ctx, goalNode, ev, acc, host)
	case db.GoalAcceptanceCapability:
		return t.verifyGoalCapabilityEvidence(ctx, goalNode, ev, acc, host)
	default:
		return fmt.Errorf("goal acceptance kind %q is not machine-checkable", acc.Kind)
	}
}

func (t *ToolSet) verifyGoalFindingEvidence(ctx context.Context, goalNode, ev *db.Node, acc *db.GoalAcceptance, host string) error {
	if ev.Kind != db.KindFinding {
		return fmt.Errorf("goal acceptance requires a finding on %s (vulnclass %q); a %s node does not satisfy it", host, acc.VulnClass, ev.Kind)
	}
	if st := findingPayloadStatus(ev); findingTriageBlocksGoal(st) {
		return fmt.Errorf("finding %d has status %q and is not proof-valid", ev.ID, st)
	}
	check, err := t.verifyFindingProofForTask(ctx, ev.ID)
	if err != nil {
		return fmt.Errorf("finding %d proof verification unavailable (fail-closed): %v", ev.ID, err)
	}
	if check == nil || !check.Proven {
		reason := "proof is not valid"
		if check != nil && check.Reason != "" {
			reason = check.Reason
		}
		return fmt.Errorf("finding %d cannot prove the goal: %s", ev.ID, reason)
	}
	if db.NormalizeRiskArea(check.VulnClass) != db.NormalizeRiskArea(acc.VulnClass) {
		return fmt.Errorf("finding %d vulnerability class %q does not match the goal acceptance class %q", ev.ID, check.VulnClass, acc.VulnClass)
	}
	assessments, err := t.ts.AssessFindings([]*db.Node{ev})
	if err != nil {
		return fmt.Errorf("finding %d host assessment unavailable (fail-closed): %v", ev.ID, err)
	}
	if a, ok := assessments[ev.ID]; !ok || !capabilityHostIn(host, a.Hosts) {
		return fmt.Errorf("finding %d structured hosts do not include the goal acceptance host %q", ev.ID, host)
	}
	if t.taskHostScopeChecker == nil {
		return errors.New("operator-approved scope verification is unavailable for goal proof (fail-closed)")
	}
	inScope, err := t.taskHostScopeChecker(ctx, t.taskID, host)
	if err != nil {
		return fmt.Errorf("approved scope lookup failed (fail-closed): %v", err)
	}
	if !inScope {
		return fmt.Errorf("goal acceptance host %q is outside the current operator-approved scope", host)
	}
	return nil
}

func (t *ToolSet) verifyGoalObservationEvidence(ctx context.Context, goalNode, ev *db.Node, acc *db.GoalAcceptance, host string) error {
	if ev.Kind != db.KindFact {
		return fmt.Errorf("goal acceptance requires a trusted observation fact on %s (dimension %q); a %s node does not satisfy it", host, acc.Dimension, ev.Kind)
	}
	if _, isCap := isCapabilityNode(ev); isCap {
		return errors.New("a capability node cannot satisfy an observation acceptance criterion")
	}
	if err := t.verifyProvenFact(ctx, ev); err != nil {
		return fmt.Errorf("fact %d cannot prove the goal: %v", ev.ID, err)
	}
	if outcome := factOutcome(ev); outcome != "" && !strings.EqualFold(outcome, "verified") {
		return fmt.Errorf("fact %d has outcome %q; only a verified observation can satisfy the goal", ev.ID, outcome)
	}
	if db.NormalizeRiskArea(acc.Dimension) == "" || factClaimKey(ev) != db.NormalizeRiskArea(acc.Dimension) {
		return fmt.Errorf("fact %d has no structured test_dimension matching the goal acceptance dimension %q", ev.ID, acc.Dimension)
	}
	hosts, err := t.ts.AssessNodeHosts([]*db.Node{ev})
	if err != nil {
		return fmt.Errorf("fact %d host assessment unavailable (fail-closed): %v", ev.ID, err)
	}
	if factHost := strictNodeHost(ev, hosts[ev.ID]); factHost == "" || factHost != host {
		return fmt.Errorf("fact %d structured host %q does not match the goal acceptance host %q", ev.ID, factHost, host)
	}
	return nil
}

func (t *ToolSet) verifyGoalCapabilityEvidence(ctx context.Context, goalNode, ev *db.Node, acc *db.GoalAcceptance, host string) error {
	p, ok := isCapabilityNode(ev)
	if !ok {
		return fmt.Errorf("goal acceptance requires a capability on %s (object %q); a %s node does not satisfy it", host, acc.Dimension, ev.Kind)
	}
	verdicts, err := t.assessCapabilities(ctx, []*db.Node{ev})
	if err != nil {
		return fmt.Errorf("capability %d verification unavailable (fail-closed): %v", ev.ID, err)
	}
	if v, ok := verdicts[ev.ID]; !ok || !v.Effective {
		reason := ""
		if ok {
			reason = v.reason()
		}
		if reason == "" {
			reason = "no valid base proof"
		}
		return fmt.Errorf("capability %d is unverified (%s)", ev.ID, reason)
	}
	if db.NormalizeRiskArea(p.Object) != db.NormalizeRiskArea(acc.Dimension) {
		return fmt.Errorf("capability %d object %q does not match the goal acceptance dimension %q", ev.ID, p.Object, acc.Dimension)
	}
	hosts, err := t.ts.AssessNodeHosts([]*db.Node{ev})
	if err != nil {
		return fmt.Errorf("capability %d host assessment unavailable (fail-closed): %v", ev.ID, err)
	}
	if capHost := strictNodeHost(ev, hosts[ev.ID]); capHost == "" || capHost != host {
		return fmt.Errorf("capability %d structured host %q does not match the goal acceptance host %q", ev.ID, capHost, host)
	}
	_ = goalNode
	return nil
}

// GoalProofOutcome summarizes a recomputation pass over a task's met goals.
type GoalProofOutcome struct {
	Reopened []int64
}

// RecomputeGoalProofs re-evaluates every met goal of this task against its
// current requirements version and current evidence. A goal with a valid
// operator confirmation for its current requirements stays met; otherwise at
// least one proves edge whose evidence still passes verifyGoalEvidence must
// exist. Goals that lose all valid proofs are reopened.
func (t *ToolSet) RecomputeGoalProofs(ctx context.Context) (GoalProofOutcome, error) {
	var out GoalProofOutcome
	if t == nil || t.ts == nil {
		return out, nil
	}
	goals, err := t.ts.ListAllByKind(db.KindGoal, 500)
	if err != nil {
		return out, err
	}
	for _, g := range goals {
		if g == nil || g.State != "met" {
			continue
		}
		meta, perr := db.GoalPayload(g.Payload)
		if perr != nil {
			out.Reopened = append(out.Reopened, g.ID)
			continue
		}
		if meta.OperatorConfirmation != nil && meta.OperatorConfirmation.RequirementsVersion == meta.RequirementsVersion {
			continue
		}
		ids, err := t.ts.GoalProvingEvidenceIDs(g.ID)
		if err != nil {
			return out, err
		}
		valid := false
		for _, evID := range ids {
			ev, err := t.ts.GetNode(evID)
			if err != nil {
				return out, err
			}
			if ev == nil {
				continue
			}
			if err := t.verifyGoalEvidence(ctx, g, ev); err == nil {
				valid = true
				break
			}
		}
		if !valid {
			out.Reopened = append(out.Reopened, g.ID)
		}
	}
	if len(out.Reopened) > 0 {
		if _, err := t.ts.ReopenGoals(out.Reopened); err != nil {
			return out, err
		}
	}
	return out, nil
}
