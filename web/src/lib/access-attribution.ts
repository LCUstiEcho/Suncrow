export type AccessAttributionKind = "unattributed" | "manual" | "matched";

export function accessAttributionKind(status?: string, method?: string): AccessAttributionKind {
  if (status !== "confirmed") return "unattributed";
  if (method === "operator_attested") return "manual";
  return "matched";
}

export function isAccessSessionAttributed(status?: string): boolean {
  return status === "confirmed";
}
