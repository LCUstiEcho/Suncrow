package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const maxUnlockedChains = 6

// UnlockedChain is a deterministic, graph-derived lead: verified capability or
// finding -> next hop. It is never evidence, a finding or a proof; every field
// is framed as untrusted derived data when shown to the planner.
type UnlockedChain struct {
	RuleID        string   `json:"rule_id"`
	Priority      int      `json:"priority"`
	Host          string   `json:"host,omitempty"`
	Summary       string   `json:"summary"`
	Prerequisites []string `json:"prerequisites"`
	NextStep      string   `json:"next_step"`
	EvidenceIDs   []int64  `json:"evidence_ids"`
	Provenance    string   `json:"provenance"`
}

func chainText(n *db.Node) (summary, detail, evidence string) {
	if n == nil {
		return "", "", ""
	}
	var p map[string]any
	if json.Unmarshal(n.Payload, &p) != nil {
		return "", "", ""
	}
	summary, _ = p["summary"].(string)
	detail, _ = p["detail"].(string)
	evidence, _ = p["evidence"].(string)
	return summary, detail, evidence
}

func splitHostPortLoose(raw string) (string, string, error) {
	i := strings.LastIndexByte(raw, ':')
	if i <= 0 || strings.Contains(raw[:i], ":") || strings.HasPrefix(raw, "[") {
		return raw, "", nil
	}
	return raw[:i], raw[i+1:], nil
}

func containsChainWord(low string, words ...string) bool {
	fields := strings.FieldsFunc(low, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	for _, w := range words {
		if slices.Contains(fields, strings.ToLower(strings.TrimSpace(w))) {
			return true
		}
	}
	return false
}

func chainSafeLabel(s string, maxRunes int) string {
	s = foldScopeLine(s, maxRunes)
	return redactPassiveText(s)
}

func isAlreadyOpenKeyword(openTexts []string, host string, keywords ...string) bool {
	for _, txt := range openTexts {
		if host != "" && !strings.Contains(txt, host) {
			continue
		}
		for _, kw := range keywords {
			kw = strings.ToLower(strings.TrimSpace(kw))
			if kw == "" {
				continue
			}
			if strings.ContainsAny(kw, " _-") {
				if strings.Contains(txt, kw) {
					return true
				}
				continue
			}
			if containsChainWord(txt, kw) {
				return true
			}
		}
	}
	return false
}

// perceiveUnlockedChains evaluates a small set of deterministic, high-confidence
// rules over verified capabilities, actionable findings and open intents. It never
// reads or emits credential values, never turns similarity into a merge, and
// suppresses chains already covered by an open intent.
//
// Entity binding is strict: hosts come only from server-resolved asset anchors
// (nodeHosts) and, for facts, a consistent observation_scope.host. Free text is
// never parsed for a host, and a missing, contradictory or ambiguous binding
// produces a gap instead of a cross-host/cross-actor bridge. Self-reported
// observation_scope.actor values are not treated as verified identities.
func perceiveUnlockedChains(facts, findings, openIntents []*db.Node, assessments map[int64]db.FindingAssessment, nodeHosts map[int64][]string, capabilityValid map[int64]bool) []UnlockedChain {
	openTexts := make([]string, 0, len(openIntents))
	for _, in := range openIntents {
		summ, _, _ := chainText(in)
		if strings.TrimSpace(summ) != "" {
			openTexts = append(openTexts, strings.ToLower(summ))
		}
	}

	type capRef struct {
		id   int64
		cap  capabilityPayload
		host string
	}
	var held, required []capRef
	for _, f := range facts {
		if f == nil {
			continue
		}
		cp, ok := isCapabilityNode(f)
		if !ok {
			continue
		}
		host := strictNodeHost(f, nodeHosts[f.ID])
		switch strings.ToLower(strings.TrimSpace(cp.Status)) {
		case "held":
			// Effective verification is recomputed from current task-local
			// evidence by the caller; the persisted payload flag is not trusted.
			if capabilityValid[f.ID] {
				held = append(held, capRef{id: f.ID, cap: cp, host: host})
			}
		case "required":
			required = append(required, capRef{id: f.ID, cap: cp, host: host})
		}
	}

	// Actionable findings indexed by coarse class and structured host. A finding
	// without a DB-resolved asset host produces no host-specific chain.
	type findRef struct {
		id   int64
		host string
		text string
	}
	var ssrfFindings, objectFindings []findRef
	for _, fd := range findings {
		if fd == nil {
			continue
		}
		var p map[string]any
		if json.Unmarshal(fd.Payload, &p) != nil {
			continue
		}
		if !findingOpenForAction(fd, assessments) {
			continue
		}
		assessment := findingAssessmentFor(fd, assessments)
		if len(assessment.Hosts) == 0 {
			continue
		}
		vc, _ := p["vulnclass"].(string)
		summ, detail, _ := chainText(fd)
		low := strings.ToLower(vc + " " + summ + " " + detail)
		isSSRF := strings.Contains(low, "ssrf") || strings.Contains(low, "server-side request") ||
			strings.Contains(low, "server side request")
		isObject := containsChainWord(low, "idor", "bola") || strings.Contains(low, "broken object") ||
			strings.Contains(low, "broken access control") || strings.Contains(low, "access control")
		if !isSSRF && !isObject {
			continue
		}
		seenHost := map[string]bool{}
		for _, raw := range assessment.Hosts {
			host := canonicalEntityHost(raw)
			if host == "" || seenHost[host] {
				continue
			}
			seenHost[host] = true
			if isSSRF {
				ssrfFindings = append(ssrfFindings, findRef{id: fd.ID, host: host, text: summ})
			}
			if isObject {
				objectFindings = append(objectFindings, findRef{id: fd.ID, host: host, text: summ})
			}
		}
	}

	var chains []UnlockedChain
	const provenanceNote = "derived_from_graph: deterministic lead, not a finding or proof; verify with recorded evidence before reporting"
	seen := map[string]bool{}
	add := func(c UnlockedChain) {
		key := c.RuleID + "|" + c.Host + "|" + fmt.Sprint(c.EvidenceIDs)
		if seen[key] {
			return
		}
		seen[key] = true
		chains = append(chains, c)
	}

	// Rule 1: capability bridge (verified held -> open required). A bridge is
	// emitted only when exactly one verified held capability is bound to the
	// same structured host, holder and action verb; otherwise the missing
	// binding is surfaced as a gap and the first held capability is never
	// substituted.
	for _, r := range required {
		verb := strings.TrimSpace(r.cap.Verb)
		obj := strings.TrimSpace(r.cap.Object)
		if verb == "" && obj == "" {
			continue
		}
		if isAlreadyOpenKeyword(openTexts, r.host, verb, obj) {
			continue
		}
		holder := strings.TrimSpace(r.cap.Holder)
		var matches []capRef
		if r.host != "" && holder != "" && verb != "" {
			for _, h := range held {
				if h.id == r.id || h.host == "" || h.host != r.host {
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(h.cap.Holder), holder) {
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(h.cap.Verb), verb) {
					continue
				}
				matches = append(matches, h)
			}
		}
		evidence := []int64{r.id}
		prereq := []string{fmt.Sprintf("required(%s:%s:%s)", chainSafeLabel(r.cap.Holder, 48), chainSafeLabel(verb, 48), chainSafeLabel(obj, 64))}
		if len(matches) == 1 {
			h := matches[0]
			prereq = append([]string{fmt.Sprintf("held_verified(%s:%s:%s)", chainSafeLabel(h.cap.Holder, 48), chainSafeLabel(h.cap.Verb, 48), chainSafeLabel(h.cap.Object, 64))}, prereq...)
			add(UnlockedChain{
				RuleID: "capability_bridge", Priority: 95, Host: r.host,
				Summary:       fmt.Sprintf("required capability %q on %q has one strictly matched held capability on the same host, holder and action", chainSafeLabel(verb, 48), chainSafeLabel(obj, 64)),
				Prerequisites: prereq,
				NextStep: fmt.Sprintf("test whether held capability %q on %q can satisfy required capability %q on %q; only record it as held after verifying evidence",
					chainSafeLabel(h.cap.Verb, 48), chainSafeLabel(h.cap.Object, 64), chainSafeLabel(verb, 48), chainSafeLabel(obj, 64)),
				EvidenceIDs: append([]int64{h.id}, evidence...), Provenance: provenanceNote,
			})
			continue
		}
		missing := "missing_binding(same_host+same_holder+same_verb)"
		if r.host == "" {
			missing = "unresolved_host_binding(record a consistent asset anchor or observation_scope.host)"
		} else if len(matches) > 1 {
			missing = fmt.Sprintf("ambiguous_held_candidates(%d)", len(matches))
			for i, h := range matches {
				if i < 4 {
					evidence = append(evidence, h.id)
				}
			}
		}
		prereq = append(prereq, missing)
		add(UnlockedChain{
			RuleID: "capability_gap", Priority: 70, Host: r.host,
			Summary:       fmt.Sprintf("required capability %q on %q is not covered by an open intent", chainSafeLabel(verb, 48), chainSafeLabel(obj, 64)),
			Prerequisites: prereq,
			NextStep:      "record a consistent structured host binding and verify a held capability for the same holder and action before treating this as a bridge; do not assume a capability transfers across hosts, holders or actions",
			EvidenceIDs:   evidence, Provenance: provenanceNote,
		})
	}

	// Rule 2: verified held capability with an unmet precondition.
	for _, h := range held {
		pre := strings.TrimSpace(h.cap.Precondition)
		if pre == "" {
			continue
		}
		if isAlreadyOpenKeyword(openTexts, h.host, pre) {
			continue
		}
		add(UnlockedChain{
			RuleID: "capability_precondition", Priority: 88, Host: h.host,
			Summary:       fmt.Sprintf("verified capability %q on %q depends on precondition %q", chainSafeLabel(h.cap.Verb, 48), chainSafeLabel(h.cap.Object, 64), chainSafeLabel(pre, 90)),
			Prerequisites: []string{"precondition: " + chainSafeLabel(pre, 120), fmt.Sprintf("held_verified(%s:%s:%s)", chainSafeLabel(h.cap.Holder, 48), chainSafeLabel(h.cap.Verb, 48), chainSafeLabel(h.cap.Object, 64))},
			NextStep:      fmt.Sprintf("verify or satisfy precondition %q, then re-test the held capability on %q with recorded evidence", chainSafeLabel(pre, 90), chainSafeLabel(h.cap.Object, 64)),
			EvidenceIDs:   []int64{h.id}, Provenance: provenanceNote,
		})
	}

	// Rule 3: verified SSRF finding or held SSRF capability -> internal pivot lead.
	type ssrfLead struct {
		id   int64
		host string
		text string
	}
	var ssrfLeads []ssrfLead
	for _, f := range ssrfFindings {
		ssrfLeads = append(ssrfLeads, ssrfLead{f.id, f.host, f.text})
	}
	for _, h := range held {
		if h.host == "" {
			continue
		}
		low := strings.ToLower(h.cap.Verb + " " + h.cap.Object + " " + h.cap.Evidence)
		if strings.Contains(low, "ssrf") || strings.Contains(low, "server-side request") {
			ssrfLeads = append(ssrfLeads, ssrfLead{h.id, h.host, h.cap.Verb})
		}
	}
	for _, lead := range ssrfLeads {
		if isAlreadyOpenKeyword(openTexts, lead.host, "ssrf", "pivot", "internal", "metadata") {
			continue
		}
		add(UnlockedChain{
			RuleID: "ssrf_pivot", Priority: 92, Host: lead.host,
			Summary:       fmt.Sprintf("verified SSRF primitive on %s can seed an internal pivot test within approved scope", displayChainHost(lead.host)),
			Prerequisites: []string{"verified_ssrf_primitive(" + displayChainHost(lead.host) + ")", "operator-approved internal scope for the target addresses"},
			NextStep:      "use the verified SSRF primitive to test approved internal addresses and loopback/metadata endpoints; record each observed response as a fact or capability, then compare with traffic_identity_diff before claiming reachability",
			EvidenceIDs:   []int64{lead.id}, Provenance: provenanceNote,
		})
	}

	// Rule 4: object access matrix from an actionable object-access finding.
	// Self-reported observation_scope.actor values are not verified identities,
	// so they no longer generate a "multiple verified actors" chain.
	for _, f := range objectFindings {
		if isAlreadyOpenKeyword(openTexts, f.host, "bola", "idor", "matrix", "cross-actor", "object access") {
			continue
		}
		add(UnlockedChain{
			RuleID: "object_access_matrix", Priority: 90, Host: f.host,
			Summary:       fmt.Sprintf("actionable object-access finding on %s supports an actor x object matrix", displayChainHost(f.host)),
			Prerequisites: []string{"actionable_object_access_finding(" + displayChainHost(f.host) + ")", "second recorded actor/identity"},
			NextStep:      "enumerate sibling object identifiers on the same route and replay the request with each recorded actor; compare responses with traffic_identity_diff and record a finding only on a verified cross-actor unauthorized success",
			EvidenceIDs:   []int64{f.id}, Provenance: provenanceNote,
		})
	}

	slices.SortFunc(chains, func(a, b UnlockedChain) int {
		if a.Priority != b.Priority {
			return b.Priority - a.Priority
		}
		if c := strings.Compare(a.RuleID, b.RuleID); c != 0 {
			return c
		}
		if c := strings.Compare(a.Host, b.Host); c != 0 {
			return c
		}
		return slices.Compare(a.EvidenceIDs, b.EvidenceIDs)
	})
	if len(chains) > maxUnlockedChains {
		chains = chains[:maxUnlockedChains]
	}
	return chains
}

func displayChainHost(host string) string {
	if strings.TrimSpace(host) == "" {
		return "(no host recorded)"
	}
	return host
}
