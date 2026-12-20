package server

import (
	"context"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestBindingChangeWithdrawsVerifiedStatus(t *testing.T) {
	s, fid := newRetestServer(t)
	ctx := context.Background()
	if err := s.m.pg.SetFindingVerification(fid, db.VerificationVerified, 3, "quote matched"); err != nil {
		t.Fatal(err)
	}
	s.invalidateFindingVerificationOnBindingChange(ctx, fid)
	f, err := s.m.pg.GetFinding(fid)
	if err != nil || f == nil {
		t.Fatalf("finding: %v", err)
	}
	if f.VerificationStatus != db.VerificationUnverified || !strings.Contains(f.VerificationNote, "bindings changed") {
		t.Fatalf("verified must be withdrawn on binding change: status=%q note=%q", f.VerificationStatus, f.VerificationNote)
	}
	if f.PoELevel != 3 {
		t.Fatalf("poe level must be preserved, got %d", f.PoELevel)
	}
	if err := s.m.pg.SetFindingVerification(fid, db.VerificationUnverified, 0, "keep me"); err != nil {
		t.Fatal(err)
	}
	s.invalidateFindingVerificationOnBindingChange(ctx, fid)
	f, _ = s.m.pg.GetFinding(fid)
	if f.VerificationNote != "keep me" {
		t.Fatalf("unverified note was overwritten: %q", f.VerificationNote)
	}
}
