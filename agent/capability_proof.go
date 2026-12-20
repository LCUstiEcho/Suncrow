package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// capabilityVerdict is the effective verification of one capability node,
// recomputed from current task-local evidence instead of the persisted
// payload.verified flag. A capability is effectively verified only when every
// cited reference still holds and at least one base proof directly supports the
// claim (see evaluateCapability for the per-evidence-type rules).
type capabilityVerdict struct {
	Effective bool
	Reasons   []string
	ProofIDs  []int64
	Traffic   []string
}

func (v capabilityVerdict) reason() string {
	if len(v.Reasons) == 0 {
		return ""
	}
	return strings.Join(v.Reasons, "; ")
}

// assessCapabilities recomputes the effective verification of every capability
// node in nodes. Cited proving nodes are loaded with a task-local lookup only
// (GetNode): inherited nodes from linked/source tasks are invisible here, so a
// proving_id from another task resolves to nil and fails the claim. Hosts come
// from structured anchors (AssessNodeHosts) and finding hosts from the database
// classification (AssessFindings); free text is never parsed.
func (t *ToolSet) assessCapabilities(ctx context.Context, nodes []*db.Node) (map[int64]capabilityVerdict, error) {
	out := map[int64]capabilityVerdict{}
	if t == nil || t.ts == nil {
		return out, nil
	}
	var caps []*db.Node
	payloads := map[int64]capabilityPayload{}
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if p, ok := isCapabilityNode(n); ok {
			caps = append(caps, n)
			payloads[n.ID] = p
		}
	}
	if len(caps) == 0 {
		return out, nil
	}

	cited := map[int64]*db.Node{}
	missing := map[int64]bool{}
	for _, n := range caps {
		for _, pidv := range payloads[n.ID].ProvingIDs {
			if _, seen := cited[pidv]; seen || missing[pidv] {
				continue
			}
			got, err := t.ts.GetNode(pidv)
			if err != nil {
				return nil, fmt.Errorf("load capability proving node %d: %w", pidv, err)
			}
			if got == nil {
				missing[pidv] = true
				continue
			}
			cited[pidv] = got
		}
	}

	hostNodes := make([]*db.Node, 0, len(caps)+len(cited))
	hostNodes = append(hostNodes, caps...)
	var findingNodes []*db.Node
	for _, n := range cited {
		if n.Kind == db.KindFinding {
			findingNodes = append(findingNodes, n)
			continue
		}
		hostNodes = append(hostNodes, n)
	}
	nodeHosts, err := t.ts.AssessNodeHosts(hostNodes)
	if err != nil {
		return nil, fmt.Errorf("resolve capability hosts: %w", err)
	}
	assessments, err := t.ts.AssessFindings(findingNodes)
	if err != nil {
		return nil, fmt.Errorf("assess capability proving findings: %w", err)
	}
	for _, n := range caps {
		out[n.ID] = t.evaluateCapability(ctx, n, payloads[n.ID], cited, missing, nodeHosts, assessments)
	}
	return out, nil
}

// evaluateCapability applies the shared claim-level rules:
//   - only a held, observed capability with exactly one structured host and a
//     non-empty claim key (the normalized object) can be verified;
//   - traffic_refs are corroboration only: each must exist in this task, belong
//     to it, sit on the claim host and stay inside the operator-approved scope;
//     they never establish a capability on their own;
//   - a finding proves only a vulnerability-derived capability for the same
//     host: proof-valid, task-owned, proof/verification-role task traffic, and
//     the claim key must equal the finding's vulnerability class;
//   - a fact proves only an observation capability for the same host: it must
//     pass the same provenance gate as prove_goal and carry a structured
//     test_dimension equal to the claim key;
//   - a capability node never proves another capability, so proof depth is one
//     and cycles are impossible.
func (t *ToolSet) evaluateCapability(ctx context.Context, n *db.Node, p capabilityPayload, cited map[int64]*db.Node, missing map[int64]bool, nodeHosts map[int64][]string, assessments map[int64]db.FindingAssessment) capabilityVerdict {
	v := capabilityVerdict{}
	fail := func(format string, args ...any) {
		v.Reasons = append(v.Reasons, fmt.Sprintf(format, args...))
	}

	if !strings.EqualFold(strings.TrimSpace(p.Status), "held") {
		fail("status %q is not held", p.Status)
		return v
	}
	if !strings.EqualFold(strings.TrimSpace(p.Confidence), "observed") {
		fail("confidence %q is not observed", p.Confidence)
	}
	host := strictNodeHost(n, nodeHosts[n.ID])
	if host == "" {
		fail("capability is not bound to exactly one structured host")
	}
	claimKey := db.NormalizeRiskArea(p.Object)
	if claimKey == "" {
		fail("capability object is empty")
	}
	if len(p.ProvingIDs) == 0 && len(p.TrafficRefs) == 0 {
		fail("capability cites no proving evidence")
	}

	for _, raw := range p.TrafficRefs {
		tid := strings.TrimSpace(raw)
		if tid == "" {
			fail("traffic_refs contains an empty id")
			continue
		}
		if err := t.verifyCapabilityTrafficRef(ctx, tid, host); err != nil {
			fail("traffic_ref %q cannot corroborate the claim: %v", tid, err)
			continue
		}
		v.Traffic = append(v.Traffic, tid)
	}

	validProofs := 0
	for _, pidv := range p.ProvingIDs {
		if missing[pidv] {
			fail("proving_id %d is not a node of this task", pidv)
			continue
		}
		cn := cited[pidv]
		if cn == nil {
			fail("proving_id %d is not a node of this task", pidv)
			continue
		}
		switch cn.Kind {
		case db.KindFinding:
			assessment, ok := assessments[pidv]
			if !ok || !assessment.Semantics.ProofValid {
				fail("finding %d is not a proof-valid finding (status %q)", pidv, assessment.Status)
				continue
			}
			check, err := t.verifyFindingProofForTask(ctx, pidv)
			if err != nil {
				fail("finding %d proof verification unavailable (%v)", pidv, err)
				continue
			}
			if check == nil || !check.Proven {
				reason := "proof is not valid"
				if check != nil && check.Reason != "" {
					reason = check.Reason
				}
				fail("finding %d: %s", pidv, reason)
				continue
			}
			if claimKey == "" || db.NormalizeRiskArea(check.VulnClass) != claimKey {
				fail("capability object %q does not match finding %d vulnerability class %q", p.Object, pidv, check.VulnClass)
				continue
			}
			if host == "" || !capabilityHostIn(host, assessment.Hosts) {
				fail("finding %d structured host does not match capability host %q", pidv, host)
				continue
			}
			validProofs++
			v.ProofIDs = append(v.ProofIDs, pidv)
		case db.KindFact:
			if cp, isCap := isCapabilityNode(cn); isCap {
				fail("proving node %d is another capability (%s %s); a capability cannot prove a capability", pidv, cp.Verb, cp.Object)
				continue
			}
			if err := t.verifyProvenFact(ctx, cn); err != nil {
				fail("fact %d cannot prove a capability: %v", pidv, err)
				continue
			}
			if outcome := factOutcome(cn); outcome != "" && !strings.EqualFold(outcome, "verified") {
				fail("fact %d has outcome %q; only a verified observation can prove a capability", pidv, outcome)
				continue
			}
			factHost := strictNodeHost(cn, nodeHosts[pidv])
			if factHost == "" || host == "" || factHost != host {
				fail("fact %d structured host %q does not match capability host %q", pidv, factHost, host)
				continue
			}
			if factClaimKey(cn) != claimKey {
				fail("fact %d carries no structured test_dimension matching capability object %q", pidv, p.Object)
				continue
			}
			validProofs++
			v.ProofIDs = append(v.ProofIDs, pidv)
		default:
			fail("proving_id %d is a %s node; only a task-local finding or fact can prove a capability", pidv, cn.Kind)
		}
	}
	if len(p.ProvingIDs) == 0 && len(p.TrafficRefs) > 0 {
		fail("no base proof: traffic_refs only corroborate evidence and cannot verify a capability")
	}
	if validProofs == 0 && len(v.Reasons) > 0 {
		return v
	}
	if validProofs == 0 {
		fail("no valid base proof")
		return v
	}
	v.Effective = len(v.Reasons) == 0
	return v
}

func capabilityHostIn(host string, hosts []string) bool {
	if host == "" {
		return false
	}
	for _, h := range hosts {
		if canonicalEntityHost(h) == host {
			return true
		}
	}
	return false
}

func factClaimKey(n *db.Node) string {
	if n == nil || n.Kind != db.KindFact {
		return ""
	}
	var payload struct {
		TestDimension string `json:"test_dimension"`
	}
	if json.Unmarshal(n.Payload, &payload) != nil {
		return ""
	}
	return db.NormalizeRiskArea(payload.TestDimension)
}

func factOutcome(n *db.Node) string {
	if n == nil || n.Kind != db.KindFact {
		return ""
	}
	outcome, _ := decodePayloadScope(n.Payload)
	return strings.ToLower(strings.TrimSpace(outcome))
}

func (t *ToolSet) verifyFindingProofForTask(ctx context.Context, nodeID int64) (*db.FindingProofCheck, error) {
	if t == nil || t.ts == nil {
		return nil, errors.New("exploration store unavailable")
	}
	if t.taskID <= 0 {
		return &db.FindingProofCheck{Reason: "task context is unavailable"}, nil
	}
	if t.taskTrafficChecker == nil {
		return nil, errors.New("task traffic capture verification is unavailable")
	}
	return t.ts.VerifyFindingProofForTask(ctx, t.taskID, nodeID, t.taskTrafficChecker)
}

func (t *ToolSet) verifyCapabilityTrafficRef(ctx context.Context, trafficID, host string) error {
	if t == nil || t.taskID <= 0 {
		return errors.New("task context is unavailable")
	}
	if t.taskTrafficChecker == nil {
		return errors.New("task traffic verification is unavailable")
	}
	exists, err := t.taskTrafficChecker(ctx, t.taskID, trafficID)
	if err != nil {
		return fmt.Errorf("task traffic lookup failed (fail-closed): %v", err)
	}
	if !exists {
		return errors.New("does not exist in this task's capture")
	}
	if t.taskTrafficHostChecker == nil {
		return errors.New("traffic host verification is unavailable")
	}
	exchangeHost, ok, err := t.taskTrafficHostChecker(ctx, t.taskID, trafficID)
	if err != nil {
		return fmt.Errorf("traffic host lookup failed (fail-closed): %v", err)
	}
	if !ok {
		return errors.New("exchange is missing or not owned by this task")
	}
	if host == "" || canonicalEntityHost(exchangeHost) != host {
		return fmt.Errorf("exchange host %q does not match capability host %q", exchangeHost, host)
	}
	if t.taskHostScopeChecker == nil {
		return errors.New("operator-approved scope verification is unavailable")
	}
	inScope, err := t.taskHostScopeChecker(ctx, t.taskID, host)
	if err != nil {
		return fmt.Errorf("approved scope lookup failed (fail-closed): %v", err)
	}
	if !inScope {
		return fmt.Errorf("host %q is outside the current operator-approved scope", host)
	}
	return nil
}

// untrustedFactError marks a fact that does not satisfy the server-side trust
// gate, as opposed to a lookup failure that must fail closed as an
// infrastructure error. Consumers that only need a boolean verdict (stagnation
// progress) distinguish the two with errors.As.
type untrustedFactError struct{ msg string }

func (e *untrustedFactError) Error() string { return e.msg }

func untrustedFact(msg string) error { return &untrustedFactError{msg: msg} }

// verifyProvenFact is the shared fact trust gate: a fact can prove a claim only
// when it was observed, carries verified task-local provenance tied to a
// recorded activity of this task, never declares the target's own response as
// its source, and its evidence lines are the recorded lines it quotes
// (tool_output) whose tool result is then classified server-side as a trusted
// structured observation rather than target-controlled text.
func (t *ToolSet) verifyProvenFact(ctx context.Context, node *db.Node) error {
	if t == nil || t.ts == nil {
		return errors.New("exploration store unavailable")
	}
	if node == nil || node.Kind != db.KindFact {
		return untrustedFact("not a fact node")
	}
	var fp map[string]any
	if err := json.Unmarshal(node.Payload, &fp); err != nil {
		return untrustedFact("unreadable fact payload")
	}
	provRaw, _ := fp["provenance"].(string)
	prov := strings.ToLower(strings.TrimSpace(provRaw))
	switch prov {
	case factProvenanceOperator, factProvenanceRecorded:
	case factProvenanceUnverified:
		note, _ := fp["provenance_note"].(string)
		if note == "" {
			note = "its evidence is not tied to a recorded activity"
		}
		return untrustedFact(fmt.Sprintf("is unverified (%s)", note))
	default:
		return untrustedFact(fmt.Sprintf("has missing or unverified provenance %q", provRaw))
	}
	confidence, _ := fp["confidence"].(string)
	if strings.ToLower(strings.TrimSpace(confidence)) != "observed" {
		if confidence == "" {
			confidence = "none"
		}
		return untrustedFact(fmt.Sprintf("has confidence %q, and only an observed fact proves a claim", confidence))
	}
	sourceRaw, _ := fp["source"].(string)
	source := strings.ToLower(strings.TrimSpace(sourceRaw))
	if source == factSourceTargetResponse {
		return untrustedFact("has source \"target_response\" (its content comes from the target, which could have planted it), and such a fact never proves a claim")
	}
	if source == factSourceOperatorInput {
		return untrustedFact("has source \"operator_input\"; matching words inside an operator message is not a structured confirmation, and only an explicit operator goal confirmation (with operator identity and reason) can close a goal")
	}
	if source != factSourceToolOutput || prov != factProvenanceRecorded {
		return untrustedFact(fmt.Sprintf("has source %q with provenance %q, which cannot prove a claim", sourceRaw, provRaw))
	}
	var actID int64
	if rawID, ok := fp["provenance_activity_id"].(float64); ok && rawID > 0 {
		actID = int64(rawID)
	}
	okAct, err := t.ts.ActivityMatchesProvenance(actID, false)
	if err != nil {
		return fmt.Errorf("activity verification unavailable (fail-closed): %v", err)
	}
	if !okAct {
		return untrustedFact("is not backed by a matching recorded activity in this task")
	}
	evidenceRaw, _ := fp["evidence"].(string)
	quoted, fits := factQuotedLines(evidenceRaw)
	holds, err := t.ts.ToolResultContainsQuotedLines(actID, quoted)
	if err != nil {
		return fmt.Errorf("evidence verification unavailable (fail-closed): %v", err)
	}
	if !fits || len(quoted) == 0 || !holds {
		return untrustedFact("has an evidence line that is not in the tool result it is tied to")
	}
	rec, err := t.ts.RecordedToolResult(actID)
	if err != nil {
		return fmt.Errorf("evidence trust classification unavailable (fail-closed): %v", err)
	}
	if dec := classifyRecordedToolObservation(rec, quoted); dec.Trust != evidenceTrustedStructured {
		return untrustedFact(fmt.Sprintf("its tool result is not a trusted structured observation: %s", dec.Reason))
	}
	return nil
}
