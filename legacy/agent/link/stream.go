package link

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

const (
	// StreamMagic prefixes every raw stream carried by a yamux session.
	StreamMagic = "SCRL"
	// StreamVersion is the current raw-stream envelope version.
	StreamVersion uint8 = 1

	StreamKindControl uint8 = 1
	StreamKindLog     uint8 = 2
	StreamKindCDP     uint8 = 3
	StreamKindPCAP    uint8 = 4
	StreamKindPivot   uint8 = 5
	StreamKindProxy   uint8 = 6
	StreamKindEgress  uint8 = 7
	StreamKindHTTP    uint8 = 8

	maxStreamHeaderJSON = 64 << 10
)

// ProxyPurposeReachability is the only unauthenticated-by-reservation proxy
// purpose P1 accepts. The stream still runs inside the authenticated mTLS link;
// task traffic must carry an egress reservation token instead.
const ProxyPurposeReachability = "reachability_probe"

// ProxyPurposeTaskEgress is the reservation-authenticated purpose used for
// task-bound egress. It is only accepted on a tunnel that has installed the
// matching reservation through an authenticated control message.
const ProxyPurposeTaskEgress = "task_egress"

// ProxyRequest is the JSON preamble for a panel-opened proxy stream.
//
// ScopeDomains and ScopeCIDRs are populated from the panel's frozen/approved
// company scope. The tunnel enforces them again with sandbox.EgressPolicy; it
// never trusts a target merely because the panel asked for it.
type ProxyRequest struct {
	V             int       `json:"v"`
	Purpose       string    `json:"purpose"`
	TaskID        string    `json:"task_id,omitempty"`
	EgressToken   string    `json:"egress_token,omitempty"`
	ScopeRevision int64     `json:"scope_revision,omitempty"`
	CompanyID     int64     `json:"company_id,omitempty"`
	Scheme        string    `json:"scheme"`
	Host          string    `json:"host"`
	Port          int       `json:"port"`
	ScopeDomains  []string  `json:"scope_domains,omitempty"`
	ScopeCIDRs    []string  `json:"scope_cidrs,omitempty"`
	Deadline      time.Time `json:"deadline"`
	RequestID     string    `json:"request_id"`
}

// ValidateReachabilityProbe applies the narrow contract for the first data
// plane slice. It deliberately rejects task fields so a probe cannot later be
// reused as an unauthenticated general-purpose tunnel.
func (r ProxyRequest) ValidateReachabilityProbe(now time.Time) error {
	switch {
	case r.V != 1:
		return fmt.Errorf("%w: unsupported proxy request version %d", ErrProtocol, r.V)
	case r.Purpose != ProxyPurposeReachability:
		return fmt.Errorf("%w: unsupported proxy purpose %q", ErrProtocol, r.Purpose)
	case strings.TrimSpace(r.TaskID) != "":
		return fmt.Errorf("%w: reachability probes cannot carry a task id", ErrProtocol)
	case strings.TrimSpace(r.EgressToken) != "":
		return fmt.Errorf("%w: reachability probes cannot carry an egress token", ErrProtocol)
	case strings.TrimSpace(r.RequestID) == "" || len(r.RequestID) > 128:
		return fmt.Errorf("%w: request_id is required (max 128 bytes)", ErrProtocol)
	case r.CompanyID <= 0:
		return fmt.Errorf("%w: company_id is required", ErrProtocol)
	case r.Scheme != "http-connect" && r.Scheme != "socks5":
		return fmt.Errorf("%w: unsupported proxy scheme %q", ErrProtocol, r.Scheme)
	case strings.TrimSpace(r.Host) == "" || len(r.Host) > 253:
		return fmt.Errorf("%w: target host is invalid", ErrProtocol)
	case r.Port <= 0 || r.Port > 65535:
		return fmt.Errorf("%w: target port is invalid", ErrProtocol)
	case len(r.ScopeDomains) == 0 && len(r.ScopeCIDRs) == 0:
		return fmt.Errorf("%w: probe scope is empty", ErrProtocol)
	case r.Deadline.IsZero():
		return fmt.Errorf("%w: deadline is required", ErrProtocol)
	case !r.Deadline.After(now):
		return fmt.Errorf("%w: proxy request has expired", ErrProtocol)
	case r.Deadline.After(now.Add(30 * time.Second)):
		return fmt.Errorf("%w: reachability probe deadline is too far in the future", ErrProtocol)
	}
	return nil
}

// ValidateTaskProxy applies the task-bound contract. The tunnel repeats the
// reservation, revision and token checks against its in-memory reservation.
func (r ProxyRequest) ValidateTaskProxy(now time.Time) error {
	taskID, err := strconv.ParseInt(strings.TrimSpace(r.TaskID), 10, 64)
	switch {
	case err != nil || taskID <= 0:
		return fmt.Errorf("%w: task id is required", ErrProtocol)
	case r.V != 1:
		return fmt.Errorf("%w: unsupported proxy request version %d", ErrProtocol, r.V)
	case r.Purpose != ProxyPurposeTaskEgress:
		return fmt.Errorf("%w: unsupported proxy purpose %q", ErrProtocol, r.Purpose)
	case !strings.HasPrefix(r.EgressToken, "sc_egress_") || len(r.EgressToken) < 20:
		return fmt.Errorf("%w: egress token is required", ErrProtocol)
	case r.ScopeRevision <= 0:
		return fmt.Errorf("%w: scope revision is required", ErrProtocol)
	case strings.TrimSpace(r.RequestID) == "" || len(r.RequestID) > 128:
		return fmt.Errorf("%w: request_id is required (max 128 bytes)", ErrProtocol)
	case r.CompanyID <= 0:
		return fmt.Errorf("%w: company_id is required", ErrProtocol)
	case r.Scheme != "http-connect" && r.Scheme != "socks5":
		return fmt.Errorf("%w: unsupported proxy scheme %q", ErrProtocol, r.Scheme)
	case strings.TrimSpace(r.Host) == "" || len(r.Host) > 253:
		return fmt.Errorf("%w: target host is invalid", ErrProtocol)
	case r.Port <= 0 || r.Port > 65535:
		return fmt.Errorf("%w: target port is invalid", ErrProtocol)
	case len(r.ScopeDomains) == 0 && len(r.ScopeCIDRs) == 0:
		return fmt.Errorf("%w: task egress scope is empty", ErrProtocol)
	case r.Deadline.IsZero():
		return fmt.Errorf("%w: deadline is required", ErrProtocol)
	case !r.Deadline.After(now):
		return fmt.Errorf("%w: proxy request has expired", ErrProtocol)
	case r.Deadline.After(now.Add(5 * time.Minute)):
		return fmt.Errorf("%w: task proxy deadline is too far in the future", ErrProtocol)
	}
	return nil
}

// StreamHeader is the decoded SCRL envelope. JSON remains raw so each stream
// kind can decode its own schema and reject unknown/invalid fields.
type StreamHeader struct {
	Version uint8
	Kind    uint8
	Flags   uint16
	JSON    json.RawMessage
}

// WriteStreamHeader writes one SCRL envelope followed by the caller's payload.
func WriteStreamHeader(w io.Writer, kind uint8, body any) error {
	if kind == 0 {
		return fmt.Errorf("%w: stream kind is required", ErrProtocol)
	}
	if body == nil {
		body = map[string]any{}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if len(payload) > maxStreamHeaderJSON {
		return fmt.Errorf("%w: stream header exceeds %d bytes", ErrProtocol, maxStreamHeaderJSON)
	}
	var header [12]byte
	copy(header[0:4], StreamMagic)
	header[4] = StreamVersion
	header[5] = kind
	binary.BigEndian.PutUint16(header[6:8], 0)
	binary.BigEndian.PutUint32(header[8:12], uint32(len(payload)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err = w.Write(payload)
	return err
}

// ReadStreamHeader reads and validates one SCRL envelope.
func ReadStreamHeader(r io.Reader) (StreamHeader, error) {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return StreamHeader{}, err
	}
	if string(header[0:4]) != StreamMagic {
		return StreamHeader{}, fmt.Errorf("%w: bad stream magic", ErrProtocol)
	}
	if header[4] != StreamVersion {
		return StreamHeader{}, fmt.Errorf("%w: unsupported stream version %d", ErrProtocol, header[4])
	}
	if header[5] == 0 {
		return StreamHeader{}, fmt.Errorf("%w: stream kind is required", ErrProtocol)
	}
	n := binary.BigEndian.Uint32(header[8:12])
	if n == 0 || n > maxStreamHeaderJSON {
		return StreamHeader{}, fmt.Errorf("%w: invalid stream header length %d", ErrProtocol, n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return StreamHeader{}, err
	}
	if !json.Valid(payload) {
		return StreamHeader{}, fmt.Errorf("%w: stream header is not valid JSON", ErrProtocol)
	}
	return StreamHeader{
		Version: header[4],
		Kind:    header[5],
		Flags:   binary.BigEndian.Uint16(header[6:8]),
		JSON:    payload,
	}, nil
}

// DecodeProxyRequest decodes and validates the proxy preamble.
func DecodeProxyRequest(header StreamHeader, now time.Time) (ProxyRequest, error) {
	if header.Kind != StreamKindProxy {
		return ProxyRequest{}, fmt.Errorf("%w: expected proxy stream, got kind %d", ErrProtocol, header.Kind)
	}
	var req ProxyRequest
	if err := json.Unmarshal(header.JSON, &req); err != nil {
		return ProxyRequest{}, fmt.Errorf("%w: decode proxy header: %v", ErrProtocol, err)
	}
	if err := req.ValidateReachabilityProbe(now); err != nil {
		return ProxyRequest{}, err
	}
	return req, nil
}

// DecodeAnyProxyRequest decodes the preamble and applies the validator for its
// declared purpose. Used by the tunnel, which serves both reachability probes
// and reservation-bound task streams.
func DecodeAnyProxyRequest(header StreamHeader, now time.Time) (ProxyRequest, error) {
	if header.Kind != StreamKindProxy {
		return ProxyRequest{}, fmt.Errorf("%w: expected proxy stream, got kind %d", ErrProtocol, header.Kind)
	}
	var req ProxyRequest
	if err := json.Unmarshal(header.JSON, &req); err != nil {
		return ProxyRequest{}, fmt.Errorf("%w: decode proxy header: %v", ErrProtocol, err)
	}
	var err error
	switch req.Purpose {
	case ProxyPurposeReachability:
		err = req.ValidateReachabilityProbe(now)
	case ProxyPurposeTaskEgress:
		err = req.ValidateTaskProxy(now)
	default:
		err = fmt.Errorf("%w: unsupported proxy purpose %q", ErrProtocol, req.Purpose)
	}
	if err != nil {
		return ProxyRequest{}, err
	}
	return req, nil
}

// EgressOpenRequest is the worker -> panel preamble on a kind=7 stream. The
// remaining bytes are the proxy protocol (HTTP CONNECT, absolute-form HTTP or
// SOCKS5) for the task's dedicated egress bridge.
type EgressOpenRequest struct {
	V             int       `json:"v"`
	TaskID        string    `json:"task_id"`
	EgressToken   string    `json:"egress_token"`
	ScopeRevision int64     `json:"scope_revision"`
	CompanyID     int64     `json:"company_id"`
	Protocol      string    `json:"protocol"`
	Deadline      time.Time `json:"deadline"`
	RequestID     string    `json:"request_id"`
}

// Validate checks the worker egress preamble. The panel then validates the
// token against the reservation database and the worker's link identity.
func (r EgressOpenRequest) Validate(now time.Time) error {
	taskID, err := strconv.ParseInt(strings.TrimSpace(r.TaskID), 10, 64)
	switch {
	case err != nil || taskID <= 0:
		return fmt.Errorf("%w: task id is required", ErrProtocol)
	case r.V != 1:
		return fmt.Errorf("%w: unsupported egress request version %d", ErrProtocol, r.V)
	case !strings.HasPrefix(r.EgressToken, "sc_egress_") || len(r.EgressToken) < 20:
		return fmt.Errorf("%w: egress token is required", ErrProtocol)
	case r.ScopeRevision <= 0:
		return fmt.Errorf("%w: scope revision is required", ErrProtocol)
	case r.CompanyID <= 0:
		return fmt.Errorf("%w: company_id is required", ErrProtocol)
	case r.Protocol != "auto" && r.Protocol != "http-connect" && r.Protocol != "http" && r.Protocol != "socks5":
		return fmt.Errorf("%w: unsupported egress protocol %q", ErrProtocol, r.Protocol)
	case strings.TrimSpace(r.RequestID) == "" || len(r.RequestID) > 128:
		return fmt.Errorf("%w: request_id is required (max 128 bytes)", ErrProtocol)
	case r.Deadline.IsZero():
		return fmt.Errorf("%w: deadline is required", ErrProtocol)
	case !r.Deadline.After(now):
		return fmt.Errorf("%w: egress request has expired", ErrProtocol)
	case r.Deadline.After(now.Add(5 * time.Minute)):
		return fmt.Errorf("%w: egress deadline is too far in the future", ErrProtocol)
	}
	return nil
}

// DecodeEgressOpen decodes a kind=7 worker preamble.
func DecodeEgressOpen(header StreamHeader, now time.Time) (EgressOpenRequest, error) {
	if header.Kind != StreamKindEgress {
		return EgressOpenRequest{}, fmt.Errorf("%w: expected egress stream, got kind %d", ErrProtocol, header.Kind)
	}
	var req EgressOpenRequest
	if err := json.Unmarshal(header.JSON, &req); err != nil {
		return EgressOpenRequest{}, fmt.Errorf("%w: decode egress header: %v", ErrProtocol, err)
	}
	if err := req.Validate(now); err != nil {
		return EgressOpenRequest{}, err
	}
	return req, nil
}

// ErrProxyLinkOffline means the panel currently has no authenticated yamux
// session for the requested node.
var ErrProxyLinkOffline = errors.New("proxy node link is offline")
