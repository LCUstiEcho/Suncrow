package agent

import (
	"slices"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func chainWithRule(chains []UnlockedChain, rule string) *UnlockedChain {
	for i := range chains {
		if chains[i].RuleID == rule {
			return &chains[i]
		}
	}
	return nil
}

func countChains(chains []UnlockedChain, rule string) int {
	n := 0
	for _, c := range chains {
		if c.RuleID == rule {
			n++
		}
	}
	return n
}

func TestUnlockedChainsRequireStrictCapabilityBinding(t *testing.T) {
	capNode := func(id int64, status, summary, holder, verb, object string, anchors map[int64][]string, host string) *db.Node {
		payload := map[string]any{
			"summary": summary, "subtype": db.FactSubtypeCapability,
			"status": status, "holder": holder, "verb": verb, "object": object,
			"evidence": "GET /" + object + " 200", "confidence": "observed",
		}
		if status == "held" {
			payload["verified"] = true
			payload["proving_ids"] = []int64{5}
		}
		if host != "" {
			anchors[id] = []string{host}
		}
		return infoFactNode(t, id, payload)
	}

	for _, tc := range []struct {
		name        string
		heldHost    string
		reqHost     string
		heldHolder  string
		reqHolder   string
		heldVerb    string
		reqVerb     string
		textOnly    bool
		wantBridge  int
		wantGap     int
		wantGapNote string
	}{
		{"one strict match bridges", "a.example.com", "a.example.com", "user_a", "user_a", "read", "read", false, 1, 0, ""},
		{"cross-host capability is not bridged", "a.example.com", "b.example.com", "user_a", "user_a", "read", "read", false, 0, 1, "missing_binding"},
		{"different holder is not bridged", "a.example.com", "a.example.com", "user_a", "user_b", "read", "read", false, 0, 1, "missing_binding"},
		{"different verb is not bridged", "a.example.com", "a.example.com", "user_a", "user_a", "read", "write", false, 0, 1, "missing_binding"},
		{"text-only host mention is not a binding", "", "", "user_a", "user_a", "read", "read", true, 0, 1, "unresolved_host_binding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			anchors := map[int64][]string{}
			heldSummary := "held capability on " + tc.heldHost
			reqSummary := "required capability on " + tc.reqHost
			if tc.textOnly {
				heldSummary = "held capability on a.example.com"
				reqSummary = "required capability for a.example.com"
			}
			held := capNode(10, "held", heldSummary, tc.heldHolder, tc.heldVerb, "orders", anchors, tc.heldHost)
			required := capNode(20, "required", reqSummary, tc.reqHolder, tc.reqVerb, "invoices", anchors, tc.reqHost)
			chains := perceiveUnlockedChains([]*db.Node{held, required}, nil, nil, nil, anchors, map[int64]bool{10: true})
			if got := countChains(chains, "capability_bridge"); got != tc.wantBridge {
				t.Fatalf("capability_bridge=%d want %d: %+v", got, tc.wantBridge, chains)
			}
			if got := countChains(chains, "capability_gap"); got != tc.wantGap {
				t.Fatalf("capability_gap=%d want %d: %+v", got, tc.wantGap, chains)
			}
			if tc.wantBridge == 1 {
				bridge := chainWithRule(chains, "capability_bridge")
				if bridge == nil || bridge.Host != tc.reqHost {
					t.Fatalf("bridge host = %+v, want %s", bridge, tc.reqHost)
				}
			}
			if tc.wantGap == 1 {
				gap := chainWithRule(chains, "capability_gap")
				if gap == nil {
					t.Fatalf("missing capability_gap: %+v", chains)
				}
				if !strings.Contains(strings.Join(gap.Prerequisites, " "), tc.wantGapNote) {
					t.Fatalf("gap prerequisites %v do not carry %q", gap.Prerequisites, tc.wantGapNote)
				}
				if tc.textOnly && gap.Host != "" {
					t.Fatalf("text-only gap must not claim a host: %+v", gap)
				}
			}
		})
	}

	// Two equally valid held candidates are ambiguous: surface a gap rather than
	// picking the first one.
	anchors := map[int64][]string{}
	held1 := capNode(10, "held", "held 1", "user_a", "read", "orders", anchors, "a.example.com")
	held2 := capNode(11, "held", "held 2", "user_a", "read", "billing", anchors, "a.example.com")
	required := capNode(20, "required", "required", "user_a", "read", "invoices", anchors, "a.example.com")
	chains := perceiveUnlockedChains([]*db.Node{held1, held2, required}, nil, nil, nil, anchors, map[int64]bool{10: true, 11: true})
	if countChains(chains, "capability_bridge") != 0 {
		t.Fatalf("ambiguous candidates must not bridge: %+v", chains)
	}
	gap := chainWithRule(chains, "capability_gap")
	if gap == nil || !strings.Contains(strings.Join(gap.Prerequisites, " "), "ambiguous_held_candidates(2)") {
		t.Fatalf("expected an ambiguity gap, got %+v", chains)
	}
}

func TestUnlockedChainsRequireStructuredFindingHost(t *testing.T) {
	finding := infoFindingNode(t, 30, map[string]any{
		"summary": "SSRF in url parameter on a.example.com", "vulnclass": "SSRF",
		"status": db.FindingPending,
	})

	hostless := perceiveUnlockedChains(nil, []*db.Node{finding}, nil, map[int64]db.FindingAssessment{
		30: findingAssessment(db.FindingPending, false),
	}, nil, nil)
	if len(hostless) != 0 {
		t.Fatalf("a finding with only a text host must not produce host-specific chains: %+v", hostless)
	}

	withHost := perceiveUnlockedChains(nil, []*db.Node{finding}, nil, map[int64]db.FindingAssessment{
		30: findingAssessment(db.FindingPending, false, "a.example.com"),
	}, nil, nil)
	pivot := chainWithRule(withHost, "ssrf_pivot")
	if pivot == nil || pivot.Host != "a.example.com" {
		t.Fatalf("structured finding host must still produce the SSRF lead: %+v", withHost)
	}

	idor := infoFindingNode(t, 31, map[string]any{
		"summary": "IDOR on a.example.com", "vulnclass": "IDOR", "status": db.FindingPending,
	})
	matrix := perceiveUnlockedChains(nil, []*db.Node{idor}, nil, map[int64]db.FindingAssessment{
		31: findingAssessment(db.FindingPending, false, "a.example.com"),
	}, nil, nil)
	if chainWithRule(matrix, "object_access_matrix") == nil {
		t.Fatalf("structured IDOR finding must still produce the object access lead: %+v", matrix)
	}
}

func TestUnlockedChainsIgnoreSelfReportedActor(t *testing.T) {
	facts := []*db.Node{
		infoFactNode(t, 40, map[string]any{
			"summary": "observed profile", "outcome": "verified",
			"confidence": "observed", "provenance": factProvenanceRecorded,
			"observation_scope": map[string]any{"host": "a.example.com", "actor": "user_a"},
		}),
		infoFactNode(t, 41, map[string]any{
			"summary": "observed profile", "outcome": "verified",
			"confidence": "observed", "provenance": factProvenanceRecorded,
			"observation_scope": map[string]any{"host": "a.example.com", "actor": "user_b"},
		}),
	}
	chains := perceiveUnlockedChains(facts, nil, nil, nil, nil, nil)
	if len(chains) != 0 {
		t.Fatalf("self-reported actors must not produce a verified-actor chain: %+v", chains)
	}
}

func TestStrictNodeHostSetDomainContainment(t *testing.T) {
	fact := func(scopeHost string) *db.Node {
		payload := map[string]any{"summary": "observed"}
		if scopeHost != "" {
			payload["observation_scope"] = map[string]any{"host": scopeHost}
		}
		return infoFactNode(t, 60, payload)
	}
	if got := strictNodeHostSet(fact("api.example.com"), []string{"example.com"}); !slices.Equal(got, []string{"api.example.com"}) {
		t.Fatalf("root-domain anchor should narrow to the declared subdomain, got %v", got)
	}
	if got := strictNodeHostSet(fact("example.com"), []string{"api.example.com"}); len(got) != 0 {
		t.Fatalf("a subdomain anchor must not justify a parent-domain declaration, got %v", got)
	}
	if got := strictNodeHostSet(fact("api.example.com"), []string{"api.example.com", "other.example.net"}); !slices.Equal(got, []string{"api.example.com", "other.example.net"}) {
		t.Fatalf("exact anchored hosts should be kept, got %v", got)
	}
	if got := strictNodeHostSet(fact("third.example.com"), []string{"api.example.com", "other.example.net"}); len(got) != 0 {
		t.Fatalf("unrelated anchors and declaration must conflict, got %v", got)
	}
	if got := strictNodeHostSet(fact("10.0.0.6"), []string{"10.0.0.5"}); len(got) != 0 {
		t.Fatalf("different IP anchor and declaration must conflict, got %v", got)
	}
	if got := strictNodeHostSet(fact("10.0.0.5"), []string{"10.0.0.5"}); !slices.Equal(got, []string{"10.0.0.5"}) {
		t.Fatalf("exact IP anchor should bind, got %v", got)
	}
}

func hostEntryFor(got map[string]any, host string) map[string]any {
	if got == nil {
		return nil
	}
	entries, _ := got["hosts"].([]map[string]any)
	for _, entry := range entries {
		if entry["host"] == host {
			return entry
		}
	}
	return nil
}

func directionHosts(got map[string]any, host string) bool {
	if got == nil {
		return false
	}
	dirs, _ := got["directions"].([]map[string]any)
	for _, d := range dirs {
		for _, h := range stringsOf(d["hosts"]) {
			if h == host {
				return true
			}
		}
	}
	return false
}

func TestStagnationRequiresStructuredHostAttribution(t *testing.T) {
	var done []*db.Node
	anchors := map[int64][]string{}
	for i := 0; i < stagnationHostStreakMin; i++ {
		id := int64(100 + i)
		done = append(done, infoIntent(id, "probe https://a.example.com/api/items?id=1"))
		anchors[id] = []string{"a.example.com"}
	}

	// The URL in the summary is free text: without a structured binding no host
	// streak is attributed to it.
	if hostEntryFor(detectInfoGainStagnation(stagnationInput{Done: done, OverviewOK: true}), "a.example.com") != nil {
		t.Fatal("free-text host mention must not attribute a host streak")
	}
	if hostEntryFor(detectInfoGainStagnation(stagnationInput{Done: done, OverviewOK: true, NodeHosts: anchors}), "a.example.com") == nil {
		t.Fatal("structured anchors must still attribute the host streak")
	}

	// A repeated direction bound to a host is only disarmed by a gain whose
	// structured binding covers the same host.
	repeated := []*db.Node{
		infoIntent(10, "Enumerate endpoints on https://a.example.com/api/v1"),
		infoIntent(20, "Enumerate endpoints on https://a.example.com/api/v2"),
		infoIntent(30, "Enumerate endpoints on https://a.example.com/api/v3"),
	}
	base := stagnationInput{
		Done: repeated, OverviewOK: true,
		NodeHosts: map[int64][]string{10: {"a.example.com"}, 20: {"a.example.com"}, 30: {"a.example.com"}},
	}
	if !directionHosts(detectInfoGainStagnation(base), "a.example.com") {
		t.Fatal("fixture must produce a host-bound repeated direction")
	}

	textOnly := base
	textOnly.Facts = []*db.Node{infoFactNode(t, 26, map[string]any{
		"summary": "verified on a.example.com", "outcome": "verified",
		"confidence": "observed", "provenance": factProvenanceRecorded,
	})}
	if !directionHosts(detectInfoGainStagnation(textOnly), "a.example.com") {
		t.Fatal("a free-text host mention must not disarm the direction")
	}

	scoped := base
	scoped.Facts = []*db.Node{infoFactNode(t, 27, map[string]any{
		"summary": "verified", "outcome": "verified",
		"confidence": "observed", "provenance": factProvenanceRecorded,
		"source":            factSourceToolOutput,
		"observation_scope": map[string]any{"host": "a.example.com"},
	})}
	scoped.FactTrusted = map[int64]bool{27: true}
	if got := detectInfoGainStagnation(scoped); got != nil {
		t.Fatalf("a consistent structured host gain must still disarm the direction: %+v", got)
	}

	conflicting := base
	conflicting.NodeHosts = map[int64][]string{
		10: {"a.example.com"}, 20: {"a.example.com"}, 30: {"a.example.com"},
		27: {"b.example.com"},
	}
	conflicting.Facts = scoped.Facts
	if got := detectInfoGainStagnation(conflicting); got == nil {
		t.Fatal("a gain whose anchor contradicts its declared host must not be counted")
	}
}
