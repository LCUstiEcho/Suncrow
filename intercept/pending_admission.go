package intercept

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func (i *Interceptor) notePendingLimit(ctx context.Context, taskID, agentName string, limit *db.PendingLimitError) {
	if i == nil || i.db == nil || limit == nil {
		return
	}
	key := limit.Kind + "\x00" + limit.Scope
	now := time.Now()
	i.limitWarnMu.Lock()
	if i.limitWarn == nil {
		i.limitWarn = map[string]time.Time{}
	}
	if until, ok := i.limitWarn[key]; ok && now.Before(until) {
		i.limitWarnMu.Unlock()
		return
	}
	i.limitWarn[key] = now.Add(time.Minute)
	for k, until := range i.limitWarn {
		if !now.Before(until) {
			delete(i.limitWarn, k)
		}
	}
	i.limitWarnMu.Unlock()

	_ = i.db.RecordGuardrailLimitEvent(context.Background(), limit.Kind, limit.Scope, limit.Current, limit.Limit)
	detail, _ := json.Marshal(map[string]any{
		"kind": limit.Kind, "scope": limit.Scope, "current": limit.Current, "limit": limit.Limit,
	})
	activity := db.Activity{
		Kind:    "guardrail_limit",
		Summary: fmt.Sprintf("approval queue protection blocked a request: %s", limit.Kind),
		Detail:  string(detail),
	}
	convID := ConvIDFromContext(ctx)
	if convID != 0 {
		_, _ = i.db.AppendConvActivity(convID, activity)
	} else if emit := taskEmitFromCtx(ctx); emit != nil {
		emit(activity)
	}
}

// HandleAskDetailed is HandleAsk with a safe operator-facing failure reason.
// The second value is empty when the request was simply denied or cancelled,
// so existing callers keep their generic wording.
func (i *Interceptor) HandleAskDetailed(ctx context.Context, convID int64, dec Decision, toolName string, input []byte) (bool, string) {
	return i.handleAsk(ctx, convID, dec, toolName, input)
}

// HandleAsk preserves the original boolean API for existing callers and tests.
func (i *Interceptor) HandleAsk(ctx context.Context, convID int64, dec Decision, toolName string, input []byte) bool {
	allowed, _ := i.HandleAskDetailed(ctx, convID, dec, toolName, input)
	return allowed
}

func pendingLimitReason(err error) (*db.PendingLimitError, bool) {
	var limit *db.PendingLimitError
	ok := errors.As(err, &limit)
	return limit, ok
}
