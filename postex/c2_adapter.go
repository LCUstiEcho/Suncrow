package postex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// The panel-to-adapter protocol is newline-delimited JSON over a Unix socket.
// Credentials ride in the request and are never persisted by the adapter.
type adapterRequest struct {
	ID          string   `json:"id"`
	Op          string   `json:"op"`
	Target      C2Target `json:"target"`
	SessionKind string   `json:"session_kind,omitempty"`
	ExternalID  string   `json:"external_id,omitempty"`
	TargetOS    string   `json:"target_os,omitempty"`
	Spec        TaskSpec `json:"spec,omitempty"`
	TaskID      string   `json:"task_id,omitempty"`
	Kind        string   `json:"kind,omitempty"`
}

type adapterResponse struct {
	ID        string                  `json:"id"`
	OK        bool                    `json:"ok"`
	Error     string                  `json:"error,omitempty"`
	Health    C2Health                `json:"health,omitempty"`
	Sessions  []db.C2SessionSnapshot  `json:"sessions,omitempty"`
	Listeners []db.C2ListenerSnapshot `json:"listeners,omitempty"`
	Outcome   C2RunOutcome            `json:"outcome,omitempty"`
}

// SocketC2Adapter is the panel-side client. A missing socket is a
// configuration error, never a silent no-op.
type SocketC2Adapter struct {
	SocketPath string
	Timeout    time.Duration
	seq        atomic.Uint64
}

func NewSocketC2Adapter(path string) *SocketC2Adapter {
	return &SocketC2Adapter{SocketPath: strings.TrimSpace(path), Timeout: 45 * time.Second}
}

func (a *SocketC2Adapter) call(ctx context.Context, req adapterRequest) (*adapterResponse, error) {
	if a == nil || strings.TrimSpace(a.SocketPath) == "" {
		return nil, ErrC2NotConfigured
	}
	if req.ID == "" {
		req.ID = fmt.Sprintf("%d", a.seq.Add(1))
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", a.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("sliver adapter socket: %w", err)
	}
	defer conn.Close()
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return nil, fmt.Errorf("sliver adapter write: %w", err)
	}
	var resp adapterResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return nil, fmt.Errorf("sliver adapter read: %w", err)
	}
	if resp.ID != "" && resp.ID != req.ID {
		return nil, errors.New("sliver adapter response id mismatch")
	}
	if !resp.OK {
		if resp.Error == "" {
			resp.Error = "adapter failed"
		}
		return nil, errors.New(resp.Error)
	}
	return &resp, nil
}

func (a *SocketC2Adapter) Test(ctx context.Context, target C2Target) (C2Health, error) {
	resp, err := a.call(ctx, adapterRequest{Op: "test", Target: target})
	if err != nil {
		return C2Health{}, err
	}
	return resp.Health, nil
}

func (a *SocketC2Adapter) Sync(ctx context.Context, target C2Target) ([]db.C2SessionSnapshot, error) {
	resp, err := a.call(ctx, adapterRequest{Op: "sync", Target: target})
	if err != nil {
		return nil, err
	}
	return resp.Sessions, nil
}

func (a *SocketC2Adapter) SyncListeners(ctx context.Context, target C2Target) ([]db.C2ListenerSnapshot, error) {
	resp, err := a.call(ctx, adapterRequest{Op: "listeners", Target: target})
	if err != nil {
		return nil, err
	}
	return resp.Listeners, nil
}

func (a *SocketC2Adapter) Run(ctx context.Context, target C2Target, sessionKind, externalID, targetOS string, spec TaskSpec) (C2RunOutcome, error) {
	resp, err := a.call(ctx, adapterRequest{
		Op:          "run",
		Target:      target,
		SessionKind: sessionKind,
		ExternalID:  externalID,
		TargetOS:    targetOS,
		Spec:        spec,
	})
	if err != nil {
		return C2RunOutcome{}, err
	}
	return resp.Outcome, nil
}

func (a *SocketC2Adapter) Poll(ctx context.Context, target C2Target, sessionKind, externalID, taskID, kind string) (C2RunOutcome, error) {
	resp, err := a.call(ctx, adapterRequest{
		Op:          "poll",
		Target:      target,
		SessionKind: sessionKind,
		ExternalID:  externalID,
		TaskID:      taskID,
		Kind:        kind,
	})
	if err != nil {
		return C2RunOutcome{}, err
	}
	return resp.Outcome, nil
}

func (a *SocketC2Adapter) Cancel(ctx context.Context, target C2Target, sessionKind, externalID, taskID string) error {
	_, err := a.call(ctx, adapterRequest{
		Op:          "cancel",
		Target:      target,
		SessionKind: sessionKind,
		ExternalID:  externalID,
		TaskID:      taskID,
	})
	return err
}
