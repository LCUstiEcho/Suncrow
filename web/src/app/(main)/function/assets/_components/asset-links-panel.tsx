"use client";

import * as React from "react";

import { ArrowUpRightIcon, CheckIcon, Loader2Icon, WaypointsIcon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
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

function reviewStateLabel(state?: string): string {
  if (state === "confirmed") return t("Confirmed");
  if (state === "rejected") return t("Rejected");
  return t("Unreviewed");
}

function evidenceValue(value: unknown): string {
  if (typeof value === "boolean") return value ? t("Yes") : t("No");
  if (value == null) return "";
  if (typeof value === "object") return JSON.stringify(value);
  return String(value);
}

function SectionHeading({ title, count, right }: { title: string; count: number; right?: React.ReactNode }) {
  return (
    <div className="mb-2 flex items-center justify-between gap-2">
      <div className="flex items-center gap-2">
        <h3 className="font-medium text-muted-foreground text-xs uppercase tracking-wide">{title}</h3>
        <span className="rounded-full bg-muted px-1.5 py-0.5 font-medium text-[10px] text-muted-foreground tabular-nums">
          {count}
        </span>
      </div>
      {right}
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
  canReview = false,
  includeRejected = false,
  onIncludeRejectedChange,
  onChanged,
}: {
  links: AssetLinks | null;
  loading: boolean;
  error?: string;
  onOpenFinding?: (id: number) => void;
  onOpenTask?: (id: number) => void;
  onOpenRelation?: (relation: AssetPlaneRelation) => void;
  canReview?: boolean;
  includeRejected?: boolean;
  onIncludeRejectedChange?: (value: boolean) => void;
  onChanged?: () => void;
}) {
  const [busyRelationId, setBusyRelationId] = React.useState<number | null>(null);
  const [rejectingRelationId, setRejectingRelationId] = React.useState<number | null>(null);
  const [rejectReason, setRejectReason] = React.useState("");
  const [reviewError, setReviewError] = React.useState<{ id: number; message: string } | null>(null);

  const submitReview = async (relationId: number, decision: "confirm" | "reject", reason: string) => {
    if (decision === "reject" && !reason.trim()) {
      setReviewError({ id: relationId, message: t("Reason (required for rejection)") });
      return;
    }
    setBusyRelationId(relationId);
    setReviewError(null);
    try {
      await api.reviewAssetRelation(relationId, decision, reason.trim());
      toast.success(decision === "confirm" ? t("Relation confirmed") : t("Relation rejected"));
      setRejectingRelationId(null);
      setRejectReason("");
      onChanged?.();
    } catch (error) {
      setReviewError({ id: relationId, message: String((error as Error)?.message ?? error) });
    } finally {
      setBusyRelationId(null);
    }
  };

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
        <SectionHeading
          title={t("Relations")}
          count={links.counts.relations}
          right={
            onIncludeRejectedChange ? (
              <button
                type="button"
                aria-pressed={includeRejected}
                onClick={() => onIncludeRejectedChange(!includeRejected)}
                className={cn(
                  "rounded-md px-1.5 py-0.5 text-[10px] transition-colors",
                  includeRejected
                    ? "bg-primary/10 text-primary"
                    : "text-muted-foreground hover:bg-muted hover:text-foreground",
                )}
              >
                {includeRejected ? t("Hide rejected") : t("Show rejected")}
              </button>
            ) : null
          }
        />
        {links.relations.length === 0 ? (
          <p className="rounded-lg border border-dashed px-3 py-3 text-muted-foreground text-xs">
            {t("No relationships recorded for this asset yet.")}
          </p>
        ) : (
          <div className="space-y-1.5">
            {links.relations.map((relation, index) => (
              <div
                key={`${relation.relation_kind}:${relation.other_ref_id}:${index}`}
                className="space-y-2 rounded-lg border bg-muted/15 px-2.5 py-2"
              >
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    disabled={!onOpenRelation}
                    onClick={() => onOpenRelation?.(relation)}
                    className="flex min-w-0 flex-1 items-center gap-2 text-left transition-colors disabled:cursor-default"
                  >
                    <WaypointsIcon className="size-3.5 shrink-0 text-muted-foreground" />
                    <Badge
                      variant="secondary"
                      className="h-5 shrink-0 px-1.5 text-[10px]"
                      title={relation.relation_kind}
                    >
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
                  </button>
                  <Badge
                    variant="outline"
                    className={cn("h-5 shrink-0 px-1.5 text-[10px]", RELATION_STATE_TONE[relation.state])}
                    title={relation.state}
                  >
                    {relationStateLabel(relation.state)}
                  </Badge>
                  {onOpenRelation && <ArrowUpRightIcon className="size-3.5 shrink-0 text-muted-foreground" />}
                </div>

                <div className="flex flex-wrap items-center gap-1.5 pl-5">
                  <Badge
                    variant="outline"
                    className={cn(
                      "h-5 px-1.5 text-[10px] font-normal",
                      relation.review_state === "confirmed"
                        ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
                        : relation.review_state === "rejected"
                          ? "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-400"
                          : "text-muted-foreground",
                    )}
                  >
                    {reviewStateLabel(relation.review_state)}
                  </Badge>
                  {Number.isFinite(relation.confidence) && (
                    <span className="text-[10px] text-muted-foreground tabular-nums">
                      {t("Confidence")}{" "}
                      {Math.round(
                        relation.confidence <= 1 ? relation.confidence * 100 : relation.confidence,
                      )}
                      %
                    </span>
                  )}
                  {relation.source_kind && (
                    <span className="text-[10px] text-muted-foreground">
                      {t("Source")}: {relation.source_kind}
                    </span>
                  )}
                  {relation.confirmed_at && (
                    <span className="text-[10px] text-muted-foreground">
                      {t("Confirmed at")}: {formatShortDateTime(relation.confirmed_at, { seconds: false })}
                    </span>
                  )}
                  {canReview && relation.relation_id > 0 ? (
                    <>
                      <Button
                        variant="outline"
                        size="sm"
                        className="h-6 px-2 text-[10px]"
                        disabled={busyRelationId === relation.relation_id || relation.review_state === "confirmed"}
                        onClick={() => void submitReview(relation.relation_id, "confirm", relation.review_reason ?? "")}
                      >
                        {busyRelationId === relation.relation_id ? (
                          <Loader2Icon className="size-3 animate-spin" />
                        ) : (
                          <CheckIcon className="size-3" />
                        )}
                        {t("Confirm")}
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        className="h-6 px-2 text-[10px] text-red-700 hover:text-red-700 dark:text-red-400"
                        disabled={busyRelationId === relation.relation_id || relation.review_state === "rejected"}
                        onClick={() => {
                          setRejectingRelationId(relation.relation_id);
                          setRejectReason(relation.review_reason ?? "");
                          setReviewError(null);
                        }}
                      >
                        <XIcon className="size-3" />
                        {t("Reject")}
                      </Button>
                    </>
                  ) : null}
                </div>

                {rejectingRelationId === relation.relation_id ? (
                  <div className="space-y-1.5 rounded-md border border-red-500/20 bg-red-500/[0.035] p-2">
                    <textarea
                      value={rejectReason}
                      maxLength={500}
                      rows={2}
                      onChange={(event) => setRejectReason(event.target.value)}
                      placeholder={t("Reason (required for rejection)")}
                      className="w-full resize-y rounded-md border bg-background px-2 py-1.5 text-xs outline-none focus:border-primary/40"
                    />
                    <div className="flex items-center justify-end gap-1.5">
                      <Button
                        variant="ghost"
                        size="sm"
                        className="h-6 px-2 text-[10px]"
                        disabled={busyRelationId === relation.relation_id}
                        onClick={() => {
                          setRejectingRelationId(null);
                          setRejectReason("");
                        }}
                      >
                        {t("Cancel")}
                      </Button>
                      <Button
                        variant="destructive"
                        size="sm"
                        className="h-6 px-2 text-[10px]"
                        disabled={busyRelationId === relation.relation_id || !rejectReason.trim()}
                        onClick={() => void submitReview(relation.relation_id, "reject", rejectReason)}
                      >
                        {busyRelationId === relation.relation_id && <Loader2Icon className="size-3 animate-spin" />}
                        {t("Confirm rejection")}
                      </Button>
                    </div>
                  </div>
                ) : null}

                {reviewError?.id === relation.relation_id ? (
                  <p className="pl-5 text-[10px] text-destructive">{reviewError.message}</p>
                ) : null}

                {relation.reviewed_by || relation.reviewed_at || relation.review_reason ? (
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 pl-5 text-[10px] text-muted-foreground">
                    {relation.reviewed_by ? (
                      <span>
                        {t("Reviewer")}: {relation.reviewed_by}
                      </span>
                    ) : null}
                    {relation.reviewed_at ? (
                      <span>
                        {t("Reviewed at")}: {formatShortDateTime(relation.reviewed_at, { seconds: false, empty: "" })}
                      </span>
                    ) : null}
                    {relation.review_reason ? (
                      <span className="w-full break-words">
                        {t("Reason")}: {relation.review_reason}
                      </span>
                    ) : null}
                  </div>
                ) : null}

                {relation.evidence && Object.keys(relation.evidence).length > 0 ? (
                  <details className="group pl-5 text-[10px]">
                    <summary className="cursor-pointer select-none text-muted-foreground hover:text-foreground">
                      {t("Evidence")} ({Object.keys(relation.evidence).length})
                    </summary>
                    <dl className="mt-1.5 grid gap-x-3 gap-y-1 rounded-md border border-border/60 bg-background/60 p-2 sm:grid-cols-2">
                      {Object.entries(relation.evidence).map(([key, value]) => (
                        <div key={key} className="min-w-0">
                          <dt className="truncate font-mono text-muted-foreground">{key.replaceAll("_", " ")}</dt>
                          <dd className="break-words">{evidenceValue(value)}</dd>
                        </div>
                      ))}
                    </dl>
                  </details>
                ) : null}
              </div>
            ))}
          </div>
        )}
      </section>

      {(links.clues ?? []).length > 0 && (
        <section>
          <SectionHeading title={t("Next verification leads")} count={links.clues?.length ?? 0} />
          <p className="mb-1.5 text-[10px] text-muted-foreground">
            {t("Leads only: derived from confirmed reviews or evidenced relations, not a proven attack path.")}
          </p>
          <div className="space-y-1.5">
            {(links.clues ?? []).map((clue) => (
              <div
                key={`${clue.relation_id}:${clue.other_ref_id}`}
                className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed bg-muted/10 px-2.5 py-1.5 text-[11px]"
              >
                <Badge variant="secondary" className="h-5 shrink-0 px-1.5 text-[10px]">
                  {relationKindLabel(clue.relation_kind)}
                </Badge>
                <span className="min-w-0 flex-1 truncate">
                  <span className="text-muted-foreground">{planeLabel(clue.other_plane)}</span>
                  {" · "}
                  <span className="font-medium">{clue.other_name || clue.other_kind}</span>
                </span>
                <span className="shrink-0 text-[10px] text-muted-foreground tabular-nums">
                  {Math.round(clue.confidence <= 1 ? clue.confidence * 100 : clue.confidence)}%
                </span>
                <span className="shrink-0 text-[10px] text-muted-foreground">
                  {clue.basis === "review_confirmed" ? t("Review confirmed") : t("Observed evidence")}
                </span>
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
