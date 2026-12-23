"use client";

import * as React from "react";

import { DownloadIcon, InboxIcon, LoaderCircleIcon, RefreshCwIcon, Trash2Icon, XIcon } from "lucide-react";
import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ExportJob } from "@/lib/types";
import { cn } from "@/lib/utils";
import { notifyExportJobsChanged, useExportJobs } from "@/providers/export-jobs-provider";

const STATUS_LABEL: Record<string, string> = {
  queued: "Queued",
  running: "Exporting",
  succeeded: "Ready",
  failed: "Failed",
  cancelled: "Cancelled",
};

function jobLabel(job: ExportJob) {
  const params = (job.params ?? {}) as {
    display?: { company_name?: string; type?: string };
    company_name?: string;
    plane?: string;
  };
  if (job.kind === "findings") return t("Finding report");
  if (job.kind === "finding_issues") return t("Finding issue report");
  if (params.display?.company_name || params.company_name) {
    return params.display?.company_name || params.company_name || t("Asset export");
  }
  if (params.plane) return t("Asset export · {plane}", { plane: params.plane });
  return t("Asset export");
}

export function ExportHistory() {
  const { jobs, loading, refresh, acknowledge, download, remove, clearFinished } = useExportJobs();
  const [filter, setFilter] = React.useState<"all" | "active" | "finished">("all");
  const [busy, setBusy] = React.useState<number | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<ExportJob | null>(null);
  const [clearOpen, setClearOpen] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);
  const visible = jobs.filter((job) => {
    if (filter === "active") return job.status === "queued" || job.status === "running";
    if (filter === "finished")
      return job.status === "succeeded" || job.status === "failed" || job.status === "cancelled";
    return true;
  });
  const counts = {
    all: jobs.length,
    active: jobs.filter((job) => job.status === "queued" || job.status === "running").length,
    finished: jobs.filter((job) => job.status === "succeeded" || job.status === "failed" || job.status === "cancelled")
      .length,
  };
  const filteredEmpty = jobs.length > 0 && visible.length === 0;

  const act = async (job: ExportJob, action: "cancel" | "retry") => {
    setBusy(job.id);
    try {
      if (action === "cancel") await api.cancelExportJob(job.id);
      else await api.retryExportJob(job.id);
      notifyExportJobsChanged();
      await refresh();
    } finally {
      setBusy(null);
    }
  };

  const deleteRecord = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await remove(deleteTarget.id);
      toast.success(t("Export record deleted"));
      setDeleteTarget(null);
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setDeleting(false);
    }
  };

  const clearRecords = async () => {
    setDeleting(true);
    try {
      await clearFinished();
      toast.success(t("Finished exports cleared"));
      setClearOpen(false);
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setDeleting(false);
    }
  };

  return (
    <Card id="exports" className="min-w-0 scroll-mt-24">
      <CardHeader>
        <div className="flex min-w-0 items-start gap-3">
          <span className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-primary/[0.08] text-primary ring-1 ring-primary/10">
            <DownloadIcon className="size-4" />
          </span>
          <div className="min-w-0 space-y-0.5">
            <CardTitle>{t("Export history")}</CardTitle>
            <CardDescription className="text-xs">
              {t("Exports run in the background and are kept for 7 days.")}
            </CardDescription>
          </div>
        </div>
        {jobs.length > 0 && (
          <CardAction>
            <div className="flex flex-wrap items-center justify-end gap-2">
              <div className="flex items-center gap-0.5 rounded-lg bg-muted/55 p-0.5 ring-1 ring-border/70">
                {(["all", "active", "finished"] as const).map((value) => (
                  <Button
                    key={value}
                    size="xs"
                    variant="ghost"
                    className={cn(
                      "h-7 gap-1.5 rounded-md px-2.5 text-xs shadow-none",
                      filter === value
                        ? "bg-background text-foreground shadow-sm ring-1 ring-border/60 hover:bg-background"
                        : "text-muted-foreground hover:text-foreground",
                    )}
                    onClick={() => setFilter(value)}
                  >
                    {t(value === "all" ? "All" : value === "active" ? "In progress" : "Finished")}
                    <span className="text-[10px] tabular-nums opacity-60">{counts[value]}</span>
                  </Button>
                ))}
              </div>
              {counts.finished > 0 && (
                <Button
                  size="sm"
                  variant="ghost"
                  className="h-8 gap-1.5 text-muted-foreground text-xs hover:text-destructive"
                  onClick={() => setClearOpen(true)}
                >
                  <Trash2Icon className="size-3.5" /> {t("Clear finished")}
                </Button>
              )}
            </div>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="flex flex-col gap-2.5">
        {loading && jobs.length === 0 && (
          <div className="flex min-h-32 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border/80 bg-muted/20">
            <LoaderCircleIcon className="size-5 animate-spin text-primary" />
            <span className="text-muted-foreground text-xs">{t("Loading…")}</span>
          </div>
        )}
        {!loading && visible.length === 0 && (
          <div className="flex min-h-32 flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border/80 bg-muted/20 px-6 py-6 text-center">
            <span className="flex size-10 items-center justify-center rounded-2xl bg-background text-muted-foreground ring-1 ring-border/70 shadow-xs">
              <InboxIcon className="size-5" />
            </span>
            <div className="space-y-1">
              <p className="font-medium text-sm">
                {t(filteredEmpty ? "No exports in this view" : "No export records yet.")}
              </p>
              <p className="mx-auto max-w-sm text-muted-foreground text-xs leading-relaxed">
                {t(
                  filteredEmpty
                    ? "Try another status filter."
                    : "Exports started from assets, companies or findings will appear here with their progress and download links.",
                )}
              </p>
            </div>
          </div>
        )}
        {visible.map((job) => {
          const active = job.status === "queued" || job.status === "running";
          return (
            <div key={job.id} className="flex flex-wrap items-center gap-3 rounded-lg border px-3 py-2.5">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="truncate font-medium text-sm">{jobLabel(job)}</p>
                  <Badge variant={job.status === "failed" ? "destructive" : "secondary"}>
                    {t(STATUS_LABEL[job.status] ?? job.status)}
                  </Badge>
                  <span className="text-muted-foreground text-[10px] uppercase">{job.format}</span>
                </div>
                <p className="mt-1 text-muted-foreground text-xs">
                  {new Date(job.created_at).toLocaleString()}
                  {active ? ` · ${job.stage || t("Exporting")} ${job.progress}%` : ""}
                  {job.status === "failed" && job.error ? ` · ${job.error}` : ""}
                </p>
                {active && (
                  <div className="mt-1.5 h-1 max-w-sm overflow-hidden rounded-full bg-muted">
                    <div
                      className="h-full rounded-full bg-primary transition-all"
                      style={{ width: `${job.progress}%` }}
                    />
                  </div>
                )}
              </div>
              <div className="flex items-center gap-1">
                {job.status === "succeeded" && (
                  <>
                    <Button size="sm" variant="outline" onClick={() => void download(job.id)}>
                      <DownloadIcon className="size-3.5" /> {t("Download")}
                    </Button>
                    {!job.acknowledged_at && (
                      <Button size="xs" variant="ghost" onClick={() => void acknowledge([job.id])}>
                        {t("Mark read")}
                      </Button>
                    )}
                  </>
                )}
                {active && (
                  <Button size="sm" variant="ghost" disabled={busy === job.id} onClick={() => void act(job, "cancel")}>
                    <XIcon className="size-3.5" /> {t("Cancel")}
                  </Button>
                )}
                {(job.status === "failed" || job.status === "cancelled") && (
                  <Button size="sm" variant="outline" disabled={busy === job.id} onClick={() => void act(job, "retry")}>
                    <RefreshCwIcon className="size-3.5" /> {t("Retry")}
                  </Button>
                )}
                {!active && (
                  <Button
                    size="sm"
                    variant="ghost"
                    className="text-muted-foreground hover:text-destructive"
                    disabled={deleting}
                    aria-label={t("Delete export record")}
                    onClick={() => setDeleteTarget(job)}
                  >
                    <Trash2Icon className="size-3.5" /> {t("Delete")}
                  </Button>
                )}
              </div>
            </div>
          );
        })}
      </CardContent>
      <AlertDialog open={Boolean(deleteTarget)} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Delete export record?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("The record and generated file will be removed. This cannot be undone.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deleting} onClick={() => void deleteRecord()}>
              {t("Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog open={clearOpen} onOpenChange={setClearOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Clear finished exports?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("All finished export records and generated files will be removed. This cannot be undone.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deleting} onClick={() => void clearRecords()}>
              {t("Clear finished")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
