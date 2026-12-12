"use client";

import type * as React from "react";

import { Building2Icon, CrosshairIcon, NetworkIcon, SquareTerminalIcon } from "lucide-react";

import { AccessNetworkPathBadge } from "@/components/access/access-badges";
import { t } from "@/i18n";
import type { PostexSession } from "@/lib/types";

function Chip({ label, value, icon }: { label: string; value: string; icon?: React.ReactNode }) {
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5 rounded-md border border-border/70 bg-muted/30 px-2 py-1 text-xs">
      {icon}
      <span className="text-muted-foreground">{label}</span>
      <span className="truncate font-medium">{value}</span>
    </span>
  );
}

// firstText returns the first non-empty value. Display labels treat "" the same
// as null; `??` alone would render an empty chip.
function firstText(...values: Array<string | number | null | undefined>): string {
  for (const value of values) {
    if (value === null || value === undefined) continue;
    const text = String(value);
    if (text.trim() !== "") return text;
  }
  return "";
}

export function AccessContextBar({
  session,
  taskLabel,
  networkPath,
}: {
  session: PostexSession;
  taskLabel?: string;
  networkPath?: string;
}) {
  const target = firstText(session.target_host, session.hostname, `#${session.id}`);
  const taskValue = firstText(taskLabel, session.origin_task_id);
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <Chip
        label={t("Company")}
        value={firstText(session.company_name, session.company_id)}
        icon={<Building2Icon className="size-3.5 text-muted-foreground" />}
      />
      <Chip
        label={t("Asset")}
        value={firstText(session.asset_label, session.asset_id ? `#${session.asset_id}` : "", t("Unattributed"))}
        icon={<NetworkIcon className="size-3.5 text-muted-foreground" />}
      />
      {taskValue && (
        <Chip
          label={t("Task")}
          value={taskValue}
          icon={<SquareTerminalIcon className="size-3.5 text-muted-foreground" />}
        />
      )}
      <Chip label={t("Target")} value={target} icon={<CrosshairIcon className="size-3.5 text-muted-foreground" />} />
      <AccessNetworkPathBadge path={networkPath ?? (session.kind === "c2" ? "provider" : "direct")} />
    </div>
  );
}
