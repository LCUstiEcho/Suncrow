package linkclient

import (
	"bufio"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"time"
)

const (
	pivotProtocolMagic = "SCPIVOT/1"
	pivotMaxJSONBytes  = 8 << 10
	pivotMaxHops       = 8
	pivotNonceBytes    = 32
	pivotMinTokenBytes = 24

	pivotHandshakeTimeout  = 10 * time.Second
	pivotDialTimeout       = 10 * time.Second
	pivotMaxStreamLifetime = 24 * time.Hour
)

const (
	pivotErrInvalidRequest = "invalid_request"
	pivotErrAuth           = "authentication_failed"
	pivotErrCompany        = "company_mismatch"
	pivotErrScope          = "scope_denied"
	pivotErrDial           = "dial_failed"
	pivotErrNextHop        = "next_hop_failed"
	pivotErrDeadline       = "deadline_exceeded"
	pivotErrHopLimit       = "hop_limit"
	pivotErrChainLoop      = "chain_loop"
	pivotErrExpired        = "pivot_expired"
)

// pivotRequest is the authenticated preamble for one agent-to-agent target.
// The same request id travels through every hop so one connection can be
// followed in the audit log without trusting a downstream hop to report it.
type pivotRequest struct {
	V         int       `json:"v"`
	RequestID string    `json:"request_id"`
	TaskID    string    `json:"task_id,omitempty"`
	CompanyID int64     `json:"company_id"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	Protocol  string    `json:"protocol"`
	Deadline  time.Time `json:"deadline"`
	Chain     []string  `json:"chain,omitempty"`
}

type pivotResponse struct {
	OK         bool      `json:"ok"`
	ResolvedIP string    `json:"resolved_ip,omitempty"`
	Error      string    `json:"error,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
}

func (r pivotRequest) validate(now time.Time) error {
	switch {
	case r.V != 1:
		return fmt.Errorf("unsupported pivot request version %d", r.V)
	case strings.TrimSpace(r.RequestID) == "" || len(r.RequestID) > 128:
		return errors.New("request_id is required (max 128 bytes)")
	case len(r.TaskID) > 128:
		return errors.New("task_id is too long")
	case r.CompanyID <= 0:
		return errors.New("company_id is required")
	case !validPivotHost(r.Host):
		return errors.New("host is required and must not contain control characters")
	case r.Port <= 0 || r.Port > 65535:
		return fmt.Errorf("invalid port %d", r.Port)
	case r.Protocol != "tcp":
		return fmt.Errorf("unsupported pivot protocol %q", r.Protocol)
	case r.Deadline.IsZero() || !r.Deadline.After(now):
		return errors.New("deadline must be in the future")
	case len(r.Chain) > pivotMaxHops:
		return fmt.Errorf("pivot chain exceeds %d hops", pivotMaxHops)
	}
	for _, hop := range r.Chain {
		if strings.TrimSpace(hop) == "" || len(hop) > 128 {
			return errors.New("pivot chain contains an invalid node id")
		}
	}
	return nil
}

func validPivotHost(host string) bool {
	if host == "" || len(host) > 512 {
		return false
	}
	for _, r := range host {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func pivotEffectiveDeadline(now, requested, serverExpiry time.Time) (time.Time, error) {
	if requested.IsZero() || !requested.After(now) {
		return time.Time{}, errors.New("requested deadline has already passed")
	}
	effective := requested
	if !serverExpiry.IsZero() && effective.After(serverExpiry) {
		effective = serverExpiry
	}
	if limit := now.Add(pivotMaxStreamLifetime); effective.After(limit) {
		effective = limit
	}
	if !effective.After(now) {
		return time.Time{}, errors.New("pivot lifetime has expired")
	}
	return effective, nil
}

func newPivotNonce() (string, error) {
	raw := make([]byte, pivotNonceBytes)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func pivotServerProof(token []byte, clientNonce, serverNonce string) []byte {
	return pivotProof(token, "server", clientNonce, serverNonce, nil)
}

func pivotClientProof(token []byte, clientNonce, serverNonce string, requestJSON []byte) []byte {
	return pivotProof(token, "client", clientNonce, serverNonce, requestJSON)
}

func pivotProof(token []byte, label, clientNonce, serverNonce string, requestJSON []byte) []byte {
	mac := hmac.New(sha256.New, token)
	_, _ = mac.Write([]byte(label))
	_, _ = mac.Write([]byte{'\n'})
	_, _ = mac.Write([]byte(clientNonce))
	_, _ = mac.Write([]byte{'\n'})
	_, _ = mac.Write([]byte(serverNonce))
	if requestJSON != nil {
		_, _ = mac.Write([]byte{'\n'})
		_, _ = mac.Write(requestJSON)
	}
	return mac.Sum(nil)
}

func readPivotLine(br *bufio.Reader, max int) (string, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > max {
			return "", errors.New("pivot line exceeds size limit")
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return "", err
	}
	return strings.TrimSuffix(string(buf), "\n"), nil
}

func parsePivotNonce(value string) error {
	if len(value) != pivotNonceBytes*2 {
		return errors.New("invalid pivot nonce length")
	}
	_, err := hex.DecodeString(value)
	return err
}

func parsePivotProof(value string) ([]byte, error) {
	if len(value) != sha256.Size*2 {
		return nil, errors.New("invalid pivot proof length")
	}
	raw, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(value)))
	if err != nil {
		return nil, errors.New("invalid pivot proof encoding")
	}
	return raw, nil
}

func marshalPivotJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(raw) > pivotMaxJSONBytes {
		return nil, errors.New("pivot message exceeds size limit")
	}
	return raw, nil
}

func parsePivotResolved(raw string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return netip.Addr{}, errors.New("pivot returned an invalid resolved address")
	}
	return addr.Unmap(), nil
}
