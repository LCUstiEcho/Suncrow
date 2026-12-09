package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/LCUstiEcho/suncrow/link"
)

const maxSnapshotChunkBytes = 48 << 10

// sendStateSnapshotLocked replaces an agent's incremental control state. The
// caller holds agentControlMu, so no normal control can be sequenced between
// the snapshot chunks. Chunks are persisted in the outbox like every other
// message; an interrupted send is either replayed or replaced by a fresh
// snapshot on the next connection.
func (s *Server) sendStateSnapshotLocked(
	linkSession *agentLinkSession, reason string,
) error {
	if linkSession == nil || linkSession.control == nil {
		return link.ErrProxyLinkOffline
	}
	reservations, workerReset, err := s.snapshotReservations(linkSession)
	if err != nil {
		return err
	}
	chunks, err := buildSnapshotChunks(reservations, workerReset)
	if err != nil {
		return err
	}
	linkSession.snapshotPending.Store(true)
	linkSession.snapshotEnd.Store(0)
	linkSession.writeMu.Lock()
	defer linkSession.writeMu.Unlock()
	for i, chunk := range chunks {
		entry, err := s.enqueueAgentControlLocked(
			linkSession.nodeID, link.ControlStateSnapshot,
			controlEnvelopeBuilder(link.ControlStateSnapshot, chunk),
		)
		if err != nil {
			linkSession.snapshotPending.Store(false)
			return err
		}
		if i == len(chunks)-1 {
			linkSession.snapshotEnd.Store(entry.Seq)
		}
		if err := writeRawControl(linkSession.control, entry.Payload); err != nil {
			linkSession.snapshotPending.Store(false)
			return fmt.Errorf("%w: write state snapshot: %v", link.ErrProxyLinkOffline, err)
		}
	}
	log.Printf(
		"[agent-link] node=%s state snapshot queued reason=%q chunks=%d reservations=%d",
		linkSession.nodeID, reason, len(chunks), len(reservations),
	)
	return nil
}

func (s *Server) snapshotReservations(
	linkSession *agentLinkSession,
) ([]link.EgressPrepare, bool, error) {
	if linkSession.executionMode == "worker" {
		// Plaintext egress tokens are deliberately never persisted, so a
		// worker cannot recover a grant after losing memory. Converge to an
		// empty grant set; the panel re-runs preflight for paused tasks.
		return nil, true, nil
	}
	if linkSession.executionMode != "tunnel" {
		return nil, false, fmt.Errorf(
			"state snapshot is not valid for execution mode %q", linkSession.executionMode,
		)
	}
	store := s.taskExecutionStore()
	if store == nil {
		return nil, false, errors.New("state snapshot: task execution store unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	records, err := store.ActiveReservationsForTunnel(ctx, linkSession.nodeID)
	if err != nil {
		return nil, false, fmt.Errorf("load tunnel reservations: %w", err)
	}
	out := make([]link.EgressPrepare, 0, len(records))
	for _, record := range records {
		if record.TokenHash == "" {
			continue
		}
		if record.CompanyID != linkSession.companyID {
			return nil, false, fmt.Errorf(
				"reservation %s belongs to company %d, agent is company %d",
				record.ReservationID, record.CompanyID, linkSession.companyID,
			)
		}
		out = append(out, link.EgressPrepare{
			Type: link.ControlEgressPrepare, RequestID: uuid.NewString(),
			ReservationID: record.ReservationID,
			TaskID:        strconv.FormatInt(record.TaskID, 10),
			CompanyID:     record.CompanyID,
			ScopeRevision: record.ScopeRevision,
			ScopeDomains:  append([]string(nil), record.Scope.Domains...),
			ScopeCIDRs:    append([]string(nil), record.Scope.CIDRs...),
			TokenHash:     record.TokenHash,
			ExpiresAt:     record.ExpiresAt,
			MaxStreams:    record.MaxStreams,
		})
	}
	return out, false, nil
}

// buildSnapshotChunks packs reservations into ordered chunks. The empty case
// still emits one chunk so a worker or tunnel can be told to clear state.
func buildSnapshotChunks(
	reservations []link.EgressPrepare, workerReset bool,
) ([]link.StateSnapshot, error) {
	snapshotID := uuid.NewString()
	generatedAt := time.Now().UTC()
	base := func() link.StateSnapshot {
		return link.StateSnapshot{
			Type: link.ControlStateSnapshot, SnapshotID: snapshotID,
			GeneratedAt: generatedAt, WorkerReset: workerReset,
		}
	}
	var chunks []link.StateSnapshot
	current := base()
	for _, reservation := range reservations {
		probeReservations := append(
			append([]link.EgressPrepare(nil), current.TunnelReservations...),
			reservation,
		)
		probe := current
		probe.TunnelReservations = probeReservations
		raw, err := json.Marshal(probe)
		if err != nil {
			return nil, err
		}
		if len(raw) > maxSnapshotChunkBytes {
			if len(current.TunnelReservations) == 0 {
				return nil, fmt.Errorf(
					"state snapshot reservation %s exceeds %d bytes",
					reservation.ReservationID, maxSnapshotChunkBytes,
				)
			}
			chunks = append(chunks, current)
			current = base()
			current.TunnelReservations = []link.EgressPrepare{reservation}
			raw, err = json.Marshal(current)
			if err != nil {
				return nil, err
			}
			if len(raw) > maxSnapshotChunkBytes {
				return nil, fmt.Errorf(
					"state snapshot reservation %s exceeds %d bytes",
					reservation.ReservationID, maxSnapshotChunkBytes,
				)
			}
			continue
		}
		current.TunnelReservations = probeReservations
	}
	chunks = append(chunks, current)
	if len(chunks) > 512 {
		return nil, fmt.Errorf("state snapshot needs %d chunks; maximum is 512", len(chunks))
	}
	for i := range chunks {
		chunks[i].ChunkIndex = i
		chunks[i].ChunkTotal = len(chunks)
		chunks[i].RequestID = uuid.NewString()
		raw, err := json.Marshal(chunks[i])
		if err != nil {
			return nil, err
		}
		if len(raw) > maxSnapshotChunkBytes {
			return nil, fmt.Errorf(
				"state snapshot chunk %d is %d bytes; maximum is %d",
				i, len(raw), maxSnapshotChunkBytes,
			)
		}
	}
	return chunks, nil
}
