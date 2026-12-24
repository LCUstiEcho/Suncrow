package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
)

// withPriorityActionLogging wraps an executable tool so every entry-scoped
// observation/scan/finding action writes its observed outcome to
// asset_entry_action_log. The wrapper never changes the tool's input or result.
// It only activates when the run carries a task-scoped ToolSet with an asset
// store, so task-less chat and triage runs keep their existing behavior.
func withPriorityActionLogging(ctx context.Context, tool actool.CoreTool) actool.CoreTool {
	if tool == nil {
		return nil
	}
	ts := RunToolSetFrom(ctx)
	if ts == nil || ts.as == nil {
		return tool
	}
	if RunInfoFrom(ctx).TaskMode == db.TaskModeTriage {
		return tool
	}
	return &priorityActionLogTool{CoreTool: tool, assetStore: ts.as, taskID: ts.taskID}
}

type priorityActionLogTool struct {
	actool.CoreTool
	assetStore *db.AssetStore
	taskID     int64
}

func (p *priorityActionLogTool) AcceptsRawInput() bool {
	r, ok := p.CoreTool.(interface{ AcceptsRawInput() bool })
	return ok && r.AcceptsRawInput()
}

type priorityActionClassification struct {
	ActionType string
	Categories []string
}

type priorityTargetRef struct {
	Kind     string // url | hostport | host
	URL      string // normalized entry key
	MatchURL string // lowercase URL with trailing slash removed
	Host     string
	HostPort string
	Port     int
	Proto    string
}

type priorityTargetExtraction struct {
	AssetIDs []int64
	RefIDs   []int64
	Targets  []priorityTargetRef
}

type priorityResolvedTarget struct {
	AssetID   int64
	EntryKind string
	EntryKey  string
	ScoreID   *int64
}

type priorityActionPlan struct {
	classification priorityActionClassification
	targets        []priorityResolvedTarget
	before         map[int64]db.AssetPriorityEvidenceWatermark
}

func (p *priorityActionLogTool) Call(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	started := time.Now()
	var plan *priorityActionPlan
	if cls, ok := classifyPriorityToolAction(p.Name(), input); ok {
		plan = &priorityActionPlan{classification: cls}
		extraction := extractPriorityTargetsFromJSON(input)
		if len(extraction.AssetIDs)+len(extraction.RefIDs)+len(extraction.Targets) > 0 {
			if targets, err := resolvePriorityActionTargets(p.assetStore, p.taskID, extraction); err == nil {
				plan.targets = targets
				plan.before = loadPriorityEvidenceWatermarks(p.assetStore, targets)
			} else {
				slog.Warn("[asset-priority] tool action target resolution failed", "tool", p.Name(), "err", err)
			}
		}
	}
	result, err := p.CoreTool.Call(ctx, input, tc)
	if plan != nil {
		p.record(plan, result, err, time.Since(started), tc)
	}
	return result, err
}

func (p *priorityActionLogTool) record(plan *priorityActionPlan, result actool.Result, callErr error, elapsed time.Duration, tc *actool.ToolContext) {
	targets := plan.targets
	// Tools such as report_finding often resolve a precise endpoint only in
	// their result (for example a traffic snapshot URL) even when the input
	// only named an asset. Resolve result targets after the call and merge them
	// with the pre-resolved targets so the action lands on the exact entry.
	if strings.TrimSpace(result.Flatten()) != "" {
		extraction := extractPriorityTargetsFromJSON([]byte(result.Flatten()))
		if len(extraction.AssetIDs)+len(extraction.RefIDs)+len(extraction.Targets) > 0 {
			if resolved, err := resolvePriorityActionTargets(p.assetStore, p.taskID, extraction); err == nil && len(resolved) > 0 {
				targets = mergePriorityActionTargets(targets, resolved)
			}
		}
	}
	if len(targets) == 0 {
		return
	}
	after := loadPriorityEvidenceWatermarks(p.assetStore, targets)
	counts := extractPriorityResultCounts(parsePriorityToolJSON(result.Flatten()))
	actionID := ""
	if tc != nil {
		actionID = strings.TrimSpace(tc.ToolUseID)
	}
	durationMS := int(elapsed / time.Millisecond)
	if durationMS < 0 {
		durationMS = 0
	}
	now := time.Now().UTC()
	for _, target := range targets {
		newFacts, newCandidates, newFindings, evidenceIDs := priorityTargetNewEvidence(
			target, plan.before, after, counts, len(targets))
		newInfo := newFacts > 0 || newCandidates > 0 || newFindings > 0 || len(evidenceIDs) > 0
		resultName, errorText := classifyPriorityToolResult(result, callErr, newInfo)
		input := db.AssetEntryActionInput{
			ActionID: actionID, ScoreID: target.ScoreID, AssetID: target.AssetID,
			EntryKind: target.EntryKind, EntryKey: target.EntryKey,
			ActionType: plan.classification.ActionType, CheckCategories: plan.classification.Categories,
			Result: resultName, ExecutedAt: &now,
			NewEvidenceIDs: evidenceIDs, NewFactCount: newFacts,
			NewCandidateCount: newCandidates, NewFindingCount: newFindings,
			DurationMS: &durationMS, ErrorText: errorText,
		}
		if p.taskID > 0 {
			taskID := p.taskID
			input.TaskID = &taskID
		}
		if _, err := p.assetStore.RecordAssetEntryAction(input); err != nil {
			slog.Warn("[asset-priority] record tool action failed", "tool", p.Name(), "asset_id", target.AssetID, "err", err)
		}
	}
}

// mergePriorityActionTargets adds targets resolved from a tool result and
// replaces a coarse asset-level target with a specific entry target for the
// same asset, so one call does not produce two overlapping action rows.
func mergePriorityActionTargets(base, extra []priorityResolvedTarget) []priorityResolvedTarget {
	specificExtra := map[int64]bool{}
	for _, item := range extra {
		if item.AssetID > 0 && !(item.EntryKind == "asset" && item.EntryKey == "self") {
			specificExtra[item.AssetID] = true
		}
	}
	seen := map[string]bool{}
	out := make([]priorityResolvedTarget, 0, len(base)+len(extra))
	add := func(item priorityResolvedTarget) {
		key := fmt.Sprintf("%d|%s|%s", item.AssetID, item.EntryKind, item.EntryKey)
		if seen[key] || len(out) >= 24 {
			return
		}
		seen[key] = true
		out = append(out, item)
	}
	for _, item := range base {
		if item.EntryKind == "asset" && item.EntryKey == "self" && specificExtra[item.AssetID] {
			continue
		}
		add(item)
	}
	for _, item := range extra {
		add(item)
	}
	return out
}
func loadPriorityEvidenceWatermarks(store *db.AssetStore, targets []priorityResolvedTarget) map[int64]db.AssetPriorityEvidenceWatermark {
	if store == nil || len(targets) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(targets))
	seen := map[int64]bool{}
	for _, target := range targets {
		if !seen[target.AssetID] {
			seen[target.AssetID] = true
			ids = append(ids, target.AssetID)
		}
	}
	marks, err := store.AssetPriorityEvidenceWatermarks(ids)
	if err != nil {
		return nil
	}
	return marks
}

type priorityResultCounts struct {
	Facts      int
	Candidates int
	Findings   int
	Info       bool
	EvidenceID []any
}

func extractPriorityResultCounts(value any) priorityResultCounts {
	var out priorityResultCounts
	seenEvidence := map[string]bool{}
	addEvidence := func(id any) {
		key := fmt.Sprintf("%v", id)
		if key == "" || key == "0" || seenEvidence[key] {
			return
		}
		seenEvidence[key] = true
		out.EvidenceID = append(out.EvidenceID, id)
		out.Info = true
	}
	var walk func(any)
	walk = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			for key, raw := range typed {
				lower := strings.ToLower(strings.TrimSpace(key))
				switch {
				case lower == "finding_id" || lower == "finding_ids":
					forEachIDValue(raw, func(id any) { addEvidence(id); out.Findings++ })
				case lower == "candidate_id" || lower == "candidate_ids":
					forEachIDValue(raw, func(id any) { addEvidence(id); out.Candidates++ })
				case lower == "observation_id" || lower == "observation_ids":
					forEachIDValue(raw, func(id any) { addEvidence(id); out.Facts++ })
				case lower == "evidence_id" || lower == "evidence_ids":
					forEachIDValue(raw, func(id any) { addEvidence(id) })
				case strings.Contains(lower, "candidate") || lower == "nuclei_hits":
					if n := positiveInt(raw); n > 0 {
						out.Candidates += n
						out.Info = true
					}
				case strings.Contains(lower, "finding"):
					if n := positiveInt(raw); n > 0 {
						out.Findings += n
						out.Info = true
					}
				case strings.Contains(lower, "fact") || lower == "observations" || lower == "observation_count" ||
					lower == "events" || lower == "assets_written":
					if n := positiveInt(raw); n > 0 {
						out.Facts += n
						out.Info = true
					}
				case lower == "added" || lower == "created" || lower == "inserted" || lower == "updated" ||
					lower == "imported" || lower == "ingested" || strings.HasPrefix(lower, "new_"):
					if n := positiveInt(raw); n > 0 {
						out.Facts += n
						out.Info = true
					}
				}
				walk(raw)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(value)
	return out
}

func forEachIDValue(raw any, fn func(any)) {
	switch typed := raw.(type) {
	case []any:
		for _, item := range typed {
			forEachIDValue(item, fn)
		}
	case string:
		if strings.TrimSpace(typed) != "" {
			if n, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64); err == nil {
				fn(n)
			} else {
				fn(typed)
			}
		}
	case float64:
		if typed > 0 {
			fn(int64(typed))
		}
	case json.Number:
		if n, err := typed.Int64(); err == nil && n > 0 {
			fn(n)
		}
	}
}

func positiveInt(raw any) int {
	switch typed := raw.(type) {
	case float64:
		if typed > 0 {
			return int(typed)
		}
	case int:
		if typed > 0 {
			return typed
		}
	case json.Number:
		if n, err := typed.Int64(); err == nil && n > 0 {
			return int(n)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(typed)); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func priorityTargetNewEvidence(
	target priorityResolvedTarget,
	before, after map[int64]db.AssetPriorityEvidenceWatermark,
	counts priorityResultCounts,
	targetCount int,
) (facts, candidates, findings int, evidenceIDs []any) {
	if b, ok := before[target.AssetID]; ok {
		if a, ok := after[target.AssetID]; ok {
			if delta := a.FindingCount - b.FindingCount; delta > 0 {
				findings += delta
			}
			if !a.Equal(b) {
				if facts == 0 {
					facts = 1
				}
			}
		}
	}
	share := func(value int) int {
		if value <= 0 {
			return 0
		}
		if targetCount <= 1 {
			return value
		}
		per := (value + targetCount - 1) / targetCount
		if per < 1 {
			per = 1
		}
		return per
	}
	if findings == 0 {
		findings = share(counts.Findings)
	}
	candidates = share(counts.Candidates)
	if counts.Facts > 0 {
		if shared := share(counts.Facts); shared > facts {
			facts = shared
		}
	}
	if targetCount == 1 {
		evidenceIDs = counts.EvidenceID
	}
	return facts, candidates, findings, evidenceIDs
}

func classifyPriorityToolResult(result actool.Result, callErr error, newInfo bool) (string, string) {
	if callErr != nil {
		return classifyPriorityErrorText(callErr.Error())
	}
	if result.IsError {
		return classifyPriorityErrorText(result.Flatten())
	}
	if newInfo {
		return "success", ""
	}
	return "success_no_new_info", ""
}

func classifyPriorityErrorText(text string) (string, string) {
	trimmed := priorityTrimText(strings.TrimSpace(text), 500)
	lower := strings.ToLower(text)
	for _, needle := range []string{"rate limit", "rate_limited", "too many requests", "too many attempts", "http 429", "status 429"} {
		if strings.Contains(lower, needle) {
			return "rate_limited", trimmed
		}
	}
	for _, needle := range []string{
		"connection refused", "connection reset", "i/o timeout", "no such host",
		"dial tcp", "dial udp", "context deadline exceeded", "network is unreachable",
	} {
		if strings.Contains(lower, needle) {
			return "failed", trimmed
		}
	}
	for _, needle := range []string{
		"blocked", "denied", "forbidden", "not permitted", "not allowed",
		"requires approval", "awaiting approval", "not approved",
		"out of scope", "outside scope", "outside the approved", "not in scope", "scope violation",
		"refused", "permission", "policy", "unauthorized", "not authorized",
	} {
		if strings.Contains(lower, needle) {
			return "blocked", trimmed
		}
	}
	return "failed", trimmed
}

func parsePriorityToolJSON(text string) any {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	var value any
	if err := json.Unmarshal([]byte(trimmed), &value); err == nil {
		return value
	}
	if start := strings.IndexAny(trimmed, "{"); start >= 0 {
		if end := strings.LastIndex(trimmed, "}"); end > start {
			if err := json.Unmarshal([]byte(trimmed[start:end+1]), &value); err == nil {
				return value
			}
		}
	}
	if start := strings.Index(trimmed, "["); start >= 0 {
		if end := strings.LastIndex(trimmed, "]"); end > start {
			if err := json.Unmarshal([]byte(trimmed[start:end+1]), &value); err == nil {
				return value
			}
		}
	}
	return nil
}

func classifyPriorityToolAction(toolName string, input json.RawMessage) (priorityActionClassification, bool) {
	name := strings.ToLower(strings.TrimSpace(toolName))
	switch name {
	case "report_finding":
		return priorityActionClassification{ActionType: "review_finding_evidence", Categories: []string{"finding_evidence"}}, true
	case "create_scan_job":
		return priorityActionClassification{ActionType: "run_scan_job", Categories: []string{"http_profile", "service_fingerprint", "technology", "tls", "scan_candidates"}}, true
	case "ingest_scan_output":
		return priorityActionClassification{ActionType: "ingest_observations", Categories: []string{"profile_fields", "http_profile", "service_fingerprint", "technology"}}, true
	case "ingest_bbot":
		return priorityActionClassification{ActionType: "ingest_observations", Categories: []string{"profile_fields", "subdomain", "service_fingerprint"}}, true
	case "ingest_asset_observations":
		return priorityActionClassification{ActionType: "ingest_observations", Categories: []string{"profile_fields"}}, true
	}
	if name == "bash" || name == "shell" || strings.HasSuffix(name, "__bash") {
		return classifyPriorityBashAction(priorityBashCommand(input))
	}
	if !strings.HasPrefix(name, "mcp__") && isInternalPriorityReadTool(name) {
		return priorityActionClassification{}, false
	}
	return classifyPriorityToolName(name)
}

func isInternalPriorityReadTool(name string) bool {
	for _, prefix := range []string{
		"list_", "get_", "search_", "node_", "graph_", "lease_", "wait_", "task_",
		"knowledge_", "expand_", "goal_", "prove_", "steer_", "kill_", "set_",
		"add_", "record_", "impact_", "read", "write", "edit", "glob", "grep",
	} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func classifyPriorityToolName(name string) (priorityActionClassification, bool) {
	switch {
	case containsAnyToken(name, "nuclei", "vuln_scan", "vulnscan", "verify_finding", "exploit", "poc"):
		return priorityActionClassification{ActionType: "review_finding_evidence", Categories: []string{"finding_evidence", "vulnerability_template"}}, true
	case containsAnyToken(name, "nmap", "masscan", "zmap", "rustscan", "naabu", "port_scan", "portscan", "service_scan", "banner", "netcat"):
		return priorityActionClassification{ActionType: "refresh_service_fingerprint", Categories: []string{"service_fingerprint", "banner", "version", "open_port"}}, true
	case containsAnyToken(name, "browser", "navigate", "screenshot", "crawl", "spider", "playwright"):
		return priorityActionClassification{ActionType: "refresh_http_observation", Categories: []string{"http_page", "content", "technology"}}, true
	case containsAnyToken(name, "webfetch", "web_fetch", "fetch_url", "http_request", "http_get", "http_post", "httpx", "curl", "probe_http", "web_probe"):
		return priorityActionClassification{ActionType: "refresh_http_observation", Categories: []string{"http_page", "status", "headers", "technology", "tls"}}, true
	case containsAnyToken(name, "subfinder", "amass", "assetfinder", "whois", "dns", "shodan", "fofa", "censys", "hunter", "osint", "passive", "recon"):
		return priorityActionClassification{ActionType: "review_profile_gaps", Categories: []string{"profile_fields", "subdomain", "dns"}}, true
	case strings.Contains(name, "scan"):
		return priorityActionClassification{ActionType: "run_scan_job", Categories: []string{"http_profile", "service_fingerprint", "technology", "tls"}}, true
	default:
		return priorityActionClassification{}, false
	}
}

func containsAnyToken(value string, tokens ...string) bool {
	for _, token := range tokens {
		if strings.Contains(value, token) {
			return true
		}
	}
	return false
}

func priorityBashCommand(input json.RawMessage) string {
	var value any
	if err := json.Unmarshal(input, &value); err != nil {
		return ""
	}
	var command string
	var walk func(any)
	walk = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			for key, raw := range typed {
				lower := strings.ToLower(key)
				if (lower == "command" || lower == "cmd") && command == "" {
					if text, ok := raw.(string); ok {
						command = text
					}
				}
				walk(raw)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(value)
	return command
}

func classifyPriorityBashAction(command string) (priorityActionClassification, bool) {
	command = strings.TrimSpace(command)
	if command == "" {
		return priorityActionClassification{}, false
	}
	if priorityCommandHas(command, "nuclei", "nikto", "sqlmap") {
		return priorityActionClassification{ActionType: "review_finding_evidence", Categories: []string{"finding_evidence", "vulnerability_template"}}, true
	}
	if priorityCommandHas(command, "nmap", "masscan", "zmap", "rustscan", "naabu", "nc", "netcat") {
		return priorityActionClassification{ActionType: "refresh_service_fingerprint", Categories: []string{"service_fingerprint", "banner", "version", "open_port"}}, true
	}
	if priorityCommandHas(command, "ffuf", "gobuster", "feroxbuster", "dirsearch", "wfuzz") {
		return priorityActionClassification{ActionType: "refresh_http_observation", Categories: []string{"http_page", "content", "technology"}}, true
	}
	if priorityCommandHas(command, "curl", "wget", "httpx", "iwr", "invoke-webrequest", "invoke-restmethod") {
		return priorityActionClassification{ActionType: "refresh_http_observation", Categories: []string{"http_page", "status", "headers", "technology", "tls"}}, true
	}
	if priorityCommandHas(command, "subfinder", "amass", "assetfinder", "whois", "dig", "nslookup", "theharvester", "shodan", "fofa", "hunter") {
		return priorityActionClassification{ActionType: "review_profile_gaps", Categories: []string{"profile_fields", "subdomain", "dns"}}, true
	}
	return priorityActionClassification{}, false
}

func priorityCommandHas(command string, tokens ...string) bool {
	wanted := make(map[string]bool, len(tokens))
	for _, token := range tokens {
		wanted[token] = true
	}
	for _, field := range strings.Fields(command) {
		clean := strings.Trim(field, "\"'`;|&()<>")
		if idx := strings.LastIndexAny(clean, `/\`); idx >= 0 {
			clean = clean[idx+1:]
		}
		clean = strings.ToLower(clean)
		if wanted[clean] {
			return true
		}
		for _, suffix := range []string{".exe", ".sh", ".py"} {
			if strings.HasSuffix(clean, suffix) && wanted[strings.TrimSuffix(clean, suffix)] {
				return true
			}
		}
	}
	return false
}

func extractPriorityTargetsFromJSON(raw []byte) priorityTargetExtraction {
	var out priorityTargetExtraction
	if len(raw) == 0 {
		return out
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return out
	}
	seenAsset := map[int64]bool{}
	seenRef := map[int64]bool{}
	seenTarget := map[string]bool{}
	addAsset := func(id int64) {
		if id <= 0 || seenAsset[id] || len(out.AssetIDs) >= 32 {
			return
		}
		seenAsset[id] = true
		out.AssetIDs = append(out.AssetIDs, id)
	}
	addRef := func(id int64) {
		if id <= 0 || seenRef[id] || len(out.RefIDs) >= 32 {
			return
		}
		seenRef[id] = true
		out.RefIDs = append(out.RefIDs, id)
	}
	addTargetString := func(text string) {
		if ref, ok := parsePriorityTargetString(text); ok {
			key := ref.Kind + "|" + ref.URL + "|" + ref.HostPort + "|" + ref.Host
			if !seenTarget[key] && len(out.Targets) < 16 {
				seenTarget[key] = true
				out.Targets = append(out.Targets, ref)
			}
		}
	}
	var walk func(any)
	walk = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			for key, raw := range typed {
				lower := strings.ToLower(strings.TrimSpace(key))
				switch lower {
				case "asset_id", "asset_ids", "tested_asset_ids":
					forEachInt64(raw, addAsset)
				case "asset_ref_id", "asset_ref_ids", "ref_id", "ref_ids":
					forEachInt64(raw, addRef)
				case "url", "urls", "final_url", "base_url", "endpoint", "endpoints",
					"target", "targets", "host", "hosts", "hostname", "hostnames",
					"domain", "domains", "ip", "ips", "ip_address", "ip_addresses",
					"address", "addresses", "root_domain", "root_domains", "subdomain", "subdomains":
					forEachString(raw, addTargetString)
				}
				walk(raw)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(value)
	return out
}

func forEachInt64(raw any, fn func(int64)) {
	switch typed := raw.(type) {
	case []any:
		for _, item := range typed {
			forEachInt64(item, fn)
		}
	case float64:
		if typed > 0 {
			fn(int64(typed))
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64); err == nil {
			fn(n)
		}
	case json.Number:
		if n, err := typed.Int64(); err == nil {
			fn(n)
		}
	}
}

func forEachString(raw any, fn func(string)) {
	switch typed := raw.(type) {
	case []any:
		for _, item := range typed {
			forEachString(item, fn)
		}
	case string:
		if value := strings.TrimSpace(typed); value != "" {
			fn(value)
		}
	}
}

func parsePriorityTargetString(raw string) (priorityTargetRef, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n") {
		return priorityTargetRef{}, false
	}
	if strings.Contains(raw, "://") {
		key := normalizePriorityURL(raw)
		if key == "" {
			return priorityTargetRef{}, false
		}
		parsed, err := url.Parse(key)
		if err != nil || parsed.Host == "" {
			return priorityTargetRef{}, false
		}
		host := strings.ToLower(parsed.Hostname())
		port := 0
		if portText := parsed.Port(); portText != "" {
			port, _ = strconv.Atoi(portText)
		}
		hostPort := ""
		if port > 0 && host != "" {
			hostPort = strings.ToLower(net.JoinHostPort(host, strconv.Itoa(port)))
		}
		return priorityTargetRef{
			Kind: "url", URL: key, MatchURL: strings.ToLower(strings.TrimRight(key, "/")),
			Host: host, HostPort: hostPort, Port: port,
		}, true
	}
	base := raw
	proto := ""
	if idx := strings.Index(raw, "/"); idx > 0 {
		candidateProto := strings.ToLower(strings.TrimSpace(raw[idx+1:]))
		if candidateProto == "tcp" || candidateProto == "udp" {
			proto = candidateProto
			base = raw[:idx]
		}
	}
	if host, portText, err := net.SplitHostPort(base); err == nil {
		port, _ := strconv.Atoi(portText)
		if port <= 0 || port > 65535 {
			return priorityTargetRef{}, false
		}
		host = strings.ToLower(strings.Trim(host, "[]"))
		if host == "" {
			return priorityTargetRef{}, false
		}
		hostPort := strings.ToLower(net.JoinHostPort(host, strconv.Itoa(port)))
		if proto == "" {
			proto = "tcp"
		}
		return priorityTargetRef{Kind: "hostport", Host: host, HostPort: hostPort, Port: port, Proto: proto}, true
	}
	host := strings.ToLower(strings.Trim(base, "[]"))
	if host == "" || strings.ContainsAny(host, "/\\") {
		return priorityTargetRef{}, false
	}
	if !strings.Contains(host, ".") && !strings.Contains(host, ":") && host != "localhost" {
		return priorityTargetRef{}, false
	}
	return priorityTargetRef{Kind: "host", Host: host}, true
}

func resolvePriorityActionTargets(store *db.AssetStore, taskID int64, extraction priorityTargetExtraction) ([]priorityResolvedTarget, error) {
	if store == nil {
		return nil, nil
	}
	assetSet := map[int64]bool{}
	assetOrder := make([]int64, 0)
	addAsset := func(id int64) {
		if id <= 0 || assetSet[id] {
			return
		}
		assetSet[id] = true
		assetOrder = append(assetOrder, id)
	}
	if len(extraction.AssetIDs) > 0 {
		ids, err := store.FilterExternalPriorityAssetIDs(taskID, extraction.AssetIDs)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			addAsset(id)
		}
	}
	if len(extraction.RefIDs) > 0 {
		ids, err := store.ResolveExternalPriorityAssetRefs(taskID, extraction.RefIDs)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			addAsset(id)
		}
	}
	type resolvedRaw struct {
		target  priorityTargetRef
		assetID int64
	}
	rawTargets := make([]resolvedRaw, 0, len(extraction.Targets))
	for _, target := range extraction.Targets {
		assetID, err := store.ResolveExternalAssetForPriorityTarget(taskID, db.AssetPriorityTargetQuery{
			URL: target.MatchURL, Host: target.Host, HostPort: target.HostPort, Port: target.Port,
		})
		if err != nil {
			return nil, err
		}
		if assetID > 0 {
			rawTargets = append(rawTargets, resolvedRaw{target: target, assetID: assetID})
			addAsset(assetID)
		}
	}
	if len(assetOrder) == 0 {
		return nil, nil
	}
	refs, err := store.AssetPriorityEntryRefs(assetOrder)
	if err != nil {
		return nil, err
	}
	refsByAsset := map[int64][]db.AssetPriorityEntryRef{}
	for _, ref := range refs {
		refsByAsset[ref.AssetID] = append(refsByAsset[ref.AssetID], ref)
	}
	out := make([]priorityResolvedTarget, 0, len(assetOrder))
	seen := map[string]bool{}
	addResolved := func(item priorityResolvedTarget) {
		key := fmt.Sprintf("%d|%s|%s", item.AssetID, item.EntryKind, item.EntryKey)
		if seen[key] || len(out) >= 16 {
			return
		}
		seen[key] = true
		out = append(out, item)
	}
	targetedAssets := map[int64]bool{}
	for _, raw := range rawTargets {
		targetedAssets[raw.assetID] = true
		assetRefs := refsByAsset[raw.assetID]
		switch raw.target.Kind {
		case "url":
			item := priorityResolvedTarget{AssetID: raw.assetID, EntryKind: "web_endpoint", EntryKey: raw.target.URL}
			for i := range assetRefs {
				if assetRefs[i].EntryKind == "web_endpoint" && strings.EqualFold(assetRefs[i].EntryKey, raw.target.URL) {
					scoreID := assetRefs[i].ScoreID
					item.ScoreID = &scoreID
					break
				}
			}
			addResolved(item)
		case "hostport":
			item := priorityResolvedTarget{AssetID: raw.assetID, EntryKind: "network_service",
				EntryKey: raw.target.HostPort + "/" + raw.target.Proto}
			if ref, ok := matchPriorityServiceRef(assetRefs, raw.target); ok {
				scoreID := ref.ScoreID
				item.EntryKey = ref.EntryKey
				item.ScoreID = &scoreID
			}
			addResolved(item)
		default:
			kind, key, scoreID := pickPriorityEntryRef(assetRefs)
			addResolved(priorityResolvedTarget{AssetID: raw.assetID, EntryKind: kind, EntryKey: key, ScoreID: scoreID})
		}
	}
	for _, assetID := range assetOrder {
		if targetedAssets[assetID] {
			continue
		}
		kind, key, scoreID := pickPriorityEntryRef(refsByAsset[assetID])
		addResolved(priorityResolvedTarget{AssetID: assetID, EntryKind: kind, EntryKey: key, ScoreID: scoreID})
	}
	return out, nil
}

func matchPriorityServiceRef(refs []db.AssetPriorityEntryRef, target priorityTargetRef) (db.AssetPriorityEntryRef, bool) {
	prefix := strings.ToLower(target.HostPort) + "/"
	var suffixMatch *db.AssetPriorityEntryRef
	for i := range refs {
		if refs[i].EntryKind != "network_service" {
			continue
		}
		key := strings.ToLower(refs[i].EntryKey)
		if strings.HasPrefix(key, prefix) {
			return refs[i], true
		}
		if target.Port > 0 {
			suffix := ":" + strconv.Itoa(target.Port) + "/" + target.Proto
			if strings.HasSuffix(key, suffix) {
				if suffixMatch != nil {
					suffixMatch = nil
					break
				}
				copyRef := refs[i]
				suffixMatch = &copyRef
			}
		}
	}
	if suffixMatch != nil {
		return *suffixMatch, true
	}
	return db.AssetPriorityEntryRef{}, false
}

func pickPriorityEntryRef(refs []db.AssetPriorityEntryRef) (string, string, *int64) {
	if len(refs) == 1 {
		scoreID := refs[0].ScoreID
		return refs[0].EntryKind, refs[0].EntryKey, &scoreID
	}
	for i := range refs {
		if refs[i].EntryKind == "asset" && refs[i].EntryKey == "self" {
			scoreID := refs[i].ScoreID
			return refs[i].EntryKind, refs[i].EntryKey, &scoreID
		}
	}
	if len(refs) > 0 {
		scoreID := refs[0].ScoreID
		return refs[0].EntryKind, refs[0].EntryKey, &scoreID
	}
	return "asset", "self", nil
}
