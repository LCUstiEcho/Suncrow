"use client";

import * as React from "react";

import { RefreshCwIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type {
  AssetPriorityBusinessImpact,
  AssetPriorityBusinessImpactHistoryEntry,
  AssetPriorityEntry,
} from "@/lib/types";
import { cn } from "@/lib/utils";

function reasonText(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((row) => {
    if (!row || typeof row !== "object") return [];
    const reason = (row as Record<string, unknown>).selection_reason;
    return typeof reason === "string" && reason ? [reason] : [];
  });
}

function bandClass(band: string): string {
  switch (band) {
    case "critical":
      return "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-400";
    case "high":
      return "border-orange-500/30 bg-orange-500/10 text-orange-700 dark:text-orange-400";
    case "normal":
      return "border-blue-500/30 bg-blue-500/10 text-blue-700 dark:text-blue-400";
    case "low":
      return "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400";
    default:
      return "border-border bg-muted/50 text-muted-foreground";
  }
}

function PriorityEntryCard({ entry, onImpactSaved }: { entry: AssetPriorityEntry; onImpactSaved: () => void }) {
  const reasons = reasonText(entry.reasons);
  const label = entry.label?.trim() ?? "";
  const [history, setHistory] = React.useState<unknown[] | null>(null);
  const [historyLoading, setHistoryLoading] = React.useState(false);
  const [historyError, setHistoryError] = React.useState("");
  const [impact, setImpact] = React.useState<AssetPriorityBusinessImpact | null>(entry.business_impact ?? null);
  const [impactRating, setImpactRating] = React.useState(
    entry.business_impact ? String(entry.business_impact.rating) : "3",
  );
  const [impactRationale, setImpactRationale] = React.useState(
    entry.business_impact ? entry.business_impact.rationale : "",
  );
  const [impactSaving, setImpactSaving] = React.useState(false);
  const [impactError, setImpactError] = React.useState("");
  const [impactHistory, setImpactHistory] = React.useState<AssetPriorityBusinessImpactHistoryEntry[] | null>(null);
  const [impactHistoryLoading, setImpactHistoryLoading] = React.useState(false);
  const impactRatingId = React.useId();
  const impactRationaleId = React.useId();

  const loadImpactHistory = async () => {
    setImpactHistoryLoading(true);
    setImpactError("");
    try {
      const result = await api.assetPriorityBusinessImpactHistory(entry.score_id);
      setImpactHistory(result.entries);
    } catch (cause) {
      setImpactError(cause instanceof Error ? cause.message : t("Failed to load business impact history."));
    } finally {
      setImpactHistoryLoading(false);
    }
  };

  React.useEffect(() => {
    setImpact(entry.business_impact ?? null);
    setImpactRating(entry.business_impact ? String(entry.business_impact.rating) : "3");
    setImpactRationale(entry.business_impact ? entry.business_impact.rationale : "");
  }, [entry.business_impact]);

  const saveImpact = async () => {
    setImpactSaving(true);
    setImpactError("");
    try {
      const result = await api.setAssetPriorityBusinessImpact(entry.score_id, Number(impactRating), impactRationale);
      setImpact(result.business_impact);
      setImpactHistory(null);
      onImpactSaved();
    } catch (cause) {
      setImpactError(cause instanceof Error ? cause.message : t("Failed to save business impact."));
    } finally {
      setImpactSaving(false);
    }
  };

  const loadHistory = async () => {
    setHistoryLoading(true);
    setHistoryError("");
    try {
      const result = await api.assetPriorityHistory(entry.score_id);
      setHistory(result.entries);
    } catch (cause) {
      setHistoryError(cause instanceof Error ? cause.message : t("Failed to load score history."));
    } finally {
      setHistoryLoading(false);
    }
  };
  return (
    <Card className="p-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="truncate font-medium text-sm">{label ? label : entry.entry_key}</div>
          <div className="mt-1 truncate font-mono text-[11px] text-muted-foreground">
            {entry.entry_kind} · {entry.entry_key} · #{entry.asset_id}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <Badge variant="outline" className={cn("capitalize", bandClass(entry.priority_band))}>
            {entry.priority_band.replaceAll("_", " ")}
          </Badge>
          <span className="min-w-12 text-right font-semibold text-sm tabular-nums">
            {entry.priority_score == null ? "—" : Math.round(entry.priority_score)}
          </span>
        </div>
      </div>
      <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-muted-foreground">
        <span>
          {t("Profile completeness")}:{" "}
          {entry.profile_completeness == null ? "—" : `${Math.round(entry.profile_completeness)}%`}
        </span>
        <span>
          {t("Profile status")}: {entry.profile_status}
        </span>
        <span>
          {t("Confidence")}: {entry.confidence == null ? t("Unknown") : `${Math.round(entry.confidence)}%`}
        </span>
        <span>
          {t("Scored")}: {formatShortDateTime(entry.scored_at)}
        </span>
        {entry.evidence_updated_at && (
          <span>
            {t("Evidence updated")}: {formatShortDateTime(entry.evidence_updated_at)}
          </span>
        )}
        <span>
          {t("Status")}: {entry.score_status}
        </span>
      </div>
      {reasons.length > 0 && (
        <ul className="mt-2 space-y-1 border-border/60 border-t pt-2 text-muted-foreground text-xs">
          {reasons.map((reason) => (
            <li key={`${entry.score_id}-${reason}`}>{reason}</li>
          ))}
        </ul>
      )}
      {entry.priority_score == null && (
        <div className="mt-2 text-muted-foreground text-xs">
          {t("Evidence coverage is insufficient for a numeric priority score.")}
        </div>
      )}
      <details className="mt-2 border-border/60 border-t pt-2 text-xs">
        <summary className="cursor-pointer select-none text-muted-foreground">{t("Business impact")}</summary>
        <div className="mt-2 flex flex-wrap items-end gap-2">
          <label className="grid gap-1" htmlFor={impactRatingId}>
            <span className="text-muted-foreground">{t("Impact rating (1–5)")}</span>
            <NativeSelect
              id={impactRatingId}
              value={impactRating}
              onChange={(event) => setImpactRating(event.target.value)}
            >
              {[1, 2, 3, 4, 5].map((rating) => (
                <NativeSelectOption key={rating} value={String(rating)}>
                  {rating}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </label>
          <label className="grid min-w-48 flex-1 gap-1" htmlFor={impactRationaleId}>
            <span className="text-muted-foreground">{t("Reason for this rating")}</span>
            <input
              id={impactRationaleId}
              className="h-9 rounded-md border bg-background px-3"
              maxLength={2000}
              value={impactRationale}
              onChange={(event) => setImpactRationale(event.target.value)}
            />
          </label>
          <Button
            size="sm"
            variant="outline"
            disabled={impactSaving || !impactRationale.trim()}
            onClick={() => void saveImpact()}
          >
            {impactSaving ? t("Saving…") : t("Save impact")}
          </Button>
        </div>
        {impact && (
          <div className="mt-1 text-[10px] text-muted-foreground">
            {t("Current rating")}: {impact.rating}/5 · {impact.actor_name} · {formatShortDateTime(impact.updated_at)}
          </div>
        )}
        {impactError && (
          <div role="alert" className="mt-1 text-destructive">
            {impactError}
          </div>
        )}
        <div className="mt-2">
          <Button size="sm" variant="ghost" disabled={impactHistoryLoading} onClick={() => void loadImpactHistory()}>
            {impactHistoryLoading ? t("Loading…") : t("View impact audit history")}
          </Button>
          {impactHistory !== null && (
            <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted/50 p-2 font-mono text-[10px] text-muted-foreground">
              {JSON.stringify(impactHistory, null, 2)}
            </pre>
          )}
        </div>
      </details>
      <details className="mt-2 border-border/60 border-t pt-2 text-xs">
        <summary className="cursor-pointer select-none text-muted-foreground">{t("Scoring details")}</summary>
        <div className="mt-2 grid gap-2 sm:grid-cols-3">
          {[
            [t("Components"), entry.components],
            [t("Evidence"), entry.reasons],
            [t("Missing data"), entry.missing_data],
          ].map(([label, value]) => (
            <div key={String(label)} className="min-w-0">
              <div className="mb-1 font-medium">{String(label)}</div>
              <pre className="max-h-36 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted/50 p-2 font-mono text-[10px] text-muted-foreground">
                {JSON.stringify(value ?? null, null, 2)}
              </pre>
            </div>
          ))}
        </div>
        <div className="mt-2 text-[10px] text-muted-foreground">
          {entry.model_version} · {entry.profile_model_version}
        </div>
      </details>
      <details className="mt-2 border-border/60 border-t pt-2 text-xs">
        <summary className="cursor-pointer select-none text-muted-foreground">{t("Score history")}</summary>
        {history === null && !historyLoading && (
          <Button className="mt-2" size="sm" variant="ghost" onClick={() => void loadHistory()}>
            {t("Load score history")}
          </Button>
        )}
        {historyLoading && <div className="mt-2 text-muted-foreground">{t("Loading…")}</div>}
        {historyError && <div className="mt-2 text-destructive">{historyError}</div>}
        {history !== null && (
          <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted/50 p-2 font-mono text-[10px] text-muted-foreground">
            {JSON.stringify(history, null, 2)}
          </pre>
        )}
      </details>
    </Card>
  );
}

export function AssetPriorityPanel({
  companyId,
  unassigned = false,
}: {
  companyId: number | null;
  unassigned?: boolean;
}) {
  const [entries, setEntries] = React.useState<AssetPriorityEntry[]>([]);
  const [total, setTotal] = React.useState(0);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const [refreshSummary, setRefreshSummary] = React.useState<{ asset_count: number; entry_count: number } | null>(null);
  const entriesRequestRef = React.useRef(0);

  const loadEntries = React.useCallback(
    async (offset = 0) => {
      const request = ++entriesRequestRef.current;
      setLoading(true);
      setError("");
      try {
        const result = await api.assetPriorities(companyId, unassigned, 50, offset);
        if (request !== entriesRequestRef.current) return;
        setEntries((current) => (offset === 0 ? result.entries : [...current, ...result.entries]));
        setTotal(result.total);
      } catch (cause) {
        if (request !== entriesRequestRef.current) return;
        setError(cause instanceof Error ? cause.message : t("Failed to load priority entries."));
      } finally {
        if (request === entriesRequestRef.current) setLoading(false);
      }
    },
    [companyId, unassigned],
  );

  const refreshEntries = React.useCallback(async () => {
    const request = ++entriesRequestRef.current;
    setLoading(true);
    setError("");
    try {
      const refreshed = await api.refreshAssetPriorities(companyId, unassigned);
      const result = await api.assetPriorities(companyId, unassigned, 50, 0);
      if (request !== entriesRequestRef.current) return;
      setEntries(result.entries);
      setTotal(result.total);
      setRefreshSummary({
        asset_count: refreshed.result.asset_count,
        entry_count: refreshed.result.entry_count,
      });
    } catch (cause) {
      if (request !== entriesRequestRef.current) return;
      setError(cause instanceof Error ? cause.message : t("Failed to refresh priority entries."));
    } finally {
      if (request === entriesRequestRef.current) setLoading(false);
    }
  }, [companyId, unassigned]);

  React.useEffect(() => {
    entriesRequestRef.current++;
    setEntries([]);
    setTotal(0);
    setRefreshSummary(null);
    setError("");
    void loadEntries();
  }, [loadEntries]);

  const staleCount = entries.filter((entry) => entry.score_status === "stale").length;
  let actionLabel = t("Update asset priorities");
  if (loading) actionLabel = t("Loading…");
  else if (entries.length === 0) actionLabel = t("Calculate asset priorities");

  return (
    <Card className="flex min-h-0 flex-1 flex-col overflow-hidden p-0">
      <div className="flex flex-wrap items-start justify-between gap-3 border-border/60 border-b px-4 py-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="font-semibold text-sm">{t("Asset priorities")}</h2>
            <Badge variant="secondary" className="font-normal text-[10px]">
              {t("External assets only")}
            </Badge>
            {staleCount > 0 && (
              <Badge variant="outline" className="border-amber-500/30 font-normal text-[10px] text-amber-700">
                {t("{count} stale", { count: staleCount })}
              </Badge>
            )}
          </div>
          <p className="mt-1 max-w-3xl text-muted-foreground text-xs">
            {t(
              "Asset priorities rank review order from stored evidence. Updating this field is independent of tasks and never starts scans; the Planner chooses concrete actions inside a task.",
            )}
          </p>
        </div>
        {refreshSummary && (
          <Badge variant="secondary" className="font-normal text-[10px] tabular-nums">
            {t("Updated {assets} assets · {entries} entries", {
              assets: refreshSummary.asset_count,
              entries: refreshSummary.entry_count,
            })}
          </Badge>
        )}
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-3 p-3">
        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={loading}
            onClick={() => void refreshEntries()}
            title={t("Recalculate asset priorities from stored evidence; no scans or network probes are started.")}
          >
            <RefreshCwIcon className={cn("size-4", loading && "animate-spin")} />
            {actionLabel}
          </Button>
        </div>
        {error && (
          <div
            role="alert"
            className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-destructive text-sm"
          >
            {error}
          </div>
        )}
        <div className="min-h-32 flex-1 space-y-2 overflow-y-auto pr-1">
          {!error && loading && entries.length === 0 && (
            <div className="flex items-center justify-center gap-2 p-6 text-muted-foreground text-sm">
              <RefreshCwIcon className="size-4 animate-spin" />
              {t("Loading…")}
            </div>
          )}
          {!error && !loading && entries.length === 0 && (
            <div className="rounded-lg border border-dashed p-6 text-center text-muted-foreground text-sm">
              <p>{t("No asset priority scores exist in this scope yet. Calculate them from stored evidence.")}</p>
              <p className="mt-1 text-xs">
                {t(
                  "Priority is stored per external asset entry and updated from stored evidence. No task is required and no scans are started.",
                )}
              </p>
            </div>
          )}
          {entries.map((entry) => (
            <PriorityEntryCard key={entry.score_id} entry={entry} onImpactSaved={() => void refreshEntries()} />
          ))}
          {!error && !loading && entries.length > 0 && total > entries.length && (
            <div className="flex flex-col items-center gap-2 py-2">
              <div className="text-center text-muted-foreground text-xs">
                {t("Showing {shown} of {total}", { shown: entries.length, total })}
              </div>
              <Button variant="outline" size="sm" disabled={loading} onClick={() => void loadEntries(entries.length)}>
                {t("Load more")}
              </Button>
            </div>
          )}
        </div>
      </div>
    </Card>
  );
}
