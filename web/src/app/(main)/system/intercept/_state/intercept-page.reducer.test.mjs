import { initialInterceptPageState, interceptPageReducer } from "./intercept-page.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const reduce = (actions, state = initialInterceptPageState) => actions.reduce(interceptPageReducer, state);

const _rule = {
  id: 7,
  name: "no rm",
  enabled: true,
  priority: 5,
  match_target: "tool_input",
  match_type: "regex",
  pattern: "rm -rf",
  action: "ask",
  risk_level: "medium",
  message: "careful",
  timeout_enabled: false,
  timeout_seconds: 30,
  timeout_action: "allow",
  created_at: "x",
};

test("saving the scope updates the info bar and closes the dialog", () => {
  const s = reduce([
    { type: "scopeOpenChanged", open: true },
    { type: "scopeSaved", tools: ["Bash"] },
  ]);
  assert.deepEqual(s.scopeTools, ["Bash"]);
  assert.equal(s.scope.open, false);
});

test("the header scope bar knows when its read has settled", () => {
  assert.equal(initialInterceptPageState.scopeLoaded, false);
  assert.equal(initialInterceptPageState.scopeError, false);

  const loaded = reduce([{ type: "scopeToolsLoaded", tools: ["Bash"] }]);
  assert.equal(loaded.scopeLoaded, true);
  assert.equal(loaded.scopeError, false);

  const failed = reduce([{ type: "scopeToolsFailed" }]);
  assert.equal(failed.scopeLoaded, true);
  assert.equal(failed.scopeError, true);

  const recovered = reduce([{ type: "scopeSaved", tools: [] }], failed);
  assert.equal(recovered.scopeLoaded, true);
  assert.equal(recovered.scopeError, false);
});

test("editing a rule copies its risk level; new rules default to medium", () => {
  const opened = reduce([{ type: "editRuleOpened", rule: { ..._rule, risk_level: "high" } }]);
  assert.equal(opened.editor.form.risk_level, "high");
  const fresh = reduce([{ type: "newRuleOpened" }]);
  assert.equal(fresh.editor.form.risk_level, "medium");
});
