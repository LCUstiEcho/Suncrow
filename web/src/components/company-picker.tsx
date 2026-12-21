"use client";

import { InboxIcon, LayersIcon } from "lucide-react";

import { CompanyAvatar } from "@/components/company-avatar";
import type { Company } from "@/lib/types";
import { cn } from "@/lib/utils";

// Shared building blocks for the company pickers (the sidebar company switcher
// and the assets owner filter) so both menus keep the same row rhythm, scope
// icon tiles and count chips.

export const COMPANY_OPTION_CLASS = "gap-2.5 rounded-lg py-1.5 pr-2 pl-1.5 text-[13px]";

// CommandItem (cmdk) reports its hover/keyboard highlight as data-selected, while
// ComboboxItem (Base UI) uses data-highlighted. A persisted selection is applied
// separately by the caller.
export const COMPANY_OPTION_HOVER_CLASS =
  "data-selected:bg-primary/10 data-selected:text-foreground data-highlighted:bg-primary/10 data-highlighted:text-foreground";

export const COMPANY_OPTION_ACTIVE_CLASS = "bg-primary/[0.07] font-medium";

export function CompanyOptionAvatar({
  company,
  compact = false,
  className,
}: {
  company: Pick<Company, "name" | "logo" | "logo_url">;
  compact?: boolean;
  className?: string;
}) {
  return (
    <CompanyAvatar
      name={company.name}
      logo={company.logo_url ?? company.logo}
      shape="square"
      className={cn(compact ? "size-5" : "size-6", className)}
      imageClassName={compact ? "p-0" : "p-0.5"}
      fallbackClassName={compact ? "text-[9px]" : "text-[10px]"}
    />
  );
}

export function CompanyScopeTile({
  kind,
  size = "md",
  className,
}: {
  kind: "all" | "unassigned";
  size?: "sm" | "md" | "lg";
  className?: string;
}) {
  const Icon = kind === "unassigned" ? InboxIcon : LayersIcon;
  const boxSize = size === "lg" ? "size-8 rounded-lg" : size === "md" ? "size-6 rounded-lg" : "size-5 rounded-md";
  const iconSize = size === "lg" ? "size-4" : size === "md" ? "size-3.5" : "size-3";
  return (
    <span
      className={cn(
        "flex shrink-0 items-center justify-center ring-1 ring-inset",
        boxSize,
        kind === "all"
          ? "bg-primary/10 text-primary ring-primary/15"
          : "bg-muted/60 text-muted-foreground ring-border/60",
        className,
      )}
    >
      <Icon className={iconSize} />
    </span>
  );
}

export function CompanyCountBadge({ count, className }: { count: number; className?: string }) {
  return (
    <span
      className={cn(
        "shrink-0 rounded-md px-1.5 py-0.5 font-medium text-[11px] tabular-nums ring-1 ring-inset",
        count > 0
          ? "bg-muted/60 text-foreground/80 ring-border/50"
          : "bg-muted/30 text-muted-foreground/60 ring-border/40",
        className,
      )}
    >
      {count}
    </span>
  );
}
