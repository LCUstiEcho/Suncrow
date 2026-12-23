"use client";

import * as React from "react";

import { useSearchParams } from "next/navigation";

import {
  ArrowLeftRightIcon,
  BugIcon,
  CircleAlertIcon,
  DownloadIcon,
  EyeIcon,
  FileArchiveIcon,
  GaugeIcon,
  ListChecksIcon,
  PauseIcon,
  PlayIcon,
  RefreshCwIcon,
  SquareIcon,
} from "lucide-react";
import { toast } from "sonner";

import { BackLink } from "@/components/back-link";
import { StatCard } from "@/components/stat-card";
import { DEFAULT_TABLE_PAGE_SIZE, TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { apiFetch } from "@/lib/api-fetch";
import { formatBytes } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import type {
  ScanArtifact,
  ScanAssetDiffFieldChange,
  ScanCandidate,
  ScanJob,
  ScanJobAssetDiff,
  ScanJobNodeUsage,
  ScanObservation,
  ScanStep,
  ScanWorkItem,
} from "@/lib/types";
import { cn } from "@/lib/utils";
import { useAuth } from "@/providers/auth-provider";

import {
  JsonBlock,
  SCAN_JOB_STATUS_META,
  ScanAssetPlaneBadge,
  ScanSourceBadge,
  ScanStatusBadge,
  ScanTime,
  scanTargets,
} from "../../_components/scan-shared";

const TERMINAL = new Set(["completed", "partial", "failed", "cancelled"]);

const OBSERVATION_VIEWS = [
  { value: "all", label: "All", params: {} },
  { value: "urls", label: "URLs", params: { kind: "endpoint" } },
  { value: "crawler", label: "Crawler", params: { engine: "katana,rad" } },
  { value: "sensitive", label: "Sensitive", params: { kind: "candidate", category: "secret" } },
  { value: "directory", label: "Directory", params: { engine: "ffuf" } },
] as const;

type ObservationView = (typeof OBSERVATION_VIEWS)[number]["value"];

async function fetchScanObservations(jobID: number, view: ObservationView, offset: number, limit: number) {
  const sp = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  const selected = OBSERVATION_VIEWS.find((item) => item.value === view);
  for (const [key, value] of Object.entries(selected?.params ?? {})) {
    sp.set(key, String(value));
  }
  const res = await apiFetch(`/scan/jobs/${jobID}/observations?${sp.toString()}`);
  if (!res.ok) {
    const payload = (await res.json().catch(() => ({}))) as { error?: unknown };
    throw new Error(typeof payload.error === "string" ? payload.error : `${res.status} ${res.statusText}`);
  }
  return (await res.json()) as { observations: ScanObservation[]; total: number };
}

export default function ScanJobDetailPage() {
  const params = useSearchParams();
  const { can } = useAuth();
  const canOperate = can("operate");
  const jobID = Number(params.get("id") ?? 0);
  const [job, setJob] = React.useState<ScanJob | null>(null);
  const [steps, setSteps] = React.useState<ScanStep[]>([]);
  const [items, setItems] = React.useState<ScanWorkItem[]>([]);
  const [jobNodes, setJobNodes] = React.useState<ScanJobNodeUsage[]>([]);
  const [observations, setObservations] = React.useState<ScanObservation[]>([]);
  const [obsTotal, setObsTotal] = React.useState(0);
  const [obsView, setObsView] = React.useState<ObservationView>("all");
  const [obsPage, setObsPage] = React.useState(1);
  const [obsPageSize, setObsPageSize] = React.useState(DEFAULT_TABLE_PAGE_SIZE);
  const [candidates, setCandidates] = React.useState<ScanCandidate[]>([]);
  const [candidateCategory, setCandidateCategory] = React.useState("all");
  const [showDuplicates, setShowDuplicates] = React.useState(false);
  const [artifacts, setArtifacts] = React.useState<ScanArtifact[]>([]);
  const [jobOptions, setJobOptions] = React.useState<ScanJob[]>([]);
  const [baseJobID, setBaseJobID] = React.useState(0);
  const [diff, setDiff] = React.useState<ScanJobAssetDiff | null>(null);
  const [diffLoading, setDiffLoading] = React.useState(false);
  const [diffFilter, setDiffFilter] = React.useState<"all" | "added" | "changed" | "removed">("all");
  const [diffField, setDiffField] = React.useState("");
  const [networkScopeName, setNetworkScopeName] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState("");
  const [selectedItem, setSelectedItem] = React.useState<ScanWorkItem | null>(null);
  const [selectedData, setSelectedData] = React.useState<{
    title: string;
    value: unknown;
    changes?: ScanAssetDiffFieldChange[];
  } | null>(null);

  const visibleCandidates = React.useMemo(
    () =>
      candidates.filter(
        (candidate) =>
          (showDuplicates || !candidate.duplicate_of) &&
          (candidateCategory === "all" || (candidate.category || "vulnerability") === candidateCategory),
      ),
    [candidates, candidateCategory, showDuplicates],
  );
  const itemsPagination = useClientPagination(items, String(jobID));
  const diffPagination = useClientPagination(diff?.items ?? [], `${diffFilter}|${diffField}|${baseJobID}`);
  const candidatesPagination = useClientPagination(visibleCandidates, `${candidateCategory}|${showDuplicates}`);
  const nodeNameByID = React.useMemo(() => new Map(jobNodes.map((node) => [node.node_id, node.node_name])), [jobNodes]);
  const nodeName = React.useCallback(
    (id?: number | null) => (id ? (nodeNameByID.get(id) ?? `#${id}`) : "—"),
    [nodeNameByID],
  );
  const dataChangesPagination = useClientPagination(
    selectedData?.changes ?? [],
    `${selectedData?.title ?? ""}:${selectedData?.changes?.length ?? 0}`,
  );

  const load = React.useCallback(async () => {
    if (!jobID) return;
    try {
      const [detail, obs, cand, art] = await Promise.all([
        api.scanJob(jobID),
        fetchScanObservations(jobID, obsView, (obsPage - 1) * obsPageSize, obsPageSize),
        api.scanJobCandidates(jobID, 200, true),
        api.scanJobArtifacts(jobID),
      ]);
      setJob(detail.job);
      setSteps(detail.steps ?? []);
      setItems(detail.work_items ?? []);
      setJobNodes(detail.nodes ?? []);
      const nextObsTotal = obs.total ?? 0;
      if (nextObsTotal === 0 && obsPage > 1) {
        setObsPage(1);
      } else if (nextObsTotal > 0 && (obsPage - 1) * obsPageSize >= nextObsTotal) {
        setObsPage(Math.max(1, Math.ceil(nextObsTotal / obsPageSize)));
      }
      setObservations(obs.observations ?? []);
      setObsTotal(nextObsTotal);
      setCandidates(cand.candidates ?? []);
      setArtifacts(art.artifacts ?? []);
    } catch (err) {
      toast.error(t("Failed to load scan job: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, [jobID, obsView, obsPage, obsPageSize]);

  React.useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  const exportObservations = React.useCallback(async () => {
    try {
      const sp = new URLSearchParams({ limit: "500", format: "csv" });
      const selected = OBSERVATION_VIEWS.find((item) => item.value === obsView);
      for (const [key, value] of Object.entries(selected?.params ?? {})) {
        sp.set(key, String(value));
      }
      const res = await apiFetch(`/scan/jobs/${jobID}/observations?${sp.toString()}`);
      if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = `scan-job-${jobID}-observations.csv`;
      link.click();
      URL.revokeObjectURL(url);
    } catch (err) {
      toast.error((err as Error).message);
    }
  }, [jobID, obsView]);
  React.useEffect(() => setVisibleInterval(load, 4000), [load]);

  const jobAssetPlane = job?.asset_plane;
  const jobNetworkScopeID = job?.network_scope_id;
  const jobCompanyID = job?.company_id;
  React.useEffect(() => {
    if (jobAssetPlane !== "intranet" || !jobNetworkScopeID) {
      setNetworkScopeName("");
      return;
    }
    let cancelled = false;
    const ownerScope = jobCompanyID ? `company:${jobCompanyID}` : "unassigned";
    api
      .assetPlaneNetworkScopes("intranet", ownerScope, true)
      .then((res) => {
        if (cancelled) return;
        const match = (res.items ?? []).find((scope) => scope.id === jobNetworkScopeID);
        setNetworkScopeName(match?.name || `#${jobNetworkScopeID}`);
      })
      .catch(() => {
        if (!cancelled) setNetworkScopeName(`#${jobNetworkScopeID}`);
      });
    return () => {
      cancelled = true;
    };
  }, [jobAssetPlane, jobCompanyID, jobNetworkScopeID]);

  const companyID = job?.company_id;
  const jobReady = job !== null;
  React.useEffect(() => {
    if (!jobID || !jobReady) {
      setJobOptions([]);
      return;
    }
    let cancelled = false;
    const loadOptions = async () => {
      try {
        const jobs = await api.scanJobs({ limit: 200, company_id: companyID });
        if (!cancelled) setJobOptions(jobs.jobs ?? []);
      } catch {
        // The detail view remains usable when the baseline list is unavailable.
      }
    };
    void loadOptions();
    const stop = setVisibleInterval(loadOptions, 30000);
    return () => {
      cancelled = true;
      stop();
    };
  }, [companyID, jobID, jobReady]);

  const baseCandidates = React.useMemo(
    () =>
      jobOptions.filter(
        (candidate) => candidate.id !== jobID && (!job?.company_id || candidate.company_id === job.company_id),
      ),
    [job?.company_id, jobID, jobOptions],
  );

  React.useEffect(() => {
    if (!job) return;
    if (baseJobID && baseCandidates.some((candidate) => candidate.id === baseJobID)) return;
    setBaseJobID(baseCandidates[0]?.id ?? 0);
    setDiffField("");
    setDiffFilter("all");
  }, [baseCandidates, baseJobID, job]);

  React.useEffect(() => {
    let cancelled = false;
    if (!jobID || !baseJobID) {
      setDiff(null);
      setDiffLoading(false);
      return;
    }
    const run = async (notify: boolean) => {
      if (notify) {
        setDiff(null);
        setDiffLoading(true);
      }
      try {
        const result = await api.scanJobDiff(jobID, baseJobID, {
          change: diffFilter,
          field: diffField,
        });
        if (!cancelled) setDiff(result.diff);
      } catch (err) {
        if (notify && !cancelled) {
          toast.error(t("Failed to load asset changes: {error}", { error: (err as Error).message }));
        }
      } finally {
        if (notify && !cancelled) setDiffLoading(false);
      }
    };
    void run(true);
    const stop = setVisibleInterval(() => run(false), 4000);
    return () => {
      cancelled = true;
      stop();
    };
  }, [baseJobID, diffField, diffFilter, jobID]);

  const act = async (key: string, fn: () => Promise<unknown>, ok: string) => {
    setBusy(key);
    try {
      await fn();
      toast.success(ok);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setBusy("");
    }
  };

  if (!jobID) {
    return <div className="text-muted-foreground text-sm">{t("Scan job id is missing.")}</div>;
  }
  if (loading && !job) {
    return (
      <div className="space-y-3">
        <Skeleton className="h-10 w-72" />
        <Skeleton className="h-28 rounded-xl" />
        <Skeleton className="h-72 rounded-xl" />
      </div>
    );
  }
  if (!job) {
    return (
      <div>
        <p className="text-muted-foreground text-sm">{t("Scan job not found.")}</p>
        <BackLink fallback="/scan/jobs" label={t("Back to scan jobs")} className="mt-3 text-sm" />
      </div>
    );
  }

  const done = items.filter((i) => ["succeeded", "failed", "expired", "cancelled"].includes(i.state)).length;
  const pct = items.length > 0 ? Math.round((done / items.length) * 100) : SCAN_JOB_STATUS_META[job.status].progress;
  const failed = items.filter((i) => i.state === "failed" || i.state === "expired");
  const targets = scanTargets(job.scope_snapshot as Record<string, unknown> | undefined);
  const filteredDiffItems = diff?.items ?? [];
  let diffEmptyMessage = t("No differences against the selected baseline.");
  if (baseCandidates.length === 0) {
    diffEmptyMessage = t("No other scan jobs are available for comparison.");
  } else if (diffField) {
    diffEmptyMessage = t("No changes in the selected field.");
  } else if (diffFilter !== "all") {
    diffEmptyMessage = t("No matching changes in this category.");
  }

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <BackLink fallback="/scan/jobs" label={t("Scan jobs")} className="mb-1" />
          <h1 className="flex flex-wrap items-center gap-2 font-semibold text-xl">
            <span className="truncate">{job.name}</span>
            <span className="font-mono text-muted-foreground text-sm">#{job.id}</span>
            <ScanStatusBadge status={job.status} />
            <ScanSourceBadge source={job.target_source} />
            <ScanAssetPlaneBadge
              plane={job.asset_plane}
              networkScopeId={job.network_scope_id}
              networkScopeName={networkScopeName}
            />
          </h1>
          <p className="mt-1 text-muted-foreground text-xs">
            {job.profile_name || t("No workflow")} · {t("Created")} <ScanTime value={job.created_at} /> · {t("Started")}{" "}
            <ScanTime value={job.started_at} />
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCwIcon className="size-4" />
          </Button>
          {canOperate && job.status === "draft" && (
            <Button
              size="sm"
              disabled={!!busy}
              onClick={() => act("start", () => api.scanStartJob(job.id), t("Scan started"))}
            >
              <PlayIcon className="size-4" /> {t("Start")}
            </Button>
          )}
          {canOperate && job.status === "running" && (
            <Button
              size="sm"
              variant="outline"
              disabled={!!busy}
              onClick={() => act("pause", () => api.scanPauseJob(job.id), t("Scan paused"))}
            >
              <PauseIcon className="size-4" /> {t("Pause")}
            </Button>
          )}
          {canOperate && job.status === "paused" && (
            <Button
              size="sm"
              disabled={!!busy}
              onClick={() => act("resume", () => api.scanResumeJob(job.id), t("Scan resumed"))}
            >
              <PlayIcon className="size-4" /> {t("Resume")}
            </Button>
          )}
          {canOperate && !TERMINAL.has(job.status) && job.status !== "paused" && (
            <Button
              size="sm"
              variant="destructive"
              disabled={!!busy}
              onClick={() => act("cancel", () => api.scanCancelJob(job.id), t("Scan cancelled"))}
            >
              <SquareIcon className="size-4" /> {t("Cancel")}
            </Button>
          )}
        </div>
      </div>

      {job.error && (
        <div className="mb-4 flex items-start gap-2 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-destructive text-sm">
          <CircleAlertIcon className="mt-0.5 size-4 shrink-0" />
          <span>{job.error}</span>
        </div>
      )}
      {failed.length > 0 && (
        <div className="mb-4 flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/5 p-3 text-amber-700 text-sm dark:text-amber-400">
          <CircleAlertIcon className="mt-0.5 size-4 shrink-0" />
          <span>
            {t(
              "{count} work items failed or expired. Open the work item for the engine error; retry policy is shown per step.",
              {
                count: failed.length,
              },
            )}
          </span>
        </div>
      )}

      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard
          label={t("Progress")}
          value={`${pct}%`}
          hint={t("{done}/{total} work items", { done, total: items.length })}
          tone="sky"
          icon={<GaugeIcon className="size-4" />}
        />
        <StatCard
          label={t("Observations")}
          value={String(obsTotal)}
          hint={t("normalized history")}
          icon={<EyeIcon className="size-4" />}
        />
        <StatCard
          label={t("Candidates")}
          value={String(candidates.length)}
          hint={t("unverified hints")}
          tone="amber"
          icon={<BugIcon className="size-4" />}
        />
        <StatCard
          label={t("Artifacts")}
          value={String(artifacts.length)}
          hint={t("downloadable references")}
          tone="emerald"
          icon={<FileArchiveIcon className="size-4" />}
        />
      </div>

      <Card className="mb-4 py-3">
        <CardContent className="space-y-2 px-4">
          <div className="flex items-center justify-between text-xs">
            <span className="text-muted-foreground">
              {t("Node placement")}: <span className="font-mono text-foreground">{job.node_placement}</span>
              {job.allow_remote_overflow ? ` · ${t("remote overflow allowed")}` : ""}
            </span>
            <span className="font-medium tabular-nums">{pct}%</span>
          </div>
          <Progress value={pct} className="h-2" />
          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
            <span className="text-muted-foreground">{t("Actual nodes")}:</span>
            {jobNodes.length > 0 ? (
              jobNodes.map((node) => (
                <Badge key={node.node_id} variant="secondary" className="text-[10px]" title={node.node_kind}>
                  {node.node_name}
                  <span className="ml-1 opacity-70">
                    {node.running > 0
                      ? t("{count} running", { count: node.running })
                      : t("{count} runs", { count: node.runs })}
                  </span>
                </Badge>
              ))
            ) : (
              <span className="text-muted-foreground">{t("Not assigned yet")}</span>
            )}
          </div>
          <div className="flex flex-wrap gap-1.5 pt-1">
            {targets.slice(0, 8).map((target) => (
              <Badge key={target} variant="secondary" className="max-w-full font-mono text-[10px]">
                <span className="truncate">{target}</span>
              </Badge>
            ))}
            {targets.length > 8 && (
              <Badge variant="outline" className="text-[10px]">
                +{targets.length - 8}
              </Badge>
            )}
          </div>
        </CardContent>
      </Card>

      <Tabs defaultValue="overview">
        <TabsList className="flex h-auto flex-wrap justify-start">
          <TabsTrigger value="overview">{t("Stages & work")}</TabsTrigger>
          <TabsTrigger value="diff">
            <ArrowLeftRightIcon className="size-3.5" /> {t("Asset changes")}
          </TabsTrigger>
          <TabsTrigger value="observations">
            {t("Observations")} ({obsTotal})
          </TabsTrigger>
          <TabsTrigger value="candidates">
            {t("Candidates")} ({candidates.length})
          </TabsTrigger>
          <TabsTrigger value="artifacts">
            {t("Artifacts")} ({artifacts.length})
          </TabsTrigger>
          <TabsTrigger value="config">{t("Configuration")}</TabsTrigger>
        </TabsList>

        <TabsContent value="overview" className="mt-4 space-y-4">
          <div className="grid gap-2 md:grid-cols-3">
            {steps.map((step) => (
              <StepCard key={step.id} step={step} items={items.filter((i) => i.step_id === step.id)} />
            ))}
          </div>
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="flex items-center gap-2 text-base">
                <ListChecksIcon className="size-4" /> {t("Work items")}
              </CardTitle>
            </CardHeader>
            <CardContent>
              <div className="scrollbar-soft max-h-[60vh] overflow-auto rounded-md border [&>[data-slot=table-container]]:overflow-visible">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead className="w-16">{t("ID")}</TableHead>
                      <TableHead>{t("Engine")}</TableHead>
                      <TableHead>{t("State")}</TableHead>
                      <TableHead>{t("Attempt")}</TableHead>
                      <TableHead>{t("Node")}</TableHead>
                      <TableHead>{t("Input")}</TableHead>
                      <TableHead>{t("Error")}</TableHead>
                      <TableHead className="w-16" />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {itemsPagination.pageItems.map((item) => (
                      <TableRow key={item.id} className="cursor-pointer" onClick={() => setSelectedItem(item)}>
                        <TableCell className="font-mono text-xs">{item.id}</TableCell>
                        <TableCell>
                          <Badge variant="secondary" className="font-mono text-[10px]">
                            {item.engine}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <WorkState state={item.state} />
                        </TableCell>
                        <TableCell className="text-xs tabular-nums">
                          {item.attempt}/{item.max_attempts}
                        </TableCell>
                        <TableCell
                          className="max-w-[150px] truncate font-mono text-[10px]"
                          title={item.lease_node_id ? nodeName(item.lease_node_id) : undefined}
                        >
                          {nodeName(item.lease_node_id)}
                        </TableCell>
                        <TableCell className="max-w-[280px] truncate font-mono text-[10px]">{item.input_key}</TableCell>
                        <TableCell className="max-w-[240px] truncate text-destructive text-xs" title={item.error}>
                          {item.error || "—"}
                        </TableCell>
                        <TableCell>
                          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs">
                            {t("Open")}
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                    {items.length === 0 && (
                      <TableRow>
                        <TableCell colSpan={8} className="py-8 text-center text-muted-foreground text-sm">
                          {t("No work items have been materialized yet.")}
                        </TableCell>
                      </TableRow>
                    )}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={itemsPagination.page}
                pageSize={itemsPagination.pageSize}
                total={itemsPagination.total}
                pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                onPageChange={itemsPagination.setPage}
                onPageSizeChange={itemsPagination.onPageSizeChange}
              />
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="diff" className="mt-4 space-y-4">
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="flex items-center gap-2 text-base">
                <ArrowLeftRightIcon className="size-4" /> {t("Asset changes")}
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              <div className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-end">
                <div>
                  <p className="mb-1 text-muted-foreground text-xs">{t("Baseline job")}</p>
                  <Select
                    value={baseJobID ? String(baseJobID) : ""}
                    onValueChange={(value) => {
                      setBaseJobID(Number(value) || 0);
                      setDiffField("");
                      setDiffFilter("all");
                    }}
                    disabled={baseCandidates.length === 0}
                  >
                    <SelectTrigger className="w-full">
                      <SelectValue placeholder={t("Select a baseline job")} />
                    </SelectTrigger>
                    <SelectContent>
                      {baseCandidates.map((candidate) => (
                        <SelectItem key={candidate.id} value={String(candidate.id)}>
                          #{candidate.id} · {candidate.name} · {candidate.status}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <p className="text-muted-foreground text-xs">
                  {diffLoading ? t("Comparing...") : t("Current job is the right-hand side of the comparison.")}
                </p>
              </div>
              {baseCandidates.length === 0 && (
                <p className="py-6 text-center text-muted-foreground text-sm">
                  {t("No other scan jobs are available for comparison.")}
                </p>
              )}
              {diff?.truncated && (
                <p className="rounded-md border border-amber-500/30 bg-amber-500/5 p-2 text-amber-700 text-xs dark:text-amber-400">
                  {t("Showing the first {count} of {total} matching changes.", {
                    count: diff.items.length,
                    total: diff.matched,
                  })}
                </p>
              )}
              {diff && (
                <div className="grid gap-2 sm:grid-cols-3">
                  <ChangeMetric label={t("Added")} value={diff.added} tone="added" />
                  <ChangeMetric label={t("Changed")} value={diff.changed} tone="changed" />
                  <ChangeMetric label={t("Removed")} value={diff.removed} tone="removed" />
                </div>
              )}
              {diff && (
                <div className="flex flex-wrap gap-1">
                  {(["all", "added", "changed", "removed"] as const).map((value) => (
                    <Button
                      key={value}
                      variant={diffFilter === value ? "secondary" : "ghost"}
                      size="sm"
                      className="h-7 px-2 text-xs"
                      onClick={() => {
                        setDiffFilter(value);
                        if (value !== "changed") setDiffField("");
                      }}
                    >
                      {value === "all" ? t("All changes") : t(value)}
                    </Button>
                  ))}
                </div>
              )}
              {diff && (
                <div className="flex flex-wrap items-center gap-2">
                  {diff.fields.length > 0 && (
                    <>
                      <span className="text-muted-foreground text-xs">{t("Changed fields")}</span>
                      <Select
                        value={diffField || "__all__"}
                        onValueChange={(value) => {
                          const next = value === "__all__" ? "" : value;
                          setDiffField(next);
                          if (next) setDiffFilter("changed");
                        }}
                      >
                        <SelectTrigger className="h-8 w-[220px]">
                          <SelectValue placeholder={t("All fields")} />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="__all__">{t("All fields")}</SelectItem>
                          {diff.fields.map((field) => (
                            <SelectItem key={field} value={field}>
                              {diffFieldLabel(field)}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </>
                  )}
                  {(diffField || diffFilter !== "all") && (
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-8 px-2 text-xs"
                      onClick={() => {
                        setDiffField("");
                        setDiffFilter("all");
                      }}
                    >
                      {t("Clear filters")}
                    </Button>
                  )}
                  {(diffField || diffFilter !== "all") && (
                    <span className="text-muted-foreground text-xs tabular-nums">
                      {t("{matched} of {total} changes match the current filters.", {
                        matched: diff.matched,
                        total: diff.total,
                      })}
                    </span>
                  )}
                </div>
              )}
              <p className="text-[10px] text-muted-foreground">
                {t(
                  "The comparison uses each job's newest normalized observation per asset key, not the mutable asset table.",
                )}
              </p>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="pt-4">
              <div className="scrollbar-soft max-h-[60vh] overflow-auto rounded-md border [&>[data-slot=table-container]]:overflow-visible">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead>{t("Asset")}</TableHead>
                      <TableHead>{t("Change type")}</TableHead>
                      <TableHead>{t("Changed fields")}</TableHead>
                      <TableHead>{t("Baseline kind")}</TableHead>
                      <TableHead>{t("Current kind")}</TableHead>
                      <TableHead className="w-20" />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {diffPagination.pageItems.map((item) => (
                      <TableRow key={`${item.change}:${item.asset_key}`}>
                        <TableCell className="max-w-[360px] truncate font-mono text-xs">{item.asset_key}</TableCell>
                        <TableCell>
                          <ChangeBadge change={item.change} />
                        </TableCell>
                        <TableCell>
                          <DiffFieldSummary changes={item.changes ?? []} total={item.changes_total ?? 0} />
                        </TableCell>
                        <TableCell className="font-mono text-xs">{item.base?.kind ?? "—"}</TableCell>
                        <TableCell className="font-mono text-xs">{item.current?.kind ?? "—"}</TableCell>
                        <TableCell>
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            onClick={() =>
                              setSelectedData({
                                title: `${item.asset_key} · ${item.change}`,
                                value: { base: item.base ?? null, current: item.current ?? null },
                                changes: item.changes ?? [],
                              })
                            }
                          >
                            {t("Compare")}
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                    {!diffLoading && filteredDiffItems.length === 0 && (
                      <TableRow>
                        <TableCell colSpan={6} className="py-8 text-center text-muted-foreground text-sm">
                          {diffEmptyMessage}
                        </TableCell>
                      </TableRow>
                    )}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={diffPagination.page}
                pageSize={diffPagination.pageSize}
                total={diffPagination.total}
                pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                onPageChange={diffPagination.setPage}
                onPageSizeChange={diffPagination.onPageSizeChange}
              />
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="observations" className="mt-4">
          <Card>
            <CardContent className="pt-4">
              <div className="mb-3 flex flex-wrap items-center gap-1.5">
                {OBSERVATION_VIEWS.map((view) => (
                  <Button
                    key={view.value}
                    size="sm"
                    variant={obsView === view.value ? "secondary" : "ghost"}
                    className="h-7 px-2 text-xs"
                    onClick={() => {
                      setObsView(view.value);
                      setObsPage(1);
                    }}
                  >
                    {t(view.label)}
                  </Button>
                ))}
                <div className="ml-auto flex items-center gap-1.5">
                  <Button
                    size="sm"
                    variant="outline"
                    className="h-7 px-2 text-xs"
                    onClick={() => void exportObservations()}
                  >
                    {t("Export")}
                  </Button>
                </div>
              </div>
              <div className="scrollbar-soft max-h-[60vh] overflow-auto rounded-md border [&>[data-slot=table-container]]:overflow-visible">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead>{t("Kind")}</TableHead>
                      <TableHead>{t("Asset")}</TableHead>
                      <TableHead>{t("Engine")}</TableHead>
                      <TableHead>{t("Observed")}</TableHead>
                      <TableHead>{t("Run")}</TableHead>
                      <TableHead>{t("Record hash")}</TableHead>
                      <TableHead className="w-16" />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {observations.map((obs) => (
                      <TableRow key={obs.id}>
                        <TableCell>
                          <Badge variant="outline" className="text-[10px]">
                            {obs.kind}
                          </Badge>
                        </TableCell>
                        <TableCell className="max-w-[320px] truncate font-mono text-xs">{obs.asset_key}</TableCell>
                        <TableCell className="font-mono text-xs">
                          {(obs as ScanObservation & { engine?: string }).engine ?? ""}
                        </TableCell>
                        <TableCell>
                          <ScanTime value={obs.observed_at} />
                        </TableCell>
                        <TableCell className="font-mono text-xs">{obs.run_id}</TableCell>
                        <TableCell className="max-w-[180px] truncate font-mono text-[10px] text-muted-foreground">
                          {obs.record_hash}
                        </TableCell>
                        <TableCell>
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            onClick={() => setSelectedData({ title: `Observation ${obs.id}`, value: obs.data })}
                          >
                            {t("Data")}
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                    {observations.length === 0 && (
                      <TableRow>
                        <TableCell colSpan={7} className="py-8 text-center text-muted-foreground text-sm">
                          {t("No observations yet.")}
                        </TableCell>
                      </TableRow>
                    )}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={obsPage}
                pageSize={obsPageSize}
                total={obsTotal}
                pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                onPageChange={setObsPage}
                onPageSizeChange={(nextSize) => {
                  setObsPageSize(nextSize);
                  setObsPage(1);
                }}
              />
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="candidates" className="mt-4">
          <div className="mb-3 rounded-lg border border-amber-500/30 bg-amber-500/5 p-3 text-amber-700 text-xs dark:text-amber-400">
            {t("Candidates are scanner hints, not findings. Verify with evidence before report_finding.")}
          </div>
          <div className="mb-3 flex flex-wrap gap-1.5">
            {[
              { key: "all", label: t("All") },
              { key: "vulnerability", label: t("Vulnerability") },
              { key: "takeover", label: t("Takeover") },
              { key: "secret", label: t("Secret") },
              { key: "exposure", label: t("Exposure") },
            ].map((item) => {
              const count =
                item.key === "all"
                  ? (showDuplicates ? candidates : candidates.filter((candidate) => !candidate.duplicate_of)).length
                  : candidates.filter(
                      (candidate) => !candidate.duplicate_of && (candidate.category || "vulnerability") === item.key,
                    ).length;
              return (
                <button
                  key={item.key}
                  type="button"
                  onClick={() => setCandidateCategory(item.key)}
                  className={`rounded-full border px-3 py-1 text-xs transition-colors ${
                    candidateCategory === item.key
                      ? "border-primary bg-primary/10 text-primary"
                      : "border-border text-muted-foreground hover:bg-muted"
                  }`}
                >
                  {item.label}
                  <span className="ml-1.5 opacity-60">{count}</span>
                </button>
              );
            })}
            <button
              type="button"
              onClick={() => setShowDuplicates((value) => !value)}
              className={`rounded-full border px-3 py-1 text-xs transition-colors ${
                showDuplicates
                  ? "border-primary bg-primary/10 text-primary"
                  : "border-border text-muted-foreground hover:bg-muted"
              }`}
            >
              {t("Duplicates")}
              <span className="ml-1.5 opacity-60">
                {candidates.filter((candidate) => candidate.duplicate_of).length}
              </span>
            </button>
          </div>
          <Card>
            <CardContent className="pt-4">
              <div className="scrollbar-soft max-h-[60vh] overflow-auto rounded-md border [&>[data-slot=table-container]]:overflow-visible">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead>{t("Severity")}</TableHead>
                      <TableHead>{t("Category")}</TableHead>
                      <TableHead>{t("Title")}</TableHead>
                      <TableHead>{t("Asset")}</TableHead>
                      <TableHead>{t("Engine")}</TableHead>
                      <TableHead>{t("State")}</TableHead>
                      <TableHead className="w-16" />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {candidatesPagination.pageItems.map((c) => (
                      <TableRow key={c.id}>
                        <TableCell>
                          <SeverityBadge severity={c.severity} />
                        </TableCell>
                        <TableCell>
                          <CandidateCategoryBadge category={c.category} />
                        </TableCell>
                        <TableCell className="max-w-[280px] truncate text-sm">{c.title || "—"}</TableCell>
                        <TableCell className="max-w-[280px] truncate font-mono text-xs">{c.asset_key}</TableCell>
                        <TableCell>
                          <Badge variant="secondary" className="font-mono text-[10px]">
                            {c.engine}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <div className="flex flex-wrap items-center gap-1">
                            <Badge variant="outline" className="text-[10px]">
                              {c.state}
                            </Badge>
                            {c.duplicate_of && (
                              <Badge variant="secondary" className="text-[10px]">
                                {t("Duplicate of job #{id}", { id: c.canonical_job_id ?? c.duplicate_of })}
                              </Badge>
                            )}
                          </div>
                        </TableCell>
                        <TableCell>
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            onClick={() => setSelectedData({ title: c.title || `Candidate ${c.id}`, value: c.data })}
                          >
                            {t("Data")}
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                    {visibleCandidates.length === 0 && (
                      <TableRow>
                        <TableCell colSpan={7} className="py-8 text-center text-muted-foreground text-sm">
                          {t("No candidates yet.")}
                        </TableCell>
                      </TableRow>
                    )}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={candidatesPagination.page}
                pageSize={candidatesPagination.pageSize}
                total={candidatesPagination.total}
                pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                onPageChange={candidatesPagination.setPage}
                onPageSizeChange={candidatesPagination.onPageSizeChange}
              />
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="artifacts" className="mt-4">
          <Card>
            <CardContent className="space-y-2 pt-4">
              {artifacts.length === 0 && (
                <p className="py-8 text-center text-muted-foreground text-sm">{t("No artifacts yet.")}</p>
              )}
              {artifacts.map((a) => (
                <div key={a.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3">
                  <div className="flex min-w-0 items-center gap-2">
                    <FileArchiveIcon className="size-4 shrink-0 text-muted-foreground" />
                    <div className="min-w-0">
                      <p className="truncate font-medium text-sm">{a.filename}</p>
                      <p className="text-[10px] text-muted-foreground">
                        {a.kind} · {formatBytes(a.size_bytes)} · {a.content_type || t("unknown type")}
                      </p>
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    <span className="max-w-[180px] truncate font-mono text-[10px] text-muted-foreground">
                      {a.sha256?.slice(0, 16)}
                    </span>
                    <Button variant="outline" size="sm" asChild>
                      <a href={api.scanArtifactUrl(a.id)} target="_blank" rel="noreferrer">
                        <DownloadIcon className="size-4" /> {t("Download")}
                      </a>
                    </Button>
                  </div>
                </div>
              ))}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="config" className="mt-4">
          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="text-base">{t("Resolved scope")}</CardTitle>
              </CardHeader>
              <CardContent>
                <JsonBlock value={job.scope_snapshot} />
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="text-base">{t("Job options")}</CardTitle>
              </CardHeader>
              <CardContent>
                <JsonBlock value={job.options} />
              </CardContent>
            </Card>
            <Card className="lg:col-span-2">
              <CardHeader className="pb-2">
                <CardTitle className="text-base">{t("Source reference")}</CardTitle>
              </CardHeader>
              <CardContent>
                <JsonBlock value={job.target_source_ref} />
              </CardContent>
            </Card>
          </div>
        </TabsContent>
      </Tabs>

      <Dialog open={!!selectedItem} onOpenChange={(open) => !open && setSelectedItem(null)}>
        <DialogContent className="max-w-3xl">
          <DialogHeader>
            <DialogTitle>{t("Work item #{id}", { id: selectedItem?.id ?? "" })}</DialogTitle>
            <DialogDescription>
              {selectedItem?.engine} · {selectedItem?.state} ·{" "}
              {t("attempt {attempt}/{max}", {
                attempt: selectedItem?.attempt ?? 0,
                max: selectedItem?.max_attempts ?? 0,
              })}
            </DialogDescription>
          </DialogHeader>
          {selectedItem && (
            <div className="grid gap-3">
              <div className="grid gap-3 sm:grid-cols-2">
                <FieldBox label={t("Input key")} value={selectedItem.input_key} mono />
                <FieldBox
                  label={t("Lease")}
                  value={`epoch ${selectedItem.lease_epoch} · node ${nodeName(selectedItem.lease_node_id)} · ${selectedItem.lease_instance_id || "—"}`}
                  mono
                />
              </div>
              {selectedItem.error && (
                <div className="rounded-md border border-destructive/30 bg-destructive/5 p-2 text-destructive text-xs">
                  {selectedItem.error}
                </div>
              )}
              <Section title={t("Inputs")} value={selectedItem.inputs} />
              <Section title={t("Params")} value={selectedItem.params} />
              <Section title={t("Result summary")} value={selectedItem.result_summary} />
            </div>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={!!selectedData} onOpenChange={(open) => !open && setSelectedData(null)}>
        <DialogContent className="max-w-4xl">
          <DialogHeader>
            <DialogTitle>{selectedData?.title}</DialogTitle>
            <DialogDescription>
              {t("Typed data recorded by the scan plane; this is not raw scanner output.")}
            </DialogDescription>
          </DialogHeader>
          {selectedData?.changes && selectedData.changes.length > 0 && (
            <div className="overflow-hidden rounded-md border">
              <div className="scrollbar-soft max-h-[45vh] overflow-auto [&>[data-slot=table-container]]:overflow-visible">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead className="w-40">{t("Field")}</TableHead>
                      <TableHead>{t("Before")}</TableHead>
                      <TableHead>{t("After")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {dataChangesPagination.pageItems.map((change) => (
                      <TableRow key={change.field}>
                        <TableCell className="font-mono text-xs">{diffFieldLabel(change.field)}</TableCell>
                        <TableCell className="max-w-[280px] break-all font-mono text-[11px]">
                          {compactDiffValue(change.before)}
                        </TableCell>
                        <TableCell className="max-w-[280px] break-all font-mono text-[11px]">
                          {compactDiffValue(change.after)}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={dataChangesPagination.page}
                pageSize={dataChangesPagination.pageSize}
                total={dataChangesPagination.total}
                onPageChange={dataChangesPagination.setPage}
                onPageSizeChange={dataChangesPagination.onPageSizeChange}
              />
            </div>
          )}
          <JsonBlock value={selectedData?.value} />
        </DialogContent>
      </Dialog>
    </div>
  );
}

function StepCard({ step, items }: { step: ScanStep; items: ScanWorkItem[] }) {
  const done = items.filter((i) => ["succeeded", "failed", "expired", "cancelled"].includes(i.state)).length;
  const pct = items.length > 0 ? Math.round((done / items.length) * 100) : step.state === "skipped" ? 100 : 0;
  return (
    <div className="rounded-lg border p-3">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <span className="flex size-5 items-center justify-center rounded-full bg-muted font-mono text-[10px]">
            {step.ordinal + 1}
          </span>
          <span className="font-medium text-sm">{step.stage}</span>
        </div>
        <Badge variant="outline" className="text-[10px]">
          {step.state}
        </Badge>
      </div>
      <Progress value={pct} className="mt-3 h-1.5" />
      <p className="mt-1 text-[10px] text-muted-foreground">
        {done}/{items.length} {t("done")}
      </p>
    </div>
  );
}

function WorkState({ state }: { state: ScanWorkItem["state"] }) {
  const cls =
    state === "succeeded"
      ? "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
      : state === "failed" || state === "expired"
        ? "bg-destructive/10 text-destructive"
        : state === "running" || state === "leased"
          ? "bg-blue-500/10 text-blue-600 dark:text-blue-400"
          : "bg-muted text-muted-foreground";
  return (
    <Badge variant="outline" className={cn("border-transparent text-[10px]", cls)}>
      {state}
    </Badge>
  );
}

function ChangeMetric({ label, value, tone }: { label: string; value: number; tone: "added" | "changed" | "removed" }) {
  let cls = "border-amber-500/30 bg-amber-500/5";
  if (tone === "added") cls = "border-emerald-500/30 bg-emerald-500/5";
  if (tone === "removed") cls = "border-destructive/30 bg-destructive/5";
  return (
    <div className={cn("rounded-lg border p-3", cls)}>
      <p className="text-muted-foreground text-xs">{label}</p>
      <p className="mt-1 font-semibold text-2xl tabular-nums">{value}</p>
    </div>
  );
}

function ChangeBadge({ change }: { change: ScanJobAssetDiff["items"][number]["change"] }) {
  let cls = "bg-amber-500/10 text-amber-600 dark:text-amber-400";
  if (change === "added") cls = "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400";
  if (change === "removed") cls = "bg-destructive/10 text-destructive";
  return (
    <Badge variant="outline" className={cn("border-transparent text-[10px]", cls)}>
      {t(change)}
    </Badge>
  );
}

function diffFieldLabel(field: string) {
  return field === "asset_kind" ? t("Kind") : field;
}

function compactDiffValue(value: string) {
  const text = value.replace(/\s+/g, " ").trim();
  if (!text) return "—";
  return text.length > 72 ? `${text.slice(0, 72)}…` : text;
}

function DiffFieldSummary({ changes, total }: { changes: ScanAssetDiffFieldChange[]; total: number }) {
  if (total === 0) return <span className="text-muted-foreground text-xs">—</span>;
  return (
    <div className="flex max-w-[340px] flex-wrap gap-1">
      {changes.slice(0, 3).map((change) => (
        <Badge
          key={change.field}
          variant="secondary"
          className="font-mono text-[10px]"
          title={`${compactDiffValue(change.before)} → ${compactDiffValue(change.after)}`}
        >
          {diffFieldLabel(change.field)}
        </Badge>
      ))}
      {total > 3 && (
        <Badge variant="outline" className="text-[10px]">
          +{total - 3}
        </Badge>
      )}
    </div>
  );
}

function SeverityBadge({ severity }: { severity: string }) {
  const cls =
    severity === "critical"
      ? "bg-red-500/15 text-red-600 dark:text-red-400"
      : severity === "high"
        ? "bg-orange-500/15 text-orange-600 dark:text-orange-400"
        : severity === "medium"
          ? "bg-amber-500/15 text-amber-600 dark:text-amber-400"
          : "bg-muted text-muted-foreground";
  return (
    <Badge variant="outline" className={cn("border-transparent text-[10px] uppercase", cls)}>
      {severity || "—"}
    </Badge>
  );
}

function FieldBox({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="rounded-md border bg-muted/20 p-2">
      <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{label}</p>
      <p className={cn("mt-1 break-all text-xs", mono && "font-mono")}>{value || "—"}</p>
    </div>
  );
}

const CANDIDATE_CATEGORY_CLASS: Record<string, string> = {
  vulnerability: "border-rose-500/40 bg-rose-500/10 text-rose-600 dark:text-rose-400",
  takeover: "border-violet-500/40 bg-violet-500/10 text-violet-600 dark:text-violet-400",
  secret: "border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-400",
  exposure: "border-sky-500/40 bg-sky-500/10 text-sky-600 dark:text-sky-400",
};

function CandidateCategoryBadge({ category }: { category?: string }) {
  const key = category?.trim() ? category : "vulnerability";
  const label =
    key === "takeover"
      ? t("Takeover")
      : key === "secret"
        ? t("Secret")
        : key === "exposure"
          ? t("Exposure")
          : t("Vulnerability");
  return (
    <Badge variant="outline" className={cn("text-[10px]", CANDIDATE_CATEGORY_CLASS[key])}>
      {label}
    </Badge>
  );
}

function Section({ title, value }: { title: string; value: unknown }) {
  return (
    <section>
      <div className="mb-1 flex items-center gap-2">
        <span className="text-[10px] text-muted-foreground uppercase tracking-wide">{title}</span>
        <Separator className="flex-1" />
      </div>
      <JsonBlock value={value} />
    </section>
  );
}
