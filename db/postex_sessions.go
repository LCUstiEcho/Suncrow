package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrPostexSessionNotFound = errors.New("access session not found")
	ErrPostexActionNotFound  = errors.New("access action not found")
)

type PostexSession struct {
	ID                   int64          `json:"id"`
	Kind                 string         `json:"kind"`
	SessionKind          string         `json:"session_kind"`
	CompanyID            int64          `json:"company_id"`
	CompanyName          string         `json:"company_name,omitempty"`
	AssetID              *int64         `json:"asset_id,omitempty"`
	AssetLabel           string         `json:"asset_label,omitempty"`
	AttributionStatus    string         `json:"attribution_status"`
	AttributionMethod    string         `json:"attribution_method,omitempty"`
	AttributionNote      string         `json:"attribution_note,omitempty"`
	AttributedBy         string         `json:"attributed_by,omitempty"`
	AttributedByUserID   *int64         `json:"attributed_by_user_id,omitempty"`
	AttributionRevision  int64          `json:"attribution_revision"`
	WebshellConnectionID *int64         `json:"webshell_connection_id,omitempty"`
	C2ProviderID         *int64         `json:"c2_provider_id,omitempty"`
	C2ProviderName       string         `json:"c2_provider_name,omitempty"`
	ExternalID           string         `json:"external_id,omitempty"`
	ListenerName         string         `json:"listener_name,omitempty"`
	OriginTaskID         *int64         `json:"origin_task_id,omitempty"`
	Status               string         `json:"status"`
	Hostname             string         `json:"hostname,omitempty"`
	Username             string         `json:"username,omitempty"`
	OS                   string         `json:"os,omitempty"`
	Arch                 string         `json:"arch,omitempty"`
	PID                  *int           `json:"pid,omitempty"`
	ProcessName          string         `json:"process_name,omitempty"`
	IsAdmin              bool           `json:"is_admin"`
	InternalIP           string         `json:"internal_ip,omitempty"`
	ExternalIP           string         `json:"external_ip,omitempty"`
	TargetHost           string         `json:"target_host,omitempty"`
	TargetPort           *int           `json:"target_port,omitempty"`
	TargetHostSource     string         `json:"target_host_source,omitempty"`
	SleepSeconds         int            `json:"sleep_seconds"`
	JitterPercent        int            `json:"jitter_percent"`
	State                map[string]any `json:"state,omitempty"`
	Note                 string         `json:"note,omitempty"`
	OwnerUserID          *int64         `json:"owner_user_id,omitempty"`
	FirstSeenAt          time.Time      `json:"first_seen_at"`
	LastSeenAt           time.Time      `json:"last_seen_at"`
	MissedSyncCount      int            `json:"missed_sync_count"`
	ClosedAt             *time.Time     `json:"closed_at,omitempty"`
	ActionCount          int64          `json:"action_count"`
	PendingActionCount   int64          `json:"pending_action_count"`
}

type PostexSessionFilter struct {
	CompanyID  int64
	Kind       string
	Status     string
	TaskID     int64
	AssetID    int64
	ProviderID int64
	Query      string
	IncludeC2  bool
	Limit      int
	Offset     int
}

type PostexAction struct {
	ID                          int64          `json:"id"`
	SessionID                   int64          `json:"session_id"`
	CompanyID                   int64          `json:"company_id"`
	AssetID                     int64          `json:"asset_id"`
	AssetLabel                  string         `json:"asset_label,omitempty"`
	AuthorizationID             int64          `json:"-"`
	AttributionRevisionSnapshot int64          `json:"-"`
	RequestSHA256               string         `json:"-"`
	TaskID                      *int64         `json:"task_id,omitempty"`
	TaskName                    string         `json:"task_name,omitempty"`
	ConversationID              *int64         `json:"conversation_id,omitempty"`
	Action                      string         `json:"action"`
	ProviderTaskType            string         `json:"provider_task_type,omitempty"`
	RiskTier                    string         `json:"risk_tier"`
	RiskReason                  string         `json:"risk_reason,omitempty"`
	ClassifierVersion           string         `json:"classifier_version,omitempty"`
	Source                      string         `json:"source"`
	ActorID                     string         `json:"actor_id,omitempty"`
	AgentKey                    string         `json:"agent_key,omitempty"`
	Status                      string         `json:"status"`
	Command                     string         `json:"command,omitempty"`
	CWDSnapshot                 string         `json:"cwd_snapshot,omitempty"`
	TargetHost                  string         `json:"target_host,omitempty"`
	TargetPort                  *int           `json:"target_port,omitempty"`
	NetworkPath                 string         `json:"network_path"`
	EgressReservationID         *string        `json:"egress_reservation_id,omitempty"`
	EgressRunnerID              *string        `json:"egress_runner_id,omitempty"`
	EgressScopeRevision         *int64         `json:"egress_scope_revision,omitempty"`
	EgressExpiresAt             *time.Time     `json:"egress_expires_at,omitempty"`
	ApprovalID                  *int64         `json:"approval_id,omitempty"`
	ApprovalExpiresAt           *time.Time     `json:"approval_expires_at,omitempty"`
	ApprovedBy                  string         `json:"approved_by_snapshot,omitempty"`
	ExternalTaskID              string         `json:"external_task_id,omitempty"`
	ExitCode                    *int           `json:"exit_code,omitempty"`
	OutputPreview               string         `json:"output_preview,omitempty"`
	OutputSHA256                string         `json:"output_sha256,omitempty"`
	OutputBytes                 int64          `json:"output_bytes"`
	OutputTruncated             bool           `json:"output_truncated"`
	Error                       string         `json:"error,omitempty"`
	PolicyEpoch                 int64          `json:"policy_epoch"`
	Request                     map[string]any `json:"request,omitempty"`
	NextPollAt                  *time.Time     `json:"next_poll_at,omitempty"`
	StartedAt                   *time.Time     `json:"started_at,omitempty"`
	FinishedAt                  *time.Time     `json:"finished_at,omitempty"`
	UnknownAt                   *time.Time     `json:"unknown_at,omitempty"`
	ResolvedAt                  *time.Time     `json:"resolved_at,omitempty"`
	ResolvedBy                  string         `json:"resolved_by,omitempty"`
	ResolutionNote              string         `json:"resolution_note,omitempty"`
	DurationMS                  *int64         `json:"duration_ms,omitempty"`
	CreatedAt                   time.Time      `json:"created_at"`
	UpdatedAt                   time.Time      `json:"updated_at"`
}

type PostexActionFilter struct {
	Limit  int
	Offset int
}

func postexSessionFilterWhere(f PostexSessionFilter) (string, []any, error) {
	args := []any{}
	where := []string{"1=1"}
	if f.CompanyID > 0 {
		args = append(args, f.CompanyID)
		where = append(where, fmt.Sprintf("s.company_id=$%d", len(args)))
	}
	switch strings.TrimSpace(f.Kind) {
	case "":
	case "webshell", "c2":
		args = append(args, strings.TrimSpace(f.Kind))
		where = append(where, fmt.Sprintf("s.kind=$%d", len(args)))
	default:
		return "", nil, fmt.Errorf("invalid kind filter")
	}
	if f.Status != "" {
		switch f.Status {
		case "active", "idle", "offline", "closing", "closed", "killed", "stale":
			args = append(args, f.Status)
			where = append(where, fmt.Sprintf("s.status=$%d", len(args)))
		default:
			return "", nil, fmt.Errorf("invalid status filter")
		}
	}
	if !f.IncludeC2 {
		where = append(where, "s.kind <> 'c2'")
	}
	if f.TaskID > 0 {
		args = append(args, f.TaskID)
		n := len(args)
		where = append(where, fmt.Sprintf(`(s.origin_task_id=$%d OR EXISTS (
			SELECT 1 FROM postex_actions x WHERE x.session_id=s.id AND x.task_id=$%d
		))`, n, n))
	}
	if f.AssetID > 0 {
		args = append(args, f.AssetID)
		where = append(where, fmt.Sprintf("s.asset_id=$%d", len(args)))
	}
	if f.ProviderID > 0 {
		args = append(args, f.ProviderID)
		where = append(where, fmt.Sprintf("s.c2_provider_id=$%d", len(args)))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+strings.ToLower(q)+"%")
		n := len(args)
		where = append(where, fmt.Sprintf(`(lower(s.hostname) LIKE $%d OR lower(s.username) LIKE $%d
			OR lower(s.target_host) LIKE $%d OR lower(s.external_id) LIKE $%d
			OR lower(COALESCE(a.domain,'')) LIKE $%d OR lower(COALESCE(a.ip,'')) LIKE $%d)`,
			n, n, n, n, n, n))
	}
	return strings.Join(where, " AND "), args, nil
}

func (d *DB) ListPostexSessions(ctx context.Context, f PostexSessionFilter) ([]*PostexSession, error) {
	whereClause, args, err := postexSessionFilterWhere(f)
	if err != nil {
		return nil, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	rows, err := d.QueryContext(ctx, `
SELECT s.id, s.kind, s.session_kind, s.company_id, COALESCE(c.name,''),
       s.asset_id, COALESCE(NULLIF(a.domain,''), NULLIF(a.ip,''), NULLIF(a.url,''), NULLIF(a.app_name,''), ''),
       s.attribution_status, s.attribution_method, s.attribution_note, s.attributed_by, s.attributed_by_user_id,
       s.attribution_revision, s.webshell_connection_id, s.c2_provider_id,
       COALESCE(p.name,''), s.external_id, s.listener_name, s.origin_task_id,
       s.status, s.hostname, s.username, s.os, s.arch, s.pid, s.process_name,
       s.is_admin, COALESCE(host(s.internal_ip),''), COALESCE(host(s.external_ip),''),
       s.target_host, s.target_port, s.target_host_source,
       s.sleep_seconds, s.jitter_percent, s.state::text, s.note, s.owner_user_id,
       s.first_seen_at, s.last_seen_at, s.missed_sync_count, s.closed_at,
       (SELECT count(*) FROM postex_actions x WHERE x.session_id=s.id),
       (SELECT count(*) FROM postex_actions x WHERE x.session_id=s.id AND x.status='awaiting_approval')
FROM postex_sessions s
LEFT JOIN companies c ON c.id=s.company_id
LEFT JOIN assets a ON a.id=s.asset_id
LEFT JOIN c2_providers p ON p.id=s.c2_provider_id
WHERE `+whereClause+`
ORDER BY (SELECT count(*) FROM postex_actions x WHERE x.session_id=s.id AND x.status='awaiting_approval') DESC,
         s.last_seen_at DESC, s.id DESC
LIMIT $`+fmt.Sprintf("%d", len(args)-1)+` OFFSET $`+fmt.Sprintf("%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PostexSession{}
	for rows.Next() {
		s, err := scanPostexSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) CountPostexSessions(ctx context.Context, f PostexSessionFilter) (int, error) {
	whereClause, args, err := postexSessionFilterWhere(f)
	if err != nil {
		return 0, err
	}
	var total int
	err = d.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM postex_sessions s LEFT JOIN assets a ON a.id=s.asset_id WHERE `+whereClause,
		args...,
	).Scan(&total)
	return total, err
}

func scanPostexSession(rows *sql.Rows) (*PostexSession, error) {
	var s PostexSession
	var assetID, connectionID, providerID, taskID, ownerID, attributedByUserID sql.NullInt64
	var pid, targetPort sql.NullInt64
	var stateRaw string
	var closedAt sql.NullTime
	if err := rows.Scan(
		&s.ID, &s.Kind, &s.SessionKind, &s.CompanyID, &s.CompanyName,
		&assetID, &s.AssetLabel,
		&s.AttributionStatus, &s.AttributionMethod, &s.AttributionNote, &s.AttributedBy, &attributedByUserID,
		&s.AttributionRevision, &connectionID, &providerID,
		&s.C2ProviderName, &s.ExternalID, &s.ListenerName, &taskID,
		&s.Status, &s.Hostname, &s.Username, &s.OS, &s.Arch, &pid, &s.ProcessName,
		&s.IsAdmin, &s.InternalIP, &s.ExternalIP,
		&s.TargetHost, &targetPort, &s.TargetHostSource,
		&s.SleepSeconds, &s.JitterPercent, &stateRaw, &s.Note, &ownerID,
		&s.FirstSeenAt, &s.LastSeenAt, &s.MissedSyncCount, &closedAt,
		&s.ActionCount, &s.PendingActionCount,
	); err != nil {
		return nil, err
	}
	setInt64 := func(src sql.NullInt64, dst **int64) {
		if src.Valid {
			v := src.Int64
			*dst = &v
		}
	}
	setInt := func(src sql.NullInt64, dst **int) {
		if src.Valid {
			v := int(src.Int64)
			*dst = &v
		}
	}
	setInt64(assetID, &s.AssetID)
	setInt64(connectionID, &s.WebshellConnectionID)
	setInt64(providerID, &s.C2ProviderID)
	setInt64(taskID, &s.OriginTaskID)
	setInt64(ownerID, &s.OwnerUserID)
	setInt64(attributedByUserID, &s.AttributedByUserID)
	setInt(pid, &s.PID)
	setInt(targetPort, &s.TargetPort)
	if closedAt.Valid {
		t := closedAt.Time
		s.ClosedAt = &t
	}
	if stateRaw != "" {
		_ = json.Unmarshal([]byte(stateRaw), &s.State)
	}
	return &s, nil
}

func (d *DB) GetPostexSession(ctx context.Context, id int64) (*PostexSession, error) {
	if id <= 0 {
		return nil, ErrPostexSessionNotFound
	}
	rows, err := d.QueryContext(ctx, `
SELECT s.id, s.kind, s.session_kind, s.company_id, COALESCE(c.name,''),
       s.asset_id, COALESCE(NULLIF(a.domain,''), NULLIF(a.ip,''), NULLIF(a.url,''), NULLIF(a.app_name,''), ''),
       s.attribution_status, s.attribution_method, s.attribution_note, s.attributed_by, s.attributed_by_user_id,
       s.attribution_revision, s.webshell_connection_id, s.c2_provider_id,
       COALESCE(p.name,''), s.external_id, s.listener_name, s.origin_task_id,
       s.status, s.hostname, s.username, s.os, s.arch, s.pid, s.process_name,
       s.is_admin, COALESCE(host(s.internal_ip),''), COALESCE(host(s.external_ip),''),
       s.target_host, s.target_port, s.target_host_source,
       s.sleep_seconds, s.jitter_percent, s.state::text, s.note, s.owner_user_id,
       s.first_seen_at, s.last_seen_at, s.missed_sync_count, s.closed_at,
       (SELECT count(*) FROM postex_actions x WHERE x.session_id=s.id),
       (SELECT count(*) FROM postex_actions x WHERE x.session_id=s.id AND x.status='awaiting_approval')
FROM postex_sessions s
LEFT JOIN companies c ON c.id=s.company_id
LEFT JOIN assets a ON a.id=s.asset_id
LEFT JOIN c2_providers p ON p.id=s.c2_provider_id
WHERE s.id=$1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrPostexSessionNotFound
	}
	s, err := scanPostexSession(rows)
	if err != nil {
		return nil, err
	}
	return s, rows.Err()
}

func (d *DB) ListPostexActions(ctx context.Context, sessionID int64, f PostexActionFilter) ([]*PostexAction, error) {
	if sessionID <= 0 {
		return nil, ErrPostexSessionNotFound
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := d.QueryContext(ctx, `
SELECT a.id, a.session_id, a.company_id, a.asset_id, a.asset_label_snapshot,
       a.authorization_id, a.attribution_revision_snapshot,
       a.task_id, a.task_name_snapshot, a.conversation_id,
       a.action, a.provider_task_type, a.risk_tier, a.risk_reason,
       a.classifier_version, a.source, a.actor_id, a.agent_key, a.status,
       a.command, a.cwd_snapshot, a.target_host, a.target_port, a.network_path,
       a.egress_reservation_id::text, a.egress_runner_id::text,
       a.egress_scope_revision, a.egress_expires_at, a.approval_id,
       a.approval_expires_at, a.approved_by_snapshot, a.external_task_id,
       a.exit_code, a.output_preview, a.output_sha256, a.output_bytes,
       a.output_truncated, a.error, a.policy_epoch, a.request::text,
       a.next_poll_at, a.started_at, a.finished_at, a.unknown_at,
       a.resolved_at, a.resolved_by, a.resolution_note, a.duration_ms,
       a.created_at, a.updated_at
FROM postex_actions a
WHERE a.session_id=$1
ORDER BY a.created_at DESC, a.id DESC
LIMIT $2 OFFSET $3`, sessionID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PostexAction{}
	for rows.Next() {
		a, err := scanPostexAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (d *DB) GetPostexAction(ctx context.Context, id int64) (*PostexAction, error) {
	if id <= 0 {
		return nil, ErrPostexActionNotFound
	}
	rows, err := d.QueryContext(ctx, `
SELECT a.id, a.session_id, a.company_id, a.asset_id, a.asset_label_snapshot,
       a.authorization_id, a.attribution_revision_snapshot,
       a.task_id, a.task_name_snapshot, a.conversation_id,
       a.action, a.provider_task_type, a.risk_tier, a.risk_reason,
       a.classifier_version, a.source, a.actor_id, a.agent_key, a.status,
       a.command, a.cwd_snapshot, a.target_host, a.target_port, a.network_path,
       a.egress_reservation_id::text, a.egress_runner_id::text,
       a.egress_scope_revision, a.egress_expires_at, a.approval_id,
       a.approval_expires_at, a.approved_by_snapshot, a.external_task_id,
       a.exit_code, a.output_preview, a.output_sha256, a.output_bytes,
       a.output_truncated, a.error, a.policy_epoch, a.request::text,
       a.next_poll_at, a.started_at, a.finished_at, a.unknown_at,
       a.resolved_at, a.resolved_by, a.resolution_note, a.duration_ms,
       a.created_at, a.updated_at
FROM postex_actions a
WHERE a.id=$1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrPostexActionNotFound
	}
	a, err := scanPostexAction(rows)
	if err != nil {
		return nil, err
	}
	return a, rows.Err()
}

func scanPostexAction(rows *sql.Rows) (*PostexAction, error) {
	var a PostexAction
	var taskID, conversationID, approvalID sql.NullInt64
	var reservation, runner sql.NullString
	var scopeRevision sql.NullInt64
	var targetPort, exitCode sql.NullInt64
	var duration sql.NullInt64
	var egressExpires, approvalExpires, nextPoll, started, finished, unknownAt, resolvedAt sql.NullTime
	var requestRaw string
	if err := rows.Scan(
		&a.ID, &a.SessionID, &a.CompanyID, &a.AssetID, &a.AssetLabel,
		&a.AuthorizationID, &a.AttributionRevisionSnapshot,
		&taskID, &a.TaskName, &conversationID,
		&a.Action, &a.ProviderTaskType, &a.RiskTier, &a.RiskReason,
		&a.ClassifierVersion, &a.Source, &a.ActorID, &a.AgentKey, &a.Status,
		&a.Command, &a.CWDSnapshot, &a.TargetHost, &targetPort, &a.NetworkPath,
		&reservation, &runner,
		&scopeRevision, &egressExpires, &approvalID,
		&approvalExpires, &a.ApprovedBy, &a.ExternalTaskID,
		&exitCode, &a.OutputPreview, &a.OutputSHA256, &a.OutputBytes,
		&a.OutputTruncated, &a.Error, &a.PolicyEpoch, &requestRaw,
		&nextPoll, &started, &finished, &unknownAt,
		&resolvedAt, &a.ResolvedBy, &a.ResolutionNote, &duration,
		&a.CreatedAt, &a.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if taskID.Valid {
		v := taskID.Int64
		a.TaskID = &v
	}
	if conversationID.Valid {
		v := conversationID.Int64
		a.ConversationID = &v
	}
	if approvalID.Valid {
		v := approvalID.Int64
		a.ApprovalID = &v
	}
	if reservation.Valid {
		v := reservation.String
		a.EgressReservationID = &v
	}
	if runner.Valid {
		v := runner.String
		a.EgressRunnerID = &v
	}
	if scopeRevision.Valid {
		v := scopeRevision.Int64
		a.EgressScopeRevision = &v
	}
	if targetPort.Valid {
		v := int(targetPort.Int64)
		a.TargetPort = &v
	}
	if exitCode.Valid {
		v := int(exitCode.Int64)
		a.ExitCode = &v
	}
	if duration.Valid {
		v := duration.Int64
		a.DurationMS = &v
	}
	setTime := func(src sql.NullTime, dst **time.Time) {
		if src.Valid {
			v := src.Time
			*dst = &v
		}
	}
	setTime(egressExpires, &a.EgressExpiresAt)
	setTime(approvalExpires, &a.ApprovalExpiresAt)
	setTime(nextPoll, &a.NextPollAt)
	setTime(started, &a.StartedAt)
	setTime(finished, &a.FinishedAt)
	setTime(unknownAt, &a.UnknownAt)
	setTime(resolvedAt, &a.ResolvedAt)
	if requestRaw != "" {
		_ = json.Unmarshal([]byte(requestRaw), &a.Request)
	}
	return &a, nil
}
