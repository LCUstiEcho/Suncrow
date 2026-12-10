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
      title={hint}
      aria-label={`${label}: ${value}. ${hint}`}
      className={`flex min-w-0 items-center gap-2 rounded-lg bg-card px-2.5 py-1.5 text-left ring-1 transition-all hover:bg-muted/30 focus-visible:outline-none focus-visible:ring-2 ${
        active ? `ring-2 ${RULE_STAT_TONES[tone].active}` : "ring-foreground/10"
      }`}
    >
      <span className={`shrink-0 rounded-md p-1 ${RULE_STAT_TONES[tone].icon}`}>{icon}</span>
      <span className="text-base font-semibold leading-none tabular-nums">{value}</span>
      <span className="min-w-0 truncate text-[11px] text-muted-foreground">{label}</span>
    </button>
  );
}
