// Only explicit navigation writes history. Rendering and polling never do.
export const NAVIGATION_EVENT = "suncrow:navigation";

export function updateQuery(values: Record<string, string | null>, mode: "push" | "replace" = "push") {
  const url = new URL(window.location.href);
  for (const [key, value] of Object.entries(values)) {
    if (value === null) url.searchParams.delete(key);
    else url.searchParams.set(key, value);
  }
  if (url.href === window.location.href) return;
  // Next patches these native methods to retain its router state and update
  // useSearchParams. Do not copy private Next history flags into a new entry.
  window.history[mode === "push" ? "pushState" : "replaceState"](null, "", url);
  window.dispatchEvent(new Event(NAVIGATION_EVENT));
}

export function queryValueAccepted(value: string, fallback: string, allowed?: readonly string[]) {
  return !allowed || value === fallback || allowed.includes(value);
}

export function readQuery(search: string, key: string, fallback: string, allowed?: readonly string[]) {
  const value = new URLSearchParams(search).get(key);
  return value !== null && queryValueAccepted(value, fallback, allowed) ? value : fallback;
}

export type OwnerScopeKind = "all" | "unassigned" | "company";

export type OwnerScopeSelection = {
  kind: OwnerScopeKind;
  value: string;
  companyId: number | null;
};

export type OwnerScopeResolution = OwnerScopeSelection & {
  unassigned: boolean;
  source: "owner_scope" | "legacy" | "store" | "default";
};

function positiveCompanyId(raw: string | null | undefined): number | null {
  const value = Number(String(raw ?? "").trim());
  return Number.isInteger(value) && value > 0 ? value : null;
}

function companySelection(companyId: number, source: OwnerScopeResolution["source"]): OwnerScopeResolution {
  return {
    kind: "company",
    companyId,
    value: `company:${companyId}`,
    unassigned: false,
    source,
  };
}

export function resolveOwnerScopeQuery(input: {
  ownerScope?: string | null;
  companyId?: string | null;
  unassigned?: string | null;
  storeCompanyId?: number | null;
}): OwnerScopeResolution {
  const ownerScope = String(input.ownerScope ?? "").trim();
  if (ownerScope === "all") {
    return { kind: "all", companyId: null, value: "all", unassigned: false, source: "owner_scope" };
  }
  if (ownerScope === "unassigned") {
    return {
      kind: "unassigned",
      companyId: null,
      value: "unassigned",
      unassigned: true,
      source: "owner_scope",
    };
  }
  if (ownerScope.startsWith("company:")) {
    const companyId = positiveCompanyId(ownerScope.slice("company:".length));
    if (companyId !== null) return companySelection(companyId, "owner_scope");
  }

  if (input.unassigned === "1") {
    return {
      kind: "unassigned",
      companyId: null,
      value: "unassigned",
      unassigned: true,
      source: "legacy",
    };
  }
  const legacyCompanyId = positiveCompanyId(input.companyId);
  if (legacyCompanyId !== null) return companySelection(legacyCompanyId, "legacy");

  const storeCompanyId = positiveCompanyId(input.storeCompanyId == null ? null : String(input.storeCompanyId));
  if (storeCompanyId !== null) return companySelection(storeCompanyId, "store");

  return { kind: "all", companyId: null, value: "all", unassigned: false, source: "default" };
}

export function ownerScopeURLParams(selection: OwnerScopeSelection): Record<string, string | null> {
  if (selection.kind === "company" && selection.companyId) {
    return {
      owner_scope: `company:${selection.companyId}`,
      company_id: String(selection.companyId),
      unassigned: null,
    };
  }
  if (selection.kind === "unassigned") {
    return { owner_scope: "unassigned", company_id: null, unassigned: "1" };
  }
  return { owner_scope: "all", company_id: null, unassigned: null };
}

export function findingReturnHref(task: string | null) {
  return task ? `/function/tasks/detail?id=${encodeURIComponent(task)}&tab=findings` : "/function/findings";
}
