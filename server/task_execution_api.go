package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/link"
)

func (s *Server) taskExecutionStore() *db.TaskExecutionStore {
	if s.m.pg == nil {
		return nil
	}
	return s.m.pg.TaskExecution()
}

func writeTaskExecutionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrTaskExecutionNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrTaskExecutionInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrTaskExecutionForbidden):
		writeErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, db.ErrTaskExecutionNotReady):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrEgressReservation), errors.Is(err, db.ErrEgressCapacity):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, link.ErrProxyLinkOffline):
		writeErr(w, http.StatusConflict, "bound proxy agent link is offline")
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func taskIDFromPath(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, db.ErrTaskExecutionInvalid
	}
	return id, nil
}

func (s *Server) taskExecutionGet(w http.ResponseWriter, r *http.Request) {
	store := s.taskExecutionStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	taskID, err := taskIDFromPath(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid task id")
		return
	}
	binding, err := store.GetBinding(r.Context(), taskID)
	if err != nil {
		writeTaskExecutionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, binding)
}

// taskExecutionPreflight is the only way to create a task egress reservation.
// It binds a worker and a tunnel from the same company, freezes the current
// approved scope, then installs the reservation on both live links before
// returning the one-time egress token.
func (s *Server) taskExecutionPreflight(w http.ResponseWriter, r *http.Request) {
	store := s.taskExecutionStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	taskID, err := taskIDFromPath(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid task id")
		return
	}
	var req db.TaskPreflightRequest
	if r.Body != nil && r.ContentLength != 0 {
		if !decodeProxyBody(w, r, &req) {
			return
		}
	}
	if req.LocalWorker {
		if s.sandboxMode != "required" || s.localSandbox == nil {
			writeErr(w, http.StatusConflict, "panel-local worker is not configured")
			return
		}
		if err := s.localEgress.ready(); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		hctx, hcancel := context.WithTimeout(r.Context(), 5*time.Second)
		h, herr := s.localSandbox.Health(hctx)
		hcancel()
		if herr != nil || !h.OK || !h.Docker {
			writeErr(w, http.StatusConflict, "panel-local worker is unavailable")
			return
		}
	}
	result, err := store.Preflight(r.Context(), taskID, req, s.approver(r))
	if err != nil {
		writeTaskExecutionError(w, err)
		return
	}
	if err := s.installEgressReservation(r.Context(), result); err != nil {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = store.Release(releaseCtx, taskID, s.approver(r), "preflight control install failed")
		cancel()
		writeTaskExecutionError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) installEgressReservation(
	ctx context.Context, result *db.TaskPreflightResult,
) error {
	if result == nil || result.Binding.Reservation == nil {
		return fmt.Errorf("%w: reservation was not created", db.ErrEgressReservation)
	}
	res := result.Binding.Reservation
	taskID := strconv.FormatInt(result.Binding.TaskID, 10)
	prepareID := uuid.NewString()
	prepare := link.EgressPrepare{
		Type: link.ControlEgressPrepare, RequestID: prepareID,
		ReservationID: res.ReservationID, TaskID: taskID,
		CompanyID: res.CompanyID, ScopeRevision: res.ScopeRevision,
		ScopeDomains: res.Scope.Domains, ScopeCIDRs: res.Scope.CIDRs,
		TokenHash: link.TokenHash(result.EgressToken), ExpiresAt: res.ExpiresAt,
		MaxStreams: res.MaxStreams,
	}
	tunnelCtx, tunnelCancel := context.WithTimeout(ctx, 5*time.Second)
	_, err := s.sendAgentControlWait(tunnelCtx, result.Tunnel.ID, prepareID, prepare)
	tunnelCancel()
	if err != nil {
		// A timed-out ack can still mean the tunnel installed the reservation.
		// Best-effort release so it does not keep an orphan until expiry.
		_ = s.sendAgentControl(result.Tunnel.ID, "", link.EgressRelease{
			Type: link.ControlEgressRelease, RequestID: uuid.NewString(),
			ReservationID: res.ReservationID, TaskID: taskID,
			Reason: "tunnel grant failed",
		})
		return fmt.Errorf("install reservation on tunnel: %w", err)
	}
	grantID := uuid.NewString()
	if result.Worker.ID == "" {
		if err := s.localEgress.register(
			result.Binding.TaskID, res.ReservationID, result.EgressToken, res.ExpiresAt,
		); err != nil {
			_ = s.sendAgentControl(result.Tunnel.ID, "", link.EgressRelease{
				Type: link.ControlEgressRelease, RequestID: uuid.NewString(),
				ReservationID: res.ReservationID, TaskID: taskID,
				Reason: "panel-local front door registration failed",
			})
			return fmt.Errorf("register panel-local egress: %w", err)
		}
		return nil
	}
	grant := link.EgressReservation{
		Type: link.ControlEgressReservation, RequestID: grantID,
		ReservationID: res.ReservationID, TaskID: taskID,
		CompanyID: res.CompanyID, ScopeRevision: res.ScopeRevision,
		Token: result.EgressToken, ExpiresAt: res.ExpiresAt,
		ScopeDomains: res.Scope.Domains, ScopeCIDRs: res.Scope.CIDRs,
	}
	workerCtx, workerCancel := context.WithTimeout(ctx, 5*time.Second)
	ack, err := s.sendAgentControlWait(workerCtx, result.Worker.ID, grantID, grant)
	workerCancel()
	if err != nil {
		release := link.EgressRelease{
			Type: link.ControlEgressRelease, RequestID: uuid.NewString(),
			ReservationID: res.ReservationID, TaskID: taskID,
			Reason: "worker grant failed",
		}
		// The worker may have installed the grant and opened the bridge just
		// after the panel's ack deadline. Release both sides so a late install
		// cannot leave an orphan listener behind.
		_ = s.sendAgentControl(result.Worker.ID, "", release)
		_ = s.sendAgentControl(result.Tunnel.ID, "", release)
		return fmt.Errorf("install reservation on worker: %w", err)
	}
	if ack.ProxyURL == "" {
		release := link.EgressRelease{
			Type: link.ControlEgressRelease, RequestID: uuid.NewString(),
			ReservationID: res.ReservationID, TaskID: taskID,
			Reason: "worker did not return a bridge endpoint",
		}
		_ = s.sendAgentControl(result.Worker.ID, "", release)
		_ = s.sendAgentControl(result.Tunnel.ID, "", release)
		return fmt.Errorf("install reservation on worker: %w", db.ErrEgressReservation)
	}
	if err := s.taskExecutionStore().SetWorkerBridge(
		ctx, res.ReservationID, ack.ProxyURL, ack.Socks5URL,
	); err != nil {
		release := link.EgressRelease{
			Type: link.ControlEgressRelease, RequestID: uuid.NewString(),
			ReservationID: res.ReservationID, TaskID: taskID,
			Reason: "worker bridge endpoint could not be persisted",
		}
		_ = s.sendAgentControl(result.Worker.ID, "", release)
		_ = s.sendAgentControl(result.Tunnel.ID, "", release)
		return fmt.Errorf("persist worker bridge: %w", err)
	}
	res.WorkerProxyURL = ack.ProxyURL
	res.WorkerSocks5URL = ack.Socks5URL
	return nil
}

func (s *Server) taskExecutionRelease(w http.ResponseWriter, r *http.Request) {
	store := s.taskExecutionStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	taskID, err := taskIDFromPath(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid task id")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if !decodeProxyBody(w, r, &body) {
			return
		}
	}
	binding, err := store.GetBinding(r.Context(), taskID)
	if err == nil && binding.Reservation != nil {
		taskIDStr := strconv.FormatInt(taskID, 10)
		release := link.EgressRelease{
			Type: link.ControlEgressRelease, RequestID: uuid.NewString(),
			ReservationID: binding.Reservation.ReservationID, TaskID: taskIDStr,
			Reason: body.Reason,
		}
		if binding.WorkerID != "" {
			_ = s.sendAgentControl(binding.WorkerID, "", release)
		}
		if binding.TunnelID != "" {
			_ = s.sendAgentControl(binding.TunnelID, "", release)
		}
	}
	if err := store.Release(r.Context(), taskID, s.approver(r), body.Reason); err != nil {
		writeTaskExecutionError(w, err)
		return
	}
	s.localEgress.unregister(taskID, "")
	writeJSON(w, http.StatusOK, map[string]any{"released": true})
}

// reinstallTunnelReservations replays active reservations after a tunnel
// reconnects. Token hashes and scope are sufficient for the tunnel; the
// plaintext token is only needed by the worker.
func (s *Server) reinstallTunnelReservations(tunnelID string) {
	store := s.taskExecutionStore()
	if store == nil {
		return
	}
	loadCtx, loadCancel := context.WithTimeout(context.Background(), 10*time.Second)
	records, err := store.ActiveReservationsForTunnel(loadCtx, tunnelID)
	loadCancel()
	if err != nil {
		log.Printf("[agent-link] tunnel=%s reservation reinstall: %v", tunnelID, err)
		return
	}
	for _, record := range records {
		if record.WorkerID == "" || record.TokenHash == "" {
			continue
		}
		requestID := uuid.NewString()
		msg := link.EgressPrepare{
			Type: link.ControlEgressPrepare, RequestID: requestID,
			ReservationID: record.ReservationID,
			TaskID:        strconv.FormatInt(record.TaskID, 10),
			CompanyID:     record.CompanyID, ScopeRevision: record.ScopeRevision,
			ScopeDomains: record.Scope.Domains, ScopeCIDRs: record.Scope.CIDRs,
			TokenHash: record.TokenHash, ExpiresAt: record.ExpiresAt,
			MaxStreams: record.MaxStreams,
		}
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := s.sendAgentControlWait(waitCtx, tunnelID, requestID, msg)
		waitCancel()
		if err != nil {
			log.Printf("[agent-link] tunnel=%s reinstall reservation=%s: %v",
				tunnelID, record.ReservationID, err)
		}
	}
}
