package agent

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

// evidenceTrust is the server-decided trust level of one recorded tool
// observation. It never comes from the worker's self-reported source or
// confidence fields.
type evidenceTrust int

const (
	evidenceUnclassified evidenceTrust = iota
	evidenceTrustedStructured
	evidenceTargetControlled
)

type evidenceTrustDecision struct {
	Trust  evidenceTrust
	Reason string
}

// trustedStructuredTools are platform tools whose recorded result is a
// server-side structured observation (scanner verdicts, binary analysis, asset
// inventory) rather than text the target produced.
var trustedStructuredTools = map[string]string{
	"create_scan_job":       "scanner job submission",
	"get_scan_status":       "scanner job status",
	"list_scan_results":     "scanner verdict",
	"ingest_scan_output":    "scanner output",
	"ingest_bbot":           "scanner output",
	"ghidra_status":         "binary analysis status",
	"ghidra_analyze":        "binary analysis",
	"ghidra_job":            "binary analysis job",
	"ghidra_functions":      "binary analysis result",
	"ghidra_decompile":      "binary analysis result",
	"ghidra_strings":        "binary analysis result",
	"ghidra_attack_surface": "binary analysis result",
}

// targetControlledTools are tools whose result is (or embeds) text fetched
// from the target: HTTP clients, browsers, page readers. Their output is a
// lead, never a proof.
var targetControlledTools = map[string]bool{
	"webfetch": true, "web_fetch": true, "fetch": true, "http": true, "http_get": true,
	"browser": true, "browse": true, "playwright": true, "chromium": true,
	"read": true, "read_file": true, "cat": true,
}

var shellToolNames = map[string]bool{
	"bash": true, "bash_output": true, "shell": true, "terminal": true, "execute": true,
	"run_command": true, "exec": true, "command": true,
}

// trustedShellPrograms maps an allowlisted program to the structured form its
// quoted output lines must have. Only a single simple command is accepted: a
// pipeline or shell wrapper can synthesize the expected text and is refused.
var trustedShellPrograms = map[string]*regexp.Regexp{
	"nmap":       regexp.MustCompile(`^(\d{1,5}/(tcp|udp)\s+(open|closed|filtered|unfiltered|open\|filtered|closed\|filtered)\b|Host is up\b|Nmap scan report for\b|PORT\s+STATE\s+SERVICE\b)`),
	"masscan":    regexp.MustCompile(`^(open\s+(tcp|udp)\s+\d{1,5}\b|Discovered open port\s+\d{1,5}/(tcp|udp)\b|Banner on port\s+\d{1,5}/(tcp|udp)\b)`),
	"dig":        regexp.MustCompile(`(?i)(\bIN\s+(A|AAAA|CNAME|MX|NS|TXT|SOA|PTR)\s+\S+|status:\s*(NOERROR|NXDOMAIN|SERVFAIL|REFUSED)|^;;\s*ANSWER SECTION)`),
	"nslookup":   regexp.MustCompile(`(?i)(^(Name|Address):\s*\S+|can't find .*: (NXDOMAIN|No answer)|Non-authoritative answer:)`),
	"host":       regexp.MustCompile(`(?i)(\bhas address\s+\S+|\bhas IPv6 address\s+\S+|\bdomain name pointer\s+\S+|\bmail is handled by\b|^Host .* not found)`),
	"ping":       regexp.MustCompile(`^(\d+ bytes from .*icmp_seq=\d+|PING \S+ \(|.*(100% packet loss|0% packet loss))`),
	"traceroute": regexp.MustCompile(`^\s*\d+\s+\S+\s+\(|\s+\*\s+\*\s+\*$`),
}

var envAssignmentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// classifyRecordedToolObservation decides whether the recorded tool result may
// serve as an authoritative observation for the quoted evidence lines.
func classifyRecordedToolObservation(rec *db.RecordedToolResult, quoted []string) evidenceTrustDecision {
	if rec == nil {
		return evidenceTrustDecision{evidenceUnclassified, "the recorded tool result could not be found"}
	}
	if rec.IsError {
		return evidenceTrustDecision{evidenceUnclassified, "the recorded tool result is an error"}
	}
	tool := strings.ToLower(strings.TrimSpace(rec.Tool))
	if desc, ok := trustedStructuredTools[tool]; ok {
		return evidenceTrustDecision{evidenceTrustedStructured, "server-classified structured observation (" + desc + ")"}
	}
	if targetControlledTools[tool] {
		return evidenceTrustDecision{evidenceTargetControlled, "tool " + tool + " returns target-controlled content"}
	}
	if !shellToolNames[tool] {
		return evidenceTrustDecision{evidenceUnclassified, "tool " + tool + " is not classified as a trusted structured observation"}
	}
	if !rec.HasInput {
		return evidenceTrustDecision{evidenceUnclassified, "the shell command that produced the output was not recorded"}
	}
	program, reason := classifyShellCommand(rec.Input)
	if program == "" {
		return evidenceTrustDecision{evidenceUnclassified, reason}
	}
	shape, ok := trustedShellPrograms[program]
	if !ok {
		return evidenceTrustDecision{evidenceUnclassified, "shell program " + program + " is not a trusted structured observation source"}
	}
	if len(quoted) == 0 {
		return evidenceTrustDecision{evidenceUnclassified, "no quoted evidence lines"}
	}
	for _, line := range quoted {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !shape.MatchString(line) {
			return evidenceTrustDecision{evidenceUnclassified,
				"quoted line does not have the structured " + program + " observation form"}
		}
	}
	return evidenceTrustDecision{evidenceTrustedStructured, "structured " + program + " observation"}
}

// classifyShellCommand returns the single allowlisted program a shell tool
// call ran, or "" with a reason when the command is a wrapper, pipeline,
// sequence or an unclassified program.
func classifyShellCommand(input string) (string, string) {
	cmd := strings.TrimSpace(input)
	if cmd == "" {
		return "", "the shell command is empty"
	}
	var probe struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(input), &probe) == nil && strings.TrimSpace(probe.Command) != "" {
		cmd = strings.TrimSpace(probe.Command)
	}
	for _, op := range []string{"&&", "||", ";", "|", "`", "$(", "\n", "\r", ">", "<"} {
		if strings.Contains(cmd, op) {
			return "", "shell command uses an operator (" + strings.TrimSpace(op) + ") that can synthesize or alter output"
		}
	}
	fields := strings.Fields(cmd)
	for len(fields) > 0 {
		f := fields[0]
		if envAssignmentRe.MatchString(f) {
			fields = fields[1:]
			continue
		}
		if f == "sudo" || f == "env" || f == "time" || f == "timeout" {
			return "", "shell wrapper " + f + " is not a trusted direct observation"
		}
		break
	}
	if len(fields) == 0 {
		return "", "the shell command has no program"
	}
	program := strings.ToLower(filepath.Base(fields[0]))
	if _, ok := trustedShellPrograms[program]; !ok {
		return "", "shell program " + program + " is not a trusted structured observation source"
	}
	return program, ""
}
