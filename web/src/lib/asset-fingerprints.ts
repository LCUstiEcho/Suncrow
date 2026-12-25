export type ServiceFingerprintAsset = {
  web_server?: string | null;
  technologies?: string[] | null;
  cdn_name?: string | null;
};

export function serviceFingerprintItems(asset: ServiceFingerprintAsset, cdnLabel = "CDN"): string[] {
  const seen = new Set<string>();
  const items: string[] = [];
  const add = (raw: string | null | undefined, prefix = "") => {
    const label = raw?.trim().replace(/\s+/g, " ");
    if (!label) return;
    const key = label.toLowerCase();
    if (seen.has(key)) return;
    seen.add(key);
    items.push(`${prefix}${label}`);
  };

  add(asset.cdn_name, `${cdnLabel} · `);
  add(asset.web_server);
  for (const technology of asset.technologies ?? []) add(technology);
  return items;
}
