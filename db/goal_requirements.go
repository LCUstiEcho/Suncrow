package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Goal acceptance criteria are written only by the server from operator input
// (and task configuration). A worker's set_goals call can never set them: a
// model-supplied vulnclass is metadata, not a proof criterion.
const (
	GoalAcceptanceFinding     = "finding"
	GoalAcceptanceObservation = "observation"
	GoalAcceptanceCapability  = "capability"
)

// GoalAcceptance is the server-checkable criterion that decides whether a
// piece of evidence satisfies a goal. Host is always part of the criterion so
// one asset's proof can never close another asset's goal.
type GoalAcceptance struct {
	Kind      string `json:"kind"`
	VulnClass string `json:"vulnclass,omitempty"`
	Dimension string `json:"dimension,omitempty"`
	Host      string `json:"host"`
	SetBy     string `json:"set_by,omitempty"`
	SetAt     string `json:"set_at,omitempty"`
}

// GoalOperatorConfirmation records an explicit operator confirmation that a
// goal is met. It is valid only for the requirements version it confirmed; an
// edit bumps the version and clears the confirmation.
type GoalOperatorConfirmation struct {
	By                  string `json:"by"`
	Reason              string `json:"reason"`
	At                  string `json:"at"`
	RequirementsVersion int    `json:"requirements_version"`
}

// GoalPayloadMeta is the server-owned part of a goal payload.
type GoalPayloadMeta struct {
	Text                 string
	VulnClass            string
	RequirementsVersion  int
	Acceptance           *GoalAcceptance
	OperatorConfirmation *GoalOperatorConfirmation
}

func normalizeAcceptanceHost(host string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return "", errors.New("acceptance host is required")
	}
	if strings.ContainsAny(h, "/\\ \t\r\n@?#") || strings.Contains(h, ":") {
		return "", fmt.Errorf("acceptance host %q must be a bare hostname or IP without scheme, port or path", host)
	}
	return h, nil
}

// NormalizeGoalAcceptance validates and normalizes an operator-supplied
// acceptance criterion. A nil acceptance means "no machine-checkable criterion"
// and returns nil.
func NormalizeGoalAcceptance(a *GoalAcceptance, actor string) (*GoalAcceptance, error) {
	if a == nil {
		return nil, nil
	}
	kind := strings.ToLower(strings.TrimSpace(a.Kind))
	if kind == "" || kind == "none" {
		return nil, nil
	}
	host, err := normalizeAcceptanceHost(a.Host)
	if err != nil {
		return nil, err
	}
	out := &GoalAcceptance{
		Kind:  kind,
		Host:  host,
		SetBy: strings.TrimSpace(actor),
		SetAt: time.Now().UTC().Format(time.RFC3339),
	}
	switch kind {
	case GoalAcceptanceFinding:
		out.VulnClass = strings.TrimSpace(a.VulnClass)
		if out.VulnClass == "" {
			return nil, errors.New("finding acceptance requires vulnclass")
		}
	case GoalAcceptanceObservation, GoalAcceptanceCapability:
		out.Dimension = strings.TrimSpace(a.Dimension)
		if out.Dimension == "" {
			return nil, fmt.Errorf("%s acceptance requires dimension (the structured test_dimension/object to match)", kind)
		}
	default:
		return nil, fmt.Errorf("unknown goal acceptance kind %q (want finding, observation or capability)", a.Kind)
	}
	return out, nil
}

// GoalPayload returns the server-owned fields of a raw goal payload. Legacy
// goals without requirements_version are treated as version 1 with no
// acceptance criterion (they cannot be closed automatically).
func GoalPayload(raw []byte) (*GoalPayloadMeta, error) {
	var p struct {
		Text                 string                    `json:"text"`
		VulnClass            string                    `json:"vulnclass,omitempty"`
		RequirementsVersion  int                       `json:"requirements_version,omitempty"`
		Acceptance           *GoalAcceptance           `json:"acceptance,omitempty"`
		OperatorConfirmation *GoalOperatorConfirmation `json:"operator_confirmation,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.RequirementsVersion <= 0 {
		p.RequirementsVersion = 1
	}
	return &GoalPayloadMeta{
		Text:                 p.Text,
		VulnClass:            p.VulnClass,
		RequirementsVersion:  p.RequirementsVersion,
		Acceptance:           p.Acceptance,
		OperatorConfirmation: p.OperatorConfirmation,
	}, nil
}

// NewGoalPayload builds the payload for a newly created goal. acceptance must
// already be normalized by the caller (operator path only); agent paths pass
// nil.
func NewGoalPayload(text, vulnclass string, acceptance *GoalAcceptance) map[string]any {
	payload := map[string]any{"text": text, "requirements_version": 1}
	if vc := strings.TrimSpace(vulnclass); vc != "" {
		payload["vulnclass"] = vc
	}
	if acceptance != nil {
		payload["acceptance"] = acceptance
	}
	return payload
}

func goalTaskIDTx(tx *sql.Tx, expID int64) int64 {
	var taskID int64
	if err := tx.QueryRow(`SELECT id FROM tasks WHERE exploration_id=$1 ORDER BY id LIMIT 1`, expID).Scan(&taskID); err != nil {
		return 0
	}
	return taskID
}

func recordGoalAuditTx(tx *sql.Tx, taskID int64, actor, action string, goalID int64, before, after any) error {
	var b, a any
	if before != nil {
		if raw, err := json.Marshal(before); err == nil {
			b = string(raw)
		}
	}
	if after != nil {
		if raw, err := json.Marshal(after); err == nil {
			a = string(raw)
		}
	}
	var taskArg any
	if taskID > 0 {
		taskArg = taskID
	}
	_, err := tx.Exec(`
INSERT INTO audit_events (actor_type, actor_id, task_id, action, target, before, after)
VALUES ('user', $1, $2, $3, $4, $5::jsonb, $6::jsonb)`,
		strings.TrimSpace(actor), taskArg, action, fmt.Sprintf("goal:%d", goalID), b, a)
	return err
}

// UpdateGoalRequirements replaces a goal's requirements (text, vulnclass and
// optional operator acceptance criterion), bumps requirements_version, clears
// any prior operator confirmation and reopens a goal that was met: a met state
// must never be inherited by edited requirements.
func (s *ExplorationStore) UpdateGoalRequirements(id int64, text, vulnclass string, acceptance *GoalAcceptance, actor string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	var raw []byte
	var state string
	err = tx.QueryRow(`SELECT payload, state FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind='goal' FOR UPDATE`, id, s.expID).Scan(&raw, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("goal does not exist")
	}
	if err != nil {
		return 0, err
	}
	meta, err := GoalPayload(raw)
	if err != nil {
		return 0, err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		payload = map[string]any{}
	}
	newVersion := meta.RequirementsVersion + 1
	payload["text"] = text
	if vc := strings.TrimSpace(vulnclass); vc != "" {
		payload["vulnclass"] = vc
	} else {
		delete(payload, "vulnclass")
	}
	payload["requirements_version"] = newVersion
	if acceptance != nil {
		payload["acceptance"] = acceptance
	} else {
		delete(payload, "acceptance")
	}
	delete(payload, "operator_confirmation")
	encoded, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	newState := state
	if state == "met" {
		newState = "open"
	}
	if _, err := tx.Exec(`UPDATE exploration_nodes SET payload=$2, state=$3, content_version=content_version+1 WHERE id=$1 AND exploration_id=$4`,
		id, string(encoded), newState, s.expID); err != nil {
		return 0, err
	}
	if err := recordGoalAuditTx(tx, goalTaskIDTx(tx, s.expID), actor, "goal.requirements", id,
		map[string]any{"text": meta.Text, "vulnclass": meta.VulnClass, "requirements_version": meta.RequirementsVersion, "state": state},
		map[string]any{"text": text, "vulnclass": vulnclass, "requirements_version": newVersion, "acceptance": acceptance, "state": newState}); err != nil {
		return 0, err
	}
	if err := reconcileExplorationFrontiersTx(tx, s.expID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return newVersion, nil
}

// ConfirmGoalByOperator records an explicit operator confirmation that the
// goal is met. Only the operator HTTP path calls it; worker tools cannot. The
// confirmation is bound to the current requirements version and audited with
// the operator identity and reason.
func (s *ExplorationStore) ConfirmGoalByOperator(id int64, by, reason string) error {
	by = strings.TrimSpace(by)
	reason = strings.TrimSpace(reason)
	if by == "" {
		return errors.New("operator identity is required")
	}
	if reason == "" {
		return errors.New("a confirmation reason is required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var raw []byte
	var state string
	err = tx.QueryRow(`SELECT payload, state FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind='goal' FOR UPDATE`, id, s.expID).Scan(&raw, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("goal does not exist")
	}
	if err != nil {
		return err
	}
	meta, err := GoalPayload(raw)
	if err != nil {
		return err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		payload = map[string]any{}
	}
	conf := &GoalOperatorConfirmation{
		By:                  by,
		Reason:              reason,
		At:                  time.Now().UTC().Format(time.RFC3339),
		RequirementsVersion: meta.RequirementsVersion,
	}
	payload["requirements_version"] = meta.RequirementsVersion
	payload["operator_confirmation"] = conf
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE exploration_nodes SET payload=$2, state='met', content_version=content_version+1 WHERE id=$1 AND exploration_id=$3`,
		id, string(encoded), s.expID); err != nil {
		return err
	}
	if err := recordGoalAuditTx(tx, goalTaskIDTx(tx, s.expID), by, "goal.confirm", id,
		map[string]any{"state": state, "requirements_version": meta.RequirementsVersion},
		map[string]any{"state": "met", "requirements_version": meta.RequirementsVersion, "reason": reason}); err != nil {
		return err
	}
	if err := reconcileExplorationFrontiersTx(tx, s.expID); err != nil {
		return err
	}
	return tx.Commit()
}

// GoalProvingEvidenceIDs returns every evidence node the goal has a proves
// edge from (ordered by node id). Edges are kept as an audit trail after an
// invalidation; the effective-proof recomputation re-verifies each of them.
func (s *ExplorationStore) GoalProvingEvidenceIDs(goalID int64) ([]int64, error) {
	rows, err := s.db.Query(`
SELECT e.src_id
FROM exploration_edges e
JOIN exploration_nodes n ON n.id=e.src_id AND n.exploration_id=e.exploration_id
WHERE e.exploration_id=$1 AND e.rel='proves' AND e.dst_id=$2
  AND n.kind IN ('fact','finding')
ORDER BY e.src_id`, s.expID, goalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ProveGoalAtomic writes the proves edge and marks the goal met in one
// transaction, fenced by the requirements version the caller verified and the
// evidence node's content version. A concurrent edit, deletion or evidence
// mutation makes the call fail and leaves both the edge and the state
// untouched.
func (s *ExplorationStore) ProveGoalAtomic(goalID, evidenceID int64, expectedGoalVersion, expectedEvidenceVersion int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var raw []byte
	err = tx.QueryRow(`SELECT payload FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind='goal' FOR UPDATE`,
		goalID, s.expID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrGoalProofConflict
	}
	if err != nil {
		return err
	}
	meta, err := GoalPayload(raw)
	if err != nil {
		return err
	}
	if meta.RequirementsVersion != expectedGoalVersion {
		return ErrGoalProofConflict
	}
	var evVersion int
	err = tx.QueryRow(`SELECT content_version FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind IN ('fact','finding') FOR UPDATE`,
		evidenceID, s.expID).Scan(&evVersion)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && evVersion != expectedEvidenceVersion) {
		return ErrGoalProofConflict
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`
INSERT INTO exploration_edges(exploration_id, src_id, rel, dst_id) VALUES ($1,$2,'proves',$3)
ON CONFLICT (exploration_id, src_id, rel, dst_id) DO NOTHING`, s.expID, evidenceID, goalID); err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE exploration_nodes SET state='met', content_version=content_version+1
WHERE id=$1 AND exploration_id=$2 AND kind='goal' AND payload->>'requirements_version' IS NOT DISTINCT FROM $3`, goalID, s.expID, fmt.Sprint(expectedGoalVersion))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrGoalProofConflict
	}
	return tx.Commit()
}

// ErrGoalProofConflict reports that a goal proof could not be committed because
// the goal's requirements or the evidence changed after they were verified.
var ErrGoalProofConflict = errors.New("goal requirements or evidence changed concurrently")

// ReopenGoal moves a met goal back to open and bumps its content version.
func (s *ExplorationStore) ReopenGoal(goalID int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE exploration_nodes SET state='open', content_version=content_version+1
WHERE id=$1 AND exploration_id=$2 AND kind='goal' AND state='met'`, goalID, s.expID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReopenGoalsForTask moves every met goal of the task whose id is in ids back
// to open in one statement. It returns how many goals were reopened.
func (s *ExplorationStore) ReopenGoals(ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	placeholders := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, s.expID)
	for i, id := range ids {
		placeholders = append(placeholders, fmt.Sprintf("$%d", i+2))
		args = append(args, id)
	}
	res, err := s.db.Exec(fmt.Sprintf(`UPDATE exploration_nodes SET state='open', content_version=content_version+1
WHERE exploration_id=$1 AND kind='goal' AND state='met' AND id IN (%s)`, strings.Join(placeholders, ",")), args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// RecordGoalAbandoned audits an operator deleting/abandoning a goal before its
// node is removed, so the decision stays in the audit trail separate from a
// successful completion.
func (s *ExplorationStore) RecordGoalAbandoned(goalID int64, by, reason string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var raw []byte
	var state string
	err = tx.QueryRow(`SELECT payload, state FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind='goal'`, goalID, s.expID).Scan(&raw, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("goal does not exist")
	}
	if err != nil {
		return err
	}
	meta, _ := GoalPayload(raw)
	var text string
	if meta != nil {
		text = meta.Text
	}
	action := "goal.abandon"
	if strings.TrimSpace(reason) == "" {
		reason = "(no reason given)"
	}
	if err := recordGoalAuditTx(tx, goalTaskIDTx(tx, s.expID), by, action, goalID,
		map[string]any{"state": state, "text": text},
		map[string]any{"abandoned": true, "reason": reason}); err != nil {
		return err
	}
	return tx.Commit()
}

// GoalRequirementVersion reads the current requirements version of a goal.
func (s *ExplorationStore) GoalRequirementVersion(goalID int64) (int, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT payload FROM exploration_nodes WHERE id=$1 AND exploration_id=$2 AND kind='goal'`, goalID, s.expID).Scan(&raw)
	if err != nil {
		return 0, err
	}
	meta, err := GoalPayload(raw)
	if err != nil {
		return 0, err
	}
	return meta.RequirementsVersion, nil
}

// GoalNodeVersion returns the content_version of any exploration node.
func (s *ExplorationStore) NodeContentVersion(nodeID int64) (int, error) {
	var v int
	err := s.db.QueryRow(`SELECT content_version FROM exploration_nodes WHERE id=$1 AND exploration_id=$2`, nodeID, s.expID).Scan(&v)
	return v, err
}

// touchFindingNodeTx bumps the finding node's content version so goal proofs
// bound to it observe the evidence change as a version conflict.
func touchFindingNodeTx(tx *sql.Tx, findingID int64) error {
	_, err := tx.Exec(`UPDATE exploration_nodes SET content_version=content_version+1 WHERE id=(SELECT node_id FROM findings WHERE id=$1) AND kind='finding'`, findingID)
	return err
}
