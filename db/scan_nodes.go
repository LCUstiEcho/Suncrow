package db

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/scan"
)

var (
	// ErrScanNodeNotFound is returned when a node id or token is unknown.
	ErrScanNodeNotFound = errors.New("scan node not found")
	// ErrScanNodeRevoked is returned for a revoked or deleted node.
	ErrScanNodeRevoked = errors.New("scan node token is revoked")
	// ErrScanNodeSuperseded is returned when a new instance replaced this one.
	ErrScanNodeSuperseded = errors.New("scan node instance superseded")
	// ErrScanNodeNotClaimable is returned when desired_state/status deny claims.
	ErrScanNodeNotClaimable = errors.New("scan node is not accepting work")
	// ErrScanNodeEgressRequired is returned when the control plane requires an
	// egress proxy and the node only declares direct egress.
	ErrScanNodeEgressRequired = errors.New("scan node requires a non-direct egress label")
	// ErrScanRegistrationToken is returned for an expired/used/revoked token.
	ErrScanRegistrationToken = errors.New("scan registration token is invalid")
	// ErrScanRegistrationTokenActive is returned when deleting a token that
	// can still enroll a node.
	ErrScanRegistrationTokenActive = errors.New("scan registration token is still active")
	// ErrScanNodeLocalProtected is returned when an operator tries to rename or
	// remove the built-in local node.
	ErrScanNodeLocalProtected = errors.New("local_node_protected")
	// ErrScanNodeNameInvalid is returned when a display name is empty, too long
	// or contains control characters.
	ErrScanNodeNameInvalid = errors.New("node name must be 1-120 printable characters")
	// ErrScanNodeNameConflict is returned when another node already uses the name.
	ErrScanNodeNameConflict = errors.New("scan node name already exists")
)

const localScanNodeName = "local"

// EnsureLocalScanNode upserts the built-in local node and keeps its token file
// in sync. The plaintext token is returned so the caller can start the local
// node process; only its hash is stored in PostgreSQL.
func (s *ScanStore) EnsureLocalScanNode(dataDir string, maxConcurrency int, capabilities json.RawMessage) (string, error) {
	if maxConcurrency <= 0 {
		maxConcurrency = 2
	}
	if len(capabilities) == 0 {
		engines := make([]string, 0, len(scan.Engines))
		for _, e := range scan.Engines {
			engines = append(engines, e.Engine)
		}
		capabilities, _ = json.Marshal(map[string]any{
			"arch":            "local",
			"runtime":         "docker",
			"engines":         engines,
			"max_concurrency": maxConcurrency,
			"hardware":        scan.CollectHardware(dataDir),
		})
	}
	tokenPath := filepath.Join(dataDir, "scan-node-token")
	var (
		id   int64
		hash string
	)
	err := s.db.QueryRow(`SELECT id, token_hash FROM scan_nodes WHERE kind='local' LIMIT 1`).Scan(&id, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	notFound := errors.Is(err, sql.ErrNoRows)
	explicitToken := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NODE_TOKEN"))
	if explicitToken != "" && hash == tokenHash(explicitToken) {
		if err := writeSecretFile(tokenPath, explicitToken); err != nil {
			return "", err
		}
		if err := s.refreshLocalNodeCapabilities(id, capabilities, maxConcurrency); err != nil {
			return "", err
		}
		return explicitToken, nil
	}
	if err == nil {
		if b, readErr := os.ReadFile(tokenPath); readErr == nil && tokenHash(strings.TrimSpace(string(b))) == hash {
			if err := protectScanNodeToken(tokenPath); err != nil {
				return "", err
			}
			if err := s.refreshLocalNodeCapabilities(id, capabilities, maxConcurrency); err != nil {
				return "", err
			}
			return strings.TrimSpace(string(b)), nil
		}
	}
	token, err := newOpaqueToken("snt_")
	if err != nil {
		return "", err
	}
	if notFound {
		_, err = s.db.Exec(`
INSERT INTO scan_nodes(name, kind, managed_by, deletable, desired_state, status,
                       token_hash, capabilities, max_concurrency, labels, version)
VALUES ($1,'local','builtin',false,'active','unknown',$2,$3::jsonb,$4,'{"builtin":true}'::jsonb,'')`,
			localScanNodeName, tokenHash(token), capabilities, maxConcurrency)
	} else {
		_, err = s.db.Exec(`
UPDATE scan_nodes
SET token_hash=$1, capabilities=$2::jsonb, max_concurrency=$3, desired_state='active'
WHERE id=$4`, tokenHash(token), capabilities, maxConcurrency, id)
	}
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	if err := writeSecretFile(tokenPath, token); err != nil {
		return "", err
	}
	return token, nil
}

// refreshLocalNodeCapabilities keeps the built-in node's hardware telemetry
// current without rotating its token. Startup runs this on every boot, so an
// upgraded server reports CPU, memory, disk and NIC data for the local node.
func (s *ScanStore) refreshLocalNodeCapabilities(id int64, capabilities json.RawMessage, maxConcurrency int) error {
	_, err := s.db.Exec(`
UPDATE scan_nodes SET capabilities=$1::jsonb, max_concurrency=$2 WHERE id=$3`,
		capabilities, maxConcurrency, id)
	return err
}

func writeSecretFile(path, token string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".scan-node-token-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(token + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	return protectScanNodeToken(path)
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newOpaqueToken(prefix string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

// ListScanNodes returns non-deleted nodes first.
func (s *ScanStore) ListScanNodes(includeDeleted bool) ([]scan.Node, error) {
	where := `WHERE deleted_at IS NULL`
	if includeDeleted {
		where = ``
	}
	rows, err := s.db.Query(`
SELECT id, name, kind, managed_by, deletable, desired_state, status, instance_id,
       priority, token_hash, token_revoked_at, capabilities, max_concurrency, labels,
       version, registered_at, last_heartbeat, last_error, last_error_at,
       disabled_at, drained_at, deleted_at, created_at, control_plane_url
FROM scan_nodes ` + where + ` ORDER BY kind, priority, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.Node{}
	for rows.Next() {
		n, err := scanNodeRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// GetScanNode returns one node.
func (s *ScanStore) GetScanNode(id int64) (*scan.Node, error) {
	n, err := scanNodeRow(s.db.QueryRow(`
SELECT id, name, kind, managed_by, deletable, desired_state, status, instance_id,
       priority, token_hash, token_revoked_at, capabilities, max_concurrency, labels,
       version, registered_at, last_heartbeat, last_error, last_error_at,
       disabled_at, drained_at, deleted_at, created_at, control_plane_url
FROM scan_nodes WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanNodeNotFound
	}
	return n, err
}

// RotateScanNodeToken issues a new bearer token for a remote node and returns
// the plaintext once. The previous token stops authenticating immediately.
// Local nodes are managed by the control plane and cannot rotate here.
func (s *ScanStore) RotateScanNodeToken(id int64, reason string) (string, error) {
	token, err := newOpaqueToken("snt_")
	if err != nil {
		return "", err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback() //nolint:errcheck
	var kind string
	var deletedAt sql.NullTime
	if err := tx.QueryRow(`SELECT kind, deleted_at FROM scan_nodes WHERE id=$1 FOR UPDATE`, id).
		Scan(&kind, &deletedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrScanNodeNotFound
		}
		return "", err
	}
	if deletedAt.Valid {
		return "", ErrScanNodeNotFound
	}
	if kind == scan.NodeKindLocal {
		return "", errors.New("local_node_protected")
	}
	if _, err := tx.Exec(`
UPDATE scan_nodes SET token_hash=$1, token_revoked_at=NULL, last_error='', last_error_at=NULL
WHERE id=$2`, tokenHash(token), id); err != nil {
		return "", err
	}
	if err := insertNodeEvent(tx, id, "token_rotated", reason); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

func scanNodeRow(sc interface{ Scan(...any) error }) (*scan.Node, error) {
	var (
		n          scan.Node
		revoked    sql.NullTime
		lastHB     sql.NullTime
		lastErrAt  sql.NullTime
		disabledAt sql.NullTime
		drainedAt  sql.NullTime
		deletedAt  sql.NullTime
		caps       []byte
		labels     []byte
	)
	if err := sc.Scan(&n.ID, &n.Name, &n.Kind, &n.ManagedBy, &n.Deletable,
		&n.DesiredState, &n.Status, &n.InstanceID, &n.Priority, &n.TokenHash,
		&revoked, &caps, &n.MaxConcurrency, &labels, &n.Version, &n.RegisteredAt,
		&lastHB, &n.LastError, &lastErrAt, &disabledAt, &drainedAt, &deletedAt, &n.CreatedAt,
		&n.ControlPlaneURL); err != nil {
		return nil, err
	}
	n.TokenRevokedAt = nullTimePtr(revoked)
	n.LastHeartbeat = nullTimePtr(lastHB)
	n.LastErrorAt = nullTimePtr(lastErrAt)
	n.DisabledAt = nullTimePtr(disabledAt)
	n.DrainedAt = nullTimePtr(drainedAt)
	n.DeletedAt = nullTimePtr(deletedAt)
	n.Capabilities = rawJSONOrObject(caps)
	n.Labels = rawJSONOrObject(labels)
	return &n, nil
}

// ListScanNodeEvents returns the append-only node timeline.
func (s *ScanStore) ListScanNodeEvents(nodeID int64, limit int) ([]scan.NodeEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`
SELECT id, node_id, event, reason, payload, created_at
FROM scan_node_events WHERE node_id=$1 ORDER BY id DESC LIMIT $2`, nodeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.NodeEvent{}
	for rows.Next() {
		var (
			e   scan.NodeEvent
			raw []byte
		)
		if err := rows.Scan(&e.ID, &e.NodeID, &e.Event, &e.Reason, &raw, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Payload = rawJSONOrObject(raw)
		out = append(out, e)
	}
	return out, rows.Err()
}

// CreateRegistrationToken returns the plaintext once and stores only its hash.
func (s *ScanStore) CreateRegistrationToken(nameHint string, labels json.RawMessage, ttl time.Duration, maxUses int, createdBy int64) (string, *scan.RegistrationToken, error) {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	if maxUses <= 0 {
		maxUses = 1
	}
	token, err := newOpaqueToken("srt_")
	if err != nil {
		return "", nil, err
	}
	if len(labels) == 0 {
		labels = []byte(`{}`)
	}
	var rt scan.RegistrationToken
	var revoked sql.NullTime
	var rawLabels []byte
	err = s.db.QueryRow(`
INSERT INTO scan_node_registration_tokens(token_hash, name_hint, labels, max_uses, expires_at, created_by)
VALUES ($1,$2,$3::jsonb,$4,now()+$5::interval,NULLIF($6,0))
RETURNING id, token_hash, name_hint, labels, max_uses, used_count, expires_at,
          revoked_at, created_by, created_at`,
		tokenHash(token), strings.TrimSpace(nameHint), labels, maxUses, ttl.String(), createdBy).
		Scan(&rt.ID, &rt.TokenHash, &rt.NameHint, &rawLabels, &rt.MaxUses, &rt.UsedCount,
			&rt.ExpiresAt, &revoked, &rt.CreatedBy, &rt.CreatedAt)
	if err != nil {
		return "", nil, err
	}
	rt.RevokedAt = nullTimePtr(revoked)
	rt.Labels = rawJSONOrObject(rawLabels)
	return token, &rt, nil
}

// ListRegistrationTokens returns enrollment tokens newest first.
func (s *ScanStore) ListRegistrationTokens(limit int) ([]scan.RegistrationToken, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(`
SELECT id, token_hash, name_hint, labels, max_uses, used_count, expires_at,
       revoked_at, created_by, created_at
FROM scan_node_registration_tokens ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.RegistrationToken{}
	for rows.Next() {
		var (
			rt      scan.RegistrationToken
			revoked sql.NullTime
			raw     []byte
		)
		if err := rows.Scan(&rt.ID, &rt.TokenHash, &rt.NameHint, &raw, &rt.MaxUses, &rt.UsedCount,
			&rt.ExpiresAt, &revoked, &rt.CreatedBy, &rt.CreatedAt); err != nil {
			return nil, err
		}
		rt.RevokedAt = nullTimePtr(revoked)
		rt.Labels = rawJSONOrObject(raw)
		out = append(out, rt)
	}
	return out, rows.Err()
}

// GetRegistrationToken returns one enrollment token without its hash.
func (s *ScanStore) GetRegistrationToken(id int64) (*scan.RegistrationToken, error) {
	var (
		rt      scan.RegistrationToken
		revoked sql.NullTime
		raw     []byte
	)
	err := s.db.QueryRow(`
SELECT id, token_hash, name_hint, labels, max_uses, used_count, expires_at,
       revoked_at, created_by, created_at
FROM scan_node_registration_tokens WHERE id=$1`, id).
		Scan(&rt.ID, &rt.TokenHash, &rt.NameHint, &raw, &rt.MaxUses, &rt.UsedCount,
			&rt.ExpiresAt, &revoked, &rt.CreatedBy, &rt.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanRegistrationToken
	}
	if err != nil {
		return nil, err
	}
	rt.RevokedAt = nullTimePtr(revoked)
	rt.Labels = rawJSONOrObject(raw)
	return &rt, nil
}

// RevokeRegistrationToken revokes an unused enrollment token.
func (s *ScanStore) RevokeRegistrationToken(id int64) error {
	res, err := s.db.Exec(`
UPDATE scan_node_registration_tokens SET revoked_at=now()
WHERE id=$1 AND revoked_at IS NULL`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrScanRegistrationToken
	}
	return nil
}

// DeleteRegistrationToken removes an expired, revoked or fully used enrollment
// token record. Active tokens must be revoked first.
func (s *ScanStore) DeleteRegistrationToken(id int64) error {
	res, err := s.db.Exec(`
DELETE FROM scan_node_registration_tokens
WHERE id=$1 AND (revoked_at IS NOT NULL OR used_count >= max_uses OR expires_at <= now())`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	var state string
	err = s.db.QueryRow(`
SELECT CASE
    WHEN revoked_at IS NOT NULL THEN 'revoked'
    WHEN used_count >= max_uses THEN 'used'
    WHEN expires_at <= now() THEN 'expired'
    ELSE 'active'
END
FROM scan_node_registration_tokens WHERE id=$1`, id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrScanRegistrationToken
	}
	if err != nil {
		return err
	}
	if state == "active" {
		return ErrScanRegistrationTokenActive
	}
	return ErrScanRegistrationToken
}

// PurgeInactiveRegistrationTokens deletes every token record that can no longer
// enroll a node and returns the number of removed rows.
func (s *ScanStore) PurgeInactiveRegistrationTokens() (int64, error) {
	res, err := s.db.Exec(`
DELETE FROM scan_node_registration_tokens
WHERE revoked_at IS NOT NULL OR used_count >= max_uses OR expires_at <= now()`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ValidateRegistrationToken reports whether token can still enroll a node.
func (s *ScanStore) ValidateRegistrationToken(token string) error {
	var ok bool
	if err := s.db.QueryRow(`
SELECT EXISTS(
    SELECT 1 FROM scan_node_registration_tokens
    WHERE token_hash=$1 AND revoked_at IS NULL
      AND expires_at > now() AND used_count < max_uses
)`, tokenHash(token)).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrScanRegistrationToken
	}
	return nil
}

// RegisterScanNode consumes one registration token and issues a node token.
func (s *ScanStore) RegisterScanNode(registrationToken string, req scan.NodeRegisterRequest) (*scan.Node, string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback() //nolint:errcheck
	var (
		tokenID  int64
		nameHint string
		labels   []byte
		maxUses  int
		used     int
	)
	err = tx.QueryRow(`
SELECT id, name_hint, labels, max_uses, used_count
FROM scan_node_registration_tokens
WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at > now()
FOR UPDATE`, tokenHash(registrationToken)).Scan(&tokenID, &nameHint, &labels, &maxUses, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrScanRegistrationToken
	}
	if err != nil {
		return nil, "", err
	}
	if used >= maxUses {
		return nil, "", ErrScanRegistrationToken
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(nameHint)
	}
	if name == "" {
		name = "remote-" + strings.TrimPrefix(tokenHash(registrationToken), "")[:8]
	}
	if len(name) > 120 {
		return nil, "", errors.New("node name is too long")
	}
	instance := strings.TrimSpace(req.InstanceID)
	if instance == "" {
		return nil, "", errors.New("instance_id is required")
	}
	caps := rawJSONOrObject(req.Capabilities)
	parsedCaps := scan.ParseNodeCapabilities(caps)
	maxConcurrency := parsedCaps.MaxConcurrency
	if parsedCaps.ConcurrencyMode == scan.ConcurrencyModeAuto {
		maxConcurrency = scan.AutoCapacity(parsedCaps.Hardware, parsedCaps.CapacityEnvelope, scan.NodeKindRemote)
	}
	if maxConcurrency <= 0 {
		maxConcurrency = 1
	}
	nodeToken, err := newOpaqueToken("sn_")
	if err != nil {
		return nil, "", err
	}
	var id int64
	err = tx.QueryRow(`
INSERT INTO scan_nodes(name, kind, managed_by, deletable, desired_state, status,
                       instance_id, token_hash, capabilities, max_concurrency, labels, version, last_heartbeat)
VALUES ($1,'remote','token',true,'active','unknown',$2,$3,$4::jsonb,$7,$5::jsonb,$6,NULL)
RETURNING id`, name, instance, tokenHash(nodeToken), caps, rawJSONOrObject(labels), strings.TrimSpace(req.Version), maxConcurrency).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "scan_nodes_name_key") {
			return nil, "", errors.New("scan node name already exists")
		}
		return nil, "", err
	}
	if _, err := tx.Exec(`UPDATE scan_node_registration_tokens SET used_count=used_count+1 WHERE id=$1`, tokenID); err != nil {
		return nil, "", err
	}
	if err := insertNodeEvent(tx, id, "registered", "remote node enrolled"); err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	node, err := s.GetScanNode(id)
	return node, nodeToken, err
}

// AuthenticateScanNode resolves a node token without exposing its hash.
func (s *ScanStore) AuthenticateScanNode(token string) (*scan.Node, error) {
	n, err := scanNodeRow(s.db.QueryRow(`
SELECT id, name, kind, managed_by, deletable, desired_state, status, instance_id,
       priority, token_hash, token_revoked_at, capabilities, max_concurrency, labels,
       version, registered_at, last_heartbeat, last_error, last_error_at,
       disabled_at, drained_at, deleted_at, created_at, control_plane_url
FROM scan_nodes WHERE token_hash=$1`, tokenHash(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanNodeNotFound
	}
	if err != nil {
		return nil, err
	}
	if n.TokenRevokedAt != nil || n.DeletedAt != nil {
		return nil, ErrScanNodeRevoked
	}
	return n, nil
}

// HeartbeatScanNode refreshes liveness and fences an older instance.
func (s *ScanStore) HeartbeatScanNode(nodeID int64, req scan.NodeHeartbeatRequest) (*scan.Node, error) {
	controlPlaneURL := truncateScanNodeField(req.ControlPlaneURL, 512)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var (
		currentInstance string
		nodeKind        string
		revoked         sql.NullTime
		deleted         sql.NullTime
	)
	if err := tx.QueryRow(`
SELECT instance_id, kind, token_revoked_at, deleted_at FROM scan_nodes WHERE id=$1 FOR UPDATE`, nodeID).
		Scan(&currentInstance, &nodeKind, &revoked, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrScanNodeNotFound
		}
		return nil, err
	}
	if revoked.Valid || deleted.Valid {
		return nil, ErrScanNodeRevoked
	}
	reportedConcurrency := 0
	parsedCaps := scan.ParseNodeCapabilities(rawJSONOrObject(req.Capabilities))
	switch {
	case parsedCaps.ConcurrencyMode == scan.ConcurrencyModeAuto:
		reportedConcurrency = scan.AutoCapacity(parsedCaps.Hardware, parsedCaps.CapacityEnvelope, nodeKind)
	case nodeKind == scan.NodeKindRemote || parsedCaps.ConcurrencyMode == scan.ConcurrencyModeFixed:
		// Legacy remote nodes (no mode) and explicit operator values report
		// the ceiling directly. Legacy local nodes keep their seeded value.
		reportedConcurrency = parsedCaps.MaxConcurrency
	}
	if currentInstance != "" && req.InstanceID != "" && currentInstance != req.InstanceID {
		status := req.Status
		if !scan.ValidNodeStatus(status) || status == scan.NodeStatusOffline {
			status = scan.NodeStatusOnline
		}
		if _, err := tx.Exec(`
UPDATE scan_nodes SET instance_id=$1, status=$2, last_heartbeat=now(), version=$3,
       capabilities=COALESCE(NULLIF($4::jsonb,'{}'::jsonb),capabilities),
       max_concurrency=CASE WHEN $8 > 0 THEN $8 ELSE max_concurrency END,
       last_error=$5, last_error_at=CASE WHEN $5='' THEN last_error_at ELSE now() END,
       control_plane_url=CASE WHEN $7='' THEN control_plane_url ELSE $7 END
WHERE id=$6`, req.InstanceID, status, strings.TrimSpace(req.Version), rawJSONOrObject(req.Capabilities),
			strings.TrimSpace(req.LastError), nodeID, controlPlaneURL, reportedConcurrency); err != nil {
			return nil, err
		}
		if err := requeueSupersededInstanceWork(tx, nodeID, strings.TrimSpace(req.InstanceID)); err != nil {
			return nil, err
		}
		if err := insertNodeEvent(tx, nodeID, "instance_superseded", "a new process instance replaced the old one"); err != nil {
			return nil, err
		}
	} else {
		status := req.Status
		if !scan.ValidNodeStatus(status) || status == scan.NodeStatusOffline {
			status = scan.NodeStatusOnline
		}
		if _, err := tx.Exec(`
UPDATE scan_nodes SET status=$1, last_heartbeat=now(), version=$2,
       capabilities=COALESCE(NULLIF($3::jsonb,'{}'::jsonb),capabilities),
       max_concurrency=CASE WHEN $8 > 0 THEN $8 ELSE max_concurrency END,
       last_error=$4, last_error_at=CASE WHEN $4='' THEN last_error_at ELSE now() END,
       instance_id=CASE WHEN $5='' THEN instance_id ELSE $5 END,
       control_plane_url=CASE WHEN $6='' THEN control_plane_url ELSE $6 END
WHERE id=$7`, status, strings.TrimSpace(req.Version), rawJSONOrObject(req.Capabilities),
			strings.TrimSpace(req.LastError), strings.TrimSpace(req.InstanceID), controlPlaneURL, nodeID, reportedConcurrency); err != nil {
			return nil, err
		}
	}
	if err := finishNodeUpgradeTx(tx, nodeID, req.Version); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetScanNode(nodeID)
}

// requeueSupersededInstanceWork returns work held by a previous process
// instance to the pending pool as soon as its replacement reports in. Every
// deploy recreates the built-in scan node and kills the engine containers it
// was running; without this the orphaned items stay leased to the dead
// instance until the 90 second lease TTL expires (plus the retry backoff), and
// while they are still counted as active they consume the new instance's
// capacity and stop it from claiming fresh work. The old instance stays fenced
// by its instance id and lease epoch, so a late result is still rejected.
func requeueSupersededInstanceWork(tx *sql.Tx, nodeID int64, instanceID string) error {
	rows, err := tx.Query(`
SELECT w.id, w.job_id, w.attempt, w.max_attempts, j.status
FROM scan_work_items w
JOIN scan_jobs j ON j.id=w.job_id
WHERE w.lease_node_id=$1
  AND w.state IN ('leased','running')
  AND w.lease_instance_id <> ''
  AND w.lease_instance_id <> $2
ORDER BY w.id
FOR UPDATE OF w`, nodeID, instanceID)
	if err != nil {
		return err
	}
	type orphaned struct {
		id, jobID            int64
		attempt, maxAttempts int
		jobStatus            string
	}
	var items []orphaned
	for rows.Next() {
		var item orphaned
		if err := rows.Scan(&item.id, &item.jobID, &item.attempt, &item.maxAttempts, &item.jobStatus); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range items {
		if _, err := tx.Exec(`
UPDATE scan_runs SET status='lost', lost_at=now(), finished_at=now(), error='node instance replaced'
WHERE work_item_id=$1 AND status='running'`, item.id); err != nil {
			return err
		}
		var err error
		switch {
		case item.jobStatus == scan.JobStatusCancelled || item.jobStatus == scan.JobStatusCancelling:
			_, err = tx.Exec(`
UPDATE scan_work_items
SET state='cancelled', lease_epoch=lease_epoch+1, lease_node_id=NULL,
    lease_instance_id='', lease_expires_at=NULL, updated_at=now()
WHERE id=$1`, item.id)
		case item.attempt < item.maxAttempts:
			_, err = tx.Exec(`
UPDATE scan_work_items
SET state='pending', lease_epoch=lease_epoch+1, lease_node_id=NULL,
    lease_instance_id='', lease_expires_at=NULL, not_before=now()+interval '2 seconds',
    updated_at=now(), error='node instance replaced; retrying'
WHERE id=$1`, item.id)
		default:
			_, err = tx.Exec(`
UPDATE scan_work_items
SET state='failed', lease_epoch=lease_epoch+1, lease_node_id=NULL,
    lease_instance_id='', lease_expires_at=NULL, updated_at=now(),
    error='node instance replaced after maximum attempts'
WHERE id=$1`, item.id)
		}
		if err != nil {
			return err
		}
		if err := advanceScanJob(tx, item.jobID, true); err != nil {
			return err
		}
	}
	if len(items) > 0 {
		if err := insertNodeEvent(tx, nodeID, "work_requeued",
			fmt.Sprintf("%d work item(s) returned to the queue after the instance was replaced", len(items))); err != nil {
			return err
		}
	}
	return nil
}

func insertNodeEvent(tx *sql.Tx, nodeID int64, event, reason string) error {
	_, err := tx.Exec(`
INSERT INTO scan_node_events(node_id, event, reason, payload)
VALUES ($1,$2,$3,'{}'::jsonb)`, nodeID, event, reason)
	return err
}

func truncateScanNodeField(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}

// NodeWorkHeartbeat renews a lease and reports cancellation.
func (s *ScanStore) NodeWorkHeartbeat(nodeID int64, instanceID string, workItemID int64) (*scan.WorkItem, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var (
		state     string
		leaseNode sql.NullInt64
		leaseInst string
		jobID     int64
		jobStatus string
	)
	err = tx.QueryRow(`
SELECT w.state, w.lease_node_id, w.lease_instance_id, w.job_id, j.status
FROM scan_work_items w JOIN scan_jobs j ON j.id=w.job_id
WHERE w.id=$1 FOR UPDATE OF w`, workItemID).
		Scan(&state, &leaseNode, &leaseInst, &jobID, &jobStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanWorkCancelled
	}
	if err != nil {
		return nil, err
	}
	if jobStatus == scan.JobStatusCancelled || jobStatus == scan.JobStatusCancelling {
		return nil, ErrScanWorkCancelled
	}
	if !leaseNode.Valid || leaseNode.Int64 != nodeID || leaseInst != instanceID {
		return nil, ErrScanLeaseStale
	}
	if state != scan.WorkItemStatusLeased && state != scan.WorkItemStatusRunning {
		return nil, ErrScanWorkCancelled
	}
	if err := ensureNodeInstanceTx(tx, nodeID, instanceID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`
UPDATE scan_work_items
SET state='running', heartbeat_at=now(), lease_expires_at=now()+$1::interval, updated_at=now()
WHERE id=$2`, defaultLeaseTTL.String(), workItemID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetScanWorkItem(workItemID)
}

var defaultLeaseTTL = 90 * time.Second

func ensureNodeInstanceTx(tx *sql.Tx, nodeID int64, instanceID string) error {
	var current string
	if err := tx.QueryRow(`SELECT instance_id FROM scan_nodes WHERE id=$1`, nodeID).Scan(&current); err != nil {
		return err
	}
	if current != "" && current != instanceID {
		return ErrScanNodeSuperseded
	}
	return nil
}

// GetScanWorkItem returns one work item.
func (s *ScanStore) GetScanWorkItem(id int64) (*scan.WorkItem, error) {
	return loadWorkItem(s.db.QueryRow(`
SELECT id, job_id, step_id, engine, input_key, inputs, params, state, priority,
       attempt, max_attempts, not_before, lease_node_id, lease_instance_id,
       lease_epoch, lease_expires_at, heartbeat_at, result_summary, error,
       created_at, updated_at
FROM scan_work_items WHERE id=$1`, id))
}

func loadWorkItem(sc interface{ Scan(...any) error }) (*scan.WorkItem, error) {
	var (
		it           scan.WorkItem
		inputs       []byte
		params       []byte
		summary      []byte
		notBefore    sql.NullTime
		leaseNode    sql.NullInt64
		leaseExpires sql.NullTime
		heartbeatAt  sql.NullTime
	)
	if err := sc.Scan(&it.ID, &it.JobID, &it.StepID, &it.Engine, &it.InputKey,
		&inputs, &params, &it.State, &it.Priority, &it.Attempt, &it.MaxAttempts,
		&notBefore, &leaseNode, &it.LeaseInstanceID, &it.LeaseEpoch,
		&leaseExpires, &heartbeatAt, &summary, &it.Error, &it.CreatedAt, &it.UpdatedAt); err != nil {
		return nil, err
	}
	it.Inputs = rawJSONOrObject(inputs)
	it.Params = rawJSONOrObject(params)
	it.ResultSummary = rawJSONOrObject(summary)
	it.NotBefore = nullTimePtr(notBefore)
	it.LeaseNodeID = nullInt64Ptr(leaseNode)
	it.LeaseExpiresAt = nullTimePtr(leaseExpires)
	it.HeartbeatAt = nullTimePtr(heartbeatAt)
	return &it, nil
}

// ClaimScanWork leases up to limit pending items for one node instance.
func (s *ScanStore) ClaimScanWork(node *scan.Node, instanceID string, limit int) ([]scan.WorkClaim, error) {
	return s.ClaimScanWorkWithPolicy(node, instanceID, limit, false)
}

// ClaimScanWorkWithPolicy leases work and applies the control plane's egress
// policy. When requireEgress is true a node that only declares direct egress
// cannot claim work, so operators must label it with a proxy-backed egress.
func (s *ScanStore) ClaimScanWorkWithPolicy(node *scan.Node, instanceID string, limit int, requireEgress bool) ([]scan.WorkClaim, error) {
	if limit <= 0 || limit > 32 {
		limit = 1
	}
	egressLabel := scan.NodeEgressLabel(node.Labels)
	if requireEgress && egressLabel == scan.DirectEgressLabel {
		return nil, ErrScanNodeEgressRequired
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	// Serialize claim decisions so remote_optimized compares one consistent
	// load snapshot across nodes and concurrent polls cannot race past their
	// fair share.
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock($1::bigint)`, int64(scanClaimSchedulerLock)); err != nil {
		return nil, err
	}
	var desired, status, current string
	if err := tx.QueryRow(`SELECT desired_state, status, instance_id FROM scan_nodes WHERE id=$1 FOR UPDATE`, node.ID).
		Scan(&desired, &status, &current); err != nil {
		return nil, err
	}
	if desired != scan.NodeDesiredActive || status != scan.NodeStatusOnline {
		return nil, ErrScanNodeNotClaimable
	}
	if current != "" && current != instanceID {
		return nil, ErrScanNodeSuperseded
	}
	var active int
	if err := tx.QueryRow(`
SELECT count(*) FROM scan_work_items
WHERE lease_node_id=$1 AND state IN ('leased','running')`, node.ID).Scan(&active); err != nil {
		return nil, err
	}
	// Placement uses observed capacity, not just the operator-set ceiling: a
	// node under CPU/memory/disk pressure or without a usable NIC reports an
	// effective concurrency of zero and simply idles instead of being marked
	// offline or receiving work it cannot run.
	health := scan.EvaluateNodeHealth(node, "")
	if health.EffectiveConcurrency <= 0 {
		return nil, nil
	}
	if active >= health.EffectiveConcurrency {
		return nil, nil
	}
	limit -= active
	if limit > health.EffectiveConcurrency-active {
		limit = health.EffectiveConcurrency - active
	}
	if limit <= 0 {
		return nil, nil
	}
	var localSaturated = false
	if node.Kind == scan.NodeKindRemote {
		var onlineLocal, localActive, localCap int
		_ = tx.QueryRow(`SELECT count(*), COALESCE(MAX(max_concurrency),0) FROM scan_nodes
			WHERE kind='local' AND desired_state='active' AND status='online' AND deleted_at IS NULL`).
			Scan(&onlineLocal, &localCap)
		if onlineLocal > 0 {
			_ = tx.QueryRow(`
SELECT count(*) FROM scan_work_items w
JOIN scan_nodes n ON n.id=w.lease_node_id
WHERE n.kind='local' AND w.state IN ('leased','running')`).Scan(&localActive)
		}
		localSaturated = onlineLocal == 0 || localActive >= localCap
	}
	placement := `(j.node_placement IN ('local_only','local_first','auto','remote_optimized') OR (j.node_placement='pinned' AND j.pinned_node_id=$1))`
	requirePinned := node.Kind == scan.NodeKindRemote
	if node.Kind == scan.NodeKindRemote {
		if localSaturated {
			placement = `(j.node_placement IN ('auto','remote_optimized') OR (j.node_placement='local_first' AND j.allow_remote_overflow) OR (j.node_placement='pinned' AND j.pinned_node_id=$1))`
		} else {
			placement = `(j.node_placement IN ('auto','remote_optimized') OR (j.node_placement='pinned' AND j.pinned_node_id=$1))`
		}
	}
	eligible := scan.EligibleEngines(node)
	pendingEngines, err := remoteOptimizedEnginesTx(tx, eligible, requirePinned)
	if err != nil {
		return nil, err
	}
	var remotes []remoteClaimNode
	if len(pendingEngines) > 0 {
		remotes, err = loadRemoteClaimNodes(tx)
		if err != nil {
			return nil, err
		}
	}
	var claims []scan.WorkClaim
	simActive := active
	for len(claims) < limit {
		allowedEngines := pendingEngines
		if len(pendingEngines) > 0 {
			allowedEngines = remoteOptimizedAllowedEngines(node, health.EffectiveConcurrency, simActive, pendingEngines, remotes)
		}
		var id int64
		err := tx.QueryRow(`
SELECT w.id
FROM scan_work_items w
JOIN scan_jobs j ON j.id=w.job_id
WHERE w.state='pending'
  AND (w.not_before IS NULL OR w.not_before <= now())
  AND j.status IN ('queued','running')
  AND ($2::text[] IS NULL OR w.engine = ANY($2::text[]))
  AND ($3::bool = false OR EXISTS (
    SELECT 1 FROM scan_engine_packs p
    WHERE p.engine = w.engine AND p.enabled
      AND p.image_digest ~ '^sha256:[0-9a-f]{64}$'
  ))
  AND `+placement+`
  AND (j.node_placement <> 'remote_optimized' OR w.engine = ANY($4::text[]))
ORDER BY w.priority DESC, w.id
FOR UPDATE OF w SKIP LOCKED
LIMIT 1`, node.ID, eligible, requirePinned, allowedEngines).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, err
		}
		var epoch int64
		var jobID int64
		var engine string
		err = tx.QueryRow(`
UPDATE scan_work_items
SET state='leased', lease_node_id=$1, lease_instance_id=$2,
    lease_epoch=lease_epoch+1, lease_expires_at=now()+$3::interval,
    heartbeat_at=now(), attempt=attempt+1, not_before=NULL, updated_at=now()
WHERE id=$4
RETURNING lease_epoch, job_id, engine`, node.ID, instanceID, defaultLeaseTTL.String(), id).
			Scan(&epoch, &jobID, &engine)
		if err != nil {
			return nil, err
		}
		pack, perr := loadEnginePackTx(tx, engine, requirePinned)
		if perr != nil {
			return nil, perr
		}
		if _, err := tx.Exec(`
INSERT INTO scan_runs(work_item_id, node_id, node_instance_id, lease_epoch, egress_label,
                      engine, engine_version, image_digest, status)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'running')`,
			id, node.ID, instanceID, epoch, egressLabel, engine, pack.Version, pack.ImageDigest); err != nil {
			return nil, err
		}
		item, err := loadWorkItem(tx.QueryRow(`
SELECT id, job_id, step_id, engine, input_key, inputs, params, state, priority,
       attempt, max_attempts, not_before, lease_node_id, lease_instance_id,
       lease_epoch, lease_expires_at, heartbeat_at, result_summary, error,
       created_at, updated_at
FROM scan_work_items WHERE id=$1`, id))
		if err != nil {
			return nil, err
		}
		job, err := scanJob(tx.QueryRow(`SELECT `+scanJobCols+scanJobFrom+` WHERE j.id=$1`, jobID))
		if err != nil {
			return nil, err
		}
		step, err := loadStepTx(tx, item.StepID)
		if err != nil {
			return nil, err
		}
		claims = append(claims, scan.WorkClaim{
			WorkItem: *item, Job: *job, Step: *step, EnginePack: pack,
			EgressLabel: egressLabel, EgressExpires: time.Now().Add(60 * time.Second),
			PartialResults: true,
		})
		if _, err := tx.Exec(`UPDATE scan_jobs SET status='running' WHERE id=$1 AND status='queued'`, jobID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE scan_steps SET state='running' WHERE id=$1 AND state IN ('pending','ready')`, item.StepID); err != nil {
			return nil, err
		}
		simActive++
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claims, nil
}

const scanClaimSchedulerLock int64 = 742110000001

type remoteClaimNode struct {
	id       int64
	active   int
	capacity int
	engines  map[string]bool
	wildcard bool
}

func (n remoteClaimNode) supportsEngine(engine string) bool {
	return n.wildcard || n.engines[engine]
}

func scanNodeSupportsEngine(node *scan.Node, engine string) bool {
	if node == nil {
		return false
	}
	caps := scan.ParseNodeCapabilities(node.Capabilities)
	if len(caps.Engines) == 0 {
		return true
	}
	for _, candidate := range scan.EligibleEngines(node) {
		if candidate == engine {
			return true
		}
	}
	return false
}

// remoteOptimizedEnginesTx lists the distinct engines of pending jobs that
// selected remote_optimized. An empty result means the fairness path is not
// needed for this claim.
func remoteOptimizedEnginesTx(tx *sql.Tx, eligible []string, requirePinned bool) ([]string, error) {
	rows, err := tx.Query(`
SELECT DISTINCT w.engine
FROM scan_work_items w
JOIN scan_jobs j ON j.id=w.job_id
WHERE w.state='pending'
  AND (w.not_before IS NULL OR w.not_before <= now())
  AND j.status IN ('queued','running')
  AND j.node_placement='remote_optimized'
  AND ($1::text[] IS NULL OR w.engine = ANY($1::text[]))
  AND ($2::bool = false OR EXISTS (
    SELECT 1 FROM scan_engine_packs p
    WHERE p.engine = w.engine AND p.enabled
      AND p.image_digest ~ '^sha256:[0-9a-f]{64}$'
  ))
ORDER BY w.engine`, eligible, requirePinned)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var engines []string
	for rows.Next() {
		var engine string
		if err := rows.Scan(&engine); err != nil {
			return nil, err
		}
		engines = append(engines, engine)
	}
	return engines, rows.Err()
}

func loadRemoteClaimNodes(tx *sql.Tx) ([]remoteClaimNode, error) {
	rows, err := tx.Query(`
SELECT n.id, n.capabilities, n.max_concurrency, n.version,
       (SELECT count(*) FROM scan_work_items w
        WHERE w.lease_node_id=n.id AND w.state IN ('leased','running'))
FROM scan_nodes n
WHERE n.kind='remote' AND n.desired_state='active' AND n.status='online' AND n.deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []remoteClaimNode
	for rows.Next() {
		var (
			id           int64
			capabilities []byte
			maxConc      int
			version      string
			active       int
		)
		if err := rows.Scan(&id, &capabilities, &maxConc, &version, &active); err != nil {
			return nil, err
		}
		node := &scan.Node{
			ID: id, Kind: scan.NodeKindRemote, MaxConcurrency: maxConc,
			Version: version, Capabilities: rawJSONOrObject(capabilities),
		}
		health := scan.EvaluateNodeHealth(node, "")
		if health.EffectiveConcurrency <= 0 {
			continue
		}
		caps := scan.ParseNodeCapabilities(node.Capabilities)
		entry := remoteClaimNode{id: id, active: active, capacity: health.EffectiveConcurrency}
		if len(caps.Engines) == 0 {
			entry.wildcard = true
		} else {
			entry.engines = make(map[string]bool, len(caps.Engines))
			for _, engine := range scan.EligibleEngines(node) {
				entry.engines[engine] = true
			}
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

// remoteOptimizedAllowedEngines decides which remote_optimized engines the
// claiming node may take right now. Remote nodes may run until they are one
// slot above the least-utilised eligible peer (which keeps the fleet balanced
// while still making progress at equal load). The local node only takes over
// when no eligible online remote has free capacity for that engine.
func remoteOptimizedAllowedEngines(node *scan.Node, capacity, simActive int, pendingEngines []string, remotes []remoteClaimNode) []string {
	allowed := make([]string, 0, len(pendingEngines))
	for _, engine := range pendingEngines {
		if !scanNodeSupportsEngine(node, engine) {
			continue
		}
		if node.Kind == scan.NodeKindLocal {
			if !remoteCapacityAvailable(engine, remotes) {
				allowed = append(allowed, engine)
			}
			continue
		}
		if remoteFairShareAllows(node.ID, capacity, engine, simActive, remotes) {
			allowed = append(allowed, engine)
		}
	}
	return allowed
}

func remoteCapacityAvailable(engine string, remotes []remoteClaimNode) bool {
	for _, remote := range remotes {
		if remote.active < remote.capacity && remote.supportsEngine(engine) {
			return true
		}
	}
	return false
}

func remoteFairShareAllows(selfID int64, capacity int, engine string, simActive int, remotes []remoteClaimNode) bool {
	if capacity <= 0 {
		return false
	}
	var minActive, minCapacity int
	for _, remote := range remotes {
		if remote.id == selfID || remote.capacity <= 0 || !remote.supportsEngine(engine) {
			continue
		}
		if minCapacity == 0 || remote.active*minCapacity < minActive*remote.capacity {
			minActive, minCapacity = remote.active, remote.capacity
		}
	}
	if minCapacity == 0 {
		return true
	}
	allowedLimit := (minActive*capacity)/minCapacity + 1
	if allowedLimit > capacity {
		allowedLimit = capacity
	}
	return simActive < allowedLimit
}

func loadEnginePackTx(tx *sql.Tx, engine string, requirePinned bool) (*scan.EnginePack, error) {
	var (
		p   scan.EnginePack
		in  []byte
		out []byte
	)
	err := tx.QueryRow(`
SELECT id, engine, version, image, image_digest, input_schema, output_schema, enabled, created_at
FROM scan_engine_packs
WHERE engine=$1 AND ($2::bool = false OR image_digest ~ '^sha256:[0-9a-f]{64}$')
ORDER BY enabled DESC, id DESC LIMIT 1`, engine, requirePinned).
		Scan(&p.ID, &p.Engine, &p.Version, &p.Image, &p.ImageDigest, &in, &out, &p.Enabled, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("engine pack %s not configured", engine)
	}
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, fmt.Errorf("engine pack %s %s is not enabled", p.Engine, p.Version)
	}
	p.InputSchema = rawJSONOrObject(in)
	p.OutputSchema = rawJSONOrObject(out)
	return &p, nil
}

func loadStepTx(tx *sql.Tx, id int64) (*scan.Step, error) {
	var (
		st     scan.Step
		deps   string
		config []byte
	)
	if err := tx.QueryRow(`
SELECT id, job_id, stage, ordinal, state, array_to_json(depends_on)::text, config, created_at
FROM scan_steps WHERE id=$1`, id).
		Scan(&st.ID, &st.JobID, &st.Stage, &st.Ordinal, &st.State, &deps, &config, &st.CreatedAt); err != nil {
		return nil, err
	}
	st.DependsOn = []int64{}
	_ = json.Unmarshal([]byte(deps), &st.DependsOn)
	st.Config = rawJSONOrObject(config)
	return &st, nil
}

// SetScanNodeDesiredState applies an operator lifecycle intent.
func (s *ScanStore) SetScanNodeDesiredState(id int64, desired, event, reason string) error {
	if !scan.ValidNodeDesiredState(desired) {
		return fmt.Errorf("invalid desired state %q", desired)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var kind string
	if err := tx.QueryRow(`SELECT kind FROM scan_nodes WHERE id=$1 FOR UPDATE`, id).Scan(&kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrScanNodeNotFound
		}
		return err
	}
	var disabledAt, drainedAt any
	switch desired {
	case scan.NodeDesiredDisabled:
		disabledAt = time.Now()
	case scan.NodeDesiredDraining:
		drainedAt = nil
	case scan.NodeDesiredActive:
		disabledAt = nil
		drainedAt = nil
	}
	if _, err := tx.Exec(`
UPDATE scan_nodes SET desired_state=$1,
    disabled_at=CASE WHEN $2::timestamptz IS NULL THEN NULL ELSE COALESCE(disabled_at, now()) END,
    drained_at=CASE WHEN $3::timestamptz IS NULL THEN NULL ELSE COALESCE(drained_at, now()) END
WHERE id=$4`, desired, disabledAt, drainedAt, id); err != nil {
		return err
	}
	if event != "" {
		if err := insertNodeEvent(tx, id, event, reason); err != nil {
			return err
		}
	}
	_ = kind
	return tx.Commit()
}

// UpdateScanNodeLabels replaces a node's labels. The control plane derives the
// claim egress label from the "egress" key, so a label edit takes effect on the
// next lease without restarting the node.
func (s *ScanStore) UpdateScanNodeLabels(id int64, labels json.RawMessage, reason string) (*scan.Node, error) {
	if len(labels) == 0 {
		labels = []byte(`{}`)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(`UPDATE scan_nodes SET labels=$1::jsonb WHERE id=$2 AND deleted_at IS NULL`, labels, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrScanNodeNotFound
	}
	if _, err := tx.Exec(`
INSERT INTO scan_node_events(node_id, event, reason, payload)
VALUES ($1,'labels_updated',$2,jsonb_build_object('labels',$3::jsonb))`, id, reason, labels); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetScanNode(id)
}

// RenameScanNode updates a remote node's display name. The built-in local node
// keeps its fixed name; renaming never touches the node token, labels or leases.
func (s *ScanStore) RenameScanNode(id int64, name, reason string) (*scan.Node, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return nil, ErrScanNodeNameInvalid
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return nil, ErrScanNodeNameInvalid
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var kind, current string
	if err := tx.QueryRow(`
SELECT kind, name FROM scan_nodes WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&kind, &current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrScanNodeNotFound
		}
		return nil, err
	}
	if kind == scan.NodeKindLocal {
		return nil, ErrScanNodeLocalProtected
	}
	if current == name {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return s.GetScanNode(id)
	}
	if _, err := tx.Exec(`UPDATE scan_nodes SET name=$1 WHERE id=$2`, name, id); err != nil {
		if strings.Contains(err.Error(), "scan_nodes_name_key") {
			return nil, ErrScanNodeNameConflict
		}
		return nil, err
	}
	if _, err := tx.Exec(`
INSERT INTO scan_node_events(node_id, event, reason, payload)
VALUES ($1,'renamed',$2,jsonb_build_object('from',$3::text,'to',$4::text))`, id, reason, current, name); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetScanNode(id)
}

// DecommissionScanNode soft-deletes a remote node after revocation.
func (s *ScanStore) DecommissionScanNode(id int64, reason string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var kind string
	var active int
	if err := tx.QueryRow(`SELECT kind FROM scan_nodes WHERE id=$1 FOR UPDATE`, id).Scan(&kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrScanNodeNotFound
		}
		return err
	}
	if kind == scan.NodeKindLocal {
		return errors.New("local_node_protected")
	}
	if err := tx.QueryRow(`
SELECT count(*) FROM scan_work_items
WHERE lease_node_id=$1 AND state IN ('leased','running')`, id).Scan(&active); err != nil {
		return err
	}
	if active > 0 {
		return errors.New("node still has active leases")
	}
	if _, err := tx.Exec(`
UPDATE scan_nodes SET desired_state='disabled', token_revoked_at=now(), deleted_at=now()
WHERE id=$1`, id); err != nil {
		return err
	}
	if err := insertNodeEvent(tx, id, "decommissioned", reason); err != nil {
		return err
	}
	return tx.Commit()
}

// ReapScanLeases marks expired work retryable and offline nodes invisible.
func (s *ScanStore) ReapScanLeases() error {
	_, err := s.ReapScanLeasesWithOffline()
	return err
}

// ReapScanLeasesWithOffline is ReapScanLeases and returns the nodes that
// transitioned to offline in this pass, so the caller can notify operators.
func (s *ScanStore) ReapScanLeasesWithOffline() ([]scan.Node, error) {
	offline, err := s.markOfflineScanNodes(3 * 10 * time.Second)
	if err != nil {
		return nil, err
	}
	return offline, s.reapExpiredLeases()
}

func (s *ScanStore) reapExpiredLeases() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	type expired struct {
		id      int64
		jobID   int64
		stepID  int64
		attempt int
		max     int
		node    sql.NullInt64
	}
	rows, err := tx.Query(`
SELECT id, job_id, step_id, attempt, max_attempts, lease_node_id
FROM scan_work_items
WHERE state IN ('leased','running') AND lease_expires_at IS NOT NULL AND lease_expires_at < now()
ORDER BY id
FOR UPDATE SKIP LOCKED LIMIT 50`)
	if err != nil {
		return err
	}
	var items []expired
	for rows.Next() {
		var e expired
		if err := rows.Scan(&e.id, &e.jobID, &e.stepID, &e.attempt, &e.max, &e.node); err != nil {
			rows.Close()
			return err
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, e := range items {
		if _, err := tx.Exec(`
UPDATE scan_runs SET status='lost', lost_at=now(), finished_at=now(), error='lease expired'
WHERE work_item_id=$1 AND status='running'`, e.id); err != nil {
			return err
		}
		var jobStatus string
		_ = tx.QueryRow(`SELECT status FROM scan_jobs WHERE id=$1`, e.jobID).Scan(&jobStatus)
		switch {
		case jobStatus == scan.JobStatusCancelled || jobStatus == scan.JobStatusCancelling:
			_, err = tx.Exec(`UPDATE scan_work_items
SET state='cancelled', lease_epoch=lease_epoch+1, lease_node_id=NULL,
    lease_instance_id='', lease_expires_at=NULL, updated_at=now()
WHERE id=$1`, e.id)
		case e.attempt < e.max:
			backoff := time.Duration(1<<minInt(e.attempt, 6)) * 5 * time.Second
			_, err = tx.Exec(`UPDATE scan_work_items
SET state='pending', lease_epoch=lease_epoch+1, lease_node_id=NULL,
    lease_instance_id='', lease_expires_at=NULL, not_before=now()+$1::interval,
    updated_at=now(), error='lease expired; retrying'
WHERE id=$2`, backoff.String(), e.id)
		default:
			_, err = tx.Exec(`UPDATE scan_work_items
SET state='failed', lease_epoch=lease_epoch+1, lease_node_id=NULL,
    lease_instance_id='', lease_expires_at=NULL, updated_at=now(),
    error='lease expired after maximum attempts'
WHERE id=$1`, e.id)
		}
		if err != nil {
			return err
		}
		if e.node.Valid {
			payload, _ := json.Marshal(map[string]any{"work_item_id": e.id, "job_id": e.jobID})
			if _, err := tx.Exec(`
INSERT INTO scan_node_events(node_id, event, reason, payload)
VALUES ($1,'lease_expired','work item lease expired',$2::jsonb)`, e.node.Int64, payload); err != nil {
				return err
			}
		}
		if err := advanceScanJob(tx, e.jobID, true); err != nil {
			return err
		}
	}
	// Heal runs left behind by a claim or result write that raced with
	// cancellation or a lease transition. A work item that is no longer
	// leased/running cannot legitimately own a running run.
	if _, err := tx.Exec(`
UPDATE scan_runs r
SET status='lost', lost_at=now(), finished_at=now(), error='work item no longer active'
FROM scan_work_items w
WHERE r.work_item_id=w.id AND r.status='running'
  AND w.state NOT IN ('leased','running')`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *ScanStore) markOfflineScanNodes(timeout time.Duration) ([]scan.Node, error) {
	rows, err := s.db.Query(`
WITH gone AS (
    UPDATE scan_nodes
    SET status='offline'
    WHERE status IN ('online','degraded')
      AND last_heartbeat IS NOT NULL
      AND last_heartbeat < now()-$1::interval
    RETURNING id, name
), events AS (
    INSERT INTO scan_node_events(node_id, event, reason)
    SELECT id, 'offline', 'heartbeat timeout' FROM gone
)
SELECT id, name FROM gone`, timeout.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []scan.Node
	for rows.Next() {
		var n scan.Node
		if err := rows.Scan(&n.ID, &n.Name); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ScanNodeWorkloads returns the active lease load for the requested nodes.
// Nodes without active work are omitted so callers can treat a missing entry
// as an idle node.
func (s *ScanStore) ScanNodeWorkloads(nodeIDs []int64) (map[int64]scan.NodeWorkload, error) {
	out := make(map[int64]scan.NodeWorkload, len(nodeIDs))
	if len(nodeIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT lease_node_id,
       count(*) AS active,
       count(*) FILTER (WHERE state='running') AS running,
       count(*) FILTER (WHERE state='leased') AS leased,
       count(DISTINCT job_id) AS active_jobs
FROM scan_work_items
WHERE lease_node_id = ANY($1::bigint[])
  AND state IN ('leased','running')
GROUP BY lease_node_id`, nodeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var w scan.NodeWorkload
		if err := rows.Scan(&id, &w.ActiveWorkItems, &w.Running, &w.Leased, &w.ActiveJobs); err != nil {
			return nil, err
		}
		out[id] = w
	}
	return out, rows.Err()
}

// ScanNodeStats returns collection counters for the node page.
func (s *ScanStore) ScanNodeStats() (map[string]any, error) {
	var nodes, online, activeLeases, runs int
	if err := s.db.QueryRow(`SELECT count(*) FROM scan_nodes WHERE deleted_at IS NULL`).Scan(&nodes); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM scan_nodes WHERE deleted_at IS NULL AND status='online'`).Scan(&online); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM scan_work_items WHERE state IN ('leased','running')`).Scan(&activeLeases); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM scan_runs WHERE status='running'`).Scan(&runs); err != nil {
		return nil, err
	}
	return map[string]any{"nodes": nodes, "online": online, "active_leases": activeLeases, "running_runs": runs}, nil
}
