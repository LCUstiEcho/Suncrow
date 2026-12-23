"use client";

import * as React from "react";

import { StatCard } from "@/components/stat-card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { FindingCaseGlobalStats } from "@/lib/types";

// Issue-centric summary for the dashboard: issue_count is the primary number,
// observation_count is the expanded finding total.
export function IssueStatsCard({ companyId }: { companyId?: number | null }) {
  const [stats, setStats] = React.useState<FindingCaseGlobalStats | null>(null);

  React.useEffect(() => {
    let alive = true;
    const load = async () => {
      try {
        const next = await api.findingCaseGlobalStats(companyId ? { company: String(companyId) } : {});
        if (alive) setStats(next);
      } catch {
        // keep stale data and retry on the next tick
      }
    };
    void load();
    const stop = setVisibleInterval(load, 15000);
    return () => {
      alive = false;
      stop();
    };
  }, [companyId]);

  if (!stats) return null;
  return (
    <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
      <StatCard label={t("Issues")} value={stats.issue_count} compact hint={t("Primary count")} />
      <StatCard label={t("Grouped issues")} value={stats.grouped_issue_count} compact />
      <StatCard label={t("Standalone findings")} value={stats.standalone_issue_count} compact />
      <StatCard label={t("Observations")} value={stats.observation_count} compact />
    </div>
  );
}
