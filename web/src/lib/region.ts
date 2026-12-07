import { intlLocale } from "@/i18n";

const cache = new Map<string, string>();

// regionLabel returns the localized display name for an ISO 3166-1 alpha-2
// code. It falls back to the code when the runtime has no Intl.DisplayNames.
export function regionLabel(code?: string): string | undefined {
  const normalized = (code ?? "").trim().toUpperCase();
  if (!normalized) return undefined;
  const cached = cache.get(normalized);
  if (cached) return cached;
  let label = normalized;
  try {
    if (typeof Intl.DisplayNames === "function") {
      label = new Intl.DisplayNames([intlLocale], { type: "region" }).of(normalized) ?? normalized;
    }
  } catch {
    /* older runtime: keep the code */
  }
  cache.set(normalized, label);
  return label;
}

export function countryLabel(code?: string): string | undefined {
  const normalized = (code ?? "").trim().toUpperCase();
  if (!normalized) return undefined;
  const name = regionLabel(normalized);
  return name && name !== normalized ? `${normalized} · ${name}` : normalized;
}
