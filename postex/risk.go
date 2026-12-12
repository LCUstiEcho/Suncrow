// Package postex implements the Access Plane execution pipeline: risk
// classification, WebShell panel-direct transport, the action service and the
// in-process dispatcher. It deliberately does not implement a C2.
package postex

import (
	"strings"
	"unicode"
)

const ClassifierVersion = "postex-risk-v1"

// RiskAssessment is the server-side floor. Intercept allow rules can never
// lower it.
type RiskAssessment struct {
	Tier   string `json:"risk_tier"`
	Reason string `json:"risk_reason"`
}

// RequiresApproval reports whether a tier needs a human decision. P1 only
// executes L1/L2; L3+ is rejected until the asynchronous approval path lands.
func (r RiskAssessment) RequiresApproval() bool {
	return r.Tier != "L1" && r.Tier != "L2"
}

// Exact allowlist. Anything with an argument that is not in this list is
// unknown and therefore L4: the classifier never tries to "understand" a
// command line.
var exactAllowlist = map[string]RiskAssessment{
	"whoami":      {Tier: "L1", Reason: "exact allowlist: whoami"},
	"id":          {Tier: "L1", Reason: "exact allowlist: id"},
	"pwd":         {Tier: "L1", Reason: "exact allowlist: pwd"},
	"hostname":    {Tier: "L1", Reason: "exact allowlist: hostname"},
	"ver":         {Tier: "L1", Reason: "exact allowlist: ver"},
	"uname -a":    {Tier: "L1", Reason: "exact allowlist: uname -a"},
	"ipconfig":    {Tier: "L1", Reason: "exact allowlist: ipconfig"},
	"ls":          {Tier: "L2", Reason: "exact allowlist: ls"},
	"ls -la":      {Tier: "L2", Reason: "exact allowlist: ls -la"},
	"ls -al":      {Tier: "L2", Reason: "exact allowlist: ls -al"},
	"dir":         {Tier: "L2", Reason: "exact allowlist: dir"},
	"ps":          {Tier: "L2", Reason: "exact allowlist: ps"},
	"ps aux":      {Tier: "L2", Reason: "exact allowlist: ps aux"},
	"tasklist":    {Tier: "L2", Reason: "exact allowlist: tasklist"},
	"netstat -an": {Tier: "L2", Reason: "exact allowlist: netstat -an"},
}

// Classify never returns below L3 for an empty, non-printable, composed or
// metacharacter-bearing command.
func Classify(command string) RiskAssessment {
	raw := command
	command = strings.TrimSpace(command)
	if command == "" {
		return RiskAssessment{Tier: "L4", Reason: "empty command"}
	}
	for _, r := range raw {
		if r == '\x00' || (unicode.IsControl(r) && r != '\t') {
			return RiskAssessment{Tier: "L4", Reason: "control character in command"}
		}
	}
	if strings.ContainsAny(raw, ";|&<>`") || strings.Contains(raw, "$(") ||
		strings.Contains(raw, "${") || strings.ContainsAny(raw, "\r\n") {
		return RiskAssessment{Tier: "L4", Reason: "shell metacharacters or command composition"}
	}
	normalized := strings.Join(strings.Fields(command), " ")
	if strings.Contains(normalized, " ") {
		// Only the exact multi-token entries are safe; every other argument is
		// unknown and must not be guessed at.
		if risk, ok := exactAllowlist[normalized]; ok {
			return risk
		}
		return RiskAssessment{Tier: "L4", Reason: "unknown command arguments"}
	}
	if risk, ok := exactAllowlist[normalized]; ok {
		return risk
	}
	return RiskAssessment{Tier: "L4", Reason: "command is not on the exact allowlist"}
}
