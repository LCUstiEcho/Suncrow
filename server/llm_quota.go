package server

import (
	"encoding/json"
	"math"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// llmQuotaSnapshotTTL bounds how long a persisted quota observation may keep a
// profile out of the failover chain. A stale "100% used" is not evidence that
// the account is still exhausted after a reset or a plan change.
const llmQuotaSnapshotTTL = 30 * time.Minute

type llmQuotaBlock struct {
	Reason    string
	CheckedAt time.Time
	ResetAt   time.Time
	Until     time.Time
}

// llmQuotaGate is the in-memory, per-process view of quota exhaustion. It is
// deliberately advisory: only a fresh, explicit 100%-used window (or a
// zero-balance account with no window data) blocks routing. Unknown,
// unsupported, failed and stale checks never block.
type llmQuotaGate struct {
	mu     sync.RWMutex
	blocks map[int64]llmQuotaBlock
}

func newLLMQuotaGate(pg *db.DB) *llmQuotaGate {
	g := &llmQuotaGate{blocks: map[int64]llmQuotaBlock{}}
	if pg == nil {
		return g
	}
	records, err := pg.LoadLLMProviderChecks(nil)
	if err != nil {
		return g
	}
	for _, rec := range records {
		var check llmProviderCheck
		if json.Unmarshal(rec.Result, &check) != nil {
			continue
		}
		normalizeLLMCheck(&check)
		g.Observe(rec.ProfileID, check.Quota)
	}
	return g
}

func (g *llmQuotaGate) Observe(profileID int64, quota llmQuotaCheck) {
	if g == nil {
		return
	}
	now := time.Now().UTC()
	block, ok := quotaBlockFromCheck(quota, now)
	g.mu.Lock()
	defer g.mu.Unlock()
	if !ok || !block.Until.After(now) {
		delete(g.blocks, profileID)
		return
	}
	g.blocks[profileID] = block
}

func (g *llmQuotaGate) Clear(profileID int64) {
	if g == nil {
		return
	}
	g.mu.Lock()
	delete(g.blocks, profileID)
	g.mu.Unlock()
}

func (g *llmQuotaGate) Blocked(profileID int64) bool {
	_, ok := g.Lookup(profileID, time.Now().UTC())
	return ok
}

func (g *llmQuotaGate) Lookup(profileID int64, now time.Time) (llmQuotaBlock, bool) {
	if g == nil {
		return llmQuotaBlock{}, false
	}
	g.mu.RLock()
	block, ok := g.blocks[profileID]
	g.mu.RUnlock()
	if !ok {
		return llmQuotaBlock{}, false
	}
	if block.Until.After(now) {
		return block, true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	block, ok = g.blocks[profileID]
	if !ok || !block.Until.After(now) {
		delete(g.blocks, profileID)
		return llmQuotaBlock{}, false
	}
	return block, true
}

func (g *llmQuotaGate) Snapshot(now time.Time) map[int64]llmQuotaBlock {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make(map[int64]llmQuotaBlock, len(g.blocks))
	for id, block := range g.blocks {
		if !block.Until.After(now) {
			delete(g.blocks, id)
			continue
		}
		out[id] = block
	}
	return out
}

func quotaBlockFromCheck(quota llmQuotaCheck, now time.Time) (llmQuotaBlock, bool) {
	if quota.Status != llmCheckOK || quota.CheckedAt == nil {
		return llmQuotaBlock{}, false
	}
	checkedAt := quota.CheckedAt.UTC()
	age := now.Sub(checkedAt)
	if age < -time.Minute || age > llmQuotaSnapshotTTL {
		return llmQuotaBlock{}, false
	}

	var (
		exhausted bool
		reason    string
		resetAt   time.Time
	)
	for _, window := range quota.Windows {
		if window.Unlimited || window.Text || window.Aside {
			continue
		}
		if math.IsNaN(window.Used) || math.IsInf(window.Used, 0) || window.Used < 99.5 {
			continue
		}
		exhausted = true
		if reason == "" {
			reason = window.Name
		}
		if window.ResetsAt != nil {
			reset := window.ResetsAt.UTC()
			if reset.After(now) && (resetAt.IsZero() || reset.Before(resetAt)) {
				resetAt = reset
			}
		}
	}
	// A zero balance is only conclusive when the provider returned no quota
	// windows. Subscription plans can legitimately report a zero cash balance
	// while their rolling limits are still available.
	if !exhausted && quota.Balance != nil && len(quota.Windows) == 0 && quota.Balance.Amount <= 0 {
		exhausted = true
		reason = "Balance"
	}
	if !exhausted {
		return llmQuotaBlock{}, false
	}

	until := resetAt
	if until.IsZero() {
		until = checkedAt.Add(llmQuotaSnapshotTTL)
	}
	if !until.After(now) {
		return llmQuotaBlock{}, false
	}
	return llmQuotaBlock{
		Reason:    reason,
		CheckedAt: checkedAt,
		ResetAt:   resetAt,
		Until:     until,
	}, true
}
