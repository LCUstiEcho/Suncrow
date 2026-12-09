"use client";

import * as React from "react";

import Link from "next/link";
import { useRouter } from "next/navigation";

import {
  ArrowRightIcon,
  CalendarClockIcon,
  CpuIcon,
  ExternalLinkIcon,
  PauseIcon,
  PlayIcon,
  PlusIcon,
  RotateCcwIcon,
  ScanLineIcon,
  ServerIcon,
  SquareIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { StatCard } from "@/components/stat-card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { ScanJob, ScanProfile } from "@/lib/types";

import { ScanPlacementSelect, TargetScopeField, WorkflowSelect } from "../_components/scan-form";
import {
  SCAN_JOB_STATUS_META,
  ScanSourceBadge,
  ScanStatusBadge,
  ScanTime,
  scanTargets,
  scopeFromLines,
} from "../_components/scan-shared";

type ProgressMap = Record<
  string,
  {
    work_items: number;
    work_done: number;
    work_succeeded: number;
    work_failed: number;
    observations: number;
    candidates: number;
    engines: string[];
  }
>;

const STATUS_FILTERS = [
  { value: "all", label: "All statuses" },
  { value: "queued", label: "Queued" },
  { value: "running", label: "Running" },
  { value: "paused", label: "Paused" },
  { value: "completed", label: "Completed" },
  { value: "partial", label: "Partial" },
  { value: "failed", label: "Failed" },
  { value: "cancelled", label: "Cancelled" },
];

export default function ScanJobsPage() {
  const router = useRouter();
  const [jobs, setJobs] = React.useState<ScanJob[]>([]);
  const [progress, setProgress] = React.useState<ProgressMap>({});
  const [total, setTotal] = React.useState(0);
  const [status, setStatus] = React.useState("all");
  const [origin, setOrigin] = React.useState("all");
  const [loading, setLoading] = React.useState(true);
  const [createOpen, setCreateOpen] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<ScanJob | null>(null);
  const [deleteBusy, setDeleteBusy] = React.useState(false);

  const load = React.useCallback(async () => {
    try {
      const r = await api.scanJobs({
        status: status === "all" ? undefined : status,
        origin: origin === "all" ? undefined : origin,
        limit: 100,
      });
      setJobs(r.jobs ?? []);
      setProgress(r.progress ?? {});
      setTotal(r.total ?? 0);
    } catch (err) {
      toast.error(t("Failed to load scan jobs: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, [status, origin]);

  React.useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);
  React.useEffect(() => setVisibleInterval(load, 5000), [load]);

  const counts = React.useMemo(() => {
    const out = { running: 0, queued: 0, terminal: 0 };
    for (const job of jobs) {
      if (job.status === "running") out.running++;
      else if (job.status === "queued") out.queued++;
      else if (["completed", "partial", "failed", "cancelled"].includes(job.status)) out.terminal++;
    }
    return out;
  }, [jobs]);

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleteBusy(true);
    try {
      await api.scanDeleteJob(deleteTarget.id);
      toast.success(t("Scan job deleted"));
      setDeleteTarget(null);
      await load();
    } catch (err) {
      toast.error(t("Delete failed: {error}", { error: (err as Error).message }));
    } finally {
      setDeleteBusy(false);
    }
  };

  return (
    <div>
      <PageHeader
        className="mb-5"
        title={t("Scan jobs")}
        description={t(
          "One-shot recon and vulnerability scans. A job owns its stages, work items, observations and artifacts; candidates still need evidence review.",
        )}
        actions={
          <>
            <Button variant="outline" size="sm" asChild>
              <Link href="/scan/schedules">
                <CalendarClockIcon className="size-4" /> {t("Schedules")}
              </Link>
            </Button>
            <Button variant="outline" size="sm" asChild>
              <Link href="/scan/nodes">
                <ServerIcon className="size-4" /> {t("Nodes")}
              </Link>
            </Button>
            <RefreshButton busy={loading} onClick={() => void load()} />
            <Button size="sm" onClick={() => setCreateOpen(true)}>
              <PlusIcon className="size-4" /> {t("New scan")}
            </Button>
          </>
        }
      />

      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard
          label={t("Jobs")}
          value={total}
          hint={t("All statuses combined")}
          icon={<ScanLineIcon className="size-4" />}
        />
        <StatCard
          label={t("Running")}
          value={counts.running}
          hint={t("Executing now")}
          tone="sky"
          icon={<CpuIcon className="size-4" />}
        />
        <StatCard
          label={t("Queued")}
          value={counts.queued}
          hint={t("Waiting for a node")}
          tone="amber"
          icon={<CalendarClockIcon className="size-4" />}
        />
        <StatCard
          label={t("Finished on this page")}
          value={counts.terminal}
          hint={t("Completed, failed or cancelled")}
          tone="emerald"
          icon={<ArrowRightIcon className="size-4" />}
        />
      </div>

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Select value={status} onValueChange={setStatus}>
          <SelectTrigger className="h-8 w-[170px] text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {STATUS_FILTERS.map((s) => (
              <SelectItem key={s.value} value={s.value}>
                {t(s.label)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={origin} onValueChange={setOrigin}>
          <SelectTrigger className="h-8 w-[150px] text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("All origins")}</SelectItem>
            <SelectItem value="manual">{t("Manual")}</SelectItem>
            <SelectItem value="schedule">{t("Scheduled")}</SelectItem>
          </SelectContent>
        </Select>
        <span className="text-muted-foreground text-xs">
          {t("{count} jobs", { count: jobs.length })}
        </span>
      </div>

      {loading ? (
        <Card className="overflow-hidden py-0">
          <div className="flex items-center gap-2 border-b px-4 py-3 text-muted-foreground text-xs">
            <Skeleton className="h-3 w-24" />
            <Skeleton className="ml-auto h-3 w-16" />
          </div>
          <div className="divide-y">
            {[0, 1, 2, 3, 4].map((i) => (
              <div key={i} className="flex items-center gap-6 px-4 py-3.5">
                <Skeleton className="h-9 w-56" />
                <Skeleton className="h-5 w-20" />
                <Skeleton className="h-5 w-36" />
                <Skeleton className="h-5 w-28" />
                <Skeleton className="ml-auto h-7 w-24" />
              </div>
            ))}
          </div>
        </Card>
      ) : jobs.length === 0 ? (
        <Card>
          <CardContent className="flex flex-col items-center gap-3 py-14 text-center">
            <ScanLineIcon className="size-10 text-muted-foreground/50" />
            <div>
              <p className="font-medium">{t("No scan jobs yet")}</p>
              <p className="mt-1 text-muted-foreground text-sm">
                {t("Create a one-shot scan for an operator-approved target, or let the planner create one from a task.")}
              </p>
            </div>
            <Button onClick={() => setCreateOpen(true)}>
              <PlusIcon className="size-4" /> {t("New scan")}
            </Button>
          </CardContent>
        </Card>
      ) : (
        <Card className="overflow-hidden py-0">
          <Table className="min-w-[1080px]">
            <TableHeader className="bg-muted/35">
              <TableRow className="hover:bg-transparent">
                <TableHead className="w-[260px] pl-4">{t("Job")}</TableHead>
                <TableHead className="w-[130px]">{t("Status")}</TableHead>
                <TableHead className="w-[190px]">{t("Progress")}</TableHead>
                <TableHead className="w-[210px]">{t("Targets")}</TableHead>
                <TableHead className="w-[130px]">{t("Outcome")}</TableHead>
                <TableHead className="w-[100px]">{t("Created at")}</TableHead>
                <TableHead className="w-[190px] pr-4 text-right">{t("Actions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {jobs.map((job) => (
                <JobRow
                  key={job.id}
                  job={job}
                  progress={progress[String(job.id)]}
                  onChanged={load}
                  onDelete={() => setDeleteTarget(job)}
                />
              ))}
            </TableBody>
          </Table>
        </Card>
      )}

      <CreateScanDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(job) => {
          toast.success(t("Scan job #{id} started", { id: job.id }));
          router.push(`/scan/jobs/detail?id=${job.id}`);
        }}
      />

      <Dialog open={!!deleteTarget} onOpenChange={(open) => !open && !deleteBusy && setDeleteTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Delete scan job #{id}", { id: deleteTarget?.id ?? "" })}</DialogTitle>
            <DialogDescription>
              {t(
                "Remove this job and its work items, observations, candidates and artifacts? Discovered assets and findings are kept. This action cannot be undone.",
              )}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteTarget(null)} disabled={deleteBusy}>
              {t("Cancel")}
            </Button>
            <Button variant="destructive" onClick={() => void confirmDelete()} disabled={deleteBusy}>
              {deleteBusy ? t("Deleting…") : t("Delete")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function JobRow({
  job,
  progress,
  onChanged,
  onDelete,
}: {
  job: ScanJob;
  progress?: ProgressMap[string];
  onChanged: () => void;
  onDelete: () => void;
}) {
  const router = useRouter();
  const [busy, setBusy] = React.useState(false);
  const meta = SCAN_JOB_STATUS_META[job.status] ?? SCAN_JOB_STATUS_META.draft;
  const pct =
    progress && progress.work_items > 0
      ? Math.round((progress.work_done / progress.work_items) * 100)
      : meta.progress;
  const targets = scanTargets(job.scope_snapshot as Record<string, unknown> | undefined);
  const detailHref = `/scan/jobs/detail?id=${job.id}`;
  const terminal = ["completed", "partial", "failed", "cancelled"].includes(job.status);

  const act = async (fn: () => Promise<unknown>, ok: string) => {
    if (busy) return;
    setBusy(true);
    try {
      await fn();
      toast.success(ok);
      onChanged();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const rerun = async () => {
    if (busy || targets.length === 0) return;
    setBusy(true);
    try {
      const r = await api.scanCreateJob({
        name: job.name,
        profile_id: job.profile_id,
        task_id: job.task_id,
        company_id: job.company_id,
        target_source: job.target_source,
        target_source_ref: job.target_source_ref,
        scope: job.scope_snapshot ?? {},
        node_placement: job.node_placement,
        pinned_node_id: job.pinned_node_id,
        allow_remote_overflow: job.allow_remote_overflow,
        options: job.options,
        start: true,
      });
      toast.success(t("Scan job #{id} started", { id: r.job.id }));
      router.push(`/scan/jobs/detail?id=${r.job.id}`);
    } catch (err) {
      toast.error(t("Create scan failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <TableRow
      className={`cursor-pointer border-l-2 ${
        job.status === "running" ? "border-l-primary bg-primary/[0.035]" : "border-l-transparent"
      }`}
      onClick={() => router.push(detailHref)}
      onKeyDown={(event) => {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          router.push(detailHref);
        }
      }}
      tabIndex={0}
    >
      <TableCell className="min-w-0 pl-4">
        <div className="flex min-w-0 items-center gap-2">
          <Link
            href={detailHref}
            className="max-w-[190px] truncate font-medium hover:underline"
            onClick={(event) => event.stopPropagation()}
          >
            {job.name}
          </Link>
          <span className="shrink-0 font-mono text-[11px] text-muted-foreground">#{job.id}</span>
        </div>
        <div className="mt-1 flex min-w-0 items-center gap-1.5">
          {job.profile_name && (
            <span className="max-w-[130px] truncate text-[11px] text-muted-foreground">{job.profile_name}</span>
          )}
          <ScanSourceBadge source={job.target_source} />
        </div>
      </TableCell>
      <TableCell>
        <ScanStatusBadge status={job.status} />
        <div className="mt-1">
          <Badge variant="outline" className="text-[10px] text-muted-foreground">
            {job.origin === "schedule" ? t("Scheduled") : t("Manual")}
          </Badge>
        </div>
      </TableCell>
      <TableCell>
        <div className="mb-1 flex items-center justify-between gap-2 text-[11px] text-muted-foreground tabular-nums">
          <span className="truncate">
            {progress
              ? t("{done}/{total} work items", { done: progress.work_done, total: progress.work_items })
              : t("Waiting for work items")}
          </span>
          <span className="shrink-0 text-foreground">{pct}%</span>
        </div>
        <Progress value={pct} className="h-1" />
        <div className="mt-1 truncate font-mono text-[10px] text-muted-foreground" title={progress?.engines?.join(", ")}>
          {progress?.engines?.length ? progress.engines.join(" · ") : "—"}
        </div>
      </TableCell>
      <TableCell className="max-w-[210px]">
        {targets.length > 0 ? (
          <>
            <div className="text-xs tabular-nums">
              <span className="font-medium text-foreground">{targets.length}</span>{" "}
              <span className="text-muted-foreground">{t("targets")}</span>
            </div>
            <div className="mt-1 truncate font-mono text-[10px] text-muted-foreground" title={targets.join("\n")}>
              {targets[0]}
              {targets.length > 1 ? ` +${targets.length - 1}` : ""}
            </div>
          </>
        ) : (
          <span className="text-[11px] text-muted-foreground">{t("No targets snapshotted")}</span>
        )}
      </TableCell>
      <TableCell className="text-[11px]">
        <div className="flex items-center gap-1.5">
          <span className="text-foreground tabular-nums">{progress?.observations ?? 0}</span>
          <span className="text-muted-foreground">{t("Observations")}</span>
        </div>
        <div className="mt-0.5 flex items-center gap-1.5">
          <span className="text-foreground tabular-nums">{progress?.candidates ?? 0}</span>
          <span className="text-muted-foreground">{t("Candidates")}</span>
        </div>
        {progress?.work_failed ? (
          <div className="mt-0.5 text-destructive tabular-nums">
            {progress.work_failed} {t("Failed work")}
          </div>
        ) : null}
        {job.error ? (
          <div className="mt-1 max-w-[190px] truncate text-[10px] text-destructive" title={job.error}>
            {job.error}
          </div>
        ) : null}
      </TableCell>
      <TableCell>
        <ScanTime value={job.created_at} />
      </TableCell>
      <TableCell className="pr-4 text-right">
        <div className="flex items-center justify-end gap-0.5">
          {job.status === "draft" && (
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
              title={t("Start scan")}
              aria-label={t("Start scan")}
              disabled={busy}
              onClick={(event) => {
                event.stopPropagation();
                void act(() => api.scanStartJob(job.id), t("Scan started"));
              }}
            >
              <PlayIcon className="size-3.5" />
            </Button>
          )}
          {job.status === "running" && (
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
              title={t("Pause")}
              aria-label={t("Pause")}
              disabled={busy}
              onClick={(event) => {
                event.stopPropagation();
                void act(() => api.scanPauseJob(job.id), t("Scan paused"));
              }}
            >
              <PauseIcon className="size-3.5" />
            </Button>
          )}
          {job.status === "paused" && (
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
              title={t("Resume")}
              aria-label={t("Resume")}
              disabled={busy}
              onClick={(event) => {
                event.stopPropagation();
                void act(() => api.scanResumeJob(job.id), t("Scan resumed"));
              }}
            >
              <PlayIcon className="size-3.5" />
            </Button>
          )}
          {(job.status === "queued" || job.status === "running" || job.status === "paused") && (
            <Button
              variant="ghost"
              size="icon"
              className="size-7 text-destructive hover:text-destructive"
              title={t("Cancel")}
              aria-label={t("Cancel")}
              disabled={busy}
              onClick={(event) => {
                event.stopPropagation();
                void act(() => api.scanCancelJob(job.id), t("Scan cancelled"));
              }}
            >
              <SquareIcon className="size-3.5" />
            </Button>
          )}
          {job.task_id && (
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
              title={t("Task")}
              aria-label={t("Task")}
              asChild
            >
              <Link href={`/function/tasks/detail?id=${job.task_id}`} onClick={(event) => event.stopPropagation()}>
                <ExternalLinkIcon className="size-3.5" />
              </Link>
            </Button>
          )}
          {terminal && targets.length > 0 && (
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
              title={t("Re-run")}
              aria-label={t("Re-run")}
              disabled={busy}
              onClick={(event) => {
                event.stopPropagation();
                void rerun();
              }}
            >
              <RotateCcwIcon className={busy ? "size-3.5 animate-spin" : "size-3.5"} />
            </Button>
          )}
          {terminal && (
            <Button
              variant="ghost"
              size="icon"
              className="size-7 text-destructive hover:text-destructive"
              title={t("Delete")}
              aria-label={t("Delete")}
              disabled={busy}
              onClick={(event) => {
                event.stopPropagation();
                onDelete();
              }}
            >
              <Trash2Icon className="size-3.5" />
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon"
            className="size-7"
            title={t("Details")}
            aria-label={t("Details")}
            asChild
          >
            <Link href={detailHref} onClick={(event) => event.stopPropagation()}>
              <ArrowRightIcon className="size-3.5" />
            </Link>
          </Button>
        </div>
      </TableCell>
    </TableRow>
  );
}

function CreateScanDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (job: ScanJob) => void;
}) {
  const [templates, setTemplates] = React.useState<ScanProfile[]>([]);
  const [name, setName] = React.useState("");
  const [targets, setTargets] = React.useState("");
  const [profileId, setProfileId] = React.useState("");
  const [placement, setPlacement] = React.useState("local_only");
  const [overflow, setOverflow] = React.useState(false);
  const [excludeText, setExcludeText] = React.useState("");
  const [excludeKnown, setExcludeKnown] = React.useState(false);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!open || templates.length > 0) return;
    api
      .scanTemplates()
      .then((r) => {
        setTemplates(r.templates ?? []);
        const baseline = (r.templates ?? []).find((p) => p.name === "web-baseline") ?? r.templates?.[0];
        if (baseline) setProfileId(String(baseline.id));
      })
      .catch((err) => toast.error((err as Error).message));
  }, [open, templates.length]);

  const submit = async () => {
    const scope = scopeFromLines(targets);
    if (!scope.root_domains.length && !scope.cidrs.length && !scope.ips.length && !scope.urls.length) {
      toast.error(t("Enter at least one target"));
      return;
    }
    setBusy(true);
    try {
      const excludePatterns = excludeText
        .split(/[\s,]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      const r = await api.scanCreateJob({
        name: name.trim() || undefined,
        profile_id: profileId ? Number(profileId) : undefined,
        scope,
        node_placement: placement,
        allow_remote_overflow: placement === "local_first" && overflow,
        options:
          excludePatterns.length > 0 || excludeKnown
            ? { exclude_patterns: excludePatterns, exclude_known_assets: excludeKnown }
            : undefined,
        start: true,
      });
      onCreated(r.job);
      onOpenChange(false);
      setName("");
      setTargets("");
      setOverflow(false);
      setExcludeText("");
      setExcludeKnown(false);
    } catch (err) {
      toast.error(t("Create scan failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90dvh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <DialogHeader className="flex-row items-start gap-3 border-b bg-muted/20 px-5 py-4">
          <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
            <ScanLineIcon className="size-4" />
          </span>
          <div className="grid min-w-0 flex-1 gap-1 pr-7">
            <DialogTitle className="text-base">{t("New one-shot scan")}</DialogTitle>
            <DialogDescription className="text-xs leading-relaxed">
              {t("Targets must already be operator-approved in the task or company scope. The server snapshots the resolved scope on the job.")}
            </DialogDescription>
          </div>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-5 py-4">
          <div className="grid gap-4">
            <div className="grid gap-2">
              <Label htmlFor="scan-job-name">{t("Name")}</Label>
              <Input
                id="scan-job-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t("Optional; generated when empty")}
                className="h-9 rounded-lg bg-background/70"
              />
            </div>
            <TargetScopeField id="scan-job-targets" value={targets} onValueChange={setTargets} />
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-2">
                <Label>{t("Workflow")}</Label>
                <WorkflowSelect
                  value={profileId}
                  onValueChange={setProfileId}
                  templates={templates}
                  placeholder={t("Built-in web baseline")}
                />
              </div>
              <div className="grid gap-2">
                <Label>{t("Node placement")}</Label>
                <ScanPlacementSelect value={placement} onValueChange={setPlacement} />
              </div>
            </div>
            {placement === "local_first" && (
              <label
                htmlFor="scan-job-overflow"
                className="flex items-start gap-3 rounded-xl border border-border/70 bg-muted/20 p-3"
              >
                <Checkbox
                  id="scan-job-overflow"
                  checked={overflow}
                  onCheckedChange={(v) => setOverflow(v === true)}
                  className="mt-0.5"
                />
                <span className="text-xs leading-relaxed">
                  {t("Allow remote overflow when the local node is busy or offline")}
                </span>
              </label>
            )}
            <div className="grid gap-3 rounded-xl border border-border/70 bg-muted/20 p-3 sm:grid-cols-2">
              <div className="grid gap-2">
                <Label htmlFor="scan-job-exclude">{t("Exclude patterns")}</Label>
                <Input
                  id="scan-job-exclude"
                  value={excludeText}
                  onChange={(e) => setExcludeText(e.target.value)}
                  placeholder={t("dev., staging., 10.0.0.")}
                  className="h-9 rounded-lg bg-background/70"
                />
                <p className="text-[10px] text-muted-foreground">
                  {t("Case-insensitive substrings; matching targets never enter the job.")}
                </p>
              </div>
              <label htmlFor="scan-job-exclude-known" className="flex items-start gap-3">
                <Checkbox
                  id="scan-job-exclude-known"
                  checked={excludeKnown}
                  onCheckedChange={(v) => setExcludeKnown(v === true)}
                  className="mt-0.5"
                />
                <span className="text-xs leading-relaxed">
                  {t("Skip targets already present in this company's asset library")}
                </span>
              </label>
            </div>
          </div>
        </div>
        <DialogFooter className="mx-0 mb-0 rounded-none border-t bg-muted/30 px-5 py-3">
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={busy}>
            {busy ? t("Starting…") : t("Start scan")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
