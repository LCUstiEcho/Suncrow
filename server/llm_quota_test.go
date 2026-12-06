package server

import (
	"testing"
	"time"
)

func TestLLMQuotaGateBlocksExhaustedWindowUntilReset(t *testing.T) {
	now := time.Now().UTC()
	reset := now.Add(2 * time.Hour)
	gate := newLLMQuotaGate(nil)
	gate.Observe(7, llmQuotaCheck{
		Status:    llmCheckOK,
		CheckedAt: ptrTime(now.Add(-time.Minute)),
		Windows: []llmQuotaWindow{{
			Name:     "5 hours",
			Used:     100,
			ResetsAt: &reset,
		}},
	})

	block, ok := gate.Lookup(7, now)
	if !ok {
		t.Fatal("fresh exhausted window should block routing")
	}
	if block.Reason != "5 hours" || !block.ResetAt.Equal(reset) {
		t.Fatalf("block = %+v, want reason 5 hours and reset %v", block, reset)
	}
	if _, ok := gate.Lookup(7, reset.Add(time.Second)); ok {
		t.Fatal("block should expire at the provider reset time")
	}
}

func TestLLMQuotaGateIgnoresStaleAndNonConclusiveChecks(t *testing.T) {
	now := time.Now().UTC()
	gate := newLLMQuotaGate(nil)
	gate.Observe(1, llmQuotaCheck{
		Status:    llmCheckOK,
		CheckedAt: ptrTime(now.Add(-llmQuotaSnapshotTTL - time.Minute)),
		Windows:   []llmQuotaWindow{{Name: "5 hours", Used: 100}},
	})
	gate.Observe(2, llmQuotaCheck{Status: llmCheckUnsupported, CheckedAt: ptrTime(now)})
	gate.Observe(3, llmQuotaCheck{Status: llmCheckError, CheckedAt: ptrTime(now)})
	gate.Observe(4, llmQuotaCheck{
		Status:    llmCheckOK,
		CheckedAt: ptrTime(now),
		Windows:   []llmQuotaWindow{{Name: "5 hours", Used: 100, Unlimited: true}},
	})
	for _, id := range []int64{1, 2, 3, 4} {
		if gate.Blocked(id) {
			t.Fatalf("profile %d should not be blocked", id)
		}
	}
}

func TestLLMQuotaGateBalanceOnlyWhenNoWindows(t *testing.T) {
	now := time.Now().UTC()
	gate := newLLMQuotaGate(nil)
	gate.Observe(1, llmQuotaCheck{
		Status:    llmCheckOK,
		CheckedAt: ptrTime(now),
		Balance:   &llmBalanceCheck{Amount: 0, Display: "¥0.00"},
	})
	if !gate.Blocked(1) {
		t.Fatal("zero balance without quota windows should block")
	}
	gate.Observe(2, llmQuotaCheck{
		Status:    llmCheckOK,
		CheckedAt: ptrTime(now),
		Balance:   &llmBalanceCheck{Amount: 0, Display: "¥0.00"},
		Windows:   []llmQuotaWindow{{Name: "Month", Used: 20}},
	})
	if gate.Blocked(2) {
		t.Fatal("zero cash balance with an available subscription window should not block")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
