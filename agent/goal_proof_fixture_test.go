package agent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// operatorAcceptGoal writes an operator-authored acceptance criterion onto a
// goal through the same store path the operator API uses.
func operatorAcceptGoal(t *testing.T, store *db.ExplorationStore, goalID int64, acc *db.GoalAcceptance) {
	t.Helper()
	n, err := store.GetNode(goalID)
	if err != nil || n == nil {
		t.Fatalf("read goal %d: %v", goalID, err)
	}
	meta, err := db.GoalPayload(n.Payload)
	if err != nil {
		t.Fatalf("goal %d payload: %v", goalID, err)
	}
	norm, err := db.NormalizeGoalAcceptance(acc, "test-operator")
	if err != nil {
		t.Fatalf("normalize acceptance: %v", err)
	}
	if _, err := store.UpdateGoalRequirements(goalID, meta.Text, meta.VulnClass, norm, "test-operator"); err != nil {
		t.Fatalf("set goal acceptance: %v", err)
	}
}

// appendTrustedScanRecord appends the paired tool_use/tool_result activity for
// a single trusted structured shell command (e.g. "nmap -p 6379 10.0.0.1")
// and returns the tool_result activity id.
func appendTrustedScanRecord(t *testing.T, store *db.ExplorationStore, intent int64, command, output string) int64 {
	t.Helper()
	useID := fmt.Sprintf("trusted-use-%d", time.Now().UnixNano())
	var nodeID *int64
	if intent > 0 {
		nodeID = &intent
	}
	if _, err := store.AppendActivity(db.Activity{
		NodeID: nodeID, Worker: "worker-1", Kind: "tool_use", Tool: "Bash", ToolUseID: useID,
		Detail: fmt.Sprintf(`{"command":%q}`, command),
	}); err != nil {
		t.Fatal(err)
	}
	id, err := store.AppendActivity(db.Activity{
		NodeID: nodeID, Worker: "worker-1", Kind: "tool_result", Tool: "Bash", ToolUseID: useID, Detail: output,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// appendTrustedPlatformResult appends a server-classified structured platform
// tool result (scanner verdict etc.) and returns its activity id.
func appendTrustedPlatformResult(t *testing.T, store *db.ExplorationStore, intent int64, tool, output string) int64 {
	t.Helper()
	var nodeID *int64
	if intent > 0 {
		nodeID = &intent
	}
	id, err := store.AppendActivity(db.Activity{
		NodeID: nodeID, Worker: "worker-1", Kind: "tool_result", Tool: tool, Detail: output,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// wireTaskProofCheckers installs deterministic task-scoped checkers on a
// ToolSet for tests: traffic maps a traffic id to its exchange host, scoped is
// the set of operator-approved hosts.
func wireTaskProofCheckers(tsx *ToolSet, taskID int64, traffic map[string]string, scoped map[string]bool) {
	tsx.SetTaskID(taskID)
	tsx.SetTaskTrafficChecker(func(_ context.Context, got int64, id string) (bool, error) {
		_, ok := traffic[id]
		return got == taskID && ok, nil
	})
	tsx.SetTaskTrafficHostChecker(func(_ context.Context, got int64, id string) (string, bool, error) {
		h, ok := traffic[id]
		if got != taskID || !ok {
			return "", false, nil
		}
		return h, true, nil
	})
	tsx.SetTaskHostScopeChecker(func(_ context.Context, got int64, host string) (bool, error) {
		return got == taskID && scoped[canonicalEntityHost(host)], nil
	})
	tsx.SetTrafficProofChecker(func(_ context.Context, id string) (bool, error) {
		_, ok := traffic[id]
		return ok, nil
	})
}

// addFactNode writes a fact node directly (fixture shortcut) with a recorded
// trusted-observation provenance tied to activityID.
func addTrustedFact(t *testing.T, store *db.ExplorationStore, activityID int64, summary, quote string, extra map[string]any) int64 {
	t.Helper()
	payload := map[string]any{
		"summary":                summary,
		"evidence":               quote,
		"confidence":             "observed",
		"source":                 "tool_output",
		"provenance":             factProvenanceRecorded,
		"provenance_activity_id": activityID,
	}
	for k, v := range extra {
		payload[k] = v
	}
	return addGuardNode(t, store, db.KindFact, payload, "confirmed")
}

// operatorConfirmGoal invokes the same store path as the operator confirm API.
func operatorConfirmGoal(t *testing.T, store *db.ExplorationStore, goalID int64, reason string) {
	t.Helper()
	if err := store.ConfirmGoalByOperator(goalID, "test-operator", reason); err != nil {
		t.Fatalf("operator confirm goal %d: %v", goalID, err)
	}
}
