"use client";

import type * as React from "react";

import {
  CircleAlertIcon,
  CircleCheckIcon,
  ExternalLinkIcon,
  EyeIcon,
  Loader2Icon,
  RefreshCwIcon,
  WrenchIcon,
} from "lucide-react";

import { Button } from "@/components/ui/button";
import { intlLocale, t } from "@/i18n";
import type { LLMCheckMode, LLMProviderCheck, LLMQuotaWindow } from "@/lib/types";
import { cn } from "@/lib/utils";

function relativeTime(value: string | undefined, now: number): string {
  if (!value) return "";
  const timestamp = Date.parse(value);
  if (!Number.isFinite(timestamp)) return "";
  const seconds = Math.round((timestamp - now) / 1000);
  if (Math.abs(seconds) < 45) return t("Just now");
  const formatter = new Intl.RelativeTimeFormat(intlLocale, { numeric: "auto", style: "short" });
  const minutes = Math.round(seconds / 60);
  if (Math.abs(minutes) < 60) return formatter.format(minutes, "minute");
  const hours = Math.round(minutes / 60);
  if (Math.abs(hours) < 24) return formatter.format(hours, "hour");
  return formatter.format(Math.round(hours / 24), "day");
}

export function windowLabel(name: string): string {
  const labels: Record<string, string> = {
    "5 hours": t("5-hour window"),
    "7 days": t("Weekly window"),
    Month: t("Monthly window"),
    Credits: t("Credits"),
    Allowance: t("Allowance"),
  };
  for (const [source, translated] of Object.entries(labels)) {
    if (name === source) return translated;
    if (name.endsWith(` · ${source}`)) return `${name.slice(0, -source.length)}${translated}`;
  }
  return name;
}

function progressTone(used: number): string {
  if (used >= 90) return "bg-destructive";
  if (used >= 70) return "bg-orange-500";
  return "bg-primary";
}

function progressLevel(used: number): "normal" | "high" | "critical" {
  if (used >= 90) return "critical";
  if (used >= 70) return "high";
  return "normal";
}

function QuotaWindow({ window: item, now }: { window: LLMQuotaWindow; now: number }) {
  const used = Math.max(0, Math.min(100, Number.isFinite(item.used) ? item.used : 0));
  const reset = relativeTime(item.resets_at, now);
  return (
    <div className={cn("grid gap-1.5", item.aside && "opacity-70")}>
      <div className="flex items-baseline gap-2 text-xs">
        <span className="min-w-0 truncate font-medium">{windowLabel(item.name)}</span>
        {item.display && <span className="truncate text-muted-foreground">{item.display}</span>}
        <span className="ml-auto shrink-0 font-mono text-[11px] text-muted-foreground">
          {item.unlimited ? t("Unlimited") : t("Used {percent}%", { percent: Math.round(used) })}
        </span>
      </div>
      {!item.unlimited && !item.text && (
        <div data-slot="quota-track" className="h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden>
          <div
            data-slot="quota-bar"
            data-level={progressLevel(used)}
            className={cn("h-full rounded-full transition-[width]", progressTone(used))}
            style={{ width: `${used}%` }}
          />
        </div>
      )}
      {reset && <p className="text-[11px] text-muted-foreground">{t("Resets {time}", { time: reset })}</p>}
    </div>
  );
}

export function ProviderHealth({
  check,
  pendingMode,
  now,
  onRefresh,
  onTestAgent,
  onTestVision,
}: {
  check?: LLMProviderCheck;
  pendingMode?: LLMCheckMode;
  now: number;
  onRefresh: () => void;
  onTestAgent: () => void;
  onTestVision: () => void;
}) {
  const connection = check?.connection ?? { status: "unchecked" as const };
  const agent = check?.agent ?? { status: "unchecked" as const };
  const quota = check?.quota ?? { status: "unchecked" as const };
  const vision = check?.vision ?? { status: "unchecked" as const };
  const busy = pendingMode !== undefined;
  const connected = connection.status === "ok";
  const connectionFailed = connection.status === "error";
  const agentOK = agent.status === "ok";
  const agentFailed = agent.status === "error";
  const visionOK = vision.status === "ok";
  const visionFailed = vision.status === "error";
  const visionUnsupported = vision.status === "unsupported";
  let visionActionLabel = t("Re-detect");
  if (pendingMode === "vision") visionActionLabel = t("Testing…");
  else if (vision.status === "unchecked") visionActionLabel = t("Test vision");
  const checkedAt = relativeTime(connection.checked_at, now);
  const agentCheckedAt = relativeTime(agent.checked_at, now);
  const quotaCheckedAt = relativeTime(quota.checked_at, now);
  const visionCheckedAt = relativeTime(vision.checked_at, now);
  let chatIcon: React.ReactNode;
  let chatLabel: string;
  if (connected) {
    chatIcon = <CircleCheckIcon className="size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />;
    chatLabel = t("Chat OK");
  } else if (connectionFailed) {
    chatIcon = <CircleAlertIcon className="size-3.5 shrink-0 text-destructive" />;
    chatLabel = t("Chat failed");
  } else {
    chatIcon = <span className="size-2 shrink-0 rounded-full bg-muted-foreground/45" />;
    chatLabel = t("Chat not tested");
  }
  let agentIcon: React.ReactNode;
  let agentLabel: string;
  if (agentOK) {
    agentIcon = <CircleCheckIcon className="size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />;
    agentLabel = t("Tools OK");
  } else if (agentFailed) {
    agentIcon = <CircleAlertIcon className="size-3.5 shrink-0 text-destructive" />;
    agentLabel = t("Tools failed");
  } else {
    agentIcon = <span className="size-2 shrink-0 rounded-full bg-muted-foreground/45" />;
    agentLabel = t("Tools not tested");
  }
  let agentMeta: React.ReactNode = null;
  if (agentOK && agent.tool_calls) {
    agentMeta = (
      <span className="truncate text-[11px] text-muted-foreground">
        {t("{count} tool call", { count: agent.tool_calls })}
      </span>
    );
  } else if (agentCheckedAt) {
    agentMeta = (
      <span className="truncate text-[11px] text-muted-foreground">
        {t("Checked {time}", { time: agentCheckedAt })}
      </span>
    );
  }
  let visionIcon: React.ReactNode;
  let visionLabel: string;
  if (visionOK) {
    visionIcon = <CircleCheckIcon className="size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />;
    visionLabel = t("Vision OK");
  } else if (visionFailed) {
    visionIcon = <CircleAlertIcon className="size-3.5 shrink-0 text-destructive" />;
    visionLabel = t("Vision failed");
  } else if (visionUnsupported) {
    visionIcon = <CircleAlertIcon className="size-3.5 shrink-0 text-muted-foreground" />;
    visionLabel = t("Vision unsupported");
  } else {
    visionIcon = <span className="size-2 shrink-0 rounded-full bg-muted-foreground/45" />;
    visionLabel = t("Vision not tested");
  }

  return (
    <div className="rounded-lg border bg-muted/20 px-3 py-2.5">
      <div className="grid gap-1.5">
        <div className="flex items-center gap-2">
          {chatIcon}
          <span
            className={cn(
              "min-w-0 truncate font-medium text-xs",
              connected && "text-emerald-700 dark:text-emerald-400",
              connectionFailed && "text-destructive",
            )}
          >
            {chatLabel}
            {connected && connection.latency_ms !== undefined ? ` · ${connection.latency_ms}ms` : ""}
          </span>
          {checkedAt && (
            <span className="truncate text-[11px] text-muted-foreground">
              {t("Checked {time}", { time: checkedAt })}
            </span>
          )}
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="ml-auto size-7 shrink-0"
            disabled={busy}
            aria-label={t("Refresh chat and quota")}
            title={t("Refresh chat and quota")}
            onClick={(event) => {
              event.stopPropagation();
              onRefresh();
            }}
          >
            {pendingMode && pendingMode !== "agent" && pendingMode !== "vision" ? (
              <Loader2Icon className="size-3.5 animate-spin" />
            ) : (
              <RefreshCwIcon className="size-3.5" />
            )}
          </Button>
        </div>

        {connection.error && (
          <p
            className="line-clamp-2 break-words pl-5 font-mono text-[11px] text-destructive/90"
            title={connection.error}
          >
            {connection.error}
          </p>
        )}

        <div className="flex items-center gap-2 border-t pt-1.5">
          {agentIcon}
          <span
            className={cn(
              "min-w-0 truncate font-medium text-xs",
              agentOK && "text-emerald-700 dark:text-emerald-400",
              agentFailed && "text-destructive",
            )}
          >
            {agentLabel}
            {agentOK && agent.latency_ms !== undefined ? ` · ${agent.latency_ms}ms` : ""}
          </span>
          {agentMeta}
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="ml-auto size-7 shrink-0"
            disabled={busy}
            aria-label={t("Test agent tools")}
            title={t("Test tool call, tool result and model continuation")}
            onClick={(event) => {
              event.stopPropagation();
              onTestAgent();
            }}
          >
            {pendingMode === "agent" ? (
              <Loader2Icon className="size-3.5 animate-spin" />
            ) : (
              <WrenchIcon className="size-3.5" />
            )}
          </Button>
        </div>

        {agent.error && (
          <p className="line-clamp-2 break-words pl-5 font-mono text-[11px] text-destructive/90" title={agent.error}>
            {agent.error}
          </p>
        )}

        <div className="flex items-center gap-2 border-t pt-1.5">
          {visionIcon}
          <span
            className={cn(
              "min-w-0 truncate font-medium text-xs",
              visionOK && "text-emerald-700 dark:text-emerald-400",
              visionFailed && "text-destructive",
            )}
          >
            {visionLabel}
            {visionOK && vision.latency_ms !== undefined ? ` · ${vision.latency_ms}ms` : ""}
          </span>
          {visionCheckedAt && (
            <span className="truncate text-[11px] text-muted-foreground">
              {t("Checked {time}", { time: visionCheckedAt })}
            </span>
          )}
          <Button
            type="button"
            size="sm"
            variant="outline"
            className={cn(
              "ml-auto shrink-0 whitespace-nowrap",
              !visionOK &&
                "border-sky-500/45 text-sky-700 hover:bg-sky-500/10 hover:text-sky-800 dark:text-sky-300 dark:hover:bg-sky-500/15 dark:hover:text-sky-200",
            )}
            disabled={busy}
            aria-label={visionActionLabel}
            aria-busy={pendingMode === "vision"}
            title={t("Send one small image to verify inspect_image and solve_captcha")}
            onClick={(event) => {
              event.stopPropagation();
              onTestVision();
            }}
          >
            {pendingMode === "vision" ? (
              <Loader2Icon className="size-3.5 animate-spin" />
            ) : (
              <EyeIcon className="size-3.5" />
            )}
            {visionActionLabel}
          </Button>
        </div>

        {vision.error && (
          <p className="line-clamp-2 break-words pl-5 font-mono text-[11px] text-destructive/90" title={vision.error}>
            {vision.error}
          </p>
        )}
      </div>

      <div className="mt-2 grid gap-2 border-t pt-2">
        <div className="flex items-center gap-2">
          <span className="font-medium text-[11px] text-muted-foreground uppercase tracking-wide">
            {t("Balance & usage")}
          </span>
          {quota.plan && (
            <span className="rounded border px-1.5 py-0.5 text-[10px] text-muted-foreground">{quota.plan}</span>
          )}
          {quotaCheckedAt && (
            <span className="ml-auto text-[10px] text-muted-foreground">
              {t("Checked {time}", { time: quotaCheckedAt })}
            </span>
          )}
        </div>

        {quota.status === "unchecked" && <p className="text-muted-foreground text-xs">{t("Quota not checked")}</p>}

        {quota.status === "unsupported" && (
          <div className="grid gap-1">
            <p className="font-medium text-xs">{t("No public quota endpoint")}</p>
            <p className="text-[11px] text-muted-foreground">
              {t("This provider does not expose account balance or usage through its API.")}
            </p>
            {quota.see_at && (
              <a
                href={quota.see_at}
                target="_blank"
                rel="noreferrer"
                className="inline-flex w-fit items-center gap-1 text-[11px] underline underline-offset-4 hover:text-foreground"
                onClick={(event) => event.stopPropagation()}
              >
                {t("View details")} <ExternalLinkIcon className="size-3" />
              </a>
            )}
          </div>
        )}

        {quota.status === "error" && (
          <div className="grid gap-1">
            <p className="font-medium text-destructive text-xs">{t("Quota check failed")}</p>
            {quota.error && (
              <p className="line-clamp-2 break-words font-mono text-[11px] text-destructive/90" title={quota.error}>
                {quota.error}
              </p>
            )}
          </div>
        )}

        {quota.status === "ok" && (
          <div className="grid gap-2">
            {quota.balance && (
              <div className="flex items-baseline gap-2 text-xs">
                <span className="text-muted-foreground">{t("Balance")}</span>
                <span className="font-medium font-mono">{quota.balance.display}</span>
              </div>
            )}
            {(quota.windows ?? []).map((item) => (
              <QuotaWindow key={`${item.name}-${item.resets_at ?? ""}-${item.used}`} window={item} now={now} />
            ))}
            {quota.see_at && (
              <a
                href={quota.see_at}
                target="_blank"
                rel="noreferrer"
                className="inline-flex w-fit items-center gap-1 text-[11px] text-muted-foreground underline underline-offset-4 hover:text-foreground"
                onClick={(event) => event.stopPropagation()}
              >
                {t("View details")} <ExternalLinkIcon className="size-3" />
              </a>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
