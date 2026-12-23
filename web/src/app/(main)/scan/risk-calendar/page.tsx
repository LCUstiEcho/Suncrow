"use client";

import * as React from "react";

import Link from "next/link";

import {
  BugIcon,
  CalendarDaysIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronUpIcon,
  ExternalLinkIcon,
  RadarIcon,
  ServerIcon,
  ShieldAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { AssetRefBadges } from "@/components/asset-ref-badges";
import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import type { RiskCalendarAsset, RiskCalendarEvent, RiskCalendarFinding, RiskCalendarResponse } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useActiveCompanyID, useCompanyStore } from "@/stores/company/company-store";

import { RiskQueuePanel } from "./_components/risk-queue-panel";

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

function localDateKey(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function localMonthKey(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}`;
}

function shiftMonth(key: string, delta: number): string {
  const [year, month] = key.split("-").map(Number);
  const d = new Date(year, month - 1 + delta, 1);
  return localMonthKey(d);
}

function monthTitle(key: string): string {
  const [year, month] = key.split("-").map(Number);
  return new Intl.DateTimeFormat(intlLocale, { year: "numeric", month: "long" }).format(new Date(year, month - 1, 1));
}

function shortDate(key: string): string {
  if (!key) return "";
  const [, month, day] = key.split("-");
  return `${month}-${day}`;
}

const SEVERITY_TONE: Record<string, string> = {
  critical: "bg-rose-500",
  high: "bg-orange-500",
  medium: "bg-amber-400",
  low: "bg-sky-400",
};

function severityBar(severity: string): string {
  return SEVERITY_TONE[severity] ?? "bg-muted-foreground/40";
}

function severityLabel(severity: string): string {
  switch (severity) {
    case "critical":
      return t("Critical");
    case "high":
      return t("High");
    case "medium":
      return t("Medium");
    case "low":
      return t("Low");
    default:
      return t("unknown");
  }
}

function priorityLabel(priority: RiskCalendarEvent["priority"]): string {
  switch (priority) {
    case "cisa_due_passed":
      return t("CISA due date passed");
    case "cisa_due_within_7d":
      return t("CISA due within 7 days");
    case "matched_kev":
      return t("Matched CISA KEV");
    case "matched_intel":
      return t("Matched external intel");
    default:
      return t("No external asset match");
  }
}

function dateRoleLabel(role: RiskCalendarEvent["date_roles"][number]): string {
  switch (role) {
    case "disclosed":
      return t("Disclosed");
    case "kev_added":
      return t("Added to CISA KEV");
    default:
      return t("CISA due reference");
  }
}

function assetTarget(asset: RiskCalendarAsset): string {
  const raw = asset.url?.trim();
  if (!raw) return asset.name;
  try {
    const parsed = new URL(raw);
    const path = parsed.pathname === "/" ? "" : parsed.pathname;
    return `${parsed.host}${path}` || asset.name;
  } catch {
    return asset.name || raw;
  }
}

function assetLocation(asset: RiskCalendarAsset): string {
  const parts: string[] = [];
  if (asset.service_name) parts.push(asset.service_name);
  if (asset.ip) {
    const host = asset.ip.includes(":") && asset.port ? `[${asset.ip}]` : asset.ip;
    parts.push(asset.port ? `${host}:${asset.port}` : host);
  } else if (asset.port) {
    parts.push(`:${asset.port}`);
  }
  return parts.join(" · ");
}

function assetStatusTone(status: number | undefined): string {
  if (!status) return "border-border bg-muted/30 text-muted-foreground";
  if (status >= 500) return "border-rose-500/40 bg-rose-500/10 text-rose-500";
  if (status >= 400) return "border-amber-500/40 bg-amber-500/10 text-amber-500";
  return "border-border bg-muted/30 text-muted-foreground";
}

// Monday-first weekday labels, taken from the runtime locale.
function weekdayLabels(): string[] {
  const base = new Date(2024, 0, 1); // Monday
  return Array.from({ length: 7 }, (_, i) =>
    new Intl.DateTimeFormat(intlLocale, { weekday: "short" }).format(
      new Date(base.getFullYear(), base.getMonth(), base.getDate() + i),
    ),
  );
}

function KpiCard({
  label,
  value,
  sub,
  icon: Icon,
  tone,
}: {
  label: string;
  value: React.ReactNode;
  sub?: React.ReactNode;
  icon: React.ElementType;
  tone?: string;
}) {
  return (
    <Card className="flex h-full flex-col p-4">
      <div className="flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
        <Icon className="size-3.5" />
        {label}
      </div>
      <div className={cn("mt-2 text-2xl font-semibold tabular-nums", tone)}>{value}</div>
      {sub ? <div className="mt-1 text-[10px] text-muted-foreground">{sub}</div> : null}
    </Card>
  );
}

function DayMetric({ label, value, tone }: { label: string; value: React.ReactNode; tone?: string }) {
  return (
    <div className="flex h-full min-w-0 flex-col rounded-lg border bg-muted/20 px-2 py-2 @min-[270px]/overview:px-2.5">
      <div className="text-[10px] leading-tight text-muted-foreground">{label}</div>
      <div className={cn("mt-auto pt-0.5 text-base font-semibold tabular-nums @min-[270px]/overview:text-lg", tone)}>
        {value}
      </div>
    </div>
  );
}

function MatchedAssetLink({ asset }: { asset: RiskCalendarAsset }) {
  const target = assetTarget(asset);
  const location = assetLocation(asset);
  return (
    <Link
      href={`/function/assets?plane=external&ref=${asset.ref_id ?? asset.id}`}
      className="group flex min-w-0 items-start gap-2 rounded-md px-2 py-1.5 transition-colors hover:bg-muted/50"
    >
      {asset.status_code ? (
        <span
          className={cn(
            "mt-0.5 w-12 shrink-0 rounded border px-1 py-0.5 text-center font-mono text-[9px] tabular-nums",
            assetStatusTone(asset.status_code),
          )}
        >
          HTTP {asset.status_code}
        </span>
      ) : null}
      <div className="min-w-0 flex-1">
        <div className="break-all font-mono text-[10px] leading-snug text-foreground/90">{target}</div>
        {asset.page_title ? (
          <div
            className="mt-0.5 line-clamp-2 break-words text-[10px] leading-snug text-muted-foreground"
            title={asset.page_title}
          >
            {asset.page_title}
          </div>
        ) : null}
        {location ? (
          <div className="mt-0.5 break-all text-[9px] leading-snug text-muted-foreground/80">{location}</div>
        ) : null}
      </div>
      <ExternalLinkIcon className="mt-0.5 size-3 shrink-0 text-muted-foreground opacity-60 transition-opacity group-hover:opacity-100" />
    </Link>
  );
}

function MatchedEventAssets({ event }: { event: RiskCalendarEvent }) {
  const [assetsExpanded, setAssetsExpanded] = React.useState(false);
  const sortedAssets = [...event.assets].sort((left, right) => assetTarget(left).localeCompare(assetTarget(right)));
  if (!sortedAssets.length) return null;

  const previewAssets = sortedAssets.slice(0, 4);
  if (assetsExpanded) {
    return (
      <div className="mt-1 rounded-md border bg-muted/15">
        <div className="flex items-center justify-between gap-2 border-b px-2 py-1.5">
          <span className="inline-flex min-w-0 items-center gap-1 text-[10px] font-medium">
            <ServerIcon className="size-3 shrink-0" />
            <span className="truncate">{t("Affected assets")}</span>
            <span className="rounded bg-muted px-1 text-[9px] tabular-nums text-muted-foreground">
              {sortedAssets.length}
            </span>
          </span>
          <button
            type="button"
            aria-expanded="true"
            onClick={() => setAssetsExpanded(false)}
            className="inline-flex shrink-0 items-center gap-0.5 rounded px-1 py-0.5 text-[9px] text-primary hover:bg-primary/10"
          >
            <ChevronUpIcon className="size-2.5" />
            {t("Show fewer assets")}
          </button>
        </div>
        <div className="max-h-72 overflow-y-auto overscroll-contain p-1">
          {sortedAssets.map((asset) => (
            <MatchedAssetLink key={asset.ref_id ?? `${event.cve_id}-${asset.id}`} asset={asset} />
          ))}
        </div>
      </div>
    );
  }

  return (
    <div className="mt-1 flex flex-wrap gap-1">
      {previewAssets.map((asset) => {
        const target = assetTarget(asset);
        return (
          <Link
            key={asset.ref_id ?? `${event.cve_id}-${asset.id}`}
            href={`/function/assets?plane=external&ref=${asset.ref_id ?? asset.id}`}
            title={target}
            className="max-w-56 truncate rounded border px-1.5 py-0.5 text-[9px] text-muted-foreground hover:text-primary"
          >
            {target}
          </Link>
        );
      })}
      {sortedAssets.length > previewAssets.length ? (
        <button
          type="button"
          aria-expanded="false"
          onClick={() => setAssetsExpanded(true)}
          className="inline-flex items-center gap-0.5 rounded border border-dashed px-1.5 py-0.5 text-[9px] text-primary hover:bg-primary/10"
        >
          <ChevronDownIcon className="size-2.5" />
          {t("View all {count} assets", { count: sortedAssets.length })}
        </button>
      ) : null}
    </div>
  );
}

function EventRow({ event }: { event: RiskCalendarEvent }) {
  const title = event.title || [event.vendor, event.product].filter(Boolean).join(" · ") || event.cve_id;
  let priorityTone = "";
  if (event.priority === "cisa_due_passed") {
    priorityTone = "border-rose-500/40 bg-rose-500/10 text-rose-500";
  } else if (event.priority === "cisa_due_within_7d") {
    priorityTone = "border-amber-500/40 bg-amber-500/10 text-amber-500";
  }
  return (
    <div className="flex gap-2 rounded-lg p-2 transition-colors hover:bg-muted/40">
      <span className={cn("w-0.5 shrink-0 rounded-full", severityBar(event.severity))} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
          <a
            href={`https://nvd.nist.gov/vuln/detail/${encodeURIComponent(event.cve_id)}`}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 font-mono hover:text-foreground"
          >
            {event.cve_id}
            <ExternalLinkIcon className="size-2.5" />
          </a>
          <Badge variant="outline" className="h-4 px-1 text-[9px]">
            {severityLabel(event.severity)}
          </Badge>
          {event.kind === "kev" ? (
            <Badge variant="destructive" className="h-4 px-1 text-[9px]">
              KEV
            </Badge>
          ) : null}
          {event.kev_due_at ? (
            <span className="text-amber-500">
              {t("CISA due reference: {date}", { date: shortDate(event.kev_due_at) })}
            </span>
          ) : null}
          {event.date_roles.map((role) => (
            <Badge key={role} variant="outline" className="h-4 px-1 text-[9px]">
              {dateRoleLabel(role)}
            </Badge>
          ))}
        </div>
        <div className="mt-0.5 line-clamp-2 break-words text-xs font-medium">{title}</div>
        <div className="mt-0.5 flex flex-wrap gap-x-2 gap-y-0.5 text-[10px] text-muted-foreground">
          {event.vendor ? (
            <span className="truncate">
              {event.vendor}
              {event.product ? ` · ${event.product}` : ""}
            </span>
          ) : null}
          {event.cvss > 0 ? <span>{t("CVSS {score}", { score: event.cvss.toFixed(1) })}</span> : null}
          {event.epss !== null ? (
            <span>{t("EPSS {percent}%", { percent: (event.epss * 100).toFixed(1) })}</span>
          ) : (
            <span>{t("EPSS not scored")}</span>
          )}
          {event.affected_assets > 0 ? (
            <span className="text-primary">{t("Affected {count} assets", { count: event.affected_assets })}</span>
          ) : null}
          <span className={cn("rounded border px-1", priorityTone)}>{priorityLabel(event.priority)}</span>
        </div>
        <MatchedEventAssets event={event} />
      </div>
    </div>
  );
}

function FindingRow({ finding }: { finding: RiskCalendarFinding }) {
  const asset = finding.assets[0];
  return (
    <Link
      href={`/function/findings/detail?id=${finding.id}`}
      className="group flex gap-2 rounded-lg p-2 transition-colors hover:bg-muted/40"
    >
      <span className={cn("w-0.5 shrink-0 rounded-full", severityBar(finding.severity))} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
          <span className="font-mono">#{finding.id}</span>
          <Badge variant="outline" className="h-4 px-1 text-[9px]">
            {severityLabel(finding.severity)}
          </Badge>
          {finding.vulnclass ? <span className="truncate">{finding.vulnclass}</span> : null}
        </div>
        <div className="mt-0.5 line-clamp-2 break-words text-xs font-medium">{finding.name}</div>
        <div className="mt-0.5 flex flex-wrap gap-x-2 text-[10px] text-muted-foreground">
          <span>{t("Internal finding")}</span>
          {asset ? <span className="truncate">{asset.name}</span> : null}
          {finding.assets.length > 1 ? <span>+{finding.assets.length - 1}</span> : null}
        </div>
        <AssetRefBadges refs={finding.asset_refs} max={3} className="mt-1" />
      </div>
    </Link>
  );
}

export default function RiskCalendarPage() {
  const companyId = useActiveCompanyID();
  const companyName = useCompanyStore((s) => s.companyName);
  const localToday = React.useMemo(() => localDateKey(new Date()), []);
  const [month, setMonth] = React.useState(() => localToday.slice(0, 7));
  const [day, setDay] = React.useState(localToday);
  const [data, setData] = React.useState<RiskCalendarResponse | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [loadingMore, setLoadingMore] = React.useState<"events" | "findings" | "">("");
  const [syncing, setSyncing] = React.useState(false);
  const [error, setError] = React.useState("");
  const [mode, setMode] = React.useState<"queue" | "calendar">("queue");
  const [inspectorTab, setInspectorTab] = React.useState<"external" | "internal" | "kev">("external");
  const requestSeq = React.useRef(0);
  const selectionTouched = React.useRef(false);
  const today = data?.today ?? localToday;

  const load = React.useCallback(async () => {
    const seq = ++requestSeq.current;
    try {
      const next = await api.riskCalendar(selectionTouched.current ? { month, day, companyId } : { companyId });
      if (seq !== requestSeq.current) return;
      if (!selectionTouched.current) {
        setMonth(next.month);
        setDay(next.day);
      }
      setData(next);
      setError("");
    } catch (err) {
      if (seq !== requestSeq.current) return;
      setError(err instanceof Error ? err.message : t("Failed to load the risk calendar"));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [month, day, companyId]);

  React.useEffect(() => {
    setLoading(true);
    void load();
    return setVisibleInterval(load, 60_000);
  }, [load]);

  const syncNow = async () => {
    setSyncing(true);
    try {
      const res = await api.syncRiskCalendar();
      toast.success(res.started ? t("Sync queued") : t("A sync is already running"));
      await load();
    } catch (err) {
      toast.error(t("Risk calendar sync failed"), {
        description: err instanceof Error ? err.message : undefined,
      });
    } finally {
      setSyncing(false);
    }
  };

  const chooseDate = (nextMonth: string, nextDay: string) => {
    selectionTouched.current = true;
    setMonth(nextMonth);
    setDay(nextDay);
  };

  const loadMoreEvents = async () => {
    if (!data || loadingMore) return;
    setLoadingMore("events");
    try {
      const next = await api.riskCalendar({
        month,
        day,
        companyId,
        eventOffset: data.events.length,
        eventLimit: data.event_limit,
      });
      setData((current) =>
        current
          ? {
              ...next,
              events: [...current.events, ...next.events],
              event_offset: current.event_offset,
              findings: current.findings,
              finding_total: current.finding_total,
              finding_offset: current.finding_offset,
              finding_limit: current.finding_limit,
              finding_has_more: current.finding_has_more,
            }
          : next,
      );
    } catch (err) {
      toast.error(t("Failed to load more risk events"), {
        description: err instanceof Error ? err.message : undefined,
      });
    } finally {
      setLoadingMore("");
    }
  };

  const loadMoreFindings = async () => {
    if (!data || loadingMore) return;
    setLoadingMore("findings");
    try {
      const next = await api.riskCalendar({
        month,
        day,
        companyId,
        findingOffset: data.findings.length,
        findingLimit: data.finding_limit,
      });
      setData((current) =>
        current
          ? {
              ...next,
              events: current.events,
              event_total: current.event_total,
              event_offset: current.event_offset,
              event_limit: current.event_limit,
              event_has_more: current.event_has_more,
              findings: [...current.findings, ...next.findings],
              finding_offset: current.finding_offset,
            }
          : next,
      );
    } catch (err) {
      toast.error(t("Failed to load more findings"), {
        description: err instanceof Error ? err.message : undefined,
      });
    } finally {
      setLoadingMore("");
    }
  };

  const days = data?.days ?? [];
  const byDate = React.useMemo(() => new Map(days.map((d) => [d.date, d])), [days]);
  const upcomingByDate = React.useMemo(() => new Map((data?.upcoming ?? []).map((u) => [u.date, u])), [data]);
  const upcomingTotal = (data?.upcoming ?? []).reduce((total, item) => total + item.kev, 0);
  const [year, monthNumber] = month.split("-").map(Number);
  const firstWeekday = (new Date(year, monthNumber - 1, 1).getDay() + 6) % 7; // Monday = 0
  const daysInMonth = new Date(year, monthNumber, 0).getDate();
  const cellCount = Math.ceil((firstWeekday + daysInMonth) / 7) * 7;
  const weekdays = React.useMemo(() => weekdayLabels(), []);

  const syncText = data?.sync.last_sync_at
    ? t("Last synced {time}", { time: formatShortDateTime(data.sync.last_sync_at) })
    : t("Never synced");
  const sourceHasSnapshot = (name: string) => {
    if (!data) return false;
    const source = data.sync.sources?.[name];
    return source ? Boolean(source.last_sync_at) : Boolean(data.sync.last_sync_at);
  };
  const hasIntelSnapshot = sourceHasSnapshot("risk-intel-nvd") || sourceHasSnapshot("risk-intel-kev");
  const hasKEVSnapshot = sourceHasSnapshot("risk-intel-kev");
  const intelMetric = (value: number | undefined) => (data && hasIntelSnapshot && value !== undefined ? value : "—");
  const kevMetric = (value: number | undefined) => (data && hasKEVSnapshot && value !== undefined ? value : "—");
  const findingMetric = (value: number | undefined) => (data && value !== undefined ? value : "—");
  const sourceErrors = Object.entries(data?.sync.sources ?? {}).filter(([, source]) => source.status === "error");

  return (
    <div className="flex h-full min-h-0 w-full min-w-0 flex-col gap-4">
      <PageHeader
        title={t("External risk calendar")}
        description={t(
          "External vulnerability intel matched to external assets, plus internal findings. CISA due dates are external reference dates, not company SLAs.",
        )}
        actions={
          <>
            {companyName ? (
              <Badge variant="outline" className="h-7 gap-1.5 px-2.5 font-normal">
                <ShieldAlertIcon className="size-3.5" />
                {companyName}
              </Badge>
            ) : null}
            <RefreshButton onClick={() => void load()} busy={loading} />
            <Button variant="default" size="sm" onClick={() => void syncNow()} disabled={syncing}>
              <RadarIcon className={cn("size-3.5", syncing && "animate-pulse")} />
              {t("Sync now")}
            </Button>
          </>
        }
      />

      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
        <span className="inline-flex items-center gap-1.5">
          <CalendarDaysIcon className="size-3.5" />
          {syncText}
        </span>
        {data?.sync.last_error ? (
          <span className="max-w-full break-words text-amber-500">
            {t("Sync failed: {error}", { error: data.sync.last_error.slice(0, 240) })}
          </span>
        ) : null}
        {sourceErrors.length ? (
          <span className="text-amber-500">
            {t("Source issues: {sources}", { sources: sourceErrors.map(([name]) => name).join(", ") })}
          </span>
        ) : null}
        {data?.as_of ? (
          <span className="ml-auto">
            {t("As of {time} ({timezone})", { time: formatShortDateTime(data.as_of), timezone: data.timezone })}
          </span>
        ) : null}
      </div>

      <Tabs value={mode} onValueChange={(value) => setMode(value as typeof mode)}>
        <TabsList>
          <TabsTrigger value="queue" className="gap-1.5">
            <ShieldAlertIcon className="size-3.5" />
            {t("Triage queue")}
          </TabsTrigger>
          <TabsTrigger value="calendar" className="gap-1.5">
            <CalendarDaysIcon className="size-3.5" />
            {t("Calendar view")}
          </TabsTrigger>
        </TabsList>
      </Tabs>

      {mode === "queue" ? (
        <RiskQueuePanel companyId={companyId} />
      ) : (
        <>
          {error ? <Card className="border-rose-500/30 bg-rose-500/5 p-3 text-xs text-rose-500">{error}</Card> : null}

          <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
            <KpiCard
              label={t("Selected day intel")}
              value={intelMetric(data?.totals.intel)}
              sub={t("External intelligence activity")}
              icon={RadarIcon}
            />
            <KpiCard
              label={t("CISA due date passed")}
              value={kevMetric(data?.cisa_due_passed.count)}
              sub={
                data && hasKEVSnapshot
                  ? t("Matched external assets: {count}", { count: data.cisa_due_passed.affected_assets })
                  : "—"
              }
              icon={ServerIcon}
              tone="text-rose-500"
            />
            <KpiCard
              label={t("CISA due within {days} days", { days: data?.due_soon_days ?? 7 })}
              value={kevMetric(data?.cisa_due_in_7d.count)}
              sub={
                data && hasKEVSnapshot
                  ? t("Matched external assets: {count}", { count: data.cisa_due_in_7d.affected_assets })
                  : "—"
              }
              icon={ShieldAlertIcon}
              tone="text-amber-500"
            />
            <KpiCard
              label={t("New findings")}
              value={findingMetric(data?.totals.findings)}
              sub={t("Internal findings on the selected day")}
              icon={BugIcon}
              tone="text-emerald-500"
            />
          </div>

          <div className="grid min-h-0 flex-1 grid-cols-1 gap-3 xl:auto-rows-fr xl:grid-cols-4">
            <Card className="@container/calendar flex min-h-[420px] flex-col p-0 xl:col-span-3">
              <div className="flex flex-wrap items-center gap-2 border-b px-4 py-3">
                <div className="min-w-0">
                  <div className="text-sm font-semibold @min-[1500px]/calendar:text-base">{monthTitle(month)}</div>
                  <div className="mt-0.5 text-[11px] text-muted-foreground @min-[1000px]/calendar:text-xs">
                    {t("{count} days", { count: daysInMonth })}
                  </div>
                </div>
                <div className="ml-auto flex items-center gap-1">
                  <Button
                    variant="outline"
                    size="icon-sm"
                    aria-label={t("Previous month")}
                    onClick={() => {
                      const next = shiftMonth(month, -1);
                      chooseDate(next, `${next}-01`);
                    }}
                  >
                    <ChevronLeftIcon className="size-4" />
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      chooseDate(today.slice(0, 7), today);
                    }}
                  >
                    {t("Today")}
                  </Button>
                  <Button
                    variant="outline"
                    size="icon-sm"
                    aria-label={t("Next month")}
                    onClick={() => {
                      const next = shiftMonth(month, 1);
                      chooseDate(next, `${next}-01`);
                    }}
                  >
                    <ChevronRightIcon className="size-4" />
                  </Button>
                </div>
              </div>

              <div className="min-h-0 flex-1 overflow-auto">
                <div className="flex min-h-full min-w-[640px] flex-col">
                  <div className="grid shrink-0 grid-cols-7 border-b bg-muted/20 text-[11px] font-medium text-muted-foreground @min-[1000px]/calendar:text-xs @min-[1500px]/calendar:text-[13px]">
                    {weekdays.map((label) => (
                      <div key={label} className="px-2.5 py-2 @min-[1500px]/calendar:px-3">
                        {label}
                      </div>
                    ))}
                  </div>
                  <div className="grid flex-1 auto-rows-[minmax(96px,1fr)] grid-cols-7 @min-[1500px]/calendar:auto-rows-[minmax(112px,1fr)]">
                    {Array.from({ length: cellCount }, (_, index) => {
                      const dayNumber = index - firstWeekday + 1;
                      if (dayNumber < 1 || dayNumber > daysInMonth) {
                        return (
                          <div
                            key={`pad-${index}`}
                            className="min-h-[96px] border-l border-t bg-muted/5 @min-[1500px]/calendar:min-h-[112px]"
                          />
                        );
                      }
                      const key = `${month}-${pad(dayNumber)}`;
                      const row = byDate.get(key);
                      const due = upcomingByDate.get(key);
                      const selected = key === day;
                      const isToday = key === today;
                      const future = key > today;
                      return (
                        <button
                          key={key}
                          type="button"
                          onClick={() => chooseDate(month, key)}
                          className={cn(
                            "relative flex min-h-[96px] flex-col border-l border-t p-2 text-left transition-colors hover:bg-muted/30 @min-[1000px]/calendar:p-2.5 @min-[1500px]/calendar:min-h-[112px] @min-[1500px]/calendar:p-3",
                            row?.affected && "bg-primary/[0.04]",
                            future && !row?.findings && "text-muted-foreground",
                            selected && "bg-primary/10 ring-2 ring-inset ring-primary/60",
                            !selected && isToday && "ring-1 ring-inset ring-primary/35",
                          )}
                        >
                          <div className="flex items-center gap-1">
                            <span className="text-xs font-semibold tabular-nums @min-[1000px]/calendar:text-[13px] @min-[1500px]/calendar:text-sm">
                              {dayNumber}
                            </span>
                            {row?.kev ? (
                              <span
                                className="ml-auto size-2 rounded-full bg-rose-500 @min-[1500px]/calendar:size-2.5"
                                title="KEV"
                              />
                            ) : null}
                          </div>
                          {row?.intel ? (
                            <span className="mt-0.5 text-[11px] tabular-nums text-muted-foreground @min-[1000px]/calendar:text-xs @min-[1500px]/calendar:text-[13px]">
                              {row.intel}
                            </span>
                          ) : null}
                          {due ? (
                            <span className="mt-1 w-fit rounded border border-amber-500/30 bg-amber-500/10 px-1.5 text-[10px] leading-4 text-amber-500 @min-[1000px]/calendar:text-[11px] @min-[1500px]/calendar:text-xs">
                              {t("KEV")} {due.kev}
                            </span>
                          ) : null}
                          <div className="mt-auto flex items-end justify-between gap-1 pt-1">
                            <span
                              className={cn(
                                "text-[11px] tabular-nums @min-[1000px]/calendar:text-xs @min-[1500px]/calendar:text-[13px]",
                                row?.affected ? "font-medium text-primary" : "text-muted-foreground/60",
                              )}
                            >
                              {row?.affected ? `${t("Assets")} ${row.affected}` : ""}
                            </span>
                            {row?.findings ? (
                              <span className="inline-flex items-center gap-0.5 text-[11px] text-emerald-500 @min-[1000px]/calendar:text-xs @min-[1500px]/calendar:text-[13px]">
                                <BugIcon className="size-3 @min-[1500px]/calendar:size-3.5" />
                                {row.findings}
                              </span>
                            ) : null}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t px-4 py-2 text-[11px] text-muted-foreground @min-[1000px]/calendar:text-xs @min-[1500px]/calendar:text-[13px]">
                <span className="inline-flex items-center gap-1.5">
                  <span className="size-2.5 rounded-sm bg-primary/20 @min-[1500px]/calendar:size-3" />
                  {t("External intel")}
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <span className="size-2 rounded-full bg-rose-500 @min-[1500px]/calendar:size-2.5" />
                  {t("KEV")}
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <BugIcon className="size-3.5 text-emerald-500 @min-[1500px]/calendar:size-4" />
                  {t("Internal finding")}
                </span>
                <span className="ml-auto">{t("Click a day to inspect its events")}</span>
              </div>
            </Card>

            <Card className="@container/overview flex min-h-[420px] flex-col overflow-hidden p-0 xl:col-span-1">
              <div className="border-b px-3 py-3 @min-[300px]/overview:px-4">
                <div className="flex min-w-0 items-center gap-2">
                  <span className="rounded-md bg-primary/10 p-1.5 text-primary">
                    <CalendarDaysIcon className="size-3.5" />
                  </span>
                  <div className="min-w-0">
                    <div className="truncate text-sm font-semibold">{day}</div>
                    <div className="text-[10px] text-muted-foreground">{monthTitle(month)}</div>
                  </div>
                  <Badge variant="outline" className="ml-auto shrink-0 text-[10px]">
                    {t("Risk overview")}
                  </Badge>
                </div>
                <div className="mt-3 grid grid-cols-3 gap-1.5 @min-[270px]/overview:gap-2">
                  <DayMetric label={t("External intel")} value={intelMetric(data?.event_total)} />
                  <DayMetric
                    label={t("Affected assets")}
                    value={intelMetric(data?.totals.affected)}
                    tone="text-primary"
                  />
                  <DayMetric label={t("Findings")} value={findingMetric(data?.finding_total)} tone="text-emerald-500" />
                </div>
              </div>

              <Tabs
                value={inspectorTab}
                onValueChange={(value) => setInspectorTab(value as typeof inspectorTab)}
                className="flex min-h-0 flex-1 flex-col gap-0"
              >
                <div className="border-b p-2">
                  <TabsList className="grid w-full grid-cols-3">
                    <TabsTrigger
                      value="external"
                      title={t("External intel")}
                      aria-label={`${t("External intel")} ${intelMetric(data?.event_total)}`}
                      className="min-w-0 gap-1 px-1 text-[11px] @min-[300px]/overview:px-1.5 @min-[450px]/overview:gap-1.5 @min-[450px]/overview:px-2 @min-[450px]/overview:text-xs"
                    >
                      <RadarIcon className="hidden size-3.5 @max-[299px]/overview:block @min-[450px]/overview:block" />
                      <span className="hidden truncate @min-[300px]/overview:inline">{t("External intel")}</span>
                      <Badge variant="secondary" className="h-4 shrink-0 px-1 text-[9px] tabular-nums">
                        {intelMetric(data?.event_total)}
                      </Badge>
                    </TabsTrigger>
                    <TabsTrigger
                      value="internal"
                      title={t("Findings")}
                      aria-label={`${t("Findings")} ${findingMetric(data?.finding_total)}`}
                      className="min-w-0 gap-1 px-1 text-[11px] @min-[300px]/overview:px-1.5 @min-[450px]/overview:gap-1.5 @min-[450px]/overview:px-2 @min-[450px]/overview:text-xs"
                    >
                      <BugIcon className="hidden size-3.5 @max-[299px]/overview:block @min-[450px]/overview:block" />
                      <span className="hidden truncate @min-[300px]/overview:inline">{t("Findings")}</span>
                      <Badge variant="secondary" className="h-4 shrink-0 px-1 text-[9px] tabular-nums">
                        {findingMetric(data?.finding_total)}
                      </Badge>
                    </TabsTrigger>
                    <TabsTrigger
                      value="kev"
                      title={t("KEV")}
                      aria-label={`${t("KEV")} ${data && hasKEVSnapshot ? upcomingTotal : "—"}`}
                      className="min-w-0 gap-1 px-1 text-[11px] @min-[300px]/overview:px-1.5 @min-[450px]/overview:gap-1.5 @min-[450px]/overview:px-2 @min-[450px]/overview:text-xs"
                    >
                      <ShieldAlertIcon className="hidden size-3.5 text-rose-500 @max-[299px]/overview:block @min-[450px]/overview:block" />
                      <span>{t("KEV")}</span>
                      <Badge variant="secondary" className="h-4 shrink-0 px-1 text-[9px] tabular-nums">
                        {data && hasKEVSnapshot ? upcomingTotal : "—"}
                      </Badge>
                    </TabsTrigger>
                  </TabsList>
                </div>

                <TabsContent
                  value="external"
                  className="m-0 min-h-0 flex-1 space-y-2 overflow-y-auto overscroll-contain p-2"
                >
                  {loading && !data ? (
                    <div className="space-y-2 p-2">
                      <Skeleton className="h-12 w-full" />
                      <Skeleton className="h-12 w-full" />
                      <Skeleton className="h-12 w-full" />
                      <span className="sr-only">{t("Loading risk calendar")}</span>
                    </div>
                  ) : (
                    <>
                      {data?.events.length ? (
                        data.events.map((event) => <EventRow key={event.cve_id} event={event} />)
                      ) : (
                        <div className="px-2 py-6 text-center text-[11px] text-muted-foreground">
                          {t("No intel events for this day")}
                        </div>
                      )}
                      {!data?.events.length && !hasIntelSnapshot ? (
                        <div className="rounded-lg border border-dashed p-3 text-center text-[10px] text-muted-foreground">
                          {t("No intel data yet. The first sync runs automatically after startup.")}
                        </div>
                      ) : null}
                      {data?.event_has_more ? (
                        <Button
                          variant="outline"
                          size="sm"
                          className="w-full"
                          disabled={loadingMore === "events"}
                          onClick={() => void loadMoreEvents()}
                        >
                          {t("Load more events ({shown} of {total})", {
                            shown: data.events.length,
                            total: data.event_total,
                          })}
                        </Button>
                      ) : null}
                    </>
                  )}
                </TabsContent>

                <TabsContent
                  value="internal"
                  className="m-0 min-h-0 flex-1 space-y-2 overflow-y-auto overscroll-contain p-2"
                >
                  {loading && !data ? (
                    <div className="space-y-2 p-2">
                      <Skeleton className="h-12 w-full" />
                      <Skeleton className="h-12 w-full" />
                    </div>
                  ) : (
                    <>
                      {data?.findings.length ? (
                        data.findings.map((finding) => <FindingRow key={finding.id} finding={finding} />)
                      ) : (
                        <div className="px-2 py-6 text-center text-[11px] text-muted-foreground">
                          {t("No findings for this day")}
                        </div>
                      )}
                      {data?.finding_has_more ? (
                        <Button
                          variant="outline"
                          size="sm"
                          className="w-full"
                          disabled={loadingMore === "findings"}
                          onClick={() => void loadMoreFindings()}
                        >
                          {t("Load more findings ({shown} of {total})", {
                            shown: data.findings.length,
                            total: data.finding_total,
                          })}
                        </Button>
                      ) : null}
                    </>
                  )}
                </TabsContent>

                <TabsContent value="kev" className="m-0 min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
                  <div className="px-2 pb-1 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
                    {t("Upcoming CISA due references")}
                  </div>
                  {!hasKEVSnapshot ? (
                    <div className="px-2 py-6 text-center text-[11px] text-muted-foreground">
                      {t("CISA KEV data has not synced yet")}
                    </div>
                  ) : null}
                  {hasKEVSnapshot && data?.upcoming.length
                    ? data.upcoming.map((item) => (
                        <div
                          key={item.date}
                          className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-[11px] hover:bg-muted/40"
                        >
                          <span className="font-mono text-[10px] text-amber-500">{shortDate(item.date)}</span>
                          <span className="text-muted-foreground">{t("{count} KEV", { count: item.kev })}</span>
                          <span className="ml-auto text-[10px] text-muted-foreground">
                            {t("Affected {count} assets", { count: item.affected })}
                          </span>
                        </div>
                      ))
                    : null}
                  {hasKEVSnapshot && !data?.upcoming.length ? (
                    <div className="px-2 py-6 text-center text-[11px] text-muted-foreground">
                      {t("No CISA due references in the next 14 days")}
                    </div>
                  ) : null}
                </TabsContent>
              </Tabs>
            </Card>
          </div>
        </>
      )}
    </div>
  );
}
