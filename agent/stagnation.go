package agent

import (
	"encoding/json"
	"math"
	"slices"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	stagnationHostStreakMin = 8
	stagnationHostRepeats   = 3
)

// stagnationInput carries the gain-aware facts the planner needs to decide
// whether repeated work is really wasted: findings, verified capabilities and
// same-host verified facts count as gains; active intents, unlocked chains and
// open observation blindspots block a verify_or_close recommendation.
type stagnationInput struct {
	Done               []*db.Node
	Findings           []*db.Node
	Facts              []*db.Node
	FindingAssessments map[int64]db.FindingAssessment
	// NodeHosts holds the server-resolved structured host set per exploration
	// node (asset anchors). Free text is never used for host attribution.
	NodeHosts map[int64][]string
	// CapabilityValid carries the shared effective verification verdict per
	// capability node, recomputed from current task-local evidence. The
	// persisted payload boolean is never trusted here.
	CapabilityValid map[int64]bool
	// FactTrusted carries the server-side trust verdict per observed fact,
	// resolved from the recorded tool result (and the paired tool input for
	// shell commands), never from the worker's self-reported fields.
	FactTrusted       map[int64]bool
	ActiveIntents     int
	HasUnlockedChains bool
	HasOpenBlindspots bool
	OverviewOK        bool
}

// factNodeIsGain reports whether a fact represents verified progress: a held
// verified capability, or an observed fact whose recorded tool result passed
// the server-side trust classification (FactTrusted). Target-controlled text,
// unclassified output, inferred facts and negative/blocked/incomplete outcomes
// are not gains, no matter what source/confidence the worker reported.
func factNodeIsGain(n *db.Node, capabilityValid map[int64]bool, factTrusted map[int64]bool) bool {
	if n == nil || n.Kind != db.KindFact {
		return false
	}
	if cp, ok := isCapabilityNode(n); ok {
		return strings.EqualFold(cp.Status, "held") && capabilityValid[n.ID]
	}
	return factTrusted[n.ID]
}

// factGainCandidate is the cheap payload pre-check before a fact is run through
// the (database-backed) server trust gate. It never grants progress on its own.
func factGainCandidate(n *db.Node) bool {
	if n == nil || n.Kind != db.KindFact {
		return false
	}
	var p map[string]any
	if json.Unmarshal(n.Payload, &p) != nil {
		return false
	}
	if o, _ := p["outcome"].(string); o != "" && !strings.EqualFold(strings.TrimSpace(o), "verified") {
		return false
	}
	if s, _ := p["source"].(string); !strings.EqualFold(strings.TrimSpace(s), factSourceToolOutput) {
		return false
	}
	if c, _ := p["confidence"].(string); !strings.EqualFold(strings.TrimSpace(c), "observed") {
		return false
	}
	prov, _ := p["provenance"].(string)
	return strings.EqualFold(strings.TrimSpace(prov), factProvenanceRecorded)
}

// nodeHostSet returns the structured hosts a node is strictly bound to: the
// asset anchors resolved by the database plus, for facts, a consistent
// observation_scope.host. Text that merely mentions another host contributes
// nothing.
func nodeHostSet(n *db.Node, anchorHosts map[int64][]string) map[string]bool {
	out := map[string]bool{}
	if n == nil {
		return out
	}
	var anchors []string
	if anchorHosts != nil {
		anchors = anchorHosts[n.ID]
	}
	for _, h := range strictNodeHostSet(n, anchors) {
		out[h] = true
	}
	return out
}

type stagnationGain struct {
	ID    int64
	Hosts map[string]bool
}

func collectStagnationGains(in stagnationInput) []stagnationGain {
	var gains []stagnationGain
	for _, f := range in.Findings {
		assessment := findingAssessmentFor(f, in.FindingAssessments)
		if !assessment.Semantics.CurrentProgress {
			continue
		}
		hosts := map[string]bool{}
		for _, host := range assessment.Hosts {
			if h := canonicalEntityHost(host); h != "" {
				hosts[h] = true
			}
		}
		gains = append(gains, stagnationGain{ID: f.ID, Hosts: hosts})
	}
	for _, f := range in.Facts {
		if factNodeIsGain(f, in.CapabilityValid, in.FactTrusted) {
			gains = append(gains, stagnationGain{ID: f.ID, Hosts: nodeHostSet(f, in.NodeHosts)})
		}
	}
	return gains
}

// hasGain resolves whether any gain was recorded after id on the same
// structured host. A hostless finding is task-level progress and never clears a
// concrete host's streak.
func hasGain(gains []stagnationGain, id int64, host string) bool {
	for _, g := range gains {
		if g.ID <= id {
			continue
		}
		if host == "" {
			if len(g.Hosts) == 0 {
				return true
			}
			continue
		}
		if g.Hosts[host] {
			return true
		}
	}
	return false
}

// detectInfoGainStagnation upgrades the old repeat counter with gain awareness:
//   - pivot: a direction repeated >=3 times with no finding, verified capability
//     or same-host verified fact since its first attempt;
//   - pivot_surface: a host with >=8 consecutive zero-gain finished intents while
//     active intents, unlocked chains or open blindspots remain (or overview is
//     incomplete);
//   - verify_or_close: only when the host streak has none of those blockers and
//     the overview query succeeded without truncation.
func detectInfoGainStagnation(in stagnationInput) map[string]any {
	gains := collectStagnationGains(in)

	type dir struct {
		firstID int64
		repeats int
		summary string
		hosts   map[string]bool
	}
	dirs := map[string]*dir{}
	var order []string
	for _, n := range in.Done {
		var payload map[string]any
		_ = json.Unmarshal(n.Payload, &payload)
		summ, _ := payload["summary"].(string)
		if strings.TrimSpace(summ) == "" {
			continue
		}
		fp := normalizeDirection(summ)
		if fp == "" {
			continue
		}
		d, ok := dirs[fp]
		if !ok {
			d = &dir{firstID: n.ID, summary: summ, hosts: nodeHostSet(n, in.NodeHosts)}
			dirs[fp] = d
			order = append(order, fp)
		}
		if n.ID < d.firstID {
			d.firstID = n.ID
			d.summary = summ
		}
		for h := range nodeHostSet(n, in.NodeHosts) {
			d.hosts[h] = true
		}
		d.repeats++
	}

	var directions []map[string]any
	for _, fp := range order {
		d := dirs[fp]
		if d.repeats < stagnationMinRepeats {
			continue
		}
		hosts := make([]string, 0, len(d.hosts))
		for h := range d.hosts {
			hosts = append(hosts, h)
		}
		slices.Sort(hosts)
		gained := false
		if len(hosts) == 0 {
			gained = hasGain(gains, d.firstID, "")
		} else {
			for _, h := range hosts {
				if hasGain(gains, d.firstID, h) {
					gained = true
					break
				}
			}
		}
		if gained {
			continue
		}
		entry := map[string]any{
			"direction": d.summary,
			"repeats":   d.repeats,
			"since":     d.firstID,
			"action":    "pivot",
		}
		if len(hosts) > 0 {
			entry["hosts"] = hosts
		}
		directions = append(directions, entry)
		if len(directions) >= 3 {
			break
		}
	}

	// Host-level zero-gain streaks over finished intents (chronological).
	byHost := map[string][]*db.Node{}
	for _, n := range in.Done {
		for h := range nodeHostSet(n, in.NodeHosts) {
			byHost[h] = append(byHost[h], n)
		}
	}
	hosts := make([]string, 0, len(byHost))
	for h := range byHost {
		hosts = append(hosts, h)
	}
	slices.Sort(hosts)
	var hostEntries []map[string]any
	for _, host := range hosts {
		intents := byHost[host]
		if len(intents) < stagnationHostStreakMin {
			continue
		}
		slices.SortFunc(intents, func(a, b *db.Node) int {
			switch {
			case a.ID < b.ID:
				return -1
			case a.ID > b.ID:
				return 1
			default:
				return 0
			}
		})
		streak := 0
		streakSince := int64(0)
		for i := len(intents) - 1; i >= 0; i-- {
			cur := intents[i].ID
			next := int64(math.MaxInt64)
			if i+1 < len(intents) {
				next = intents[i+1].ID
			}
			gained := false
			for _, g := range gains {
				if g.ID <= cur || g.ID >= next {
					continue
				}
				if g.Hosts[host] {
					gained = true
					break
				}
			}
			if gained {
				break
			}
			streak++
			streakSince = cur
		}
		if streak < stagnationHostStreakMin {
			continue
		}
		action := "pivot_surface"
		var blockers []string
		if !in.OverviewOK {
			blockers = append(blockers, "overview_incomplete")
		}
		if in.ActiveIntents > 0 {
			blockers = append(blockers, "active_intents")
		}
		if in.HasUnlockedChains {
			blockers = append(blockers, "unlocked_chains")
		}
		if in.HasOpenBlindspots {
			blockers = append(blockers, "open_blindspots")
		}
		if len(blockers) == 0 {
			action = "verify_or_close"
		}
		entry := map[string]any{
			"host":             host,
			"zero_gain_streak": streak,
			"since":            streakSince,
			"action":           action,
		}
		if len(blockers) > 0 {
			entry["blocked_by"] = blockers
		}
		hostEntries = append(hostEntries, entry)
		if len(hostEntries) >= 5 {
			break
		}
	}

	if len(directions) == 0 && len(hostEntries) == 0 {
		return nil
	}
	instruction := "Gain-aware stagnation: a repeated direction without a new finding, verified capability or same-host verified fact is not progress — open a materially different direction instead of re-dispatching the same shape of work."
	if len(hostEntries) > 0 {
		instruction += " A host marked pivot_surface still has active intents, unlocked chains or open observation blindspots (or the overview was incomplete): do NOT recommend closing; pivot to those untested surfaces. Only a host marked verify_or_close with no listed blockers may be judged on existing evidence."
	} else {
		instruction += " Do not re-dispatch the listed directions; pivot or judge the goal on existing evidence only when no open intents, chains or blindspots remain."
	}
	return map[string]any{
		"directions":  directions,
		"hosts":       hostEntries,
		"instruction": instruction,
	}
}
