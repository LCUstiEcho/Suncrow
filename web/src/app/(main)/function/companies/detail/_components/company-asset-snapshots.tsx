"use client";

import * as React from "react";

import { ArrowDownIcon, ArrowRightIcon, ArrowUpIcon, CameraIcon, DownloadIcon, HistoryIcon } from "lucide-react";
import { toast } from "sonner";

import { TablePagination } from "@/components/table-pagination";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type {
  CompanyAssetSnapshot,
  CompanyAssetSnapshotSummary,
  CompanySnapshotDiff,
  CompanySnapshotEntityChange,
} from "@/lib/types";
import { cn } from "@/lib/utils";

import { priorityBandLabel } from "../../../assets/_components/asset-priority-detail";

type DiffRow = {
  key: string;
  label: string;
  before: number | null;
  after: number | null;
  percent?: boolean;
};

type DiffGroup = {
  label: string;
  rows: DiffRow[];
};

function ratioPercent(ratio: number | null | undefined): number | null {
  if (ratio == null || Number.isNaN(ratio)) return null;
  return Math.round(ratio * 1000) / 10;
}

function relationTotal(summary: CompanyAssetSnapshotSummary): number {
  return summary.relations.reduce((sum, item) => sum + item.count, 0);
}

function buildDiffGroups(before: CompanyAssetSnapshotSummary, after: CompanyAssetSnapshotSummary): DiffGroup[] {
  const count = (key: string, label: string, pick: (summary: CompanyAssetSnapshotSummary) => number): DiffRow => ({
    key,
    label,
    before: pick(before),
    after: pick(after),
  });
  const percent = (
    key: string,
    label: string,
    pick: (summary: CompanyAssetSnapshotSummary) => number | null | undefined,
  ): DiffRow => ({
    key,
    label,
    before: ratioPercent(pick(before)),
    after: ratioPercent(pick(after)),
    percent: true,
  });
  return [
    {
      label: t("Asset scale"),
      rows: [
        count("planes-external", t("External"), (s) => s.planes.external),
        count("planes-intranet", t("Intranet"), (s) => s.planes.intranet),
        count("planes-cloud", t("Cloud"), (s) => s.planes.cloud),
        count("planes-total", t("Total"), (s) => s.planes.total),
      ],
    },
    {
      label: t("Rating distribution"),
      rows: [
        count("priority-scored", t("Scored"), (s) => s.priority.scored),
        count("priority-critical", priorityBandLabel("critical"), (s) => s.priority.bands.critical),
        count("priority-high", priorityBandLabel("high"), (s) => s.priority.bands.high),
        count("priority-normal", priorityBandLabel("normal"), (s) => s.priority.bands.normal),
        count("priority-low", priorityBandLabel("low"), (s) => s.priority.bands.low),
        count(
          "priority-insufficient",
          priorityBandLabel("insufficient_data"),
          (s) => s.priority.bands.insufficient_data,
        ),
        count("priority-unscored", t("Not scored yet"), (s) => s.priority.bands.unscored),
      ],
    },
    {
      label: t("Coverage"),
      rows: [
        count("gaps-external", t("External gaps"), (s) => s.coverage.external.gap_count),
        count("gaps-intranet", t("Intranet gaps"), (s) => s.coverage.intranet.gap_count),
        count("gaps-cloud", t("Cloud gaps"), (s) => s.coverage.cloud.gap_count),
        percent(
          "ratio-external-screenshot",
          t("External screenshot coverage"),
          (s) => s.coverage.external.screenshot_ratio,
        ),
        percent("ratio-external-http", t("External HTTP coverage"), (s) => s.coverage.external.http_ratio),
        percent("ratio-external-tls", t("External TLS coverage"), (s) => s.coverage.external.tls_ratio),
        percent(
          "ratio-intranet-screenshot",
          t("Intranet screenshot coverage"),
          (s) => s.coverage.intranet.screenshot_ratio,
        ),
        count("relations-total", t("Total relations"), relationTotal),
      ],
    },
    {
      label: t("Missing field top"),
      rows: [
        count("gaps-top-intranet", t("Intranet gap items"), (s) => s.missing_top.intranet.length),
        count("gaps-top-cloud", t("Cloud gap items"), (s) => s.missing_top.cloud.length),
      ],
    },
  ];
}

function DeltaCell({ before, after, percent }: { before: number | null; after: number | null; percent?: boolean }) {
  if (before == null || after == null) {
    return <span className="text-muted-foreground">—</span>;
  }
  const diff = Math.round((after - before) * 10) / 10;
  if (diff === 0) {
    return (
      <span className="inline-flex items-center justify-end gap-1 text-muted-foreground tabular-nums">
        <ArrowRightIcon className="size-3" />0
      </span>
    );
  }
  const up = diff > 0;
  return (
    <span
      className={cn(
        "inline-flex items-center justify-end gap-1 font-medium tabular-nums",
        up ? "text-sky-600 dark:text-sky-400" : "text-amber-600 dark:text-amber-400",
      )}
    >
      {up ? <ArrowUpIcon className="size-3" /> : <ArrowDownIcon className="size-3" />}
      {up ? "+" : "−"}
      {Math.abs(diff)}
      {percent ? " pp" : ""}
    </span>
  );
}

function SnapshotDiffTable({ before, after }: { before: CompanyAssetSnapshot; after: CompanyAssetSnapshot }) {
  const groups = buildDiffGroups(before.summary, after.summary);
  const format = (value: number | null, percent?: boolean) =>
    value == null ? "—" : `${value.toLocaleString()}${percent ? "%" : ""}`;
  return (
    <div className="scrollbar-soft max-h-96 overflow-auto rounded-lg border [&>[data-slot=table-container]]:overflow-visible">
      <Table className="text-xs">
        <TableHeader className="sticky top-0 z-10 bg-card [&_th]:h-auto [&_th]:px-3 [&_th]:py-2 text-muted-foreground">
          <TableRow className="hover:bg-transparent">
            <TableHead>{t("Metric")}</TableHead>
            <TableHead className="text-right">{t("Before")}</TableHead>
            <TableHead className="text-right">{t("After")}</TableHead>
            <TableHead className="text-right">{t("Change")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {groups.map((group) => (
            <React.Fragment key={group.label}>
              <TableRow className="bg-muted/20 hover:bg-muted/20">
                <TableCell
                  colSpan={4}
                  className="px-3 py-1.5 font-medium text-[11px] text-muted-foreground uppercase tracking-wide"
                >
                  {group.label}
                </TableCell>
              </TableRow>
              {group.rows.map((row) => (
                <TableRow key={row.key}>
                  <TableCell className="px-3 py-1.5">{row.label}</TableCell>
                  <TableCell className="px-3 py-1.5 text-right tabular-nums">
                    {format(row.before, row.percent)}
                  </TableCell>
                  <TableCell className="px-3 py-1.5 text-right font-medium tabular-nums">
                    {format(row.after, row.percent)}
                  </TableCell>
                  <TableCell className="px-3 py-1.5 text-right">
                    <DeltaCell before={row.before} after={row.after} percent={row.percent} />
                  </TableCell>
                </TableRow>
              ))}
            </React.Fragment>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

function snapshotOptionLabel(snapshot: CompanyAssetSnapshot): string {
  const time = formatShortDateTime(snapshot.created_at);
  return snapshot.note ? `${time} · ${snapshot.note}` : time;
}

const SNAPSHOT_CHANGE_LABEL: Record<string, string> = {
  added: t("Added"),
  removed: t("Disappeared"),
  owner_changed: t("Ownership changed"),
  expired: t("Expired"),
  freshness_restored: t("Fresh again"),
  coverage_changed: t("Field coverage changed"),
  risk_changed: t("Risk state changed"),
  source_changed: t("Source changed"),
};

function snapshotChangeDetail(item: CompanySnapshotEntityChange): string {
  switch (item.change_kind) {
    case "owner_changed":
      return `${item.before ?? ""} → ${item.after ?? ""}`;
    case "coverage_changed":
      return `${(item.missing_before ?? []).join(", ") || "—"} → ${(item.missing_after ?? []).join(", ") || "—"}`;
    case "risk_changed":
      return `${item.risk_before ?? "—"} → ${item.risk_after ?? "—"}`;
    case "source_changed":
      return `${(item.sources_before ?? []).join(", ") || "—"} → ${(item.sources_after ?? []).join(", ") || "—"}`;
    case "added":
      return item.missing_after?.length ? item.missing_after.join(", ") : "";
    case "removed":
    case "owner_changed_removed":
      return item.missing_before?.join(", ") ?? "";
    default:
      return "";
  }
}

function SnapshotEntityDiff({ diff }: { diff: CompanySnapshotDiff }) {
  const entityPagination = useClientPagination(diff.items ?? [], `${diff.total}:${diff.items?.length ?? 0}`);
  if (!diff.available) {
    return (
      <p className="rounded-lg border border-dashed px-3 py-3 text-muted-foreground text-xs">
        {t("This pair includes a legacy snapshot without entity facts; only aggregate metrics can be compared.")}
      </p>
    );
  }
  const kinds = Object.keys(diff.counts);
  if (kinds.length === 0) {
    return (
      <p className="rounded-lg border border-dashed px-3 py-3 text-muted-foreground text-xs">
        {t("No entity-level changes between these two snapshots.")}
      </p>
    );
  }
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-1.5">
        {kinds.map((kind) => (
          <span
            key={kind}
            className="inline-flex items-center gap-1 rounded-full border bg-muted/40 px-2 py-0.5 text-[11px]"
          >
            {SNAPSHOT_CHANGE_LABEL[kind] ?? kind}
            <span className="font-medium tabular-nums">{diff.counts[kind]}</span>
          </span>
        ))}
        {diff.truncated && (
          <span className="text-muted-foreground text-[11px]">
            {t("Showing the first {shown} of {total}", { shown: diff.items.length, total: diff.total })}
          </span>
        )}
      </div>
      <div className="overflow-hidden rounded-lg border">
        <div className="scrollbar-soft max-h-72 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
          <Table className="text-xs">
            <TableHeader className="sticky top-0 z-10 bg-card text-muted-foreground [&_th]:h-auto [&_th]:px-3 [&_th]:py-1.5 [&_th]:font-medium">
              <TableRow className="hover:bg-transparent">
                <TableHead>{t("Change")}</TableHead>
                <TableHead>{t("Entity")}</TableHead>
                <TableHead>{t("Details")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {entityPagination.pageItems.map((item, index) => (
                <TableRow key={`${item.ref_id}-${item.change_kind}-${index}`}>
                  <TableCell className="whitespace-nowrap px-3 py-1.5">
                    {SNAPSHOT_CHANGE_LABEL[item.change_kind] ?? item.change_kind}
                  </TableCell>
                  <TableCell className="max-w-56 px-3 py-1.5">
                    <span className="truncate font-medium">{item.name || `#${item.ref_id}`}</span>
                    <span className="ml-1.5 text-muted-foreground text-[10px]">{item.plane}</span>
                  </TableCell>
                  <TableCell className="px-3 py-1.5 text-muted-foreground">{snapshotChangeDetail(item)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
        <TablePagination
          page={entityPagination.page}
          pageSize={entityPagination.pageSize}
          total={entityPagination.total}
          onPageChange={entityPagination.setPage}
          onPageSizeChange={entityPagination.onPageSizeChange}
        />
      </div>
    </div>
  );
}

export function CompanyAssetSnapshotsSection({ companyId }: { companyId: number }) {
  const [snapshots, setSnapshots] = React.useState<CompanyAssetSnapshot[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  const [formOpen, setFormOpen] = React.useState(false);
  const [note, setNote] = React.useState("");
  const [creating, setCreating] = React.useState(false);
  const [exporting, setExporting] = React.useState<"xlsx" | "csv" | null>(null);
  const [fromId, setFromId] = React.useState<number | null>(null);
  const [toId, setToId] = React.useState<number | null>(null);
  const [diff, setDiff] = React.useState<CompanySnapshotDiff | null>(null);
  const [diffLoading, setDiffLoading] = React.useState(false);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.companyAssetSnapshots(companyId);
      const list = res.snapshots ?? [];
      setSnapshots(list);
      setError(null);
      setToId((previous) =>
        previous != null && list.some((s) => s.id === previous) ? previous : (list[0]?.id ?? null),
      );
      setFromId((previous) =>
        previous != null && list.some((s) => s.id === previous) ? previous : (list[1]?.id ?? null),
      );
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [companyId]);

  React.useEffect(() => {
    void load();
  }, [load]);

  React.useEffect(() => {
    if (!fromId || !toId || fromId === toId) {
      setDiff(null);
      return;
    }
    let cancelled = false;
    setDiffLoading(true);
    api
      .companyAssetSnapshotDiff(companyId, fromId, toId)
      .then((result) => {
        if (!cancelled) setDiff(result);
      })
      .catch(() => {
        if (!cancelled) setDiff(null);
      })
      .finally(() => {
        if (!cancelled) setDiffLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [companyId, fromId, toId]);

  const submit = async () => {
    if (creating) return;
    setCreating(true);
    try {
      const created = await api.createCompanyAssetSnapshot(companyId, note.trim());
      toast.success(t("Snapshot created"));
      const previousNewest = snapshots[0]?.id ?? null;
      setSnapshots((list) => [created, ...list]);
      setToId(created.id);
      setFromId(previousNewest);
      setNote("");
      setFormOpen(false);
    } catch (err) {
      toast.error(t("Failed to create snapshot: {error}", { error: (err as Error).message }));
    } finally {
      setCreating(false);
    }
  };

  const download = async (format: "xlsx" | "csv") => {
    if (exporting) return;
    setExporting(format);
    try {
      const { blob, filename, truncated } = await api.exportCompanyAssets(companyId, format);
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = filename;
      document.body.appendChild(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      if (truncated) {
        toast.warning(t("Assets exported"), {
          description: t(
            "This result set exceeds the export limit; only the first {count} matching assets will be downloaded.",
            { count: format === "xlsx" ? 100000 : 200000 },
          ),
        });
      } else {
        toast.success(t("Assets exported"));
      }
    } catch (err) {
      toast.error(t("Failed to export assets: {error}", { error: (err as Error).message }));
    } finally {
      setExporting(null);
    }
  };

  const from = snapshots.find((snapshot) => snapshot.id === fromId) ?? null;
  const to = snapshots.find((snapshot) => snapshot.id === toId) ?? null;

  let body: React.ReactNode;
  if (loading && snapshots.length === 0) {
    body = (
      <div className="space-y-2">
        <Skeleton className="h-9 rounded-lg" />
        <Skeleton className="h-40 rounded-lg" />
      </div>
    );
  } else if (error) {
    body = (
      <p className="py-6 text-center text-muted-foreground text-xs">
        {t("Failed to load snapshots: {error}", { error })}
      </p>
    );
  } else if (snapshots.length === 0) {
    body = (
      <p className="py-6 text-center text-muted-foreground text-xs">
        {t("No snapshots yet. Create a snapshot first, then compare two snapshots to see what changed.")}
      </p>
    );
  } else {
    body = (
      <div className="space-y-4">
        <div className="grid gap-2 sm:grid-cols-2">
          <label className="space-y-1 text-xs">
            <span className="text-muted-foreground">{t("Baseline snapshot")}</span>
            <Select
              value={fromId != null ? String(fromId) : ""}
              onValueChange={(value) => setFromId(value ? Number(value) : null)}
            >
              <SelectTrigger aria-label={t("Baseline snapshot")} className="h-9 w-full text-xs">
                <SelectValue placeholder={t("Select a snapshot")} />
              </SelectTrigger>
              <SelectContent position="popper">
                <SelectGroup>
                  {snapshots.map((snapshot) => (
                    <SelectItem key={snapshot.id} value={String(snapshot.id)}>
                      {snapshotOptionLabel(snapshot)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </label>
          <label className="space-y-1 text-xs">
            <span className="text-muted-foreground">{t("Target snapshot")}</span>
            <Select
              value={toId != null ? String(toId) : ""}
              onValueChange={(value) => setToId(value ? Number(value) : null)}
            >
              <SelectTrigger aria-label={t("Target snapshot")} className="h-9 w-full text-xs">
                <SelectValue placeholder={t("Select a snapshot")} />
              </SelectTrigger>
              <SelectContent position="popper">
                <SelectGroup>
                  {snapshots.map((snapshot) => (
                    <SelectItem key={snapshot.id} value={String(snapshot.id)}>
                      {snapshotOptionLabel(snapshot)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </label>
        </div>
        {from && to ? (
          <div className="space-y-3">
            <SnapshotDiffTable before={from} after={to} />
            {diffLoading && !diff ? (
              <Skeleton className="h-24 rounded-lg" />
            ) : diff ? (
              <SnapshotEntityDiff diff={diff} />
            ) : null}
          </div>
        ) : (
          <p className="py-4 text-center text-muted-foreground text-xs">{t("Select two snapshots to compare.")}</p>
        )}
        <div className="space-y-1.5">
          <p className="inline-flex items-center gap-1.5 font-medium text-muted-foreground text-xs">
            <HistoryIcon className="size-3.5" />
            {t("Snapshot history")}
          </p>
          <ul className="divide-y rounded-lg border">
            {snapshots.map((snapshot) => (
              <li key={snapshot.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-xs">
                <span className="font-medium">{formatShortDateTime(snapshot.created_at)}</span>
                {snapshot.note && (
                  <span className="min-w-0 max-w-60 truncate text-muted-foreground">{snapshot.note}</span>
                )}
                {snapshot.created_by && (
                  <span className="text-muted-foreground">
                    {t("Created by")} {snapshot.created_by}
                  </span>
                )}
                <span className="ml-auto inline-flex items-center gap-2 text-muted-foreground tabular-nums">
                  <span>
                    {t("External")}{" "}
                    <span className="font-medium text-foreground">{snapshot.summary.planes.external}</span>
                  </span>
                  <span>
                    {t("Intranet")}{" "}
                    <span className="font-medium text-foreground">{snapshot.summary.planes.intranet}</span>
                  </span>
                  <span>
                    {t("Cloud")} <span className="font-medium text-foreground">{snapshot.summary.planes.cloud}</span>
                  </span>
                  <span className="font-medium text-foreground">
                    {t("Total")} {snapshot.summary.planes.total}
                  </span>
                </span>
              </li>
            ))}
          </ul>
        </div>
      </div>
    );
  }

  return (
    <Card>
      <CardHeader>
        <div className="min-w-0">
          <CardTitle className="text-base">{t("Asset snapshots")}</CardTitle>
          <p className="mt-1 text-muted-foreground text-xs">
            {t("Record a frozen copy of the company asset picture to compare over time.")}
          </p>
        </div>
        <CardAction className="flex flex-wrap items-center justify-end gap-1.5">
          <Button variant="outline" size="sm" onClick={() => void download("xlsx")} disabled={exporting !== null}>
            <DownloadIcon className="size-3.5" />
            {t("Export XLSX")}
          </Button>
          <Button variant="outline" size="sm" onClick={() => void download("csv")} disabled={exporting !== null}>
            <DownloadIcon className="size-3.5" />
            {t("Export CSV (ZIP)")}
          </Button>
          <Button size="sm" onClick={() => setFormOpen((open) => !open)} disabled={creating}>
            <CameraIcon className="size-3.5" />
            {t("Create snapshot")}
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-3">
        {formOpen && (
          <div className="flex flex-col gap-2 rounded-lg border bg-muted/30 p-3 sm:flex-row sm:items-center">
            <input
              value={note}
              onChange={(event) => setNote(event.target.value)}
              maxLength={500}
              placeholder={t("Optional note (max 500 characters)")}
              aria-label={t("Snapshot note")}
              className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
            <div className="flex items-center gap-1.5">
              <Button size="sm" onClick={() => void submit()} disabled={creating}>
                {creating ? t("Saving…") : t("Save snapshot")}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setFormOpen(false);
                  setNote("");
                }}
                disabled={creating}
              >
                {t("Cancel")}
              </Button>
            </div>
          </div>
        )}
        {body}
      </CardContent>
    </Card>
  );
}
