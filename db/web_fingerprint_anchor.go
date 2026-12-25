package db

import "sync"

// anchorMatcher is an Aho-Corasick automaton over the anchors of the bundled
// expression pack. With ~11.5k unique anchors and response bodies up to 1 MiB,
// checking anchors one by one would scan gigabytes per asset. The automaton
// visits each haystack once and reports every rule that has at least one anchor
// present.
type anchorMatcher struct {
	nodes       []anchorNode
	edges       []anchorEdge
	rootNext    [256]int32
	anchorRules [][]int32
}

type anchorNode struct {
	firstEdge int32
	fail      int32
	dict      int32
	outputs   []int32
}

type anchorEdge struct {
	ch    byte
	child int32
	next  int32
}

func newAnchorMatcher(rules []WebFingerprintExpressionRule) *anchorMatcher {
	m := &anchorMatcher{}
	for i := range m.rootNext {
		m.rootNext[i] = -1
	}
	m.nodes = append(m.nodes, anchorNode{firstEdge: -1, fail: 0, dict: -1})
	ids := make(map[string]int32)
	for ruleIdx := range rules {
		for _, anchor := range rules[ruleIdx].Anchors {
			if anchor == "" {
				continue
			}
			id, ok := ids[anchor]
			if !ok {
				id = int32(len(m.anchorRules))
				ids[anchor] = id
				m.anchorRules = append(m.anchorRules, nil)
				m.insert(anchor, id)
			}
			m.anchorRules[id] = append(m.anchorRules[id], int32(ruleIdx))
		}
	}
	m.linkFailure()
	return m
}

func (m *anchorMatcher) child(node int32, ch byte) int32 {
	if node == 0 {
		return m.rootNext[ch]
	}
	for edge := m.nodes[node].firstEdge; edge >= 0; edge = m.edges[edge].next {
		if m.edges[edge].ch == ch {
			return m.edges[edge].child
		}
	}
	return -1
}

func (m *anchorMatcher) insert(pattern string, anchorID int32) {
	state := int32(0)
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		next := m.child(state, ch)
		if next < 0 {
			next = int32(len(m.nodes))
			m.nodes = append(m.nodes, anchorNode{firstEdge: -1, fail: 0, dict: -1})
			if state == 0 {
				m.rootNext[ch] = next
			} else {
				m.edges = append(m.edges, anchorEdge{ch: ch, child: next, next: m.nodes[state].firstEdge})
				m.nodes[state].firstEdge = int32(len(m.edges) - 1)
			}
		}
		state = next
	}
	m.nodes[state].outputs = append(m.nodes[state].outputs, anchorID)
}

func (m *anchorMatcher) linkFailure() {
	queue := make([]int32, 0, 1024)
	for ch := 0; ch < 256; ch++ {
		child := m.rootNext[ch]
		if child >= 0 {
			m.nodes[child].fail = 0
			m.nodes[child].dict = -1
			queue = append(queue, child)
		}
	}
	for head := 0; head < len(queue); head++ {
		node := queue[head]
		for edge := m.nodes[node].firstEdge; edge >= 0; edge = m.edges[edge].next {
			ch := m.edges[edge].ch
			child := m.edges[edge].child
			fail := m.nodes[node].fail
			for {
				if next := m.child(fail, ch); next >= 0 {
					m.nodes[child].fail = next
					break
				}
				if fail == 0 {
					m.nodes[child].fail = 0
					break
				}
				fail = m.nodes[fail].fail
			}
			failNode := m.nodes[child].fail
			if len(m.nodes[failNode].outputs) > 0 {
				m.nodes[child].dict = failNode
			} else {
				m.nodes[child].dict = m.nodes[failNode].dict
			}
			queue = append(queue, child)
		}
	}
}

// matchRules scans each haystack from the root and returns, per rule index,
// whether at least one of that rule's anchors occurred.
func (m *anchorMatcher) matchRules(ruleCount int, haystacks ...string) []bool {
	hit := make([]bool, ruleCount)
	if len(m.anchorRules) == 0 {
		return hit
	}
	seenAnchor := make([]bool, len(m.anchorRules))
	emit := func(node int32) {
		for _, anchorID := range m.nodes[node].outputs {
			if seenAnchor[anchorID] {
				continue
			}
			seenAnchor[anchorID] = true
			for _, ruleIdx := range m.anchorRules[anchorID] {
				hit[ruleIdx] = true
			}
		}
	}
	for _, text := range haystacks {
		if text == "" {
			continue
		}
		state := int32(0)
		for i := 0; i < len(text); i++ {
			ch := text[i]
			for {
				next := m.child(state, ch)
				if next >= 0 {
					state = next
					break
				}
				if state == 0 {
					break
				}
				state = m.nodes[state].fail
			}
			if len(m.nodes[state].outputs) > 0 {
				emit(state)
			}
			for d := m.nodes[state].dict; d >= 0; d = m.nodes[d].dict {
				emit(d)
			}
		}
	}
	return hit
}

type anchorMatcherCacheKey struct {
	first       *WebFingerprintExpressionRule
	count       int
	firstID     int64
	lastID      int64
	firstTech   string
	firstAnchor string
}

var anchorMatcherCache sync.Map

// webFingerprintAnchorMatcher returns a cached automaton for the loaded pack.
// Small ad-hoc rule sets (tests, single-rule checks) are built on demand so
// their transient slice addresses never accumulate cache entries.
func webFingerprintAnchorMatcher(rules []WebFingerprintExpressionRule) *anchorMatcher {
	if len(rules) < 32 {
		return newAnchorMatcher(rules)
	}
	key := anchorMatcherCacheKey{
		first: &rules[0], count: len(rules),
		firstID: rules[0].ID, lastID: rules[len(rules)-1].ID,
		firstTech: rules[0].Technology,
	}
	if len(rules[0].Anchors) > 0 {
		key.firstAnchor = rules[0].Anchors[0]
	}
	if cached, ok := anchorMatcherCache.Load(key); ok {
		return cached.(*anchorMatcher)
	}
	matcher := newAnchorMatcher(rules)
	actual, _ := anchorMatcherCache.LoadOrStore(key, matcher)
	return actual.(*anchorMatcher)
}
