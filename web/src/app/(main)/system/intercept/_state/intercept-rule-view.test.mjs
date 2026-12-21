import { filterRules, ruleRiskLevel, ruleSource, ruleStats } from "./intercept-rule-view.ts";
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
  risk_level: "medium",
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
  assert.deepEqual(stats.byRisk.medium, { total: 5, enabled: 3 });
  assert.deepEqual(stats.byRisk.critical, { total: 0, enabled: 0 });
});

test("ruleStats buckets by risk level and unknown levels fall back to medium", () => {
  const stats = ruleStats([
    rule({ id: 1, risk_level: "critical", enabled: true }),
    rule({ id: 2, risk_level: "critical", enabled: false }),
    rule({ id: 3, risk_level: "high", enabled: true }),
    rule({ id: 4, risk_level: undefined, enabled: true }),
  ]);

  assert.deepEqual(stats.byRisk.critical, { total: 2, enabled: 1 });
  assert.deepEqual(stats.byRisk.high, { total: 1, enabled: 1 });
  assert.deepEqual(stats.byRisk.medium, { total: 1, enabled: 1 });
  assert.deepEqual(stats.byRisk.low, { total: 0, enabled: 0 });
  assert.equal(ruleRiskLevel({ risk_level: "bogus" }), "medium");
  assert.equal(ruleRiskLevel({ risk_level: "low" }), "low");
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

  const rows = filterRules(rules, { query: "", action: "ask", status: "all", risk: "all" });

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
    filterRules(rules, { query: "rm", action: "all", status: "all", risk: "all" }).map((row) => row.rule.id),
    [1],
  );
  assert.deepEqual(
    filterRules(rules, { query: "NMAP", action: "all", status: "all", risk: "all" }).map((row) => row.rule.id),
    [2],
  );
  assert.deepEqual(
    filterRules(rules, { query: "approval", action: "all", status: "all", risk: "all" }).map((row) => row.rule.id),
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
    filterRules(rules, { query: "", action: "deny", status: "disabled", risk: "all" }).map((row) => row.rule.id),
    [2],
  );
  assert.deepEqual(
    filterRules(rules, { query: "", action: "all", status: "enabled", risk: "all" }).map((row) => row.rule.id),
    [1],
  );
});

test("filterRules filters by risk level and combines it with action", () => {
  const rules = [
    rule({ id: 1, risk_level: "critical", action: "ask" }),
    rule({ id: 2, risk_level: "high", action: "ask" }),
    rule({ id: 3, risk_level: "critical", action: "deny" }),
  ];

  assert.deepEqual(
    filterRules(rules, { query: "", action: "all", status: "all", risk: "critical" }).map((row) => row.rule.id),
    [1, 3],
  );
  assert.deepEqual(
    filterRules(rules, { query: "", action: "ask", status: "all", risk: "critical" }).map((row) => row.rule.id),
    [1],
  );
});
