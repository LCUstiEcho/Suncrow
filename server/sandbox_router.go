package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/link"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

// routingSandboxClient keeps the panel-local runner as the fallback and routes
// a task to its bound remote worker when preflight installed one. The worker's
// runner HTTP API is carried inside the authenticated link, not exposed on a
// second TCP port.
type routingSandboxClient struct {
	s      *Server
	local  SandboxClient
	mu     sync.Mutex
	remote map[string]*sandbox.Client
}

func newRoutingSandboxClient(s *Server, local SandboxClient) SandboxClient {
	if s == nil || local == nil {
		return local
	}
	return &routingSandboxClient{s: s, local: local, remote: map[string]*sandbox.Client{}}
}

func (r *routingSandboxClient) Health(ctx context.Context) (sandbox.HealthResponse, error) {
	var localErr error
	if r.local != nil {
		h, err := r.local.Health(ctx)
		if err == nil && h.OK {
			return h, nil
		}
		localErr = err
	}
	for _, workerID := range r.s.onlineWorkerIDs() {
		client, err := r.workerClient(workerID)
		if err != nil {
			continue
		}
		h, err := client.Health(ctx)
		if err == nil && h.OK {
			return h, nil
		}
	}
	if localErr != nil {
		return sandbox.HealthResponse{}, localErr
	}
	return sandbox.HealthResponse{}, fmt.Errorf("%w: no healthy runner or worker", sandbox.ErrRunnerUnavailable)
}

func (r *routingSandboxClient) Exec(
	ctx context.Context, taskID string, req sandbox.ExecRequest,
) (sandbox.ExecResponse, error) {
	route, err := r.route(ctx, taskID)
	if err != nil {
		return sandbox.ExecResponse{}, err
	}
	if route.WorkerID != "" {
		if route.State == "paused_runner_offline" {
			return sandbox.ExecResponse{}, fmt.Errorf("%w: task worker is offline", sandbox.ErrRunnerUnavailable)
		}
		if route.Reservation == nil {
			return sandbox.ExecResponse{}, sandbox.ErrEgressReservation
		}
		req.EgressProxyURL = route.Reservation.WorkerProxyURL
		req.EgressSocks5URL = route.Reservation.WorkerSocks5URL
		req.EgressBridgeAuth = true
		if req.EgressProxyURL == "" {
			return sandbox.ExecResponse{}, sandbox.ErrEgressReservation
		}
		client, err := r.workerClient(route.WorkerID)
		if err != nil {
			return sandbox.ExecResponse{}, err
		}
		return client.Exec(ctx, taskID, req)
	}
	if route.State == "paused_runner_offline" {
		return sandbox.ExecResponse{}, fmt.Errorf("%w: task tunnel is offline", sandbox.ErrRunnerUnavailable)
	}
	if route.Reservation != nil {
		id, err := strconv.ParseInt(strings.TrimSpace(taskID), 10, 64)
		if err != nil || id <= 0 {
			return sandbox.ExecResponse{}, db.ErrTaskExecutionInvalid
		}
		proxyURL, socksURL, upstreamNet, err := r.s.localEgress.URLs(id)
		if err != nil {
			return sandbox.ExecResponse{}, sandbox.ErrEgressReservation
		}
		req.EgressProxyURL = proxyURL
		req.EgressSocks5URL = socksURL
		req.EgressUpstreamNet = upstreamNet
	} else if route.State != "" && route.State != "unbound" {
		// A local-worker task that was bound but no longer has a live
		// reservation must not silently fall back to the panel's direct
		// network. Only an explicitly unbound task uses the legacy local path.
		return sandbox.ExecResponse{}, fmt.Errorf(
			"%w: task has no active egress reservation; run preflight again",
			sandbox.ErrEgressReservation,
		)
	}
	if r.local == nil {
		return sandbox.ExecResponse{}, fmt.Errorf("%w: local runner is not configured", sandbox.ErrRunnerUnavailable)
	}
	return r.local.Exec(ctx, taskID, req)
}

func (r *routingSandboxClient) Kill(ctx context.Context, taskID string) (sandbox.KillResponse, error) {
	route, err := r.route(ctx, taskID)
	if err != nil {
		if r.local == nil {
			return sandbox.KillResponse{}, err
		}
		return r.local.Kill(ctx, taskID)
	}
	if route.WorkerID != "" {
		client, err := r.workerClient(route.WorkerID)
		if err != nil {
			return sandbox.KillResponse{}, err
		}
		return client.Kill(ctx, taskID)
	}
	if r.local == nil {
		return sandbox.KillResponse{}, fmt.Errorf("%w: local runner is not configured", sandbox.ErrRunnerUnavailable)
	}
	return r.local.Kill(ctx, taskID)
}

func (r *routingSandboxClient) Delete(ctx context.Context, taskID string) (sandbox.DeleteResponse, error) {
	route, err := r.route(ctx, taskID)
	if err != nil {
		if r.local == nil {
			return sandbox.DeleteResponse{}, err
		}
		return r.local.Delete(ctx, taskID)
	}
	if route.WorkerID != "" {
		client, err := r.workerClient(route.WorkerID)
		if err != nil {
			return sandbox.DeleteResponse{}, err
		}
		return client.Delete(ctx, taskID)
	}
	if r.local == nil {
		return sandbox.DeleteResponse{}, fmt.Errorf("%w: local runner is not configured", sandbox.ErrRunnerUnavailable)
	}
	return r.local.Delete(ctx, taskID)
}

// TaskFS returns the remote worker's task workspace client. A panel-local task
// returns (nil, nil); its file tools keep using the panel filesystem.
func (r *routingSandboxClient) TaskFS(ctx context.Context, taskID string) (sandbox.TaskFS, error) {
	route, err := r.route(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if route.WorkerID == "" {
		return nil, nil
	}
	client, err := r.workerClient(route.WorkerID)
	if err != nil {
		return nil, err
	}
	return client.TaskFS(taskID), nil
}

func (r *routingSandboxClient) route(ctx context.Context, taskID string) (*db.TaskExecutionRoute, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(taskID), 10, 64)
	if err != nil || id <= 0 {
		return nil, db.ErrTaskExecutionInvalid
	}
	return r.s.taskExecutionStore().ExecutionRoute(ctx, id)
}

func (r *routingSandboxClient) workerClient(workerID string) (*sandbox.Client, error) {
	if r.s.agentLinkFor(workerID) == nil {
		return nil, fmt.Errorf("%w: worker=%s", link.ErrProxyLinkOffline, workerID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if client := r.remote[workerID]; client != nil {
		return client, nil
	}
	tr := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return r.s.openAgentHTTPStream(ctx, workerID)
		},
	}
	client := sandbox.NewClientWithTransport("http://worker", sandbox.LinkRunnerToken, tr)
	r.remote[workerID] = client
	return client, nil
}

func (s *Server) onlineWorkerIDs() []string {
	s.agentLinksMu.Lock()
	defer s.agentLinksMu.Unlock()
	ids := make([]string, 0, len(s.agentLinks))
	for id, session := range s.agentLinks {
		if session == nil || session.session == nil || session.executionMode != "worker" {
			continue
		}
		if session.session.IsClosed() {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func (s *Server) openAgentHTTPStream(ctx context.Context, nodeID string) (net.Conn, error) {
	session := s.agentLinkFor(nodeID)
	if session == nil || session.session == nil {
		return nil, fmt.Errorf("%w: worker=%s", link.ErrProxyLinkOffline, nodeID)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stream, err := session.session.OpenStream()
	if err != nil {
		return nil, fmt.Errorf("%w: open worker stream: %v", link.ErrProxyLinkOffline, err)
	}
	_ = stream.SetWriteDeadline(time.Now().Add(link.DefaultHandshakeTimeout))
	err = link.WriteStreamHeader(stream, link.StreamKindHTTP, map[string]any{"v": 1})
	_ = stream.SetWriteDeadline(time.Time{})
	if err != nil {
		_ = stream.Close()
		return nil, fmt.Errorf("write worker stream header: %w", err)
	}
	return stream, nil
}

var _ SandboxClient = (*routingSandboxClient)(nil)
var _ TaskFSProvider = (*routingSandboxClient)(nil)
