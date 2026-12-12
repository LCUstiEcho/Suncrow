// Package link implements the agent-to-panel control link: a pinned private CA,
// HTTP/1.1 upgrade, mTLS and a yamux session. It carries the runner's company
// identity for binding, but no task or scope policy; those remain server-side
// decisions.
package link

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"
)

const (
	// ProtocolVersion is the wire protocol spoken inside the link.
	ProtocolVersion = "1.0"
	// UpgradeProtocol is the HTTP Upgrade token.
	UpgradeProtocol = "suncrow-link/1"
	// AgentURIPrefix is the URI SAN prefix carried by every agent certificate.
	AgentURIPrefix = "urn:suncrow:agent:"
	// DefaultHeartbeat is the business heartbeat interval.
	DefaultHeartbeat = 5 * time.Second
	// DefaultHandshakeTimeout bounds TLS, upgrade and Hello/Welcome.
	DefaultHandshakeTimeout = 10 * time.Second
)

// Hello is the first message on the control stream.
type Hello struct {
	Type           string            `json:"type"`
	Protocol       string            `json:"protocol"`
	AgentID        string            `json:"agent_id"`
	CompanyID      int64             `json:"company_id"`
	Epoch          uint64            `json:"epoch"`
	BootID         string            `json:"boot_id"`
	Version        string            `json:"version"`
	BuildChannel   string            `json:"build_channel"`
	GoVersion      string            `json:"go_version"`
	OSBuild        string            `json:"os_build"`
	Platform       string            `json:"platform"`
	ExecutionMode  string            `json:"execution_mode"`
	Backend        string            `json:"backend"`
	Labels         map[string]string `json:"labels,omitempty"`
	Capacity       int               `json:"capacity"`
	Capabilities   []string          `json:"capabilities,omitempty"`
	LastControlSeq uint64            `json:"last_control_seq,omitempty"`
	// ControlProtocol is the panel -> agent control framing version. 1 means
	// persisted envelopes with seq/ack/replay. Agents that predate the outbox
	// omit it and keep receiving the legacy flat control messages.
	ControlProtocol int       `json:"control_protocol,omitempty"`
	StartedAt       time.Time `json:"started_at"`
}

// Welcome is the panel's reply to Hello.
type Welcome struct {
	Type      string `json:"type"`
	Protocol  string `json:"protocol"`
	SessionID string `json:"session_id"`
	LinkToken string `json:"link_token,omitempty"`
	// Endpoint is the panel's configured public agent-link URL. Agents persist
	// it for the next reconnect so an operator can move the endpoint from an IP
	// to a DNS name (or a new port) without re-enrolling.
	Endpoint         string    `json:"endpoint,omitempty"`
	HeartbeatSeconds int       `json:"heartbeat_seconds"`
	MaxStreams       int       `json:"max_streams"`
	MaxFrameBytes    int       `json:"max_frame_bytes"`
	ControlProtocol  int       `json:"control_protocol,omitempty"`
	ServerTime       time.Time `json:"server_time"`
}

// Heartbeat is sent on the control stream at the negotiated interval.
type Heartbeat struct {
	Type               string   `json:"type"`
	RunningTasks       int      `json:"running_tasks"`
	Capacity           int      `json:"capacity"`
	ActiveProxyStreams int      `json:"active_proxy_streams"`
	ProxyRejectedTotal int64    `json:"proxy_rejected_total"`
	CPUMillis          int      `json:"cpu_millis"`
	MemoryBytes        int64    `json:"memory_bytes"`
	DiskFreeBytes      int64    `json:"disk_free_bytes"`
	CaptureBacklog     int      `json:"capture_backlog"`
	ClockSkewMS        int64    `json:"clock_skew_ms"`
	Version            string   `json:"version"`
	Capabilities       []string `json:"capabilities,omitempty"`
}

// ControlEnvelope is the persisted panel -> agent control message. Body is the
// typed control payload. Seq is allocated by the panel per agent and is the
// only replay/deduplication key.
type ControlEnvelope struct {
	V      int             `json:"v"`
	Seq    uint64          `json:"seq"`
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	SentAt time.Time       `json:"sent_at"`
	Body   json.RawMessage `json:"body"`
}

// Agent control message types. They travel as newline-delimited JSON on the
// control stream in the panel -> agent direction. Heartbeats travel in the
// opposite direction on the same stream.
const (
	ControlEgressPrepare     = "egress_prepare"
	ControlEgressRelease     = "egress_release"
	ControlEgressReservation = "egress_reservation"
	ControlScopeUpdate       = "scope_update"
	ControlEgressAck         = "ack"
	ControlEgressAckLegacy   = "egress_ack"
	ControlOutOfOrder        = "control_out_of_order"
	ControlStateSnapshot     = "state_snapshot"
)

// ControlProtocolEnvelope is the control framing implemented by this build.
const ControlProtocolEnvelope = 1

// EgressPrepare installs a tunnel-side reservation. TokenHash, not the token,
// is sent to the tunnel: the panel forwards the plaintext token only on a
// proxy stream and the tunnel hashes it for comparison.
type EgressPrepare struct {
	Type          string    `json:"type"`
	RequestID     string    `json:"request_id"`
	ReservationID string    `json:"reservation_id"`
	TaskID        string    `json:"task_id"`
	CompanyID     int64     `json:"company_id"`
	ScopeRevision int64     `json:"scope_revision"`
	ScopeDomains  []string  `json:"scope_domains,omitempty"`
	ScopeCIDRs    []string  `json:"scope_cidrs,omitempty"`
	TokenHash     string    `json:"token_hash"`
	ExpiresAt     time.Time `json:"expires_at"`
	MaxStreams    int       `json:"max_streams"`
}

// EgressRelease removes a reservation from a tunnel or worker.
type EgressRelease struct {
	Type          string `json:"type"`
	RequestID     string `json:"request_id"`
	ReservationID string `json:"reservation_id"`
	TaskID        string `json:"task_id"`
	Reason        string `json:"reason,omitempty"`
}

// EgressReservation tells a worker which token it may present for a task. The
// worker keeps it in memory only; it is never written to agent.json or logs.
type EgressReservation struct {
	Type          string    `json:"type"`
	RequestID     string    `json:"request_id"`
	ReservationID string    `json:"reservation_id"`
	TaskID        string    `json:"task_id"`
	CompanyID     int64     `json:"company_id"`
	ScopeRevision int64     `json:"scope_revision"`
	Token         string    `json:"token"`
	ExpiresAt     time.Time `json:"expires_at"`
	ScopeDomains  []string  `json:"scope_domains,omitempty"`
	ScopeCIDRs    []string  `json:"scope_cidrs,omitempty"`
}

// ScopeUpdate narrows or replaces one task's live egress policy. The panel
// sends it after an operator edits task scope and waits for an ack before
// treating the new revision as applied. Agents keep only the higher revision
// and close active streams that no longer fit the new scope.
type ScopeUpdate struct {
	Type          string   `json:"type"`
	RequestID     string   `json:"request_id"`
	TaskID        string   `json:"task_id"`
	CompanyID     int64    `json:"company_id"`
	ScopeRevision int64    `json:"scope_revision"`
	ScopeDomains  []string `json:"scope_domains,omitempty"`
	ScopeCIDRs    []string `json:"scope_cidrs,omitempty"`
}

// StateSnapshot replaces the agent's in-memory control state after the panel's
// incremental outbox can no longer prove continuity. It is chunked because one
// tunnel can own many reservations and a control line must stay bounded.
//
// Chunks are sent in order. An agent buffers them and only applies the whole
// snapshot after the final chunk. applied_seq stays at the pre-snapshot
// watermark for intermediate chunks; the final chunk advances it to its own
// seq. This makes an interrupted assembly replayable from chunk zero after a
// reconnect without persisting partial snapshots.
type StateSnapshot struct {
	Type        string    `json:"type"`
	RequestID   string    `json:"request_id"`
	SnapshotID  string    `json:"snapshot_id"`
	ChunkIndex  int       `json:"chunk_index"`
	ChunkTotal  int       `json:"chunk_total"`
	GeneratedAt time.Time `json:"generated_at"`
	// WorkerReset clears worker grants and bridges. Worker grants carry a
	// plaintext token that the panel deliberately does not persist, so a
	// worker resync always converges to "no grant" and the panel re-runs
	// preflight for any paused task.
	WorkerReset        bool            `json:"worker_reset,omitempty"`
	TunnelReservations []EgressPrepare `json:"tunnel_reservations,omitempty"`
}

// EgressAck acknowledges one panel control message. Error is non-empty when the
// agent rejected the instruction.
type EgressAck struct {
	Type      string `json:"type"`
	V         int    `json:"v,omitempty"`
	Seq       uint64 `json:"seq,omitempty"`
	ID        string `json:"id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Error     string `json:"error,omitempty"`
	// Status is "applied" for scope updates and "stale" when the agent already
	// holds a higher revision. AppliedRevision and ClosedStreams make the
	// scope-update result auditable instead of a bare success.
	Status          string `json:"status,omitempty"`
	AppliedSeq      uint64 `json:"applied_seq,omitempty"`
	AppliedRevision int64  `json:"applied_revision,omitempty"`
	ClosedStreams   int    `json:"closed_streams,omitempty"`
	// ProxyURL and Socks5URL are returned by a worker after its per-task
	// bridge listener is ready. They are persisted on the reservation so the
	// panel's task executor can inject the same endpoint later.
	ProxyURL  string `json:"proxy_url,omitempty"`
	Socks5URL string `json:"socks5_url,omitempty"`
}

// EnrollRequest is the one-time bootstrap request.
type EnrollRequest struct {
	Token         string            `json:"token"`
	CSRPEM        string            `json:"csr_pem"`
	SecretPubkey  string            `json:"secret_pubkey,omitempty"`
	Version       string            `json:"version"`
	BuildChannel  string            `json:"build_channel"`
	GoVersion     string            `json:"go_version"`
	OSBuild       string            `json:"os_build"`
	ExecutionMode string            `json:"execution_mode"`
	Backend       string            `json:"backend,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Capacity      int               `json:"capacity,omitempty"`
	Platform      string            `json:"platform"`
}

// EnrollResponse returns only the new identity. The enrollment token is never
// echoed back.
type EnrollResponse struct {
	RunnerID      string            `json:"runner_id"`
	Name          string            `json:"name"`
	CompanyID     int64             `json:"company_id"`
	CertPEM       string            `json:"cert_pem"`
	CAPEM         string            `json:"ca_pem"`
	CertNotAfter  time.Time         `json:"cert_not_after"`
	Status        string            `json:"status"`
	ExecutionMode string            `json:"execution_mode"`
	BuildChannel  string            `json:"build_channel"`
	Labels        map[string]string `json:"labels,omitempty"`
	Capacity      int               `json:"capacity"`
}

// NewEnrollmentToken returns a 256-bit URL-safe bearer token.
func NewEnrollmentToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "sc_enroll_" + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// NewEgressToken returns a 256-bit reservation token. Unlike an enrollment
// token it is reusable for the reservation lifetime, so a task can open many
// proxy streams.
func NewEgressToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "sc_egress_" + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// TokenHash is the only representation of an enrollment token stored at rest.
func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// WriteJSON writes one newline-delimited JSON message.
func WriteJSON(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// ReadJSON reads one JSON message.
func ReadJSON(r io.Reader, v any) error {
	return json.NewDecoder(r).Decode(v)
}

// ErrProtocol is returned when a peer sends a message that violates the link
// contract.
var ErrProtocol = errors.New("agent link protocol error")
