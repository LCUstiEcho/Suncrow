"use client";

import * as React from "react";

import Link from "next/link";

import {
  ActivityIcon,
  ArrowUpRightIcon,
  CheckCircle2Icon,
  CloudIcon,
  DatabaseIcon,
  GlobeIcon,
  NetworkIcon,
  ServerIcon,
  ShieldAlertIcon,
  TriangleAlertIcon,
} from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { t } from "@/i18n";
import type { AssetPlane, CompanyDecisionSummary as CompanyDecisionSummaryData } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useCompanyStore } from "@/stores/company/company-store";

type DecisionSummaryProps = {
  companyId: number;
  companyName: string;
  summary: CompanyDecisionSummaryData | null;
  loading: boolean;
  assetHref: (plane: AssetPlane, type?: string) => string;
  onOpenSources: () => void;
};

function metricTone(tone: "danger" | "warning" | "info" | "neutral"): string {
  switch (tone) {
    case "danger":
      return "text-rose-600 dark:text-rose-400";
    case "warning":
      return "text-amber-600 dark:text-amber-400";
    case "info":
      return "text-sky-600 dark:text-sky-400";
    default:
      return "text-foreground";
  }
}

function Delta({ value, invert = false }: { value: number; invert?: boolean }) {
  if (value === 0) return <span className="text-muted-foreground text-xs">0</span>;
  const positive = invert ? value < 0 : value > 0;
  return (
    <span
      className={cn(
        "font-medium text-xs tabular-nums",
        positive ? "text-emerald-600 dark:text-emerald-400" : "text-rose-600 dark:text-rose-400",
      )}
    >
      {value > 0 ? "+" : ""}
      {value}
    </span>
  );
}

function MetricLink({
  href,
  label,
  value,
  tone = "neutral",
  onClick,
}: {
  href: string;
  label: string;
  value: number | string;
  tone?: "danger" | "warning" | "info" | "neutral";
  onClick?: () => void;
}) {
  return (
    <Link
      href={href}
      onClick={onClick}
      className="group flex items-center justify-between gap-3 rounded-lg border border-transparent bg-muted/25 px-2.5 py-2 transition-colors hover:border-border hover:bg-muted/50"
    >
      <span className="min-w-0 truncate text-muted-foreground text-xs">{label}</span>
      <span className="flex shrink-0 items-center gap-1.5">
        <strong className={cn("font-semibold text-base tabular-nums", metricTone(tone))}>{value}</strong>
        <ArrowUpRightIcon className="size-3 text-muted-foreground/40 transition-transform group-hover:translate-x-0.5 group-hover:text-foreground" />
      </span>
    </Link>
  );
}

function SummaryShell({
  title,
  icon: Icon,
  badge,
  children,
}: {
  title: string;
  icon: React.ElementType;
  badge?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <Card className="overflow-hidden">
      <CardHeader className="border-b bg-muted/20 pb-3">
        <CardTitle className="flex items-center justify-between gap-2 text-sm">
          <span className="flex items-center gap-2">
            <Icon className="size-4 text-muted-foreground" />
            {title}
          </span>
          {badge}
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-1.5 p-3">{children}</CardContent>
    </Card>
  );
}

export function CompanyDecisionSummary({
  companyId,
  companyName,
  summary,
  loading,
  assetHref,
  onOpenSources,
}: DecisionSummaryProps) {
  const setCompany = useCompanyStore((state) => state.setCompany);
  const activateCompany = React.useCallback(
    () => setCompany(companyId, companyName),
    [companyId, companyName, setCompany],
  );
  const assetLink = React.useCallback(
    (plane: AssetPlane, extra?: Record<string, string>) => {
      const href = assetHref(plane);
      if (!extra) return href;
      const separator = href.includes("?") ? "&" : "?";
      const params = new URLSearchParams(extra).toString();
      return `${href}${separator}${params}`;
    },
    [assetHref],
  );

  if (loading && !summary) {
    return (
      <div className="grid gap-3 lg:grid-cols-2 xl:grid-cols-4">
        {[0, 1, 2, 3].map((item) => (
          <Skeleton key={item} className="h-64 rounded-xl" />
        ))}
      </div>
    );
  }
  if (!summary) return null;

  const risks = summary.pending_risks;
  const coverage = summary.coverage;
  const sources = summary.source_health;
  const changes = summary.recent_changes;
  const sourceIssueCount =
    (sources.counts.error ?? 0) + (sources.counts.stale ?? 0) + (sources.counts.configured_not_synced ?? 0);
  const authorizationMissing = !sources.authorizations.current;
  const scopeMissing = !sources.scope_ready;

  return (
    <div className="grid gap-3 lg:grid-cols-2 xl:grid-cols-4" data-data-version={summary.data_version}>
      <SummaryShell
        title={t("Pending risks")}
        icon={ShieldAlertIcon}
        badge={
          risks.risk_matches.pending_review + risks.risk_matches.in_review > 0 ? (
            <Badge variant="destructive" className="font-normal text-[10px]">
              {risks.risk_matches.pending_review + risks.risk_matches.in_review} {t("open")}
            </Badge>
          ) : null
        }
      >
        <MetricLink
          href="/scan/risk-calendar?state=pending_review"
          onClick={activateCompany}
          label={t("Risk intel pending review")}
          value={risks.risk_matches.pending_review}
          tone="warning"
        />
        <MetricLink
          href="/scan/risk-calendar?state=in_review"
          onClick={activateCompany}
          label={t("Risk intel in review")}
          value={risks.risk_matches.in_review}
          tone="info"
        />
        <div className="grid grid-cols-2 gap-1.5 pt-1">
          <MetricLink
            href="/function/findings?severity=critical"
            onClick={activateCompany}
            label={t("Critical findings")}
            value={risks.findings.critical}
            tone="danger"
          />
          <MetricLink
            href="/function/findings?severity=high"
            onClick={activateCompany}
            label={t("High findings")}
            value={risks.findings.high}
            tone="warning"
          />
          <MetricLink
            href="/function/findings?verification_status=unverified"
            onClick={activateCompany}
            label={t("Pending verification")}
            value={risks.findings.pending_verification}
          />
          <MetricLink
            href="/function/findings?retest=active"
            onClick={activateCompany}
            label={t("Pending retest")}
            value={risks.findings.pending_retest}
          />
        </div>
        <MetricLink
          href={assetLink("external", { priority_band: "critical" })}
          label={t("Critical / high entry assets")}
          value={risks.priority_assets.critical_high}
          tone="danger"
        />
      </SummaryShell>

      <SummaryShell title={t("Asset coverage")} icon={DatabaseIcon}>
        <div className="grid grid-cols-3 gap-1.5 pb-1">
          {(
            [
              ["external", GlobeIcon, coverage.assets.external, t("External")],
              ["intranet", NetworkIcon, coverage.assets.intranet, t("Intranet")],
              ["cloud", CloudIcon, coverage.assets.cloud, t("Cloud")],
            ] as const
          ).map(([plane, Icon, count, label]) => (
            <Link
              key={plane}
              href={assetLink(plane)}
              className="flex flex-col items-center gap-1 rounded-lg border bg-muted/20 px-2 py-2 transition-colors hover:bg-muted/50"
            >
              <Icon className="size-3.5 text-muted-foreground" />
              <strong className="font-semibold text-lg tabular-nums leading-none">{count}</strong>
              <span className="text-[10px] text-muted-foreground">{label}</span>
            </Link>
          ))}
        </div>
        <MetricLink
          href={`/function/assets/gaps?owner_scope=${encodeURIComponent(`company:${companyId}`)}`}
          label={t("Collection gaps")}
          value={coverage.gap_total}
          tone={coverage.gap_total > 0 ? "warning" : "neutral"}
        />
        <MetricLink
          href={assetLink("external", { freshness: "stale" })}
          label={t("Stale assets")}
          value={coverage.stale.total}
          tone={coverage.stale.total > 0 ? "warning" : "neutral"}
        />
        <MetricLink
          href="/function/assets?owner_scope=unassigned"
          label={t("Unassigned governance bucket")}
          value={coverage.unassigned.total}
          tone={coverage.unassigned.total > 0 ? "warning" : "neutral"}
        />
        <div className="flex flex-wrap gap-1.5 pt-1">
          {coverage.screenshot_invalid > 0 && (
            <Badge variant="outline" className="border-rose-500/30 text-rose-600 text-[10px] dark:text-rose-400">
              {t("Invalid screenshots")} {coverage.screenshot_invalid}
            </Badge>
          )}
          {coverage.screenshot_pending > 0 && (
            <Badge variant="outline" className="text-[10px]">
              {t("Screenshots pending")} {coverage.screenshot_pending}
            </Badge>
          )}
          {coverage.probe_backoff > 0 && (
            <Badge variant="outline" className="text-[10px]">
              {t("Probe retries")} {coverage.probe_backoff}
            </Badge>
          )}
        </div>
      </SummaryShell>

      <SummaryShell
        title={t("Source health")}
        icon={ServerIcon}
        badge={
          sourceIssueCount > 0 ? (
            <Badge variant="outline" className="border-amber-500/40 text-amber-600 text-[10px] dark:text-amber-400">
              {sourceIssueCount} {t("attention")}
            </Badge>
          ) : (
            <Badge variant="outline" className="text-emerald-600 text-[10px] dark:text-emerald-400">
              <CheckCircle2Icon className="mr-1 size-3" />
              {t("configured")}
            </Badge>
          )
        }
      >
        <div className="grid grid-cols-2 gap-1.5">
          <MetricLink
            href="#asset-sources"
            onClick={onOpenSources}
            label={t("Ready sources")}
            value={sources.counts.ready ?? 0}
          />
          <MetricLink
            href="#asset-sources"
            onClick={onOpenSources}
            label={t("Needs attention")}
            value={sourceIssueCount}
            tone={sourceIssueCount > 0 ? "warning" : "neutral"}
          />
        </div>
        <div className="space-y-1 rounded-lg bg-muted/25 p-2">
          <div className="flex items-center justify-between gap-2 text-xs">
            <span className="text-muted-foreground">{t("Testing authorization")}</span>
            <Badge
              variant="outline"
              className={cn(
                "font-normal text-[10px]",
                authorizationMissing
                  ? "border-rose-500/40 text-rose-600 dark:text-rose-400"
                  : "border-emerald-500/40 text-emerald-600 dark:text-emerald-400",
              )}
            >
              {authorizationMissing ? t("No active authorization") : t("Active")}
            </Badge>
          </div>
          <div className="flex items-center justify-between gap-2 text-xs">
            <span className="text-muted-foreground">{t("Ownership scope")}</span>
            <Badge
              variant="outline"
              className={cn(
                "font-normal text-[10px]",
                scopeMissing
                  ? "border-amber-500/40 text-amber-600 dark:text-amber-400"
                  : "border-emerald-500/40 text-emerald-600 dark:text-emerald-400",
              )}
            >
              {scopeMissing ? t("Not configured") : t("rules", { count: sources.scope_rule_count })}
            </Badge>
          </div>
        </div>
        {(authorizationMissing || scopeMissing) && (
          <div className="flex items-start gap-1.5 rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-2 py-1.5 text-[11px] text-amber-700 dark:text-amber-400">
            <TriangleAlertIcon className="mt-0.5 size-3 shrink-0" />
            {authorizationMissing
              ? t("Collection and active testing require a valid authorization window.")
              : t("Add ownership scope rules before scheduling broad collection.")}
          </div>
        )}
        <Button variant="outline" size="sm" className="mt-1 w-full justify-between" onClick={onOpenSources}>
          {t("Manage sources and scope")}
          <ArrowUpRightIcon className="size-3.5" />
        </Button>
      </SummaryShell>

      <SummaryShell
        title={t("Recent changes")}
        icon={ActivityIcon}
        badge={
          changes.has_baseline ? (
            <Badge variant="outline" className="font-normal text-[10px]">
              {t("Since previous snapshot")}
            </Badge>
          ) : (
            <Badge variant="outline" className="font-normal text-[10px]">
              {t("No baseline")}
            </Badge>
          )
        }
      >
        {!changes.has_baseline ? (
          <div className="flex min-h-40 flex-col items-center justify-center gap-2 rounded-lg border border-dashed bg-muted/15 px-4 py-6 text-center">
            <ActivityIcon className="size-6 text-muted-foreground/40" />
            <p className="font-medium text-sm">{t("No comparable snapshots yet")}</p>
            <p className="max-w-56 text-muted-foreground text-xs">
              {t("Create at least two company snapshots to measure changes. This is not zero change.")}
            </p>
          </div>
        ) : (
          <>
            <div className="grid grid-cols-2 gap-1.5">
              <div className="flex items-center justify-between rounded-lg bg-muted/25 px-2.5 py-2 text-xs">
                <span className="text-muted-foreground">{t("Assets")}</span>
                <Delta value={changes.asset_delta.total} />
              </div>
              <div className="flex items-center justify-between rounded-lg bg-muted/25 px-2.5 py-2 text-xs">
                <span className="text-muted-foreground">{t("Gaps")}</span>
                <Delta value={changes.gap_delta.total} invert />
              </div>
              <div className="flex items-center justify-between rounded-lg bg-muted/25 px-2.5 py-2 text-xs">
                <span className="text-muted-foreground">{t("Critical / high")}</span>
                <Delta value={changes.priority_delta.critical + changes.priority_delta.high} invert />
              </div>
              <div className="flex items-center justify-between rounded-lg bg-muted/25 px-2.5 py-2 text-xs">
                <span className="text-muted-foreground">{t("Relation changes")}</span>
                <span className="font-medium tabular-nums">{changes.changed_relations.length}</span>
              </div>
            </div>
            <div className="space-y-1 rounded-lg bg-muted/25 p-2 text-xs">
              {(["external", "intranet", "cloud"] as const).map((plane) => (
                <div key={plane} className="flex items-center justify-between gap-2">
                  <span className="text-muted-foreground">
                    {plane === "external" ? t("External") : plane === "intranet" ? t("Intranet") : t("Cloud")}
                  </span>
                  <Delta value={changes.asset_delta[plane]} />
                </div>
              ))}
            </div>
          </>
        )}
        <Button variant="outline" size="sm" className="mt-1 w-full justify-between" asChild>
          <Link href="#asset-snapshots">
            {t("Open snapshot history")}
            <ArrowUpRightIcon className="size-3.5" />
          </Link>
        </Button>
      </SummaryShell>
    </div>
  );
}
