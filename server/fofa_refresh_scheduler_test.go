package server

import (
	"errors"
	"testing"
	"time"
)

func TestFofaFailureDedupeKey(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	quota := errors.New("monthly query budget exhausted")
	network := errors.New("dial tcp: timeout")

	first := fofaFailureDedupeKey(7, quota, now)
	if again := fofaFailureDedupeKey(7, errors.New("  monthly query budget exhausted  "), now.Add(time.Hour)); again != first {
		t.Fatalf("same plan/error/day should dedupe: %q vs %q", first, again)
	}
	if nextDay := fofaFailureDedupeKey(7, quota, now.Add(24*time.Hour)); nextDay == first {
		t.Fatal("a new UTC day should allow a new alert")
	}
	if otherError := fofaFailureDedupeKey(7, network, now); otherError == first {
		t.Fatal("a different error signature should alert again")
	}
	if otherPlan := fofaFailureDedupeKey(8, quota, now); otherPlan == first {
		t.Fatal("different plans must not share a dedupe key")
	}
}
