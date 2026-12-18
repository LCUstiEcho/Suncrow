import { emptyMentionDraft, normalizeMentionDraft } from "@/lib/chat-mentions";

import { chatViewReducer, initChatViewState } from "./chat-view.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const act = (seq, kind = "text") => ({ seq, kind, ts: "" });
const reduce = (actions, state = initChatViewState(undefined)) => actions.reduce(chatViewReducer, state);
const seqs = (state) => state.transcript.messages.map((a) => a.seq);

test("latest history merges with live messages that arrived first and keeps running", () => {
  const s = reduce([
    { type: "messagesPolled", items: [act(5), act(6)], running: true },
    { type: "latestHistoryLoaded", items: [act(3), act(5)], hasMore: true, running: false },
  ]);
  assert.deepEqual(seqs(s), [3, 5, 6]);
  assert.equal(s.transcript.running, true);
  assert.equal(s.transcript.hasMore, true);
  assert.equal(s.transcript.historyLoaded, true);
});

test("an idle poll returns the same state", () => {
  const s = reduce([{ type: "transcriptChanged", patch: { running: true } }]);
  assert.equal(chatViewReducer(s, { type: "messagesPolled", items: [], running: true }), s);
  assert.equal(chatViewReducer(s, { type: "messagesPolled", items: [], running: false }).transcript.running, false);
});

test("older pages prepend without duplicates", () => {
  const s = reduce([
    { type: "latestHistoryLoaded", items: [act(10), act(11)], hasMore: true, running: false },
    { type: "olderHistoryMerged", items: [act(8), act(10)], hasMore: false },
  ]);
  assert.deepEqual(seqs(s), [8, 10, 11]);
  assert.equal(s.transcript.hasMore, false);
  assert.equal(chatViewReducer(s, { type: "olderHistoryMerged", items: [], hasMore: false }), s);
});

test("structured draft handoff is normalized and edits rotate only the client message id", () => {
  const draft = {
    schema_version: 1,
    parts: [
      { type: "text", text: "Check " },
      { type: "mention", mention_id: "m1" },
    ],
    mentions: [
      {
        mention_id: "m1",
        source_ref: { entity_kind: "asset", resource_ref_id: 9 },
        display: { kind_label_key: "mention.kind.asset", label: "Admin" },
      },
    ],
  };
  const initial = initChatViewState({
    draft,
    clientMessageId: "msg-handoff",
    attachments: [{ path: "uploads/a.txt", name: "a.txt", size: 3 }],
  });
  assert.deepEqual(initial.composer.draft, normalizeMentionDraft(draft));
  assert.equal(initial.composer.clientMessageId, "msg-handoff");
  assert.equal(initial.composer.attachments.length, 1);

  const edited = chatViewReducer(initial, {
    type: "composerChanged",
    patch: { draft: { ...draft, parts: [...draft.parts, { type: "text", text: " now" }] } },
  });
  assert.notEqual(edited.composer.clientMessageId, "msg-handoff");
  assert.equal(edited.composer.draft.parts.at(-1).text, " now");
  assert.equal(edited.composer.attachments, initial.composer.attachments);

  const explicit = chatViewReducer(edited, {
    type: "composerChanged",
    patch: { draft: edited.composer.draft },
    clientMessageId: "msg-explicit",
  });
  assert.equal(explicit.composer.clientMessageId, "msg-explicit");
});

test("send clears a structured composer and failure restores draft, attachments and id", () => {
  const att = { path: "p", name: "p", size: 1 };
  const typedDraft = normalizeMentionDraft({
    parts: [
      { type: "text", text: "hello " },
      { type: "mention", mention_id: "m1" },
    ],
    mentions: [{ mention_id: "m1", source_ref: { entity_kind: "company", resource_ref_id: 2 } }],
  });
  const typed = initChatViewState({
    draft: typedDraft,
    clientMessageId: "msg-retry",
    attachments: [att],
  });
  const sending = chatViewReducer(typed, { type: "messageSendStarted" });
  assert.deepEqual(sending.composer.draft, emptyMentionDraft());
  assert.deepEqual(sending.composer.attachments, []);
  assert.notEqual(sending.composer.clientMessageId, "msg-retry");
  assert.equal(sending.requests.send.pending, true);
  const failed = reduce(
    [
      {
        type: "messageSendFailed",
        draft: typedDraft,
        clientMessageId: "msg-retry",
        attachments: [att],
      },
      { type: "request/finished", key: "send" },
    ],
    sending,
  );
  assert.deepEqual(failed.composer, {
    draft: typedDraft,
    clientMessageId: "msg-retry",
    attachments: [att],
  });
  assert.equal(failed.requests.send.pending, false);
});

test("legacy plain-text handoff and composer updates remain compatible", () => {
  const initial = initChatViewState({ input: "legacy", clientMessageId: "legacy-1" });
  assert.deepEqual(initial.composer.draft, {
    schema_version: 1,
    parts: [{ type: "text", text: "legacy" }],
    mentions: [],
  });
  assert.equal(initial.composer.clientMessageId, "legacy-1");
  const edited = chatViewReducer(initial, {
    type: "composerChanged",
    patch: { input: "legacy updated" },
  });
  assert.equal(edited.composer.draft.parts[0].text, "legacy updated");
  assert.notEqual(edited.composer.clientMessageId, "legacy-1");
  const failed = chatViewReducer(edited, {
    type: "messageSendFailed",
    input: "legacy restored",
    attachments: [],
  });
  assert.equal(failed.composer.draft.parts[0].text, "legacy restored");
});
