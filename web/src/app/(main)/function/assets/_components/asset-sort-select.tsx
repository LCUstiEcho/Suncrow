"use client";

import { ArrowDownIcon, ArrowUpDownIcon, ArrowUpIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { t } from "@/i18n";

export type AssetSortKey = "priority" | "last_seen" | "created_at" | "updated_at" | "name" | "missing";

/** External asset list whitelist (`GET /api/assets`). */
export const ASSET_SORT_KEYS: AssetSortKey[] = ["priority", "last_seen", "created_at", "updated_at"];
/** Intranet / cloud plane list whitelist (`GET /api/asset-planes/{plane}/items`). */
export const PLANE_SORT_KEYS: AssetSortKey[] = ["last_seen", "name", "missing"];
/** Union used for URL persistence so switching between planes keeps a valid key. */
export const ALL_ASSET_SORT_KEYS: AssetSortKey[] = [
  "priority",
  "last_seen",
  "created_at",
  "updated_at",
  "name",
  "missing",
];

const SORT_LABELS: Record<AssetSortKey, string> = {
  priority: "Risk priority",
  last_seen: "Recently seen",
  created_at: "Newest added",
  updated_at: "Recently updated",
  name: "Name",
  missing: "Missing fields first",
};

const SORT_OPTIONS: { value: AssetSortKey; label: string }[] = [
  { value: "priority", label: "Risk priority" },
  { value: "last_seen", label: "Recently seen" },
  { value: "created_at", label: "Newest added" },
  { value: "updated_at", label: "Recently updated" },
  { value: "name", label: "Name" },
  { value: "missing", label: "Missing fields first" },
];

export function defaultSortOrder(value: AssetSortKey): "asc" | "desc" {
  return value === "name" ? "asc" : "desc";
}

/**
 * Shared sort control for the external list and the intranet/cloud plane
 * tables. Values map 1:1 to the server-side whitelist (`sort` query param).
 */
export function AssetSortSelect({
  value,
  onChange,
  keys = ASSET_SORT_KEYS,
  order,
  onOrderChange,
}: {
  value: AssetSortKey;
  onChange: (value: AssetSortKey) => void;
  /** Restrict the selectable keys to the whitelist of the active endpoint. */
  keys?: AssetSortKey[];
  order?: "asc" | "desc";
  onOrderChange?: (order: "asc" | "desc") => void;
}) {
  return (
    <>
      <Select value={value} onValueChange={(next) => onChange(next as AssetSortKey)}>
        <SelectTrigger size="sm" className="h-8 gap-1.5 rounded-lg" aria-label={t("Sort assets")}>
          <ArrowUpDownIcon className="size-3.5 text-muted-foreground" />
          <SelectValue />
        </SelectTrigger>
        <SelectContent align="end">
          {SORT_OPTIONS.filter((option) => keys.includes(option.value)).map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {t(SORT_LABELS[option.value])}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {/* Priority is only defined high-to-low; the API rejects `order=asc`. */}
      {onOrderChange && order && value !== "priority" && (
        <Button
          type="button"
          variant="outline"
          size="icon"
          className="size-8 shrink-0"
          onClick={() => onOrderChange(order === "asc" ? "desc" : "asc")}
          aria-label={order === "asc" ? t("Ascending order") : t("Descending order")}
          title={order === "asc" ? t("Ascending order") : t("Descending order")}
        >
          {order === "asc" ? <ArrowUpIcon className="size-3.5" /> : <ArrowDownIcon className="size-3.5" />}
        </Button>
      )}
    </>
  );
}
