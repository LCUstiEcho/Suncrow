"use client";

import type * as React from "react";

export type RuleStatTone = "neutral" | "emerald" | "red" | "amber" | "slate";

const RULE_STAT_TONES: Record<RuleStatTone, { icon: string; active: string }> = {
  neutral: { icon: "bg-muted text-muted-foreground", active: "ring-foreground/40" },
  emerald: {
    icon: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
    active: "ring-emerald-500/60",
  },
  red: { icon: "bg-destructive/10 text-destructive", active: "ring-destructive/60" },
  amber: { icon: "bg-amber-500/10 text-amber-600 dark:text-amber-400", active: "ring-amber-500/60" },
  slate: { icon: "bg-muted text-muted-foreground", active: "ring-foreground/40" },
};

export function RuleStat({
  label,
  value,
  hint,
  icon,
  tone,
  active,
  onClick,
}: {
  label: string;
  value: number;
  hint: string;
  icon: React.ReactNode;
  tone: RuleStatTone;
  active: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={`flex flex-col rounded-xl bg-card px-4 py-3 text-left ring-1 transition-all hover:bg-muted/30 focus-visible:outline-none focus-visible:ring-2 ${
        active ? `ring-2 ${RULE_STAT_TONES[tone].active}` : "ring-foreground/10"
      }`}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs text-muted-foreground">{label}</span>
        <span className={`rounded-md p-1.5 ${RULE_STAT_TONES[tone].icon}`}>{icon}</span>
      </div>
      <span className="mt-1 text-2xl font-semibold leading-none tabular-nums">{value}</span>
      <span className="mt-1.5 text-[11px] text-muted-foreground">{hint}</span>
    </button>
  );
}
