"use client";

import type * as React from "react";

import { Card, CardContent } from "@/components/ui/card";
import { cn } from "@/lib/utils";

export type StatTone = "primary" | "emerald" | "sky" | "amber" | "red" | "muted";

const STAT_TONES: Record<StatTone, { icon: string; glow: string }> = {
  primary: { icon: "bg-primary/10 text-primary ring-primary/20", glow: "bg-primary/10" },
  emerald: {
    icon: "bg-emerald-500/10 text-emerald-600 ring-emerald-500/20 dark:text-emerald-400",
    glow: "bg-emerald-500/10",
  },
  sky: { icon: "bg-sky-500/10 text-sky-600 ring-sky-500/20 dark:text-sky-400", glow: "bg-sky-500/10" },
  amber: {
    icon: "bg-amber-500/10 text-amber-600 ring-amber-500/20 dark:text-amber-400",
    glow: "bg-amber-500/10",
  },
  red: { icon: "bg-destructive/10 text-destructive ring-destructive/20", glow: "bg-destructive/10" },
  muted: { icon: "bg-muted text-muted-foreground ring-foreground/10", glow: "bg-muted/60" },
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
      <Card className={cn("relative overflow-hidden border-border/60 py-3", className)}>
        <div
          aria-hidden
          className={cn(
            "pointer-events-none absolute -top-8 -right-8 size-20 rounded-full blur-2xl",
            STAT_TONES[tone].glow,
          )}
        />
        <CardContent className="relative flex items-center gap-2.5 px-3">
          {icon && (
            <span
              className={cn(
                "grid size-8 shrink-0 place-items-center rounded-lg ring-1 ring-inset",
                STAT_TONES[tone].icon,
              )}
            >
              {icon}
            </span>
          )}
          <div className="min-w-0">
            <p className="font-semibold text-xl tabular-nums leading-none">{value}</p>
            <p className="mt-1 truncate font-medium text-[9px] text-muted-foreground uppercase tracking-wide">
              {label}
            </p>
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
          STAT_TONES[tone].glow,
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
            className={cn(
              "grid size-9 shrink-0 place-items-center rounded-lg ring-1 ring-inset",
              STAT_TONES[tone].icon,
            )}
          >
            {icon}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
