"use client";

import * as React from "react";

import { DownloadIcon, LoaderCircleIcon, RefreshCwIcon, XIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ExportJob } from "@/lib/types";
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
  if (params.display?.company_name || params.company_name) {
    return params.display?.company_name || params.company_name || t("Asset export");
  }
  if (params.plane) return t("Asset export · {plane}", { plane: params.plane });
  return t("Asset export");
}

export function ExportHistory() {
  const { jobs, loading, refresh, acknowledge, download } = useExportJobs();
  const [filter, setFilter] = React.useState<"all" | "active" | "finished">("all");
  const [busy, setBusy] = React.useState<number | null>(null);
  const visible = jobs.filter((job) => {
    if (filter === "active") return job.status === "queued" || job.status === "running";
    if (filter === "finished")
      return job.status === "succeeded" || job.status === "failed" || job.status === "cancelled";
    return true;
  });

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

  return (
    <Card id="exports" className="min-w-0 scroll-mt-24">
      <CardHeader className="flex-row flex-wrap items-start justify-between gap-3">
        <div>
          <CardTitle className="flex items-center gap-2">
            <DownloadIcon className="size-4" /> {t("Export history")}
          </CardTitle>
          <CardDescription>{t("Exports run in the background and are kept for 7 days.")}</CardDescription>
        </div>
        <div className="flex items-center gap-1 rounded-lg border p-0.5">
          {(["all", "active", "finished"] as const).map((value) => (
            <Button
              key={value}
              size="xs"
              variant={filter === value ? "secondary" : "ghost"}
              className="h-7 px-2 text-xs"
              onClick={() => setFilter(value)}
            >
              {t(value === "all" ? "All" : value === "active" ? "In progress" : "Finished")}
            </Button>
          ))}
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-2">
        {loading && jobs.length === 0 && (
          <div className="flex items-center gap-2 py-5 text-muted-foreground text-xs">
            <LoaderCircleIcon className="size-4 animate-spin" /> {t("Loading…")}
          </div>
        )}
        {!loading && visible.length === 0 && (
          <p className="py-5 text-center text-muted-foreground text-sm">{t("No export records yet.")}</p>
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
              </div>
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}
