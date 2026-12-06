"use client";

import { useEffect, useState } from "react";

import Link from "next/link";

import { ArrowRightIcon, BellIcon, ShieldAlertIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { t } from "@/i18n";
import { api, TARGET_GATE_POSTURE_REFRESH_EVENT } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import { createPostureRefresher } from "@/lib/target-gate-posture";
import { cn } from "@/lib/utils";

type Posture = { kind: "loading" } | { kind: "unavailable" } | { kind: "ready"; ungated: number; optedOut: number };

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

export function TargetGatePostureBell() {
  const posture = useTargetGatePosture();

  if (posture.kind === "loading" || (posture.kind === "ready" && posture.ungated === 0)) return null;

  const unavailable = posture.kind === "unavailable";
  const count = posture.kind === "ready" ? posture.ungated : 0;
  let badge = String(count);
  if (count > 99) badge = "99+";
  if (unavailable) badge = "!";

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button variant="ghost" size="icon-sm" className="relative" aria-label={t("Security alerts")}>
          <BellIcon className="size-4" />
          <span
            className={cn(
              "absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full px-1 font-semibold text-[9px] leading-none",
              unavailable ? "bg-destructive text-white" : "bg-amber-500 text-amber-950",
            )}
          >
            {badge}
          </span>
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={8} className="w-80 gap-0 p-0">
        <div className="flex items-center gap-2 border-b px-3 py-2">
          <BellIcon className="size-3.5 text-muted-foreground" />
          <span className="font-medium text-xs">{t("Security alerts")}</span>
        </div>
        <div className="p-3">
          <div
            className={cn(
              "rounded-lg border p-2.5",
              unavailable
                ? "border-destructive/25 bg-destructive/[0.05]"
                : "border-amber-500/25 bg-amber-500/[0.06] dark:bg-amber-400/[0.08]",
            )}
          >
            <div className="flex gap-2">
              <ShieldAlertIcon
                className={cn(
                  "mt-0.5 size-4 shrink-0",
                  unavailable ? "text-destructive" : "text-amber-600 dark:text-amber-300",
                )}
              />
              <p className="min-w-0 flex-1 text-[11px] leading-relaxed">{postureMessage(posture)}</p>
            </div>
            <Button asChild variant="ghost" size="sm" className="mt-2 h-7 w-full justify-between px-2 text-[11px]">
              <Link prefetch={false} href="/function/tasks">
                {t("View tasks")}
                <ArrowRightIcon className="size-3" />
              </Link>
            </Button>
          </div>
        </div>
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
