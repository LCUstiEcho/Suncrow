package db

import (
	"database/sql"
	"strconv"
	"strings"
)

// Global task-budget defaults, stored in the settings key-value table.
const (
	SettingTaskBudgetTokens = "task_budget_tokens"
	SettingTaskBudgetTurns  = "task_budget_turns"
)

// TaskBudgetConfig is the effective budget input for one task: its per-task
// overrides (0 = inherit, -1 = unlimited) plus the global defaults.
type TaskBudgetConfig struct {
	OverrideTokens int64 `json:"override_tokens"`
	OverrideTurns  int64 `json:"override_turns"`
	DefaultTokens  int64 `json:"default_tokens"`
	DefaultTurns   int64 `json:"default_turns"`
}

// TaskBudgetConfigFor returns the stored overrides and global defaults for a
// task. A missing task returns sql.ErrNoRows, which the caller maps to 404.
func (d *DB) TaskBudgetConfigFor(taskID int64) (TaskBudgetConfig, error) {
	var out TaskBudgetConfig
	err := d.QueryRow(`SELECT COALESCE(budget_tokens,0), COALESCE(budget_turns,0)
FROM tasks WHERE id=$1 AND deleted_at IS NULL`, taskID).Scan(&out.OverrideTokens, &out.OverrideTurns)
	if err != nil {
		return TaskBudgetConfig{}, err
	}
	out.DefaultTokens = d.globalTaskBudget(SettingTaskBudgetTokens)
	out.DefaultTurns = d.globalTaskBudget(SettingTaskBudgetTurns)
	return out, nil
}

// GlobalTaskBudget returns the global defaults as stored.
func (d *DB) GlobalTaskBudget() (tokens, turns int64) {
	return d.globalTaskBudget(SettingTaskBudgetTokens), d.globalTaskBudget(SettingTaskBudgetTurns)
}

func (d *DB) globalTaskBudget(key string) int64 {
	raw, ok, err := d.GetSetting(key)
	if err != nil || !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// SetGlobalTaskBudget stores non-negative global defaults; 0 means unlimited.
func (d *DB) SetGlobalTaskBudget(tokens, turns int64) error {
	if err := d.SetSetting(SettingTaskBudgetTokens, strconv.FormatInt(tokens, 10)); err != nil {
		return err
	}
	return d.SetSetting(SettingTaskBudgetTurns, strconv.FormatInt(turns, 10))
}

// EffectiveTaskBudget resolves overrides over defaults. A nil return means the
// task is unlimited in both dimensions.
func (c TaskBudgetConfig) EffectiveTaskBudget() (tokens, turns int64) {
	resolve := func(override, def int64) int64 {
		switch {
		case override == -1:
			return 0
		case override > 0:
			return override
		default:
			return def
		}
	}
	return resolve(c.OverrideTokens, c.DefaultTokens), resolve(c.OverrideTurns, c.DefaultTurns)
}

// IsNoRows reports whether err is sql.ErrNoRows.
func IsNoRows(err error) bool { return err == sql.ErrNoRows }
