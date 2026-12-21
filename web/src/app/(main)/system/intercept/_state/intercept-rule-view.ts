import type { InterceptAction, InterceptRiskLevel, InterceptRule } from "@/lib/types";

export type RuleSource = "built-in" | "guardrail" | "hardening" | "custom";

export type RuleActionFilter = "all" | InterceptAction;
export type RuleStatusFilter = "all" | "enabled" | "disabled";
export type RuleRiskFilter = "all" | InterceptRiskLevel;

export const RULE_RISK_LEVELS: readonly InterceptRiskLevel[] = ["critical", "high", "medium", "low"];

export type RuleActionStats = {
  total: number;
  enabled: number;
};

export type RuleStats = {
  total: number;
  enabled: number;
  disabled: number;
  byAction: Record<InterceptAction, RuleActionStats>;
  byRisk: Record<InterceptRiskLevel, RuleActionStats>;
};

export type RuleRow = {
  rule: InterceptRule;
  /** Position in the priority-sorted API response, stable across filtering. */
  index: number;
};

export type RuleFilters = {
  query: string;
  action: RuleActionFilter;
  status: RuleStatusFilter;
  risk: RuleRiskFilter;
};

/** Missing or unknown values (older backend, fixtures) fall back to medium. */
export function ruleRiskLevel(rule: Pick<InterceptRule, "risk_level">): InterceptRiskLevel {
  return (RULE_RISK_LEVELS as readonly string[]).includes(rule.risk_level) ? rule.risk_level : "medium";
}

export function ruleStats(rules: InterceptRule[]): RuleStats {
  const byAction: Record<InterceptAction, RuleActionStats> = {
    allow: { total: 0, enabled: 0 },
    deny: { total: 0, enabled: 0 },
    ask: { total: 0, enabled: 0 },
  };
  const byRisk: Record<InterceptRiskLevel, RuleActionStats> = {
    critical: { total: 0, enabled: 0 },
    high: { total: 0, enabled: 0 },
    medium: { total: 0, enabled: 0 },
    low: { total: 0, enabled: 0 },
  };
  let enabled = 0;
  for (const rule of rules) {
    byAction[rule.action].total += 1;
    const risk = ruleRiskLevel(rule);
    byRisk[risk].total += 1;
    if (rule.enabled) {
      enabled += 1;
      byAction[rule.action].enabled += 1;
      byRisk[risk].enabled += 1;
    }
  }
  return { total: rules.length, enabled, disabled: rules.length - enabled, byAction, byRisk };
}

export function ruleSource(name: string): RuleSource {
  const normalized = name.trimStart().toLowerCase();
  if (normalized.startsWith("[hardening]")) return "hardening";
  if (normalized.startsWith("[guardrail]")) return "guardrail";
  if (normalized.startsWith("[built-in]")) return "built-in";
  return "custom";
}

export function filterRules(rules: InterceptRule[], filters: RuleFilters): RuleRow[] {
  const query = filters.query.trim().toLowerCase();
  const rows: RuleRow[] = [];
  rules.forEach((rule, index) => {
    if (filters.action !== "all" && rule.action !== filters.action) return;
    if (filters.status === "enabled" && !rule.enabled) return;
    if (filters.status === "disabled" && rule.enabled) return;
    if (filters.risk !== "all" && ruleRiskLevel(rule) !== filters.risk) return;
    if (query) {
      const haystack = `${rule.name}\n${rule.pattern}\n${rule.message}`.toLowerCase();
      if (!haystack.includes(query)) return;
    }
    rows.push({ rule, index });
  });
  return rows;
}
