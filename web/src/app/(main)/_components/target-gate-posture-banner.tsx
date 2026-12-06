"use client";

import { useEffect, useState } from "react";

import Link from "next/link";

import { ArrowRightIcon, ShieldAlertIcon } from "lucide-react";

import { t } from "@/i18n";
import { api, TARGET_GATE_POSTURE_REFRESH_EVENT } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import { createPostureRefresher } from "@/lib/target-gate-posture";

type Posture = { kind: "loading" } | { kind: "unavailable" } | { kind: "ready"; ungated: number; optedOut: number };

// A gate change is a security decision. Read the committed DB state instead of
// reusing the startup warning, and keep a failed read visibly unknown.
export function TargetGatePostureBanner() {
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

  if (posture.kind === "loading" || (posture.kind === "ready" && posture.ungated === 0)) return null;

  return (
    <div role="alert" className="shrink-0 border-amber-500/25 border-b bg-amber-500/[0.06] dark:bg-amber-400/[0.08]">
      <div className="mx-auto flex w-full max-w-[1600px] items-center gap-2.5 px-4 py-2 lg:px-6">
        <span className="flex size-7 shrink-0 items-center justify-center rounded-full border border-amber-500/25 bg-amber-500/10 text-amber-600 dark:text-amber-300">
          <ShieldAlertIcon className="size-3.5" />
        </span>
        <p className="min-w-0 flex-1 text-[11px] text-amber-900 leading-snug sm:text-xs dark:text-amber-100">
          {posture.kind === "unavailable"
            ? t("Target-gate status is unavailable. Check task settings before proceeding.")
            : t(
                "Target approvals are off for {count} unfinished tasks ({optOut} explicit opt-outs). Other network controls apply separately.",
                {
                  count: posture.ungated,
                  optOut: posture.optedOut,
                },
              )}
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
