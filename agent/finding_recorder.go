package agent

import (
	"context"

	"github.com/LCUstiEcho/suncrow/db"
)

// FindingRecorder is injected by the host; agents never synthesize or copy
// evidence bodies themselves. Its implementation owns the atomic write.
type FindingRecorder interface {
	Record(context.Context, db.RecordFindingInput, []db.TrafficRef) (*db.RecordedFinding, error)
}

// TrafficCaptureChecker is implemented by a FindingRecorder that owns the live
// traffic capture (the host's evidence store). Plan() hands it to prove_goal so
// a finding's bound traffic_ref must still exist in that capture. Without it,
// finding proofs are refused (#124, P4.3).
type TrafficCaptureChecker interface {
	TrafficExists(ctx context.Context, trafficID string) (bool, error)
}

// TaskTrafficCaptureChecker is implemented by a FindingRecorder that can verify
// a captured exchange exists and belongs to a specific task. record_coverage
// uses it so one task cannot cite another task's or unowned traffic as
// clean-coverage evidence.
type TaskTrafficCaptureChecker interface {
	TrafficExistsForTask(ctx context.Context, taskID int64, trafficID string) (bool, error)
}

// TaskTrafficHostChecker is implemented by a FindingRecorder that can report
// the recorded host of an exchange owned by a specific task. Capability
// verification uses it to match cited traffic_refs against the claim's host.
type TaskTrafficHostChecker interface {
	TrafficHostForTask(ctx context.Context, taskID int64, trafficID string) (string, bool, error)
}

// TaskHostScopeChecker is implemented by a FindingRecorder that can re-read the
// task's operator-approved egress scope for one host.
type TaskHostScopeChecker interface {
	TaskHostInApprovedScope(ctx context.Context, taskID int64, host string) (bool, error)
}

func (t *ToolSet) SetFindingRecorder(r FindingRecorder)   { t.findingRecorder = r }
func (w *Worker) SetFindingRecorder(r FindingRecorder)    { w.findingRecorder = r }
func (p *Planner) SetFindingRecorder(r FindingRecorder)   { p.findingRecorder = r }
func (m *MainAgent) SetFindingRecorder(r FindingRecorder) { m.findingRecorder = r }
