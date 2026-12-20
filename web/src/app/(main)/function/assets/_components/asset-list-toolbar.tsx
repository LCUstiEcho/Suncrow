"use client";

import type { ReactNode } from "react";

import { t } from "@/i18n";

export function AssetListToolbar({
  search,
  children,
  count,
}: {
  search: ReactNode;
  children: ReactNode;
  count?: number;
}) {
  return (
    <div className="flex flex-wrap items-start gap-2">
      <div className="min-w-0 max-w-2xl flex-1 basis-[280px]">{search}</div>
      <div className="ml-auto flex min-w-0 flex-wrap items-center justify-end gap-2 pt-[3px]">
        {children}
        {count !== undefined && (
          <span className="shrink-0 rounded-full border border-border/60 bg-muted/25 px-2.5 py-1 font-medium text-[11px] text-muted-foreground tabular-nums">
            {t("{count} assets", { count })}
          </span>
        )}
      </div>
    </div>
  );
}
