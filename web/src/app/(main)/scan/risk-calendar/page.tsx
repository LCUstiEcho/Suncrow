"use client";

import * as React from "react";

import Link from "next/link";

import {
  BugIcon,
  CalendarDaysIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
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
import type { RiskCalendarDay, RiskCalendarEvent, RiskCalendarFinding, RiskCalendarResponse } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useActiveCompanyID, useCompanyStore } from "@/stores/company/company-store";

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
    <div className="min-w-0 rounded-lg border bg-muted/20 px-2.5 py-2">
      <div className="truncate text-[10px] text-muted-foreground">{label}</div>
      <div className={cn("mt-0.5 text-lg font-semibold tabular-nums", tone)}>{value}</div>
    </div>
  );
}

function EventRow({ event }: { event: RiskCalendarEvent }) {
  const title = event.title || [event.vendor, event.product].filter(Boolean).join(" · ") || event.cve_id;
  return (
    <a
      href={`https://nvd.nist.gov/vuln/detail/${encodeURIComponent(event.cve_id)}`}
      target="_blank"
      rel="noreferrer"
      className="group flex gap-2 rounded-lg p-2 transition-colors hover:bg-muted/40"
    >
      <span className={cn("w-0.5 shrink-0 rounded-full", severityBar(event.severity))} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
          <span className="font-mono">{event.cve_id}</span>
          <Badge variant="outline" className="h-4 px-1 text-[9px]">
            {severityLabel(event.severity)}
          </Badge>
          {event.kind === "kev" ? (
            <Badge variant="destructive" className="h-4 px-1 text-[9px]">
              KEV
            </Badge>
          ) : null}
          {event.kev_due_at ? (
            <span className="text-amber-500">{t("KEV due {date}", { date: shortDate(event.kev_due_at) })}</span>
          ) : null}
        </div>
        <div className="mt-0.5 truncate text-xs font-medium">{title}</div>
        <div className="mt-0.5 flex flex-wrap gap-x-2 gap-y-0.5 text-[10px] text-muted-foreground">
          {event.vendor ? (
            <span className="truncate">
              {event.vendor}
              {event.product ? ` · ${event.product}` : ""}
            </span>
          ) : null}
          {event.cvss > 0 ? <span>{t("CVSS {score}", { score: event.cvss.toFixed(1) })}</span> : null}
          {event.epss > 0 ? <span>{t("EPSS {percent}%", { percent: (event.epss * 100).toFixed(1) })}</span> : null}
          {event.affected_assets > 0 ? (
            <span className="text-primary">{t("Affected {count} assets", { count: event.affected_assets })}</span>
          ) : null}
        </div>
      </div>
      <ExternalLinkIcon className="mt-1 size-3 shrink-0 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100" />
    </a>
  );
}

function FindingRow({ finding }: { finding: RiskCalendarFinding }) {
  const asset = finding.assets[0];
  return (
    <Link href="/function/findings" className="group flex gap-2 rounded-lg p-2 transition-colors hover:bg-muted/40">
      <span className={cn("w-0.5 shrink-0 rounded-full", severityBar(finding.severity))} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
          <span className="font-mono">#{finding.id}</span>
          <Badge variant="outline" className="h-4 px-1 text-[9px]">
            {severityLabel(finding.severity)}
          </Badge>
          {finding.vulnclass ? <span className="truncate">{finding.vulnclass}</span> : null}
        </div>
        <div className="mt-0.5 truncate text-xs font-medium">{finding.name}</div>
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
  const today = React.useMemo(() => localDateKey(new Date()), []);
  const [month, setMonth] = React.useState(() => today.slice(0, 7));
  const [day, setDay] = React.useState(today);
  const [data, setData] = React.useState<RiskCalendarResponse | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [syncing, setSyncing] = React.useState(false);
  const [error, setError] = React.useState("");
  const [inspectorTab, setInspectorTab] = React.useState<"external" | "internal" | "kev">("external");
  const requestSeq = React.useRef(0);

  const load = React.useCallback(async () => {
    const seq = ++requestSeq.current;
    try {
      const next = await api.riskCalendar({ month, day, companyId });
      if (seq !== requestSeq.current) return;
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

  const days = data?.days ?? [];
  const byDate = React.useMemo(() => new Map(days.map((d) => [d.date, d])), [days]);
  const upcomingByDate = React.useMemo(() => new Map((data?.upcoming ?? []).map((u) => [u.date, u])), [data]);
  const maxIntel = Math.max(1, ...days.map((d) => d.intel));
  const [year, monthNumber] = month.split("-").map(Number);
  const firstWeekday = (new Date(year, monthNumber - 1, 1).getDay() + 6) % 7; // Monday = 0
  const daysInMonth = new Date(year, monthNumber, 0).getDate();
  const cellCount = Math.ceil((firstWeekday + daysInMonth) / 7) * 7;
  const weekdays = React.useMemo(() => weekdayLabels(), []);

  const heat = (row: RiskCalendarDay | undefined): string => {
    if (!row || row.intel <= 0) return "";
    const ratio = row.intel / maxIntel;
    if (ratio > 0.75) return "bg-primary/[0.16]";
    if (ratio > 0.5) return "bg-primary/[0.11]";
    if (ratio > 0.25) return "bg-primary/[0.07]";
    return "bg-primary/[0.04]";
  };

  const syncText = data?.sync.last_sync_at
    ? t("Last synced {time}", { time: formatShortDateTime(data.sync.last_sync_at) })
    : t("Never synced");

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <PageHeader
        title={t("Risk")}
        description={t("External vulnerability intel and internal findings, aggregated by day for your assets.")}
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
      </div>

      {error ? <Card className="border-rose-500/30 bg-rose-500/5 p-3 text-xs text-rose-500">{error}</Card> : null}

      <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
        <KpiCard label={t("Today's intel")} value={data?.totals.intel ?? 0} sub={monthTitle(month)} icon={RadarIcon} />
        <KpiCard
          label={t("Affected assets")}
          value={data?.totals.affected ?? 0}
          sub={t("External intel")}
          icon={ServerIcon}
          tone="text-primary"
        />
        <KpiCard
          label={t("New KEV")}
          value={data?.totals.kev ?? 0}
          sub={data?.upcoming[0] ? t("KEV due {date}", { date: shortDate(data.upcoming[0].date) }) : "—"}
          icon={ShieldAlertIcon}
          tone="text-rose-500"
        />
        <KpiCard
          label={t("New findings")}
          value={data?.totals.findings ?? 0}
          sub={t("Internal finding")}
          icon={BugIcon}
          tone="text-emerald-500"
        />
      </div>

      <div className="grid min-h-0 flex-1 grid-cols-1 gap-3 xl:auto-rows-fr xl:grid-cols-[minmax(0,1.6fr)_minmax(360px,1fr)]">
        <Card className="flex min-h-0 flex-col p-0">
          <div className="flex flex-wrap items-center gap-2 border-b px-4 py-3">
            <div className="min-w-0">
              <div className="text-sm font-semibold">{monthTitle(month)}</div>
              <div className="mt-0.5 text-[10px] text-muted-foreground">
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
                  setMonth(next);
                  setDay(`${next}-01`);
                }}
              >
                <ChevronLeftIcon className="size-4" />
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  setMonth(today.slice(0, 7));
                  setDay(today);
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
                  setMonth(next);
                  setDay(`${next}-01`);
                }}
              >
                <ChevronRightIcon className="size-4" />
              </Button>
            </div>
          </div>

          <div className="min-h-0 flex-1 overflow-auto">
            <div className="flex h-full min-w-[640px] flex-col">
              <div className="grid shrink-0 grid-cols-7 border-b bg-muted/20 text-[10px] font-medium text-muted-foreground">
                {weekdays.map((label) => (
                  <div key={label} className="px-2 py-1.5">
                    {label}
                  </div>
                ))}
              </div>
              <div className="grid min-h-0 flex-1 auto-rows-fr grid-cols-7">
                {Array.from({ length: cellCount }, (_, index) => {
                  const dayNumber = index - firstWeekday + 1;
                  if (dayNumber < 1 || dayNumber > daysInMonth) {
                    return <div key={`pad-${index}`} className="min-h-[86px] border-l border-t bg-muted/5" />;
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
                      onClick={() => setDay(key)}
                      className={cn(
                        "relative flex min-h-[86px] flex-col border-l border-t p-1.5 text-left transition-colors hover:bg-muted/30",
                        heat(row),
                        future && !row?.findings && "text-muted-foreground",
                        selected && "ring-2 ring-inset ring-primary/60",
                        !selected && isToday && "ring-1 ring-inset ring-primary/35",
                      )}
                    >
                      <div className="flex items-center gap-1">
                        <span className="text-[11px] font-medium tabular-nums">{dayNumber}</span>
                        {row?.kev ? <span className="ml-auto size-1.5 rounded-full bg-rose-500" title="KEV" /> : null}
                      </div>
                      {row?.intel ? (
                        <span className="mt-0.5 text-[9px] tabular-nums text-muted-foreground">{row.intel}</span>
                      ) : null}
                      {due ? (
                        <span className="mt-1 w-fit rounded border border-amber-500/30 bg-amber-500/10 px-1 text-[9px] text-amber-500">
                          {t("KEV")} {due.kev}
                        </span>
                      ) : null}
                      <div className="mt-auto flex items-end justify-between gap-1 pt-1">
                        <span
                          className={cn(
                            "text-[9px] tabular-nums",
                            row?.affected ? "font-medium text-primary" : "text-muted-foreground/60",
                          )}
                        >
                          {row?.affected ? `${t("Assets")} ${row.affected}` : ""}
                        </span>
                        {row?.findings ? (
                          <span className="inline-flex items-center gap-0.5 text-[9px] text-emerald-500">
                            <BugIcon className="size-2.5" />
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
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t px-4 py-2 text-[10px] text-muted-foreground">
            <span className="inline-flex items-center gap-1.5">
              <span className="size-2 rounded-sm bg-primary/20" />
              {t("External intel")}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="size-1.5 rounded-full bg-rose-500" />
              {t("KEV")}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <BugIcon className="size-3 text-emerald-500" />
              {t("Internal finding")}
            </span>
            <span className="ml-auto">{t("Click a day to inspect its events")}</span>
          </div>
        </Card>

        <Card className="flex min-h-[420px] flex-col overflow-hidden p-0">
          <div className="border-b px-4 py-3">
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
            <div className="mt-3 grid grid-cols-3 gap-2">
              <DayMetric label={t("External intel")} value={data?.events.length ?? 0} />
              <DayMetric label={t("Affected assets")} value={data?.totals.affected ?? 0} tone="text-primary" />
              <DayMetric label={t("Findings")} value={data?.findings.length ?? 0} tone="text-emerald-500" />
            </div>
          </div>

          <Tabs
            value={inspectorTab}
            onValueChange={(value) => setInspectorTab(value as typeof inspectorTab)}
            className="flex min-h-0 flex-1 flex-col gap-0"
          >
            <div className="border-b p-2">
              <TabsList className="grid w-full grid-cols-3">
                <TabsTrigger value="external" className="min-w-0 gap-1 px-2 text-xs">
                  <RadarIcon className="size-3.5" />
                  <span className="truncate">{t("External intel")}</span>
                  <Badge variant="secondary" className="h-4 shrink-0 px-1 text-[9px] tabular-nums">
                    {data?.events.length ?? 0}
                  </Badge>
                </TabsTrigger>
                <TabsTrigger value="internal" className="min-w-0 gap-1 px-2 text-xs">
                  <BugIcon className="size-3.5" />
                  <span className="truncate">{t("Findings")}</span>
                  <Badge variant="secondary" className="h-4 shrink-0 px-1 text-[9px] tabular-nums">
                    {data?.findings.length ?? 0}
                  </Badge>
                </TabsTrigger>
                <TabsTrigger value="kev" className="min-w-0 gap-1 px-2 text-xs">
                  <ShieldAlertIcon className="size-3.5 text-rose-500" />
                  <span>{t("KEV")}</span>
                  <Badge variant="secondary" className="h-4 shrink-0 px-1 text-[9px] tabular-nums">
                    {data?.upcoming.length ?? 0}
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
                  {!data?.events.length && !data?.sync.last_sync_at ? (
                    <div className="rounded-lg border border-dashed p-3 text-center text-[10px] text-muted-foreground">
                      {t("No intel data yet. The first sync runs automatically after startup.")}
                    </div>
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
              ) : data?.findings.length ? (
                data.findings.map((finding) => <FindingRow key={finding.id} finding={finding} />)
              ) : (
                <div className="px-2 py-6 text-center text-[11px] text-muted-foreground">
                  {t("No findings for this day")}
                </div>
              )}
            </TabsContent>

            <TabsContent value="kev" className="m-0 min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
              <div className="px-2 pb-1 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
                {t("Upcoming KEV deadlines")}
              </div>
              {data?.upcoming.length ? (
                data.upcoming.map((item) => (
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
              ) : (
                <div className="px-2 py-6 text-center text-[11px] text-muted-foreground">
                  {t("No KEV deadlines in the next 14 days")}
                </div>
              )}
            </TabsContent>
          </Tabs>
        </Card>
      </div>
    </div>
  );
}
