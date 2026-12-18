import {
  activeMention,
  addMentionToParts,
  buildMentionPayload,
  canAddMention,
  draftDisplayFromPreview,
  draftFromParts,
  draftFromPlainText,
  emptyMentionDraft,
  findMentionTrigger,
  invalidMentionIdsFromError,
  MAX_MENTION_QUERY_CODE_POINTS,
  MAX_UNIQUE_MENTIONS,
  mentionDraftBtwCommand,
  mentionDraftHasContent,
  mentionDraftHasMentions,
  mentionDraftPlainText,
  mentionDraftVisibleLength,
  mentionEntryForSource,
  mentionQueryTooLong,
  normalizeMentionDraft,
  parseMentionDraft,
  serializeMentionDraft,
  sourceRefKey,
} from "./chat-mentions.ts";
import assert from "node:assert/strict";
import test from "node:test";

const assetRef = (id) => ({ entity_kind: "asset", resource_ref_id: id });

test("mention trigger starts at line starts, whitespace and punctuation", () => {
  assert.deepEqual(findMentionTrigger("@asset", 6), { start: 0, end: 6, query: "asset" });
  assert.deepEqual(findMentionTrigger("find @company", 13), { start: 5, end: 13, query: "company" });
  assert.deepEqual(findMentionTrigger("hi, @asset", 10), { start: 4, end: 10, query: "asset" });
  assert.deepEqual(findMentionTrigger("use (@asset", 11), { start: 5, end: 11, query: "asset" });
  assert.equal(activeMention, findMentionTrigger);
});

test("mention trigger ignores E-mail, URLs, code, previous lines and legacy tokens", () => {
  assert.equal(findMentionTrigger("user@example.com", 16), null);
  assert.equal(findMentionTrigger("user@ex", 7), null);
  assert.equal(findMentionTrigger("https://example.com/@asset", 26), null);
  assert.equal(findMentionTrigger("www.@asset", 10), null);
  assert.equal(findMentionTrigger("`@asset`", 7), null);
  assert.equal(findMentionTrigger("```\n@asset\n```", 10), null);
  assert.equal(findMentionTrigger("@ip\nnext line", 14), null);
  assert.equal(findMentionTrigger("done @[finding#1 X]", 19), null);
  assert.equal(findMentionTrigger("text @", 6)?.query, "");
});

test("mention query limit counts Unicode code points rather than UTF-16 units", () => {
  assert.equal(MAX_MENTION_QUERY_CODE_POINTS, 200);
  assert.equal(mentionQueryTooLong("😀".repeat(200)), false);
  assert.equal(mentionQueryTooLong("😀".repeat(201)), true);
  assert.equal(mentionQueryTooLong("a".repeat(200)), false);
  assert.equal(mentionQueryTooLong("a".repeat(201)), true);
});

test("at most ten unique references are allowed while duplicate references reuse their mention id", () => {
  let draft = emptyMentionDraft();
  let parts = [];
  const ids = [];
  for (let id = 1; id <= MAX_UNIQUE_MENTIONS; id++) {
    const added = addMentionToParts(parts, draft, assetRef(id));
    assert.ok(added);
    ids.push(added.mentionId);
    parts = added.parts;
    draft = normalizeMentionDraft({ parts, mentions: added.mentions });
  }
  assert.equal(draft.mentions.length, 10);
  assert.equal(canAddMention(draft, assetRef(11)), false);
  assert.equal(addMentionToParts(parts, draft, assetRef(11)), null);

  assert.equal(canAddMention(draft, assetRef(1)), true);
  const duplicate = addMentionToParts(parts, draft, assetRef(1));
  assert.ok(duplicate);
  assert.equal(duplicate.mentionId, ids[0]);
  assert.equal(duplicate.mentions.length, 10);
  assert.equal(duplicate.parts.filter((part) => part.type === "mention").length, 11);
});

test("normalizeMentionDraft merges text, drops orphans and keeps one id per source", () => {
  const normalized = normalizeMentionDraft({
    parts: [
      { type: "text", text: "Find " },
      { type: "text", text: "" },
      { type: "mention", mention_id: "m1" },
      { type: "text", text: " then " },
      { type: "mention", mention_id: "orphan" },
      { type: "text", text: "check this" },
    ],
    mentions: [
      {
        mention_id: "m1",
        source_ref: assetRef(7),
        display: { kind_label_key: "mention.kind.asset", label: "App" },
      },
      { mention_id: "m2", source_ref: assetRef(7) },
      { mention_id: "m3", source_ref: { entity_kind: "company", resource_ref_id: 4 } },
      { mention_id: "m1", source_ref: { entity_kind: "company", resource_ref_id: 9 } },
    ],
  });
  assert.deepEqual(normalized.parts, [
    { type: "text", text: "Find " },
    { type: "mention", mention_id: "m1" },
    { type: "text", text: " then check this" },
  ]);
  assert.deepEqual(normalized.mentions, [
    {
      mention_id: "m1",
      source_ref: assetRef(7),
      display: { kind_label_key: "mention.kind.asset", label: "App" },
    },
  ]);
});

test("serialize and parse round-trip structured drafts and reject invalid JSON", () => {
  const draft = normalizeMentionDraft({
    parts: [
      { type: "text", text: "Check " },
      { type: "mention", mention_id: "m1" },
      { type: "text", text: " please" },
    ],
    mentions: [
      {
        mention_id: "m1",
        source_ref: assetRef(12),
        selected_hash: "sha256:abc",
        display: {
          kind_label_key: "mention.kind.asset",
          type_label_key: "mention.asset.kind.app",
          label: "Admin",
          description: "Application",
          facets: { asset_id: 12, asset_kind: "app", plane: "external" },
          owner_scope: { kind: "company", company_id: 3, label: "Acme" },
        },
      },
    ],
  });
  const roundTrip = parseMentionDraft(serializeMentionDraft(draft));
  assert.deepEqual(roundTrip, draft);
  assert.deepEqual(parseMentionDraft("{bad json"), emptyMentionDraft());
  assert.deepEqual(parseMentionDraft(null), emptyMentionDraft());
});

test("buildMentionPayload strips display data, drops orphans and sorts mentions by id", () => {
  const draft = {
    schema_version: 1,
    parts: [
      { type: "text", text: "Compare " },
      { type: "mention", mention_id: "m-b", label: "ignored" },
      { type: "text", text: " with " },
      { type: "mention", mention_id: "m-a" },
      { type: "mention", mention_id: "missing" },
    ],
    mentions: [
      {
        mention_id: "m-b",
        source_ref: { entity_kind: "company", resource_ref_id: 2 },
        display: { kind_label_key: "mention.kind.company", label: "Beta" },
      },
      {
        mention_id: "m-a",
        source_ref: assetRef(5),
        selected_hash: "sha256:five",
        display: { kind_label_key: "mention.kind.asset", label: "App Five" },
      },
      { mention_id: "m-unused", source_ref: assetRef(6) },
    ],
  };
  const payload = buildMentionPayload(draft, "msg-1");
  assert.deepEqual(payload, {
    content_version: 2,
    client_message_id: "msg-1",
    parts: [
      { type: "text", text: "Compare " },
      { type: "mention", mention_id: "m-b" },
      { type: "text", text: " with " },
      { type: "mention", mention_id: "m-a" },
    ],
    mentions: [
      { mention_id: "m-a", source_ref: assetRef(5), selected_hash: "sha256:five" },
      { mention_id: "m-b", source_ref: { entity_kind: "company", resource_ref_id: 2 } },
    ],
  });
  for (const mention of payload.mentions) assert.equal("display" in mention, false);
});

test("visible length counts text and rendered mention labels in code points", () => {
  const draft = normalizeMentionDraft({
    parts: [
      { type: "text", text: "hi 😀 " },
      { type: "mention", mention_id: "m1" },
      { type: "mention", mention_id: "m2" },
    ],
    mentions: [
      {
        mention_id: "m1",
        source_ref: assetRef(1),
        display: { kind_label_key: "mention.kind.asset", label: "Acme" },
      },
      { mention_id: "m2", source_ref: assetRef(2) },
    ],
  });
  assert.equal(mentionDraftVisibleLength(draft), 5 + 5 + 3);
  assert.equal(mentionDraftPlainText(draft), "hi 😀 Acme@m2");
});

test("draft helpers detect content and only treat pure-text /btw as a command", () => {
  assert.equal(mentionDraftHasContent(draftFromPlainText("   \n")), false);
  assert.equal(mentionDraftHasContent(draftFromPlainText("hello")), true);
  assert.equal(mentionDraftHasMentions(draftFromPlainText("hello")), false);
  assert.equal(mentionDraftBtwCommand(draftFromPlainText("/btw why?")), "/btw why?");
  assert.equal(mentionDraftBtwCommand(draftFromPlainText("hello /btw")), null);

  const withMention = normalizeMentionDraft({
    parts: [
      { type: "text", text: "/btw " },
      { type: "mention", mention_id: "m1" },
    ],
    mentions: [{ mention_id: "m1", source_ref: assetRef(1) }],
  });
  assert.equal(mentionDraftHasMentions(withMention), true);
  assert.equal(mentionDraftHasContent(withMention), true);
  assert.equal(mentionDraftBtwCommand(withMention), null);
});

test("source lookup, compatibility refs and preview display conversion", () => {
  assert.equal(sourceRefKey(assetRef(3)), "asset:r:3");
  assert.equal(sourceRefKey({ entity_kind: "asset", legacy_kind: "ip", legacy_id: 9 }), "asset:l:ip:9");
  const draft = draftFromParts(
    [
      { type: "text", text: "legacy " },
      { type: "mention", mention_id: "old" },
    ],
    [
      {
        mention_id: "old",
        source_ref: { entity_kind: "asset", legacy_kind: "ip", legacy_id: 9 },
      },
    ],
  );
  assert.equal(mentionEntryForSource(draft, assetRef(99)), undefined);
  assert.deepEqual(
    mentionEntryForSource(draft, {
      entity_kind: "asset",
      legacy_kind: "ip",
      legacy_id: 9,
    })?.source_ref,
    { entity_kind: "asset", legacy_kind: "ip", legacy_id: 9 },
  );

  const display = draftDisplayFromPreview({
    source_ref: assetRef(12),
    display: { kind_label_key: "mention.kind.asset", label: "Admin" },
    facets: { asset_id: 12, plane: "external", asset_kind: "app" },
    owner_scope: { kind: "company", company_id: 3, label: "Acme" },
    lifecycle: "active",
    freshness: "fresh",
    badges: [],
    preview_hash: "sha256:x",
  });
  assert.deepEqual(display.facets, { asset_id: 12, plane: "external", asset_kind: "app" });
  assert.deepEqual(display.owner_scope, { kind: "company", company_id: 3, label: "Acme" });
});

test("invalid mention ids are extracted from structured error details", () => {
  assert.deepEqual(
    invalidMentionIdsFromError({
      details: [
        { mention_id: "m1", reason: "unavailable" },
        { mention_id: "m1", reason: "duplicate" },
        { mention_id: "m2" },
        { reason: "missing" },
      ],
    }),
    ["m1", "m2"],
  );
  assert.deepEqual(invalidMentionIdsFromError(new Error("plain")), []);
  assert.deepEqual(invalidMentionIdsFromError({ details: "m1" }), []);
  assert.deepEqual(invalidMentionIdsFromError(null), []);
});
