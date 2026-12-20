package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func infoIntent(id int64, summary string) *db.Node {
	return nodeWithSummary(id, summary)
}

func infoFactNode(t *testing.T, id int64, payload map[string]any) *db.Node {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return &db.Node{ID: id, Kind: db.KindFact, State: "confirmed", Payload: raw}
}

func infoFindingNode(t *testing.T, id int64, payload map[string]any) *db.Node {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return &db.Node{ID: id, Kind: db.KindFinding, State: "confirmed", Payload: raw}
}

func TestDetectInfoGainStagnationDirections(t *testing.T) {
	in := stagnationInput{
		Done: []*db.Node{
			infoIntent(10, "Enumerate endpoints on https://a.example.com/api/v1"),
			infoIntent(20, "Enumerate endpoints on https://a.example.com/api/v2"),
			infoIntent(30, "Enumerate endpoints on https://a.example.com/api/v3"),
		},
		NodeHosts: map[int64][]string{
			10: {"a.example.com"}, 20: {"a.example.com"}, 30: {"a.example.com"},
		},
	}
	got := detectInfoGainStagnation(in)
	if got == nil {
		t.Fatal("expected stagnation directions")
	}
	dirs, _ := got["directions"].([]map[string]any)
	if len(dirs) != 1 || dirs[0]["action"] != "pivot" {
		t.Fatalf("unexpected directions: %+v", got)
	}

	// A verified fact on a different host does not disarm the direction.
	otherHost := infoFactNode(t, 25, map[string]any{
		"summary": "user profile visible on b.example.com", "outcome": "verified",
		"confidence": "observed", "provenance": factProvenanceRecorded,
		"observation_scope": map[string]any{"host": "b.example.com"},
	})
	in.Facts = []*db.Node{otherHost}
	if got := detectInfoGainStagnation(in); got == nil {
		t.Fatal("different-host fact must not disarm stagnation")
	}

	// A same-host verified fact after the first attempt is a gain and disarms it.
	sameHost := infoFactNode(t, 26, map[string]any{
		"summary": "enumerated endpoints on a.example.com", "outcome": "verified",
		"confidence": "observed", "provenance": factProvenanceRecorded,
		"source":            factSourceToolOutput,
		"observation_scope": map[string]any{"host": "a.example.com"},
	})
	in.Facts = []*db.Node{sameHost}
	in.FactTrusted = map[int64]bool{26: true}
	if got := detectInfoGainStagnation(in); got != nil {
		t.Fatalf("same-host verified fact should disarm stagnation: %+v", got)
	}

	// A worker-reported tool_output fact that fails the server trust gate is
	// not progress even when its payload claims observed/recorded provenance.
	in.FactTrusted = nil
	if got := detectInfoGainStagnation(in); got == nil {
		t.Fatal("untrusted fact must not disarm stagnation")
	}

	// Inferred or target-response facts are not gains.
	in.Facts = []*db.Node{infoFactNode(t, 27, map[string]any{
		"summary": "maybe endpoints on a.example.com", "outcome": "verified",
		"confidence": "inferred", "provenance": factProvenanceRecorded,
		"observation_scope": map[string]any{"host": "a.example.com"},
	})}
	if got := detectInfoGainStagnation(in); got == nil {
		t.Fatal("inferred fact must not disarm stagnation")
	}

	// A summary that merely mentions the host, with no structured binding, must
	// not attribute progress to it.
	in.Facts = []*db.Node{infoFactNode(t, 28, map[string]any{
		"summary": "verified something on a.example.com", "outcome": "verified",
		"confidence": "observed", "provenance": factProvenanceRecorded,
	})}
	if got := detectInfoGainStagnation(in); got == nil {
		t.Fatal("free-text host mention must not disarm stagnation")
	}
}

func TestDetectInfoGainStagnationHostStreak(t *testing.T) {
	var done []*db.Node
	anchors := map[int64][]string{}
	for i := 0; i < stagnationHostStreakMin; i++ {
		id := int64(100 + i)
		done = append(done, infoIntent(id, "probe https://a.example.com/api/items?id=1"))
		anchors[id] = []string{"a.example.com"}
	}
	base := stagnationInput{Done: done, OverviewOK: true, NodeHosts: anchors}

	got := detectInfoGainStagnation(base)
	if got == nil {
		t.Fatal("expected host streak")
	}
	hosts, _ := got["hosts"].([]map[string]any)
	if len(hosts) != 1 || hosts[0]["action"] != "verify_or_close" {
		t.Fatalf("expected verify_or_close without blockers: %+v", got)
	}

	withActive := base
	withActive.ActiveIntents = 1
	hosts = detectInfoGainStagnation(withActive)["hosts"].([]map[string]any)
	if hosts[0]["action"] != "pivot_surface" || !strings.Contains(strings.Join(stringsOf(hosts[0]["blocked_by"]), ","), "active_intents") {
		t.Fatalf("active intent must block verify_or_close: %+v", hosts[0])
	}
	withChain := base
	withChain.HasUnlockedChains = true
	hosts = detectInfoGainStagnation(withChain)["hosts"].([]map[string]any)
	if hosts[0]["action"] != "pivot_surface" {
		t.Fatalf("unlocked chain must block verify_or_close: %+v", hosts[0])
	}
	incomplete := base
	incomplete.OverviewOK = false
	hosts = detectInfoGainStagnation(incomplete)["hosts"].([]map[string]any)
	if hosts[0]["action"] != "pivot_surface" {
		t.Fatalf("incomplete overview must block verify_or_close: %+v", hosts[0])
	}
}

func stringsOf(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s, _ := item.(string)
			out = append(out, s)
		}
		return out
	default:
		return nil
	}
}

func TestPerceiveUnlockedChainsRules(t *testing.T) {
	facts := []*db.Node{
		infoFactNode(t, 11, map[string]any{
			"summary": "verified read access to orders", "subtype": db.FactSubtypeCapability,
			"status": "held", "holder": "user_a", "verb": "read", "object": "orders",
			"precondition": "active session for tenant_a", "evidence": "GET /orders 200",
			"confidence": "observed", "verified": true, "proving_ids": []int64{5},
		}),
		infoFactNode(t, 12, map[string]any{
			"summary": "need to read billing invoices", "subtype": db.FactSubtypeCapability,
			"status": "required", "holder": "user_a", "verb": "read", "object": "invoices",
			"evidence": "goal requires invoice access", "confidence": "observed",
		}),
	}
	findings := []*db.Node{
		infoFindingNode(t, 21, map[string]any{
			"summary": "SSRF in url parameter on api.example.com", "vulnclass": "SSRF",
			"status": "confirmed",
		}),
		infoFindingNode(t, 22, map[string]any{
			"summary": "IDOR lets user_a read user_b orders on api.example.com", "vulnclass": "IDOR",
			"status": "confirmed",
		}),
	}
	assessments := map[int64]db.FindingAssessment{
		21: findingAssessment(db.FindingConfirmed, false, "api.example.com"),
		22: findingAssessment(db.FindingConfirmed, false, "api.example.com"),
	}
	nodeHosts := map[int64][]string{
		11: {"api.example.com"},
		12: {"api.example.com"},
	}
	chains := perceiveUnlockedChains(facts, findings, nil, assessments, nodeHosts, map[int64]bool{11: true})
	if len(chains) == 0 || len(chains) > maxUnlockedChains {
		t.Fatalf("unexpected chain count: %d", len(chains))
	}
	rules := map[string]bool{}
	for _, c := range chains {
		rules[c.RuleID] = true
		if len(c.EvidenceIDs) == 0 || len(c.Prerequisites) == 0 || c.NextStep == "" || c.Provenance == "" {
			t.Fatalf("chain missing fields: %+v", c)
		}
		if strings.Contains(c.NextStep+c.Summary, "password") {
			t.Fatalf("chain leaked credential wording: %+v", c)
		}
	}
	for _, want := range []string{"capability_bridge", "capability_precondition", "ssrf_pivot", "object_access_matrix"} {
		if !rules[want] {
			t.Fatalf("missing rule %q in %+v", want, chains)
		}
	}

	// An open intent already covering SSRF on that host suppresses the chain.
	open := []*db.Node{nodeWithSummaryWithKind(99, db.KindIntent, "test SSRF pivot on api.example.com")}
	suppressed := perceiveUnlockedChains(facts, findings[:1], open, assessments, nodeHosts, map[int64]bool{11: true})
	for _, c := range suppressed {
		if c.RuleID == "ssrf_pivot" {
			t.Fatalf("open intent should suppress ssrf_pivot: %+v", suppressed)
		}
	}
}

func findingAssessment(status string, effectiveDuplicate bool, hosts ...string) db.FindingAssessment {
	return db.FindingAssessment{
		Status:             status,
		EffectiveDuplicate: effectiveDuplicate,
		Hosts:              hosts,
		Semantics:          db.ClassifyFinding(status, effectiveDuplicate),
	}
}

func TestFindingLifecycleControlsOpenCountsAndChains(t *testing.T) {
	statuses := []string{
		db.FindingPending, db.FindingInProgress, db.FindingConfirmed,
		db.FindingResolved, db.FindingFixed, db.FindingRiskAccepted,
		db.FindingFalsePositive, db.FindingIgnored, db.FindingDuplicate,
	}
	nodes := make([]*db.Node, 0, len(statuses)+1)
	for index, status := range statuses {
		nodes = append(nodes, infoFindingNode(t, int64(index+1), map[string]any{
			"summary": "SSRF on api.example.com", "vulnclass": "SSRF", "status": status,
		}))
	}
	nodes = append(nodes, infoFindingNode(t, 100, map[string]any{
		"summary": "IDOR on api.example.com", "vulnclass": "IDOR", "status": db.FindingPending,
	}))
	assessments := map[int64]db.FindingAssessment{
		100: findingAssessment(db.FindingPending, true, "api.example.com"),
	}
	if got := countOpenFindings(nodes, assessments); got != 3 {
		t.Fatalf("open findings=%d, want pending/in_progress/confirmed only", got)
	}

	closed := make([]*db.Node, 0, len(nodes)-3)
	closedAssessments := map[int64]db.FindingAssessment{}
	for _, node := range nodes {
		assessment := findingAssessmentFor(node, assessments)
		if !assessment.Semantics.OpenForAction {
			closed = append(closed, node)
			closedAssessments[node.ID] = assessment
		}
	}
	for _, chain := range perceiveUnlockedChains(nil, closed, nil, closedAssessments, nil, nil) {
		if chain.RuleID == "ssrf_pivot" || chain.RuleID == "object_access_matrix" {
			t.Fatalf("closed or duplicate finding generated a lead: %+v", chain)
		}
	}

	openNode := infoFindingNode(t, 200, map[string]any{
		"summary": "SSRF in url parameter on api.example.com", "vulnclass": "SSRF", "status": db.FindingPending,
	})
	openAssessments := map[int64]db.FindingAssessment{
		200: findingAssessment(db.FindingPending, false, "api.example.com"),
	}
	sawSSRF := false
	for _, chain := range perceiveUnlockedChains(nil, []*db.Node{openNode}, nil, openAssessments, nil, nil) {
		if chain.RuleID == "ssrf_pivot" {
			sawSSRF = true
		}
	}
	if !sawSSRF {
		t.Fatal("open finding did not generate the SSRF lead")
	}
}

func TestStagnationFindingHostAttribution(t *testing.T) {
	var done []*db.Node
	anchors := map[int64][]string{}
	for index := 0; index < stagnationHostStreakMin; index++ {
		id := int64(100 + index*10)
		done = append(done, infoIntent(id, "probe https://a.example.com/api/items?id=1"))
		anchors[id] = []string{"a.example.com"}
	}
	finding := infoFindingNode(t, 145, map[string]any{
		"summary": "finding observed on b.example.com", "status": db.FindingPending,
	})
	hostA := "a.example.com"
	hostB := "b.example.com"

	for _, test := range []struct {
		name       string
		assessment db.FindingAssessment
		wantStreak bool
	}{
		{
			name:       "different host cannot reset",
			assessment: findingAssessment(db.FindingPending, false, hostB),
			wantStreak: true,
		},
		{
			name:       "hostless finding cannot reset concrete host",
			assessment: findingAssessment(db.FindingPending, false),
			wantStreak: true,
		},
		{
			name:       "same host resets",
			assessment: findingAssessment(db.FindingPending, false, hostA),
			wantStreak: false,
		},
		{
			name:       "resolved same-host finding is not current progress",
			assessment: findingAssessment(db.FindingResolved, false, hostA),
			wantStreak: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := detectInfoGainStagnation(stagnationInput{
				Done: done, Findings: []*db.Node{finding}, OverviewOK: true,
				FindingAssessments: map[int64]db.FindingAssessment{145: test.assessment},
				NodeHosts:          anchors,
			})
			hasHost := func() bool {
				if got == nil {
					return false
				}
				hosts, _ := got["hosts"].([]map[string]any)
				for _, entry := range hosts {
					if entry["host"] == hostA {
						return true
					}
				}
				return false
			}()
			if hasHost != test.wantStreak {
				t.Fatalf("host streak present=%v want %v: %+v", hasHost, test.wantStreak, got)
			}
		})
	}

	repeated := []*db.Node{
		infoIntent(10, "Enumerate endpoints on https://a.example.com/api/v1"),
		infoIntent(20, "Enumerate endpoints on https://a.example.com/api/v2"),
		infoIntent(30, "Enumerate endpoints on https://a.example.com/api/v3"),
	}
	directionFinding := infoFindingNode(t, 25, map[string]any{"summary": "finding on b.example.com", "status": db.FindingPending})
	got := detectInfoGainStagnation(stagnationInput{
		Done: repeated, Findings: []*db.Node{directionFinding}, OverviewOK: true,
		FindingAssessments: map[int64]db.FindingAssessment{
			25: findingAssessment(db.FindingPending, false, hostB),
		},
		NodeHosts: map[int64][]string{
			10: {hostA}, 20: {hostA}, 30: {hostA},
		},
	})
	if got == nil {
		t.Fatal("different-host finding must not disarm repeated direction")
	}
}

func nodeWithSummaryWithKind(id int64, kind, summary string) *db.Node {
	payload, _ := json.Marshal(map[string]any{"summary": summary})
	return &db.Node{ID: id, Kind: kind, State: "open", Payload: payload}
}
