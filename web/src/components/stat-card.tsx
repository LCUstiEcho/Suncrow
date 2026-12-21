"use client";

import type * as React from "react";

import { Card, CardContent } from "@/components/ui/card";
import { cn } from "@/lib/utils";

export type StatTone = "primary" | "emerald" | "sky" | "amber" | "red" | "muted";

export const STAT_TONE_TILE: Record<StatTone, string> = {
  primary: "bg-primary/10 text-primary ring-primary/20",
  emerald: "bg-emerald-500/10 text-emerald-600 ring-emerald-500/20 dark:text-emerald-400",
  sky: "bg-sky-500/10 text-sky-600 ring-sky-500/20 dark:text-sky-400",
  amber: "bg-amber-500/10 text-amber-600 ring-amber-500/20 dark:text-amber-400",
  red: "bg-destructive/10 text-destructive ring-destructive/20",
  muted: "bg-muted text-muted-foreground ring-foreground/10",
};

const STAT_TONE_GLOW: Record<StatTone, string> = {
  primary: "bg-primary/10",
  emerald: "bg-emerald-500/10",
  sky: "bg-sky-500/10",
  amber: "bg-amber-500/10",
  red: "bg-destructive/10",
  muted: "bg-muted/60",
};

export function StatCard({
  label,
  value,
  hint,
  icon,
  tone = "primary",
  compact = false,
  className,
}: {
  label: string;
  value: React.ReactNode;
  hint?: React.ReactNode;
  icon?: React.ReactNode;
  tone?: StatTone;
  compact?: boolean;
  className?: string;
}) {
  if (compact) {
    return (
      <Card className={cn("py-3", className)}>
        <CardContent className="flex items-center gap-3 px-3">
          {icon && (
            <span
              className={cn(
                "grid size-9 shrink-0 place-items-center rounded-lg ring-1 ring-inset",
                STAT_TONE_TILE[tone],
              )}
            >
              {icon}
            </span>
          )}
          <div className="min-w-0">
            <p className="truncate font-medium text-[11px] text-muted-foreground" title={label}>
              {label}
            </p>
            <p className="mt-1 font-semibold text-xl tabular-nums leading-none">{value}</p>
          </div>
        </CardContent>
      </Card>
    );
  }

  return (
    <Card className={cn("relative overflow-hidden border-border/60 py-4", className)}>
      <div
        aria-hidden
        className={cn(
          "pointer-events-none absolute -top-10 -right-10 size-28 rounded-full blur-2xl",
          STAT_TONE_GLOW[tone],
        )}
      />
      <CardContent className="relative flex items-start justify-between gap-3 px-4">
        <div className="min-w-0">
          <p className="truncate font-medium text-[10px] text-muted-foreground uppercase tracking-wider">{label}</p>
          <p className="mt-1.5 font-semibold text-2xl tabular-nums leading-none">{value}</p>
          {hint && <p className="mt-2 truncate text-[10px] text-muted-foreground/80">{hint}</p>}
        </div>
        {icon && (
          <div
            className={cn("grid size-9 shrink-0 place-items-center rounded-lg ring-1 ring-inset", STAT_TONE_TILE[tone])}
          >
            {icon}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
