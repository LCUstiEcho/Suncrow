"use client";

import { ArrowUpRightIcon, Loader2Icon, WaypointsIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { t } from "@/i18n";
import type { AssetLinks, AssetPlaneRelation } from "@/lib/types";
import { cn } from "@/lib/utils";

import { RELATION_STATE_TONE, relationKindLabel, relationStateLabel } from "./asset-relation-labels";

const SEVERITY_TONE: Record<string, string> = {
  critical: "border-red-500/30 bg-red-500/10 text-red-600 dark:text-red-400",
  high: "border-orange-500/30 bg-orange-500/10 text-orange-600 dark:text-orange-400",
  medium: "border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400",
  low: "border-sky-500/30 bg-sky-500/10 text-sky-600 dark:text-sky-400",
};

function planeLabel(plane: string): string {
  switch (plane) {
    case "external":
      return t("External");
    case "intranet":
      return t("Intranet");
    case "cloud":
      return t("Cloud");
    default:
      return plane;
  }
}

function SectionHeading({ title, count }: { title: string; count: number }) {
  return (
    <div className="mb-2 flex items-center gap-2">
      <h3 className="font-medium text-muted-foreground text-xs uppercase tracking-wide">{title}</h3>
      <span className="rounded-full bg-muted px-1.5 py-0.5 font-medium text-[10px] text-muted-foreground tabular-nums">
        {count}
      </span>
    </div>
  );
}

export function AssetLinksPanel({
  links,
  loading,
  error,
  onOpenFinding,
  onOpenTask,
  onOpenRelation,
}: {
  links: AssetLinks | null;
  loading: boolean;
  error?: string;
  onOpenFinding?: (id: number) => void;
  onOpenTask?: (id: number) => void;
  onOpenRelation?: (relation: AssetPlaneRelation) => void;
}) {
  if (loading && !links) {
    return (
      <div className="flex items-center gap-2 py-6 text-muted-foreground text-xs">
        <Loader2Icon className="size-3.5 animate-spin" />
        {t("Loading related items…")}
      </div>
    );
  }
  if (error) {
    return (
      <div className="rounded-lg border border-destructive/25 bg-destructive/[0.04] p-3 text-destructive text-xs">
        {error}
      </div>
    );
  }
  if (!links) return null;

  return (
    <div className="space-y-6">
      <section>
        <SectionHeading title={t("Findings")} count={links.counts.findings} />
        {links.findings.length === 0 ? (
          <p className="rounded-lg border border-dashed px-3 py-3 text-muted-foreground text-xs">
            {t("No findings reference this asset.")}
          </p>
        ) : (
          <div className="space-y-1.5">
            {links.findings.map((finding) => (
              <button
                key={finding.id}
                type="button"
                disabled={!onOpenFinding}
                onClick={() => onOpenFinding?.(finding.id)}
                className="flex w-full items-center gap-2 rounded-lg border bg-muted/15 px-2.5 py-2 text-left transition-colors hover:border-primary/35 hover:bg-muted/30 disabled:cursor-default"
              >
                <Badge
                  variant="outline"
                  className={cn("h-5 shrink-0 px-1.5 text-[10px] uppercase", SEVERITY_TONE[finding.severity])}
                >
                  {finding.severity || t("Unspecified")}
                </Badge>
                <span className="min-w-0 flex-1 truncate font-medium text-xs">{finding.name}</span>
                <span className="shrink-0 text-muted-foreground text-[11px]">{finding.status}</span>
                {onOpenFinding && <ArrowUpRightIcon className="size-3.5 shrink-0 text-muted-foreground" />}
              </button>
            ))}
          </div>
        )}
      </section>

      <section>
        <SectionHeading title={t("Tasks")} count={links.counts.tasks} />
        {links.tasks.length === 0 ? (
          <p className="rounded-lg border border-dashed px-3 py-3 text-muted-foreground text-xs">
            {t("No tasks reference this asset.")}
          </p>
        ) : (
          <div className="space-y-1.5">
            {links.tasks.map((task) => (
              <button
                key={`${task.id}:${task.role ?? ""}`}
                type="button"
                disabled={!onOpenTask}
                onClick={() => onOpenTask?.(task.id)}
                className="flex w-full items-center gap-2 rounded-lg border bg-muted/15 px-2.5 py-2 text-left transition-colors hover:border-primary/35 hover:bg-muted/30 disabled:cursor-default"
              >
                <span className="shrink-0 font-mono text-[11px] text-muted-foreground">#{task.id}</span>
                <span className="min-w-0 flex-1 truncate font-medium text-xs">{task.name}</span>
                {task.role && (
                  <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">
                    {task.role}
                  </span>
                )}
                <span className="shrink-0 text-muted-foreground text-[11px]">{task.status}</span>
                {onOpenTask && <ArrowUpRightIcon className="size-3.5 shrink-0 text-muted-foreground" />}
              </button>
            ))}
          </div>
        )}
      </section>

      <section>
        <SectionHeading title={t("Relations")} count={links.counts.relations} />
        {links.relations.length === 0 ? (
          <p className="rounded-lg border border-dashed px-3 py-3 text-muted-foreground text-xs">
            {t("No relationships recorded for this asset yet.")}
          </p>
        ) : (
          <div className="space-y-1.5">
            {links.relations.map((relation, index) => (
              <button
                key={`${relation.relation_kind}:${relation.other_ref_id}:${index}`}
                type="button"
                disabled={!onOpenRelation}
                onClick={() => onOpenRelation?.(relation)}
                className="flex w-full items-center gap-2 rounded-lg border bg-muted/15 px-2.5 py-2 text-left transition-colors hover:border-primary/35 hover:bg-muted/30 disabled:cursor-default"
              >
                <WaypointsIcon className="size-3.5 shrink-0 text-muted-foreground" />
                <Badge variant="secondary" className="h-5 shrink-0 px-1.5 text-[10px]" title={relation.relation_kind}>
                  {relationKindLabel(relation.relation_kind)}
                </Badge>
                <span className="shrink-0 text-[11px] text-muted-foreground">
                  {relation.endpoint_role === "outgoing" ? "→" : "←"}
                </span>
                <span className="min-w-0 flex-1 truncate text-xs">
                  <span className="text-muted-foreground">{planeLabel(relation.other_plane)}</span>
                  {" · "}
                  <span className="font-medium">{relation.other_name || relation.other_kind}</span>
                </span>
                {relation.other_archived ? (
                  <Badge variant="outline" className="h-5 shrink-0 px-1.5 text-[10px] text-muted-foreground">
                    {t("Archived")}
                  </Badge>
                ) : null}
                <Badge
                  variant="outline"
                  className={cn("h-5 shrink-0 px-1.5 text-[10px]", RELATION_STATE_TONE[relation.state])}
                  title={relation.state}
                >
                  {relationStateLabel(relation.state)}
                </Badge>
                {onOpenRelation && <ArrowUpRightIcon className="size-3.5 shrink-0 text-muted-foreground" />}
              </button>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
