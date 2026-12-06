import type { AssetInterceptKind, AssetInterceptRule } from "@/lib/types";

export type AssetKindFilter = "all" | "exact" | "fuzzy" | "cidr";
export type AssetStatusFilter = "all" | "enabled" | "disabled";
export type AssetSourceFilter = "all" | "builtin" | "custom";

export type AssetRuleStats = {
  total: number;
  enabled: number;
  disabled: number;
  builtin: number;
  custom: number;
};

export type AssetRuleRow = {
  rule: AssetInterceptRule;
  /** Position in the API response, stable across filtering. */
  index: number;
};

export type AssetRuleFilters = {
  query: string;
  kind: AssetKindFilter;
  status: AssetStatusFilter;
  source: AssetSourceFilter;
};

export function assetKindGroup(kind: AssetInterceptKind): Exclude<AssetKindFilter, "all"> {
  if (kind === "cidr") return "cidr";
  if (kind.startsWith("fuzzy_")) return "fuzzy";
  return "exact";
}

export function assetRuleStats(rules: AssetInterceptRule[]): AssetRuleStats {
  let enabled = 0;
  let builtin = 0;
  for (const rule of rules) {
    if (rule.enabled) enabled += 1;
    if (rule.builtin) builtin += 1;
  }
  return {
    total: rules.length,
    enabled,
    disabled: rules.length - enabled,
    builtin,
    custom: rules.length - builtin,
  };
}

export function filterAssetRules(rules: AssetInterceptRule[], filters: AssetRuleFilters): AssetRuleRow[] {
  const query = filters.query.trim().toLowerCase();
  const rows: AssetRuleRow[] = [];
  rules.forEach((rule, index) => {
    if (filters.kind !== "all" && assetKindGroup(rule.kind) !== filters.kind) return;
    if (filters.status === "enabled" && !rule.enabled) return;
    if (filters.status === "disabled" && rule.enabled) return;
    if (filters.source === "builtin" && !rule.builtin) return;
    if (filters.source === "custom" && rule.builtin) return;
    if (query) {
      const haystack = `${rule.pattern}\n${rule.note}\n${rule.kind}`.toLowerCase();
      if (!haystack.includes(query)) return;
    }
    rows.push({ rule, index });
  });
  return rows;
}
