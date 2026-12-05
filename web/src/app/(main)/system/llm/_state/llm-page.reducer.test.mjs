import { initialLLMPageState, llmPageReducer } from "./llm-page.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const unchecked = (profileId) => ({
  profile_id: profileId,
  connection: { status: "unchecked" },
  quota: { status: "unchecked" },
});

test("checks load and merge by profile id without dropping unrelated observations", () => {
  const loaded = llmPageReducer(
    {
      ...initialLLMPageState,
      data: { ...initialLLMPageState.data, checks: [unchecked("1"), unchecked("2")] },
    },
    { type: "checksLoaded", checks: [unchecked("1")] },
  );
  assert.deepEqual(
    loaded.data.checks.map((check) => check.profile_id),
    ["1"],
  );

  const merged = llmPageReducer(loaded, {
    type: "checksMerged",
    checks: [
      {
        profile_id: "1",
        connection: { status: "ok", latency_ms: 123 },
        quota: { status: "ok", balance: { amount: 7.5, display: "$7.50" } },
      },
      unchecked("3"),
    ],
  });
  assert.deepEqual(
    merged.data.checks.map((check) => check.profile_id),
    ["1", "3"],
  );
  assert.equal(merged.data.checks[0].connection.latency_ms, 123);
  assert.equal(merged.data.checks[0].quota.balance.display, "$7.50");
});

test("profile and pool updates preserve observations", () => {
  const state = {
    ...initialLLMPageState,
    data: { ...initialLLMPageState.data, checks: [unchecked("1")] },
  };
  const next = llmPageReducer(state, {
    type: "profilesLoaded",
    profiles: [
      { id: "1", name: "One", format: "openai", model: "m", rate_per_second: 0, rate_per_minute: 0, is_default: true },
    ],
  });
  assert.equal(next.data.checks.length, 1);
});
