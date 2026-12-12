package postex

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Dispatcher claims queued WebShell actions and runs them. It is a thin loop
// around Service.ExecuteAction so the same revalidation code runs in tests and
// in production.
type Dispatcher struct {
	Service *Service
	Wake    chan struct{}

	once sync.Once
}

func NewDispatcher(s *Service) *Dispatcher {
	return &Dispatcher{Service: s, Wake: make(chan struct{}, 1)}
}

// Start runs the background loop once. The loop exits when ctx is cancelled.
func (d *Dispatcher) Start(ctx context.Context) {
	d.once.Do(func() { go d.run(ctx) })
}

// Notify wakes the dispatcher after a queued insert. It never blocks.
func (d *Dispatcher) Notify() {
	if d == nil || d.Wake == nil {
		return
	}
	select {
	case d.Wake <- struct{}{}:
	default:
	}
}

func (d *Dispatcher) run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := d.Drain(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("[access] dispatcher drain failed", "err", err)
		}
		if err := d.DrainC2Polls(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("[access] C2 poll failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-d.Wake:
		case <-ticker.C:
		}
	}
}

// DrainC2Polls claims due beacon polls and writes their result. A beacon
// enqueue never holds the dispatcher while it waits for the next check-in.
func (d *Dispatcher) DrainC2Polls(ctx context.Context) error {
	if d == nil || d.Service == nil {
		return nil
	}
	for {
		action, err := d.Service.DB.ClaimNextC2PollAction(ctx)
		if err != nil {
			return err
		}
		if action == nil {
			return nil
		}
		if err := d.Service.PollC2Action(ctx, action.ID); err != nil && ctx.Err() == nil {
			slog.Warn("[access] C2 poll action failed", "action_id", action.ID, "err", err)
		}
	}
}

// Drain executes every claimable action. It stops at the first claim miss.
func (d *Dispatcher) Drain(ctx context.Context) error {
	if d == nil || d.Service == nil {
		return nil
	}
	for {
		action, err := d.Service.DB.ClaimNextPostexAction(ctx)
		if err != nil {
			return err
		}
		if action == nil {
			return nil
		}
		if err := d.Service.ExecuteAction(ctx, action.ID); err != nil && ctx.Err() == nil {
			slog.Warn("[access] action failed", "action_id", action.ID, "err", err)
		}
	}
}
