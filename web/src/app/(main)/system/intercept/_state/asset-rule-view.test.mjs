import { assetKindGroup, assetRuleStats, filterAssetRules } from "./asset-rule-view.ts";
import assert from "node:assert/strict";
import test from "node:test";

const rule = (overrides) => ({
  id: 1,
  kind: "fuzzy_domain",
  pattern: ".gov.cn",
  note: "",
  enabled: true,
  builtin: false,
  created_at: "x",
  updated_at: "x",
  ...overrides,
});

test("assetKindGroup groups exact, fuzzy and CIDR kinds", () => {
  assert.equal(assetKindGroup("exact_domain"), "exact");
  assert.equal(assetKindGroup("exact_ip"), "exact");
  assert.equal(assetKindGroup("fuzzy_url"), "fuzzy");
  assert.equal(assetKindGroup("cidr"), "cidr");
});

test("assetRuleStats counts enabled and built-in rules", () => {
  const stats = assetRuleStats([
    rule({ id: 1, enabled: true, builtin: true }),
    rule({ id: 2, enabled: false, builtin: true }),
    rule({ id: 3, enabled: true, builtin: false }),
  ]);

  assert.deepEqual(stats, { total: 3, enabled: 2, disabled: 1, builtin: 2, custom: 1 });
});

test("filterAssetRules combines query, kind, status and source filters", () => {
  const rules = [
    rule({ id: 1, kind: "fuzzy_domain", pattern: ".gov.cn", note: "government", builtin: true }),
    rule({ id: 2, kind: "exact_ip", pattern: "203.0.113.10", note: "gateway", enabled: false }),
    rule({ id: 3, kind: "cidr", pattern: "10.0.0.0/8", note: "internal" }),
  ];

  assert.deepEqual(
    filterAssetRules(rules, { query: "GOV", kind: "all", status: "all", source: "all" }).map((r) => r.rule.id),
    [1],
  );
  assert.deepEqual(
    filterAssetRules(rules, { query: "", kind: "exact", status: "disabled", source: "custom" }).map((r) => r.rule.id),
    [2],
  );
  assert.deepEqual(
    filterAssetRules(rules, { query: "", kind: "all", status: "all", source: "builtin" }).map((r) => r.index),
    [0],
  );
});
