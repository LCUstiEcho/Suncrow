package intercept

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// Request creates an approval card without blocking. Access actions use this:
// the HTTP request returns 202 with awaiting_approval and the DB reconciler
// advances the action after a human decides. It is also the non-blocking
// primitive HandleAsk could be layered on later; HandleAsk keeps its in-process
// waiter for chat/agent runs.
func (i *Interceptor) Request(ctx context.Context, convID int64, dec Decision, toolName string, input []byte, ttl time.Duration) (int64, error) {
	if i == nil || i.db == nil {
		return 0, fmt.Errorf("approval store is not configured")
	}
	taskID, agentName := taskInfoFromCtx(ctx)
	if agentName == "" {
		agentName = "suncrow-access"
	}
	audit := auditFor(ctx, dec, input, "pending")
	pendingID, expiresAt, err := i.db.CreateInterceptPendingTTL(ctx, convID, taskID, agentName, toolName, input, dec.Message, ttl, audit)
	if err != nil {
		if limit, ok := pendingLimitReason(err); ok {
			i.notePendingLimit(ctx, taskID, agentName, limit)
		}
		return 0, err
	}
	detail, _ := json.Marshal(map[string]any{
		"pending_id": pendingID,
		"tool":       toolName,
		"expires_at": expiresAt,
	})
	activity := db.Activity{
		Kind:    "access_approval_request",
		Summary: fmt.Sprintf("%s requires approval (#%d)", toolName, pendingID),
		Detail:  string(detail),
	}
	if convID != 0 {
		_, _ = i.db.AppendConvActivity(convID, activity)
	} else if emit := taskEmitFromCtx(ctx); emit != nil {
		emit(activity)
	}
	return pendingID, nil
}
