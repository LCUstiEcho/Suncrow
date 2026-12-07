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

// ProxyEnrollment is a one-time bootstrap token bound to one pending runner.
// The plaintext token is returned to the operator once and never persisted.
type ProxyEnrollment struct {
	ID            int64             `json:"id"`
	RunnerID      string            `json:"runner_id"`
	RunnerName    string            `json:"runner_name"`
	CompanyID     int64             `json:"company_id"`
	ExecutionMode string            `json:"execution_mode"`
	BuildChannel  string            `json:"build_channel"`
	Status        string            `json:"status"`
	Labels        map[string]string `json:"labels"`
	Capacity      int               `json:"capacity"`
	ExpiresAt     time.Time         `json:"expires_at"`
}

// ProxyEnrollmentComplete is the server's certificate issuance result.
type ProxyEnrollmentComplete struct {
	TokenHash       string
	Version         string
	Platform        string
	OSBuild         string
	Backend         string
	SecretPublicKey string
	CertSerial      string
	CertFingerprint string
	CertNotAfter    time.Time
	Labels          map[string]string
	Capacity        int
	RemoteAddr      string
}

// ProxyAgentHello is the persistent-link identity/status snapshot.
type ProxyAgentHello struct {
	Version       string
	Platform      string
	OSBuild       string
	BuildChannel  string
	ExecutionMode string
	Backend       string
	Capacity      int
	Capabilities  []string
	Epoch         uint64
}

// ProxyAgentHeartbeat is the recurring runtime snapshot.
type ProxyAgentHeartbeat struct {
	Version            string
	Capabilities       []string
	RunningTasks       int
	ActiveProxyStreams int
	ProxyRejectedTotal int64
}

var (
	ErrProxyEnrollmentInvalid = errors.New("proxy enrollment is invalid")
	ErrProxyEnrollmentExpired = errors.New("proxy enrollment token has expired")
	ErrProxyEnrollmentUsed    = errors.New("proxy enrollment token has already been used")
	ErrProxyNodeNotEnrolled   = errors.New("proxy node has not completed enrollment")
	ErrProxyNodeUnauthorized  = errors.New("proxy node identity is not authorized")
)

func validateTokenHash(hash string) error {
	if len(hash) != 64 {
		return fmt.Errorf("%w: token hash must be 64 lowercase hex characters", ErrProxyEnrollmentInvalid)
	}
	for _, r := range hash {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return fmt.Errorf("%w: token hash must be lowercase hex", ErrProxyEnrollmentInvalid)
		}
	}
	return nil
}

// CreateEnrollmentToken invalidates any older unused token for the runner and
// inserts only the SHA-256 hash of the new one.
func (s *ProxyNodeStore) CreateEnrollmentToken(ctx context.Context, runnerID, tokenHash string, expiresAt time.Time, actor string) (*ProxyEnrollment, error) {
	tokenHash = strings.TrimSpace(tokenHash)
	if err := validateTokenHash(tokenHash); err != nil {
		return nil, err
	}
	if expiresAt.Before(time.Now().Add(time.Minute)) {
		return nil, fmt.Errorf("%w: token expiry is too soon", ErrProxyEnrollmentInvalid)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var out ProxyEnrollment
	var status, desired, certSerial string
	err = tx.QueryRowContext(ctx, `
SELECT r.id::text, r.name, r.company_id, r.execution_mode, r.build_channel,
       r.status, r.desired_state, COALESCE(r.cert_serial,''), r.capacity
FROM runners r
WHERE r.id=$1
FOR UPDATE OF r`, runnerID).Scan(
		&out.RunnerID, &out.RunnerName, &out.CompanyID, &out.ExecutionMode,
		&out.BuildChannel, &status, &desired, &certSerial, &out.Capacity,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProxyNodeNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != "pending" {
		return nil, fmt.Errorf("%w: only a pending node can receive an enrollment token", ErrProxyEnrollmentInvalid)
	}
	if desired != "active" {
		return nil, fmt.Errorf("%w: node is not active", ErrProxyEnrollmentInvalid)
	}
	if certSerial != "" {
		return nil, fmt.Errorf("%w: node has already enrolled", ErrProxyEnrollmentUsed)
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE runner_enrollments
SET expires_at=now()
WHERE runner_id=$1 AND used_at IS NULL AND expires_at > now()`, runnerID); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `
INSERT INTO runner_enrollments (runner_id, token_hash, expires_at, created_by)
VALUES ($1, $2, $3, $4)
RETURNING id`, runnerID, tokenHash, expiresAt, actor).Scan(&out.ID); err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: token collision", ErrProxyEnrollmentInvalid)
		}
		return nil, err
	}
	out.Status = status
	out.ExpiresAt = expiresAt
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "user", ActorID: actor, CompanyID: out.CompanyID, RunnerID: runnerID,
		Action: "proxy.node.enrollment_token", Target: out.RunnerName,
		After: map[string]any{"expires_at": expiresAt.UTC(), "execution_mode": out.ExecutionMode},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
}

// PendingEnrollment validates a token without consuming it. The server uses
// the returned runner identity to issue a certificate, then calls
// CompleteEnrollment, which re-validates under a row lock.
func (s *ProxyNodeStore) PendingEnrollment(ctx context.Context, tokenHash string) (*ProxyEnrollment, error) {
	tokenHash = strings.TrimSpace(tokenHash)
	if err := validateTokenHash(tokenHash); err != nil {
		return nil, err
	}
	row := s.db.QueryRowContext(ctx, `
SELECT e.id, e.runner_id::text, r.name, r.company_id, r.execution_mode,
       r.build_channel, r.status, r.desired_state, COALESCE(r.cert_serial,''),
       r.labels, r.capacity, e.expires_at, e.used_at
FROM runner_enrollments e
JOIN runners r ON r.id=e.runner_id
WHERE e.token_hash=$1`, tokenHash)
	return scanPendingEnrollment(row, time.Now())
}

// CompleteEnrollment consumes the token and stores the issued certificate.
func (s *ProxyNodeStore) CompleteEnrollment(ctx context.Context, in ProxyEnrollmentComplete) (*ProxyNode, error) {
	in.TokenHash = strings.TrimSpace(in.TokenHash)
	if err := validateTokenHash(in.TokenHash); err != nil {
		return nil, err
	}
	in.CertSerial = strings.ToLower(strings.TrimSpace(in.CertSerial))
	in.CertFingerprint = strings.ToLower(strings.TrimSpace(in.CertFingerprint))
	if in.CertSerial == "" || in.CertFingerprint == "" || in.CertNotAfter.IsZero() {
		return nil, fmt.Errorf("%w: certificate metadata is incomplete", ErrProxyEnrollmentInvalid)
	}
	if in.CertNotAfter.Before(time.Now().Add(time.Minute)) {
		return nil, fmt.Errorf("%w: issued certificate is already expired", ErrProxyEnrollmentInvalid)
	}
	if err := validateProxyNodeLabels(in.Labels); err != nil {
		return nil, err
	}
	in.Backend = strings.TrimSpace(in.Backend)
	if in.Backend != "" && in.Backend != "docker" && in.Backend != "kubernetes" {
		return nil, fmt.Errorf("%w: backend must be empty, docker, or kubernetes", ErrProxyEnrollmentInvalid)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, `
SELECT e.id, e.runner_id::text, r.name, r.company_id, r.execution_mode,
       r.build_channel, r.status, r.desired_state, COALESCE(r.cert_serial,''),
       r.labels, r.capacity, e.expires_at, e.used_at
FROM runner_enrollments e
JOIN runners r ON r.id=e.runner_id
WHERE e.token_hash=$1
FOR UPDATE OF e, r`, in.TokenHash)
	enrollment, err := scanPendingEnrollment(row, time.Now())
	if err != nil {
		return nil, err
	}
	if enrollment.ExecutionMode == "tunnel" && in.Backend != "" {
		return nil, fmt.Errorf("%w: tunnel nodes cannot report a worker backend", ErrProxyEnrollmentInvalid)
	}
	if len(enrollment.Labels) > 0 && len(in.Labels) > 0 && !equalProxyLabels(enrollment.Labels, in.Labels) {
		return nil, fmt.Errorf("%w: reported labels do not match the node record", ErrProxyEnrollmentInvalid)
	}
	if in.Capacity > 0 && in.Capacity != enrollment.Capacity {
		return nil, fmt.Errorf("%w: capacity does not match the node record", ErrProxyEnrollmentInvalid)
	}
	labelsJSON := []byte(nil)
	if len(in.Labels) > 0 {
		labelsJSON, err = json.Marshal(in.Labels)
		if err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO runner_certificates (serial, runner_id, fingerprint, not_before, not_after)
VALUES ($1, $2, $3, now(), $4)`,
		in.CertSerial, enrollment.RunnerID, in.CertFingerprint, in.CertNotAfter); err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: certificate serial or fingerprint already exists", ErrProxyEnrollmentInvalid)
		}
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE runners SET
    enrolled_at=now(),
    version=$2,
    platform=$3,
    os_build=$4,
    backend=$5,
    secret_public_key=$6,
    cert_serial=$7,
    cert_fingerprint=$8,
    cert_not_after=$9,
    labels=CASE WHEN $10::jsonb IS NULL THEN labels ELSE $10::jsonb END,
    last_error='',
    last_error_at=NULL,
    updated_at=now()
WHERE id=$1`,
		enrollment.RunnerID, in.Version, in.Platform, in.OSBuild, in.Backend,
		in.SecretPublicKey, in.CertSerial, in.CertFingerprint, in.CertNotAfter,
		nullableJSON(labelsJSON)); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE runner_enrollments SET used_at=now(), used_from=$2 WHERE id=$1`,
		enrollment.ID, truncateString(in.RemoteAddr, 256)); err != nil {
		return nil, err
	}
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "agent", ActorID: enrollment.RunnerID, CompanyID: enrollment.CompanyID, RunnerID: enrollment.RunnerID,
		Action: "proxy.node.enroll", Target: enrollment.RunnerName,
		After: map[string]any{
			"platform": in.Platform, "version": in.Version, "cert_serial": in.CertSerial,
			"cert_not_after": in.CertNotAfter.UTC(),
		},
		RemoteAddr: in.RemoteAddr,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, enrollment.RunnerID)
}

func scanPendingEnrollment(row rowScanner, now time.Time) (*ProxyEnrollment, error) {
	var out ProxyEnrollment
	var status, desired, certSerial string
	var labels []byte
	var expiresAt time.Time
	var usedAt sql.NullTime
	if err := row.Scan(
		&out.ID, &out.RunnerID, &out.RunnerName, &out.CompanyID, &out.ExecutionMode,
		&out.BuildChannel, &status, &desired, &certSerial, &labels, &out.Capacity,
		&expiresAt, &usedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrProxyEnrollmentInvalid
		}
		return nil, err
	}
	out.Status = status
	out.ExpiresAt = expiresAt
	switch {
	case usedAt.Valid:
		return nil, ErrProxyEnrollmentUsed
	case !expiresAt.After(now):
		return nil, ErrProxyEnrollmentExpired
	case status != "pending":
		return nil, fmt.Errorf("%w: node is no longer pending", ErrProxyEnrollmentInvalid)
	case desired != "active":
		return nil, fmt.Errorf("%w: node is not active", ErrProxyEnrollmentInvalid)
	case certSerial != "":
		return nil, ErrProxyEnrollmentUsed
	}
	if len(labels) > 0 {
		if err := json.Unmarshal(labels, &out.Labels); err != nil {
			return nil, fmt.Errorf("decode node labels: %w", err)
		}
	}
	if out.Labels == nil {
		out.Labels = map[string]string{}
	}
	return &out, nil
}

func equalProxyLabels(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

// AuthorizeAgent validates the current certificate serial against the runner
// registry. The TLS layer has already checked the chain; this is the identity
// and revocation check.
func (s *ProxyNodeStore) AuthorizeAgent(ctx context.Context, runnerID, certSerial string) (*ProxyNode, error) {
	runnerID = strings.TrimSpace(runnerID)
	certSerial = strings.ToLower(strings.TrimSpace(certSerial))
	if runnerID == "" || certSerial == "" {
		return nil, ErrProxyNodeUnauthorized
	}
	row := s.db.QueryRowContext(ctx, proxyNodeSelect+`
JOIN runner_certificates rc ON rc.runner_id=r.id
WHERE r.id=$1
  AND r.cert_serial=$2
  AND rc.serial=$2
  AND rc.revoked_at IS NULL
  AND rc.not_after > now()
  AND r.status <> 'revoked'
  AND r.desired_state <> 'revoked'`, runnerID, certSerial)
	node, err := scanProxyNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProxyNodeUnauthorized
	}
	return node, err
}

// RecordAgentLink applies the Hello snapshot and moves an approved/offline node
// online. It is the only path that increments last_epoch.
func (s *ProxyNodeStore) RecordAgentLink(ctx context.Context, runnerID, certSerial string, hello ProxyAgentHello, remoteAddr string) (*ProxyNode, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, proxyNodeSelect+`
JOIN runner_certificates rc ON rc.runner_id=r.id
WHERE r.id=$1
  AND r.cert_serial=$2
  AND rc.serial=$2
  AND rc.revoked_at IS NULL
  AND rc.not_after > now()
FOR UPDATE OF r`, runnerID, strings.ToLower(strings.TrimSpace(certSerial)))
	current, err := scanProxyNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProxyNodeUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if current.DesiredState == "revoked" {
		return nil, ErrProxyNodeUnauthorized
	}
	if current.Status == "pending" {
		return nil, ErrProxyNodeNotEnrolled
	}
	if current.BuildChannel != hello.BuildChannel {
		return nil, fmt.Errorf("%w: build channel does not match enrollment", ErrProxyNodeInvalid)
	}
	if current.ExecutionMode != hello.ExecutionMode {
		return nil, fmt.Errorf("%w: execution mode does not match enrollment", ErrProxyNodeInvalid)
	}
	if hello.Capacity > 0 && hello.Capacity != current.Capacity {
		return nil, fmt.Errorf("%w: capacity does not match the node record", ErrProxyNodeInvalid)
	}
	if hello.Epoch < uint64(current.LastEpoch) {
		return nil, fmt.Errorf("%w: epoch %d is older than %d", ErrProxyNodeInvalid, hello.Epoch, current.LastEpoch)
	}
	if current.ExecutionMode == "tunnel" {
		for _, capability := range hello.Capabilities {
			switch capability {
			case "exec", "taskfs", "egress", "fetch", "browser", "mcp", "pcap":
				return nil, fmt.Errorf("%w: tunnel reported execution capability %q", ErrProxyNodeInvalid, capability)
			}
		}
	}
	status := "online"
	if current.DesiredState == "draining" {
		status = "draining"
	}
	capabilities, err := json.Marshal(hello.Capabilities)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE runners SET
    status=$3,
    version=$4,
    platform=$5,
    os_build=$6,
    backend=$7,
    capabilities=$8::jsonb,
    last_epoch=$9,
    running_tasks=0,
    active_proxy_streams=0,
    last_seen_at=now(),
    last_error='',
    last_error_at=NULL,
    updated_at=now()
WHERE id=$1 AND cert_serial=$2`,
		runnerID, strings.ToLower(strings.TrimSpace(certSerial)), status, hello.Version,
		hello.Platform, hello.OSBuild, hello.Backend, string(capabilities), hello.Epoch); err != nil {
		return nil, err
	}
	if current.Status != status {
		action := "proxy.node.online"
		if status == "draining" {
			action = "proxy.node.draining"
		}
		if err := recordAuditTx(ctx, tx, auditEntry{
			ActorType: "agent", ActorID: runnerID, CompanyID: current.CompanyID, RunnerID: runnerID,
			Action: action, Target: current.Name,
			Before:     map[string]any{"status": current.Status},
			After:      map[string]any{"status": status, "epoch": hello.Epoch, "version": hello.Version},
			RemoteAddr: remoteAddr,
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, runnerID)
}

// TouchAgent renews last_seen_at for an authenticated control session.
func (s *ProxyNodeStore) TouchAgent(ctx context.Context, runnerID, certSerial string, hb ProxyAgentHeartbeat) error {
	var capabilities any
	if len(hb.Capabilities) > 0 {
		raw, err := json.Marshal(hb.Capabilities)
		if err != nil {
			return err
		}
		capabilities = string(raw)
	}
	if hb.RunningTasks < 0 {
		hb.RunningTasks = 0
	}
	if hb.ActiveProxyStreams < 0 {
		hb.ActiveProxyStreams = 0
	}
	if hb.ProxyRejectedTotal < 0 {
		hb.ProxyRejectedTotal = 0
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE runners SET
    status=CASE WHEN desired_state='draining' THEN 'draining' ELSE 'online' END,
    version=CASE WHEN $3='' THEN version ELSE $3 END,
    capabilities=CASE WHEN $4::jsonb IS NULL THEN capabilities ELSE $4::jsonb END,
    running_tasks=$5,
    active_proxy_streams=$6,
    proxy_rejected_total=$7,
    last_seen_at=now(),
    last_error='',
    last_error_at=NULL,
    updated_at=now()
WHERE id=$1
  AND cert_serial=$2
  AND status IN ('approved','online','draining','offline')
  AND desired_state IN ('active','draining')`,
		runnerID, strings.ToLower(strings.TrimSpace(certSerial)), hb.Version, capabilities,
		hb.RunningTasks, hb.ActiveProxyStreams, hb.ProxyRejectedTotal)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrProxyNodeUnauthorized
	}
	return nil
}

// MarkStaleProxyNodesOffline turns stale online/draining rows offline and emits
// one lifecycle audit event per transition. SKIP LOCKED keeps multiple panel
// processes from fighting over the same rows.
func (s *ProxyNodeStore) MarkStaleProxyNodesOffline(ctx context.Context, staleAfter time.Duration) (int, error) {
	if staleAfter <= 0 {
		staleAfter = 15 * time.Second
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
SELECT id::text, company_id, name, status
FROM runners
WHERE status IN ('online','draining')
  AND (last_seen_at IS NULL OR last_seen_at < now() - $1 * interval '1 second')
FOR UPDATE SKIP LOCKED`, staleAfter.Seconds())
	if err != nil {
		return 0, err
	}
	type staleNode struct {
		id        string
		companyID int64
		name      string
		status    string
	}
	var stale []staleNode
	for rows.Next() {
		var item staleNode
		if err := rows.Scan(&item.id, &item.companyID, &item.name, &item.status); err != nil {
			rows.Close()
			return 0, err
		}
		stale = append(stale, item)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, item := range stale {
		if _, err := tx.ExecContext(ctx, `
UPDATE runners SET status='offline', active_proxy_streams=0, running_tasks=0, updated_at=now()
WHERE id=$1`, item.id); err != nil {
			return 0, err
		}
		if err := recordAuditTx(ctx, tx, auditEntry{
			ActorType: "system", ActorID: "proxy-reaper", CompanyID: item.companyID, RunnerID: item.id,
			Action: "proxy.node.offline_timeout", Target: item.name,
			Before: map[string]any{"status": item.status},
			After:  map[string]any{"status": "offline", "reason": "heartbeat timeout"},
		}); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(stale), nil
}

func truncateString(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) <= max {
		return value
	}
	return value[:max]
}
