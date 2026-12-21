package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// RuleChange attributes a rule mutation to an actor and an optional reason.
// The database trigger stores both on the append-only version snapshot.
type RuleChange struct {
	Actor  string
	Source string
	Reason string
}

func (d *DB) withRuleChange(changes []RuleChange, fn func(*sql.Tx) error) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if len(changes) > 0 {
		c := changes[0]
		if _, err := tx.Exec(`SELECT set_config('suncrow.actor', $1, true), set_config('suncrow.reason', $2, true)`,
			c.Actor, c.Reason); err != nil {
			return err
		}
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// GetPolicyRevision returns the current monotonic guardrail policy revision.
func (d *DB) GetPolicyRevision() (int64, error) {
	var rev int64
	err := d.QueryRow(`SELECT revision FROM intercept_policy_state WHERE id=1`).Scan(&rev)
	return rev, err
}

// CreateAlwaysAllowRule inserts the dedicated always-allow argv rule with
// provenance and an optional expiry. It is the only writer of source='always-allow'.
func (d *DB) CreateAlwaysAllowRule(name, pattern string, priority int, createdBy string, expiresAt *time.Time, changes ...RuleChange) (InterceptRule, error) {
	var out InterceptRule
	err := d.withRuleChange(changes, func(tx *sql.Tx) error {
		row := tx.QueryRow(`
INSERT INTO intercept_rules(name, enabled, priority, match_target, match_type, pattern, action, risk_level, message,
	timeout_enabled, timeout_seconds, timeout_action, source, created_by, expires_at)
VALUES ($1, true, $2, 'tool_input', 'argv', $3, 'allow', 'medium', '', true, 60, 'deny', 'always-allow', $4, $5)
RETURNING `+interceptRuleCols, name, priority, pattern, createdBy, expiresAt)
		r, err := scanInterceptRule(row)
		out = r
		return err
	})
	return out, err
}

// TouchInterceptRuleLastUsed records that an always-allow rule matched. It is
// telemetry only: the version trigger ignores last_used_at and does not
// advance policy_revision.
func (d *DB) TouchInterceptRuleLastUsed(id int64) error {
	_, err := d.Exec(`UPDATE intercept_rules SET last_used_at=NOW() WHERE id=$1 AND source='always-allow'`, id)
	return err
}

// GetInterceptRule returns one rule, or nil when it does not exist.
func (d *DB) GetInterceptRule(id int64) (*InterceptRule, error) {
	r, err := scanInterceptRule(d.QueryRow(`SELECT `+interceptRuleCols+` FROM intercept_rules WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// InterceptRuleVersion is one append-only rule snapshot.
type InterceptRuleVersion struct {
	ID             int64           `json:"id"`
	RuleID         int64           `json:"rule_id"`
	Version        int             `json:"version"`
	PolicyRevision int64           `json:"policy_revision"`
	Event          string          `json:"event"`
	Actor          string          `json:"actor"`
	Reason         string          `json:"reason"`
	Snapshot       json.RawMessage `json:"snapshot"`
	CreatedAt      time.Time       `json:"created_at"`
}

// ListInterceptRuleVersions returns the newest snapshots of one rule first.
func (d *DB) ListInterceptRuleVersions(ruleID int64, limit int) ([]InterceptRuleVersion, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.Query(`SELECT id, rule_id, version, policy_revision, event, actor, reason, snapshot, created_at
		FROM intercept_rule_versions WHERE rule_id=$1 ORDER BY id DESC LIMIT $2`, ruleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InterceptRuleVersion{}
	for rows.Next() {
		var v InterceptRuleVersion
		var raw []byte
		if err := rows.Scan(&v.ID, &v.RuleID, &v.Version, &v.PolicyRevision, &v.Event, &v.Actor, &v.Reason, &raw, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.Snapshot = append(json.RawMessage(nil), raw...)
		out = append(out, v)
	}
	return out, rows.Err()
}

// UpdateInterceptRuleChecked replaces a rule only when its current version
// matches expectedVersion (when > 0). A mismatch returns sql.ErrNoRows so a
// concurrent edit cannot be silently overwritten.
func (d *DB) UpdateInterceptRuleChecked(id int64, name, matchTarget, matchType, pattern, action, message, riskLevel string, priority int, enabled bool, timeoutEnabled bool, timeoutSeconds int, timeoutAction string, expectedVersion int, changes ...RuleChange) (InterceptRule, error) {
	if riskLevel == "" {
		riskLevel = "medium"
	}
	var out InterceptRule
	err := d.withRuleChange(changes, func(tx *sql.Tx) error {
		query := `
UPDATE intercept_rules
   SET name=$2, enabled=$3, priority=$4, match_target=$5,
       match_type=$6, pattern=$7, action=$8, message=$9,
       risk_level=$10, timeout_enabled=$11, timeout_seconds=$12, timeout_action=$13
WHERE id=$1`
		args := []any{id, name, enabled, priority, matchTarget, matchType, pattern, action, message, riskLevel, timeoutEnabled, timeoutSeconds, timeoutAction}
		if expectedVersion > 0 {
			query += ` AND version=$14`
			args = append(args, expectedVersion)
		}
		query += ` RETURNING ` + interceptRuleCols
		r, err := scanInterceptRule(tx.QueryRow(query, args...))
		out = r
		return err
	})
	return out, err
}

type ruleSnapshot struct {
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	Priority       int    `json:"priority"`
	MatchTarget    string `json:"match_target"`
	MatchType      string `json:"match_type"`
	Pattern        string `json:"pattern"`
	Action         string `json:"action"`
	RiskLevel      string `json:"risk_level"`
	Message        string `json:"message"`
	TimeoutEnabled bool   `json:"timeout_enabled"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	TimeoutAction  string `json:"timeout_action"`
	Repeatable     bool   `json:"repeatable"`
}

// RestoreInterceptRuleVersion rolls a rule back to a historical snapshot by
// saving that snapshot as a new version. History is never deleted or rewritten.
func (d *DB) RestoreInterceptRuleVersion(ruleID, versionID int64, expectedVersion int, changes ...RuleChange) (InterceptRule, error) {
	var out InterceptRule
	err := d.withRuleChange(changes, func(tx *sql.Tx) error {
		var raw []byte
		if err := tx.QueryRow(`SELECT snapshot FROM intercept_rule_versions WHERE id=$1 AND rule_id=$2`, versionID, ruleID).Scan(&raw); err != nil {
			return err
		}
		var s ruleSnapshot
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("decode rule snapshot: %w", err)
		}
		if s.RiskLevel == "" {
			s.RiskLevel = "medium"
		}
		query := `
UPDATE intercept_rules
   SET name=$2, enabled=$3, priority=$4, match_target=$5,
       match_type=$6, pattern=$7, action=$8, message=$9,
       risk_level=$10, timeout_enabled=$11, timeout_seconds=$12, timeout_action=$13, repeatable=$14
WHERE id=$1`
		args := []any{ruleID, s.Name, s.Enabled, s.Priority, s.MatchTarget, s.MatchType, s.Pattern, s.Action, s.Message,
			s.RiskLevel, s.TimeoutEnabled, s.TimeoutSeconds, s.TimeoutAction, s.Repeatable}
		if expectedVersion > 0 {
			query += ` AND version=$15`
			args = append(args, expectedVersion)
		}
		query += ` RETURNING ` + interceptRuleCols
		r, err := scanInterceptRule(tx.QueryRow(query, args...))
		out = r
		return err
	})
	return out, err
}
