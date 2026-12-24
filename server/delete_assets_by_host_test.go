package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
)

// PG test: delete_assets_by_host is a two-step, audited operation. A fabricated
// token deletes nothing; a dry-run reports the matched scope without deleting;
// the confirm call needs the token issued for the same host and matched set,
// consumes it once, and writes the audit row with the deletion.
func TestDeleteAssetsByHostDryRunConfirmAndAudit(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	seed := time.Now().UnixNano()
	root := fmt.Sprintf("destruct-host-%d.example", seed)
	sub := "app." + root
	as := d.Assets()
	src := db.AssetProvenanceInput{SourceKind: db.AssetSourceScan, SourceRef: fmt.Sprintf("destruct-test:%d", seed)}
	insert := func() {
		if _, err := as.WithSource(src).UpsertRootDomain(db.UpsertRootDomainReq{Domain: root}); err != nil {
			t.Fatal(err)
		}
		if _, err := as.WithSource(src).UpsertHTTPService(db.UpsertHTTPServiceReq{URL: "https://" + sub}); err != nil {
			t.Fatal(err)
		}
	}
	insert()
	auditTarget := "assets:host:" + root
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE domain=$1 OR root_domain=$1`, root)
		_, _ = d.Exec(`DELETE FROM audit_events WHERE target=$1`, auditTarget)
	})
	countAssets := func() int {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM assets WHERE domain=$1 OR root_domain=$1`, root).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	countAudit := func() int {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM audit_events WHERE action='asset.delete_by_host' AND target=$1`, auditTarget).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	s := &Server{m: &Manager{pg: d}}
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{AgentKey: "auto"})
	call := func(body string) (string, bool) {
		res, err := s.toolDeleteAssetsByHost().Call(ctx, json.RawMessage(body), nil)
		if err != nil {
			t.Fatal(err)
		}
		return res.Flatten(), res.IsError
	}
	type reply struct {
		DryRun        bool             `json:"dry_run"`
		Host          string           `json:"host"`
		Matched       int64            `json:"matched"`
		ByType        map[string]int64 `json:"by_type"`
		Hosts         []string         `json:"hosts"`
		ConfirmToken  string           `json:"confirm_token"`
		Deleted       int64            `json:"deleted"`
		DeletedByType map[string]int64 `json:"deleted_by_type"`
	}
	parse := func(msg string) reply {
		t.Helper()
		var r reply
		if err := json.Unmarshal([]byte(msg), &r); err != nil {
			t.Fatalf("reply is not JSON: %v\n%s", err, msg)
		}
		return r
	}

	before := countAssets()
	if before < 2 {
		t.Fatalf("fixture assets = %d, want root + subdomain rows", before)
	}

	// 1) A fabricated token deletes nothing.
	if msg, isErr := call(fmt.Sprintf(`{"host":%q,"confirm_token":"not-a-real-token"}`, root)); !isErr || !strings.Contains(msg, "invalid or expired confirm_token") {
		t.Fatalf("fabricated token: isErr=%v msg=%q", isErr, msg)
	}
	if got := countAssets(); got != before {
		t.Fatalf("fabricated token deleted assets: %d -> %d", before, got)
	}

	// 2) Dry-run shows the matched scope, issues a token, deletes nothing.
	msg, isErr := call(fmt.Sprintf(`{"host":%q}`, root))
	if isErr {
		t.Fatalf("dry-run failed: %s", msg)
	}
	dry := parse(msg)
	if !dry.DryRun || dry.Matched != int64(before) || dry.ConfirmToken == "" || dry.Host != root {
		t.Fatalf("dry-run reply = %+v", dry)
	}
	if len(dry.ByType) == 0 || len(dry.Hosts) == 0 {
		t.Fatalf("dry-run reply lacks scope detail: %+v", dry)
	}
	if got := countAssets(); got != before {
		t.Fatalf("dry-run deleted assets: %d -> %d", before, got)
	}
	if got := countAudit(); got != 0 {
		t.Fatalf("dry-run wrote %d audit rows", got)
	}

	// 3) The token is bound to the host: another host is refused, nothing is deleted.
	if msg, isErr := call(fmt.Sprintf(`{"host":%q,"confirm_token":%q}`, sub, dry.ConfirmToken)); !isErr || !strings.Contains(msg, "invalid or expired confirm_token") {
		t.Fatalf("token used on another host: isErr=%v msg=%q", isErr, msg)
	}
	if got := countAssets(); got != before {
		t.Fatalf("mismatched-host confirm deleted assets: %d -> %d", before, got)
	}

	// 4) Confirm with the right host and token deletes the matched set and audits it.
	msg, isErr = call(fmt.Sprintf(`{"host":%q,"confirm_token":%q}`, root, dry.ConfirmToken))
	if isErr {
		t.Fatalf("confirm failed: %s", msg)
	}
	done := parse(msg)
	if done.Deleted != int64(before) || done.Host != root {
		t.Fatalf("confirm reply = %+v", done)
	}
	if got := countAssets(); got != 0 {
		t.Fatalf("assets left after confirm: %d", got)
	}
	var actorType, actorID string
	var deleted int64
	if err := d.QueryRow(`SELECT actor_type, actor_id, COALESCE((after->>'deleted')::bigint, -1)
FROM audit_events WHERE action='asset.delete_by_host' AND target=$1 ORDER BY id DESC LIMIT 1`, auditTarget).
		Scan(&actorType, &actorID, &deleted); err != nil {
		t.Fatalf("audit row missing: %v", err)
	}
	if actorType != "agent" || actorID != "auto" || deleted != int64(before) {
		t.Fatalf("audit row = actor_type=%q actor_id=%q deleted=%d, want agent/auto/%d", actorType, actorID, deleted, before)
	}

	// 5) The token is single-use: replaying it deletes nothing.
	if msg, isErr := call(fmt.Sprintf(`{"host":%q,"confirm_token":%q}`, root, dry.ConfirmToken)); !isErr || !strings.Contains(msg, "invalid or expired confirm_token") {
		t.Fatalf("replayed token: isErr=%v msg=%q", isErr, msg)
	}

	// 6) A scope change between dry-run and confirm refuses the deletion.
	insert()
	msg, _ = call(fmt.Sprintf(`{"host":%q}`, root))
	stale := parse(msg)
	if stale.ConfirmToken == "" || stale.Matched == 0 {
		t.Fatalf("second dry-run reply = %+v", stale)
	}
	if _, err := as.WithSource(src).UpsertHTTPService(db.UpsertHTTPServiceReq{URL: "https://other." + root}); err != nil {
		t.Fatal(err)
	}
	beforeStale := countAssets()
	if msg, isErr := call(fmt.Sprintf(`{"host":%q,"confirm_token":%q}`, root, stale.ConfirmToken)); !isErr || !strings.Contains(msg, "changed since the dry-run") {
		t.Fatalf("stale-scope confirm: isErr=%v msg=%q", isErr, msg)
	}
	if got := countAssets(); got != beforeStale {
		t.Fatalf("stale-scope confirm deleted assets: %d -> %d", beforeStale, got)
	}
	// The stale token was consumed: a fresh dry-run is required.
	if msg, isErr := call(fmt.Sprintf(`{"host":%q,"confirm_token":%q}`, root, stale.ConfirmToken)); !isErr || !strings.Contains(msg, "invalid or expired confirm_token") {
		t.Fatalf("stale token reuse: isErr=%v msg=%q", isErr, msg)
	}
}
