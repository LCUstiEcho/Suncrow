"use client";

import * as React from "react";

import { ArchiveIcon, Loader2Icon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type {
  AssetArchiveSuggestionList,
  AssetBatchResult,
  AssetOwnerSuggestion,
  AssetOwnerSuggestionList,
  AssetPlane,
  AssetPlaneKind,
  Company,
} from "@/lib/types";

import { planeText } from "./asset-plane-i18n";

const BASIS_LABELS: Record<string, [string, string]> = {
  network_scope: ["网段命中", "Network scope"],
  ad_domain: ["AD 域归属", "AD domain"],
  tenant_scope: ["云租户归属", "Cloud tenant"],
  domain_scope: ["已批准域名规则", "Approved domain rule"],
};

function basisLabel(basis: string): string {
  const entry = BASIS_LABELS[basis];
  return entry ? planeText(entry[0], entry[1]) : basis;
}

export function AssetGovernanceAdvicePanel({
  plane,
  ownerScope,
  canManage,
  active,
  companies,
  onChanged,
}: {
  plane: AssetPlane;
  ownerScope: string;
  canManage: boolean;
  active: boolean;
  companies: Company[];
  onChanged?: () => void;
}) {
  const isPlane = plane !== "external";
  const unassignedView = ownerScope === "unassigned";

  const [ownerItems, setOwnerItems] = React.useState<AssetOwnerSuggestion[]>([]);
  const [ownerLoading, setOwnerLoading] = React.useState(false);
  const [ownerError, setOwnerError] = React.useState("");
  const [ownerSelected, setOwnerSelected] = React.useState<Set<string>>(() => new Set());
  const [ownerTarget, setOwnerTarget] = React.useState("");
  const [ownerReason, setOwnerReason] = React.useState("");
  const [ownerBusy, setOwnerBusy] = React.useState(false);

  const [archiveList, setArchiveList] = React.useState<AssetArchiveSuggestionList | null>(null);
  const [archiveLoading, setArchiveLoading] = React.useState(false);
  const [archiveError, setArchiveError] = React.useState("");
  const [archiveSelected, setArchiveSelected] = React.useState<Set<number>>(() => new Set());
  const [archiveReason, setArchiveReason] = React.useState("");
  const [archiveBusy, setArchiveBusy] = React.useState(false);
  const [refresh, setRefresh] = React.useState(0);

  // biome-ignore lint/correctness/useExhaustiveDependencies: refresh is an explicit reload trigger.
  React.useEffect(() => {
    if (!active || !unassignedView) {
      setOwnerItems([]);
      setOwnerError("");
      return;
    }
    let cancelled = false;
    setOwnerLoading(true);
    setOwnerError("");
    const request: Promise<AssetOwnerSuggestionList> = isPlane
      ? api.assetPlaneOwnerSuggestions(plane as AssetPlaneKind)
      : api.assetOwnerSuggestions();
    request
      .then((result) => {
        if (cancelled) return;
        setOwnerItems(result.items ?? []);
        setOwnerSelected(new Set());
      })
      .catch((error) => {
        if (cancelled) return;
        setOwnerItems([]);
        setOwnerError(String((error as Error)?.message ?? error));
      })
      .finally(() => {
        if (!cancelled) setOwnerLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [active, isPlane, plane, unassignedView, refresh]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: refresh is an explicit reload trigger.
  React.useEffect(() => {
    if (!active) return;
    let cancelled = false;
    setArchiveLoading(true);
    setArchiveError("");
    const request = isPlane
      ? api.assetPlaneArchiveSuggestions(plane as AssetPlaneKind, ownerScope)
      : api.assetArchiveSuggestions(ownerScope);
    request
      .then((result) => {
        if (cancelled) return;
        setArchiveList(result);
        setArchiveSelected(new Set());
      })
      .catch((error) => {
        if (cancelled) return;
        setArchiveList(null);
        setArchiveError(String((error as Error)?.message ?? error));
      })
      .finally(() => {
        if (!cancelled) setArchiveLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [active, isPlane, plane, ownerScope, refresh]);

  const suggestionKey = (item: AssetOwnerSuggestion) => String(item.ref_id ?? item.asset_id ?? 0);

  const toggleOwner = (key: string, checked: boolean) => {
    setOwnerSelected((current) => {
      const next = new Set(current);
      if (checked) next.add(key);
      else next.delete(key);
      return next;
    });
  };

  const applyOwnerSuggestions = async () => {
    if (!canManage || ownerBusy || ownerSelected.size === 0) return;
    const companyId = Number(ownerTarget);
    if (!Number.isFinite(companyId) || companyId <= 0) {
      toast.error(planeText("请选择目标企业", "Pick a target company"));
      return;
    }
    const picked = ownerItems.filter((item) => ownerSelected.has(suggestionKey(item)));
    if (picked.length === 0) return;
    if (!isPlane && !ownerReason.trim()) {
      toast.error(planeText("外网归属需要填写原因", "A reason is required for external ownership changes"));
      return;
    }
    setOwnerBusy(true);
    try {
      let result: AssetBatchResult;
      if (isPlane) {
        result = await api.batchAssetPlaneOwner(
          plane as AssetPlaneKind,
          picked.map((item) => item.ref_id ?? 0).filter((id) => id > 0),
          companyId,
          ownerScope,
        );
      } else {
        result = await api.batchAssetOwner(
          picked.map((item) => item.asset_id ?? 0).filter((id) => id > 0),
          companyId,
          ownerReason.trim(),
        );
      }
      if (result.failed > 0) {
        toast.warning(
          planeText(
            `成功 ${result.succeeded} 项，失败 ${result.failed} 项`,
            `Succeeded ${result.succeeded}, failed ${result.failed}`,
          ),
        );
      } else {
        toast.success(planeText(`已归属 ${result.succeeded} 项`, `Assigned ${result.succeeded} items`));
      }
      if (result.succeeded > 0) {
        onChanged?.();
        setRefresh((value) => value + 1);
      }
    } catch (error) {
      toast.error(String((error as Error)?.message ?? error));
    } finally {
      setOwnerBusy(false);
    }
  };

  const toggleArchive = (id: number, checked: boolean) => {
    setArchiveSelected((current) => {
      const next = new Set(current);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  };

  const applyArchiveSuggestions = async () => {
    if (!canManage || archiveBusy || archiveSelected.size === 0) return;
    if (!archiveReason.trim()) {
      toast.error(planeText("归档需要填写原因", "A reason is required to archive"));
      return;
    }
    const ids = Array.from(archiveSelected);
    setArchiveBusy(true);
    try {
      const reason = archiveReason.trim();
      let result: AssetBatchResult;
      if (isPlane) {
        result = await api.batchArchiveAssetPlaneItems(plane as AssetPlaneKind, ids, true, reason, ownerScope);
      } else {
        result = await api.batchArchiveAssets(ids, true, reason);
      }
      if (result.failed > 0) {
        toast.warning(
          planeText(
            `成功 ${result.succeeded} 项，失败 ${result.failed} 项`,
            `Succeeded ${result.succeeded}, failed ${result.failed}`,
          ),
        );
      } else {
        toast.success(planeText(`已归档 ${result.succeeded} 项`, `Archived ${result.succeeded} items`));
      }
      setArchiveReason("");
      if (result.succeeded > 0) {
        onChanged?.();
        setRefresh((value) => value + 1);
      }
    } catch (error) {
      toast.error(String((error as Error)?.message ?? error));
    } finally {
      setArchiveBusy(false);
    }
  };

  const selectedOwnerCompany = ownerTarget || (ownerItems[0] ? String(ownerItems[0].company_id) : "");

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-2 border-b px-5 py-3">
        <Badge variant="secondary" className="h-6 font-normal text-[11px]">
          {planeText("只读建议，不会自动写入", "Read-only suggestions, never auto-applied")}
        </Badge>
        <Button
          variant="ghost"
          size="sm"
          className="ml-auto gap-1.5"
          onClick={() => setRefresh((value) => value + 1)}
          disabled={ownerLoading || archiveLoading}
        >
          <RefreshCwIcon className={cnSpinner(ownerLoading || archiveLoading)} />
          {planeText("刷新", "Refresh")}
        </Button>
      </div>
      <div className="scrollbar-soft min-h-0 flex-1 space-y-5 overflow-y-auto px-5 py-4">
        <section>
          <div className="mb-2 flex items-center gap-2">
            <h3 className="font-medium text-xs">{planeText("建议归属", "Ownership suggestions")}</h3>
            {unassignedView && (
              <Badge variant="secondary" className="h-5 px-1.5 text-[10px] tabular-nums">
                {ownerItems.length}
              </Badge>
            )}
          </div>
          {!unassignedView ? (
            <p className="rounded-lg border border-dashed px-3 py-3 text-[11px] text-muted-foreground">
              {planeText(
                "切换到「未归属」视图后可查看未归属资产的归属建议。",
                "Switch to the Unassigned view to see ownership suggestions for unassigned assets.",
              )}
            </p>
          ) : ownerLoading && ownerItems.length === 0 ? (
            <div className="flex items-center gap-2 py-3 text-muted-foreground text-xs">
              <Loader2Icon className="size-3.5 animate-spin" />
              {planeText("加载中…", "Loading…")}
            </div>
          ) : ownerError ? (
            <div className="rounded-lg border border-destructive/25 bg-destructive/[0.04] p-3 text-destructive text-xs">
              {ownerError}
            </div>
          ) : ownerItems.length === 0 ? (
            <p className="rounded-lg border border-dashed px-3 py-3 text-[11px] text-muted-foreground">
              {planeText("当前没有可依据的归属建议。", "No ownership suggestions with evidence right now.")}
            </p>
          ) : (
            <>
              <div className="space-y-1.5">
                {ownerItems.map((item) => {
                  const key = suggestionKey(item);
                  return (
                    <label
                      key={`${key}:${item.company_id}`}
                      className="flex cursor-pointer items-start gap-2 rounded-lg border bg-card/60 px-3 py-2"
                    >
                      <Checkbox
                        className="mt-0.5"
                        disabled={!canManage}
                        checked={ownerSelected.has(key)}
                        onCheckedChange={(checked) => toggleOwner(key, checked === true)}
                      />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                          <span className="font-mono text-muted-foreground">#{item.ref_id ?? item.asset_id}</span>
                          <span className="min-w-0 max-w-[50%] truncate font-medium">{item.name || "—"}</span>
                          <span className="text-muted-foreground">→</span>
                          <span className="font-medium">{item.company_name}</span>
                          <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                            {basisLabel(item.basis)}
                          </Badge>
                          {item.confirmed && (
                            <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                              {planeText("已确认依据", "Confirmed")}
                            </Badge>
                          )}
                        </div>
                        <div className="mt-0.5 truncate text-[10px] text-muted-foreground" title={item.evidence}>
                          {item.evidence}
                        </div>
                      </div>
                    </label>
                  );
                })}
              </div>
              <div className="mt-2 flex flex-wrap items-center gap-2">
                <Select value={selectedOwnerCompany} onValueChange={setOwnerTarget}>
                  <SelectTrigger size="sm" className="h-8 w-44 text-xs">
                    <SelectValue placeholder={planeText("选择目标企业", "Target company")} />
                  </SelectTrigger>
                  <SelectContent>
                    {companies.map((company) => (
                      <SelectItem key={company.id} value={String(company.id)}>
                        {company.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {!isPlane && (
                  <Input
                    value={ownerReason}
                    onChange={(event) => setOwnerReason(event.target.value)}
                    placeholder={planeText("归属原因（必填）", "Reason (required)")}
                    className="h-8 min-w-0 flex-1 text-xs"
                  />
                )}
                <Button
                  size="sm"
                  disabled={!canManage || ownerBusy || ownerSelected.size === 0 || !selectedOwnerCompany}
                  onClick={() => void applyOwnerSuggestions()}
                >
                  {ownerBusy && <Loader2Icon className="size-3.5 animate-spin" />}
                  {planeText(`应用归属（${ownerSelected.size}）`, `Apply ownership (${ownerSelected.size})`)}
                </Button>
              </div>
            </>
          )}
        </section>

        <section>
          <div className="mb-2 flex items-center gap-2">
            <h3 className="font-medium text-xs">
              {planeText("建议归档", "Archive suggestions")}
              {archiveList && (
                <span className="ml-1.5 font-normal text-[10px] text-muted-foreground">
                  {planeText(
                    `超过 ${archiveList.threshold_days} 天未见`,
                    `Not seen for ${archiveList.threshold_days}+ days`,
                  )}
                </span>
              )}
            </h3>
            {archiveList && (
              <Badge variant="secondary" className="h-5 px-1.5 text-[10px] tabular-nums">
                {archiveList.items.length}
              </Badge>
            )}
          </div>
          {archiveLoading && !archiveList ? (
            <div className="flex items-center gap-2 py-3 text-muted-foreground text-xs">
              <Loader2Icon className="size-3.5 animate-spin" />
              {planeText("加载中…", "Loading…")}
            </div>
          ) : archiveError ? (
            <div className="rounded-lg border border-destructive/25 bg-destructive/[0.04] p-3 text-destructive text-xs">
              {archiveError}
            </div>
          ) : !archiveList || archiveList.items.length === 0 ? (
            <p className="rounded-lg border border-dashed px-3 py-3 text-[11px] text-muted-foreground">
              {planeText("当前没有长期未见的资产。", "No long-unseen assets right now.")}
            </p>
          ) : (
            <>
              <div className="space-y-1">
                {archiveList.items.map((item) => {
                  const id = item.ref_id ?? item.asset_id ?? 0;
                  return (
                    <label
                      key={id}
                      className="flex cursor-pointer items-center gap-2 rounded-lg border bg-card/60 px-3 py-1.5 text-[11px]"
                    >
                      <Checkbox
                        disabled={!canManage}
                        checked={archiveSelected.has(id)}
                        onCheckedChange={(checked) => toggleArchive(id, checked === true)}
                      />
                      <span className="font-mono text-muted-foreground">#{id}</span>
                      {item.kind && (
                        <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                          {item.kind}
                        </Badge>
                      )}
                      <span className="min-w-0 flex-1 truncate">{item.name || "—"}</span>
                      <span className="shrink-0 text-[10px] text-muted-foreground tabular-nums">
                        {item.last_seen ? formatShortDateTime(item.last_seen) : "—"}
                      </span>
                    </label>
                  );
                })}
              </div>
              <div className="mt-2 flex flex-wrap items-center gap-2">
                <Input
                  value={archiveReason}
                  onChange={(event) => setArchiveReason(event.target.value)}
                  placeholder={planeText("归档原因（必填）", "Archive reason (required)")}
                  className="h-8 min-w-0 flex-1 text-xs"
                />
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!canManage || archiveBusy || archiveSelected.size === 0 || !archiveReason.trim()}
                  onClick={() => void applyArchiveSuggestions()}
                >
                  {archiveBusy ? (
                    <Loader2Icon className="size-3.5 animate-spin" />
                  ) : (
                    <ArchiveIcon className="size-3.5" />
                  )}
                  {planeText(`归档所选（${archiveSelected.size}）`, `Archive selected (${archiveSelected.size})`)}
                </Button>
              </div>
            </>
          )}
        </section>
      </div>
    </div>
  );
}

function cnSpinner(active: boolean): string {
  return active ? "size-3.5 animate-spin" : "size-3.5";
}
