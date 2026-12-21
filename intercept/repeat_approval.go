package intercept

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	settingRepeatApprovalTTL = "intercept_repeat_approval_ttl_seconds"
	// MaxRepeatApprovalTTLSeconds caps a task/conv-scoped repeat grant.
	MaxRepeatApprovalTTLSeconds = 30 * 24 * 60 * 60
	// maxRepeatApprovalEntries bounds process memory when long TTLs are used.
	// Evicting the earliest expiry only falls back to manual approval.
	maxRepeatApprovalEntries = 10000
)

// AutoTuningConfig is the operator-visible configuration for safe approval
// convergence. Zero disables repeat grants.
type AutoTuningConfig struct {
	RepeatApprovalTTLSeconds int `json:"repeat_approval_ttl_seconds"`
}

// GetAutoTuningConfig returns the current repeat-approval TTL.
func (i *Interceptor) GetAutoTuningConfig() AutoTuningConfig {
	return AutoTuningConfig{RepeatApprovalTTLSeconds: i.repeatApprovalTTLSeconds()}
}

// SetAutoTuningConfig validates and stores the repeat-approval TTL and clears
// existing in-memory grants immediately, so a shortened window applies to
// approvals that were already granted.
func (i *Interceptor) SetAutoTuningConfig(c AutoTuningConfig, changes ...db.RuleChange) error {
	if err := validateRepeatApprovalTTL(c.RepeatApprovalTTLSeconds); err != nil {
		return err
	}
	if i.db == nil {
		return errors.New("intercept rule store is unavailable")
	}
	actor, source, reason := "", "", ""
	if len(changes) > 0 {
		actor, source, reason = changes[0].Actor, changes[0].Source, changes[0].Reason
	}
	if err := i.db.GuardrailConfigChange(context.Background(), db.GuardrailChange{
		Category: "auto-tuning", ObjectKey: "repeat-approval", Actor: actor, Source: source, Reason: reason,
	}, map[string]string{
		settingRepeatApprovalTTL: strconv.Itoa(c.RepeatApprovalTTLSeconds),
	}); err != nil {
		return err
	}
	i.ClearRepeatApprovals()
	return nil
}

func validateRepeatApprovalTTL(seconds int) error {
	if seconds < 0 || seconds > MaxRepeatApprovalTTLSeconds {
		return fmt.Errorf("repeat approval TTL must be between 0 and %d seconds", MaxRepeatApprovalTTLSeconds)
	}
	return nil
}

func (i *Interceptor) repeatApprovalTTLSeconds() int {
	if i == nil || i.db == nil {
		return 0
	}
	raw, ok, err := i.db.GetSetting(settingRepeatApprovalTTL)
	if err != nil || !ok {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 || n > MaxRepeatApprovalTTLSeconds {
		return 0
	}
	return n
}

func (i *Interceptor) pruneRepeatApprovalsLocked(now time.Time) {
	for k, exp := range i.repeatSeen {
		if !now.Before(exp) {
			delete(i.repeatSeen, k)
		}
	}
}

func (i *Interceptor) storeRepeatApproval(key string, ttl int, now time.Time) {
	i.repeatMu.Lock()
	defer i.repeatMu.Unlock()
	if i.repeatSeen == nil {
		i.repeatSeen = map[string]time.Time{}
	}
	i.pruneRepeatApprovalsLocked(now)
	if _, exists := i.repeatSeen[key]; !exists && len(i.repeatSeen) >= maxRepeatApprovalEntries {
		var oldestKey string
		var oldestExp time.Time
		for candidate, exp := range i.repeatSeen {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey, oldestExp = candidate, exp
			}
		}
		delete(i.repeatSeen, oldestKey)
	}
	i.repeatSeen[key] = now.Add(time.Duration(ttl) * time.Second)
}

// ClearRepeatApprovals drops every in-memory repeat grant. Used by tests and
// when the operator disables the feature.
func (i *Interceptor) ClearRepeatApprovals() {
	i.repeatMu.Lock()
	i.repeatSeen = nil
	i.repeatMu.Unlock()
}

func repeatEligible(dec Decision) bool {
	return dec.Action == "ask" &&
		dec.RuleID != 0 &&
		dec.Repeatable &&
		!dec.NonDelegable &&
		len(dec.Obligations) == 0 &&
		dec.MatchTarget != APIDocsMatchTarget &&
		(dec.RiskLevel == "low" || dec.RiskLevel == "medium")
}

func repeatScope(taskID string, convID int64) string {
	if strings.TrimSpace(taskID) != "" {
		return "task:" + strings.TrimSpace(taskID)
	}
	if convID != 0 {
		return "conv:" + strconv.FormatInt(convID, 10)
	}
	return ""
}

// normalizeRepeatInput removes only JSON formatting whitespace outside string
// values. Shell whitespace is never folded: spaces inside quotes and every
// other input field are semantically significant for an approval grant.
func normalizeRepeatInput(toolName string, input []byte) string {
	var buf bytes.Buffer
	if json.Compact(&buf, input) == nil && buf.Len() > 0 {
		return buf.String()
	}
	return strings.TrimSpace(string(input))
}

func repeatCallEligible(dec Decision, toolName string, input []byte) bool {
	if !repeatEligible(dec) || !json.Valid(input) {
		return false
	}
	if dec.CallRiskLevel != "" {
		return dec.CallRiskLevel != "high"
	}
	return ScoreRisk(toolName, json.RawMessage(input)).Level != "high"
}

func repeatApprovalKey(taskID string, convID int64, dec Decision, toolName string, input []byte) (string, bool) {
	if dec.RuleID == 0 || strings.TrimSpace(dec.ConfigDigest) == "" {
		return "", false
	}
	scope := repeatScope(taskID, convID)
	if scope == "" {
		return "", false
	}
	norm := normalizeRepeatInput(toolName, input)
	if norm == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(dec.ConfigDigest + "\x00" +
		strconv.FormatInt(dec.RuleVersionID, 10) + "\x00" +
		strconv.FormatInt(dec.PolicyRevision, 10) + "\x00" +
		toolName + "\x00" + norm))
	return scope + "\x00" + strconv.FormatInt(dec.RuleID, 10) + "\x00" + hex.EncodeToString(sum[:]), true
}

func (i *Interceptor) repeatApprovalCached(taskID string, convID int64, dec Decision, toolName string, input []byte) bool {
	if i.autoApprovalPaused() {
		return false
	}
	ttl := i.repeatApprovalTTLSeconds()
	if ttl <= 0 || !repeatCallEligible(dec, toolName, input) {
		return false
	}
	key, ok := repeatApprovalKey(taskID, convID, dec, toolName, input)
	if !ok {
		return false
	}
	now := time.Now()
	i.repeatMu.Lock()
	defer i.repeatMu.Unlock()
	if i.repeatSeen == nil {
		return false
	}
	i.pruneRepeatApprovalsLocked(now)
	exp, ok := i.repeatSeen[key]
	return ok && now.Before(exp)
}

// tryRepeatApproval answers a repeated low/medium-risk ask from an earlier
// human approval in the same task or conversation. It never runs for deny
// rules, high/critical rules, or calls with no task/conv scope.
func (i *Interceptor) tryRepeatApproval(ctx context.Context, convID int64, taskID, agentName string, dec Decision, toolName string, input []byte) bool {
	if !i.repeatApprovalCached(taskID, convID, dec, toolName, input) {
		return false
	}
	if i.db == nil {
		return false
	}
	audit := auditFor(ctx, dec, input, "allowed")
	id, err := i.db.CreateAutoAllowedIntercept(
		dec.RuleID, convID, taskID, agentName, toolName, input,
		"Repeat approval: an identical call was approved by a human in the same task/session within the configured TTL.",
		audit,
	)
	if err != nil {
		return false
	}
	i.bindResult(ctx, id, audit)
	return true
}

func (i *Interceptor) rememberRepeatApproval(taskID string, convID int64, dec Decision, toolName string, input []byte) {
	if i.autoApprovalPaused() {
		return
	}
	if !repeatCallEligible(dec, toolName, input) {
		return
	}
	ttl := i.repeatApprovalTTLSeconds()
	if ttl <= 0 {
		return
	}
	key, ok := repeatApprovalKey(taskID, convID, dec, toolName, input)
	if !ok {
		return
	}
	now := time.Now()
	i.storeRepeatApproval(key, ttl, now)
}
