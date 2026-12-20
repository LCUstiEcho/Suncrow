package agent

import (
	"context"
	"slices"
	"testing"

	"github.com/LCUstiEcho/suncrow/traffic"
)

func TestRunInfoAttachesTrafficReadDomain(t *testing.T) {
	taskCtx := WithRunInfo(context.Background(), RunInfo{TaskID: 42})
	if got := traffic.ReadTaskIDsFrom(taskCtx); !slices.Equal(got, []int64{42}) {
		t.Fatalf("task run reading domain = %v, want [42]", got)
	}
	chatCtx := WithRunInfo(context.Background(), RunInfo{SessionID: "s1"})
	if got := traffic.ReadTaskIDsFrom(chatCtx); len(got) != 0 {
		t.Fatalf("task-less chat must have no reading domain, got %v", got)
	}
	triggered := WithSourceTasks(context.Background(), []int64{7, 8})
	if got := traffic.ReadTaskIDsFrom(triggered); !slices.Equal(got, []int64{7, 8}) {
		t.Fatalf("source task reading domain = %v, want [7 8]", got)
	}
	// Chat wraps the triggered context with a SessionID-only RunInfo; it must
	// not wipe the server-attached source task domain.
	wrapped := WithRunInfo(triggered, RunInfo{SessionID: "s2"})
	if got := traffic.ReadTaskIDsFrom(wrapped); !slices.Equal(got, []int64{7, 8}) {
		t.Fatalf("triggered chat lost its reading domain: %v", got)
	}
}
