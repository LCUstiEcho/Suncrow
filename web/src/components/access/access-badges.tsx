"use client";

import { t } from "@/i18n";
import { accessAttributionKind } from "@/lib/access-attribution";
import type { AccessNetworkPath } from "@/lib/types";
import { cn } from "@/lib/utils";

const RISK_STYLES: Record<string, string> = {
  L1: "border-border bg-muted/50 text-muted-foreground",
  L2: "border-blue-500/25 bg-blue-500/10 text-blue-600 dark:text-blue-400",
  L3: "border-amber-500/25 bg-amber-500/10 text-amber-600 dark:text-amber-400",
  L4: "border-orange-500/30 bg-orange-500/10 text-orange-600 dark:text-orange-400",
  L5: "border-red-500/30 bg-red-500/10 text-red-600 dark:text-red-400",
};

export function AccessRiskBadge({ tier, className }: { tier?: string; className?: string }) {
  const value = (tier?.trim() ? tier : "L1").toUpperCase();
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center rounded-md border px-1.5 font-mono font-semibold text-[11px]",
        RISK_STYLES[value] ?? RISK_STYLES.L1,
        className,
      )}
    >
      {value}
    </span>
  );
}

export function riskNeedsApproval(tier?: string): boolean {
  const n = Number((tier ?? "L1").replace(/[^0-9]/g, ""));
  return n >= 3;
}

const SESSION_STATUS: Record<string, { label: string; className: string; dot: string }> = {
  active: {
    label: t("Active"),
    className: "border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
    dot: "bg-emerald-500",
  },
  idle: {
    label: t("Idle"),
    className: "border-blue-500/25 bg-blue-500/10 text-blue-600 dark:text-blue-400",
    dot: "bg-blue-500",
  },
  stale: {
    label: t("Stale"),
    className: "border-amber-500/25 bg-amber-500/10 text-amber-600 dark:text-amber-400",
    dot: "bg-amber-500",
  },
  offline: {
    label: t("Offline"),
    className: "border-border bg-muted/40 text-muted-foreground",
    dot: "bg-muted-foreground",
  },
  online: {
    label: t("Online"),
    className: "border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
    dot: "bg-emerald-500",
  },
  revoked: {
    label: t("Revoked"),
    className: "border-red-500/25 bg-red-500/10 text-red-600 dark:text-red-400",
    dot: "bg-red-500",
  },
  closing: {
    label: t("Closing"),
    className: "border-orange-500/25 bg-orange-500/10 text-orange-600 dark:text-orange-400",
    dot: "bg-orange-500",
  },
  closed: {
    label: t("Closed"),
    className: "border-border bg-muted/40 text-muted-foreground",
    dot: "bg-muted-foreground",
  },
  killed: {
    label: t("Killed"),
    className: "border-red-500/25 bg-red-500/10 text-red-600 dark:text-red-400",
    dot: "bg-red-500",
  },
  unknown: {
    label: t("Unknown"),
    className: "border-border bg-muted/40 text-muted-foreground",
    dot: "bg-muted-foreground",
  },
};

export function AccessStatusBadge({ status, dot = true }: { status?: string; dot?: boolean }) {
  const meta = SESSION_STATUS[status ?? "unknown"] ?? SESSION_STATUS.unknown;
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center gap-1.5 whitespace-nowrap rounded-md border px-1.5 font-medium text-[11px]",
        meta.className,
      )}
    >
      {dot && <span className={cn("size-1.5 rounded-full", meta.dot)} />}
      {meta.label}
    </span>
  );
}

const PATH_LABEL: Record<AccessNetworkPath, string> = {
  direct: t("Direct"),
  task_egress: t("Task egress"),
  provider: t("C2 channel"),
};

const PATH_CLASS: Record<AccessNetworkPath, string> = {
  direct: "border-blue-500/20 bg-blue-500/10 text-blue-600 dark:text-blue-400",
  task_egress: "border-violet-500/20 bg-violet-500/10 text-violet-600 dark:text-violet-400",
  provider: "border-cyan-500/20 bg-cyan-500/10 text-cyan-600 dark:text-cyan-400",
};

export function AccessNetworkPathBadge({ path }: { path?: string }) {
  const key = (path === "task_egress" || path === "provider" ? path : "direct") as AccessNetworkPath;
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center whitespace-nowrap rounded-md border px-1.5 font-medium text-[11px]",
        PATH_CLASS[key],
      )}
    >
      {PATH_LABEL[key]}
    </span>
  );
}

export function AccessAttributionBadge({ status, method }: { status?: string; method?: string }) {
  const kind = accessAttributionKind(status, method);
  if (kind === "unattributed") {
    return (
      <span className="inline-flex h-5 items-center rounded-md border border-amber-500/25 bg-amber-500/10 px-1.5 font-medium text-[11px] text-amber-600 dark:text-amber-400">
        {t("Unattributed")}
      </span>
    );
  }
  if (kind === "manual") {
    return (
      <span className="inline-flex h-5 items-center rounded-md border border-violet-500/25 bg-violet-500/10 px-1.5 font-medium text-[11px] text-violet-600 dark:text-violet-400">
        {t("Manual")}
      </span>
    );
  }
  return (
    <span className="inline-flex h-5 items-center rounded-md border border-emerald-500/25 bg-emerald-500/10 px-1.5 font-medium text-[11px] text-emerald-600 dark:text-emerald-400">
      {t("Matched")}
    </span>
  );
}

const ACTION_STATUS: Record<string, string> = {
  awaiting_approval: "border-amber-500/25 bg-amber-500/10 text-amber-600 dark:text-amber-400",
  queued: "border-blue-500/25 bg-blue-500/10 text-blue-600 dark:text-blue-400",
  dispatching: "border-blue-500/25 bg-blue-500/10 text-blue-600 dark:text-blue-400",
  running: "border-blue-500/25 bg-blue-500/10 text-blue-600 dark:text-blue-400",
  cancelling: "border-blue-500/25 bg-blue-500/10 text-blue-600 dark:text-blue-400",
  success: "border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
  succeeded: "border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
  timeout: "border-amber-500/25 bg-amber-500/10 text-amber-600 dark:text-amber-400",
  failed: "border-red-500/25 bg-red-500/10 text-red-600 dark:text-red-400",
  denied: "border-border bg-muted/40 text-muted-foreground",
  cancelled: "border-border bg-muted/40 text-muted-foreground",
  unknown: "border-amber-500/25 bg-amber-500/10 text-amber-600 dark:text-amber-400",
};

export function AccessActionStatusBadge({ status }: { status?: string }) {
  const value = status ?? "unknown";
  const label =
    value === "awaiting_approval"
      ? t("Awaiting approval")
      : value === "success" || value === "succeeded"
        ? t("Success")
        : value.charAt(0).toUpperCase() + value.slice(1);
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center whitespace-nowrap rounded-md border px-1.5 font-medium text-[11px]",
        ACTION_STATUS[value] ?? ACTION_STATUS.unknown,
      )}
    >
      {label}
    </span>
  );
}
