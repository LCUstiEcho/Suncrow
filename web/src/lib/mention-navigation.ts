import type { MentionPreview } from "@/lib/types";

function positiveInteger(value: unknown): number | null {
  const number = typeof value === "number" ? value : Number(value);
  return Number.isSafeInteger(number) && number > 0 ? number : null;
}

const EXTERNAL_ASSET_TABS = new Set(["root_domain", "ip", "subdomain", "app", "service", "endpoint"]);

/**
 * Translate a preview's safe routing fields into an in-app details/list URL.
 * It intentionally returns null when the projection does not include enough
 * identity information, rather than fabricating a route that opens nothing.
 */
export function mentionTargetHref(preview?: MentionPreview | null): string | null {
  if (!preview) return null;
  const kind = preview.source_ref.entity_kind;
  const facets = preview.facets ?? {};
  if (kind === "finding") {
    const id = positiveInteger(facets.finding_id);
    return id ? `/function/findings/detail?id=${id}` : null;
  }
  if (kind === "company") {
    const id = positiveInteger(facets.company_id);
    return id ? `/function/companies/detail?id=${id}` : null;
  }
  if (kind === "asset") {
    const plane = typeof facets.plane === "string" ? facets.plane : "";
    const assetKind = typeof facets.asset_kind === "string" ? facets.asset_kind : "";
    if (plane !== "external" && plane !== "intranet" && plane !== "cloud") return null;
    const params = new URLSearchParams();
    params.set("plane", plane);
    const companyID = positiveInteger(preview.owner_scope?.company_id);
    if (companyID) {
      params.set("owner_scope", `company:${companyID}`);
      params.set("company_id", String(companyID));
    } else if (preview.owner_scope?.kind === "unassigned") {
      params.set("owner_scope", "unassigned");
    } else {
      return null;
    }
    if (plane === "external") {
      if (EXTERNAL_ASSET_TABS.has(assetKind)) params.set("tab", assetKind);
      else params.set("tab", "overview");
    } else if (assetKind) {
      params.set("type", assetKind);
    }
    return `/function/assets?${params.toString()}`;
  }
  return null;
}
