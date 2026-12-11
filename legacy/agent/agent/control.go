package agent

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
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow-legacy-agent/egress"
	"github.com/LCUstiEcho/suncrow-legacy-agent/link"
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
	registry *reservationRegistry, writer *controlWriter,
	tracker *activeProxyRegistry, sequencer *controlSequencer,
) {
	if sequencer == nil {
		sequencer = &controlSequencer{}
	}
	var snapshot *snapshotAssembly
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && ctx.Err() == nil {
				log.Printf("[agent] control read: %v", err)
			}
			return
		}
		var envelope struct {
			V         int             `json:"v"`
			Seq       uint64          `json:"seq"`
			ID        string          `json:"id"`
			Type      string          `json:"type"`
			RequestID string          `json:"request_id"`
			Body      json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			log.Printf("[agent] invalid control message: %v", err)
			continue
		}
		payload := raw
		wrapped := len(envelope.Body) > 0
		if wrapped {
			payload = envelope.Body
			var body struct {
				RequestID string `json:"request_id"`
			}
			if err := json.Unmarshal(payload, &body); err != nil {
				log.Printf("[agent] invalid control body for seq=%d: %v", envelope.Seq, err)
				if envelope.Seq > 0 {
					if err := sequencer.commit(envelope.Seq); err != nil {
						log.Printf("[agent] persist rejected control seq %d: %v", envelope.Seq, err)
						return
					}
				}
				if err := writer.write(link.EgressAck{
					Type: link.ControlEgressAck, V: 1, Seq: envelope.Seq,
					ID: envelope.ID, Status: "rejected", Error: err.Error(),
					AppliedSeq: sequencer.Last(),
				}); err != nil {
					log.Printf("[agent] rejected ack write: %v", err)
					return
				}
				continue
			}
			envelope.RequestID = body.RequestID
		}
		if strings.TrimSpace(envelope.Type) == "" {
			log.Printf("[agent] control message has no type")
			if envelope.Seq > 0 {
				if err := sequencer.commit(envelope.Seq); err != nil {
					log.Printf("[agent] persist rejected control seq %d: %v", envelope.Seq, err)
					return
				}
			}
			if err := writer.write(link.EgressAck{
				Type: link.ControlEgressAck, V: 1, Seq: envelope.Seq,
				ID: envelope.ID, Status: "rejected", Error: "control message has no type",
				AppliedSeq: sequencer.Last(),
			}); err != nil {
				log.Printf("[agent] rejected ack write: %v", err)
				return
			}
			continue
		}
		if envelope.Type == link.ControlStateSnapshot {
			ack := link.EgressAck{
				Type: link.ControlEgressAck, V: 1, RequestID: envelope.RequestID,
				Seq: envelope.Seq, ID: envelope.ID, AppliedSeq: sequencer.Last(),
			}
			var msg link.StateSnapshot
			if err := json.Unmarshal(payload, &msg); err != nil {
				ack.Status = "rejected"
				ack.Error = fmt.Sprintf("invalid state_snapshot: %v", err)
			} else {
				if snapshot == nil {
					snapshot = &snapshotAssembly{}
				}
				done, err := snapshot.add(sequencer.Last(), envelope.Seq, msg)
				switch {
				case err != nil:
					ack.Status = "rejected"
					ack.Error = err.Error()
					snapshot = nil
				case !done:
					ack.Status = "applying"
				default:
					if err := applyStateSnapshot(identity, registry, tracker, msg); err != nil {
						ack.Status = "rejected"
						ack.Error = err.Error()
					} else if err := sequencer.commitResync(envelope.Seq); err != nil {
						log.Printf("[agent] persist state snapshot seq %d: %v", envelope.Seq, err)
						return
					} else {
						ack.Status = "applied"
						ack.AppliedSeq = sequencer.Last()
						log.Printf(
							"[agent] applied state snapshot %s chunks=%d reservations=%d",
							msg.SnapshotID, msg.ChunkTotal, len(msg.TunnelReservations),
						)
					}
					snapshot = nil
				}
			}
			if err := writer.write(ack); err != nil {
				log.Printf("[agent] state snapshot ack write: %v", err)
				return
			}
			continue
		}
		ack := link.EgressAck{
			Type: link.ControlEgressAck, RequestID: envelope.RequestID,
			Seq: envelope.Seq, ID: envelope.ID, AppliedSeq: sequencer.Last(),
		}
		if wrapped || envelope.Seq > 0 {
			ack.V = 1
		} else {
			// Talk to a panel that predates the outbox. It still matches
			// acknowledgements by the legacy type name.
			ack.Type = link.ControlEgressAckLegacy
		}
		if envelope.Seq > 0 {
			switch sequencer.accept(envelope.Seq) {
			case "duplicate":
				ack.Status = "duplicate"
				if err := writer.write(ack); err != nil {
					log.Printf("[agent] duplicate ack write: %v", err)
					return
				}
				continue
			case link.ControlOutOfOrder:
				ack.Status = link.ControlOutOfOrder
				ack.Error = fmt.Sprintf(
					"expected control seq %d, got %d", sequencer.Last()+1, envelope.Seq,
				)
				if err := writer.write(ack); err != nil {
					log.Printf("[agent] out-of-order ack write: %v", err)
					return
				}
				continue
			}
		}
		var handleErr error
		switch envelope.Type {
		case link.ControlEgressPrepare:
			if identity.ExecutionMode != "tunnel" {
				handleErr = errors.New("egress_prepare is only valid for tunnel agents")
				break
			}
			var msg link.EgressPrepare
			if err := json.Unmarshal(payload, &msg); err != nil {
				handleErr = err
				break
			}
			handleErr = registry.installTunnelReservation(msg, identity)
		case link.ControlEgressRelease:
			var msg link.EgressRelease
			if err := json.Unmarshal(payload, &msg); err != nil {
				handleErr = err
				break
			}
			registry.release(msg.ReservationID)
		case link.ControlEgressReservation:
			handleErr = errors.New("worker egress grants are not supported by the legacy build")
		case link.ControlScopeUpdate:
			var msg link.ScopeUpdate
			if err := json.Unmarshal(payload, &msg); err != nil {
				handleErr = err
				break
			}
			if identity.ExecutionMode == "tunnel" {
				if tracker == nil {
					handleErr = errors.New("scope_update requires an active stream tracker")
					break
				}
				outcome, err := registry.updateTunnelScope(msg, identity)
				if err != nil {
					handleErr = err
					break
				}
				ack.AppliedRevision = outcome.revision
				if !outcome.applied {
					ack.Status = "stale"
					break
				}
				policy, err := egress.NewEgressPolicy(msg.TaskID, msg.ScopeDomains, msg.ScopeCIDRs, nil)
				if err != nil {
					handleErr = fmt.Errorf("invalid scope_update policy: %w", err)
					break
				}
				ack.ClosedStreams = tracker.closeOutOfScope(msg.TaskID, policy)
				ack.Status = "applied"
				break
			}
			handleErr = fmt.Errorf("scope_update is not valid for execution mode %q", identity.ExecutionMode)
		default:
			handleErr = fmt.Errorf("unknown control message %q", envelope.Type)
		}
		if handleErr != nil {
			ack.Error = handleErr.Error()
			ack.Status = "rejected"
			log.Printf("[agent] %s rejected: %v", envelope.Type, handleErr)
		}
		if envelope.Seq > 0 {
			if err := sequencer.commit(envelope.Seq); err != nil {
				log.Printf("[agent] persist control seq %d: %v", envelope.Seq, err)
				return
			}
			ack.AppliedSeq = sequencer.Last()
		}
		if envelope.RequestID != "" || wrapped {
			if err := writer.write(ack); err != nil {
				log.Printf("[agent] ack write: %v", err)
				return
			}
		}
	}
}

// snapshotAssembly buffers ordered chunks until the final one arrives. The
// durable control sequence only advances when the whole snapshot applies, so a
// crash mid-assembly makes the panel replay from chunk zero.
type snapshotAssembly struct {
	id           string
	total        int
	next         int
	expectedSeq  uint64
	generatedAt  time.Time
	workerReset  bool
	reservations []link.EgressPrepare
}

func (a *snapshotAssembly) add(
	last, seq uint64, msg link.StateSnapshot,
) (bool, error) {
	if seq == 0 {
		return false, errors.New("state_snapshot requires a control sequence")
	}
	if strings.TrimSpace(msg.SnapshotID) == "" {
		return false, errors.New("state_snapshot snapshot_id is required")
	}
	if msg.ChunkTotal <= 0 || msg.ChunkTotal > 512 {
		return false, fmt.Errorf("state_snapshot chunk_total %d is invalid", msg.ChunkTotal)
	}
	if msg.ChunkIndex < 0 || msg.ChunkIndex >= msg.ChunkTotal {
		return false, fmt.Errorf(
			"state_snapshot chunk_index %d is outside 0..%d",
			msg.ChunkIndex, msg.ChunkTotal-1,
		)
	}
	switch {
	case a.id == "" || (a.id != msg.SnapshotID && msg.ChunkIndex == 0):
		if msg.ChunkIndex != 0 {
			return false, errors.New("state_snapshot started without chunk zero")
		}
		if seq <= last {
			return false, fmt.Errorf("state_snapshot seq %d is not newer than %d", seq, last)
		}
		if a.id != "" {
			log.Printf("[agent] discarding incomplete state snapshot %s", a.id)
		}
		*a = snapshotAssembly{
			id: msg.SnapshotID, total: msg.ChunkTotal, expectedSeq: seq + 1,
			generatedAt: msg.GeneratedAt, workerReset: msg.WorkerReset,
		}
	case a.id != msg.SnapshotID:
		return false, errors.New("state_snapshot does not match the assembly in progress")
	case msg.ChunkTotal != a.total:
		return false, errors.New("state_snapshot chunk_total changed mid-stream")
	case msg.ChunkIndex < a.next:
		return false, nil
	case msg.ChunkIndex > a.next:
		return false, fmt.Errorf(
			"state_snapshot chunk %d arrived before chunk %d", msg.ChunkIndex, a.next,
		)
	case seq != a.expectedSeq:
		return false, fmt.Errorf(
			"state_snapshot chunk %d has seq %d, expected %d",
			msg.ChunkIndex, seq, a.expectedSeq,
		)
	}
	if msg.WorkerReset != a.workerReset {
		return false, errors.New("state_snapshot worker_reset changed mid-stream")
	}
	a.reservations = append(a.reservations, msg.TunnelReservations...)
	a.next++
	a.expectedSeq = seq + 1
	return a.next == a.total, nil
}

func applyStateSnapshot(
	identity *Identity, registry *reservationRegistry,
	tracker *activeProxyRegistry, msg link.StateSnapshot,
) error {
	switch identity.ExecutionMode {
	case "tunnel":
		policies, err := registry.applyTunnelSnapshot(msg.TunnelReservations, identity)
		if err != nil {
			return err
		}
		if tracker != nil {
			tracker.reconcile(policies)
		}
		return nil
	default:
		return fmt.Errorf("state_snapshot is not valid for execution mode %q", identity.ExecutionMode)
	}
}

type scopeUpdateOutcome struct {
	revision int64
	applied  bool
}

func validateScopeUpdate(msg link.ScopeUpdate, identity *Identity) error {
	if strings.TrimSpace(msg.TaskID) == "" {
		return errors.New("scope_update task_id is required")
	}
	if msg.CompanyID != identity.CompanyID {
		return errors.New("scope_update company does not match the agent company")
	}
	if msg.ScopeRevision <= 0 {
		return errors.New("scope_update revision is invalid")
	}
	if len(msg.ScopeDomains) == 0 && len(msg.ScopeCIDRs) == 0 {
		return errors.New("scope_update scope is empty")
	}
	return nil
}

func sameScope(domains, cidrs, otherDomains, otherCIDRs []string) bool {
	return stringSetsEqual(domains, otherDomains) && stringSetsEqual(cidrs, otherCIDRs)
}

func stringSetsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	left := append([]string(nil), a...)
	right := append([]string(nil), b...)
	sort.Strings(left)
	sort.Strings(right)
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

// updateTunnelScope applies one scope revision to every tunnel reservation for
// the task. Revisions are monotonic: an older message is reported as stale and
// never rewinds policy.
func (r *reservationRegistry) updateTunnelScope(
	msg link.ScopeUpdate, identity *Identity,
) (scopeUpdateOutcome, error) {
	if err := validateScopeUpdate(msg, identity); err != nil {
		return scopeUpdateOutcome{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var (
		out     scopeUpdateOutcome
		matched bool
	)
	for _, res := range r.tunnels {
		if res.TaskID != msg.TaskID {
			continue
		}
		matched = true
		if res.Revision > msg.ScopeRevision {
			if res.Revision > out.revision {
				out.revision = res.Revision
			}
			continue
		}
		if res.Revision == msg.ScopeRevision {
			if !sameScope(res.Domains, res.CIDRs, msg.ScopeDomains, msg.ScopeCIDRs) {
				return scopeUpdateOutcome{}, errors.New("scope_update revision is already installed with different scope")
			}
			out.revision = res.Revision
			out.applied = true
			continue
		}
		res.Revision = msg.ScopeRevision
		res.Domains = append([]string(nil), msg.ScopeDomains...)
		res.CIDRs = append([]string(nil), msg.ScopeCIDRs...)
		out.revision = res.Revision
		out.applied = true
	}
	if !matched {
		return scopeUpdateOutcome{}, errors.New("task has no installed tunnel reservation")
	}
	return out, nil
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

// reservationRegistry holds tunnel reservations for the lifetime of one link
// session. The agent only ever receives token hashes, never task tokens.
type reservationRegistry struct {
	mu      sync.Mutex
	tunnels map[string]*tunnelReservation
}

func newReservationRegistry() *reservationRegistry {
	return &reservationRegistry{
		tunnels: map[string]*tunnelReservation{},
	}
}

func newTunnelReservation(
	msg link.EgressPrepare, identity *Identity, now time.Time,
) (*tunnelReservation, error) {
	if strings.TrimSpace(msg.ReservationID) == "" || strings.TrimSpace(msg.TaskID) == "" {
		return nil, errors.New("reservation_id and task_id are required")
	}
	if msg.CompanyID != identity.CompanyID {
		return nil, errors.New("reservation company does not match the agent company")
	}
	if msg.ScopeRevision <= 0 || !msg.ExpiresAt.After(now) {
		return nil, errors.New("reservation revision or expiry is invalid")
	}
	tokenHash := strings.ToLower(strings.TrimSpace(msg.TokenHash))
	if len(tokenHash) != 64 {
		return nil, errors.New("reservation token hash is invalid")
	}
	if _, err := hex.DecodeString(tokenHash); err != nil {
		return nil, errors.New("reservation token hash is invalid")
	}
	if len(msg.ScopeDomains) == 0 && len(msg.ScopeCIDRs) == 0 {
		return nil, errors.New("reservation scope is empty")
	}
	maxStreams := msg.MaxStreams
	if maxStreams <= 0 {
		maxStreams = 16
	}
	if maxStreams > 64 {
		return nil, errors.New("reservation max_streams must be between 1 and 64")
	}
	return &tunnelReservation{
		ID: msg.ReservationID, TaskID: msg.TaskID, CompanyID: msg.CompanyID,
		Revision: msg.ScopeRevision, TokenHash: tokenHash,
		Domains:   append([]string(nil), msg.ScopeDomains...),
		CIDRs:     append([]string(nil), msg.ScopeCIDRs...),
		ExpiresAt: msg.ExpiresAt, MaxStreams: maxStreams,
		RequestSeen: map[string]time.Time{},
	}, nil
}

func (r *reservationRegistry) installTunnelReservation(msg link.EgressPrepare, identity *Identity) error {
	next, err := newTunnelReservation(msg, identity, time.Now())
	if err != nil {
		return err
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
			existing.TokenHash == next.TokenHash &&
			stringSetsEqual(existing.Domains, msg.ScopeDomains) &&
			stringSetsEqual(existing.CIDRs, msg.ScopeCIDRs) {
			return nil
		}
		if existing.Revision == msg.ScopeRevision {
			return errors.New("reservation revision is already installed with different content")
		}
		next.Active = existing.Active
		next.RequestSeen = existing.RequestSeen
	}
	r.tunnels[msg.ReservationID] = next
	return nil
}

// applyTunnelSnapshot atomically replaces the tunnel reservation map. Existing
// streams keep their slot accounting when the reservation id survives; removed
// tasks are returned as an absent policy so the caller can close them.
func (r *reservationRegistry) applyTunnelSnapshot(
	msgs []link.EgressPrepare, identity *Identity,
) (map[string]*egress.EgressPolicy, error) {
	now := time.Now()
	next := make(map[string]*tunnelReservation, len(msgs))
	policies := make(map[string]*egress.EgressPolicy)
	revisions := make(map[string]int64)
	for _, msg := range msgs {
		res, err := newTunnelReservation(msg, identity, now)
		if err != nil {
			return nil, fmt.Errorf("snapshot reservation %s: %w", msg.ReservationID, err)
		}
		if _, exists := next[res.ID]; exists {
			return nil, fmt.Errorf("snapshot has duplicate reservation %s", res.ID)
		}
		next[res.ID] = res
		if previous, ok := revisions[res.TaskID]; ok && previous > res.Revision {
			continue
		}
		policy, err := egress.NewEgressPolicy(res.TaskID, res.Domains, res.CIDRs, nil)
		if err != nil {
			return nil, fmt.Errorf("snapshot reservation %s policy: %w", res.ID, err)
		}
		policies[res.TaskID] = policy
		revisions[res.TaskID] = res.Revision
	}
	r.mu.Lock()
	for id, res := range next {
		if existing := r.tunnels[id]; existing != nil {
			res.Active = existing.Active
			res.RequestSeen = existing.RequestSeen
		}
	}
	r.tunnels = next
	r.mu.Unlock()
	return policies, nil
}

func (r *reservationRegistry) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tunnels = map[string]*tunnelReservation{}
}

func (r *reservationRegistry) release(reservationID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tunnels, reservationID)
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
