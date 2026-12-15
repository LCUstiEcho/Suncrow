package server

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/postex"
)

type countingC2Adapter struct {
	stubC2Adapter
	syncs int
}

func (c *countingC2Adapter) Sync(context.Context, postex.C2Target) ([]db.C2SessionSnapshot, error) {
	c.syncs++
	return nil, nil
}

func TestC2SyncIntervalFromEnv(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want time.Duration
	}{
		{"", defaultC2SyncInterval},
		{"30s", 30 * time.Second},
		{"2m", 2 * time.Minute},
		{"1s", minC2SyncInterval},
		{"0", 0},
		{"off", 0},
		{"not-a-duration", defaultC2SyncInterval},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			t.Setenv("SUNCROW_C2_SYNC_INTERVAL", tc.raw)
			if got := c2SyncIntervalFromEnv(); got != tc.want {
				t.Fatalf("c2SyncIntervalFromEnv(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestC2SyncSchedulerStepSyncsEnabledProviders(t *testing.T) {
	h := newScanAPIHarness(t)
	enableAccessToolsC2(t, h)
	f := newAccessToolFixture(t, h, "", false)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	credential := json.RawMessage(`{"cert":"cert","key":"key","ca":"ca","token":"token"}`)
	provider, err := h.s.m.pg.CreateC2Provider(ctx, db.C2ProviderInput{
		Name:       fmt.Sprintf("sync-enabled-%d", suffix),
		CompanyID:  f.companyID,
		Endpoint:   "grpc+tls://127.0.0.1:31337",
		Credential: credential,
	}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := h.s.m.pg.CreateC2Provider(ctx, db.C2ProviderInput{
		Name:       fmt.Sprintf("sync-disabled-%d", suffix),
		CompanyID:  f.companyID,
		Endpoint:   "grpc+tls://127.0.0.1:31338",
		Credential: credential,
	}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.m.pg.Exec(`UPDATE c2_providers SET status='disabled' WHERE id=$1`, disabled.ID); err != nil {
		t.Fatal(err)
	}

	adapter := &countingC2Adapter{}
	svc, _, err := h.s.accessPlane()
	if err != nil {
		t.Fatal(err)
	}
	svc.C2 = adapter

	newC2SyncScheduler(h.s).step(ctx)
	if adapter.syncs != 1 {
		t.Fatalf("adapter syncs = %d, want 1 enabled provider", adapter.syncs)
	}
	updated, err := h.s.m.pg.GetC2Provider(ctx, provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "healthy" || updated.LastSyncedAt == nil {
		t.Fatalf("enabled provider after sync = %+v", updated)
	}
	skipped, err := h.s.m.pg.GetC2Provider(ctx, disabled.ID)
	if err != nil {
		t.Fatal(err)
	}
	if skipped.Status != "disabled" || skipped.LastSyncedAt != nil {
		t.Fatalf("disabled provider was synced: %+v", skipped)
	}
}
