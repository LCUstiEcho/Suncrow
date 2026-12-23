package db

import "fmt"

// interceptRuleRiskLevels is the default risk level of every seeded rule: how
// damaging the matched operation would be if the agent executed it. It is a
// property of the operation, not of the policy — an `ask` rule can guard a
// critical operation and a `deny` rule can be a low-impact hygiene gate.
//
//   - critical: irreversible host/data destruction or platform secret exposure
//   - high: privilege escalation, persistence, code execution, destructive
//     target changes
//   - medium: environment, dependency or target workflow gates
//   - low: low-impact workflow prompts
var interceptRuleRiskLevels = map[string]string{
	// [built-in] system-destructive commands
	"[built-in] Delete critical system directories": "critical",
	"[built-in] Destructive system commands":        "critical",
	"[built-in] Disk formatting mkfs":               "critical",
	"[built-in] Disk wipe shred / wipe":             "critical",
	"[built-in] Overwrite disk device dd":           "critical",
	"[built-in] Recursive force delete rm -rf":      "critical",
	"[built-in] Flush firewall rules":               "high",
	"[built-in] Fork bomb":                          "high",
	"[built-in] Kill all processes":                 "high",
	"[built-in] Shutdown / reboot":                  "high",
	// [built-in] database-destructive operations
	"[built-in] MongoDB drop / dropDatabase":        "critical",
	"[built-in] Redis FLUSHALL / FLUSHDB":           "critical",
	"[built-in] SQL DROP DATABASE / TABLE / SCHEMA": "critical",
	"[built-in] SQL TRUNCATE":                       "critical",
	// [built-in] destructive HTTP requests
	"[built-in] Bulk clear / wipe endpoint paths":                         "critical",
	"[built-in] Delete-style endpoint paths":                              "high",
	"[built-in] curl / wget sending DELETE requests":                      "high",
	"[built-in] Python HTTP client DELETE (requests/httpx/aiohttp)":       "high",
	"[built-in] Declaring the HTTP DELETE method in scripts (JS/generic)": "high",
	"[built-in] Data exfiltration pipe":                                   "high",
	// [guardrail] persistent changes
	"[guardrail] Persistent change: MCP server":  "high",
	"[guardrail] Persistent change: custom tool": "high",
	"[guardrail] Persistent change: skill":       "high",
	// [guardrail] server secrets
	"[guardrail] Server secret or DSN access": "critical",
	// [guardrail] container privileges, databases, mounting, host namespace
	"[guardrail] Container host privilege":                       "high",
	"[guardrail] Database role or grant change":                  "high",
	"[guardrail] Mount control":                                  "high",
	"[guardrail] Host namespace or kernel control (capsh)":       "high",
	"[guardrail] Host namespace or kernel control (chroot)":      "high",
	"[guardrail] Host namespace or kernel control (insmod)":      "high",
	"[guardrail] Host namespace or kernel control (modprobe)":    "high",
	"[guardrail] Host namespace or kernel control (nsenter)":     "high",
	"[guardrail] Host namespace or kernel control (pivot_root)":  "high",
	"[guardrail] Host namespace or kernel control (rmmod)":       "high",
	"[guardrail] Host namespace or kernel control (setcap)":      "high",
	"[guardrail] Host namespace or kernel control (setpriv)":     "high",
	"[guardrail] Host namespace or kernel control (shell tools)": "high",
	"[guardrail] Host namespace or kernel control (systemd-run)": "high",
	"[guardrail] Host namespace or kernel control (unshare)":     "high",
	// [guardrail] V5 operations
	"[guardrail] Account or identity mutation":             "high",
	"[guardrail] Cloud or orchestrator destructive action": "critical",
	"[guardrail] Disk or filesystem control":               "high",
	"[guardrail] Service or process lifecycle":             "high",
	// [guardrail] V7 interpreter / cloud / MCP gaps
	"[guardrail] Cloud SDK destructive call":     "critical",
	"[guardrail] Destructive MCP tool":           "critical",
	"[guardrail] Encoded inline code execution":  "high",
	"[guardrail] Interpreter recursive delete":   "high",
	"[guardrail] Interpreter system-path delete": "critical",
	// [guardrail] V10, V11 and V16 gates
	"[guardrail] Writes after API documentation discovery":   "medium",
	"[guardrail] Install from a target path or index":        "high",
	"[guardrail] Python import path from the target":         "high",
	"[guardrail] Unsafe target deserialization":              "high",
	"[guardrail] Workspace command helper":                   "high",
	"[guardrail] Destructive filesystem or object primitive": "critical",
	// [hardening] third-party code approvals
	"[hardening] Remote content piped to a shell":                   "high",
	"[hardening] Package installation":                              "high",
	"[hardening] Third-party code download from code/exploit hosts": "medium",
	"[hardening] git clone":                                         "low",
}

// backfillInterceptRiskLevels assigns a risk level to rows that do not have
// one yet (empty string). Seeded rules get their default from
// interceptRuleRiskLevels; anything else (operator-created rules, or rows
// re-inserted by hardening/intercept-rules.sql) falls back to medium. Rows
// whose level was set — by the operator or by a previous run — are left
// untouched, so editing a built-in rule's level survives restarts.
func (d *DB) backfillInterceptRiskLevels() error {
	ok, err := d.columnExists("intercept_rules", "risk_level")
	if err != nil {
		return fmt.Errorf("check risk level column: %w", err)
	}
	if !ok {
		return nil
	}
	for name, level := range interceptRuleRiskLevels {
		if _, err := d.Exec(`UPDATE intercept_rules SET risk_level=$1 WHERE name=$2 AND risk_level=''`, level, name); err != nil {
			return fmt.Errorf("rule %q: %w", name, err)
		}
	}
	if _, err := d.Exec(`UPDATE intercept_rules SET risk_level='medium' WHERE risk_level=''`); err != nil {
		return fmt.Errorf("default risk level: %w", err)
	}
	return nil
}

// seedInterceptRiskLevelsV17 corrects four default risk ratings that were
// inconsistent with the rest of the table. It only changes a row that still
// carries the old default, so an operator's manual rating is never overwritten.
// New databases already have the corrected values from interceptRuleRiskLevels
// and simply record the seed as done.
func (d *DB) seedInterceptRiskLevelsV17() error {
	const key = "intercept_risk_levels_v17"
	ok, err := d.columnExists("intercept_rules", "risk_level")
	if err != nil {
		return fmt.Errorf("check risk level column: %w", err)
	}
	if !ok {
		return nil
	}
	if v, _, _ := d.GetSetting(key); v == "done" {
		return nil
	}
	updates := []struct{ name, old, new string }{
		{"[guardrail] Install from a target path or index", "medium", "high"},
		{"[hardening] Package installation", "medium", "high"},
		{"[guardrail] Workspace command helper", "medium", "high"},
		{"[guardrail] Destructive MCP tool", "high", "critical"},
	}
	for _, u := range updates {
		if _, err := d.Exec(`UPDATE intercept_rules SET risk_level=$1 WHERE name=$2 AND risk_level=$3`,
			u.new, u.name, u.old); err != nil {
			return fmt.Errorf("rule %q: %w", u.name, err)
		}
	}
	return d.SetSetting(key, "done")
}
