"use client";

import * as React from "react";

import Link from "next/link";

import { ArrowUpRightIcon } from "lucide-react";

import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type {
  AssetPlane,
  CompanyAssetAnalytics,
  CompanyAssetAnalyticsDays,
  CompanyAssetCoverage,
  CompanyAssetGrowthDay,
  CompanyAssetPlaneCounts,
  CompanyAssetPlaneSourceMix,
} from "@/lib/types";
import { cn } from "@/lib/utils";

const DAY_OPTIONS: CompanyAssetAnalyticsDays[] = [7, 30, 90];
const PLANES: AssetPlane[] = ["external", "intranet", "cloud"];

const PLANE_BAR: Record<AssetPlane, string> = {
  external: "bg-sky-500",
  intranet: "bg-violet-500",
  cloud: "bg-emerald-500",
};

const PLANE_DOT: Record<AssetPlane, string> = {
  external: "bg-sky-500",
  intranet: "bg-violet-500",
  cloud: "bg-emerald-500",
};

const PLANE_LABEL: Record<AssetPlane, () => string> = {
  external: () => t("External"),
  intranet: () => t("Intranet"),
  cloud: () => t("Cloud"),
};

const SOURCE_BAR: Record<AssetPlane, string> = {
  external: "bg-sky-500",
  intranet: "bg-violet-500",
  cloud: "bg-emerald-500",
};

function formatPercent(ratio: number | null | undefined): string {
  if (ratio == null || Number.isNaN(ratio)) return "—";
  return `${Math.round(ratio * 100)}%`;
}

function formatCountPair(covered: number | undefined, total: number | undefined): string {
  if (covered == null || total == null) return "—";
  return `${covered} / ${total}`;
}

function GrowthChart({ byDay }: { byDay: CompanyAssetGrowthDay[] }) {
  const max = Math.max(...byDay.map((day) => day.total), 1);
  return (
    <div className="flex h-24 items-end gap-[3px]">
      {byDay.map((day) => {
        const height = day.total > 0 ? Math.max((day.total / max) * 100, 4) : 0;
        const title = `${day.date} · ${t("External")} ${day.external} · ${t("Intranet")} ${day.intranet} · ${t("Cloud")} ${day.cloud}`;
        return (
          <div key={day.date} className="flex h-full min-w-0 flex-1 flex-col justify-end" title={title}>
            <div
              className="mx-auto flex w-full max-w-6 flex-col-reverse overflow-hidden rounded-[3px]"
              style={{ height: `${height}%` }}
            >
              {day.external > 0 && (
                <span
                  className={cn("block w-full", PLANE_BAR.external)}
                  style={{ flexGrow: day.external, flexBasis: 0 }}
                />
              )}
              {day.intranet > 0 && (
                <span
                  className={cn("block w-full", PLANE_BAR.intranet)}
                  style={{ flexGrow: day.intranet, flexBasis: 0 }}
                />
              )}
              {day.cloud > 0 && (
                <span className={cn("block w-full", PLANE_BAR.cloud)} style={{ flexGrow: day.cloud, flexBasis: 0 }} />
              )}
            </div>
          </div>
        );
      })}
    </div>
  );
}

function GrowthLegend({
  totals,
  assetHref,
}: {
  totals: CompanyAssetPlaneCounts;
  assetHref: (plane: AssetPlane, type?: string) => string;
}) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs">
      {PLANES.map((plane) => (
        <Link
          key={plane}
          href={assetHref(plane)}
          className="inline-flex items-center gap-1.5 text-muted-foreground transition-colors hover:text-foreground"
        >
          <span className={cn("size-2 rounded-full", PLANE_DOT[plane])} />
          <span>{PLANE_LABEL[plane]()}</span>
          <span className="font-semibold text-foreground tabular-nums">{totals[plane]}</span>
        </Link>
      ))}
      <span className="ml-auto inline-flex items-center gap-1.5 text-muted-foreground">
        <span>{t("Total")}</span>
        <span className="font-semibold text-foreground tabular-nums">{totals.total}</span>
      </span>
    </div>
  );
}

function GrowthCard({
  analytics,
  days,
  onDaysChange,
  loading,
  assetHref,
}: {
  analytics: CompanyAssetAnalytics | null;
  days: CompanyAssetAnalyticsDays;
  onDaysChange: (days: CompanyAssetAnalyticsDays) => void;
  loading: boolean;
  assetHref: (plane: AssetPlane, type?: string) => string;
}) {
  let body: React.ReactNode;
  if (loading && !analytics) {
    body = <Skeleton className="h-24 rounded-lg" />;
  } else if (!analytics || analytics.growth.by_day.length === 0) {
    body = (
      <p className="flex h-24 items-center justify-center text-center text-muted-foreground text-xs">
        {t("No asset growth in this period.")}
      </p>
    );
  } else {
    body = (
      <div className="space-y-3">
        <GrowthChart byDay={analytics.growth.by_day} />
        <GrowthLegend totals={analytics.growth.totals} assetHref={assetHref} />
      </div>
    );
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t("Asset growth")}</CardTitle>
        <CardAction>
          <div className="inline-flex items-center gap-0.5 rounded-lg border border-border/70 bg-muted/25 p-0.5">
            {DAY_OPTIONS.map((option) => {
              const active = option === days;
              return (
                <button
                  key={option}
                  type="button"
                  aria-pressed={active}
                  onClick={() => onDaysChange(option)}
                  className={cn(
                    "h-6 rounded-md px-2 font-medium text-xs transition-colors",
                    active
                      ? "bg-background text-foreground shadow-sm ring-1 ring-border/70"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {t("{days} days", { days: option })}
                </button>
              );
            })}
          </div>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-3">
        <p className="text-muted-foreground text-xs">
          {t("Counted by the UTC day an asset first entered the asset inventory, not when it was first observed.")}
        </p>
        {body}
      </CardContent>
    </Card>
  );
}

function SourceMixBlock({
  plane,
  mix,
  assetHref,
}: {
  plane: AssetPlane;
  mix: CompanyAssetPlaneSourceMix;
  assetHref: (plane: AssetPlane, type?: string) => string;
}) {
  const total = mix.items.reduce((sum, item) => sum + item.count, 0);
  const tableLabel = mix.source_table === "asset_provenance" ? t("Provenance records") : t("Observation records");
  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 text-sm">
          <span className={cn("size-2 rounded-full", PLANE_DOT[plane])} />
          <span className="font-medium">{PLANE_LABEL[plane]()}</span>
          <span className="text-muted-foreground text-xs">{tableLabel}</span>
        </span>
        <Link
          href={assetHref(plane)}
          className="inline-flex shrink-0 items-center gap-0.5 text-muted-foreground text-xs transition-colors hover:text-foreground"
        >
          {t("View assets")}
          <ArrowUpRightIcon className="size-3" />
        </Link>
      </div>
      {mix.items.length === 0 || total === 0 ? (
        <p className="text-muted-foreground text-xs">{t("No source records yet.")}</p>
      ) : (
        <>
          <div className="flex h-2 overflow-hidden rounded-full bg-muted">
            {mix.items.map((item) => (
              <span
                key={item.source_kind}
                className={cn("h-full", SOURCE_BAR[plane])}
                style={{ width: `${(item.count / total) * 100}%` }}
                title={`${item.source_kind} · ${item.count}`}
              />
            ))}
          </div>
          <ul className="flex flex-wrap gap-x-3 gap-y-1 text-[11px]">
            {mix.items.map((item) => (
              <li key={item.source_kind} className="inline-flex items-center gap-1">
                <span className="font-mono">{item.source_kind}</span>
                <span className="text-muted-foreground tabular-nums">{item.count}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

function SourceMixCard({
  analytics,
  loading,
  assetHref,
}: {
  analytics: CompanyAssetAnalytics | null;
  loading: boolean;
  assetHref: (plane: AssetPlane, type?: string) => string;
}) {
  let body: React.ReactNode;
  if (loading && !analytics) {
    body = (
      <div className="space-y-2">
        {PLANES.map((plane) => (
          <Skeleton key={plane} className="h-10 rounded-lg" />
        ))}
      </div>
    );
  } else if (!analytics) {
    body = <p className="py-6 text-center text-muted-foreground text-xs">{t("No source records yet.")}</p>;
  } else {
    body = (
      <div className="space-y-3">
        {PLANES.map((plane) => (
          <SourceMixBlock key={plane} plane={plane} mix={analytics.source_mix[plane]} assetHref={assetHref} />
        ))}
      </div>
    );
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t("Source mix")}</CardTitle>
      </CardHeader>
      <CardContent>{body}</CardContent>
    </Card>
  );
}

function CoverageMeter({
  label,
  covered,
  total,
  ratio,
  tone = "bg-sky-500",
}: {
  label: string;
  covered: number | undefined;
  total: number | undefined;
  ratio: number | null | undefined;
  tone?: string;
}) {
  const width = ratio == null ? 0 : Math.max(0, Math.min(ratio, 1)) * 100;
  return (
    <div className="space-y-1">
      <div className="flex items-center justify-between gap-2 text-xs">
        <span className="text-muted-foreground">{label}</span>
        <span className="tabular-nums">
          {formatCountPair(covered, total)}
          <span className="ml-1.5 text-muted-foreground">{formatPercent(ratio)}</span>
        </span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full rounded-full", tone)} style={{ width: `${width}%` }} />
      </div>
    </div>
  );
}

function CoverageBlock({
  plane,
  coverage,
  assetHref,
}: {
  plane: AssetPlane;
  coverage: CompanyAssetCoverage;
  assetHref: (plane: AssetPlane, type?: string) => string;
}) {
  const gapRatio = coverage.gap_ratio;
  const gapTone = gapRatio == null ? "bg-muted-foreground/30" : gapRatio >= 0.5 ? "bg-amber-500" : "bg-sky-500";
  const timeLabel =
    coverage.observation_time_source === "asset_provenance.retrieved_at"
      ? t("Source sync time")
      : t("Observation time");
  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 text-sm">
          <span className={cn("size-2 rounded-full", PLANE_DOT[plane])} />
          <span className="font-medium">{PLANE_LABEL[plane]()}</span>
        </span>
        <Link
          href={assetHref(plane)}
          className="inline-flex shrink-0 items-center gap-0.5 text-muted-foreground text-xs transition-colors hover:text-foreground"
        >
          {t("View assets")}
          <ArrowUpRightIcon className="size-3" />
        </Link>
      </div>
      {coverage.total === 0 ? (
        <p className="text-muted-foreground text-xs">{t("No data yet.")}</p>
      ) : (
        <>
          <CoverageMeter
            label={t("Gaps")}
            covered={coverage.gap_count}
            total={coverage.total}
            ratio={gapRatio}
            tone={gapTone}
          />
          {coverage.screenshot_total != null && coverage.screenshot_total > 0 && (
            <CoverageMeter
              label={t("Screenshot coverage")}
              covered={coverage.screenshot_covered}
              total={coverage.screenshot_total}
              ratio={coverage.screenshot_ratio}
              tone="bg-emerald-500"
            />
          )}
          {coverage.http_covered != null && (
            <CoverageMeter
              label={t("HTTP coverage")}
              covered={coverage.http_covered}
              total={coverage.total}
              ratio={coverage.http_ratio}
              tone="bg-sky-500"
            />
          )}
          {coverage.tls_covered != null && (
            <CoverageMeter
              label={t("TLS coverage")}
              covered={coverage.tls_covered}
              total={coverage.total}
              ratio={coverage.tls_ratio}
              tone="bg-violet-500"
            />
          )}
        </>
      )}
      <p className="flex flex-wrap items-center gap-x-1.5 text-[11px] text-muted-foreground">
        <span>{t("Last observed")}</span>
        <span className="tabular-nums">
          {coverage.last_observed_at ? formatShortDateTime(coverage.last_observed_at, { seconds: false }) : "—"}
        </span>
        <span className="opacity-70">· {timeLabel}</span>
      </p>
    </div>
  );
}

function CoverageCard({
  analytics,
  loading,
  assetHref,
}: {
  analytics: CompanyAssetAnalytics | null;
  loading: boolean;
  assetHref: (plane: AssetPlane, type?: string) => string;
}) {
  let body: React.ReactNode;
  if (loading && !analytics) {
    body = (
      <div className="space-y-2">
        {PLANES.map((plane) => (
          <Skeleton key={plane} className="h-12 rounded-lg" />
        ))}
      </div>
    );
  } else if (!analytics) {
    body = <p className="py-6 text-center text-muted-foreground text-xs">{t("No data yet.")}</p>;
  } else {
    body = (
      <div className="space-y-3">
        {PLANES.map((plane) => (
          <CoverageBlock key={plane} plane={plane} coverage={analytics.coverage[plane]} assetHref={assetHref} />
        ))}
        <p className="border-t border-border/60 pt-2 text-[11px] text-muted-foreground">
          {t("External gaps follow the suspicious-quality rule.")}{" "}
          {t("Intranet and cloud gaps count assets with missing fields.")}
        </p>
      </div>
    );
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t("Coverage")}</CardTitle>
      </CardHeader>
      <CardContent>{body}</CardContent>
    </Card>
  );
}

export function CompanyAssetAnalyticsSection({
  companyId,
  assetHref,
}: {
  companyId: number;
  assetHref: (plane: AssetPlane, type?: string) => string;
}) {
  const [days, setDays] = React.useState<CompanyAssetAnalyticsDays>(30);
  const [analytics, setAnalytics] = React.useState<CompanyAssetAnalytics | null>(null);
  const [loading, setLoading] = React.useState(true);
  const requestSeq = React.useRef(0);

  React.useEffect(() => {
    const seq = ++requestSeq.current;
    setLoading(true);
    api
      .companyAssetAnalytics(companyId, days)
      .then((result) => {
        if (seq !== requestSeq.current) return;
        setAnalytics(result);
      })
      .catch(() => {
        if (seq !== requestSeq.current) return;
        setAnalytics(null);
      })
      .finally(() => {
        if (seq === requestSeq.current) setLoading(false);
      });
    return () => {
      requestSeq.current += 1;
    };
  }, [companyId, days]);

  return (
    <div className="grid gap-3 lg:grid-cols-3">
      <GrowthCard analytics={analytics} days={days} onDaysChange={setDays} loading={loading} assetHref={assetHref} />
      <SourceMixCard analytics={analytics} loading={loading} assetHref={assetHref} />
      <CoverageCard analytics={analytics} loading={loading} assetHref={assetHref} />
    </div>
  );
}
