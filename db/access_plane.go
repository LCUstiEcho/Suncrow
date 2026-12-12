package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	SettingAccessEnabled         = "access.enabled"
	SettingAccessTaskEgress      = "access.task_egress.enabled"
	SettingC2Enabled             = "c2.enabled"
	SettingAccessPolicyEpoch     = "access.policy_epoch"
	accessDefaultPolicyEpochText = "0"
)

// AccessPlaneConfig is the global gate for the Access Plane. Every new action
// and every dispatcher claim re-reads these values; they are not cached in the
// process.
type AccessPlaneConfig struct {
	Enabled           bool  `json:"enabled"`
	C2Enabled         bool  `json:"c2_enabled"`
	TaskEgressEnabled bool  `json:"task_egress_enabled"`
	PolicyEpoch       int64 `json:"policy_epoch"`
}

func readAccessSetting(d *DB, key string) (string, bool, error) {
	v, ok, err := d.GetSetting(key)
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(v), ok, nil
}

// AccessPlaneConfig reads the gates with fail-closed defaults. A malformed
// policy epoch is returned as an error instead of being silently reset: the
// caller must not execute actions while the emergency-stop counter is
// unreadable.
func (d *DB) AccessPlaneConfig() (AccessPlaneConfig, error) {
	var cfg AccessPlaneConfig
	readBool := func(key string) (bool, error) {
		raw, ok, err := readAccessSetting(d, key)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
		return raw == "true" || raw == "1", nil
	}
	var err error
	if cfg.Enabled, err = readBool(SettingAccessEnabled); err != nil {
		return cfg, err
	}
	if cfg.C2Enabled, err = readBool(SettingC2Enabled); err != nil {
		return cfg, err
	}
	if cfg.TaskEgressEnabled, err = readBool(SettingAccessTaskEgress); err != nil {
		return cfg, err
	}
	rawEpoch, ok, err := readAccessSetting(d, SettingAccessPolicyEpoch)
	if err != nil {
		return cfg, err
	}
	if !ok || rawEpoch == "" {
		rawEpoch = accessDefaultPolicyEpochText
	}
	cfg.PolicyEpoch, err = strconv.ParseInt(rawEpoch, 10, 64)
	if err != nil || cfg.PolicyEpoch < 0 {
		return cfg, fmt.Errorf("invalid %s %q", SettingAccessPolicyEpoch, rawEpoch)
	}
	return cfg, nil
}

// SetAccessPlaneConfig writes all four gates in one transaction. PolicyEpoch
// is only accepted as an explicit value; callers that mean "bump" use
// BumpAccessPolicyEpoch.
func (d *DB) SetAccessPlaneConfig(cfg AccessPlaneConfig) error {
	if cfg.PolicyEpoch < 0 {
		return fmt.Errorf("policy epoch must be >= 0")
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, value := range map[string]string{
		SettingAccessEnabled:     strconv.FormatBool(cfg.Enabled),
		SettingC2Enabled:         strconv.FormatBool(cfg.C2Enabled),
		SettingAccessTaskEgress:  strconv.FormatBool(cfg.TaskEgressEnabled),
		SettingAccessPolicyEpoch: strconv.FormatInt(cfg.PolicyEpoch, 10),
	} {
		if _, err := tx.Exec(`
INSERT INTO settings(key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, value); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BumpAccessPolicyEpoch increments the emergency-stop counter and returns the
// new value. It does not itself change action rows; the reconciler and
// dispatcher compare the snapshot and deny actions from older epochs.
func (d *DB) BumpAccessPolicyEpoch() (int64, error) {
	var raw string
	err := d.QueryRow(`
INSERT INTO settings(key, value) VALUES ($1, '1')
ON CONFLICT (key) DO UPDATE
SET value = (settings.value::bigint + 1)::text, updated_at = now()
RETURNING value`, SettingAccessPolicyEpoch).Scan(&raw)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("invalid %s after bump: %q", SettingAccessPolicyEpoch, raw)
	}
	return n, nil
}

// StopAccessPlane atomically bumps the policy epoch and closes all three
// switches. A single statement per setting inside one transaction prevents a
// concurrent settings write from leaving one gate open during an emergency.
func (d *DB) StopAccessPlane() (int64, error) {
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, key := range []string{SettingAccessEnabled, SettingC2Enabled, SettingAccessTaskEgress} {
		if _, err := tx.Exec(`
INSERT INTO settings(key, value) VALUES ($1, 'false')
ON CONFLICT (key) DO UPDATE SET value='false', updated_at=now()`, key); err != nil {
			return 0, err
		}
	}
	var raw string
	if err := tx.QueryRow(`
INSERT INTO settings(key, value) VALUES ($1, '1')
ON CONFLICT (key) DO UPDATE
SET value=(settings.value::bigint + 1)::text, updated_at=now()
RETURNING value`, SettingAccessPolicyEpoch).Scan(&raw); err != nil {
		return 0, err
	}
	epoch, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || epoch < 1 {
		return 0, fmt.Errorf("invalid %s after stop: %q", SettingAccessPolicyEpoch, raw)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return epoch, nil
}

// AccessAuditEvent is one row of the operator-visible Access audit trail.
// Before/After are JSON objects encoded by the caller; secrets must already be
// redacted.
type AccessAuditEvent struct {
	ActorType           string
	ActorID             string
	ActorUserID         *int64
	CompanyID           *int64
	AssetID             *int64
	PostexSessionID     *int64
	PostexActionID      *int64
	ApprovalID          *int64
	Action              string
	Target              string
	Before              any
	After               any
	RequestID           string
	RemoteAddr          string
	NetworkPath         string
	EgressReservation   *string
	EgressRunner        *string
	EgressScopeRevision *int64
	RiskTier            string
}

// RecordAccessAudit writes one Access lifecycle/configuration event. The
// action ledger is separate: probe/close/sync/attach/detach never appear in
// postex_actions.
func (d *DB) RecordAccessAudit(ctx context.Context, e AccessAuditEvent) error {
	actorType := strings.TrimSpace(e.ActorType)
	switch actorType {
	case "user", "agent", "system":
	default:
		actorType = "system"
	}
	var before, after any
	if e.Before != nil {
		raw, err := json.Marshal(e.Before)
		if err != nil {
			return err
		}
		before = string(raw)
	}
	if e.After != nil {
		raw, err := json.Marshal(e.After)
		if err != nil {
			return err
		}
		after = string(raw)
	}
	_, err := d.ExecContext(ctx, `
INSERT INTO audit_events (
    actor_type, actor_id, actor_user_id, company_id, asset_id,
    postex_session_id, postex_action_id, approval_id, action, target,
    before, after, request_id, remote_addr, network_path,
    egress_reservation_id, egress_runner_id, egress_scope_revision, risk_tier
) VALUES (
    $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,
    $11::jsonb,$12::jsonb,$13,$14,$15,$16,$17,$18,$19
)`, actorType, e.ActorID, e.ActorUserID, e.CompanyID, e.AssetID,
		e.PostexSessionID, e.PostexActionID, e.ApprovalID, e.Action, e.Target,
		before, after, e.RequestID, e.RemoteAddr, e.NetworkPath,
		e.EgressReservation, e.EgressRunner, e.EgressScopeRevision, e.RiskTier)
	return err
}

// recordAccessAuditTx is the same row as RecordAccessAudit, written in the
// caller's transaction so an action never commits without its audit entry.
func recordAccessAuditTx(ctx context.Context, tx *sql.Tx, e AccessAuditEvent) error {
	actorType := strings.TrimSpace(e.ActorType)
	switch actorType {
	case "user", "agent", "system":
	default:
		actorType = "system"
	}
	var before, after any
	if e.Before != nil {
		raw, err := json.Marshal(e.Before)
		if err != nil {
			return err
		}
		before = string(raw)
	}
	if e.After != nil {
		raw, err := json.Marshal(e.After)
		if err != nil {
			return err
		}
		after = string(raw)
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO audit_events (
    actor_type, actor_id, actor_user_id, company_id, asset_id,
    postex_session_id, postex_action_id, approval_id, action, target,
    before, after, request_id, remote_addr, network_path,
    egress_reservation_id, egress_runner_id, egress_scope_revision, risk_tier
) VALUES (
    $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,
    $11::jsonb,$12::jsonb,$13,$14,$15,$16,$17,$18,$19
)`, actorType, e.ActorID, e.ActorUserID, e.CompanyID, e.AssetID,
		e.PostexSessionID, e.PostexActionID, e.ApprovalID, e.Action, e.Target,
		before, after, e.RequestID, e.RemoteAddr, e.NetworkPath,
		e.EgressReservation, e.EgressRunner, e.EgressScopeRevision, e.RiskTier)
	return err
}

// DenyUnstartedAccessActions is the shared fail-closed transition used by
// switch changes, provider disable and connection changes. It returns the
// number of action rows changed. Actions already running are left alone; the
// dispatcher/provider path converges those to success/failed/unknown.
func (d *DB) DenyUnstartedAccessActions(ctx context.Context, reason string, kind string) (int64, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "access policy changed"
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var rows *sql.Rows
	if strings.TrimSpace(kind) == "" {
		rows, err = tx.QueryContext(ctx, `
UPDATE postex_actions a
SET status='denied', finished_at=now(), error=$1
WHERE a.status IN ('awaiting_approval','queued','dispatching')
RETURNING a.approval_id`, reason)
	} else {
		rows, err = tx.QueryContext(ctx, `
UPDATE postex_actions a
SET status='denied', finished_at=now(), error=$1
FROM postex_sessions s
WHERE a.session_id=s.id AND s.kind=$2
  AND a.status IN ('awaiting_approval','queued','dispatching')
RETURNING a.approval_id`, reason, kind)
	}
	if err != nil {
		return 0, err
	}
	var approvals []int64
	var changed int64
	for rows.Next() {
		changed++
		var approval sql.NullInt64
		if err := rows.Scan(&approval); err != nil {
			rows.Close()
			return 0, err
		}
		if approval.Valid {
			approvals = append(approvals, approval.Int64)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(approvals) > 0 {
		if _, err := tx.ExecContext(ctx, `
UPDATE intercept_pending
SET status='denied', decided_at=now(), decided_by='system',
    audit=COALESCE(audit,'{}'::jsonb) || jsonb_build_object(
        'effective_action','deny',
        'decision_reason',$1::text,
        'execution_status','not_executed')
WHERE id = ANY($2::bigint[]) AND status='pending'`, reason, int64Array(approvals)); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return changed, nil
}

// DenyUnstartedTaskEgressActions is the task_egress switch transition. It
// never rewrites the action to direct: the caller must start a new action
// after the feature is re-enabled and a new reservation exists.
func (d *DB) DenyUnstartedTaskEgressActions(ctx context.Context, reason string) (int64, error) {
	if strings.TrimSpace(reason) == "" {
		reason = "task egress disabled"
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
UPDATE postex_actions
SET status='denied', finished_at=now(), error=$1
WHERE network_path='task_egress'
  AND status IN ('awaiting_approval','queued','dispatching')
RETURNING approval_id`, reason)
	if err != nil {
		return 0, err
	}
	var approvals []int64
	var changed int64
	for rows.Next() {
		changed++
		var approval sql.NullInt64
		if err := rows.Scan(&approval); err != nil {
			rows.Close()
			return 0, err
		}
		if approval.Valid {
			approvals = append(approvals, approval.Int64)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(approvals) > 0 {
		if _, err := tx.ExecContext(ctx, `
UPDATE intercept_pending
SET status='denied', decided_at=now(), decided_by='system',
    audit=COALESCE(audit,'{}'::jsonb) || jsonb_build_object(
        'effective_action','deny',
        'decision_reason',$1::text,
        'execution_status','not_executed')
WHERE id = ANY($2::bigint[]) AND status='pending'`, reason, int64Array(approvals)); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return changed, nil
}

// MarkC2SessionsOffline is used when C2 is disabled globally. It is a
// read-only transition: untrusted Sliver state is not rewritten, and a later
// Enable + Sync is still required to restore an active session.
func (d *DB) MarkC2SessionsOffline(ctx context.Context) (int64, error) {
	tag, err := d.ExecContext(ctx, `
UPDATE postex_sessions SET status='offline'
WHERE kind='c2' AND status IN ('active','idle','stale')`)
	if err != nil {
		return 0, err
	}
	n, _ := tag.RowsAffected()
	return n, nil
}

// denyPendingApprovalsForScopeTx closes the intercept cards that belong to
// actions of one session scope. scope is a code-owned selector, never input.
func denyPendingApprovalsForScopeTx(ctx context.Context, tx *sql.Tx, scope string, id int64, reason string) error {
	var where string
	switch scope {
	case "session":
		where = "a.session_id=$2"
	case "connection":
		where = "s.webshell_connection_id=$2"
	case "provider":
		where = "s.c2_provider_id=$2"
	default:
		return fmt.Errorf("invalid approval scope %q", scope)
	}
	if strings.TrimSpace(reason) == "" {
		reason = "access scope changed"
	}
	_, err := tx.ExecContext(ctx, `
UPDATE intercept_pending p
SET status='denied', decided_at=now(), decided_by='system',
    audit=COALESCE(p.audit,'{}'::jsonb) || jsonb_build_object(
        'effective_action','deny',
        'decision_reason',$1::text,
        'execution_status','not_executed')
WHERE p.status='pending' AND p.id IN (
    SELECT a.approval_id
    FROM postex_actions a
    JOIN postex_sessions s ON s.id=a.session_id
    WHERE a.approval_id IS NOT NULL AND `+where+`
)`, reason, id)
	return err
}

// AccessActionCounts is the Overview aggregate. C2 inclusion is decided by the
// HTTP layer from c2.enabled + role.
type AccessActionCounts struct {
	ActiveSessions       int64 `json:"active_sessions"`
	AwaitingApproval     int64 `json:"awaiting_approval"`
	DegradedC2Servers    int64 `json:"degraded_c2_servers"`
	UnattributedSessions int64 `json:"unattributed_sessions"`
}

// AccessCounts computes the four Overview KPIs with the same visibility rules
// as the session list: company is optional, includeC2 is decided by the caller.
func (d *DB) AccessCounts(ctx context.Context, companyID int64, includeC2 bool) (AccessActionCounts, error) {
	var out AccessActionCounts
	args := []any{}
	where := []string{"1=1"}
	if companyID > 0 {
		args = append(args, companyID)
		where = append(where, fmt.Sprintf("company_id=$%d", len(args)))
	}
	if !includeC2 {
		where = append(where, "kind <> 'c2'")
	}
	q := `SELECT
  COUNT(*) FILTER (WHERE status IN ('active','idle')),
  COUNT(*) FILTER (WHERE attribution_status='unattributed')
FROM postex_sessions WHERE ` + strings.Join(where, " AND ")
	if err := d.QueryRowContext(ctx, q, args...).Scan(&out.ActiveSessions, &out.UnattributedSessions); err != nil {
		return out, err
	}

	actionWhere := []string{"a.status='awaiting_approval'"}
	args = args[:0]
	if companyID > 0 {
		args = append(args, companyID)
		actionWhere = append(actionWhere, fmt.Sprintf("a.company_id=$%d", len(args)))
	}
	if !includeC2 {
		actionWhere = append(actionWhere, "s.kind <> 'c2'")
	}
	if err := d.QueryRowContext(ctx, `
SELECT COUNT(*) FROM postex_actions a
JOIN postex_sessions s ON s.id=a.session_id
WHERE `+strings.Join(actionWhere, " AND "), args...).Scan(&out.AwaitingApproval); err != nil {
		return out, err
	}

	if includeC2 {
		c2Where := []string{"status='degraded'"}
		args = args[:0]
		if companyID > 0 {
			args = append(args, companyID)
			c2Where = append(c2Where, fmt.Sprintf("company_id=$%d", len(args)))
		}
		if err := d.QueryRowContext(ctx, `
SELECT COUNT(*) FROM c2_providers WHERE `+strings.Join(c2Where, " AND "), args...).Scan(&out.DegradedC2Servers); err != nil {
			return out, err
		}
	}
	return out, nil
}

// AccessFlagSnapshot is a small helper used by tests and health checks.
type AccessFlagSnapshot struct {
	Enabled     bool      `json:"enabled"`
	C2Enabled   bool      `json:"c2_enabled"`
	PolicyEpoch int64     `json:"policy_epoch"`
	ReadAt      time.Time `json:"read_at"`
}
