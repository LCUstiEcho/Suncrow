package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestProxyNodeLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	cs := d.Companies()
	companyID, _, err := cs.UpsertCompany(fmt.Sprintf("Proxy Test %d", time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM audit_events WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	if _, err := d.Exec(`
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now(), now() + interval '1 day')`,
		companyID, fmt.Sprintf("proxy-test-%d", time.Now().UnixNano())); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	store := d.ProxyNodes()
	node, err := store.Create(ctx, ProxyNodeCreate{
		Name:          "a-office",
		CompanyID:     companyID,
		ExecutionMode: "tunnel",
		BuildChannel:  "modern",
		Capacity:      2,
		Labels:        map[string]string{"network": "office"},
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if node.Status != "pending" || node.ExecutionMode != "tunnel" {
		t.Fatalf("created node = %+v", node)
	}
	if node.MaxStreamsPerTask != 16 {
		t.Errorf("max_streams_per_task = %d, want 16", node.MaxStreamsPerTask)
	}

	if _, err := store.Create(ctx, ProxyNodeCreate{
		Name: "A-OFFICE", CompanyID: companyID, ExecutionMode: "tunnel",
	}, "test"); !errors.Is(err, ErrProxyNodeConflict) {
		t.Fatalf("duplicate name error = %v, want ErrProxyNodeConflict", err)
	}

	tokenHash := strings.Repeat("a", 64)
	if _, err := store.CreateEnrollmentToken(ctx, node.ID, tokenHash, time.Now().Add(15*time.Minute), "test"); err != nil {
		t.Fatal(err)
	}
	enrolled, err := store.CompleteEnrollment(ctx, ProxyEnrollmentComplete{
		TokenHash:       tokenHash,
		Version:         "test",
		Platform:        "linux/amd64",
		OSBuild:         "test",
		CertSerial:      "01",
		CertFingerprint: strings.Repeat("b", 64),
		CertNotAfter:    time.Now().Add(24 * time.Hour),
		Labels:          map[string]string{"network": "office"},
		Capacity:        2,
		RemoteAddr:      "127.0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if enrolled.EnrolledAt == nil || enrolled.CertSerial != "01" {
		t.Fatalf("enrolled node = %+v", enrolled)
	}

	approved, err := store.Approve(ctx, node.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != "approved" || approved.ApprovedAt == nil {
		t.Fatalf("approved node = %+v", approved)
	}
	if _, err := store.Approve(ctx, node.ID, "test"); !errors.Is(err, ErrProxyNodeInvalid) {
		t.Fatalf("second approve error = %v, want ErrProxyNodeInvalid", err)
	}

	drained, err := store.Drain(ctx, node.ID, "maintenance", "test")
	if err != nil {
		t.Fatal(err)
	}
	if drained.DesiredState != "draining" || drained.DrainReason != "maintenance" {
		t.Fatalf("drained node = %+v", drained)
	}

	revoked, err := store.Revoke(ctx, node.ID, "decommission", "test")
	if err != nil {
		t.Fatal(err)
	}
	if revoked.Status != "revoked" || revoked.RevokedAt == nil {
		t.Fatalf("revoked node = %+v", revoked)
	}

	rejectedNode, err := store.Create(ctx, ProxyNodeCreate{
		Name: "a-rejected", CompanyID: companyID, ExecutionMode: "tunnel",
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := store.Reject(ctx, rejectedNode.ID, "not authorized", "test")
	if err != nil {
		t.Fatal(err)
	}
	if rejected.Status != "revoked" || rejected.RevokedReason != "not authorized" {
		t.Fatalf("rejected node = %+v", rejected)
	}

	summary, err := store.Summary(ctx, companyID)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Nodes.Total != 2 || summary.Nodes.Pending != 0 || summary.Coverage.Unverified != 1 {
		t.Fatalf("summary = %+v", summary)
	}

	audit, err := store.ListAudit(ctx, node.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) < 4 {
		t.Fatalf("audit events = %d, want at least 4", len(audit))
	}
}
