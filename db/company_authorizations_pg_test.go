package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCompanyAuthorizationAutoReferencePG(t *testing.T) {
	d, err := Open(scratchDSN(t, "company_authorization_auto_ref"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("auto-ref-%d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Companies().DeleteCompanyWithAssets(companyID, true)
	})
	now := time.Now().UTC()
	input := CompanyAuthorizationCreate{
		AuthorizedBy: "Security Lead",
		StartsAt:     now.Add(-time.Minute),
		EndsAt:       now.Add(time.Hour),
	}
	first, err := d.Authorizations().Create(ctx, companyID, input, "test")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first.AuthorizationRef, "AUTH-") {
		t.Fatalf("auto reference = %q", first.AuthorizationRef)
	}
	second, err := d.Authorizations().Create(ctx, companyID, input, "test")
	if err != nil {
		t.Fatal(err)
	}
	if second.AuthorizationRef == first.AuthorizationRef {
		t.Fatalf("auto references collided: %q", first.AuthorizationRef)
	}
	input.AuthorizationRef = "SOW-2026-014"
	custom, err := d.Authorizations().Create(ctx, companyID, input, "test")
	if err != nil {
		t.Fatal(err)
	}
	if custom.AuthorizationRef != "SOW-2026-014" {
		t.Fatalf("explicit reference was overwritten: %q", custom.AuthorizationRef)
	}
}
