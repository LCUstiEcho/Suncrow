"use client";

import * as React from "react";

import { ChevronDownIcon, ChevronRightIcon, Loader2Icon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type { AssetIngestBatch, AssetIngestBatchItem, AssetIngestCandidate, AssetPlane, Company } from "@/lib/types";
import { cn } from "@/lib/utils";

import { AssetGovernanceAdvicePanel } from "./asset-governance-advice-panel";
import { AssetMergeDuplicatesPanel } from "./asset-merge-duplicates-panel";

const CANDIDATE_PAGE_SIZE = 50;
const BATCH_PAGE_SIZE = 30;

const STATE_TONE: Record<string, string> = {
  pending: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  promoted: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
  merged: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-400",
  rejected: "border-muted-foreground/30 bg-muted text-muted-foreground",
  superseded: "border-muted-foreground/30 bg-muted text-muted-foreground",
};

const BATCH_STATUS_TONE: Record<string, string> = {
  completed: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
  partial: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  failed: "border-destructive/30 bg-destructive/10 text-destructive",
  processing: "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-400",
};

// Candidate keys are built as `<prefix>:<reason>:<payload hash>`; these labels
// explain the known assessment reasons instead of showing the raw key.
const REASON_LABELS: Record<string, string> = {
  missing_host_location: "Missing host ownership or network location",
  missing_host_identity: "Missing host identity",
  missing_host: "Missing host",
  missing_identity_identifier: "Missing identity identifier",
  missing_domain: "Missing domain",
  missing_domain_identity: "Missing domain identity",
  missing_ip: "Missing IP address",
  missing_port: "Missing port",
  missing_service_identity: "Missing service identity",
  missing_endpoint_identity: "Missing endpoint identity",
  missing_app_identity: "Missing app identity",
  missing_app_id: "Missing app ID",
  missing_app: "Missing app",
  missing_device_id: "Missing device ID",
  missing_object_id: "Missing object ID",
  missing_tenant_id: "Missing tenant ID",
  missing_ad_domain: "Missing AD domain",
  missing_location: "Missing location",
  tenant_not_found: "Tenant not found",
};

function candidateReason(candidate: AssetIngestCandidate): string {
  const segments = (candidate.candidate_key ?? "").split(":");
  if (segments.length > 1) segments.pop();
  if (segments[0] === "candidate" || segments[0] === "conflict") segments.shift();
  const code = segments.join(":");
  if (code && REASON_LABELS[code]) return t(REASON_LABELS[code]);
  if (code.startsWith("missing_")) return code;
  return candidate.candidate_key || "";
}

function candidateTitle(candidate: AssetIngestCandidate): string {
  const payload = candidate.payload ?? {};
  const keys = [
    "name",
    "hostname",
    "fqdn",
    "domain",
    "url",
    "ip",
    "ip_address",
    "display_name",
    "user_principal_name",
    "app_name",
    "device_name",
  ];
  for (const key of keys) {
    const value = payload[key];
    if (typeof value === "string" && value.trim()) return value.trim();
  }
  return candidate.candidate_key || `#${candidate.id}`;
}

export function AssetGovernanceSheet({
  open,
  onOpenChange,
  plane,
  ownerScope,
  companies,
  onChanged,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  plane: AssetPlane;
  ownerScope: string;
  companies: Company[];
  onChanged?: () => void;
}) {
  const [tab, setTab] = React.useState("candidates");
  const canManage = ownerScope.startsWith("company:");

  // Candidates
  const [stateFilter, setStateFilter] = React.useState("pending");
  const [candidates, setCandidates] = React.useState<AssetIngestCandidate[]>([]);
  const [candidatesTotal, setCandidatesTotal] = React.useState(0);
  const [candidatesLoading, setCandidatesLoading] = React.useState(false);
  const [candidatesError, setCandidatesError] = React.useState("");
  const [candidateRefresh, setCandidateRefresh] = React.useState(0);
  const [selected, setSelected] = React.useState<Set<number>>(() => new Set());
  const [batchReason, setBatchReason] = React.useState("");
  const [batchBusy, setBatchBusy] = React.useState<"" | "promote" | "reject">("");
  const [rowBusy, setRowBusy] = React.useState<number | null>(null);
  const [rejectFor, setRejectFor] = React.useState<number | null>(null);
  const [rejectReason, setRejectReason] = React.useState("");
  const [mergeFor, setMergeFor] = React.useState<number | null>(null);
  const [mergeTarget, setMergeTarget] = React.useState("");
  const [mergeReason, setMergeReason] = React.useState("");

  // Batches
  const [batches, setBatches] = React.useState<AssetIngestBatch[]>([]);
  const [batchesTotal, setBatchesTotal] = React.useState(0);
  const [batchesLoading, setBatchesLoading] = React.useState(false);
  const [batchesError, setBatchesError] = React.useState("");
  const [batchRefresh, setBatchRefresh] = React.useState(0);
  const [expandedBatch, setExpandedBatch] = React.useState<number | null>(null);
  const [batchItems, setBatchItems] = React.useState<Record<number, AssetIngestBatchItem[]>>({});
  const [batchItemsLoading, setBatchItemsLoading] = React.useState(false);

  const ownerLabel = React.useMemo(() => {
    if (ownerScope.startsWith("company:")) {
      const id = Number(ownerScope.slice("company:".length));
      return companies.find((company) => company.id === id)?.name ?? ownerScope;
    }
    if (ownerScope === "unassigned") return t("Unassigned");
    return t("All companies");
  }, [companies, ownerScope]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: plane/owner scope changes reset local state.
  React.useEffect(() => {
    setSelected(new Set());
    setRejectFor(null);
    setRejectReason("");
    setMergeFor(null);
    setMergeTarget("");
    setMergeReason("");
    setExpandedBatch(null);
    setBatchItems({});
    setCandidates([]);
    setBatches([]);
  }, [plane, ownerScope]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: candidateRefresh is an explicit reload trigger.
  React.useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setCandidatesLoading(true);
    setCandidatesError("");
    api
      .assetPlaneCandidates(plane, {
        ownerScope,
        state: stateFilter === "all" ? "" : stateFilter,
        limit: CANDIDATE_PAGE_SIZE,
      })
      .then((result) => {
        if (cancelled) return;
        setCandidates(result.candidates);
        setCandidatesTotal(result.total);
      })
      .catch((error) => {
        if (cancelled) return;
        setCandidates([]);
        setCandidatesTotal(0);
        setCandidatesError(String((error as Error)?.message ?? error));
      })
      .finally(() => {
        if (!cancelled) setCandidatesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, plane, ownerScope, stateFilter, candidateRefresh]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: batchRefresh is an explicit reload trigger.
  React.useEffect(() => {
    if (!open || tab !== "batches") return;
    let cancelled = false;
    setBatchesLoading(true);
    setBatchesError("");
    api
      .assetPlaneIngestBatches(plane, { ownerScope, limit: BATCH_PAGE_SIZE })
      .then((result) => {
        if (cancelled) return;
        setBatches(result.batches);
        setBatchesTotal(result.total);
      })
      .catch((error) => {
        if (cancelled) return;
        setBatches([]);
        setBatchesTotal(0);
        setBatchesError(String((error as Error)?.message ?? error));
      })
      .finally(() => {
        if (!cancelled) setBatchesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, tab, plane, ownerScope, batchRefresh]);

  React.useEffect(() => {
    if (expandedBatch == null || batchItems[expandedBatch]) return;
    let cancelled = false;
    setBatchItemsLoading(true);
    api
      .assetPlaneIngestBatchItems(plane, ownerScope, expandedBatch)
      .then((result) => {
        if (cancelled) return;
        setBatchItems((current) => ({ ...current, [expandedBatch]: result.items }));
      })
      .catch((error) => {
        if (!cancelled) {
          toast.error(t("Failed to load batch items: {error}", { error: String((error as Error)?.message ?? error) }));
        }
      })
      .finally(() => {
        if (!cancelled) setBatchItemsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [expandedBatch, batchItems, plane, ownerScope]);

  const toggleSelect = (id: number, checked: boolean) => {
    setSelected((current) => {
      const next = new Set(current);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  };

  const reloadCandidates = () => setCandidateRefresh((value) => value + 1);

  const resolveOne = async (
    candidate: AssetIngestCandidate,
    action: "promote" | "reject" | "merge",
    extra?: { target?: number; reason?: string },
  ) => {
    if (!canManage) return;
    setRowBusy(candidate.id);
    try {
      await api.resolveAssetCandidate(plane, ownerScope, candidate.id, {
        action,
        target_ref_id: extra?.target,
        reason: extra?.reason ?? "",
      });
      toast.success(t("Candidate processed"));
      setRejectFor(null);
      setRejectReason("");
      setMergeFor(null);
      setMergeTarget("");
      setMergeReason("");
      reloadCandidates();
      onChanged?.();
    } catch (error) {
      toast.error(t("Failed to process candidate: {error}", { error: String((error as Error)?.message ?? error) }));
    } finally {
      setRowBusy(null);
    }
  };

  const resolveBatch = async (action: "promote" | "reject") => {
    if (!canManage || selected.size === 0) return;
    const reason = batchReason.trim();
    if (action === "reject" && !reason) {
      toast.error(t("A reason is required for rejection"));
      return;
    }
    setBatchBusy(action);
    try {
      const result = await api.resolveAssetCandidatesBatch(plane, ownerScope, {
        action,
        ids: Array.from(selected),
        reason,
      });
      if (result.failed > 0) {
        toast.warning(
          t("Processed {succeeded}, failed {failed}", { succeeded: result.succeeded, failed: result.failed }),
        );
      } else {
        toast.success(t("Processed {count} candidates", { count: result.succeeded }));
      }
      setSelected(new Set());
      setBatchReason("");
      reloadCandidates();
      onChanged?.();
    } catch (error) {
      toast.error(t("Failed to process candidates: {error}", { error: String((error as Error)?.message ?? error) }));
    } finally {
      setBatchBusy("");
    }
  };

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 sm:max-w-3xl">
        <SheetHeader className="border-b px-5 py-4">
          <SheetTitle className="flex flex-wrap items-center gap-2 text-base">
            {t("Import & governance")}
            <Badge variant="secondary" className="h-5 px-2 font-normal text-[11px]">
              {ownerLabel}
            </Badge>
          </SheetTitle>
          <SheetDescription className="mt-1 text-xs">
            {t("Review pending candidates, apply operator corrections, and inspect ingest batches.")}
          </SheetDescription>
        </SheetHeader>
        <Tabs value={tab} onValueChange={setTab} className="flex min-h-0 flex-1 flex-col">
          <div className="border-b px-5 py-2">
            <TabsList>
              <TabsTrigger value="candidates">
                {t("Pending candidates")}
                {candidatesTotal > 0 && (
                  <span className="ml-1 rounded bg-muted px-1.5 py-0.5 text-[10px] tabular-nums">
                    {candidatesTotal}
                  </span>
                )}
              </TabsTrigger>
              {plane !== "external" && <TabsTrigger value="duplicates">{t("Suspected duplicates")}</TabsTrigger>}
              <TabsTrigger value="advice">{t("Ownership & archive")}</TabsTrigger>
              <TabsTrigger value="batches">{t("Ingest batches")}</TabsTrigger>
            </TabsList>
          </div>

          <TabsContent value="candidates" className="mt-0 flex min-h-0 flex-1 flex-col">
            <div className="flex flex-wrap items-center gap-2 border-b px-5 py-3">
              <Select
                value={stateFilter}
                onValueChange={(value) => {
                  setStateFilter(value);
                  setSelected(new Set());
                }}
              >
                <SelectTrigger size="sm" className="h-8 w-32 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="pending">{t("Pending")}</SelectItem>
                  <SelectItem value="promoted">{t("Promoted")}</SelectItem>
                  <SelectItem value="merged">{t("Merged")}</SelectItem>
                  <SelectItem value="rejected">{t("Rejected")}</SelectItem>
                  <SelectItem value="superseded">{t("Superseded")}</SelectItem>
                  <SelectItem value="all">{t("All states")}</SelectItem>
                </SelectContent>
              </Select>
              <Badge variant="secondary" className="h-6 font-normal text-[11px] tabular-nums">
                {t("{count} candidates", { count: candidatesTotal })}
              </Badge>
              <Button
                variant="ghost"
                size="sm"
                className="ml-auto gap-1.5"
                onClick={reloadCandidates}
                disabled={candidatesLoading}
              >
                <RefreshCwIcon className={cn("size-3.5", candidatesLoading && "animate-spin")} />
                {t("Refresh")}
              </Button>
            </div>
            {!canManage && (
              <div className="border-b bg-amber-500/[0.06] px-5 py-2 text-[11px] text-amber-700 dark:text-amber-400">
                {t("Select a specific company to manage candidates.")}
              </div>
            )}
            {selected.size > 0 && canManage && (
              <div className="flex flex-wrap items-center gap-2 border-b bg-muted/20 px-5 py-2.5">
                <span className="text-xs font-medium">{t("Selected {count}", { count: selected.size })}</span>
                <Input
                  value={batchReason}
                  onChange={(event) => setBatchReason(event.target.value)}
                  placeholder={t("Reason (required for rejection)")}
                  className="h-8 min-w-0 flex-1 text-xs"
                />
                <Button size="sm" disabled={batchBusy !== ""} onClick={() => void resolveBatch("promote")}>
                  {t("Promote")}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={batchBusy !== ""}
                  onClick={() => void resolveBatch("reject")}
                >
                  {t("Reject")}
                </Button>
              </div>
            )}
            <div className="scrollbar-soft min-h-0 flex-1 overflow-y-auto px-5 py-4">
              {candidatesLoading && candidates.length === 0 ? (
                <div className="flex items-center gap-2 py-6 text-muted-foreground text-xs">
                  <Loader2Icon className="size-3.5 animate-spin" />
                  {t("Loading…")}
                </div>
              ) : candidatesError ? (
                <div className="rounded-lg border border-destructive/25 bg-destructive/[0.04] p-3 text-destructive text-xs">
                  {candidatesError}
                </div>
              ) : candidates.length === 0 ? (
                <p className="rounded-lg border border-dashed px-3 py-6 text-center text-muted-foreground text-xs">
                  {t("No candidates in this state.")}
                </p>
              ) : (
                <div className="space-y-2">
                  {candidates.map((candidate) => {
                    const pending = candidate.state === "pending";
                    const busy = rowBusy === candidate.id;
                    return (
                      <div key={candidate.id} className="rounded-xl border bg-card/60 p-3">
                        <div className="flex items-start gap-2.5">
                          {canManage && pending && (
                            <Checkbox
                              className="mt-0.5"
                              checked={selected.has(candidate.id)}
                              onCheckedChange={(checked) => toggleSelect(candidate.id, checked === true)}
                            />
                          )}
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Badge variant="secondary" className="h-5 px-1.5 font-mono text-[10px]">
                                {candidate.kind}
                              </Badge>
                              <span className="min-w-0 max-w-full truncate font-medium text-xs">
                                {candidateTitle(candidate)}
                              </span>
                              <Badge
                                variant="outline"
                                className={cn("h-5 px-1.5 text-[10px]", STATE_TONE[candidate.state])}
                              >
                                {candidate.state}
                              </Badge>
                              <span className="ml-auto shrink-0 text-[10px] text-muted-foreground tabular-nums">
                                {Math.round((candidate.confidence ?? 0) * 100)}%
                              </span>
                            </div>
                            <div
                              className="mt-1 truncate text-[11px] text-muted-foreground"
                              title={candidate.candidate_key}
                            >
                              {candidateReason(candidate)}
                            </div>
                            <div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-[10px] text-muted-foreground">
                              <span>
                                {candidate.source_kind || "—"}
                                {candidate.source_id ? ` · ${candidate.source_id}` : ""}
                              </span>
                              <span className="tabular-nums">{formatShortDateTime(candidate.updated_at)}</span>
                              {candidate.resolved_ref_id ? (
                                <span className="font-mono tabular-nums">#{candidate.resolved_ref_id}</span>
                              ) : null}
                            </div>
                            {!pending && (candidate.resolution_reason || candidate.resolved_by) && (
                              <div className="mt-1 text-[11px]">
                                {candidate.resolved_by && (
                                  <span className="text-muted-foreground">{candidate.resolved_by}: </span>
                                )}
                                <span>{candidate.resolution_reason || "—"}</span>
                              </div>
                            )}
                          </div>
                        </div>
                        {pending && canManage && (
                          <div className="mt-2">
                            <div className="flex flex-wrap gap-1.5">
                              <Button
                                size="sm"
                                variant="outline"
                                className="h-7"
                                disabled={busy}
                                onClick={() => void resolveOne(candidate, "promote")}
                              >
                                {t("Promote")}
                              </Button>
                              <Button
                                size="sm"
                                variant="outline"
                                className="h-7"
                                disabled={busy}
                                onClick={() => {
                                  setMergeFor(mergeFor === candidate.id ? null : candidate.id);
                                  setRejectFor(null);
                                }}
                              >
                                {t("Merge")}
                              </Button>
                              <Button
                                size="sm"
                                variant="outline"
                                className="h-7"
                                disabled={busy}
                                onClick={() => {
                                  setRejectFor(rejectFor === candidate.id ? null : candidate.id);
                                  setMergeFor(null);
                                }}
                              >
                                {t("Reject")}
                              </Button>
                            </div>
                            {rejectFor === candidate.id && (
                              <div className="mt-2 flex flex-col gap-2 rounded-lg border bg-muted/20 p-2">
                                <Textarea
                                  value={rejectReason}
                                  onChange={(event) => setRejectReason(event.target.value)}
                                  placeholder={t("Reason for rejection (required)")}
                                  className="min-h-16 text-xs"
                                />
                                <div className="flex justify-end gap-1.5">
                                  <Button size="sm" variant="ghost" className="h-7" onClick={() => setRejectFor(null)}>
                                    {t("Cancel")}
                                  </Button>
                                  <Button
                                    size="sm"
                                    variant="destructive"
                                    className="h-7"
                                    disabled={busy || !rejectReason.trim()}
                                    onClick={() => void resolveOne(candidate, "reject", { reason: rejectReason })}
                                  >
                                    {busy && <Loader2Icon className="size-3.5 animate-spin" />}
                                    {t("Confirm rejection")}
                                  </Button>
                                </div>
                              </div>
                            )}
                            {mergeFor === candidate.id && (
                              <div className="mt-2 flex flex-col gap-2 rounded-lg border bg-muted/20 p-2">
                                <Input
                                  value={mergeTarget}
                                  onChange={(event) => setMergeTarget(event.target.value)}
                                  placeholder={t("Target asset ref id")}
                                  inputMode="numeric"
                                  className="h-8 text-xs"
                                />
                                <Input
                                  value={mergeReason}
                                  onChange={(event) => setMergeReason(event.target.value)}
                                  placeholder={t("Reason (optional)")}
                                  className="h-8 text-xs"
                                />
                                <div className="flex justify-end gap-1.5">
                                  <Button size="sm" variant="ghost" className="h-7" onClick={() => setMergeFor(null)}>
                                    {t("Cancel")}
                                  </Button>
                                  <Button
                                    size="sm"
                                    className="h-7"
                                    disabled={busy || !/^\d+$/.test(mergeTarget.trim())}
                                    onClick={() =>
                                      void resolveOne(candidate, "merge", {
                                        target: Number(mergeTarget.trim()),
                                        reason: mergeReason,
                                      })
                                    }
                                  >
                                    {busy && <Loader2Icon className="size-3.5 animate-spin" />}
                                    {t("Confirm merge")}
                                  </Button>
                                </div>
                              </div>
                            )}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </TabsContent>

          <TabsContent value="batches" className="mt-0 flex min-h-0 flex-1 flex-col">
            <div className="flex items-center gap-2 border-b px-5 py-3">
              <Badge variant="secondary" className="h-6 font-normal text-[11px] tabular-nums">
                {t("{count} batches", { count: batchesTotal })}
              </Badge>
              <Button
                variant="ghost"
                size="sm"
                className="ml-auto gap-1.5"
                onClick={() => {
                  setBatchItems({});
                  setBatchRefresh((value) => value + 1);
                }}
                disabled={batchesLoading}
              >
                <RefreshCwIcon className={cn("size-3.5", batchesLoading && "animate-spin")} />
                {t("Refresh")}
              </Button>
            </div>
            <div className="scrollbar-soft min-h-0 flex-1 overflow-y-auto px-5 py-4">
              {batchesLoading && batches.length === 0 ? (
                <div className="flex items-center gap-2 py-6 text-muted-foreground text-xs">
                  <Loader2Icon className="size-3.5 animate-spin" />
                  {t("Loading…")}
                </div>
              ) : batchesError ? (
                <div className="rounded-lg border border-destructive/25 bg-destructive/[0.04] p-3 text-destructive text-xs">
                  {batchesError}
                </div>
              ) : batches.length === 0 ? (
                <p className="rounded-lg border border-dashed px-3 py-6 text-center text-muted-foreground text-xs">
                  {t("No ingest batches yet.")}
                </p>
              ) : (
                <div className="space-y-2">
                  {batches.map((batch) => {
                    const expanded = expandedBatch === batch.id;
                    const items = batchItems[batch.id];
                    return (
                      <div key={batch.id} className="rounded-xl border bg-card/60">
                        <button
                          type="button"
                          className="flex w-full items-center gap-2 px-3 py-2.5 text-left"
                          onClick={() => setExpandedBatch(expanded ? null : batch.id)}
                        >
                          {expanded ? (
                            <ChevronDownIcon className="size-3.5 shrink-0 text-muted-foreground" />
                          ) : (
                            <ChevronRightIcon className="size-3.5 shrink-0 text-muted-foreground" />
                          )}
                          <Badge
                            variant="outline"
                            className={cn("h-5 shrink-0 px-1.5 text-[10px]", BATCH_STATUS_TONE[batch.status])}
                          >
                            {batch.status}
                          </Badge>
                          <span className="min-w-0 truncate font-medium text-xs">
                            #{batch.id} · {batch.source_kind || "—"}
                          </span>
                          <span className="ml-auto shrink-0 text-[11px] text-muted-foreground tabular-nums">
                            {batch.item_count} {t("items")} · {formatShortDateTime(batch.started_at)}
                          </span>
                        </button>
                        {batch.error && (
                          <div className="border-t px-3 py-2 text-[11px] text-destructive">{batch.error}</div>
                        )}
                        {expanded && (
                          <div className="border-t px-3 py-2.5">
                            {batchItemsLoading && !items ? (
                              <div className="flex items-center gap-2 text-muted-foreground text-xs">
                                <Loader2Icon className="size-3.5 animate-spin" />
                                {t("Loading…")}
                              </div>
                            ) : items && items.length > 0 ? (
                              <div className="space-y-1">
                                {items.map((item) => (
                                  <div
                                    key={item.id}
                                    className="flex flex-wrap items-center gap-x-2 gap-y-0.5 rounded-lg bg-muted/20 px-2 py-1.5 text-[11px]"
                                  >
                                    <span className="font-mono text-muted-foreground tabular-nums">
                                      #{item.ordinal}
                                    </span>
                                    <span className="font-medium">{item.kind}</span>
                                    <Badge variant="secondary" className="h-4 px-1.5 text-[10px]">
                                      {item.outcome}
                                    </Badge>
                                    {item.asset_ref_id ? (
                                      <span className="text-muted-foreground">→ #{item.asset_ref_id}</span>
                                    ) : null}
                                    {item.candidate_id ? (
                                      <span className="text-muted-foreground">candidate #{item.candidate_id}</span>
                                    ) : null}
                                    {item.warnings && item.warnings.length > 0 ? (
                                      <span className="text-amber-600 dark:text-amber-400">
                                        {item.warnings.length} {t("warnings")}
                                      </span>
                                    ) : null}
                                  </div>
                                ))}
                              </div>
                            ) : (
                              <div className="text-muted-foreground text-xs">
                                {t("No items recorded for this batch.")}
                              </div>
                            )}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </TabsContent>

          {plane !== "external" && (
            <TabsContent value="duplicates" className="mt-0 flex min-h-0 flex-1 flex-col">
              <AssetMergeDuplicatesPanel
                plane={plane}
                ownerScope={ownerScope}
                canManage={canManage}
                active={open && tab === "duplicates"}
                onChanged={onChanged}
              />
            </TabsContent>
          )}

          <TabsContent value="advice" className="mt-0 flex min-h-0 flex-1 flex-col">
            <AssetGovernanceAdvicePanel
              plane={plane}
              ownerScope={ownerScope}
              canManage={canManage}
              active={open && tab === "advice"}
              companies={companies}
              onChanged={onChanged}
            />
          </TabsContent>
        </Tabs>
      </SheetContent>
    </Sheet>
  );
}
