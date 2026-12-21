package intercept

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	settingRuntimePauseAutoApproval = "intercept_runtime_pause_auto_approval"
	settingRuntimePauseLLMAutoAllow = "intercept_runtime_pause_llm_auto_allow"
	settingRuntimePauseStartedAt    = "intercept_runtime_pause_started_at"
)

// RuntimeControls are operator-controlled safety brakes. They never edit a
// rule: they only make runtime paths choose a manual approval instead of an
// automatic release.
type RuntimeControls struct {
	PauseAutoApproval    bool `json:"pause_auto_approval"`
	PauseLLMAutoAllow    bool `json:"pause_llm_auto_allow"`
	PendingMaxPerScope   int  `json:"pending_max_per_scope"`
	PendingMaxGlobal     int  `json:"pending_max_global"`
	PendingRatePerMinute int  `json:"pending_rate_per_minute"`
}

// DefaultRuntimeControls keeps automatic release off during outages while
// allowing a normal approval queue to operate.
func DefaultRuntimeControls() RuntimeControls {
	return RuntimeControls{
		PendingMaxPerScope:   100,
		PendingMaxGlobal:     1000,
		PendingRatePerMinute: 120,
	}
}

func parseRuntimeInt(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return n
}

func parseRuntimeBool(raw string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return fallback
	}
}

func (i *Interceptor) settingWithDefault(key, fallback string) string {
	if i == nil || i.db == nil {
		return fallback
	}
	value, ok, err := i.db.GetSetting(key)
	if err != nil || !ok {
		return fallback
	}
	return value
}

// GetRuntimeControls returns the effective safety brake and queue values.
func (i *Interceptor) GetRuntimeControls() RuntimeControls {
	defaults := DefaultRuntimeControls()
	return RuntimeControls{
		PauseAutoApproval: parseRuntimeBool(
			i.settingWithDefault(settingRuntimePauseAutoApproval, "false"), false),
		PauseLLMAutoAllow: parseRuntimeBool(
			i.settingWithDefault(settingRuntimePauseLLMAutoAllow, "false"), false),
		PendingMaxPerScope: parseRuntimeInt(
			i.settingWithDefault("intercept_pending_max_per_scope", strconv.Itoa(defaults.PendingMaxPerScope)),
			defaults.PendingMaxPerScope),
		PendingMaxGlobal: parseRuntimeInt(
			i.settingWithDefault("intercept_pending_max_global", strconv.Itoa(defaults.PendingMaxGlobal)),
			defaults.PendingMaxGlobal),
		PendingRatePerMinute: parseRuntimeInt(
			i.settingWithDefault("intercept_pending_rate_per_minute", strconv.Itoa(defaults.PendingRatePerMinute)),
			defaults.PendingRatePerMinute),
	}
}

// SetRuntimeControls validates and persists the controls atomically. Turning
// pause on clears every in-memory repeat grant immediately.
func (i *Interceptor) SetRuntimeControls(c RuntimeControls, changes ...db.RuleChange) (RuntimeControls, error) {
	if i == nil || i.db == nil {
		return RuntimeControls{}, errors.New("intercept rule store is unavailable")
	}
	if c.PendingMaxPerScope < 0 || c.PendingMaxPerScope > 10000 {
		return RuntimeControls{}, fmt.Errorf("pending_max_per_scope must be between 0 and 10000")
	}
	if c.PendingMaxGlobal < 0 || c.PendingMaxGlobal > 100000 {
		return RuntimeControls{}, fmt.Errorf("pending_max_global must be between 0 and 100000")
	}
	if c.PendingRatePerMinute < 0 || c.PendingRatePerMinute > 10000 {
		return RuntimeControls{}, fmt.Errorf("pending_rate_per_minute must be between 0 and 10000")
	}
	actor, source, reason := "", "", ""
	if len(changes) > 0 {
		actor, source, reason = changes[0].Actor, changes[0].Source, changes[0].Reason
	}
	previous := i.GetRuntimeControls()
	pauseStartedAt := strings.TrimSpace(i.settingWithDefault(settingRuntimePauseStartedAt, ""))
	switch {
	case c.PauseAutoApproval && !previous.PauseAutoApproval:
		pauseStartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	case !c.PauseAutoApproval:
		pauseStartedAt = ""
	}
	if err := i.db.GuardrailConfigChange(context.Background(), db.GuardrailChange{
		Category: "runtime-controls", ObjectKey: "intercept", Action: "update",
		Actor: actor, Source: source, Reason: reason,
	}, map[string]string{
		settingRuntimePauseAutoApproval:     strconv.FormatBool(c.PauseAutoApproval),
		settingRuntimePauseLLMAutoAllow:     strconv.FormatBool(c.PauseLLMAutoAllow),
		settingRuntimePauseStartedAt:        pauseStartedAt,
		"intercept_pending_max_per_scope":   strconv.Itoa(c.PendingMaxPerScope),
		"intercept_pending_max_global":      strconv.Itoa(c.PendingMaxGlobal),
		"intercept_pending_rate_per_minute": strconv.Itoa(c.PendingRatePerMinute),
	}); err != nil {
		return RuntimeControls{}, err
	}
	if c.PauseAutoApproval {
		i.ClearRepeatApprovals()
	}
	return i.GetRuntimeControls(), nil
}

// PauseStartedAt returns when the current master automatic-approval pause
// began. Zero means it was not active or the timestamp was not readable.
func (i *Interceptor) PauseStartedAt() time.Time {
	raw := strings.TrimSpace(i.settingWithDefault(settingRuntimePauseStartedAt, ""))
	if raw == "" {
		return time.Time{}
	}
	started, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return started
}

// autoApprovalPaused fails closed when the setting cannot be read.
func (i *Interceptor) autoApprovalPaused() bool {
	if i == nil || i.db == nil {
		return false
	}
	raw, ok, err := i.db.GetSetting(settingRuntimePauseAutoApproval)
	if err != nil {
		return true
	}
	return ok && parseRuntimeBool(raw, false)
}

// llmAutoAllowPaused fails closed when the setting cannot be read.
func (i *Interceptor) llmAutoAllowPaused() bool {
	if i == nil || i.db == nil {
		return false
	}
	if i.autoApprovalPaused() {
		return true
	}
	raw, ok, err := i.db.GetSetting(settingRuntimePauseLLMAutoAllow)
	if err != nil {
		return true
	}
	return ok && parseRuntimeBool(raw, false)
}
