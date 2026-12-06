"use client";

import * as React from "react";

import Link from "next/link";
import { useRouter } from "next/navigation";

import {
  ArrowRightIcon,
  CalendarClockIcon,
  CpuIcon,
  PlusIcon,
  RefreshCwIcon,
  ScanLineIcon,
  ServerIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { ScanJob, ScanProfile } from "@/lib/types";
import { cn } from "@/lib/utils";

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

  return (
    <div className="p-4 md:p-6">
      <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 font-semibold text-xl">
            <ScanLineIcon className="size-5 text-primary" /> {t("Scan jobs")}
          </h1>
          <p className="mt-1 max-w-3xl text-muted-foreground text-sm">
            {t("One-shot recon and vulnerability scans. A job owns its stages, work items, observations and artifacts; candidates still need evidence review.")}
          </p>
        </div>
        <div className="flex items-center gap-2">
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
          <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCwIcon className={loading ? "size-4 animate-spin" : "size-4"} />
          </Button>
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <PlusIcon className="size-4" /> {t("New scan")}
          </Button>
        </div>
      </div>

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
          tone="blue"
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
        <div className="grid gap-3 lg:grid-cols-2">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-44 rounded-xl" />
          ))}
        </div>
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
        <div className="grid gap-3 lg:grid-cols-2">
          {jobs.map((job) => (
            <JobCard key={job.id} job={job} progress={progress[String(job.id)]} onChanged={load} />
          ))}
        </div>
      )}

      <CreateScanDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(job) => {
          toast.success(t("Scan job #{id} started", { id: job.id }));
          router.push(`/scan/jobs/detail?id=${job.id}`);
        }}
      />
    </div>
  );
}

const STAT_TONES = {
  primary: { icon: "bg-primary/10 text-primary ring-primary/20", glow: "bg-primary/10" },
  blue: { icon: "bg-sky-500/10 text-sky-400 ring-sky-500/20", glow: "bg-sky-500/10" },
  amber: { icon: "bg-amber-500/10 text-amber-400 ring-amber-500/20", glow: "bg-amber-500/10" },
  emerald: { icon: "bg-emerald-500/10 text-emerald-400 ring-emerald-500/20", glow: "bg-emerald-500/10" },
} as const;

function StatCard({
  label,
  value,
  icon,
  hint,
  tone = "primary",
}: {
  label: string;
  value: number;
  icon: React.ReactNode;
  hint: string;
  tone?: keyof typeof STAT_TONES;
}) {
  return (
    <Card className="relative overflow-hidden py-4">
      <div
        aria-hidden
        className={cn(
          "pointer-events-none absolute -top-10 -right-10 size-28 rounded-full blur-2xl",
          STAT_TONES[tone].glow,
        )}
      />
      <CardContent className="relative flex items-start justify-between gap-3 px-4">
        <div className="min-w-0">
          <p className="truncate font-medium text-[10px] text-muted-foreground uppercase tracking-wider">{label}</p>
          <p className="mt-1.5 font-semibold text-3xl tabular-nums leading-none">{value}</p>
          <p className="mt-2 truncate text-[10px] text-muted-foreground/80">{hint}</p>
        </div>
        <div
          className={cn("grid size-9 shrink-0 place-items-center rounded-lg ring-1 ring-inset", STAT_TONES[tone].icon)}
        >
          {icon}
        </div>
      </CardContent>
    </Card>
  );
}

function JobCard({
  job,
  progress,
  onChanged,
}: {
  job: ScanJob;
  progress?: ProgressMap[string];
  onChanged: () => void;
}) {
  const meta = SCAN_JOB_STATUS_META[job.status] ?? SCAN_JOB_STATUS_META.draft;
  const pct =
    progress && progress.work_items > 0
      ? Math.round((progress.work_done / progress.work_items) * 100)
      : meta.progress;
  const targets = scanTargets(job.scope_snapshot as Record<string, unknown> | undefined);

  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn();
      toast.success(ok);
      onChanged();
    } catch (err) {
      toast.error((err as Error).message);
    }
  };

  return (
    <Card className="transition-colors hover:border-primary/30">
      <CardHeader className="gap-2 pb-2">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <CardTitle className="flex min-w-0 items-center gap-2 text-base">
              <Link href={`/scan/jobs/detail?id=${job.id}`} className="truncate hover:underline">
                {job.name}
              </Link>
              <span className="shrink-0 font-mono text-muted-foreground text-xs">#{job.id}</span>
            </CardTitle>
            <div className="mt-1 flex flex-wrap items-center gap-1.5">
              <ScanStatusBadge status={job.status} />
              <ScanSourceBadge source={job.target_source} />
              <Badge variant="outline" className="text-[10px]">
                {job.origin === "schedule" ? t("Scheduled") : t("Manual")}
              </Badge>
              {job.profile_name && (
                <Badge variant="outline" className="text-[10px]">
                  {job.profile_name}
                </Badge>
              )}
            </div>
          </div>
          <ScanTime value={job.created_at} />
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <div>
          <div className="mb-1 flex items-center justify-between text-[11px] text-muted-foreground">
            <span>
              {progress
                ? t("{done}/{total} work items", { done: progress.work_done, total: progress.work_items })
                : t("Waiting for work items")}
            </span>
            <span>{pct}%</span>
          </div>
          <Progress value={pct} className="h-1.5" />
        </div>

        <div className="flex flex-wrap gap-1.5">
          {(progress?.engines?.length ? progress.engines : ["subfinder", "httpx", "nuclei"]).map((engine) => (
            <Badge key={engine} variant="secondary" className="font-mono text-[10px]">
              {engine}
            </Badge>
          ))}
        </div>

        <div className="min-h-8 text-muted-foreground text-xs">
          {targets.length > 0 ? (
            <div className="flex flex-wrap gap-1">
              {targets.slice(0, 4).map((target) => (
                <span key={target} className="max-w-full truncate rounded bg-muted px-1.5 py-0.5 font-mono text-[10px]">
                  {target}
                </span>
              ))}
              {targets.length > 4 && <span className="text-[10px]">+{targets.length - 4}</span>}
            </div>
          ) : (
            <span>{t("No targets snapshotted")}</span>
          )}
        </div>

        <div className="flex items-center justify-between gap-2 border-t pt-2">
          <div className="flex flex-wrap gap-3 text-[11px] text-muted-foreground">
            <span>{t("Observations")}: {progress?.observations ?? 0}</span>
            <span>{t("Candidates")}: {progress?.candidates ?? 0}</span>
            {progress?.work_failed ? <span className="text-destructive">{t("Failed work")}: {progress.work_failed}</span> : null}
          </div>
          <div className="flex items-center gap-1">
            {job.status === "running" && (
              <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => act(() => api.scanPauseJob(job.id), t("Scan paused"))}>
                {t("Pause")}
              </Button>
            )}
            {job.status === "paused" && (
              <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => act(() => api.scanResumeJob(job.id), t("Scan resumed"))}>
                {t("Resume")}
              </Button>
            )}
            {(job.status === "queued" || job.status === "running" || job.status === "paused") && (
              <Button variant="ghost" size="sm" className="h-7 px-2 text-destructive text-xs" onClick={() => act(() => api.scanCancelJob(job.id), t("Scan cancelled"))}>
                {t("Cancel")}
              </Button>
            )}
            <Button variant="outline" size="sm" className="h-7 px-2 text-xs" asChild>
              <Link href={`/scan/jobs/detail?id=${job.id}`}>{t("Details")}</Link>
            </Button>
          </div>
        </div>
      </CardContent>
    </Card>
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
      const r = await api.scanCreateJob({
        name: name.trim() || undefined,
        profile_id: profileId ? Number(profileId) : undefined,
        scope,
        node_placement: placement,
        allow_remote_overflow: placement === "local_first" && overflow,
        start: true,
      });
      onCreated(r.job);
      onOpenChange(false);
      setName("");
      setTargets("");
      setOverflow(false);
    } catch (err) {
      toast.error(t("Create scan failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("New one-shot scan")}</DialogTitle>
          <DialogDescription>
            {t("Targets must already be operator-approved in the task or company scope. The server snapshots the resolved scope on the job.")}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-4">
          <div className="grid gap-1.5">
            <Label>{t("Name")}</Label>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t("Optional; generated when empty")} />
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Targets (one per line)")}</Label>
            <Textarea
              value={targets}
              onChange={(e) => setTargets(e.target.value)}
              rows={7}
              placeholder={"example.com\n*.example.com\n198.51.100.10\nhttps://app.example.com/"}
              className="font-mono text-xs"
            />
            <p className="text-muted-foreground text-xs">
              {t("Domains, IPs or URLs. Lines starting with # are ignored.")}
            </p>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="grid gap-1.5">
              <Label>{t("Workflow")}</Label>
              <Select value={profileId} onValueChange={setProfileId}>
                <SelectTrigger>
                  <SelectValue placeholder={t("Built-in web baseline")} />
                </SelectTrigger>
                <SelectContent>
                  {templates.map((p) => (
                    <SelectItem key={p.id} value={String(p.id)}>
                      {p.name} v{p.version}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label>{t("Node placement")}</Label>
              <Select value={placement} onValueChange={setPlacement}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="local_only">{t("Local node only")}</SelectItem>
                  <SelectItem value="local_first">{t("Local first")}</SelectItem>
                  <SelectItem value="auto">{t("Any online node")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
          {placement === "local_first" && (
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={overflow} onCheckedChange={(v) => setOverflow(v === true)} />
              {t("Allow remote overflow when the local node is busy or offline")}
            </label>
          )}
        </div>
        <DialogFooter>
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
