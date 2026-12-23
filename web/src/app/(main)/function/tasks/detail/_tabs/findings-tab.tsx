"use client";

import * as React from "react";

import Link from "next/link";

import { ArrowUpRightIcon, ChevronRightIcon } from "lucide-react";
import { toast } from "sonner";

import { AssetRefBadges } from "@/components/asset-ref-badges";
import { StatusBadge } from "@/components/status-badge";
import { StatusSelectItem } from "@/components/status-select-item";
import { TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Select, SelectContent, SelectGroup, SelectTrigger } from "@/components/ui/select";
import { SortableHead } from "@/components/ui/sortable-head";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import { useStoredSortPreference } from "@/lib/sort-preference";
import { statusMeta } from "@/lib/status";
import type { Finding, FindingStatus } from "@/lib/types";
import { cn } from "@/lib/utils";

type FindingSortField = "time";

const FINDING_SORT_FIELDS: readonly FindingSortField[] = ["time"];
const FINDING_SORT_PREFERENCE_KEY = "suncrow_task_findings_sort";

function findingLabel(finding: Finding): string {
  if (finding.name?.trim()) return finding.name;
  if (finding.vulnclass?.trim()) return finding.vulnclass;
  return t("Uncategorized");
}

const FINDING_STATUSES: FindingStatus[] = [
  "pending",
  "in_progress",
  "confirmed",
  "resolved",
  "fixed",
  "false_positive",
  "ignored",
  "duplicate",
  "risk_accepted",
];

// Hidden cells do not occupy table columns. Keep the expandable evidence row's
// span in sync so opening a row cannot create empty columns.
const FINDING_WIDE_COLUMN_QUERY = "(min-width: 96rem)";
function subscribeFindingColumns(onChange: () => void) {
  const query = window.matchMedia(FINDING_WIDE_COLUMN_QUERY);
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}
function visibleFindingColumnCount() {
  return 7 + Number(window.matchMedia(FINDING_WIDE_COLUMN_QUERY).matches);
}
function serverFindingColumnCount() {
  return 8;
}

function Row({
  f,
  contextTaskId,
  onStatus,
  columnCount,
}: {
  f: Finding;
  contextTaskId: string;
  onStatus: (f: Finding, next: FindingStatus) => void;
  columnCount: number;
}) {
  const [open, setOpen] = React.useState(false);
  const panelId = React.useId();
  const label = findingLabel(f);
  const hasAssets = (f.assets?.length ?? 0) > 0 || (f.asset_refs?.some((ref) => ref.plane !== "external") ?? false);
  let detailsHref: string | null = null;
  if (f.finding_id) {
    const returnTo = encodeURIComponent(`/function/tasks/detail?id=${contextTaskId}&tab=findings`);
    detailsHref = f.inherited
      ? `/function/findings/detail?id=${f.finding_id}&context_task=${contextTaskId}&from_task=${contextTaskId}&return_to=${returnTo}`
      : `/function/findings/detail?id=${f.finding_id}&from_task=${contextTaskId}&return_to=${returnTo}`;
  }
  return (
    <>
      <TableRow className="cursor-pointer" onClick={() => setOpen((o) => !o)}>
        <TableCell className="w-10 px-1 py-3">
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={open ? t('Collapse "{name}"', { name: label }) : t('Expand "{name}"', { name: label })}
            aria-expanded={open}
            aria-controls={open ? panelId : undefined}
            onClick={(event) => {
              event.stopPropagation();
              setOpen((o) => !o);
            }}
          >
            <ChevronRightIcon className={cn("size-4 transition-transform", open && "rotate-90")} />
          </Button>
        </TableCell>
        <TableCell className="w-28 py-3">
          <StatusBadge domain="severity" value={f.severity} dot />
        </TableCell>
        <TableCell className="py-3">
          <div className="flex min-w-0 flex-col gap-1">
            <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
              <span className="min-w-0 max-w-full truncate font-medium" title={label}>
                {label}
              </span>
              {f.duplicate_of && f.finding_id && (
                <Badge variant="secondary" className="shrink-0">
                  {t("Duplicate of #{id}", { id: f.duplicate_of })}
                </Badge>
              )}
              {f.inherited && f.source_task_id && (
                <Badge variant="outline" className="shrink-0">
                  {t("Source #{id} · read-only", { id: f.source_task_id })}
                </Badge>
              )}
            </div>
            <span className="truncate text-xs text-muted-foreground" title={f.summary}>
              {f.summary}
            </span>
          </div>
        </TableCell>
        <TableCell className="w-32 py-3">
          <Badge
            variant="outline"
            className="h-auto min-w-0 max-w-full whitespace-normal py-0.5 text-left tabular-nums leading-snug"
          >
            {t("Traffic evidence {count}", { count: f.traffic_count ?? 0 })}
          </Badge>
        </TableCell>
        <TableCell className="hidden w-72 py-3 2xl:table-cell">
          {hasAssets ? (
            <div className="flex min-w-0 flex-wrap items-center gap-1">
              {f.assets?.slice(0, 2).map((a) => (
                <code
                  key={a.id}
                  className="max-w-[10rem] truncate rounded bg-muted px-1.5 py-0.5 font-mono text-xs"
                  title={`${a.type} · ${a.label}`}
                >
                  {a.label}
                </code>
              ))}
              {f.assets && f.assets.length > 2 && (
                <span className="text-xs text-muted-foreground">+{f.assets.length - 2}</span>
              )}
              <AssetRefBadges refs={f.asset_refs} max={2} />
            </div>
          ) : (
            <span className="text-muted-foreground text-xs">—</span>
          )}
        </TableCell>
        <TableCell className="w-32 py-3" onClick={(event) => event.stopPropagation()}>
          {f.finding_id && !f.inherited ? (
            <Select value={f.status} onValueChange={(v) => onStatus(f, v as FindingStatus)}>
              <SelectTrigger
                size="sm"
                className="h-7 w-fit shrink-0 justify-center border-none bg-transparent px-1 shadow-none hover:bg-transparent focus-visible:ring-0 dark:bg-transparent dark:hover:bg-transparent"
              >
                <StatusBadge domain="finding" value={f.status} dot />
              </SelectTrigger>
              <SelectContent position="popper" align="end" className="min-w-[8rem]">
                <SelectGroup>
                  {FINDING_STATUSES.map((st) => (
                    <StatusSelectItem key={st} value={st} tone={statusMeta("finding", st).tone}>
                      {statusMeta("finding", st).label}
                    </StatusSelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : (
            <StatusBadge domain="finding" value={f.status} dot />
          )}
        </TableCell>
        <TableCell className="w-44 py-3 text-muted-foreground text-xs tabular-nums">
          {new Date(f.ts).toLocaleString(intlLocale)}
        </TableCell>
        <TableCell className="w-24 py-3 text-right" onClick={(event) => event.stopPropagation()}>
          {detailsHref ? (
            <Link
              href={detailsHref}
              className="text-muted-foreground hover:text-primary inline-flex shrink-0 items-center gap-0.5 text-xs"
              title={t("View vulnerability details")}
            >
              {t("Details")}
              <ArrowUpRightIcon className="size-3" />
            </Link>
          ) : (
            <span className="text-muted-foreground text-xs">—</span>
          )}
        </TableCell>
      </TableRow>
      {open && (
        <TableRow className="hover:bg-transparent has-aria-expanded:bg-transparent">
          <TableCell colSpan={columnCount} className="whitespace-normal bg-muted/30 px-4 pb-4 pt-0">
            <div id={panelId} className="pl-7">
              <div className="mb-1 text-xs font-medium text-muted-foreground">{t("Evidence / PoC")}</div>
              <pre className="overflow-auto rounded-md border bg-background p-3 font-mono text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">
                {f.evidence}
              </pre>
            </div>
          </TableCell>
        </TableRow>
      )}
    </>
  );
}

export function FindingsTab({ taskId }: { taskId: string }) {
  const [findings, setFindings] = React.useState<Finding[]>([]);
  const listRef = React.useRef<HTMLDivElement>(null);
  const [sortPreference, setSortPreference] = useStoredSortPreference(
    FINDING_SORT_PREFERENCE_KEY,
    FINDING_SORT_FIELDS,
    "time",
    "desc",
  );

  React.useEffect(() => {
    let active = true;
    const load = () => {
      api
        .findings(taskId)
        .then((fs) => {
          if (active) setFindings(fs);
        })
        .catch(() => {
          // Keep the last successful snapshot during transient refresh failures.
        });
    };
    load();
    const stopPolling = setVisibleInterval(load, 3000);
    return () => {
      active = false;
      stopPolling();
    };
  }, [taskId]);

  const onStatus = React.useCallback(async (f: Finding, next: FindingStatus) => {
    if (f.inherited || !f.finding_id || next === f.status) return;
    const prev = f.status;
    setFindings((cur) => cur.map((x) => (x.id === f.id ? { ...x, status: next } : x)));
    try {
      await api.setFindingStatus(f.finding_id, next);
      toast.success(t('Marked as "{status}"', { status: statusMeta("finding", next).label }));
    } catch (e) {
      setFindings((cur) => cur.map((x) => (x.id === f.id ? { ...x, status: prev } : x)));
      toast.error(t("Update failed: {error}", { error: (e as Error).message }));
    }
  }, []);

  const items = findings
    .filter((f) => f.task_id === taskId || f.inherited)
    .sort((a, b) => {
      const compared = Date.parse(a.ts) - Date.parse(b.ts);
      if (compared !== 0) return sortPreference.direction === "asc" ? compared : -compared;
      return b.id.localeCompare(a.id, undefined, { numeric: true });
    });
  const pagination = useClientPagination(items, `${taskId}:${sortPreference.direction}`);
  const columnCount = React.useSyncExternalStore(
    subscribeFindingColumns,
    visibleFindingColumnCount,
    serverFindingColumnCount,
  );
  const scrollListToTop = () => listRef.current?.scrollTo({ top: 0 });

  return (
    <Card className="flex max-h-full min-h-0 flex-col gap-0 overflow-hidden py-0">
      <div
        ref={listRef}
        className="scrollbar-soft min-h-0 flex-1 overflow-auto [&>[data-slot=table-container]]:overflow-visible"
      >
        <Table className="min-w-[900px] table-fixed" aria-label={t("Vulnerabilities")}>
          <TableHeader className="sticky top-0 z-10 bg-card">
            <TableRow className="hover:bg-transparent">
              <TableHead className="w-10 px-1">
                <span className="sr-only">{t("Expand details")}</span>
              </TableHead>
              <TableHead className="w-28 whitespace-normal">{t("Severity")}</TableHead>
              <TableHead>{t("Vulnerability")}</TableHead>
              <TableHead className="w-32 whitespace-normal">{t("Traffic evidence")}</TableHead>
              <TableHead className="hidden w-72 whitespace-normal 2xl:table-cell">{t("Affected assets")}</TableHead>
              <TableHead className="w-32">{t("Status")}</TableHead>
              <SortableHead
                field="time"
                label={t("Discovery time")}
                activeField={sortPreference.field}
                direction={sortPreference.direction}
                onSort={() =>
                  setSortPreference((current) => ({
                    field: "time",
                    direction: current.direction === "asc" ? "desc" : "asc",
                  }))
                }
                className="w-44 whitespace-normal"
              />
              <TableHead className="w-24 text-right">{t("Details")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {pagination.pageItems.map((f) => (
              <Row key={f.id} f={f} contextTaskId={taskId} onStatus={onStatus} columnCount={columnCount} />
            ))}
            {items.length === 0 && (
              <TableRow className="hover:bg-transparent">
                <TableCell
                  colSpan={columnCount}
                  className="whitespace-normal px-4 py-12 text-center text-muted-foreground text-sm"
                >
                  {t("No confirmed findings yet for this task or its directly linked tasks.")}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </div>
      {items.length > 0 && (
        <TablePagination
          page={pagination.page}
          pageSize={pagination.pageSize}
          total={pagination.total}
          onPageChange={(nextPage) => {
            pagination.setPage(nextPage);
            scrollListToTop();
          }}
          onPageSizeChange={(nextPageSize) => {
            pagination.onPageSizeChange(nextPageSize);
            scrollListToTop();
          }}
        />
      )}
    </Card>
  );
}
