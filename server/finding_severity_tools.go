package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

// findingSeverityTools are host tools that edit an existing finding's risk
// rating. They are seeded separately from orchestrationTools() so they are NOT
// default-bound to Auto by seedAutoDefaultBindings; the default owners are the
// roles that triage or write reports.
func (s *Server) findingSeverityTools() []actool.CoreTool {
	return []actool.CoreTool{s.toolSetFindingSeverity()}
}

func (s *Server) seedFindingSeverityTools() {
	bound := json.RawMessage(`["reporter","planner","mainagent"]`)
	for _, t := range s.findingSeverityTools() {
		schema, _ := json.Marshal(t.InputSchema())
		if err := s.m.PG().SeedTool(t.Name(), t.Description(), schema, bound); err != nil {
			log.Printf("[tools] seed %s failed: %v", t.Name(), err)
		}
	}
}

// findingSeverityWritableByCaller returns the caller task that owns f. Manual
// chats, findings of other tasks and findings inherited into the caller task
// are refused (inherited findings are read-only, as with reports).
func (s *Server) findingSeverityWritableByCaller(ctx context.Context, f *db.DBFinding) (int64, error) {
	ids := findingCallerTaskIDs(ctx)
	if len(ids) == 0 {
		return 0, errors.New("set_finding_severity requires a task context; manual chats cannot change a finding's severity")
	}
	inherited := false
	for _, id := range ids {
		task := s.m.ResolveTask(strconv.FormatInt(id, 10))
		if task == nil {
			continue
		}
		_, in, allowed := findingProvenanceInTask(task, f.TaskID)
		if !allowed {
			continue
		}
		if !in {
			return id, nil
		}
		inherited = true
	}
	if inherited {
		return 0, errors.New("findings inherited from another task are read-only; change the severity in the source task")
	}
	return 0, fmt.Errorf("the current task cannot change finding %d: it belongs to another task", f.ID)
}

func (s *Server) toolSetFindingSeverity() actool.CoreTool {
	levels := []string{db.SeverityCritical, db.SeverityHigh, db.SeverityMedium, db.SeverityLow}
	return actool.Build(actool.Spec{
		Name: "set_finding_severity",
		Description: "Change the severity of an existing standalone finding (finding_id is the standalone ID, not an exploration node ID). " +
			"This only changes the severity and its exploration-node mirror: it does not alter the report, evidence, verification status, status or goal proof. " +
			"expected_severity is the severity you last read and acts as a compare-and-set guard; if someone changed it in the meantime the call fails and tells you the current value, so re-read before retrying. " +
			"reason is required and recorded in the audit trail. A call that sets the value it already has is an idempotent no-op. " +
			"Manual chats, findings of other tasks, inherited read-only findings and triage tasks are refused.",
		Schema: objSchema(map[string]any{
			"finding_id":        strParam("standalone finding record ID, read from the finding_id field of list_task_findings / get_task_node_detail"),
			"severity":          map[string]any{"type": "string", "enum": levels, "description": "new severity level"},
			"expected_severity": map[string]any{"type": "string", "enum": levels, "description": "the severity you last read; rejects the call if the finding has changed since"},
			"reason":            strParam("why the severity is being changed; recorded in the audit trail"),
		}, "finding_id", "severity", "expected_severity", "reason"),
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, raw json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			if agent.RunInfoFrom(ctx).TaskMode == db.TaskModeTriage {
				return actool.Errorf("set_finding_severity is unavailable in a finding-triage task: triage never modifies original findings"), nil
			}
			var args struct {
				FindingID json.RawMessage `json:"finding_id"`
				Severity  string          `json:"severity"`
				Expected  string          `json:"expected_severity"`
				Reason    string          `json:"reason"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			id := parseProfileID(args.FindingID)
			if id <= 0 {
				return actool.Errorf("finding_id must be the standalone finding record ID, not an exploration node ID"), nil
			}
			next := db.NormalizeFindingSeverity(args.Severity)
			if !db.ValidSeverity(next) {
				return actool.Errorf("severity must be one of critical, high, medium, low"), nil
			}
			expected := db.NormalizeFindingSeverity(args.Expected)
			if !db.ValidSeverity(expected) {
				return actool.Errorf("expected_severity is required and must be the severity you last read (critical, high, medium or low)"), nil
			}
			reason := strings.TrimSpace(args.Reason)
			if reason == "" {
				return actool.Errorf("reason is required: state why the severity is being changed"), nil
			}
			f, err := s.m.pg.GetFinding(id)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if f == nil {
				return actool.Errorf(fmt.Sprintf("%v: finding_id=%d. Read the standalone finding_id from list_task_findings / get_task_node_detail", db.ErrFindingNotFound, id)), nil
			}
			taskID, err := s.findingSeverityWritableByCaller(ctx, f)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			agentKey := "agent"
			if tc != nil && strings.TrimSpace(tc.AgentID) != "" {
				agentKey = strings.TrimSpace(tc.AgentID)
			}
			res, err := s.m.pg.ChangeFindingSeverity(ctx, db.FindingSeverityChange{
				FindingID:        id,
				Severity:         next,
				ExpectedSeverity: expected,
				ActorType:        "agent",
				ActorID:          fmt.Sprintf("agent:%s:task-%d", agentKey, taskID),
				Reason:           reason,
			})
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if !res.Found {
				return actool.Errorf(fmt.Sprintf("%v: finding_id=%d", db.ErrFindingNotFound, id)), nil
			}
			if res.Conflict {
				return actool.Errorf(fmt.Sprintf("severity conflict: finding %d is now %q (expected %q); re-read the finding and retry with the current expected_severity",
					id, res.Current, expected)), nil
			}
			return jsonResult(map[string]any{
				"finding_id":        id,
				"previous_severity": res.Previous,
				"severity":          res.Current,
				"changed":           res.Changed,
			})
		},
	})
}
