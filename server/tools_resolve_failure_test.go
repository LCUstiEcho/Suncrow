package server

import (
	"context"
	"database/sql"
	"testing"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

// When the tools table cannot be read, Auto's nil base list must come back as
// an empty list: Norma reads nil as "install my own unconfined default tools".
func TestToolResolveCatalogFailureReturnsEmptyList(t *testing.T) {
	sqlDB, err := sql.Open("pgx", "postgres://127.0.0.1:1/unused?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close() // every query now fails without touching the network
	oldBinding, oldCapture := agent.FindingTrafficBindingEnabled(), agent.TrafficCaptureEnabled()
	t.Cleanup(func() {
		agent.SetToolResolve(nil)
		agent.SetFindingTrafficBindingEnabled(oldBinding)
		agent.SetTrafficCaptureEnabled(oldCapture)
	})
	wireTools(&db.DB{DB: sqlDB}, nil)

	got := agent.ToolResolve()(context.Background(), "auto", nil)
	if got == nil || len(got) != 0 {
		t.Fatalf("catalogue failure returned %#v, want an empty non-nil list", got)
	}
}

// A non-empty incoming list is no exception: the list AugmentTools passes in
// already carries host/domain tools (orchestration, platform, access, custom
// tools, the task ToolSet) and only the catalogue check below can prove one
// enabled and bound. Without the catalogue nothing may pass through.
func TestToolResolveCatalogFailureDropsNonEmptyBase(t *testing.T) {
	sqlDB, err := sql.Open("pgx", "postgres://127.0.0.1:1/unused?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close() // every query now fails without touching the network
	oldBinding, oldCapture := agent.FindingTrafficBindingEnabled(), agent.TrafficCaptureEnabled()
	t.Cleanup(func() {
		agent.SetToolResolve(nil)
		agent.SetFindingTrafficBindingEnabled(oldBinding)
		agent.SetTrafficCaptureEnabled(oldCapture)
	})
	wireTools(&db.DB{DB: sqlDB}, nil)

	base := agent.NewToolSet(nil, "worker").WorkerTools()
	if len(base) == 0 {
		t.Fatal("fixture has no worker tools")
	}
	got := agent.ToolResolve()(context.Background(), "worker", base)
	if got == nil || len(got) != 0 {
		t.Fatalf("catalogue failure let %d tool(s) through, want an empty non-nil list", len(got))
	}
}
