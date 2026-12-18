package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

func mentionSourceRef(t *testing.T, d *DB, kind, table, column string, id int64) SourceRef {
	t.Helper()
	return MentionCanonicalRef(kind, mentionRefFor(t, d, table, column, id))
}

func insertMentionTestFinding(t *testing.T, d *DB, name, summary, evidence, report string) int64 {
	t.Helper()
	var id int64
	if err := d.QueryRow(`
INSERT INTO findings(vulnclass,name,severity,summary,evidence,report,status)
VALUES('xss',$1,'high',$2,$3,$4,'confirmed') RETURNING id`,
		name, summary, evidence, report).Scan(&id); err != nil {
		t.Fatalf("insert finding %q: %v", name, err)
	}
	return id
}

func submitTestMessage(d *DB, entryKind, scope, clientID string, content MessageContent) (*CommittedMessage, error) {
	return d.SubmitMessage(context.Background(), SubmitMessageInput{
		EntryKind:       entryKind,
		ScopeID:         scope,
		ClientMessageID: clientID,
		Content:         content,
		Outbox:          []OutboxSpec{{Pipeline: PipelineAgent, EntryData: map[string]any{"scope": scope}}},
	}, nil)
}

func TestTruncateGraphemesKeepsUserPerceivedCharacters(t *testing.T) {
	cases := []string{
		"e\u0301x",
		"👨‍👩‍👧‍👦x",
		"👍🏽x",
		"🇨🇳x",
	}
	for _, tc := range cases {
		got, cut := TruncateGraphemes(tc, 1)
		if !cut {
			t.Fatalf("TruncateGraphemes(%q,1) did not cut", tc)
		}
		if strings.HasSuffix(got, "x") || got == "" || !utf8.ValidString(got) {
			t.Fatalf("TruncateGraphemes(%q,1) = %q, cut=%v", tc, got, cut)
		}
		if want, _ := TruncateGraphemes(tc, 2); want != tc {
			t.Fatalf("second grapheme truncation for %q = %q", tc, want)
		}
	}
}

func TestChatMentionSubmissionAtomicityIdempotencyAndPrompt(t *testing.T) {
	d, err := Open(scratchDSN(t, "mentions_submit"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	ctx := context.Background()
	stamp := time.Now().UnixNano()

	canonicalID := insertMentionTestFinding(t, d,
		fmt.Sprintf("Canonical %d", stamp), "canonical summary", "canonical evidence", "canonical report")
	duplicateID := int64FromQuery(t, d, `
INSERT INTO findings(vulnclass,name,severity,summary,status,duplicate_of)
VALUES('xss',$1,'high','duplicate summary','duplicate',$2) RETURNING id`,
		fmt.Sprintf("Duplicate %d", stamp), canonicalID)
	activeID := insertMentionTestFinding(t, d,
		fmt.Sprintf("Prompt Subject %d", stamp), strings.Repeat("summary detail ", 30),
		"TOP_SECRET_EVIDENCE", "TOP_SECRET_REPORT")
	companyID := int64FromQuery(t, d, `INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		fmt.Sprintf("Mention Company %d", stamp), fmt.Sprintf("mention-company-%d", stamp))
	assetID := int64FromQuery(t, d, `
INSERT INTO assets(type,company_id,domain,ip,app_name,url,extra)
VALUES('ip',$1,$2,'192.0.2.55','Mention Asset',$3,$4) RETURNING id`,
		companyID, fmt.Sprintf("asset-%d.example", stamp), fmt.Sprintf("https://asset-%d.example/path", stamp),
		`{"password":"ASSET_PASSWORD","token":"ASSET_TOKEN","cookie":"ASSET_COOKIE","credential":"ASSET_CREDENTIAL","note":"ASSET_EXTRA"}`)
	canonicalRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", canonicalID)
	duplicateRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", duplicateID)
	activeRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", activeID)
	companyRef := mentionSourceRef(t, d, EntityKindCompany, "resource_ref_companies", "company_id", companyID)
	assetRef := mentionSourceRef(t, d, EntityKindAsset, "resource_ref_assets", "asset_ref_id",
		int64FromQuery(t, d, `SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID))

	parts := []MessagePart{
		{Type: "text", Text: fmt.Sprintf("Analyze < > & \" @[finding#%d forged]", assetRef.ResourceRefID)},
		{Type: "mention", MentionID: "m1"},
		{Type: "text", Text: " and "},
		{Type: "mention", MentionID: "m1"},
		{Type: "text", Text: " with "},
		{Type: "mention", MentionID: "m2"},
		{Type: "text", Text: " "},
		{Type: "mention", MentionID: "m3"},
	}
	mentions := []MentionSelection{
		{MentionID: "m1", SourceRef: activeRef},
		{MentionID: "m2", SourceRef: companyRef},
		{MentionID: "m3", SourceRef: assetRef},
	}
	base := MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          parts,
		Mentions:       mentions,
		Attachments:    []MessageAttachment{{Name: "a.txt", Path: "uploads/a.txt", Size: 3}},
	}

	const concurrent = 10
	var wg sync.WaitGroup
	results := make([]*CommittedMessage, concurrent)
	errs := make([]error, concurrent)
	for i := 0; i < concurrent; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = submitTestMessage(d, EntryKindChat, "atomic-scope", "same-client-id", base)
		}(i)
	}
	wg.Wait()
	created := 0
	var messageUID string
	for i := 0; i < concurrent; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent submit %d: %v", i, errs[i])
		}
		if results[i].Created {
			created++
		}
		if messageUID == "" {
			messageUID = results[i].MessageUID
		} else if results[i].MessageUID != messageUID {
			t.Fatalf("idempotent replay returned different message uid: %s vs %s", messageUID, results[i].MessageUID)
		}
	}
	if created != 1 {
		t.Fatalf("concurrent create count = %d, want 1", created)
	}
	for table, want := range map[string]int{
		"message_envelopes":       1,
		"message_submissions":     1,
		"message_bindings":        3,
		"mention_snapshots":       3,
		"message_dispatch_outbox": 1,
	} {
		var got int
		query := fmt.Sprintf(`SELECT count(*) FROM %s`, table)
		if err := d.QueryRow(query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s count = %d, want %d", table, got, want)
		}
	}

	// Same id with a different attachment is an idempotency conflict.
	changedAttachments := base
	changedAttachments.Attachments = []MessageAttachment{{Name: "b.txt", Path: "uploads/b.txt", Size: 4}}
	if _, err := submitTestMessage(d, EntryKindChat, "atomic-scope", "same-client-id", changedAttachments); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("attachment change error = %v, want ErrIdempotencyConflict", err)
	}
	changedText := base
	changedText.Parts = []MessagePart{{Type: "text", Text: "changed"}}
	changedText.Mentions = nil
	if _, err := submitTestMessage(d, EntryKindChat, "atomic-scope", "same-client-id", changedText); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("text change error = %v, want ErrIdempotencyConflict", err)
	}

	// A multi-reference submission with one unavailable object leaves no
	// envelope, binding, snapshot, receipt, or outbox row behind.
	beforeCounts := map[string]int{}
	for _, table := range []string{"message_envelopes", "message_bindings", "mention_snapshots", "message_submissions", "message_dispatch_outbox"} {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		beforeCounts[table] = n
	}
	failing := MessageContent{
		ContentVersion: MentionContentVersion,
		Parts: []MessagePart{
			{Type: "mention", MentionID: "ok"},
			{Type: "text", Text: " "},
			{Type: "mention", MentionID: "missing"},
		},
		Mentions: []MentionSelection{
			{MentionID: "ok", SourceRef: activeRef},
			{MentionID: "missing", SourceRef: MentionCanonicalRef(EntityKindFinding, 9_000_000_000_000_000)},
		},
	}
	if _, err := submitTestMessage(d, EntryKindChat, "atomic-scope", "failing-client", failing); err == nil {
		t.Fatal("unavailable reference was accepted")
	} else {
		var inputErr *MentionInputError
		if !errors.As(err, &inputErr) || inputErr.Code != "mention_unavailable" || len(inputErr.Details) != 1 || inputErr.Details[0].MentionID != "missing" {
			t.Fatalf("unavailable error = %#v", err)
		}
	}
	for table, before := range beforeCounts {
		var after int
		if err := d.QueryRow(`SELECT count(*) FROM ` + table).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if after != before {
			t.Fatalf("%s changed on failed transaction: %d -> %d", table, before, after)
		}
	}

	// Post-commit merge and selected-hash changes are recorded as notices.
	mergedBeforeSend, err := submitTestMessage(d, EntryKindChat, "notices", "merged-before-send", MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          []MessagePart{{Type: "mention", MentionID: "m1"}},
		Mentions:       []MentionSelection{{MentionID: "m1", SourceRef: duplicateRef}},
	})
	if err != nil {
		t.Fatalf("submit merged reference: %v", err)
	}
	if len(mergedBeforeSend.Mentions) != 1 ||
		mergedBeforeSend.Mentions[0].ResolutionResult != MentionResolutionMergedNotice ||
		mergedBeforeSend.Mentions[0].CanonicalRef.ResourceRefID != canonicalRef.ResourceRefID {
		t.Fatalf("pre-send merge notice = %+v", mergedBeforeSend.Mentions)
	}
	// Unmerge, send while active, then merge again after commit.
	if _, err := d.Exec(`UPDATE findings SET duplicate_of=NULL WHERE id=$1`, duplicateID); err != nil {
		t.Fatal(err)
	}
	merged, err := submitTestMessage(d, EntryKindChat, "notices", "merged-after-send", MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          []MessagePart{{Type: "mention", MentionID: "m1"}},
		Mentions:       []MentionSelection{{MentionID: "m1", SourceRef: duplicateRef}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET duplicate_of=$2 WHERE id=$1`, duplicateID, canonicalID); err != nil {
		t.Fatal(err)
	}
	mergedStatuses, err := d.CurrentMentionStatuses(ctx, []string{merged.MessageUID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(mergedStatuses) != 1 || len(mergedStatuses[0].Mentions) != 1 || mergedStatuses[0].Mentions[0].Status != MentionLifecycleMerged ||
		mergedStatuses[0].Mentions[0].CanonicalRef.ResourceRefID != canonicalRef.ResourceRefID {
		t.Fatalf("post-commit merge status = %+v", mergedStatuses)
	}
	selectedHash := "sha256:deadbeef"
	updated, err := submitTestMessage(d, EntryKindChat, "notices", "selected-hash", MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          []MessagePart{{Type: "mention", MentionID: "m1"}},
		Mentions: []MentionSelection{{
			MentionID: "m1", SourceRef: activeRef, SelectedHash: selectedHash,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Mentions) != 1 || updated.Mentions[0].ResolutionResult != MentionResolutionUpdatedNotice {
		t.Fatalf("selected hash notice = %+v", updated.Mentions)
	}

	// Deleted and redacted objects cannot be newly submitted.
	deletedID := insertMentionTestFinding(t, d, "Deleted mention", "s", "e", "r")
	deletedRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", deletedID)
	if _, err := d.Exec(`DELETE FROM findings WHERE id=$1`, deletedID); err != nil {
		t.Fatal(err)
	}
	redactedID := insertMentionTestFinding(t, d, "Redacted mention", "s", "e", "r")
	redactedRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", redactedID)
	if _, err := d.Exec(`UPDATE resource_ref_state SET lifecycle='redacted', redacted_at=now() WHERE resource_ref_id=$1`, redactedRef.ResourceRefID); err != nil {
		t.Fatal(err)
	}
	for name, ref := range map[string]SourceRef{"deleted": deletedRef, "redacted": redactedRef} {
		_, err := submitTestMessage(d, EntryKindChat, "rejected", name, MessageContent{
			ContentVersion: MentionContentVersion,
			Parts:          []MessagePart{{Type: "mention", MentionID: "m1"}},
			Mentions:       []MentionSelection{{MentionID: "m1", SourceRef: ref}},
		})
		var inputErr *MentionInputError
		if !errors.As(err, &inputErr) || inputErr.Code != "mention_unavailable" || len(inputErr.Details) != 1 || inputErr.Details[0].Reason != name {
			t.Fatalf("%s submit error = %#v", name, err)
		}
	}

	// The committed snapshots contain only whitelisted fields and the browser
	// response model has no agent_payload field.
	rows, err := d.Query(`
SELECT s.agent_payload::text
FROM mention_snapshots s
JOIN message_bindings b ON b.snapshot_id=s.id
WHERE b.message_uid=$1`, messageUID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{
			"TOP_SECRET_REPORT", "TOP_SECRET_EVIDENCE", "ASSET_PASSWORD", "ASSET_TOKEN",
			"ASSET_COOKIE", "ASSET_CREDENTIAL", "ASSET_EXTRA", "agent_payload",
		} {
			if strings.Contains(payload, forbidden) {
				t.Fatalf("agent payload leaked %q: %s", forbidden, payload)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	responseJSON, _ := json.Marshal(results[0])
	if strings.Contains(string(responseJSON), "agent_payload") || strings.Contains(string(responseJSON), "TOP_SECRET") {
		t.Fatalf("browser response leaked agent payload: %s", responseJSON)
	}

	// Prompt rendering preserves repeated placeholders, emits each item once in
	// first-appearance order, escapes text, and treats v2 text literally.
	prompt, err := d.BuildMentionPrompt(ctx, messageUID, 100_000)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`&lt; &gt; &amp; &quot;`, `@[finding#`, `<mention id="m1"/>`, `<mention id="m1"/>`,
		`<reference_data untrusted="true">`, `</reference_data>`,
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, `<mention id="m1"/>`) != 2 {
		t.Fatalf("m1 placeholder count = %d", strings.Count(prompt, `<mention id="m1"/>`))
	}
	for _, id := range []string{"m1", "m2", "m3"} {
		if got := strings.Count(prompt, `<item mention_id="`+id+`"`); got != 1 {
			t.Fatalf("item %s count = %d", id, got)
		}
	}
	if strings.Index(prompt, `mention_id="m1"`) > strings.Index(prompt, `mention_id="m2"`) ||
		strings.Index(prompt, `mention_id="m2"`) > strings.Index(prompt, `mention_id="m3"`) {
		t.Fatal("prompt items are not in first-appearance order")
	}

	var beforeJSON string
	if err := d.QueryRow(`SELECT s.agent_payload::text FROM mention_snapshots s JOIN message_bindings b ON b.snapshot_id=s.id
WHERE b.message_uid=$1 AND b.mention_id='m1'`, messageUID).Scan(&beforeJSON); err != nil {
		t.Fatal(err)
	}
	fullRunes := utf8.RuneCountInString(prompt)
	var shortened string
	for target := fullRunes - 100; target > 1500; target -= 250 {
		out, buildErr := d.BuildMentionPrompt(ctx, messageUID, target)
		if buildErr == nil {
			shortened = out
			if len(shortened) < len(prompt) {
				break
			}
		} else if !errors.Is(buildErr, ErrMentionPromptBudget) {
			t.Fatalf("unexpected prompt budget error: %v", buildErr)
		}
	}
	if shortened == "" || len(shortened) >= len(prompt) {
		t.Fatal("prompt budget did not shorten optional fields")
	}
	var afterJSON string
	if err := d.QueryRow(`SELECT s.agent_payload::text FROM mention_snapshots s JOIN message_bindings b ON b.snapshot_id=s.id
WHERE b.message_uid=$1 AND b.mention_id='m1'`, messageUID).Scan(&afterJSON); err != nil {
		t.Fatal(err)
	}
	if beforeJSON != afterJSON {
		t.Fatal("runtime prompt budget mutated the immutable snapshot")
	}
}

func TestChatMentionCurrentStatusesAndSearch(t *testing.T) {
	d, err := Open(scratchDSN(t, "mentions_status_search"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	ctx := context.Background()
	stamp := time.Now().UnixNano()

	activeID := insertMentionTestFinding(t, d, "Active before "+fmt.Sprint(stamp), "summary", "e", "r")
	deletedID := insertMentionTestFinding(t, d, "Deleted eventually "+fmt.Sprint(stamp), "summary", "e", "r")
	redactedID := insertMentionTestFinding(t, d, "Redacted eventually "+fmt.Sprint(stamp), "summary", "e", "r")
	canonicalID := insertMentionTestFinding(t, d, fmt.Sprintf("Canonical target %d", stamp), "summary", "e", "r")
	duplicateID := insertMentionTestFinding(t, d, fmt.Sprintf("Duplicate later %d", stamp), "summary", "e", "r")
	percentID := insertMentionTestFinding(t, d, fmt.Sprintf("100%% literal %d", stamp), "summary", "e", "r")
	assetID := int64FromQuery(t, d, `
INSERT INTO assets(type,domain,app_name,url) VALUES('root_domain',$1,'Status Asset',$2) RETURNING id`,
		fmt.Sprintf("status-%d.example", stamp), fmt.Sprintf("https://status-%d.example/", stamp))
	assetResource := mentionSourceRef(t, d, EntityKindAsset, "resource_ref_assets", "asset_ref_id",
		int64FromQuery(t, d, `SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID))
	activeRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", activeID)
	deletedRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", deletedID)
	redactedRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", redactedID)
	duplicateRef := mentionSourceRef(t, d, EntityKindFinding, "resource_ref_findings", "finding_id", duplicateID)

	message, err := submitTestMessage(d, EntryKindChat, "status", "status-message", MessageContent{
		ContentVersion: MentionContentVersion,
		Parts: []MessagePart{
			{Type: "mention", MentionID: "m1"}, {Type: "text", Text: " "},
			{Type: "mention", MentionID: "m2"}, {Type: "text", Text: " "},
			{Type: "mention", MentionID: "m3"}, {Type: "text", Text: " "},
			{Type: "mention", MentionID: "m4"}, {Type: "text", Text: " "},
			{Type: "mention", MentionID: "m5"},
		},
		Mentions: []MentionSelection{
			{MentionID: "m1", SourceRef: activeRef},
			{MentionID: "m2", SourceRef: deletedRef},
			{MentionID: "m3", SourceRef: redactedRef},
			{MentionID: "m4", SourceRef: duplicateRef},
			{MentionID: "m5", SourceRef: assetResource},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET name=$2 WHERE id=$1`, activeID, "Active after "+fmt.Sprint(stamp)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM findings WHERE id=$1`, deletedID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE resource_ref_state SET lifecycle='redacted', redacted_at=now() WHERE resource_ref_id=$1`, redactedRef.ResourceRefID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET duplicate_of=$2 WHERE id=$1`, duplicateID, canonicalID); err != nil {
		t.Fatal(err)
	}

	statuses, err := d.CurrentMentionStatuses(ctx, []string{message.MessageUID}, 123)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || len(statuses[0].Mentions) != 5 {
		t.Fatalf("current statuses = %+v", statuses)
	}
	items := statuses[0].Mentions
	wantStatuses := []string{MentionLifecycleActive, MentionLifecycleDeleted, MentionLifecycleRedacted, MentionLifecycleMerged, MentionLifecycleActive}
	for i, want := range wantStatuses {
		if items[i].Status != want {
			t.Fatalf("status[%d]=%s want %s (%+v)", i, items[i].Status, want, items[i])
		}
	}
	if !items[0].Updated || items[0].Current == nil || !strings.Contains(items[0].Current.Display.Label, "Active after") {
		t.Fatalf("updated active status = %+v", items[0])
	}
	if items[1].Current != nil || items[2].Current != nil || items[2].SentDisplay.Label != "" {
		t.Fatalf("deleted/redacted leaked current or label: %+v %+v", items[1], items[2])
	}
	if items[3].Current == nil || items[3].CanonicalRef.ResourceRefID != mentionRefFor(t, d, "resource_ref_findings", "finding_id", canonicalID) {
		t.Fatalf("merged status = %+v", items[3])
	}
	if items[4].Updated || items[4].Current == nil {
		t.Fatalf("unchanged asset status = %+v", items[4])
	}
	statusJSON, _ := json.Marshal(statuses)
	if strings.Contains(string(statusJSON), "agent_payload") {
		t.Fatalf("status response exposed snapshot payload: %s", statusJSON)
	}

	// A missing resource_ref_state row returns the explicit unavailable state.
	unavailableMessage, err := submitTestMessage(d, EntryKindChat, "status", "status-unavailable", MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          []MessagePart{{Type: "mention", MentionID: "m1"}},
		Mentions:       []MentionSelection{{MentionID: "m1", SourceRef: activeRef}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
UPDATE message_bindings
SET canonical_ref=jsonb_build_object('entity_kind','finding','resource_ref_id',9000000000000000)
WHERE message_uid=$1 AND mention_id='m1'`, unavailableMessage.MessageUID); err != nil {
		t.Fatal(err)
	}
	unavailable, err := d.CurrentMentionStatuses(ctx, []string{unavailableMessage.MessageUID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(unavailable) != 1 || len(unavailable[0].Mentions) != 1 || unavailable[0].Mentions[0].Status != "unavailable" {
		t.Fatalf("unavailable status = %+v", unavailable)
	}

	// Exact IDs still obey the requested kinds filter.
	exact, err := d.SearchMentions(ctx, MentionSearchParams{
		Query: fmt.Sprint(assetResource.ResourceRefID), Kinds: []string{EntityKindFinding},
	})
	if err != nil || len(exact.Items) != 0 {
		t.Fatalf("exact asset leaked through finding filter: %+v %v", exact, err)
	}
	exact, err = d.SearchMentions(ctx, MentionSearchParams{
		Query: fmt.Sprint(assetResource.ResourceRefID), Kinds: []string{EntityKindAsset},
	})
	if err != nil || len(exact.Items) != 1 || exact.Items[0].SourceRef.ResourceRefID != assetResource.ResourceRefID {
		t.Fatalf("exact asset search = %+v %v", exact, err)
	}

	literal, err := d.SearchMentions(ctx, MentionSearchParams{
		Query: "%", Kinds: []string{EntityKindFinding}, Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	foundPercent := false
	for _, item := range literal.Items {
		if item.SourceRef.ResourceRefID == mentionRefFor(t, d, "resource_ref_findings", "finding_id", percentID) {
			foundPercent = true
		}
		if !strings.Contains(strings.ToLower(item.Display.Label), "%") {
			t.Fatalf("literal %% search returned non-matching row: %+v", item)
		}
	}
	if !foundPercent {
		t.Fatalf("literal %% did not find intended row: %+v", literal.Items)
	}

	scopedID := int64FromQuery(t, d, `INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		"ZZZ Scoped", fmt.Sprintf("zzz-scoped-%d", stamp))
	_ = int64FromQuery(t, d, `INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		"AAA Unscoped", fmt.Sprintf("aaa-unscoped-%d", stamp))
	scopedRef := mentionRefFor(t, d, "resource_ref_companies", "company_id", scopedID)
	limited, err := d.SearchMentions(ctx, MentionSearchParams{
		Kinds: []string{EntityKindCompany}, Limit: 1, ContextScopes: []string{fmt.Sprintf("company:%d", scopedID)},
	})
	if err != nil || len(limited.Items) != 1 || !limited.HasMore || limited.Items[0].SourceRef.ResourceRefID != scopedRef {
		t.Fatalf("context-scoped limited search = %+v %v", limited, err)
	}
	if _, err := d.SearchMentions(ctx, MentionSearchParams{Query: strings.Repeat("x", MaxMentionQueryRunes+1)}); err == nil {
		t.Fatal("overlong search query was accepted")
	}
	if _, err := d.SearchMentions(ctx, MentionSearchParams{Kinds: []string{"unsupported"}}); err == nil {
		t.Fatal("unsupported search kind was accepted")
	}
}

func TestChatMentionWorkerClaimRecoveryAndOutbox(t *testing.T) {
	d, err := Open(scratchDSN(t, "mentions_worker_outbox"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	ctx := context.Background()
	expID := int64FromQuery(t, d, `INSERT INTO explorations(description,goal) VALUES('worker claim','recover') RETURNING id`)
	taskID := int64FromQuery(t, d, `INSERT INTO tasks(description,goal,exploration_id) VALUES('worker claim','recover',$1) RETURNING id`, expID)
	store := d.Exploration(expID)
	intentID, err := store.AddNode(KindIntent, map[string]any{"summary": "durable worker"}, 1, "paused", "human", nil)
	if err != nil {
		t.Fatal(err)
	}

	state, err := store.EnsureMentionWorkerClaim(ctx, intentID, "token-1")
	if err != nil || state != MentionWorkerClaimBusy {
		t.Fatalf("paused claim = %q, %v", state, err)
	}
	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.ClaimPausedIntentTx(ctx, tx, intentID)
	if err != nil {
		t.Fatal(err)
	}
	if token == "" {
		t.Fatal("paused intent was not claimed")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	state, err = store.EnsureMentionWorkerClaim(ctx, intentID, token)
	if err != nil || state != MentionWorkerClaimActive {
		t.Fatalf("active claim = %q, %v", state, err)
	}
	state, err = store.EnsureMentionWorkerClaim(ctx, intentID, "wrong-token")
	if err != nil || state != MentionWorkerClaimLost {
		t.Fatalf("wrong running claim = %q, %v", state, err)
	}

	// A legacy/earlier restart may have moved the row to open and cleared the
	// token. The durable outbox token must restore the same execution.
	if _, err := d.Exec(`UPDATE exploration_nodes SET state='open', unclaim_token=NULL, last_heartbeat_at=NULL WHERE id=$1`, intentID); err != nil {
		t.Fatal(err)
	}
	state, err = store.EnsureMentionWorkerClaim(ctx, intentID, token)
	if err != nil || state != MentionWorkerClaimRecovered {
		t.Fatalf("recovered claim = %q, %v", state, err)
	}
	var restoredState, restoredToken string
	var heartbeatFresh bool
	if err := d.QueryRow(`SELECT state, COALESCE(unclaim_token,''), last_heartbeat_at > now() - INTERVAL '30 seconds'
FROM exploration_nodes WHERE id=$1`, intentID).Scan(&restoredState, &restoredToken, &heartbeatFresh); err != nil {
		t.Fatal(err)
	}
	if restoredState != "running" || restoredToken != token || !heartbeatFresh {
		t.Fatalf("restored claim state=%s token=%q fresh=%v", restoredState, restoredToken, heartbeatFresh)
	}
	if _, err := d.Exec(`UPDATE exploration_nodes SET state='open', unclaim_token='other' WHERE id=$1`, intentID); err != nil {
		t.Fatal(err)
	}
	state, err = store.EnsureMentionWorkerClaim(ctx, intentID, token)
	if err != nil || state != MentionWorkerClaimLost {
		t.Fatalf("open replacement claim = %q, %v", state, err)
	}
	for _, terminal := range []string{"done", "blocked", "exhausted", "stopped", "deleted"} {
		if _, err := d.Exec(`UPDATE exploration_nodes SET state=$2 WHERE id=$1`, intentID, terminal); err != nil {
			t.Fatal(err)
		}
		state, err = store.EnsureMentionWorkerClaim(ctx, intentID, token)
		if err != nil || state != MentionWorkerClaimSettled {
			t.Fatalf("terminal %s claim = %q, %v", terminal, state, err)
		}
	}
	state, err = store.EnsureMentionWorkerClaim(ctx, 9_000_000_000_000_000, token)
	if err != nil || state != MentionWorkerClaimMissing {
		t.Fatalf("missing intent claim = %q, %v", state, err)
	}

	// ResetRunningIntents must not clear a claim that still has a pending or
	// claimed Worker outbox row; failed/completed rows no longer protect it.
	if _, err := d.Exec(`UPDATE exploration_nodes
SET state='running', unclaim_token=$2, last_heartbeat_at=now() - $3 * INTERVAL '1 second'
WHERE id=$1`, intentID, token, (IntentClaimTTL + time.Second).Seconds()); err != nil {
		t.Fatal(err)
	}
	messageUID := uuid.NewString()
	entryData, _ := json.Marshal(map[string]any{"task_id": fmt.Sprint(taskID), "intent_id": intentID, "claim_token": token})
	if _, err := d.Exec(`
INSERT INTO message_envelopes(message_uid,entry_kind,scope_id,content_version,parts)
VALUES($1,'worker',$2,2,'[]'::jsonb)`, messageUID, fmt.Sprintf("task:%d:intent:%d", taskID, intentID)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO message_dispatch_outbox(message_uid,pipeline,state,entry_data)
VALUES($1,'worker','pending',$2::jsonb)`, messageUID, string(entryData)); err != nil {
		t.Fatal(err)
	}
	if n, err := store.ResetRunningIntents(); err != nil || n != 0 {
		t.Fatalf("pending worker outbox protected reset = %d, %v", n, err)
	}
	if _, err := d.Exec(`UPDATE message_dispatch_outbox SET state='claimed' WHERE message_uid=$1 AND pipeline='worker'`, messageUID); err != nil {
		t.Fatal(err)
	}
	if n, err := store.ResetRunningIntents(); err != nil || n != 0 {
		t.Fatalf("claimed worker outbox protected reset = %d, %v", n, err)
	}
	if _, err := d.Exec(`UPDATE message_dispatch_outbox SET state='failed' WHERE message_uid=$1 AND pipeline='worker'`, messageUID); err != nil {
		t.Fatal(err)
	}
	if n, err := store.ResetRunningIntents(); err != nil || n != 1 {
		t.Fatalf("failed worker outbox reset = %d, %v", n, err)
	}

	// Durable outbox claim, crash recovery, and retry state transitions.
	if _, err := d.Exec(`
INSERT INTO message_dispatch_outbox(message_uid,pipeline,state,entry_data)
VALUES($1,'agent','pending',$2::jsonb)`, messageUID, string(entryData)); err != nil {
		t.Fatal(err)
	}
	job, err := d.ClaimMentionOutbox(ctx, []string{PipelineAgent})
	if err != nil || job == nil || job.Attempts != 1 || job.MessageUID != messageUID {
		t.Fatalf("claim outbox = %+v, %v", job, err)
	}
	if again, err := d.ClaimMentionOutbox(ctx, []string{PipelineAgent}); err != nil || again != nil {
		t.Fatalf("double claim = %+v, %v", again, err)
	}
	recovered, err := d.RecoverMentionOutbox(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("recover outbox = %d, %v", recovered, err)
	}
	job, err = d.ClaimMentionOutbox(ctx, []string{PipelineAgent})
	if err != nil || job == nil || job.Attempts != 2 {
		t.Fatalf("reclaimed outbox = %+v, %v", job, err)
	}
	if err := d.RetryMentionOutbox(ctx, messageUID, PipelineAgent, "busy", time.Second, false); err != nil {
		t.Fatal(err)
	}
	var outboxState string
	if err := d.QueryRow(`SELECT state FROM message_dispatch_outbox WHERE message_uid=$1 AND pipeline='agent'`, messageUID).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if outboxState != "pending" {
		t.Fatalf("retry state = %q", outboxState)
	}
	if err := d.MarkMentionOutboxDispatched(ctx, messageUID, PipelineAgent); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT state FROM message_dispatch_outbox WHERE message_uid=$1 AND pipeline='agent'`, messageUID).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if outboxState != "dispatched" {
		t.Fatalf("mark dispatched state = %q", outboxState)
	}
}
