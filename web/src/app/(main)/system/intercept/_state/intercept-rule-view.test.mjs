import { filterRules, ruleSource, ruleStats } from "./intercept-rule-view.ts";
import assert from "node:assert/strict";
import test from "node:test";

const rule = (overrides) => ({
  id: 1,
  name: "rule",
  enabled: true,
  priority: 0,
  match_target: "tool_input",
  match_type: "string",
  pattern: "pattern",
  action: "deny",
  message: "",
  timeout_enabled: false,
  timeout_seconds: 30,
  timeout_action: "deny",
  created_at: "x",
  updated_at: "x",
  ...overrides,
});

test("ruleStats counts enabled rules per action", () => {
  const stats = ruleStats([
    rule({ id: 1, action: "deny", enabled: true }),
    rule({ id: 2, action: "deny", enabled: false }),
    rule({ id: 3, action: "ask", enabled: true }),
    rule({ id: 4, action: "ask", enabled: true }),
    rule({ id: 5, action: "allow", enabled: false }),
  ]);

  assert.equal(stats.total, 5);
  assert.equal(stats.enabled, 3);
  assert.equal(stats.disabled, 2);
  assert.deepEqual(stats.byAction.deny, { total: 2, enabled: 1 });
  assert.deepEqual(stats.byAction.ask, { total: 2, enabled: 2 });
  assert.deepEqual(stats.byAction.allow, { total: 1, enabled: 0 });
});

test("ruleSource classifies built-in, guardrail, hardening and custom names", () => {
  assert.equal(ruleSource("[built-in] Recursive force delete rm -rf"), "built-in");
  assert.equal(ruleSource("[guardrail] Container host privilege"), "guardrail");
  assert.equal(ruleSource("  [Guardrail] rm"), "guardrail");
  assert.equal(ruleSource("  [Built-In] high risk"), "built-in");
  assert.equal(ruleSource("[hardening] no egress"), "hardening");
  assert.equal(ruleSource("My custom rule"), "custom");
});

test("filterRules preserves the original priority-sorted index", () => {
  const rules = [
    rule({ id: 1, name: "first", action: "deny" }),
    rule({ id: 2, name: "second", action: "ask", enabled: false }),
    rule({ id: 3, name: "third", action: "ask" }),
  ];

  const rows = filterRules(rules, { query: "", action: "ask", status: "all" });

  assert.deepEqual(
    rows.map((row) => row.index),
    [1, 2],
  );
  assert.deepEqual(
    rows.map((row) => row.rule.id),
    [2, 3],
  );
});

test("filterRules matches query against name, pattern and message case-insensitively", () => {
  const rules = [
    rule({ id: 1, name: "Block RM", pattern: "rm -rf" }),
    rule({ id: 2, name: "nmap", pattern: "nmap *" }),
    rule({ id: 3, name: "other", pattern: "curl", message: "Needs approval" }),
  ];

  assert.deepEqual(
    filterRules(rules, { query: "rm", action: "all", status: "all" }).map((row) => row.rule.id),
    [1],
  );
  assert.deepEqual(
    filterRules(rules, { query: "NMAP", action: "all", status: "all" }).map((row) => row.rule.id),
    [2],
  );
  assert.deepEqual(
    filterRules(rules, { query: "approval", action: "all", status: "all" }).map((row) => row.rule.id),
    [3],
  );
});

test("filterRules combines action and status filters", () => {
  const rules = [
    rule({ id: 1, action: "deny", enabled: true }),
    rule({ id: 2, action: "deny", enabled: false }),
    rule({ id: 3, action: "ask", enabled: false }),
  ];

  assert.deepEqual(
    filterRules(rules, { query: "", action: "deny", status: "disabled" }).map((row) => row.rule.id),
    [2],
  );
  assert.deepEqual(
    filterRules(rules, { query: "", action: "all", status: "enabled" }).map((row) => row.rule.id),
    [1],
  );
});
