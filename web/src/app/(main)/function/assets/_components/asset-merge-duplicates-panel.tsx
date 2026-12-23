"use client";

import * as React from "react";

import { ArrowLeftRightIcon, ArrowRightIcon, Loader2Icon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type { AssetIngestCandidate, AssetMergeReport, AssetPlaneKind } from "@/lib/types";
import { cn } from "@/lib/utils";

import { planeText } from "./asset-plane-i18n";

const DUP_PREFIX = "candidate:duplicate_suspect:";

const RULE_LABELS: Record<string, [string, string]> = {
  intranet_host_shared_ip: ["内网主机共享 IP", "Intranet hosts share an IP"],
  intranet_host_shared_mac: ["内网主机共享 MAC", "Intranet hosts share a MAC"],
  intranet_identity_shared_identifier: ["身份共享稳定标识", "Identities share a stable identifier"],
  cloud_object_shared_external_id: ["云对象共享外部资源 ID", "Cloud objects share an external resource ID"],
};

function ruleOf(candidate: AssetIngestCandidate): string {
  const key = candidate.candidate_key ?? "";
  if (!key.startsWith(DUP_PREFIX)) return String(candidate.evidence?.rule ?? "");
  const rest = key.slice(DUP_PREFIX.length);
  const idx = rest.indexOf(":");
  return idx >= 0 ? rest.slice(0, idx) : rest;
}

function ruleLabel(rule: string): string {
  const entry = RULE_LABELS[rule];
  return entry ? planeText(entry[0], entry[1]) : rule;
}

function payloadText(candidate: AssetIngestCandidate, key: string): string {
  const value = candidate.payload?.[key];
  return typeof value === "string" ? value : value == null ? "" : String(value);
}

function displayValue(value: unknown): string {
  if (value == null) return "—";
  if (typeof value === "string") return value === "" ? "—" : value;
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

function nameForRef(candidate: AssetIngestCandidate, refID: number): string {
  if (Number(payloadText(candidate, "ref_a")) === refID) return payloadText(candidate, "name_a");
  if (Number(payloadText(candidate, "ref_b")) === refID) return payloadText(candidate, "name_b");
  return "";
}

interface MergeDirection {
  sourceRef: number;
  targetRef: number;
}

export function AssetMergeDuplicatesPanel({
  plane,
  ownerScope,
  canManage,
  active,
  onChanged,
}: {
  plane: AssetPlaneKind;
  ownerScope: string;
  canManage: boolean;
  active: boolean;
  onChanged?: () => void;
}) {
  const [rows, setRows] = React.useState<AssetIngestCandidate[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const [refresh, setRefresh] = React.useState(0);

  const [dialogFor, setDialogFor] = React.useState<AssetIngestCandidate | null>(null);
  const [direction, setDirection] = React.useState<MergeDirection | null>(null);
  const [preview, setPreview] = React.useState<AssetMergeReport | null>(null);
  const [previewLoading, setPreviewLoading] = React.useState(false);
  const [previewError, setPreviewError] = React.useState("");
  const [choices, setChoices] = React.useState<Record<string, string>>({});
  const [reason, setReason] = React.useState("");
  const [merging, setMerging] = React.useState(false);
  const referencePagination = useClientPagination(
    preview?.tables ?? [],
    `${dialogFor?.id ?? ""}:${direction?.sourceRef ?? ""}:${direction?.targetRef ?? ""}`,
  );

  // biome-ignore lint/correctness/useExhaustiveDependencies: refresh is an explicit reload trigger.
  React.useEffect(() => {
    if (!active) return;
    let cancelled = false;
    setLoading(true);
    setError("");
    api
      .assetPlaneCandidates(plane, { ownerScope, state: "pending", sourceKind: "duplicate_rule", limit: 100 })
      .then((result) => {
        if (cancelled) return;
        setRows(result.candidates.filter((candidate) => (candidate.candidate_key ?? "").startsWith(DUP_PREFIX)));
      })
      .catch((err) => {
        if (cancelled) return;
        setRows([]);
        setError(String((err as Error)?.message ?? err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [active, plane, ownerScope, refresh]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: dialogFor/direction identify the preview request.
  React.useEffect(() => {
    if (!dialogFor || !direction) return;
    let cancelled = false;
    setPreviewLoading(true);
    setPreviewError("");
    setPreview(null);
    api
      .assetPlaneMergePreview(plane, ownerScope, {
        source_ref_id: direction.sourceRef,
        target_ref_id: direction.targetRef,
      })
      .then((report) => {
        if (cancelled) return;
        setPreview(report);
        const next: Record<string, string> = {};
        for (const table of report.tables ?? []) {
          for (const conflict of table.conflicts ?? []) {
            next[conflict.field] = conflict.suggested === "source" ? "source" : "target";
          }
        }
        setChoices(next);
      })
      .catch((err) => {
        if (!cancelled) setPreviewError(String((err as Error)?.message ?? err));
      })
      .finally(() => {
        if (!cancelled) setPreviewLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [dialogFor, direction, plane, ownerScope]);

  const openPreview = (candidate: AssetIngestCandidate, next: MergeDirection) => {
    setDialogFor(candidate);
    setDirection(next);
    setPreview(null);
    setChoices({});
    setReason("");
    setPreviewError("");
  };

  const closeDialog = () => {
    if (merging) return;
    setDialogFor(null);
    setDirection(null);
    setPreview(null);
  };

  const confirmMerge = async () => {
    if (!direction) return;
    if (!reason.trim()) {
      toast.error(planeText("请填写合并原因", "A reason is required for merging"));
      return;
    }
    setMerging(true);
    setPreviewError("");
    try {
      const report = await api.assetPlaneMerge(plane, ownerScope, {
        source_ref_id: direction.sourceRef,
        target_ref_id: direction.targetRef,
        field_choices: choices,
        reason: reason.trim(),
      });
      toast.success(planeText(`已合并到 #${report.target.ref_id}`, `Merged into #${report.target.ref_id}`));
      setMerging(false);
      closeDialog();
      setRefresh((value) => value + 1);
      onChanged?.();
    } catch (err) {
      setMerging(false);
      const message = String((err as Error)?.message ?? err);
      setPreviewError(message);
      toast.error(message);
    }
  };

  const conflicts = React.useMemo(() => (preview?.tables ?? []).flatMap((table) => table.conflicts ?? []), [preview]);
  const dialogSourceName =
    preview?.source.name || (dialogFor && direction ? nameForRef(dialogFor, direction.sourceRef) : "");

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b px-5 py-3">
        <Badge variant="secondary" className="h-6 font-normal text-[11px] tabular-nums">
          {planeText(`${rows.length} 条疑似重复`, `${rows.length} suspected duplicates`)}
        </Badge>
        <span className="text-[11px] text-muted-foreground">
          {planeText("规则只提出建议，不会自动合并。", "Rules only suggest; nothing merges automatically.")}
        </span>
        <Button
          variant="ghost"
          size="sm"
          className="ml-auto gap-1.5"
          onClick={() => setRefresh((value) => value + 1)}
          disabled={loading}
        >
          <RefreshCwIcon className={cn("size-3.5", loading && "animate-spin")} />
          {planeText("刷新", "Refresh")}
        </Button>
      </div>
      <div className="scrollbar-soft min-h-0 flex-1 overflow-y-auto px-5 py-4">
        {!canManage && (
          <div className="mb-3 rounded-lg border bg-amber-500/[0.06] px-3 py-2 text-[11px] text-amber-700 dark:text-amber-400">
            {planeText("请选择具体企业后再预演与合并。", "Select a specific company to preview and merge.")}
          </div>
        )}
        {loading && rows.length === 0 ? (
          <div className="flex items-center gap-2 py-6 text-muted-foreground text-xs">
            <Loader2Icon className="size-3.5 animate-spin" />
            {planeText("加载中…", "Loading…")}
          </div>
        ) : error ? (
          <div className="rounded-lg border border-destructive/25 bg-destructive/[0.04] p-3 text-destructive text-xs">
            {error}
          </div>
        ) : rows.length === 0 ? (
          <p className="rounded-lg border border-dashed px-3 py-6 text-center text-muted-foreground text-xs">
            {planeText("当前没有高置信疑似重复。", "No high-confidence duplicate suspects right now.")}
          </p>
        ) : (
          <div className="space-y-2">
            {rows.map((candidate) => {
              const rule = ruleOf(candidate);
              const refA = Number(payloadText(candidate, "ref_a"));
              const refB = Number(payloadText(candidate, "ref_b"));
              const nameA = payloadText(candidate, "name_a");
              const nameB = payloadText(candidate, "name_b");
              const keyKind = payloadText(candidate, "key_kind");
              const keyValue = payloadText(candidate, "key");
              return (
                <div key={candidate.id} className="rounded-xl border bg-card/60 p-3">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                      {candidate.kind}
                    </Badge>
                    <span className="font-medium text-xs">{ruleLabel(rule)}</span>
                    <span className="ml-auto shrink-0 text-[10px] text-muted-foreground tabular-nums">
                      {Math.round((candidate.confidence ?? 0) * 100)}%
                    </span>
                  </div>
                  <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[11px]">
                    <span className="font-mono text-muted-foreground">#{refA}</span>
                    <span className="min-w-0 max-w-[38%] truncate">{nameA || "—"}</span>
                    <ArrowLeftRightIcon className="size-3 text-muted-foreground" />
                    <span className="font-mono text-muted-foreground">#{refB}</span>
                    <span className="min-w-0 max-w-[38%] truncate">{nameB || "—"}</span>
                  </div>
                  <div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-[10px] text-muted-foreground">
                    <span>
                      {keyKind || "key"}: {keyValue || "—"}
                    </span>
                    <span className="tabular-nums">{formatShortDateTime(candidate.updated_at)}</span>
                  </div>
                  <div className="mt-2">
                    <Button
                      size="sm"
                      variant="outline"
                      className="h-7"
                      disabled={!canManage || !(refA > 0 && refB > 0)}
                      onClick={() => openPreview(candidate, { sourceRef: refA, targetRef: refB })}
                    >
                      {planeText("预演合并", "Preview merge")}
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      <Dialog open={dialogFor != null} onOpenChange={(open) => !open && closeDialog()}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{planeText("合并预演", "Merge preview")}</DialogTitle>
            <DialogDescription>
              {dialogFor ? ruleLabel(ruleOf(dialogFor)) : ""}
              {planeText(
                "：预演不写库，确认后才会真正合并源资产到目标资产。",
                ": preview is read-only; the merge only happens after confirmation.",
              )}
            </DialogDescription>
          </DialogHeader>

          {direction && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/20 px-3 py-2 text-xs">
              <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                {planeText("源", "Source")}
              </Badge>
              <span className="font-mono text-muted-foreground">#{direction.sourceRef}</span>
              <span className="min-w-0 truncate">{dialogSourceName}</span>
              <ArrowRightIcon className="size-3.5 text-muted-foreground" />
              <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                {planeText("目标", "Target")}
              </Badge>
              <span className="font-mono text-muted-foreground">#{preview?.target.ref_id ?? direction.targetRef}</span>
              <Button
                size="sm"
                variant="ghost"
                className="ml-auto h-7 gap-1"
                disabled={merging}
                onClick={() => setDirection({ sourceRef: direction.targetRef, targetRef: direction.sourceRef })}
              >
                <ArrowLeftRightIcon className="size-3.5" />
                {planeText("交换方向", "Swap direction")}
              </Button>
            </div>
          )}

          {preview?.chain_resolved && (
            <div className="rounded-lg border border-sky-500/25 bg-sky-500/[0.06] px-3 py-2 text-[11px] text-sky-700 dark:text-sky-400">
              {planeText(
                `目标已合并，将沿合并链落到最终资产 #${preview.target.ref_id}。`,
                `The target was already merged; the merge resolves to final asset #${preview.target.ref_id}.`,
              )}
            </div>
          )}

          {previewLoading ? (
            <div className="flex items-center gap-2 py-4 text-muted-foreground text-xs">
              <Loader2Icon className="size-3.5 animate-spin" />
              {planeText("正在盘点引用…", "Inspecting references…")}
            </div>
          ) : previewError ? (
            <div className="rounded-lg border border-destructive/25 bg-destructive/[0.04] p-3 text-destructive text-xs">
              {previewError}
            </div>
          ) : preview ? (
            <div className="space-y-3">
              <div className="rounded-lg border">
                <div className="border-b bg-muted/30 px-3 py-1.5 text-[11px] font-medium">
                  {planeText("引用盘点（递归外键）", "Reference inventory (recursive foreign keys)")}
                </div>
                {(preview.tables ?? []).length === 0 ? (
                  <div className="px-3 py-3 text-[11px] text-muted-foreground">
                    {planeText("没有需要迁移的引用行。", "No reference rows to migrate.")}
                  </div>
                ) : (
                  <>
                    <div className="scrollbar-soft max-h-44 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
                      <Table className="text-[11px]">
                        <TableHeader className="sticky top-0 z-10 bg-card text-muted-foreground [&_th]:h-7 [&_th]:px-3 [&_th]:py-1 [&_th]:font-normal">
                          <TableRow>
                            <TableHead>{planeText("表", "Table")}</TableHead>
                            <TableHead className="text-right">{planeText("重绑", "Rebound")}</TableHead>
                            <TableHead className="text-right">{planeText("合并", "Merged")}</TableHead>
                            <TableHead className="text-right">{planeText("取代", "Superseded")}</TableHead>
                            <TableHead className="text-right">{planeText("删除", "Deleted")}</TableHead>
                            <TableHead className="text-right">{planeText("保留", "Preserved")}</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {referencePagination.pageItems.map((table) => (
                            <TableRow key={table.table}>
                              <TableCell className="px-3 py-1 font-mono">{table.table}</TableCell>
                              <TableCell className="px-3 py-1 text-right tabular-nums">{table.rebound}</TableCell>
                              <TableCell className="px-3 py-1 text-right tabular-nums">{table.merged}</TableCell>
                              <TableCell className="px-3 py-1 text-right tabular-nums">{table.superseded}</TableCell>
                              <TableCell className="px-3 py-1 text-right tabular-nums">{table.deleted}</TableCell>
                              <TableCell className="px-3 py-1 text-right tabular-nums">{table.preserved}</TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </div>
                    <TablePagination
                      page={referencePagination.page}
                      pageSize={referencePagination.pageSize}
                      total={referencePagination.total}
                      onPageChange={referencePagination.setPage}
                      onPageSizeChange={referencePagination.onPageSizeChange}
                    />
                  </>
                )}
              </div>

              {conflicts.length > 0 && (
                <div className="rounded-lg border">
                  <div className="border-b bg-muted/30 px-3 py-1.5 text-[11px] font-medium">
                    {planeText("字段冲突取舍", "Field conflict resolution")}
                  </div>
                  <div className="max-h-56 space-y-2 overflow-y-auto px-3 py-2">
                    {conflicts.map((conflict) => (
                      <div key={`${conflict.table}.${conflict.field}`} className="rounded-md border bg-muted/10 p-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-mono text-[11px]">
                            {conflict.table}.{conflict.field}
                          </span>
                          <Select
                            value={choices[conflict.field] ?? "target"}
                            onValueChange={(value) =>
                              setChoices((current) => ({ ...current, [conflict.field]: value }))
                            }
                          >
                            <SelectTrigger size="sm" className="ml-auto h-7 w-32 text-[11px]">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="target">{planeText("保留目标值", "Keep target")}</SelectItem>
                              <SelectItem value="source">{planeText("采用源值", "Use source")}</SelectItem>
                            </SelectContent>
                          </Select>
                        </div>
                        <div className="mt-1 grid grid-cols-2 gap-2 text-[10px]">
                          <div className="min-w-0">
                            <span className="text-muted-foreground">{planeText("源", "Source")}: </span>
                            <span className="break-all">{displayValue(conflict.source_value)}</span>
                          </div>
                          <div className="min-w-0">
                            <span className="text-muted-foreground">{planeText("目标", "Target")}: </span>
                            <span className="break-all">{displayValue(conflict.target_value)}</span>
                          </div>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              <Textarea
                value={reason}
                onChange={(event) => setReason(event.target.value)}
                placeholder={planeText("合并原因（必填，≤500 字）", "Merge reason (required, ≤500 chars)")}
                className="min-h-16 text-xs"
                maxLength={500}
              />
            </div>
          ) : null}

          <DialogFooter>
            <Button variant="ghost" size="sm" onClick={closeDialog} disabled={merging}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button
              size="sm"
              onClick={() => void confirmMerge()}
              disabled={merging || previewLoading || !!previewError || !preview || !reason.trim()}
            >
              {merging && <Loader2Icon className="size-3.5 animate-spin" />}
              {planeText("确认合并", "Confirm merge")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
