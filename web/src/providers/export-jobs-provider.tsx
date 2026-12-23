"use client";

import * as React from "react";

import { api } from "@/lib/api";
import type { ExportJob } from "@/lib/types";

export const EXPORT_JOBS_REFRESH_EVENT = "suncrow:export-jobs-refresh";

export function notifyExportJobsChanged() {
  if (typeof window !== "undefined") window.dispatchEvent(new Event(EXPORT_JOBS_REFRESH_EVENT));
}

type ExportJobsContextValue = {
  jobs: ExportJob[];
  unread: number;
  loading: boolean;
  refresh: () => Promise<void>;
  acknowledge: (ids?: number[]) => Promise<void>;
  download: (id: number) => Promise<void>;
  remove: (id: number) => Promise<void>;
  clearFinished: () => Promise<void>;
};

const ExportJobsContext = React.createContext<ExportJobsContextValue | null>(null);

export function ExportJobsProvider({ children }: { readonly children: React.ReactNode }) {
  const [jobs, setJobs] = React.useState<ExportJob[]>([]);
  const [unread, setUnread] = React.useState(0);
  const [loading, setLoading] = React.useState(true);
  const alive = React.useRef(true);
  const requestSeq = React.useRef(0);

  const refresh = React.useCallback(async () => {
    const seq = ++requestSeq.current;
    try {
      const result = await api.exportJobs(30);
      if (!alive.current || seq !== requestSeq.current) return;
      setJobs(Array.isArray(result.items) ? result.items : []);
      setUnread(result.unread ?? 0);
    } catch {
      // Keep the last known list during transient polling failures.
    } finally {
      if (alive.current && seq === requestSeq.current) setLoading(false);
    }
  }, []);

  const active = jobs.some((job) => job.status === "queued" || job.status === "running");

  React.useEffect(() => {
    alive.current = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const schedule = () => {
      if (!alive.current) return;
      timer = setTimeout(
        async () => {
          await refresh();
          schedule();
        },
        active ? 2_000 : 20_000,
      );
    };
    const onFocus = () => void refresh();
    const onChange = () => void refresh();
    void refresh().finally(schedule);
    window.addEventListener("focus", onFocus);
    window.addEventListener(EXPORT_JOBS_REFRESH_EVENT, onChange);
    return () => {
      alive.current = false;
      if (timer) clearTimeout(timer);
      window.removeEventListener("focus", onFocus);
      window.removeEventListener(EXPORT_JOBS_REFRESH_EVENT, onChange);
    };
  }, [refresh, active]);

  const acknowledge = React.useCallback(
    async (ids?: number[]) => {
      await api.acknowledgeExportJobs(ids);
      await refresh();
    },
    [refresh],
  );

  const download = React.useCallback(async (id: number) => {
    await api.downloadExportJob(id);
  }, []);

  const remove = React.useCallback(
    async (id: number) => {
      const result = await api.deleteExportJob(id);
      setJobs((current) => current.filter((job) => job.id !== id));
      setUnread(result.unread ?? 0);
      await refresh();
    },
    [refresh],
  );

  const clearFinished = React.useCallback(async () => {
    const result = await api.clearFinishedExportJobs();
    setJobs((current) => current.filter((job) => job.status === "queued" || job.status === "running"));
    setUnread(result.unread ?? 0);
    await refresh();
  }, [refresh]);

  const value = React.useMemo(
    () => ({ jobs, unread, loading, refresh, acknowledge, download, remove, clearFinished }),
    [jobs, unread, loading, refresh, acknowledge, download, remove, clearFinished],
  );

  return <ExportJobsContext.Provider value={value}>{children}</ExportJobsContext.Provider>;
}

export function useExportJobs() {
  const value = React.useContext(ExportJobsContext);
  if (!value) throw new Error("useExportJobs must be used inside ExportJobsProvider");
  return value;
}
