"use client";

import * as React from "react";

import Link from "next/link";

import { ArrowUpRightIcon, ShieldAlertIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { RiskIntelQueueItem, RiskIntelQueuePage } from "@/lib/types";
import { cn } from "@/lib/utils";

import { planeText } from "./asset-plane-i18n";

const EVIDENCE_LABEL: Record<string, string> = {
  fingerprint_matched: t("Fingerprint matched"),
  confirmed_present: t("Component confirmed"),
  confirmed_exploited: t("Exploited evidence"),
};

const STATE_TONE: Record<string, string> = {
  pending_review: "border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-400",
  in_review: "border-sky-500/40 bg-sky-500/10 text-sky-600 dark:text-sky-400",
  ignored: "border-border bg-muted/40 text-muted-foreground",
  closed: "border-emerald-500/40 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
};

const SEVERITY_TONE: Record<string, string> = {
  critical: "border-rose-500/50 bg-rose-500/10 text-rose-500",
  high: "border-orange-500/50 bg-orange-500/10 text-orange-500",
  medium: "border-amber-500/50 bg-amber-500/10 text-amber-500",
  low: "border-sky-500/50 bg-sky-500/10 text-sky-500",
};

const SEVERITY_LABEL: Record<string, string> = {
  critical: t("Critical"),
  high: t("High"),
  medium: t("Medium"),
  low: t("Low"),
};

function stateLabel(state: string): string {
  if (state === "pending_review") return t("Pending review");
  if (state === "in_review") return t("In review");
  if (state === "ignored") return t("Ignored");
  if (state === "closed") return t("Closed");
  return state;
}

export function AssetRiskIntelSection({
  assetId,
  assetRefId,
}: {
  assetId?: number | null;
  assetRefId?: number | null;
}) {
  const [page, setPage] = React.useState<RiskIntelQueuePage | null>(null);
  const [loading, setLoading] = React.useState(false);

  React.useEffect(() => {
    if (!assetId && !assetRefId) {
      setPage(null);
      return;
    }
    let cancelled = false;
    setLoading(true);
    const request = assetId
      ? api.assetRiskIntel(assetId)
      : api.riskMatches({ assetRefId: assetRefId ?? undefined, state: "", limit: 20 });
    void request
      .then((next) => {
        if (!cancelled) setPage(next);
      })
      .catch(() => {
        if (!cancelled) setPage(null);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [assetId, assetRefId]);

  if (loading && !page) {
    return <Skeleton className="h-24 w-full rounded-lg" />;
  }
  const items: RiskIntelQueueItem[] = page?.items ?? [];

  return (
    <section>
      <div className="mb-2 flex items-center justify-between gap-2">
        <h3 className="flex items-center gap-1.5 font-medium text-muted-foreground text-xs uppercase tracking-wide">
          <ShieldAlertIcon className="size-3.5" />
          {planeText("关联风险情报", "Related vulnerability intelligence")}
        </h3>
        {page?.total ? <span className="text-[10px] tabular-nums text-muted-foreground">{page.total}</span> : null}
      </div>
      {items.length === 0 ? (
        <p className="rounded-lg border border-dashed bg-muted/15 px-3 py-3 text-muted-foreground text-xs">
          {planeText(
            "当前没有与该资产关联的漏洞情报。",
            "No vulnerability intelligence is currently matched to this asset.",
          )}
        </p>
      ) : (
        <div className="space-y-1.5">
          {items.map((item) => (
            <Link
              key={item.id}
              href={`/scan/risk-calendar?state=${encodeURIComponent(item.triage_state)}`}
              className="group flex items-start gap-2 rounded-lg border bg-muted/15 px-3 py-2 transition-colors hover:bg-muted/35"
            >
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono font-semibold text-xs">{item.cve_id}</span>
                  <Badge
                    variant="outline"
                    className={cn(
                      "h-4 px-1 text-[9px]",
                      SEVERITY_TONE[item.severity] ?? "border-border bg-muted/40 text-muted-foreground",
                    )}
                  >
                    {SEVERITY_LABEL[item.severity] ?? t("unknown")}
                  </Badge>
                  {item.kev ? (
                    <Badge variant="outline" className="h-4 border-rose-500/40 px-1 text-[9px] text-rose-500">
                      KEV
                    </Badge>
                  ) : null}
                  <Badge variant="outline" className={cn("h-4 px-1 text-[9px]", STATE_TONE[item.triage_state])}>
                    {stateLabel(item.triage_state)}
                  </Badge>
                </div>
                <p className="mt-1 truncate text-[11px] text-muted-foreground">{item.title}</p>
                <p className="mt-0.5 flex flex-wrap items-center gap-x-2 text-[10px] text-muted-foreground">
                  {item.cvss > 0 ? <span>{t("CVSS {score}", { score: item.cvss.toFixed(1) })}</span> : null}
                  <span>
                    {item.epss_scored
                      ? t("EPSS {percent}%", { percent: (item.epss * 100).toFixed(1) })
                      : t("EPSS not scored")}
                  </span>
                </p>
                <p className="mt-0.5 text-[10px] text-muted-foreground">
                  {EVIDENCE_LABEL[item.evidence_level] ?? item.evidence_level}
                  {item.linked_finding_count > 0
                    ? ` · ${t("{count} findings", { count: item.linked_finding_count })}`
                    : ""}
                </p>
              </div>
              <ArrowUpRightIcon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-foreground" />
            </Link>
          ))}
        </div>
      )}
    </section>
  );
}
