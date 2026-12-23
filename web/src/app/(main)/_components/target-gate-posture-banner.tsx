"use client";

import { useEffect, useMemo, useState } from "react";

import Link from "next/link";

import {
  ArrowRightIcon,
  BellIcon,
  CheckCheckIcon,
  CircleAlertIcon,
  DownloadIcon,
  LoaderCircleIcon,
  RotateCcwIcon,
  ShieldAlertIcon,
  XIcon,
} from "lucide-react";

import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { t } from "@/i18n";
import { api, TARGET_GATE_POSTURE_REFRESH_EVENT } from "@/lib/api";
import { getLocalStorageValue, setLocalStorageValue } from "@/lib/local-storage.client";
import { setVisibleInterval } from "@/lib/polling";
import { createPostureRefresher } from "@/lib/target-gate-posture";
import { cn } from "@/lib/utils";
import { useExportJobs } from "@/providers/export-jobs-provider";

type Posture = { kind: "loading" } | { kind: "unavailable" } | { kind: "ready"; ungated: number; optedOut: number };

type AlertItem = {
  key: string;
  severity: "warning" | "critical";
  title: string;
  detail: string;
  href: string;
  action: string;
};

const DISMISSED_ALERTS_KEY = "suncrow-dismissed-alerts-v1";
const DISMISSED_ALERTS_TTL_MS = 24 * 60 * 60 * 1000;

// A gate change is a security decision. Read the committed DB state instead of
// reusing the startup warning, and keep a failed read visibly unknown.
function useTargetGatePosture(): Posture {
  const [posture, setPosture] = useState<Posture>({ kind: "loading" });

  useEffect(() => {
    const refresher = createPostureRefresher(
      (signal) => api.targetGatePosture(signal),
      (result) => {
        if (
          !Number.isSafeInteger(result.ungated_unfinished_tasks) ||
          !Number.isSafeInteger(result.explicit_opt_out_tasks) ||
          result.ungated_unfinished_tasks < 0 ||
          result.explicit_opt_out_tasks < 0 ||
          result.explicit_opt_out_tasks > result.ungated_unfinished_tasks
        ) {
          setPosture({ kind: "unavailable" });
          return;
        }
        setPosture({
          kind: "ready",
          ungated: result.ungated_unfinished_tasks,
          optedOut: result.explicit_opt_out_tasks,
        });
      },
      () => setPosture({ kind: "unavailable" }),
    );

    void refresher.refresh();
    const stop = setVisibleInterval(refresher.refresh, 15_000);
    window.addEventListener("focus", refresher.refresh);
    window.addEventListener(TARGET_GATE_POSTURE_REFRESH_EVENT, refresher.refresh);
    return () => {
      refresher.dispose();
      stop();
      window.removeEventListener("focus", refresher.refresh);
      window.removeEventListener(TARGET_GATE_POSTURE_REFRESH_EVENT, refresher.refresh);
    };
  }, []);

  return posture;
}

function postureMessage(posture: Posture): string {
  if (posture.kind === "unavailable") {
    return t("Target-gate status is unavailable. Check task settings before proceeding.");
  }
  if (posture.kind !== "ready") return "";
  return t(
    "Target approvals are off for {count} unfinished tasks ({optOut} explicit opt-outs). Other network controls apply separately.",
    { count: posture.ungated, optOut: posture.optedOut },
  );
}

function alertsForPosture(posture: Posture): AlertItem[] {
  if (posture.kind === "unavailable") {
    return [
      {
        key: "target-gate:unavailable",
        severity: "critical",
        title: t("Target-gate status is unavailable"),
        detail: t("Check task settings before proceeding."),
        href: "/function/tasks",
        action: t("View tasks"),
      },
    ];
  }
  if (posture.kind !== "ready" || posture.ungated === 0) return [];
  return [
    {
      key: `target-gate:${posture.ungated}:${posture.optedOut}`,
      severity: "warning",
      title: t("{count} unfinished tasks have target approval off", { count: posture.ungated }),
      detail: t("{optOut} explicit opt-outs. Other network controls apply separately.", { optOut: posture.optedOut }),
      href: "/function/tasks",
      action: t("View tasks"),
    },
  ];
}

function readDismissedAlerts(): string[] {
  try {
    const raw = getLocalStorageValue(DISMISSED_ALERTS_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const now = Date.now();
    return Object.entries(parsed)
      .filter(([, at]) => typeof at === "number" && now - at < DISMISSED_ALERTS_TTL_MS)
      .map(([key]) => key);
  } catch {
    return [];
  }
}

function writeDismissedAlerts(keys: string[]) {
  const now = Date.now();
  setLocalStorageValue(DISMISSED_ALERTS_KEY, JSON.stringify(Object.fromEntries(keys.map((key) => [key, now]))));
}

export function TargetGatePostureBell() {
  const posture = useTargetGatePosture();
  const { jobs: exportJobs, unread: unreadExports, acknowledge, download } = useExportJobs();
  const [dismissed, setDismissed] = useState<string[]>(readDismissedAlerts);
  const [open, setOpen] = useState(false);
  const alerts = useMemo(() => alertsForPosture(posture), [posture]);
  const visible = alerts.filter((alert) => !dismissed.includes(alert.key));
  const restorable = alerts.filter((alert) => dismissed.includes(alert.key)).length;
  const visibleExports = exportJobs.filter(
    (job) =>
      job.status === "queued" ||
      job.status === "running" ||
      ((job.status === "succeeded" || job.status === "failed") && !job.acknowledged_at),
  );
  const exportAttention = Math.max(visibleExports.length, unreadExports);

  const badge = visible.length + unreadExports;

  const dismiss = (key: string) => {
    const next = [...new Set([...dismissed, key])];
    setDismissed(next);
    writeDismissedAlerts(next);
  };

  const clearAll = () => {
    const next = [...new Set([...dismissed, ...alerts.map((alert) => alert.key)])];
    setDismissed(next);
    writeDismissedAlerts(next);
    if (unreadExports > 0) void acknowledge();
  };

  const restoreCleared = () => {
    const current = new Set(alerts.map((alert) => alert.key));
    const next = dismissed.filter((key) => !current.has(key));
    setDismissed(next);
    writeDismissedAlerts(next);
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className={cn(
            "relative",
            badge > 0
              ? "text-amber-600 hover:text-amber-700 dark:text-amber-400 dark:hover:text-amber-300"
              : "text-muted-foreground hover:text-foreground",
          )}
          aria-label={t("Notifications")}
        >
          <BellIcon className="size-4" />
          {badge > 0 && (
            <span className="absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-amber-500 px-1 font-semibold text-[9px] text-amber-950 leading-none">
              {badge > 9 ? "9+" : badge}
            </span>
          )}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={8} className="w-[340px] gap-0 p-0">
        <div className="flex items-center gap-2 border-b px-3 py-2.5">
          <span className="flex size-7 items-center justify-center rounded-lg bg-amber-500/10 text-amber-600 dark:text-amber-400">
            <BellIcon className="size-3.5" />
          </span>
          <div className="min-w-0">
            <p className="font-medium text-xs">{t("Notifications")}</p>
            <p className="text-[10px] text-muted-foreground">
              {visible.length > 0 || exportAttention > 0
                ? t("{count} active", { count: visible.length + exportAttention })
                : t("All clear")}
            </p>
          </div>
          {(visible.length > 0 || unreadExports > 0) && (
            <Button
              variant="ghost"
              size="xs"
              className="ml-auto h-6 px-1.5 text-[10px] text-muted-foreground"
              onClick={clearAll}
            >
              <CheckCheckIcon className="size-3" /> {t("Clear all")}
            </Button>
          )}
        </div>
        {exportAttention > 0 && (
          <div className="border-b p-2.5">
            <div className="mb-1.5 flex items-center justify-between px-0.5">
              <p className="font-medium text-[10px] text-muted-foreground uppercase tracking-wide">
                {t("Export tasks")}
              </p>
              {unreadExports > 0 && (
                <Button variant="ghost" size="xs" className="h-5 px-1 text-[10px]" onClick={() => void acknowledge()}>
                  {t("Mark all read")}
                </Button>
              )}
            </div>
            <div className="space-y-1">
              {visibleExports.slice(0, 5).map((job) => {
                const running = job.status === "queued" || job.status === "running";
                const failed = job.status === "failed";
                const params = (job.params ?? {}) as { display?: { company_name?: string }; company_name?: string };
                const label = params.display?.company_name || params.company_name || job.filename || t("Asset export");
                return (
                  <div key={job.id} className="flex items-center gap-2 rounded-md px-1.5 py-1.5 hover:bg-muted/60">
                    {running ? (
                      <LoaderCircleIcon className="size-3.5 shrink-0 animate-spin text-primary" />
                    ) : failed ? (
                      <CircleAlertIcon className="size-3.5 shrink-0 text-destructive" />
                    ) : (
                      <CheckCheckIcon className="size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />
                    )}
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-medium text-[11px]">{label}</p>
                      <p className="truncate text-[10px] text-muted-foreground">
                        {running
                          ? t("Exporting {percent}%", { percent: job.progress })
                          : failed
                            ? job.error || t("Export failed")
                            : t("Export ready")}
                      </p>
                    </div>
                    {job.status === "succeeded" && (
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        aria-label={t("Download")}
                        onClick={() => void download(job.id)}
                      >
                        <DownloadIcon className="size-3.5" />
                      </Button>
                    )}
                    {!running && (
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        aria-label={t("Dismiss")}
                        onClick={() => void acknowledge([job.id])}
                      >
                        <XIcon className="size-3.5" />
                      </Button>
                    )}
                  </div>
                );
              })}
            </div>
            <Button asChild variant="ghost" size="xs" className="mt-1.5 h-6 w-full text-[10px]">
              <Link prefetch={false} href="/profile#exports">
                {t("View export history")}
                <ArrowRightIcon className="size-3" />
              </Link>
            </Button>
          </div>
        )}
        {visible.length > 0 ? (
          <div className="space-y-2 p-2.5">
            {visible.map((alert) => (
              <div
                key={alert.key}
                className={cn(
                  "relative rounded-lg border p-2.5 pr-8",
                  alert.severity === "critical"
                    ? "border-destructive/25 bg-destructive/[0.05]"
                    : "border-amber-500/25 bg-amber-500/[0.06] dark:bg-amber-400/[0.08]",
                )}
              >
                <Button
                  variant="ghost"
                  size="icon-xs"
                  className="absolute top-1 right-1 text-muted-foreground hover:text-foreground"
                  aria-label={t("Dismiss")}
                  onClick={() => dismiss(alert.key)}
                >
                  <XIcon className="size-3" />
                </Button>
                <div className="flex gap-2">
                  <ShieldAlertIcon
                    className={cn(
                      "mt-0.5 size-4 shrink-0",
                      alert.severity === "critical" ? "text-destructive" : "text-amber-600 dark:text-amber-300",
                    )}
                  />
                  <div className="min-w-0">
                    <p className="font-medium text-[11px] leading-snug">{alert.title}</p>
                    <p className="mt-0.5 text-[10px] text-muted-foreground leading-relaxed">{alert.detail}</p>
                  </div>
                </div>
                <Button
                  asChild
                  variant="ghost"
                  size="xs"
                  className="mt-2 h-6 gap-1 px-1.5 text-[10px] text-foreground/80"
                >
                  <Link prefetch={false} href={alert.href}>
                    {alert.action}
                    <ArrowRightIcon className="size-3" />
                  </Link>
                </Button>
              </div>
            ))}
          </div>
        ) : (
          <div className="flex flex-col items-center gap-2 px-4 py-7 text-center">
            <span className="flex size-10 items-center justify-center rounded-full bg-emerald-500/10 text-emerald-600 dark:text-emerald-400">
              <CheckCheckIcon className="size-5" />
            </span>
            <div>
              <p className="font-medium text-xs">{t("No active alerts")}</p>
              <p className="mt-1 text-[10px] text-muted-foreground">
                {restorable > 0
                  ? t("Cleared alerts will return when the alert state changes.")
                  : t("Security alerts will appear here.")}
              </p>
            </div>
            {restorable > 0 && (
              <Button variant="outline" size="xs" className="h-6 text-[10px]" onClick={restoreCleared}>
                <RotateCcwIcon className="size-3" /> {t("Restore cleared alerts")}
              </Button>
            )}
          </div>
        )}
        {(visible.length > 0 || restorable > 0) && (
          <p className="border-t px-3 py-2 text-[9px] text-muted-foreground">
            {t("Cleared alerts return when their state changes.")}
          </p>
        )}
      </PopoverContent>
    </Popover>
  );
}

export function TargetGatePostureBanner() {
  const posture = useTargetGatePosture();

  if (posture.kind === "loading" || (posture.kind === "ready" && posture.ungated === 0)) return null;

  return (
    <div role="alert" className="shrink-0 border-amber-500/25 border-b bg-amber-500/[0.06] dark:bg-amber-400/[0.08]">
      <div className="mx-auto flex w-full max-w-[1600px] items-center gap-2.5 px-4 py-2 lg:px-6">
        <span className="flex size-7 shrink-0 items-center justify-center rounded-full border border-amber-500/25 bg-amber-500/10 text-amber-600 dark:text-amber-300">
          <ShieldAlertIcon className="size-3.5" />
        </span>
        <p className="min-w-0 flex-1 text-[11px] text-amber-900 leading-snug sm:text-xs dark:text-amber-100">
          {postureMessage(posture)}
        </p>
        <Link
          prefetch={false}
          href="/function/tasks"
          className="group inline-flex shrink-0 items-center gap-1 rounded-md border border-amber-500/30 bg-background/70 px-2 py-1 font-medium text-[11px] text-amber-900 shadow-sm transition-colors hover:bg-amber-500/15 dark:text-amber-100"
        >
          {t("View tasks")}
          <ArrowRightIcon className="size-3 transition-transform group-hover:translate-x-0.5" />
        </Link>
      </div>
    </div>
  );
}
