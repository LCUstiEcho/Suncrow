package linkclient

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
)

// controlWriter serializes heartbeat and ack writes on the control stream.
type controlWriter struct {
	conn net.Conn
	enc  *json.Encoder
	mu   sync.Mutex
}

func (w *controlWriter) write(v any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	err := w.enc.Encode(v)
	_ = w.conn.SetWriteDeadline(time.Time{})
	return err
}

// serveControlMessages handles panel -> agent instructions. The same control
// stream carries heartbeats in the other direction; yamux permits one reader
// and one writer per stream.
func serveControlMessages(
	ctx context.Context, dec *json.Decoder, identity *Identity,
	registry *reservationRegistry, writer *controlWriter, bridges *bridgeManager,
) {
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && ctx.Err() == nil {
				log.Printf("[agent] control read: %v", err)
			}
			return
		}
		var envelope struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			log.Printf("[agent] invalid control message: %v", err)
			continue
		}
		var handleErr error
		ack := link.EgressAck{Type: link.ControlEgressAck, RequestID: envelope.RequestID}
		switch envelope.Type {
		case link.ControlEgressPrepare:
			if identity.ExecutionMode != "tunnel" {
				handleErr = errors.New("egress_prepare is only valid for tunnel agents")
				break
			}
			var msg link.EgressPrepare
			if err := json.Unmarshal(raw, &msg); err != nil {
				handleErr = err
				break
			}
			handleErr = registry.installTunnelReservation(msg, identity)
		case link.ControlEgressRelease:
			var msg link.EgressRelease
			if err := json.Unmarshal(raw, &msg); err != nil {
				handleErr = err
				break
			}
			registry.release(msg.ReservationID)
			if bridges != nil {
				bridges.stopReservation(msg.ReservationID)
			}
		case link.ControlEgressReservation:
			if identity.ExecutionMode != "worker" {
				handleErr = errors.New("egress_reservation is only valid for worker agents")
				break
			}
			if bridges == nil {
				handleErr = errors.New("worker egress bridge is not configured; start the agent with --egress-listen")
				break
			}
			var msg link.EgressReservation
			if err := json.Unmarshal(raw, &msg); err != nil {
				handleErr = err
				break
			}
			handleErr = registry.installWorkerGrant(msg, identity)
			if handleErr == nil {
				var urls bridgeURLs
				urls, handleErr = bridges.start(msg.TaskID)
				if handleErr != nil {
					registry.release(msg.ReservationID)
				} else {
					ack.ProxyURL = urls.ProxyURL
					ack.Socks5URL = urls.Socks5URL
				}
			}
		default:
			handleErr = fmt.Errorf("unknown control message %q", envelope.Type)
		}
		if handleErr != nil {
			ack.Error = handleErr.Error()
			log.Printf("[agent] %s rejected: %v", envelope.Type, handleErr)
		}
		if envelope.RequestID != "" {
			if err := writer.write(ack); err != nil {
				log.Printf("[agent] ack write: %v", err)
				return
			}
		}
	}
}

type tunnelReservation struct {
	ID          string
	TaskID      string
	CompanyID   int64
	Revision    int64
	TokenHash   string
	Domains     []string
	CIDRs       []string
	ExpiresAt   time.Time
	MaxStreams  int
	Active      int
	RequestSeen map[string]time.Time
}

type workerGrant struct {
	ID        string
	TaskID    string
	CompanyID int64
	Revision  int64
	Token     string
	ExpiresAt time.Time
	Domains   []string
	CIDRs     []string
}

// reservationRegistry holds reservations for the lifetime of one link
// session. A tunnel gets token hashes; a worker gets plaintext tokens.
type reservationRegistry struct {
	mu      sync.Mutex
	tunnels map[string]*tunnelReservation
	grants  map[string]*workerGrant
}

func newReservationRegistry() *reservationRegistry {
	return &reservationRegistry{
		tunnels: map[string]*tunnelReservation{},
		grants:  map[string]*workerGrant{},
	}
}

func (r *reservationRegistry) installTunnelReservation(msg link.EgressPrepare, identity *Identity) error {
	if strings.TrimSpace(msg.ReservationID) == "" || strings.TrimSpace(msg.TaskID) == "" {
		return errors.New("reservation_id and task_id are required")
	}
	if msg.CompanyID != identity.CompanyID {
		return errors.New("reservation company does not match the agent company")
	}
	if msg.ScopeRevision <= 0 || msg.ExpiresAt.Before(time.Now()) {
		return errors.New("reservation revision or expiry is invalid")
	}
	tokenHash := strings.ToLower(strings.TrimSpace(msg.TokenHash))
	if len(tokenHash) != 64 {
		return errors.New("reservation token hash is invalid")
	}
	if _, err := hex.DecodeString(tokenHash); err != nil {
		return errors.New("reservation token hash is invalid")
	}
	if len(msg.ScopeDomains) == 0 && len(msg.ScopeCIDRs) == 0 {
		return errors.New("reservation scope is empty")
	}
	maxStreams := msg.MaxStreams
	if maxStreams <= 0 {
		maxStreams = 16
	}
	if maxStreams > 64 {
		return errors.New("reservation max_streams must be between 1 and 64")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing := r.tunnels[msg.ReservationID]; existing != nil {
		if existing.Revision > msg.ScopeRevision {
			return fmt.Errorf(
				"reservation revision %d is older than installed revision %d",
				msg.ScopeRevision, existing.Revision,
			)
		}
		if existing.Revision == msg.ScopeRevision &&
			existing.ExpiresAt.Equal(msg.ExpiresAt) &&
			existing.TokenHash == tokenHash &&
			slices.Equal(existing.Domains, msg.ScopeDomains) &&
			slices.Equal(existing.CIDRs, msg.ScopeCIDRs) {
			return nil
		}
		if existing.Revision == msg.ScopeRevision {
			return errors.New("reservation revision is already installed with different content")
		}
	}
	r.tunnels[msg.ReservationID] = &tunnelReservation{
		ID: msg.ReservationID, TaskID: msg.TaskID, CompanyID: msg.CompanyID,
		Revision: msg.ScopeRevision, TokenHash: tokenHash,
		Domains:   append([]string(nil), msg.ScopeDomains...),
		CIDRs:     append([]string(nil), msg.ScopeCIDRs...),
		ExpiresAt: msg.ExpiresAt, MaxStreams: maxStreams,
		RequestSeen: map[string]time.Time{},
	}
	return nil
}

func (r *reservationRegistry) installWorkerGrant(msg link.EgressReservation, identity *Identity) error {
	if strings.TrimSpace(msg.ReservationID) == "" || strings.TrimSpace(msg.TaskID) == "" {
		return errors.New("reservation_id and task_id are required")
	}
	if msg.CompanyID != identity.CompanyID {
		return errors.New("reservation company does not match the agent company")
	}
	if msg.ScopeRevision <= 0 || msg.ExpiresAt.Before(time.Now()) {
		return errors.New("reservation revision or expiry is invalid")
	}
	if !strings.HasPrefix(msg.Token, "sc_egress_") {
		return errors.New("reservation token is invalid")
	}
	if len(msg.Token) < 20 {
		return errors.New("reservation token is invalid")
	}
	if len(msg.ScopeDomains) == 0 && len(msg.ScopeCIDRs) == 0 {
		return errors.New("reservation scope is empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing := r.grants[msg.TaskID]; existing != nil {
		if existing.Revision > msg.ScopeRevision {
			return fmt.Errorf(
				"worker grant revision %d is older than installed revision %d",
				msg.ScopeRevision, existing.Revision,
			)
		}
		if existing.Revision == msg.ScopeRevision {
			if existing.ID == msg.ReservationID &&
				existing.ExpiresAt.Equal(msg.ExpiresAt) &&
				existing.Token == msg.Token &&
				existing.CompanyID == msg.CompanyID &&
				slices.Equal(existing.Domains, msg.ScopeDomains) &&
				slices.Equal(existing.CIDRs, msg.ScopeCIDRs) {
				return nil
			}
			return errors.New("worker grant revision is already installed with different content")
		}
	}
	r.grants[msg.TaskID] = &workerGrant{
		ID: msg.ReservationID, TaskID: msg.TaskID, CompanyID: msg.CompanyID,
		Revision: msg.ScopeRevision, Token: msg.Token, ExpiresAt: msg.ExpiresAt,
		Domains: append([]string(nil), msg.ScopeDomains...),
		CIDRs:   append([]string(nil), msg.ScopeCIDRs...),
	}
	return nil
}

func (r *reservationRegistry) release(reservationID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tunnels, reservationID)
	for taskID, grant := range r.grants {
		if grant.ID == reservationID {
			delete(r.grants, taskID)
		}
	}
}

// acquire validates one task proxy preamble and reserves a per-task slot.
func (r *reservationRegistry) acquire(req link.ProxyRequest, now time.Time) (*tunnelReservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found *tunnelReservation
	for _, res := range r.tunnels {
		if res.TaskID == req.TaskID {
			if found == nil || res.Revision > found.Revision {
				found = res
			}
		}
	}
	if found == nil {
		return nil, errors.New("task has no installed egress reservation")
	}
	switch {
	case found.CompanyID != req.CompanyID:
		return nil, errors.New("reservation company mismatch")
	case found.Revision != req.ScopeRevision:
		return nil, fmt.Errorf("scope revision %d is stale (installed %d)", req.ScopeRevision, found.Revision)
	case !found.ExpiresAt.After(now):
		return nil, errors.New("reservation has expired")
	case subtle.ConstantTimeCompare([]byte(found.TokenHash), []byte(strings.ToLower(link.TokenHash(req.EgressToken)))) != 1:
		return nil, errors.New("egress token does not match the reservation")
	case found.Active >= found.MaxStreams:
		return nil, errors.New("reservation stream capacity is exhausted")
	}
	if _, seen := found.RequestSeen[req.RequestID]; seen {
		return nil, errors.New("duplicate proxy request_id")
	}
	found.RequestSeen[req.RequestID] = now
	for id, at := range found.RequestSeen {
		if now.Sub(at) > 10*time.Minute {
			delete(found.RequestSeen, id)
		}
	}
	found.Active++
	return found, nil
}

func (r *reservationRegistry) releaseStream(res *tunnelReservation) {
	if res == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if res.Active > 0 {
		res.Active--
	}
}

// workerGrantForTask returns the in-memory token for the local task executor.
func (r *reservationRegistry) workerGrantForTask(taskID string) (*workerGrant, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	grant, ok := r.grants[taskID]
	if !ok || !grant.ExpiresAt.After(time.Now()) {
		return nil, false
	}
	out := *grant
	out.Domains = append([]string(nil), grant.Domains...)
	out.CIDRs = append([]string(nil), grant.CIDRs...)
	return &out, true
}
