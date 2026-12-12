package postex

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

func approvalTTL(risk RiskAssessment) time.Duration {
	if risk.Tier == "L5" {
		return 5 * time.Minute
	}
	return 15 * time.Minute
}

// applyApproval turns an action inserted as awaiting_approval into a real
// intercept card. A failure denies the action instead of leaving it stranded.
func (s *Service) applyApproval(ctx context.Context, action *db.PostexAction, risk RiskAssessment, toolName, summary string) error {
	if action == nil || action.Status != "awaiting_approval" {
		return nil
	}
	if s.Interceptor == nil {
		_ = s.DB.DenyPostexAction(ctx, action.ID, "approval service is not configured")
		return errors.New("approval service is not configured")
	}
	input := map[string]any{
		"requester":     action.ActorID,
		"action_id":     action.ID,
		"session_id":    action.SessionID,
		"task_id":       action.TaskID,
		"task_name":     action.TaskName,
		"company_id":    action.CompanyID,
		"asset_id":      action.AssetID,
		"asset_label":   action.AssetLabel,
		"target_host":   action.TargetHost,
		"target_port":   action.TargetPort,
		"network_path":  action.NetworkPath,
		"action":        action.Action,
		"risk_tier":     risk.Tier,
		"risk_reason":   risk.Reason,
		"command":       action.Command,
		"summary":       summary,
		"request":       action.Request,
		"approval_l5":   risk.Tier == "L5",
		"created_at":    action.CreatedAt,
		"expires_after": approvalTTL(risk).String(),
	}
	raw, err := json.Marshal(input)
	if err != nil {
		_ = s.DB.DenyPostexAction(ctx, action.ID, "approval payload could not be encoded")
		return err
	}
	taskID := ""
	if action.TaskID != nil {
		taskID = strconv.FormatInt(*action.TaskID, 10)
	}
	actx := intercept.WithTaskContext(ctx, taskID, "suncrow-access", nil)
	dec := intercept.Decision{Action: "ask", Message: risk.Reason}
	pendingID, err := s.Interceptor.Request(actx, 0, dec, toolName, raw, approvalTTL(risk))
	if err != nil {
		_ = s.DB.DenyPostexAction(ctx, action.ID, "approval could not be requested")
		return err
	}
	expiresAt := time.Now().Add(approvalTTL(risk))
	if err := s.DB.BindPostexApproval(ctx, action.ID, pendingID, expiresAt); err != nil {
		_ = s.DB.DenyPostexAction(ctx, action.ID, "approval could not be linked")
		return err
	}
	return nil
}
