"use client";

import * as React from "react";

import { RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { AccessSessionList } from "@/components/access/access-session-list";
import { Button } from "@/components/ui/button";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { PostexSession } from "@/lib/types";

export function AccessTab({ taskId }: { taskId: string }) {
  const [sessions, setSessions] = React.useState<PostexSession[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const requestSeq = React.useRef(0);

  const load = React.useCallback(
    async (quiet = false) => {
      const task = Number(taskId);
      if (!Number.isFinite(task) || task <= 0) {
        setSessions([]);
        setLoading(false);
        return;
      }
      const seq = ++requestSeq.current;
      if (!quiet) setRefreshing(true);
      try {
        const result = await api.accessSessions({ task, limit: 100 });
        if (seq === requestSeq.current) setSessions(result.sessions);
      } catch (err) {
        if (seq === requestSeq.current) toast.error((err as Error).message);
      } finally {
        if (seq === requestSeq.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [taskId],
  );

  React.useEffect(() => {
    void load();
    return setVisibleInterval(() => void load(true), 15000);
  }, [load]);

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <div>
          <h2 className="font-medium text-sm">{t("Access sessions")}</h2>
          <p className="text-muted-foreground text-xs">
            {t("C2 and WebShell sessions used by this task, including sessions created by another task.")}
          </p>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <span className="text-muted-foreground text-xs">{t("{count} sessions", { count: sessions.length })}</span>
          <Button size="sm" variant="outline" disabled={refreshing} onClick={() => void load()}>
            <RefreshCwIcon className={refreshing ? "size-4 animate-spin" : "size-4"} />
            {t("Refresh")}
          </Button>
        </div>
      </div>
      <AccessSessionList
        sessions={sessions}
        loading={loading}
        emptyTitle={t("No Access sessions for this task")}
        emptyDescription={t("Run a WebShell command or C2 task from this task to create an Access session.")}
      />
    </div>
  );
}
