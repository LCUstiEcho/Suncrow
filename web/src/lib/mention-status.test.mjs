import { MENTION_STATUS_BATCH_SIZE, MentionStatusBatcher } from "./mention-status.ts";
import assert from "node:assert/strict";
import test from "node:test";

const status = (messageUid) => ({ message_uid: messageUid, mentions: [] });

test("concurrent lookups for the same UUID share one promise and one network batch", async () => {
  const calls = [];
  const batcher = new MentionStatusBatcher(async (uids) => {
    calls.push(uids);
    return uids.map(status);
  }, 10);
  const first = batcher.request("m1");
  const second = batcher.request(" m1 ");
  assert.equal(first, second);
  await batcher.flush();
  assert.deepEqual(calls, [["m1"]]);
  assert.equal(await first, await second);
  assert.deepEqual(await first, status("m1"));
});

test("the batcher waits for the debounce window before calling the fetcher", async () => {
  const calls = [];
  const batcher = new MentionStatusBatcher(async (uids) => {
    calls.push(uids);
    return uids.map(status);
  }, 20);
  const promise = batcher.request("m1");
  assert.equal(calls.length, 0);
  await new Promise((resolve) => setTimeout(resolve, 5));
  assert.equal(calls.length, 0);
  await new Promise((resolve) => setTimeout(resolve, 30));
  assert.deepEqual(await promise, status("m1"));
  assert.equal(calls.length, 1);
});

test("batches are capped at 200 UUIDs and 250 lookups split into 200 + 50", async () => {
  assert.equal(MENTION_STATUS_BATCH_SIZE, 200);
  const calls = [];
  const batcher = new MentionStatusBatcher(async (uids) => {
    calls.push(uids);
    return uids.map(status);
  }, 5);
  const promises = Array.from({ length: 250 }, (_, index) => batcher.request(`m${index}`));
  await batcher.flush();
  assert.deepEqual(
    calls.map((batch) => batch.length),
    [200, 50],
  );
  assert.equal(calls[0][0], "m0");
  assert.equal(calls[1][49], "m249");
  const results = await Promise.all(promises);
  assert.equal(results.length, 250);
  assert.equal(results[249].message_uid, "m249");
});

test("missing rows resolve to null and a failed batch rejects only its own waiters", async () => {
  const missing = new MentionStatusBatcher(async () => [], 5);
  const missingPromise = missing.request("unknown");
  await missing.flush();
  assert.equal(await missingPromise, null);
  assert.equal(await missing.request("   "), null);

  let call = 0;
  const batcher = new MentionStatusBatcher(async (uids) => {
    call++;
    if (call === 1) throw new Error("first batch failed");
    return uids.map(status);
  }, 5);
  const promises = Array.from({ length: 250 }, (_, index) => batcher.request(`m${index}`));
  await batcher.flush();
  const results = await Promise.allSettled(promises);
  assert.ok(results.slice(0, 200).every((result) => result.status === "rejected"));
  assert.ok(results.slice(200).every((result) => result.status === "fulfilled"));
  assert.equal(results[249].value.message_uid, "m249");
});

test("dispose settles pending lookups to null and ignores later requests", async () => {
  const calls = [];
  const batcher = new MentionStatusBatcher(async (uids) => {
    calls.push(uids);
    return uids.map(status);
  }, 50);
  const pending = batcher.request("m1");
  batcher.dispose();
  assert.equal(await pending, null);
  assert.equal(await batcher.request("m2"), null);
  assert.equal(calls.length, 0);
});
