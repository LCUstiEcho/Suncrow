"use client";

import * as React from "react";

import Link from "next/link";

import {
  ArrowLeftIcon,
  ArrowUpRightIcon,
  CheckCircle2Icon,
  Clock3Icon,
  FilterIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  ShieldAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { DEFAULT_TABLE_PAGE_SIZE, TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type { AssetCollectionGap, AssetCollectionGapPage, AssetGapReason } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useActiveCompanyID } from "@/stores/company/company-store";

const PLANES = ["", "external", "intranet", "cloud"] as const;
const STATUSES = ["", "open", "snoozed", "closed"] as const;
const REASONS: AssetGapReason[] = [
  "not_collected",
  "collection_failed",
  "source_unsupported",
  "source_disabled",
  "no_permission",
  "expired",
  "needs_manual_confirmation",
];

const REASON_LABEL: Record<AssetGapReason, string> = {
  not_collected: t("Not collected"),
  collection_failed: t("Collection failed"),
  source_unsupported: t("Source unsupported"),
  source_disabled: t("Source disabled"),
  no_permission: t("No permission"),
  expired: t("Expired"),
  needs_manual_confirmation: t("Needs manual confirmation"),
};

const ACTION_LABEL: Record<string, string> = {
  complete: t("Complete fields"),
  rescan: t("Rescan"),
  resync: t("Resync source"),
  authorize: t("Check authorization"),
  manual_fix: t("Manual correction"),
  mark_not_applicable: t("Mark not applicable"),
};

function planeLabel(plane: string): string {
  if (plane === "external") return t("External");
  if (plane === "intranet") return t("Intranet");
  if (plane === "cloud") return t("Cloud");
  return plane;
}

function statusTone(status: string): string {
  if (status === "open") return "border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-400";
  if (status === "snoozed") return "border-sky-500/40 bg-sky-500/10 text-sky-600 dark:text-sky-400";
  return "border-emerald-500/40 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400";
}

function priorityTone(priority: number): string {
  if (priority >= 85) return "bg-rose-500";
  if (priority >= 70) return "bg-amber-500";
  return "bg-sky-500";
}

function defaultSnoozeValue(): string {
  const date = new Date(Date.now() + 3 * 24 * 60 * 60 * 1000);
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export default function AssetCollectionGapsPage() {
  const companyID = useActiveCompanyID();
  const [ownerScopeParam] = useQueryState("owner_scope", "");
  const [plane, setPlane] = useQueryState("plane", "", PLANES);
  const [status, setStatus] = useQueryState("status", "open", STATUSES);
  const [reason, setReason] = useQueryState("reason", "");
  const ownerScope = ownerScopeParam || (companyID ? `company:${companyID}` : "");
  const [page, setPage] = React.useState<AssetCollectionGapPage | null>(null);
  const [currentPage, setCurrentPage] = React.useState(1);
  const [pageSize, setPageSize] = React.useState(DEFAULT_TABLE_PAGE_SIZE);
  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const [snoozeTarget, setSnoozeTarget] = React.useState<AssetCollectionGap | null>(null);
  const [snoozeReason, setSnoozeReason] = React.useState("");
  const [snoozeUntil, setSnoozeUntil] = React.useState(defaultSnoozeValue);
  const [saving, setSaving] = React.useState(false);
  const [executingID, setExecutingID] = React.useState<number | null>(null);
  const [reloadTick, setReloadTick] = React.useState(0);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const next = await api.assetCollectionGaps({
        ownerScope,
        plane: plane || undefined,
        status: status || undefined,
        reason: reason || undefined,
        limit: pageSize,
        offset: (currentPage - 1) * pageSize,
      });
      if (next.total === 0 && currentPage > 1) {
        setCurrentPage(1);
      } else if (next.total > 0 && (currentPage - 1) * pageSize >= next.total) {
        setCurrentPage(Math.max(1, Math.ceil(next.total / pageSize)));
      }
      setPage(next);
    } catch (error) {
      toast.error(t("Failed to load collection gaps"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setLoading(false);
    }
  }, [ownerScope, plane, reason, status, currentPage, pageSize]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: filters reset pagination.
  React.useEffect(() => {
    setCurrentPage(1);
  }, [ownerScope, plane, reason, status]);

  React.useEffect(() => {
    void reloadTick;
    void load();
  }, [load, reloadTick]);

  const refreshGaps = async () => {
    setRefreshing(true);
    try {
      const result = await api.refreshAssetCollectionGaps(ownerScope, plane || undefined);
      const closed = result.planes.reduce((sum, item) => sum + item.closed, 0);
      toast.success(t("Collection gaps recalculated"), {
        description: t("{open} open, {closed} closed this pass", {
          open: result.planes.reduce((sum, item) => sum + item.open, 0),
          closed,
        }),
      });
      setReloadTick((value) => value + 1);
    } catch (error) {
      toast.error(t("Failed to recalculate collection gaps"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setRefreshing(false);
    }
  };

  const submitSnooze = async () => {
    if (!snoozeTarget || saving) return;
    if (!snoozeReason.trim()) {
      toast.error(t("A reason is required"));
      return;
    }
    const until = new Date(snoozeUntil);
    if (Number.isNaN(until.getTime()) || until.getTime() <= Date.now()) {
      toast.error(t("Choose a future expiry time"));
      return;
    }
    setSaving(true);
    try {
      await api.updateAssetCollectionGap(snoozeTarget.id, {
        action: "snooze",
        reason: snoozeReason.trim(),
        snoozed_until: until.toISOString(),
      });
      toast.success(t("Gap snoozed until {time}", { time: formatShortDateTime(until.toISOString()) }));
      setSnoozeTarget(null);
      setSnoozeReason("");
      setSnoozeUntil(defaultSnoozeValue());
      setReloadTick((value) => value + 1);
    } catch (error) {
      toast.error(t("Failed to snooze gap"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const reopen = async (item: AssetCollectionGap) => {
    try {
      await api.updateAssetCollectionGap(item.id, { action: "reopen" });
      toast.success(t("Gap returned to the queue"));
      setReloadTick((value) => value + 1);
    } catch (error) {
      toast.error(t("Failed to reopen gap"), {
        description: error instanceof Error ? error.message : undefined,
      });
    }
  };

  const execute = async (item: AssetCollectionGap) => {
    if (executingID !== null) return;
    setExecutingID(item.id);
    try {
      const result = await api.executeAssetCollectionGap(item.id);
      const queued = result.queued?.length ?? 0;
      toast.success(
        result.action === "plane_source_sync" ? t("Source sync completed") : t("Collection action queued"),
        {
          description:
            result.action === "external_enrichment"
              ? t("{count} collection lanes queued", { count: queued })
              : undefined,
        },
      );
      setReloadTick((value) => value + 1);
    } catch (error) {
      toast.error(t("Collection action could not start"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setExecutingID(null);
    }
  };

  const items = page?.items ?? [];
  const canAutoExecute = (item: AssetCollectionGap) =>
    item.status !== "closed" &&
    ["complete", "rescan", "resync"].includes(item.suggested_action) &&
    ((item.plane === "external" && Boolean(item.asset_ref_id)) || Boolean(item.source_id));
  const scopeCompanyID =
    companyID || (ownerScope.startsWith("company:") ? Number(ownerScope.slice("company:".length)) : 0);
  const actionHref = (item: AssetCollectionGap) => {
    if (item.suggested_action === "authorize" && scopeCompanyID) {
      return `/proxy/coverage?company=${scopeCompanyID}`;
    }
    if (item.asset_ref_id) {
      const params = new URLSearchParams({
        owner_scope: ownerScope,
        plane: item.plane,
        ref: String(item.asset_ref_id),
      });
      return `/function/assets?${params.toString()}`;
    }
    const params = new URLSearchParams({ owner_scope: ownerScope, plane: item.plane });
    return `/function/assets?${params.toString()}`;
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title={t("Collection gaps")}
        description={t("What is missing, why it is missing, and the next collection action.")}
        actions={
          <>
            <Button variant="outline" size="sm" asChild>
              <Link
                href={
                  ownerScope ? `/function/assets?owner_scope=${encodeURIComponent(ownerScope)}` : "/function/assets"
                }
              >
                <ArrowLeftIcon className="size-4" />
                {t("Back to assets")}
              </Link>
            </Button>
            <Button size="sm" onClick={() => void refreshGaps()} disabled={refreshing}>
              <RefreshCwIcon className={cn("size-4", refreshing && "animate-spin")} />
              {t("Recalculate")}
            </Button>
          </>
        }
      />

      <div className="grid gap-3 sm:grid-cols-3">
        {(
          [
            ["open", ShieldAlertIcon, page?.counts.open ?? 0, t("Open"), "text-amber-600 dark:text-amber-400"],
            ["snoozed", Clock3Icon, page?.counts.snoozed ?? 0, t("Snoozed"), "text-sky-600 dark:text-sky-400"],
            [
              "closed",
              CheckCircle2Icon,
              page?.counts.closed ?? 0,
              t("Closed"),
              "text-emerald-600 dark:text-emerald-400",
            ],
          ] as const
        ).map(([value, Icon, count, label, tone]) => (
          <Card key={value}>
            <CardContent className="flex items-center justify-between py-4">
              <div>
                <div className="text-muted-foreground text-xs">{label}</div>
                <div className={cn("mt-1 font-semibold text-2xl tabular-nums", tone)}>{count}</div>
              </div>
              <Icon className={cn("size-5", tone)} />
            </CardContent>
          </Card>
        ))}
      </div>

      <Card>
        <CardHeader className="border-b pb-3">
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className="mr-auto flex items-center gap-2 text-sm">
              <FilterIcon className="size-4 text-muted-foreground" />
              {t("Gap queue")}
              <Badge variant="outline" className="font-normal text-[10px]">
                {page?.total ?? 0}
              </Badge>
            </CardTitle>
            <Select value={plane || "all"} onValueChange={(value) => setPlane(value === "all" ? "" : value)}>
              <SelectTrigger className="h-8 w-28 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("All planes")}</SelectItem>
                <SelectItem value="external">{t("External")}</SelectItem>
                <SelectItem value="intranet">{t("Intranet")}</SelectItem>
                <SelectItem value="cloud">{t("Cloud")}</SelectItem>
              </SelectContent>
            </Select>
            <Select value={status || "all"} onValueChange={(value) => setStatus(value === "all" ? "" : value)}>
              <SelectTrigger className="h-8 w-[7.5rem] text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="open">{t("Open")}</SelectItem>
                <SelectItem value="snoozed">{t("Snoozed")}</SelectItem>
                <SelectItem value="closed">{t("Closed")}</SelectItem>
                <SelectItem value="all">{t("All statuses")}</SelectItem>
              </SelectContent>
            </Select>
            <Select value={reason || "all"} onValueChange={(value) => setReason(value === "all" ? "" : value)}>
              <SelectTrigger className="h-8 w-40 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("All reasons")}</SelectItem>
                {REASONS.map((item) => (
                  <SelectItem key={item} value={item}>
                    {REASON_LABEL[item]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </CardHeader>
        <CardContent className="p-0">
          {loading ? (
            <div className="space-y-2 p-4">
              {[0, 1, 2, 3].map((item) => (
                <Skeleton key={item} className="h-12 rounded-lg" />
              ))}
            </div>
          ) : items.length === 0 ? (
            <div className="flex flex-col items-center gap-2 px-4 py-16 text-center">
              <CheckCircle2Icon className="size-7 text-emerald-500/70" />
              <p className="font-medium text-sm">{t("No collection gaps in this view")}</p>
              <p className="text-muted-foreground text-xs">{t("Try recalculating or clear the current filters.")}</p>
            </div>
          ) : (
            <div className="scrollbar-soft max-h-[60vh] overflow-auto">
              <table className="w-full text-sm">
                <thead className="sticky top-0 z-10 border-b bg-card text-left text-muted-foreground text-xs">
                  <tr>
                    <th className="px-4 py-2.5 font-medium">{t("Gap")}</th>
                    <th className="px-3 py-2.5 font-medium">{t("Entity")}</th>
                    <th className="px-3 py-2.5 font-medium">{t("Why")}</th>
                    <th className="px-3 py-2.5 font-medium">{t("Next action")}</th>
                    <th className="px-3 py-2.5 font-medium">{t("Last seen")}</th>
                    <th className="px-4 py-2.5 text-right font-medium">{t("Actions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((item) => (
                    <tr key={item.id} className="border-b last:border-0 hover:bg-muted/15">
                      <td className="px-4 py-3 align-top">
                        <div className="flex items-start gap-2.5">
                          <span className={cn("mt-1.5 size-2 shrink-0 rounded-full", priorityTone(item.priority))} />
                          <div className="min-w-0">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="font-medium">{item.gap_code.replaceAll("_", " ")}</span>
                              <Badge
                                variant="outline"
                                className={cn("font-normal text-[10px]", statusTone(item.status))}
                              >
                                {item.status}
                              </Badge>
                            </div>
                            <div className="mt-1 flex flex-wrap gap-1">
                              <Badge variant="outline" className="font-normal text-[10px]">
                                {planeLabel(item.plane)}
                              </Badge>
                              {item.missing_fields.map((field) => (
                                <Badge key={field} variant="secondary" className="font-mono text-[10px]">
                                  {field}
                                </Badge>
                              ))}
                            </div>
                            {item.status === "snoozed" && item.snoozed_until && (
                              <div className="mt-1 text-muted-foreground text-[11px]">
                                {t("Until {time}: {reason}", {
                                  time: formatShortDateTime(item.snoozed_until),
                                  reason: item.snooze_reason,
                                })}
                              </div>
                            )}
                          </div>
                        </div>
                      </td>
                      <td className="max-w-64 px-3 py-3 align-top">
                        <div className="truncate font-medium">{item.entity_name || `#${item.asset_ref_id}`}</div>
                        <div className="mt-0.5 text-muted-foreground text-xs">{item.entity_kind}</div>
                      </td>
                      <td className="px-3 py-3 align-top">
                        <Badge variant="outline" className="font-normal text-[10px]">
                          {REASON_LABEL[item.reason_category] ?? item.reason_category}
                        </Badge>
                        {item.attempt_count > 0 && (
                          <div className="mt-1 text-muted-foreground text-[11px]">
                            {t("{count} attempts", { count: item.attempt_count })}
                          </div>
                        )}
                        {item.covered_by && (
                          <div className="mt-1 text-muted-foreground text-[11px]">
                            {t("Last covered by {source} · {confidence}", {
                              source: item.covered_by,
                              confidence: item.confidence || "unknown",
                            })}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-3 align-top">
                        {canAutoExecute(item) ? (
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            disabled={executingID !== null}
                            onClick={() => void execute(item)}
                          >
                            <PlayIcon className={cn("size-3", executingID === item.id && "animate-pulse")} />
                            {ACTION_LABEL[item.suggested_action] ?? item.suggested_action}
                          </Button>
                        ) : (
                          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" asChild>
                            <Link href={actionHref(item)}>
                              {ACTION_LABEL[item.suggested_action] ?? item.suggested_action}
                              <ArrowUpRightIcon className="size-3" />
                            </Link>
                          </Button>
                        )}
                      </td>
                      <td className="whitespace-nowrap px-3 py-3 align-top text-muted-foreground text-xs">
                        {formatShortDateTime(item.last_seen_at)}
                      </td>
                      <td className="px-4 py-3 text-right align-top">
                        {item.status === "open" && (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            onClick={() => {
                              setSnoozeTarget(item);
                              setSnoozeReason("");
                              setSnoozeUntil(defaultSnoozeValue());
                            }}
                          >
                            <Clock3Icon className="size-3" />
                            {t("Snooze")}
                          </Button>
                        )}
                        {item.status === "snoozed" && (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            onClick={() => void reopen(item)}
                          >
                            <RotateCcwIcon className="size-3" />
                            {t("Reopen")}
                          </Button>
                        )}
                        {item.status === "closed" && (
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            onClick={() => void reopen(item)}
                          >
                            <RotateCcwIcon className="size-3" />
                            {t("Reopen")}
                          </Button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!loading && (page?.total ?? 0) > 0 && (
            <TablePagination
              page={currentPage}
              pageSize={pageSize}
              total={page?.total ?? 0}
              pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
              onPageChange={setCurrentPage}
              onPageSizeChange={(nextSize) => {
                setPageSize(nextSize);
                setCurrentPage(1);
              }}
            />
          )}
        </CardContent>
      </Card>

      <Dialog open={Boolean(snoozeTarget)} onOpenChange={(open) => !open && setSnoozeTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Snooze collection gap")}</DialogTitle>
            <DialogDescription>
              {t("The gap returns automatically after the expiry time. It is never silently dismissed.")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1.5">
              <label htmlFor="gap-snooze-reason" className="font-medium text-sm">
                {t("Reason")}
              </label>
              <Textarea
                id="gap-snooze-reason"
                value={snoozeReason}
                onChange={(event) => setSnoozeReason(event.target.value)}
                placeholder={t("For example: waiting for the directory owner to provide access")}
                rows={3}
              />
            </div>
            <div className="space-y-1.5">
              <label htmlFor="gap-snooze-until" className="font-medium text-sm">
                {t("Expires at")}
              </label>
              <Input
                id="gap-snooze-until"
                type="datetime-local"
                value={snoozeUntil}
                onChange={(event) => setSnoozeUntil(event.target.value)}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setSnoozeTarget(null)} disabled={saving}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitSnooze()} disabled={saving || !snoozeReason.trim()}>
              {saving && <RefreshCwIcon className="size-4 animate-spin" />}
              {t("Snooze until expiry")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
