package db

import (
	"database/sql"
	"fmt"
	"log"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

// scanPriorityPort is one open port carried by an IP observation.
type scanPriorityPort struct {
	Port     int
	Protocol string
}

// scanPriorityActionDraft accumulates the entry-scoped effect of one native
// scan result batch. Drafts are collected inside the ingestion transaction
// and written after commit so the action-log trigger cannot contend with the
// scan-result row locks.
type scanPriorityActionDraft struct {
	AssetID    int64
	RawURL     string
	ServiceKey string
	EntryKind  string
	EntryKey   string
	ActionType string
	Categories []string
	Facts      int
	Candidates int
	Evidence   []any
	ObservedAt time.Time
	LookupKeys []string
}

type scanPriorityCandidateRef struct {
	AssetKey    string
	CandidateID int64
	Engine      string
	ObservedAt  time.Time
}

type scanPriorityActionCollector struct {
	db          *DB
	jobID       int64
	runID       int64
	taskID      sql.NullInt64
	inputKey    string
	drafts      []*scanPriorityActionDraft
	byKey       map[string]*scanPriorityActionDraft
	byLookup    map[string][]*scanPriorityActionDraft
	pendingCand []scanPriorityCandidateRef
}

func newScanPriorityActionCollector(db *DB, jobID, runID int64, taskID sql.NullInt64, inputKey string) *scanPriorityActionCollector {
	return &scanPriorityActionCollector{
		db: db, jobID: jobID, runID: runID, taskID: taskID, inputKey: strings.TrimSpace(inputKey),
		byKey: map[string]*scanPriorityActionDraft{}, byLookup: map[string][]*scanPriorityActionDraft{},
	}
}

func (c *scanPriorityActionCollector) observe(applied observationApplied, engine string, obs scan.ScanObservation) {
	if c == nil {
		return
	}
	actionType, categories := classifyScanPriorityAction(engine, obs.Kind)
	if applied.Asset && applied.AssetID > 0 {
		type target struct{ rawURL, serviceKey string }
		targets := make([]target, 0, 1+len(applied.OpenPorts))
		if applied.URL != "" && NormalizeAssetPriorityURL(applied.URL) != "" {
			targets = append(targets, target{rawURL: applied.URL})
		} else {
			proto := applied.Protocol
			if proto == "" {
				proto = "tcp"
			}
			seen := map[string]bool{}
			if applied.Host != "" && applied.Port > 0 {
				key := scanPriorityServiceKey(applied.Host, applied.Port, proto)
				seen[key] = true
				targets = append(targets, target{serviceKey: key})
			}
			if applied.AssetType == "ip" {
				for i, port := range applied.OpenPorts {
					if i >= 12 {
						break
					}
					if port.Port <= 0 || port.Port > 65535 {
						continue
					}
					portProto := port.Protocol
					if portProto == "" {
						portProto = "tcp"
					}
					key := scanPriorityServiceKey(applied.Host, port.Port, portProto)
					if key == "" || seen[key] {
						continue
					}
					seen[key] = true
					targets = append(targets, target{serviceKey: key})
				}
			}
		}
		if len(targets) == 0 {
			targets = append(targets, target{})
		}
		for _, item := range targets {
			kind, key := ResolveAssetPriorityEntryKeyFromRefs(nil, item.rawURL, item.serviceKey)
			draftKey := fmt.Sprintf("%d|%s|%s|%s", applied.AssetID, kind, key, actionType)
			draft := c.byKey[draftKey]
			if draft == nil {
				draft = &scanPriorityActionDraft{
					AssetID: applied.AssetID, RawURL: item.rawURL, ServiceKey: item.serviceKey,
					EntryKind: kind, EntryKey: key, ActionType: actionType,
					Categories: append([]string(nil), categories...),
				}
				c.byKey[draftKey] = draft
				c.drafts = append(c.drafts, draft)
				c.indexDraft(draft, obs.AssetKey, applied)
				c.attachPendingCandidates(draft)
			}
			draft.Facts++
			if !obs.ObservedAt.IsZero() && (draft.ObservedAt.IsZero() || obs.ObservedAt.Before(draft.ObservedAt)) {
				draft.ObservedAt = obs.ObservedAt
			}
			if applied.Candidate && applied.CandidateID > 0 {
				c.addCandidate(draft, applied.CandidateID)
			}
		}
		return
	}
	if applied.Candidate {
		var matched *scanPriorityActionDraft
		for _, lookup := range priorityLookupKeys(obs.AssetKey) {
			if drafts := c.byLookup[lookup]; len(drafts) > 0 {
				matched = drafts[0]
				break
			}
		}
		if matched != nil {
			c.addCandidate(matched, applied.CandidateID)
			if !obs.ObservedAt.IsZero() && matched.ObservedAt.IsZero() {
				matched.ObservedAt = obs.ObservedAt
			}
			return
		}
		c.pendingCand = append(c.pendingCand, scanPriorityCandidateRef{
			AssetKey: obs.AssetKey, CandidateID: applied.CandidateID,
			Engine: engine, ObservedAt: obs.ObservedAt,
		})
	}
}

func (c *scanPriorityActionCollector) indexDraft(draft *scanPriorityActionDraft, assetKey string, applied observationApplied) {
	seen := map[string]bool{}
	for _, raw := range []string{assetKey, applied.URL, applied.Host} {
		for _, key := range priorityLookupKeys(raw) {
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			draft.LookupKeys = append(draft.LookupKeys, key)
			found := false
			for _, existing := range c.byLookup[key] {
				if existing == draft {
					found = true
					break
				}
			}
			if !found {
				c.byLookup[key] = append(c.byLookup[key], draft)
			}
		}
	}
}

func (c *scanPriorityActionCollector) addCandidate(draft *scanPriorityActionDraft, candidateID int64) {
	draft.Candidates++
	if candidateID > 0 {
		draft.Evidence = append(draft.Evidence, candidateID)
	}
}

func (c *scanPriorityActionCollector) attachPendingCandidates(draft *scanPriorityActionDraft) {
	if len(c.pendingCand) == 0 {
		return
	}
	keys := make(map[string]bool, len(draft.LookupKeys))
	for _, key := range draft.LookupKeys {
		keys[key] = true
	}
	remaining := c.pendingCand[:0]
	for _, pending := range c.pendingCand {
		matched := false
		for _, key := range priorityLookupKeys(pending.AssetKey) {
			if keys[key] {
				matched = true
				break
			}
		}
		if matched {
			c.addCandidate(draft, pending.CandidateID)
			if draft.ObservedAt.IsZero() {
				draft.ObservedAt = pending.ObservedAt
			}
			continue
		}
		remaining = append(remaining, pending)
	}
	c.pendingCand = remaining
}

func (c *scanPriorityActionCollector) record(engine, status, errText string) {
	c.recordWithFallback(engine, status, errText, true)
}

// recordPartial persists the actions derived from one intermediate result
// chunk. The input-key fallback is skipped so every chunk does not log a
// duplicate no-op action for the same input target.
func (c *scanPriorityActionCollector) recordPartial(engine string) {
	c.recordWithFallback(engine, scan.RunStatusSucceeded, "", false)
}

func (c *scanPriorityActionCollector) recordWithFallback(engine, status, errText string, includeFallback bool) {
	if c == nil || c.db == nil {
		return
	}
	as := c.db.Assets()
	if as == nil {
		return
	}
	failed := status == scan.RunStatusFailed || status == scan.RunStatusCancelled
	executedAt := time.Now().UTC()

	if includeFallback && len(c.drafts) == 0 && len(c.pendingCand) == 0 && c.inputKey != "" {
		if query, serviceKey, ok := parseScanPriorityTarget(c.inputKey); ok {
			if assetID, err := as.ResolveExternalAssetForPriorityTarget(0, query); err == nil && assetID > 0 {
				actionType, categories := classifyScanPriorityAction(engine, "asset")
				kind, key, _ := as.ResolveAssetPriorityEntryKey(assetID, query.URL, serviceKey)
				draft := &scanPriorityActionDraft{
					AssetID: assetID, RawURL: query.URL, ServiceKey: serviceKey,
					EntryKind: kind, EntryKey: key, ActionType: actionType,
					Categories: categories, ObservedAt: executedAt,
				}
				c.recordDraft(as, draft, failed, errText)
			}
		}
	}
	for _, pending := range c.pendingCand {
		query, serviceKey, ok := parseScanPriorityTarget(pending.AssetKey)
		if !ok {
			continue
		}
		assetID, err := as.ResolveExternalAssetForPriorityTarget(0, query)
		if err != nil || assetID <= 0 {
			continue
		}
		actionType, categories := classifyScanPriorityAction(pending.Engine, "candidate")
		kind, key, _ := as.ResolveAssetPriorityEntryKey(assetID, query.URL, serviceKey)
		draft := &scanPriorityActionDraft{
			AssetID: assetID, RawURL: query.URL, ServiceKey: serviceKey,
			EntryKind: kind, EntryKey: key, ActionType: actionType,
			Categories: categories, Candidates: 1,
			ObservedAt: pending.ObservedAt,
		}
		if pending.CandidateID > 0 {
			draft.Evidence = []any{pending.CandidateID}
		}
		c.recordDraft(as, draft, false, "")
	}
	for _, draft := range c.drafts {
		kind, key, err := as.ResolveAssetPriorityEntryKey(draft.AssetID, draft.RawURL, draft.ServiceKey)
		if err == nil {
			draft.EntryKind = kind
			draft.EntryKey = key
		}
		c.recordDraft(as, draft, failed, errText)
	}
}

func (c *scanPriorityActionCollector) recordDraft(as *AssetStore, draft *scanPriorityActionDraft, failed bool, errText string) {
	result := "success"
	errorText := ""
	switch {
	case failed && draft.Facts+draft.Candidates == 0:
		result = "failed"
		errorText = strings.TrimSpace(errText)
		if errorText == "" {
			errorText = "scan work item failed"
		}
	case draft.Facts+draft.Candidates == 0:
		result = "success_no_new_info"
	}
	executedAt := draft.ObservedAt
	if executedAt.IsZero() {
		executedAt = time.Now().UTC()
	}
	var taskID *int64
	if c.taskID.Valid && c.taskID.Int64 > 0 {
		value := c.taskID.Int64
		taskID = &value
	}
	durationMS := 0
	input := AssetEntryActionInput{
		ActionID: fmt.Sprintf("scan-job:%d/run:%d", c.jobID, c.runID),
		AssetID:  draft.AssetID, EntryKind: draft.EntryKind, EntryKey: draft.EntryKey,
		TaskID: taskID, ActionType: draft.ActionType, CheckCategories: draft.Categories,
		Result: result, ExecutedAt: &executedAt,
		NewEvidenceIDs: draft.Evidence, NewFactCount: draft.Facts, NewCandidateCount: draft.Candidates,
		DurationMS: &durationMS, ErrorText: errorText,
	}
	if _, err := as.RecordAssetEntryAction(input); err != nil {
		log.Printf("[asset-priority] record scan action job=%d run=%d asset=%d: %v", c.jobID, c.runID, draft.AssetID, err)
	}
}

func scanPriorityServiceKey(host string, port int, protocol string) string {
	host = strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if host == "" || port <= 0 || port > 65535 {
		return ""
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		protocol = "tcp"
	}
	return net.JoinHostPort(host, strconv.Itoa(port)) + "/" + protocol
}

func priorityLookupKeys(raw string) []string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return nil
	}
	out := make([]string, 0, 4)
	add := func(value string) {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			return
		}
		for _, existing := range out {
			if existing == value {
				return
			}
		}
		out = append(out, value)
	}
	add(raw)
	add(strings.TrimRight(raw, "/"))
	if strings.Contains(raw, "://") {
		if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" {
			add(parsed.Hostname())
		}
		return out
	}
	base := raw
	if idx := strings.Index(raw, "/"); idx > 0 {
		base = raw[:idx]
	}
	if host, _, err := net.SplitHostPort(base); err == nil {
		add(host)
	} else {
		add(strings.Trim(base, "[]"))
	}
	return out
}

func parseScanPriorityTarget(raw string) (AssetPriorityTargetQuery, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return AssetPriorityTargetQuery{}, "", false
	}
	if strings.Contains(raw, "://") {
		normalized := NormalizeAssetPriorityURL(raw)
		if normalized == "" {
			return AssetPriorityTargetQuery{}, "", false
		}
		parsed, _ := url.Parse(normalized)
		host := ""
		port := 0
		if parsed != nil {
			host = strings.ToLower(parsed.Hostname())
			if portText := parsed.Port(); portText != "" {
				port, _ = strconv.Atoi(portText)
			}
		}
		urlKey := strings.ToLower(strings.TrimRight(normalized, "/"))
		hostPort := ""
		serviceKey := ""
		if host != "" && port > 0 {
			hostPort = strings.ToLower(net.JoinHostPort(host, strconv.Itoa(port)))
			serviceKey = hostPort + "/tcp"
		}
		return AssetPriorityTargetQuery{URL: urlKey, Host: host, HostPort: hostPort, Port: port}, serviceKey, true
	}
	base := raw
	protocol := ""
	if idx := strings.Index(raw, "/"); idx > 0 {
		candidate := strings.ToLower(strings.TrimSpace(raw[idx+1:]))
		if candidate == "tcp" || candidate == "udp" {
			protocol = candidate
			base = raw[:idx]
		}
	}
	if host, portText, err := net.SplitHostPort(base); err == nil {
		port, _ := strconv.Atoi(portText)
		host = strings.ToLower(strings.Trim(host, "[]"))
		if host == "" || port <= 0 || port > 65535 {
			return AssetPriorityTargetQuery{}, "", false
		}
		if protocol == "" {
			protocol = "tcp"
		}
		hostPort := strings.ToLower(net.JoinHostPort(host, strconv.Itoa(port)))
		return AssetPriorityTargetQuery{Host: host, HostPort: hostPort, Port: port}, hostPort + "/" + protocol, true
	}
	host := strings.ToLower(strings.Trim(base, "[]"))
	if host == "" || strings.ContainsAny(host, " \t\r\n") {
		return AssetPriorityTargetQuery{}, "", false
	}
	return AssetPriorityTargetQuery{Host: host}, "", true
}

func classifyScanPriorityAction(engine, obsKind string) (string, []string) {
	engine = strings.ToLower(strings.TrimSpace(engine))
	kind := strings.ToLower(strings.TrimSpace(obsKind))
	switch {
	case scanTextHasAny(engine, "nuclei", "vuln", "poc"):
		return "review_finding_evidence", []string{"finding_evidence", "vulnerability_template"}
	case scanTextHasAny(engine, "nmap", "naabu", "masscan", "zmap", "rustscan", "portscan", "fingerprintx"):
		return "refresh_service_fingerprint", []string{"service_fingerprint", "banner", "version", "open_port"}
	case scanTextHasAny(engine, "httpx", "katana", "rad", "ffuf", "trufflehog", "web-fingerprint"):
		return "refresh_http_observation", []string{"http_profile", "status", "headers", "technology", "tls"}
	case scanTextHasAny(engine, "subfinder", "dnsx", "urls", "gau", "passive", "dns"):
		return "review_profile_gaps", []string{"profile_fields", "subdomain", "dns"}
	case kind == "candidate":
		return "review_finding_evidence", []string{"finding_evidence"}
	default:
		return "run_scan_job", []string{"profile_fields", "http_profile", "service_fingerprint", "technology"}
	}
}

func scanTextHasAny(value string, tokens ...string) bool {
	for _, token := range tokens {
		if strings.Contains(value, token) {
			return true
		}
	}
	return false
}
