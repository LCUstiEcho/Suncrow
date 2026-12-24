import { withDeadline } from "./request-deadline.ts";
import assert from "node:assert/strict";
import test from "node:test";

const neverSettles = () => new Promise(() => undefined);

test("a hung request is rejected and aborted at the deadline", async () => {
  let signal;
  await assert.rejects(
    withDeadline(
      (receivedSignal) => {
        signal = receivedSignal;
        return neverSettles();
      },
      10,
      "Request timed out",
    ),
    /Request timed out/,
  );
  assert.equal(signal.aborted, true);
});

test("a request that settles before the deadline is not aborted", async () => {
  let signal;
  const value = await withDeadline(
    (receivedSignal) => {
      signal = receivedSignal;
      return Promise.resolve(42);
    },
    20,
    "Request timed out",
  );
  assert.equal(value, 42);
  await new Promise((resolve) => setTimeout(resolve, 40));
  assert.equal(signal.aborted, false);
});

test("the request's own failure is kept", async () => {
  await assert.rejects(
    withDeadline(() => Promise.reject(new Error("boom")), 20, "Request timed out"),
    /boom/,
  );
});
