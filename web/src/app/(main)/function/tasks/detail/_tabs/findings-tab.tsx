"use client";

import * as React from "react";

import Link from "next/link";

import { ArrowDownIcon, ArrowUpIcon, ArrowUpRightIcon, ChevronRightIcon } from "lucide-react";
import { toast } from "sonner";

import { AssetRefBadges } from "@/components/asset-ref-badges";
import { StatusBadge } from "@/components/status-badge";
import { StatusSelectItem } from "@/components/status-select-item";
import { TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Select, SelectContent, SelectGroup, SelectTrigger } from "@/components/ui/select";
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

function Row({
  f,
  contextTaskId,
  onStatus,
}: {
  f: Finding;
  contextTaskId: string;
  onStatus: (f: Finding, next: FindingStatus) => void;
}) {
  const [open, setOpen] = React.useState(false);
  return (
    <div className="border-b last:border-b-0">
      <div className="flex w-full items-center gap-3 px-4 py-3 text-sm hover:bg-accent/40">
        <button
          type="button"
          onClick={() => setOpen((o) => !o)}
          className="flex min-w-0 flex-1 items-center gap-3 text-left"
        >
          <ChevronRightIcon
            className={cn("size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")}
          />
          <StatusBadge domain="severity" value={f.severity} dot />
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <div className="flex min-w-0 items-center gap-2">
              <span className="truncate font-medium">{findingLabel(f)}</span>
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
            <span className="truncate text-xs text-muted-foreground">{f.summary}</span>
          </div>
        </button>
        <Badge variant="outline">{t("Traffic evidence {count}", { count: f.traffic_count ?? 0 })}</Badge>
        {(f.assets?.length ?? 0) > 0 || f.asset_refs?.some((ref) => ref.plane !== "external") ? (
          <div className="hidden shrink-0 flex-wrap justify-end gap-1 sm:flex">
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
        ) : null}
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
        <span className="hidden shrink-0 text-xs text-muted-foreground md:block">
          {new Date(f.ts).toLocaleString(intlLocale)}
        </span>
        {f.finding_id && (
          <Link
            href={
              f.inherited
                ? `/function/findings/detail?id=${f.finding_id}&context_task=${contextTaskId}&from_task=${contextTaskId}&return_to=${encodeURIComponent(`/function/tasks/detail?id=${contextTaskId}&tab=findings`)}`
                : `/function/findings/detail?id=${f.finding_id}&from_task=${contextTaskId}&return_to=${encodeURIComponent(`/function/tasks/detail?id=${contextTaskId}&tab=findings`)}`
            }
            className="text-muted-foreground hover:text-primary inline-flex shrink-0 items-center gap-0.5 text-xs"
            title={t("View vulnerability details")}
          >
            {t("Details")}
            <ArrowUpRightIcon className="size-3" />
          </Link>
        )}
      </div>
      {open && (
        <div className="bg-muted/30 px-4 pb-4 pl-11">
          <div className="mb-1 text-xs font-medium text-muted-foreground">{t("Evidence / PoC")}</div>
          <pre className="overflow-auto rounded-md border bg-background p-3 font-mono text-xs whitespace-pre-wrap">
            {f.evidence}
          </pre>
        </div>
      )}
    </div>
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
  const scrollListToTop = () => listRef.current?.scrollTo({ top: 0 });

  return (
    <Card className="flex max-h-full min-h-0 flex-col gap-0 py-0">
      <div className="flex shrink-0 items-center border-b px-4 py-2 text-xs text-muted-foreground">
        <span className="min-w-0 flex-1">{t("Vulnerabilities")}</span>
        <button
          type="button"
          className="inline-flex items-center gap-1 outline-none focus-visible:underline"
          aria-label={
            sortPreference.direction === "asc"
              ? t("Discovery time currently ascending, click to toggle sort direction")
              : t("Discovery time currently descending, click to toggle sort direction")
          }
          onClick={() =>
            setSortPreference((current) => ({
              field: "time",
              direction: current.direction === "asc" ? "desc" : "asc",
            }))
          }
        >
          <span>{t("Discovery time")}</span>
          {sortPreference.direction === "asc" ? (
            <ArrowUpIcon className="size-3.5" />
          ) : (
            <ArrowDownIcon className="size-3.5" />
          )}
        </button>
      </div>
      <CardContent ref={listRef} className="scrollbar-soft min-h-0 flex-1 overflow-y-auto overscroll-contain px-0">
        {pagination.pageItems.map((f) => (
          <Row key={f.id} f={f} contextTaskId={taskId} onStatus={onStatus} />
        ))}
        {items.length === 0 && (
          <p className="px-4 py-8 text-center text-sm text-muted-foreground">
            {t("No confirmed findings yet for this task or its directly linked tasks.")}
          </p>
        )}
      </CardContent>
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
