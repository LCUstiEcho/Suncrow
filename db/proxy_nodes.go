package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// ProxyNode is a row in runners, joined with the owning company name for the
// operator console. The wire name uses the product term; execution_mode stays
// the internal worker/tunnel enum.
type ProxyNode struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	CompanyID         int64             `json:"company_id"`
	CompanyName       string            `json:"company_name"`
	Labels            map[string]string `json:"labels"`
	Status            string            `json:"status"`
	DesiredState      string            `json:"desired_state"`
	Version           string            `json:"version"`
	Platform          string            `json:"platform"`
	BuildChannel      string            `json:"build_channel"`
	OSBuild           string            `json:"os_build"`
	ExecutionMode     string            `json:"execution_mode"`
	Backend           string            `json:"backend"`
	Capabilities      []string          `json:"capabilities"`
	Capacity          int               `json:"capacity"`
	CertFingerprint   string            `json:"cert_fingerprint,omitempty"`
	CertSerial        string            `json:"cert_serial,omitempty"`
	CertNotAfter      *time.Time        `json:"cert_not_after,omitempty"`
	SecretPublicKey   string            `json:"-"`
	LastEpoch         int64             `json:"last_epoch"`
	ControlSeq        int64             `json:"control_seq"`
	DrainReason       string            `json:"drain_reason,omitempty"`
	RevokedReason     string            `json:"revoked_reason,omitempty"`
	CreatedBy         string            `json:"created_by,omitempty"`
	LastError         string            `json:"last_error,omitempty"`
	LastErrorAt       *time.Time        `json:"last_error_at,omitempty"`
	LastSeenAt        *time.Time        `json:"last_seen_at,omitempty"`
	EnrolledAt        *time.Time        `json:"enrolled_at,omitempty"`
	ApprovedAt        *time.Time        `json:"approved_at,omitempty"`
	RevokedAt         *time.Time        `json:"revoked_at,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
	ActiveStreams     int               `json:"active_proxy_streams"`
	RunningTasks      int               `json:"running_tasks"`
	ProxyRejected     int64             `json:"proxy_rejected_total"`
	MaxStreamsPerTask int               `json:"max_streams_per_task,omitempty"`
}

type ProxyNodeCreate struct {
	Name          string            `json:"name"`
	CompanyID     int64             `json:"company_id"`
	ExecutionMode string            `json:"execution_mode"`
	BuildChannel  string            `json:"build_channel"`
	Labels        map[string]string `json:"labels"`
	Capacity      int               `json:"capacity"`
}

type ProxyNodePatch struct {
	Name     *string            `json:"name"`
	Labels   *map[string]string `json:"labels"`
	Capacity *int               `json:"capacity"`
}

type ProxyNodeFilter struct {
	CompanyID int64
	Query     string
	Status    string
	Mode      string
	Channel   string
	Abnormal  bool
	Limit     int
	Offset    int
}

type ProxyNodeStatusCounts struct {
	Online   int `json:"online"`
	Total    int `json:"total"`
	Pending  int `json:"pending"`
	Offline  int `json:"offline"`
	Draining int `json:"draining"`
}

type ProxyCoverageSummary struct {
	Covered    int `json:"covered"`
	Gaps       int `json:"gaps"`
	Overreach  int `json:"overreach"`
	Unverified int `json:"unverified"`
}

type ProxyNodeSummary struct {
	Nodes              ProxyNodeStatusCounts `json:"nodes"`
	CertExpiring       int                   `json:"cert_expiring"`
	ActiveProxyStreams int                   `json:"active_proxy_streams"`
	Coverage           ProxyCoverageSummary  `json:"coverage"`
	Alerts             []string              `json:"alerts,omitempty"`
}

type ProxyAuditEvent struct {
	ID         int64           `json:"id"`
	OccurredAt time.Time       `json:"occurred_at"`
	ActorType  string          `json:"actor_type"`
	ActorID    string          `json:"actor_id"`
	CompanyID  *int64          `json:"company_id,omitempty"`
	RunnerID   string          `json:"runner_id,omitempty"`
	TaskID     *int64          `json:"task_id,omitempty"`
	Action     string          `json:"action"`
	Target     string          `json:"target,omitempty"`
	Before     json.RawMessage `json:"before,omitempty"`
	After      json.RawMessage `json:"after,omitempty"`
	RequestID  string          `json:"request_id,omitempty"`
	RemoteAddr string          `json:"remote_addr,omitempty"`
}

type ProxyAccessAuditFilter struct {
	CompanyID int64
	RunnerID  string
	TaskID    int64
	Kind      string
	Decision  string
	Query     string
	From      time.Time
	To        time.Time
	Limit     int
	Offset    int
}

type ProxyAccessAuditItem struct {
	ID            int64     `json:"id"`
	OccurredAt    time.Time `json:"occurred_at"`
	CompanyID     int64     `json:"company_id"`
	CompanyName   string    `json:"company_name"`
	TaskID        *int64    `json:"task_id,omitempty"`
	RunnerID      string    `json:"runner_id,omitempty"`
	NodeName      string    `json:"node_name,omitempty"`
	Action        string    `json:"action"`
	Target        string    `json:"target,omitempty"`
	Decision      string    `json:"decision"`
	Reason        string    `json:"reason,omitempty"`
	ScopeRevision *int64    `json:"scope_revision,omitempty"`
	RequestID     string    `json:"request_id,omitempty"`
	ResolvedIP    string    `json:"resolved_ip,omitempty"`
	RequestedBy   string    `json:"requested_by,omitempty"`
}

var (
	ErrProxyNodeNotFound = errors.New("proxy node not found")
	ErrProxyNodeConflict = errors.New("proxy node name already exists")
	ErrProxyNodeInUse    = errors.New("proxy node is still referenced by a task")
	ErrProxyNodeInvalid  = errors.New("invalid proxy node")
)

type ProxyNodeStore struct{ db *DB }

func (d *DB) ProxyNodes() *ProxyNodeStore { return &ProxyNodeStore{db: d} }

func validateProxyNodeName(name string) error {
	n := utf8.RuneCountInString(name)
	if n < 3 || n > 64 {
		return fmt.Errorf("%w: name must be 3-64 characters", ErrProxyNodeInvalid)
	}
	return nil
}

func validateProxyNodeLabels(labels map[string]string) error {
	if len(labels) > 16 {
		return fmt.Errorf("%w: at most 16 labels", ErrProxyNodeInvalid)
	}
	for key, value := range labels {
		k, v := utf8.RuneCountInString(key), utf8.RuneCountInString(value)
		if k < 1 || k > 64 || v < 1 || v > 64 {
			return fmt.Errorf("%w: label keys and values must be 1-64 characters", ErrProxyNodeInvalid)
		}
	}
	return nil
}

func normalizeProxyNodeCreate(req ProxyNodeCreate) (ProxyNodeCreate, error) {
	req.Name = strings.TrimSpace(req.Name)
	if err := validateProxyNodeName(req.Name); err != nil {
		return req, err
	}
	if req.CompanyID <= 0 {
		return req, fmt.Errorf("%w: company_id is required", ErrProxyNodeInvalid)
	}
	if req.ExecutionMode == "" {
		req.ExecutionMode = "worker"
	}
	if req.ExecutionMode != "worker" && req.ExecutionMode != "tunnel" {
		return req, fmt.Errorf("%w: execution_mode must be worker or tunnel", ErrProxyNodeInvalid)
	}
	if req.BuildChannel == "" {
		req.BuildChannel = "modern"
	}
	if req.BuildChannel != "modern" && req.BuildChannel != "legacy" {
		return req, fmt.Errorf("%w: build_channel must be modern or legacy", ErrProxyNodeInvalid)
	}
	if req.BuildChannel == "legacy" && req.ExecutionMode != "tunnel" {
		return req, fmt.Errorf("%w: the legacy channel only supports tunnel nodes", ErrProxyNodeInvalid)
	}
	if req.Capacity == 0 {
		req.Capacity = 1
	}
	if req.Capacity < 1 || req.Capacity > 64 {
		return req, fmt.Errorf("%w: capacity must be 1-64", ErrProxyNodeInvalid)
	}
	if req.Labels == nil {
		req.Labels = map[string]string{}
	}
	if err := validateProxyNodeLabels(req.Labels); err != nil {
		return req, err
	}
	return req, nil
}

func (s *ProxyNodeStore) Create(ctx context.Context, req ProxyNodeCreate, createdBy string) (*ProxyNode, error) {
	var err error
	req, err = normalizeProxyNodeCreate(req)
	if err != nil {
		return nil, err
	}

	var companyExists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1)`, req.CompanyID).Scan(&companyExists); err != nil {
		return nil, err
	}
	if !companyExists {
		return nil, fmt.Errorf("%w: company not found", ErrProxyNodeInvalid)
	}

	id := uuid.NewString()
	labels, _ := json.Marshal(req.Labels)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `
INSERT INTO runners (id, name, company_id, labels, status, desired_state,
                     execution_mode, build_channel, capacity, created_by)
VALUES ($1, $2, $3, $4::jsonb, 'pending', 'active', $5, $6, $7, $8)`,
		id, req.Name, req.CompanyID, string(labels), req.ExecutionMode, req.BuildChannel, req.Capacity, createdBy)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrProxyNodeConflict
		}
		return nil, err
	}

	if req.ExecutionMode == "worker" {
		_, err = tx.ExecContext(ctx, `
INSERT INTO runner_quotas (runner_id, max_tasks, max_proxy_streams, max_streams_per_task)
VALUES ($1, $2, NULL, 16)`, id, req.Capacity)
	} else {
		_, err = tx.ExecContext(ctx, `
INSERT INTO runner_quotas (runner_id, max_tasks, max_proxy_streams, max_streams_per_task)
VALUES ($1, NULL, $2, 16)`, id, req.Capacity)
	}
	if err != nil {
		return nil, err
	}

	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "user", ActorID: createdBy, CompanyID: req.CompanyID, RunnerID: id,
		Action: "proxy.node.create", Target: req.Name,
		After: map[string]any{
			"name": req.Name, "execution_mode": req.ExecutionMode,
			"build_channel": req.BuildChannel, "capacity": req.Capacity,
		},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *ProxyNodeStore) Get(ctx context.Context, id string) (*ProxyNode, error) {
	row := s.db.QueryRowContext(ctx, proxyNodeSelect+` WHERE r.id=$1`, id)
	node, err := scanProxyNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProxyNodeNotFound
	}
	return node, err
}

func (s *ProxyNodeStore) List(ctx context.Context, f ProxyNodeFilter) ([]ProxyNode, error) {
	if f.Limit <= 0 {
		f.Limit = 200
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	whereClause, args := proxyNodeFilterWhere(f)
	args = append(args, f.Limit, f.Offset)
	query := proxyNodeSelect + whereClause + fmt.Sprintf(` ORDER BY
		CASE r.status WHEN 'pending' THEN 0 WHEN 'online' THEN 1 WHEN 'draining' THEN 2
		              WHEN 'offline' THEN 3 ELSE 4 END,
		r.created_at DESC, r.id
		LIMIT $%d OFFSET $%d`, len(args)-1, len(args))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProxyNode{}
	for rows.Next() {
		node, err := scanProxyNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *node)
	}
	return out, rows.Err()
}

func (s *ProxyNodeStore) Count(ctx context.Context, f ProxyNodeFilter) (int, error) {
	whereClause, args := proxyNodeFilterWhere(f)
	var total int
	err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM runners r JOIN companies c ON c.id=r.company_id`+whereClause,
		args...,
	).Scan(&total)
	return total, err
}

func proxyNodeFilterWhere(f ProxyNodeFilter) (string, []any) {
	var where []string
	var args []any
	add := func(cond string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.CompanyID > 0 {
		add("r.company_id=$%d", f.CompanyID)
	}
	if f.Status != "" {
		add("r.status=$%d", f.Status)
	}
	if f.Mode != "" {
		add("r.execution_mode=$%d", f.Mode)
	}
	if f.Channel != "" {
		add("r.build_channel=$%d", f.Channel)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+strings.ToLower(q)+"%")
		where = append(where, fmt.Sprintf(
			"(lower(r.name) LIKE $%d OR lower(c.name) LIKE $%d OR lower(r.labels::text) LIKE $%d)",
			len(args), len(args), len(args)))
	}
	if f.Abnormal {
		where = append(where, `(r.status='offline' OR r.last_error <> '' OR
			(r.cert_not_after IS NOT NULL AND r.cert_not_after < now() + interval '30 days'))`)
	}
	if len(where) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

func (s *ProxyNodeStore) Update(ctx context.Context, id string, patch ProxyNodePatch, actor string) (*ProxyNode, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	name := current.Name
	if patch.Name != nil {
		name = strings.TrimSpace(*patch.Name)
		if err := validateProxyNodeName(name); err != nil {
			return nil, err
		}
	}
	labels := current.Labels
	if patch.Labels != nil {
		labels = *patch.Labels
	}
	if labels == nil {
		labels = map[string]string{}
	}
	if err := validateProxyNodeLabels(labels); err != nil {
		return nil, err
	}
	capacity := current.Capacity
	if patch.Capacity != nil {
		capacity = *patch.Capacity
	}
	if capacity < 1 || capacity > 64 {
		return nil, fmt.Errorf("%w: capacity must be 1-64", ErrProxyNodeInvalid)
	}
	labelJSON, _ := json.Marshal(labels)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
UPDATE runners SET name=$2, labels=$3::jsonb, capacity=$4, updated_at=now()
WHERE id=$1`, id, name, string(labelJSON), capacity)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrProxyNodeConflict
		}
		return nil, err
	}
	if current.ExecutionMode == "worker" {
		_, err = tx.ExecContext(ctx, `UPDATE runner_quotas SET max_tasks=$2 WHERE runner_id=$1`, id, capacity)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE runner_quotas SET max_proxy_streams=$2 WHERE runner_id=$1`, id, capacity)
	}
	if err != nil {
		return nil, err
	}
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "user", ActorID: actor, CompanyID: current.CompanyID, RunnerID: id,
		Action: "proxy.node.update", Target: name,
		Before: map[string]any{"name": current.Name, "labels": current.Labels, "capacity": current.Capacity},
		After:  map[string]any{"name": name, "labels": labels, "capacity": capacity},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *ProxyNodeStore) Approve(ctx context.Context, id, actor string) (*ProxyNode, error) {
	return s.mutate(ctx, id, actor, "proxy.node.approve", true, "", "", func(node *ProxyNode) (string, string, error) {
		if node.Status != "pending" {
			return "", "", fmt.Errorf("%w: only a pending node can be approved", ErrProxyNodeInvalid)
		}
		if node.EnrolledAt == nil || node.CertSerial == "" {
			return "", "", fmt.Errorf("%w: install and enroll the agent before approving", ErrProxyNodeNotEnrolled)
		}
		return "approved", "active", nil
	})
}

func (s *ProxyNodeStore) Reject(ctx context.Context, id, reason, actor string) (*ProxyNode, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("%w: reject reason is required", ErrProxyNodeInvalid)
	}
	return s.mutate(ctx, id, actor, "proxy.node.reject", false, "", reason, func(node *ProxyNode) (string, string, error) {
		if node.Status != "pending" {
			return "", "", fmt.Errorf("%w: only a pending node can be rejected", ErrProxyNodeInvalid)
		}
		return "revoked", "revoked", nil
	})
}

func (s *ProxyNodeStore) Drain(ctx context.Context, id, reason, actor string) (*ProxyNode, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("%w: drain reason is required", ErrProxyNodeInvalid)
	}
	return s.mutate(ctx, id, actor, "proxy.node.drain", false, reason, "", func(node *ProxyNode) (string, string, error) {
		if node.Status == "revoked" {
			return "", "", fmt.Errorf("%w: a revoked node cannot be drained", ErrProxyNodeInvalid)
		}
		if node.Status == "pending" {
			return "", "", fmt.Errorf("%w: a pending node cannot be drained", ErrProxyNodeInvalid)
		}
		status := node.Status
		if status == "online" {
			status = "draining"
		}
		return status, "draining", nil
	})
}

func (s *ProxyNodeStore) Revoke(ctx context.Context, id, reason, actor string) (*ProxyNode, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("%w: revoke reason is required", ErrProxyNodeInvalid)
	}
	return s.mutate(ctx, id, actor, "proxy.node.revoke", false, "", reason, func(node *ProxyNode) (string, string, error) {
		return "revoked", "revoked", nil
	})
}

// Delete removes a revoked node and the rows that belong only to it
// (enrollments, certificates, reachability and the control outbox cascade).
// Task history keeps the node alive: a task that still references it blocks the
// delete with ErrProxyNodeInUse so an audit trail never loses its runner.
func (s *ProxyNodeStore) Delete(ctx context.Context, id, actor string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, proxyNodeSelect+` WHERE r.id=$1 FOR UPDATE OF r`, id)
	current, err := scanProxyNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProxyNodeNotFound
	}
	if err != nil {
		return err
	}
	if current.Status != "revoked" {
		return fmt.Errorf("%w: only a revoked node can be deleted", ErrProxyNodeInvalid)
	}
	var references int
	if err := tx.QueryRowContext(ctx, `
SELECT count(*) FROM tasks WHERE runner_id=$1 OR egress_runner_id=$1`, id).Scan(&references); err != nil {
		return err
	}
	if references > 0 {
		return fmt.Errorf("%w (%d task(s))", ErrProxyNodeInUse, references)
	}
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "user", ActorID: actor, CompanyID: current.CompanyID, RunnerID: id,
		Action: "proxy.node.delete", Target: current.Name,
		Before: map[string]any{
			"status": current.Status, "desired_state": current.DesiredState,
			"build_channel": current.BuildChannel, "execution_mode": current.ExecutionMode,
		},
	}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM runners WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// mutate is the common lifecycle path. It takes a row lock, applies the state
// transition, revokes outstanding certificates on terminal states, and writes
// the audit row in the same transaction.
func (s *ProxyNodeStore) mutate(
	ctx context.Context, id, actor, action string,
	approve bool, drainReason, revokeReason string,
	transition func(*ProxyNode) (status, desired string, err error),
) (*ProxyNode, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, proxyNodeSelect+` WHERE r.id=$1 FOR UPDATE OF r`, id)
	current, err := scanProxyNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProxyNodeNotFound
	}
	if err != nil {
		return nil, err
	}
	status, desired, err := transition(current)
	if err != nil {
		return nil, err
	}
	if status == "" {
		return current, nil
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE runners SET
    status=$2,
    desired_state=$3,
    drain_reason=CASE WHEN $4 <> '' THEN $4 ELSE drain_reason END,
    revoked_reason=CASE WHEN $5 <> '' THEN $5 ELSE revoked_reason END,
    approved_at=CASE WHEN $6 THEN COALESCE(approved_at, now()) ELSE approved_at END,
    revoked_at=CASE WHEN $3 = 'revoked' THEN COALESCE(revoked_at, now()) ELSE revoked_at END,
    active_proxy_streams=CASE WHEN $3 = 'revoked' THEN 0 ELSE active_proxy_streams END,
    running_tasks=CASE WHEN $3 = 'revoked' THEN 0 ELSE running_tasks END,
    updated_at=now()
WHERE id=$1`, id, status, desired, drainReason, revokeReason, approve); err != nil {
		return nil, err
	}
	if status == "revoked" {
		if _, err := tx.ExecContext(ctx, `UPDATE runner_certificates SET revoked_at=now() WHERE runner_id=$1 AND revoked_at IS NULL`, id); err != nil {
			return nil, err
		}
	}
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "user", ActorID: actor, CompanyID: current.CompanyID, RunnerID: id,
		Action: action, Target: current.Name,
		Before: map[string]any{"status": current.Status, "desired_state": current.DesiredState},
		After:  map[string]any{"status": status, "desired_state": desired},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *ProxyNodeStore) Summary(ctx context.Context, companyID int64) (*ProxyNodeSummary, error) {
	where := ""
	args := []any{}
	if companyID > 0 {
		where = " WHERE company_id=$1"
		args = append(args, companyID)
	}
	var out ProxyNodeSummary
	err := s.db.QueryRowContext(ctx, `
SELECT
  count(*) FILTER (WHERE status='online')::int,
  count(*)::int,
  count(*) FILTER (WHERE status='pending')::int,
  count(*) FILTER (WHERE status='offline')::int,
  count(*) FILTER (WHERE status='draining')::int,
  count(*) FILTER (WHERE cert_not_after IS NOT NULL
                    AND cert_not_after < now() + interval '30 days'
                    AND status <> 'revoked')::int,
  COALESCE(sum(active_proxy_streams),0)::int
FROM runners`+where, args...).Scan(
		&out.Nodes.Online, &out.Nodes.Total, &out.Nodes.Pending,
		&out.Nodes.Offline, &out.Nodes.Draining, &out.CertExpiring, &out.ActiveProxyStreams,
	)
	if err != nil {
		return nil, err
	}
	coverage, covErr := s.Coverage(ctx, companyID)
	if covErr == nil {
		out.Coverage = coverage.Summary
		// Preserve the pre-reachability contract: an active authorization with
		// no approved scope rows is still visibly unverified, not "fully covered".
		if len(coverage.Items) == 0 && coverage.Authorizations > 0 {
			out.Coverage.Unverified = coverage.Authorizations
		}
	} else {
		authQuery := `
SELECT count(*)::int FROM company_authorizations
WHERE status='active' AND starts_at <= now() AND ends_at > now()`
		if companyID > 0 {
			authQuery += " AND company_id=$1"
		}
		if err := s.db.QueryRowContext(ctx, authQuery, args...).Scan(&out.Coverage.Unverified); err != nil {
			return nil, err
		}
	}
	if out.Nodes.Pending > 0 {
		out.Alerts = append(out.Alerts, fmt.Sprintf("pending_approval:%d", out.Nodes.Pending))
	}
	return &out, nil
}

func (s *ProxyNodeStore) ListAudit(ctx context.Context, runnerID string, limit int) ([]ProxyAuditEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, occurred_at, actor_type, actor_id, company_id, COALESCE(runner_id::text,''),
       task_id, action, target, before, after, request_id, remote_addr
FROM audit_events
WHERE runner_id=$1
ORDER BY occurred_at DESC, id DESC
LIMIT $2`, runnerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProxyAuditEvent{}
	for rows.Next() {
		var item ProxyAuditEvent
		var companyID sql.NullInt64
		var taskID sql.NullInt64
		var before, after []byte
		if err := rows.Scan(&item.ID, &item.OccurredAt, &item.ActorType, &item.ActorID,
			&companyID, &item.RunnerID, &taskID, &item.Action, &item.Target,
			&before, &after, &item.RequestID, &item.RemoteAddr); err != nil {
			return nil, err
		}
		if companyID.Valid {
			item.CompanyID = &companyID.Int64
		}
		if taskID.Valid {
			item.TaskID = &taskID.Int64
		}
		if len(before) > 0 {
			item.Before = json.RawMessage(before)
		}
		if len(after) > 0 {
			item.After = json.RawMessage(after)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *ProxyNodeStore) ListAccessAudit(ctx context.Context, f ProxyAccessAuditFilter) ([]ProxyAccessAuditItem, error) {
	if f.Limit <= 0 {
		f.Limit = 100
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	whereClause, args := proxyAccessAuditWhere(f)
	args = append(args, f.Limit, f.Offset)
	query := `
SELECT a.id, a.occurred_at, COALESCE(a.company_id,0), COALESCE(c.name,''),
       a.task_id, COALESCE(a.runner_id::text,''), COALESCE(r.name,''),
       a.action, a.target,
       CASE WHEN a.action LIKE '%deny%' THEN 'deny' ELSE 'allow' END,
       COALESCE(a.after->>'reason',''),
       NULLIF(a.after->>'scope_revision','')::bigint,
       a.request_id,
       COALESCE(a.after->>'resolved_ip',''),
       COALESCE(a.after->>'requested_by','')
FROM audit_events a
LEFT JOIN companies c ON c.id=a.company_id
LEFT JOIN runners r ON r.id=a.runner_id
` + whereClause + fmt.Sprintf(`
ORDER BY a.occurred_at DESC, a.id DESC
LIMIT $%d OFFSET $%d`, len(args)-1, len(args))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProxyAccessAuditItem{}
	for rows.Next() {
		var item ProxyAccessAuditItem
		var taskID, scopeRevision sql.NullInt64
		if err := rows.Scan(&item.ID, &item.OccurredAt, &item.CompanyID, &item.CompanyName,
			&taskID, &item.RunnerID, &item.NodeName, &item.Action, &item.Target,
			&item.Decision, &item.Reason, &scopeRevision, &item.RequestID,
			&item.ResolvedIP, &item.RequestedBy); err != nil {
			return nil, err
		}
		if taskID.Valid {
			item.TaskID = &taskID.Int64
		}
		if scopeRevision.Valid {
			item.ScopeRevision = &scopeRevision.Int64
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *ProxyNodeStore) CountAccessAudit(ctx context.Context, f ProxyAccessAuditFilter) (int, error) {
	whereClause, args := proxyAccessAuditWhere(f)
	var total int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events a`+whereClause, args...).Scan(&total)
	return total, err
}

func proxyAccessAuditWhere(f ProxyAccessAuditFilter) (string, []any) {
	var where = []string{`a.action LIKE 'proxy.%'`, `a.action NOT LIKE 'proxy.node.%'`}
	var args []any
	add := func(cond string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.CompanyID > 0 {
		add("a.company_id=$%d", f.CompanyID)
	}
	if f.RunnerID != "" {
		add("a.runner_id=$%d", f.RunnerID)
	}
	if f.TaskID > 0 {
		add("a.task_id=$%d", f.TaskID)
	}
	switch f.Kind {
	case "connect":
		where = append(where, `a.action IN ('proxy.connect','proxy.deny')`)
	case "dns":
		where = append(where, `a.action IN ('proxy.dns','proxy.dns_deny')`)
	case "handshake":
		where = append(where, `a.action = 'proxy.handshake'`)
	}
	switch f.Decision {
	case "allow":
		where = append(where, `a.action IN ('proxy.connect','proxy.dns','proxy.handshake')`)
	case "deny":
		where = append(where, `a.action IN ('proxy.deny','proxy.dns_deny')`)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+strings.ToLower(q)+"%")
		where = append(where, fmt.Sprintf(
			"(lower(a.target) LIKE $%d OR lower(a.request_id) LIKE $%d)",
			len(args), len(args)))
	}
	if !f.From.IsZero() {
		add("a.occurred_at >= $%d", f.From)
	}
	if !f.To.IsZero() {
		add("a.occurred_at < $%d", f.To)
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

const proxyNodeSelect = `
SELECT r.id::text, r.name, r.company_id, c.name, r.labels, r.status, r.desired_state,
       COALESCE(r.version,''), r.platform, r.build_channel, r.os_build, r.execution_mode,
       r.backend, r.capabilities, r.capacity, COALESCE(r.cert_fingerprint,''),
       COALESCE(r.cert_serial,''), r.cert_not_after, r.secret_public_key,
       r.last_epoch, r.control_seq, r.drain_reason, r.revoked_reason, r.created_by,
       r.last_error, r.last_error_at, r.last_seen_at, r.enrolled_at, r.approved_at,
       r.revoked_at, r.created_at, r.updated_at,
       r.active_proxy_streams, r.proxy_rejected_total, r.running_tasks,
       COALESCE(q.max_streams_per_task, 16)
FROM runners r
JOIN companies c ON c.id=r.company_id
LEFT JOIN runner_quotas q ON q.runner_id=r.id`

type rowScanner interface {
	Scan(...any) error
}

func scanProxyNode(row rowScanner) (*ProxyNode, error) {
	var node ProxyNode
	var labels, capabilities []byte
	var certFingerprint, certSerial sql.NullString
	var certNotAfter, lastErrorAt, lastSeenAt, enrolledAt, approvedAt, revokedAt sql.NullTime
	err := row.Scan(
		&node.ID, &node.Name, &node.CompanyID, &node.CompanyName, &labels,
		&node.Status, &node.DesiredState, &node.Version, &node.Platform,
		&node.BuildChannel, &node.OSBuild, &node.ExecutionMode, &node.Backend,
		&capabilities, &node.Capacity, &certFingerprint, &certSerial, &certNotAfter,
		&node.SecretPublicKey, &node.LastEpoch, &node.ControlSeq, &node.DrainReason,
		&node.RevokedReason, &node.CreatedBy, &node.LastError, &lastErrorAt,
		&lastSeenAt, &enrolledAt, &approvedAt, &revokedAt, &node.CreatedAt,
		&node.UpdatedAt, &node.ActiveStreams, &node.ProxyRejected, &node.RunningTasks,
		&node.MaxStreamsPerTask,
	)
	if err != nil {
		return nil, err
	}
	node.CertFingerprint = certFingerprint.String
	node.CertSerial = certSerial.String
	node.CertNotAfter = nullTimePtr(certNotAfter)
	node.LastErrorAt = nullTimePtr(lastErrorAt)
	node.LastSeenAt = nullTimePtr(lastSeenAt)
	node.EnrolledAt = nullTimePtr(enrolledAt)
	node.ApprovedAt = nullTimePtr(approvedAt)
	node.RevokedAt = nullTimePtr(revokedAt)
	if len(labels) > 0 {
		if err := json.Unmarshal(labels, &node.Labels); err != nil {
			return nil, err
		}
	}
	if node.Labels == nil {
		node.Labels = map[string]string{}
	}
	if len(capabilities) > 0 {
		if err := json.Unmarshal(capabilities, &node.Capabilities); err != nil {
			return nil, err
		}
	}
	if node.Capabilities == nil {
		node.Capabilities = []string{}
	}
	return &node, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

type auditEntry struct {
	ActorType  string
	ActorID    string
	CompanyID  int64
	RunnerID   string
	TaskID     *int64
	Action     string
	Target     string
	Before     any
	After      any
	RequestID  string
	RemoteAddr string
}

func recordAuditTx(ctx context.Context, tx *sql.Tx, e auditEntry) error {
	var before, after []byte
	var err error
	if e.Before != nil {
		if before, err = json.Marshal(e.Before); err != nil {
			return err
		}
	}
	if e.After != nil {
		if after, err = json.Marshal(e.After); err != nil {
			return err
		}
	}
	var company any
	if e.CompanyID > 0 {
		company = e.CompanyID
	}
	var runner any
	if e.RunnerID != "" {
		runner = e.RunnerID
	}
	var task any
	if e.TaskID != nil {
		task = *e.TaskID
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO audit_events (actor_type, actor_id, company_id, runner_id, task_id,
                          action, target, before, after, request_id, remote_addr)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10,$11)`,
		e.ActorType, e.ActorID, company, runner, task, e.Action, e.Target,
		nullableJSON(before), nullableJSON(after), e.RequestID, e.RemoteAddr)
	return err
}

func nullableJSON(v []byte) any {
	if len(v) == 0 {
		return nil
	}
	return string(v)
}
