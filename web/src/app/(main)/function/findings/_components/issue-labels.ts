import { t } from "@/i18n";
import type { FindingCaseRelationKind } from "@/lib/types";

export function relationKindLabel(kind: FindingCaseRelationKind | string): string {
  switch (kind) {
    case "fingerprint_duplicate":
      return t("Fingerprint duplicate");
    case "same_root_cause":
      return t("Same root cause");
    case "composite_escalation":
      return t("Composite escalation");
    case "related_manual":
      return t("Manual relation");
    case "legacy_manual":
      return t("Legacy relation");
    default:
      return kind;
  }
}

export function groupKindLabel(kind: string | undefined): string {
  switch (kind) {
    case "dedup":
      return t("Fingerprint duplicate");
    case "same_root_cause":
      return t("Same root cause");
    case "composite":
      return t("Composite escalation");
    case "mixed":
      return t("Mixed relations");
    case "legacy":
      return t("Legacy merge");
    default:
      return kind?.trim() ? kind : t("Unclassified");
  }
}

export function reportStatusLabel(status: string | undefined): string {
  switch (status) {
    case "queued":
      return t("Queued");
    case "generating":
      return t("Generating");
    case "ready":
      return t("Ready");
    case "failed":
      return t("Failed");
    default:
      return t("Not generated");
  }
}
