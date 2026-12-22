"use client";

import * as React from "react";

import {
  ActivityIcon,
  EyeIcon,
  FlagIcon,
  Loader2Icon,
  PlayIcon,
  RefreshCwIcon,
  ShieldAlertIcon,
  ShieldQuestionIcon,
  Trash2Icon,
  TrendingUpIcon,
} from "lucide-react";
import { toast } from "sonner";

import { StatusBadge } from "@/components/status-badge";
import { TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import type {
  InterceptAutoTuningConfig,
  InterceptInsights,
  InterceptPosture,
  InterceptRegressionLabel,
  InterceptRegressionSample,
  InterceptReport,
  InterceptRevisionInsight,
  InterceptRule,
  InterceptRuleInsight,
  InterceptRuleInsightRecommendation,
  InterceptRulePreview,
  InterceptRuntimeControls,
  InterceptRuntimeControlsResponse,
  InterceptSimulationResult,
} from "@/lib/types";
import { cn } from "@/lib/utils";

const WINDOW_OPTIONS = [
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
] as const;

const REPEAT_APPROVAL_TTL_OPTIONS = [
  { value: "0", label: "Off" },
  { value: "600", label: "10 minutes" },
  { value: "1800", label: "30 minutes" },
  { value: "3600", label: "1 hour" },
  { value: "21600", label: "6 hours" },
  { value: "86400", label: "24 hours" },
  { value: "604800", label: "7 days" },
  { value: "2592000", label: "30 days" },
] as const;

const RECOMMENDATION_LABEL: Record<InterceptRuleInsightRecommendation, string> = {
  noisy: "High noise — narrow the match",
  strict: "Strict — keep as is",
  active: "Normal activity",
  idle: "No recent hits",
};

const RECOMMENDATION_TONE: Record<InterceptRuleInsightRecommendation, string> = {
  noisy: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  strict: "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-400",
  active: "border-border bg-muted/50 text-muted-foreground",
  idle: "border-border text-muted-foreground",
};

const REGRESSION_LABELS: ReadonlyArray<{ value: InterceptRegressionLabel; label: string; hint: string }> = [
  { value: "should_block", label: "Should block", hint: "This call must keep being matched when the rule is narrowed" },
  { value: "false_positive", label: "False positive", hint: "Known harmless call that this rule should stop matching" },
  { value: "legit_allow", label: "Legitimate allow", hint: "Authorized normal call that must stay outside the rule" },
  {
    value: "danger_baseline",
    label: "Danger baseline",
    hint: "Mandatory dangerous sample; any candidate that misses it is blocked",
  },
];

const PREVIEW_CHANGE_LABEL = {
  added: "New match",
  reduced: "Removed match",
  unchanged_matched: "Still matches",
  unchanged_missed: "No match",
} as const;

const PREVIEW_CHANGE_TONE = {
  added: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  reduced: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
  unchanged_matched: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  unchanged_missed: "border-border bg-muted/50 text-muted-foreground",
} as const;

const ACTION_BADGE_TONE: Record<string, string> = {
  allow: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
  ask: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  deny: "border-red-500/40 bg-red-500/10 text-red-700 dark:text-red-400",
};

function InsightStat({
  label,
  value,
  hint,
  icon,
  tone,
}: {
  label: string;
  value: string;
  hint: string;
  icon: React.ReactNode;
  tone: string;
}) {
  return (
    <div className="flex min-w-0 items-center gap-2 rounded-lg border bg-card px-3 py-2" title={hint}>
      <span className={cn("shrink-0 rounded-md p-1", tone)}>{icon}</span>
      <span className="text-base font-semibold leading-none tabular-nums">{value}</span>
      <span className="min-w-0 truncate text-[11px] text-muted-foreground">{label}</span>
    </div>
  );
}

function RateCell({ row }: { row: InterceptRuleInsight }) {
  if (row.approval_rate === undefined) {
    return <span className="text-muted-foreground">—</span>;
  }
  const decided = row.allowed + row.denied + row.timeout;
  return (
    <div className="flex flex-col gap-0.5">
      <span className="font-medium tabular-nums">{row.approval_rate.toFixed(1)}%</span>
      <span className="text-[11px] text-muted-foreground tabular-nums">
        {t("{allowed} allowed / {decided} decided", { allowed: row.allowed, decided })}
      </span>
    </div>
  );
}

export function RuleInsightsPanel({
  rules,
  onEdit,
}: {
  rules: InterceptRule[];
  onEdit: (rule: InterceptRule) => void;
}) {
  const [days, setDays] = React.useState("7");
  const [reload, setReload] = React.useState(0);
  const [insights, setInsights] = React.useState<InterceptInsights | null>(null);
  const [autoTuning, setAutoTuning] = React.useState<InterceptAutoTuningConfig | null>(null);
  const [posture, setPosture] = React.useState<InterceptPosture | null>(null);
  const [revisions, setRevisions] = React.useState<InterceptRevisionInsight[]>([]);
  const [runtimeInfo, setRuntimeInfo] = React.useState<InterceptRuntimeControlsResponse | null>(null);
  const [runtimeOpen, setRuntimeOpen] = React.useState(false);
  const [runtimeDraft, setRuntimeDraft] = React.useState<InterceptRuntimeControls | null>(null);
  const [runtimeReason, setRuntimeReason] = React.useState("");
  const [runtimeSaving, setRuntimeSaving] = React.useState(false);
  const [runtimeError, setRuntimeError] = React.useState("");
  const [autoSaving, setAutoSaving] = React.useState(false);
  const [autoError, setAutoError] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [previewRule, setPreviewRule] = React.useState<InterceptRule | null>(null);
  const [previewPattern, setPreviewPattern] = React.useState("");
  const [previewResult, setPreviewResult] = React.useState<InterceptRulePreview | null>(null);
  const [previewedPattern, setPreviewedPattern] = React.useState("");
  const [previewLoading, setPreviewLoading] = React.useState(false);
  const [previewError, setPreviewError] = React.useState("");
  const previewSeq = React.useRef(0);
  const [sampleRule, setSampleRule] = React.useState<InterceptRule | null>(null);
  const [samplePendingId, setSamplePendingId] = React.useState<number | null>(null);
  const [sampleLabel, setSampleLabel] = React.useState<InterceptRegressionLabel>("should_block");
  const [sampleNote, setSampleNote] = React.useState("");
  const [savedSamples, setSavedSamples] = React.useState<InterceptRegressionSample[]>([]);
  const [samplesLoading, setSamplesLoading] = React.useState(false);
  const [sampleSaving, setSampleSaving] = React.useState(false);
  const [sampleError, setSampleError] = React.useState("");
  const [simOpen, setSimOpen] = React.useState(false);
  const [simToolName, setSimToolName] = React.useState("Bash");
  const [simInput, setSimInput] = React.useState("");
  const [simResult, setSimResult] = React.useState<InterceptSimulationResult | null>(null);
  const [simLoading, setSimLoading] = React.useState(false);
  const [simError, setSimError] = React.useState("");
  const [reportOpen, setReportOpen] = React.useState(false);
  const [reportLoading, setReportLoading] = React.useState(false);
  const [reportError, setReportError] = React.useState("");
  const [report, setReport] = React.useState<InterceptReport | null>(null);

  // biome-ignore lint/correctness/useExhaustiveDependencies: reload intentionally invalidates the request.
  React.useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError("");
    void Promise.allSettled([
      api.interceptInsights(Number(days)),
      api.interceptGetAutoTuning(),
      api.interceptPosture(),
      api.interceptRevisionInsights(Number(days)),
      api.interceptRuntimeControls(),
    ])
      .then(([data, cfg, post, rev, runtime]) => {
        if (cancelled) return;
        if (data.status === "fulfilled") setInsights(data.value);
        else setError((data.reason as Error).message);
        if (cfg.status === "fulfilled") setAutoTuning(cfg.value);
        if (post.status === "fulfilled") setPosture(post.value);
        if (rev.status === "fulfilled") setRevisions(rev.value.revisions);
        if (runtime.status === "fulfilled") setRuntimeInfo(runtime.value);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [days, reload]);

  async function setRepeatTTL(seconds: number) {
    if (!autoTuning) return;
    setAutoSaving(true);
    setAutoError("");
    try {
      const next = await api.interceptSetAutoTuning({ repeat_approval_ttl_seconds: seconds });
      setAutoTuning(next);
    } catch (e) {
      setAutoError((e as Error).message);
    } finally {
      setAutoSaving(false);
    }
  }

  function openRuntimeControls() {
    if (!runtimeInfo) return;
    setRuntimeDraft({ ...runtimeInfo.controls });
    setRuntimeReason("");
    setRuntimeError("");
    setRuntimeOpen(true);
  }

  async function saveRuntimeControls() {
    if (!runtimeDraft || !runtimeReason.trim() || runtimeSaving) return;
    setRuntimeSaving(true);
    setRuntimeError("");
    try {
      const res = await api.interceptSetRuntimeControls(runtimeDraft, runtimeReason.trim());
      setRuntimeInfo((prev) => (prev ? { ...prev, controls: res.controls } : { controls: res.controls }));
      if (res.resume_summary) {
        toast.success(
          t(
            "Automatic approvals resumed. While paused: {created} requests, {allowed} allowed manually, {denied} denied, {pending} still pending, {limit} queue blocks.",
            {
              created: res.resume_summary.created,
              allowed: res.resume_summary.allowed,
              denied: res.resume_summary.denied,
              pending: res.resume_summary.pending,
              limit: res.resume_summary.limit_events,
            },
          ),
          { duration: 10000 },
        );
      } else {
        toast.success(t("Runtime guardrail controls updated"));
      }
      setRuntimeOpen(false);
      setReload((value) => value + 1);
    } catch (e) {
      setRuntimeError((e as Error).message);
    } finally {
      setRuntimeSaving(false);
    }
  }

  function openPreview(rule: InterceptRule) {
    previewSeq.current++;
    setPreviewRule(rule);
    setPreviewPattern(rule.pattern);
    setPreviewResult(null);
    setPreviewedPattern("");
    setPreviewError("");
    setPreviewLoading(false);
  }

  function closePreview() {
    previewSeq.current++;
    setPreviewRule(null);
    setPreviewResult(null);
    setPreviewError("");
    setPreviewLoading(false);
  }

  async function runPreview() {
    if (!previewRule || !previewPattern.trim()) {
      setPreviewError(t("Pattern cannot be empty"));
      return;
    }
    const seq = ++previewSeq.current;
    const pattern = previewPattern;
    setPreviewLoading(true);
    setPreviewError("");
    setPreviewResult(null);
    try {
      const result = await api.interceptPreviewRule(previewRule.id, pattern, Number(days));
      if (seq !== previewSeq.current) return;
      setPreviewResult(result);
      setPreviewedPattern(pattern);
    } catch (e) {
      if (seq !== previewSeq.current) return;
      setPreviewError((e as Error).message);
    } finally {
      if (seq === previewSeq.current) setPreviewLoading(false);
    }
  }

  function usePreviewInEditor() {
    if (!previewRule || !previewResult || previewedPattern !== previewPattern) return;
    if (!previewResult.regression.safe_to_apply) return;
    const nextRule = { ...previewRule, pattern: previewPattern };
    closePreview();
    onEdit(nextRule);
  }

  async function loadSavedSamples(ruleId: number) {
    setSamplesLoading(true);
    setSampleError("");
    try {
      setSavedSamples(await api.interceptRegressionSamples(ruleId, undefined, 100));
    } catch (e) {
      setSampleError((e as Error).message);
    } finally {
      setSamplesLoading(false);
    }
  }

  function openSampleDialog(rule: InterceptRule, pendingId?: number) {
    setSampleRule(rule);
    setSamplePendingId(pendingId ?? null);
    setSampleLabel("should_block");
    setSampleNote("");
    setSampleError("");
    setSavedSamples([]);
    void loadSavedSamples(rule.id);
  }

  async function saveSample() {
    if (!sampleRule || sampleSaving) return;
    setSampleSaving(true);
    setSampleError("");
    try {
      const res = await api.interceptCreateRegressionSample({
        pending_id: samplePendingId ?? undefined,
        rule_id: sampleRule.id,
        label: sampleLabel,
        note: sampleNote.trim(),
      });
      toast.success(res.duplicate ? t("Sample already exists") : t("Regression sample saved"));
      setSamplePendingId(null);
      setSampleNote("");
      await loadSavedSamples(sampleRule.id);
    } catch (e) {
      setSampleError((e as Error).message);
    } finally {
      setSampleSaving(false);
    }
  }

  async function removeSample(id: number) {
    if (!sampleRule) return;
    setSampleError("");
    try {
      await api.interceptDeleteRegressionSample(id);
      setSavedSamples((prev) => prev.filter((item) => item.id !== id));
      toast.success(t("Regression sample deleted"));
    } catch (e) {
      setSampleError((e as Error).message);
    }
  }

  async function runSimulation() {
    if (simLoading || !simToolName.trim() || !simInput.trim()) return;
    setSimLoading(true);
    setSimError("");
    setSimResult(null);
    try {
      setSimResult(await api.interceptSimulate(simToolName.trim(), simInput));
    } catch (e) {
      setSimError((e as Error).message);
    } finally {
      setSimLoading(false);
    }
  }

  async function openReport() {
    setReportOpen(true);
    setReportLoading(true);
    setReportError("");
    try {
      setReport(await api.interceptReport(Number(days)));
    } catch (e) {
      setReportError((e as Error).message);
    } finally {
      setReportLoading(false);
    }
  }

  const activeRules = React.useMemo(() => (insights?.rules ?? []).filter((row) => row.hits > 0), [insights]);
  const activeRulesPagination = useClientPagination(activeRules, days);
  const ruleByID = React.useMemo(() => new Map(rules.map((rule) => [rule.id, rule])), [rules]);
  const approvalRate = insights?.approval_rate === undefined ? "—" : `${insights.approval_rate.toFixed(1)}%`;
  const runtimePaused = Boolean(
    runtimeInfo?.controls.pause_auto_approval || runtimeInfo?.controls.pause_llm_auto_allow,
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <Card className="flex min-h-0 flex-1 flex-col overflow-hidden py-0">
        <div className="flex shrink-0 flex-wrap items-start justify-between gap-2 border-b px-3 py-2.5">
          <div className="min-w-0">
            <h3 className="text-sm font-medium">{t("Rule tuning")}</h3>
            <p className="mt-0.5 text-xs text-muted-foreground">
              {t(
                "Automatically analyzes recent approval history and highlights noisy rules. It never relaxes rules automatically.",
              )}
            </p>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setSimError("");
                setSimOpen(true);
              }}
            >
              <PlayIcon className="h-3.5 w-3.5" />
              {t("Simulate")}
            </Button>
            <Button variant="outline" size="sm" onClick={() => void openReport()}>
              <ActivityIcon className="h-3.5 w-3.5" />
              {t("Report")}
            </Button>
            <Select value={days} onValueChange={setDays}>
              <SelectTrigger size="sm" className="w-[104px] text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {WINDOW_OPTIONS.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {t(option.label)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button variant="outline" size="sm" onClick={() => setReload((v) => v + 1)} disabled={loading}>
              {loading ? (
                <Loader2Icon className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <RefreshCwIcon className="h-3.5 w-3.5" />
              )}
              {t("Refresh")}
            </Button>
          </div>
        </div>

        <div className="shrink-0 space-y-2 border-b px-3 py-2">
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            <InsightStat
              label={t("Approval requests")}
              value={insights ? String(insights.hits) : "—"}
              hint={t("{count} days", { count: Number(days) })}
              icon={<ShieldQuestionIcon className="h-3.5 w-3.5" />}
              tone="bg-amber-500/10 text-amber-600 dark:text-amber-400"
            />
            <InsightStat
              label={t("Approval rate")}
              value={approvalRate}
              hint={t("{allowed} allowed / {decided} decided", {
                allowed: insights?.allowed ?? 0,
                decided: (insights?.allowed ?? 0) + (insights?.denied ?? 0) + (insights?.timeout ?? 0),
              })}
              icon={<TrendingUpIcon className="h-3.5 w-3.5" />}
              tone="bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
            />
            <InsightStat
              label={t("Noisy rules")}
              value={insights ? String(insights.noisy_rules) : "—"}
              hint={t("High noise — narrow the match")}
              icon={<ShieldAlertIcon className="h-3.5 w-3.5" />}
              tone="bg-destructive/10 text-destructive"
            />
            <InsightStat
              label={t("Pending")}
              value={insights ? String(insights.pending) : "—"}
              hint={t("Pending approval")}
              icon={<ActivityIcon className="h-3.5 w-3.5" />}
              tone="bg-muted text-muted-foreground"
            />
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-muted/20 px-2.5 py-1.5">
            <div className="flex min-w-0 items-center gap-2">
              <Switch
                checked={(autoTuning?.repeat_approval_ttl_seconds ?? 0) > 0}
                disabled={!autoTuning || autoSaving}
                onCheckedChange={(checked) => void setRepeatTTL(checked ? 600 : 0)}
                aria-label={t("Repeat approval within task")}
              />
              <div className="min-w-0">
                <div className="text-xs font-medium">{t("Repeat approval within task")}</div>
                <div className="text-[11px] text-muted-foreground">
                  {t(
                    "When a low/medium-risk ask is approved, an identical call in the same task or session is allowed again within this window. High and critical rules still ask every time.",
                  )}
                </div>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-2">
              {autoError ? <span className="text-[11px] text-destructive">{autoError}</span> : null}
              <Select
                value={String(autoTuning?.repeat_approval_ttl_seconds ?? 0)}
                onValueChange={(value) => void setRepeatTTL(Number(value))}
                disabled={!autoTuning || autoSaving}
              >
                <SelectTrigger size="sm" className="w-[128px] text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {REPEAT_APPROVAL_TTL_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {t(option.label)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          {runtimeInfo ? (
            <div
              className={cn(
                "flex flex-wrap items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5",
                runtimePaused ? "border-destructive/40 bg-destructive/5" : "border-border bg-muted/10",
              )}
            >
              <div className="flex min-w-0 items-center gap-2">
                <ShieldAlertIcon
                  className={cn("h-3.5 w-3.5 shrink-0", runtimePaused ? "text-destructive" : "text-muted-foreground")}
                />
                <div className="min-w-0">
                  <div className="text-xs font-medium">
                    {runtimeInfo.controls.pause_auto_approval
                      ? t("Automatic approvals are paused")
                      : runtimeInfo.controls.pause_llm_auto_allow
                        ? t("LLM auto-allow is paused")
                        : t("Runtime guardrails active")}
                  </div>
                  <div className="text-[11px] text-muted-foreground">
                    {t("Pending queue {perTask}/task, {global} global, {rate}/min", {
                      perTask: runtimeInfo.controls.pending_max_per_scope || t("unlimited"),
                      global: runtimeInfo.controls.pending_max_global || t("unlimited"),
                      rate: runtimeInfo.controls.pending_rate_per_minute || t("unlimited"),
                    })}
                    {runtimeInfo.recent_limit_events?.length
                      ? ` · ${t("{count} recent limit block(s)", { count: runtimeInfo.recent_limit_events.length })}`
                      : ""}
                  </div>
                </div>
              </div>
              <Button
                size="sm"
                variant={runtimePaused ? "destructive" : "outline"}
                className="h-7 text-xs"
                onClick={openRuntimeControls}
              >
                {t("Runtime controls")}
              </Button>
            </div>
          ) : null}
          {posture ? (
            <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
              <Badge
                variant="outline"
                className={cn(
                  "h-5 px-1.5 tabular-nums",
                  posture.cache_drift
                    ? "border-destructive/40 bg-destructive/10 text-destructive"
                    : "border-success/35 bg-success/10 text-success",
                )}
                title={t("Database revision {db}, cache revision {cache}", {
                  db: posture.policy_revision,
                  cache: posture.cache_policy_revision || "—",
                })}
              >
                {posture.cache_drift
                  ? t("Policy cache drift: db {db} / cache {cache}", {
                      db: posture.policy_revision,
                      cache: posture.cache_policy_revision,
                    })
                  : t("Policy rev {rev}", { rev: posture.policy_revision })}
              </Badge>
              <Badge variant="outline" className="h-5 px-1.5">
                {t("Sandbox: {value}", { value: posture.sandbox_env || "—" })}
              </Badge>
              <Badge variant="outline" className="h-5 px-1.5">
                {t("Egress: {value}", { value: posture.egress_mode_env || "—" })}
              </Badge>
              <Badge variant="outline" className="h-5 px-1.5">
                {posture.api_docs_guard_enabled
                  ? t("API docs gate: on ({ttl}s)", { ttl: posture.api_docs_ttl_seconds })
                  : t("API docs gate: off")}
              </Badge>
              <Badge variant="outline" className="h-5 px-1.5">
                {posture.llm_judge_enabled ? t("LLM judge: on") : t("LLM judge: off")}
              </Badge>
            </div>
          ) : null}
          {revisions.length > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
              <span className="text-muted-foreground">{t("By policy revision:")}</span>
              {revisions.slice(0, 4).map((rev) => (
                <Badge key={rev.policy_revision} variant="secondary" className="h-5 px-1.5 tabular-nums">
                  {t("rev {revision}: {hits} hits / {allowed} allowed / {denied} denied", {
                    revision: rev.policy_revision,
                    hits: rev.hits,
                    allowed: rev.allowed,
                    denied: rev.denied,
                  })}
                  {rev.repeat > 0 ? t(" · {count} repeat", { count: rev.repeat }) : ""}
                </Badge>
              ))}
            </div>
          ) : null}
        </div>

        <CardContent className="flex min-h-0 flex-1 flex-col overflow-hidden p-0">
          {loading && !insights ? (
            <p className="p-6 text-sm text-muted-foreground">{t("Loading…")}</p>
          ) : error && !insights ? (
            <div className="p-6 text-sm text-destructive">
              {t("Failed to load records: {error}. Click Refresh to retry.", { error })}
            </div>
          ) : activeRules.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 py-16 text-center">
              <ShieldQuestionIcon className="h-8 w-8 text-muted-foreground/40" />
              <p className="max-w-md text-sm text-muted-foreground">
                {t("No approval prompts in the selected window. Guardrails are not adding noise.")}
              </p>
            </div>
          ) : (
            <>
              <div className="scrollbar-soft min-h-0 flex-1 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow className="hover:bg-transparent">
                      <TableHead>{t("Rule")}</TableHead>
                      <TableHead className="w-[72px] text-right">{t("Hits")}</TableHead>
                      <TableHead className="w-[150px]">{t("Approval rate")}</TableHead>
                      <TableHead>{t("Recent requests")}</TableHead>
                      <TableHead className="w-[190px]">{t("Recommendation")}</TableHead>
                      <TableHead className="w-[178px]" />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {activeRulesPagination.pageItems.map((row) => {
                      const rule = ruleByID.get(row.rule_id);
                      return (
                        <TableRow key={row.rule_id} className={!row.enabled ? "opacity-60" : ""}>
                          <TableCell className="max-w-[260px]">
                            <div className="flex min-w-0 flex-col gap-1">
                              <div className="flex min-w-0 items-center gap-1.5">
                                <span className="truncate text-sm font-medium" title={row.name}>
                                  {row.name}
                                </span>
                                {!row.enabled ? (
                                  <Badge variant="outline" className="h-4 shrink-0 px-1 text-[10px] font-normal">
                                    {t("Disabled")}
                                  </Badge>
                                ) : null}
                              </div>
                              <StatusBadge
                                domain="severity"
                                value={row.risk_level}
                                className="w-fit px-1.5 py-0 text-[10px]"
                              />
                            </div>
                          </TableCell>
                          <TableCell className="text-right font-mono text-xs tabular-nums">{row.hits}</TableCell>
                          <TableCell className="text-xs">
                            <RateCell row={row} />
                          </TableCell>
                          <TableCell className="max-w-[360px]">
                            {(row.sample_groups?.length
                              ? row.sample_groups
                              : row.samples?.map((sample) => ({
                                  signature: sample,
                                  sample,
                                  count: 1,
                                  pending_id: undefined,
                                }))
                            )?.length ? (
                              <div className="flex flex-col gap-1">
                                {(row.sample_groups?.length
                                  ? row.sample_groups
                                  : (row.samples ?? []).map((sample) => ({
                                      signature: sample,
                                      sample,
                                      count: 1,
                                      pending_id: undefined,
                                    }))
                                )
                                  .slice(0, 2)
                                  .map((group, index) => (
                                    <div key={`${row.rule_id}-${index}`} className="flex min-w-0 items-center gap-1">
                                      <code
                                        className="block min-w-0 flex-1 truncate rounded bg-muted px-1.5 py-0.5 text-[11px]"
                                        title={group.sample}
                                      >
                                        {group.sample}
                                      </code>
                                      {group.count > 1 ? (
                                        <Badge
                                          variant="secondary"
                                          className="h-4 shrink-0 px-1 text-[10px] tabular-nums"
                                        >
                                          ×{group.count}
                                        </Badge>
                                      ) : null}
                                      {rule && group.pending_id ? (
                                        <Button
                                          size="sm"
                                          variant="ghost"
                                          className="h-5 w-5 shrink-0 p-0 text-muted-foreground hover:text-foreground"
                                          title={t("Save as regression sample")}
                                          onClick={() => openSampleDialog(rule, group.pending_id)}
                                        >
                                          <FlagIcon className="h-3 w-3" />
                                        </Button>
                                      ) : null}
                                    </div>
                                  ))}
                              </div>
                            ) : (
                              <span className="text-xs text-muted-foreground">—</span>
                            )}
                          </TableCell>
                          <TableCell>
                            <Badge
                              variant="outline"
                              className={cn(
                                "h-auto max-w-[180px] whitespace-normal px-2 py-1 text-[11px] font-medium",
                                RECOMMENDATION_TONE[row.recommendation],
                              )}
                            >
                              {t(RECOMMENDATION_LABEL[row.recommendation])}
                            </Badge>
                          </TableCell>
                          <TableCell>
                            <div className="flex items-center justify-end gap-1">
                              <Button
                                size="sm"
                                variant="ghost"
                                className="h-7 px-2 text-xs"
                                disabled={!rule || rule.match_target === "api_docs"}
                                title={
                                  rule?.match_target === "api_docs"
                                    ? t("Preview is unavailable for API documentation rules")
                                    : undefined
                                }
                                onClick={() => rule && openPreview(rule)}
                              >
                                <EyeIcon className="h-3.5 w-3.5" />
                                {t("Preview")}
                              </Button>
                              <Button
                                size="sm"
                                variant="outline"
                                className="h-7 px-2 text-xs"
                                disabled={!rule}
                                onClick={() => rule && onEdit(rule)}
                              >
                                {t("Edit rule")}
                              </Button>
                              <Button
                                size="sm"
                                variant="ghost"
                                className="h-7 w-7 p-0 text-muted-foreground hover:text-foreground"
                                disabled={!rule}
                                title={t("Regression samples")}
                                onClick={() => rule && openSampleDialog(rule)}
                              >
                                <FlagIcon className="h-3.5 w-3.5" />
                              </Button>
                            </div>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={activeRulesPagination.page}
                pageSize={activeRulesPagination.pageSize}
                total={activeRulesPagination.total}
                pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                onPageChange={activeRulesPagination.setPage}
                onPageSizeChange={activeRulesPagination.onPageSizeChange}
              />
            </>
          )}
        </CardContent>
      </Card>

      <Dialog
        open={runtimeOpen}
        onOpenChange={(next) => {
          if (!runtimeSaving) setRuntimeOpen(next);
        }}
      >
        <DialogContent className="flex max-h-[min(88dvh,44rem)] w-[calc(100%-2rem)] max-w-xl flex-col gap-0 overflow-hidden p-0 sm:max-w-xl">
          <DialogHeader className="shrink-0 border-b px-6 py-4">
            <DialogTitle>{t("Runtime guardrail controls")}</DialogTitle>
            <DialogDescription className="text-xs">
              {t(
                "These brakes take effect immediately without editing or disabling any rule. Deterministic deny and manual approval continue to work.",
              )}
            </DialogDescription>
          </DialogHeader>
          {runtimeDraft ? (
            <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-6 py-4">
              <div className="space-y-2">
                <div className="flex items-start justify-between gap-3 rounded-lg border p-3">
                  <div className="min-w-0">
                    <div className="text-sm font-medium">{t("Pause automatic approvals")}</div>
                    <p className="text-muted-foreground text-xs">
                      {t("Blocks repeat approvals, timeout auto-allow and every LLM allow verdict until resumed.")}
                    </p>
                  </div>
                  <Switch
                    checked={runtimeDraft.pause_auto_approval}
                    onCheckedChange={(checked) => setRuntimeDraft({ ...runtimeDraft, pause_auto_approval: checked })}
                    aria-label={t("Pause automatic approvals")}
                  />
                </div>
                <div className="flex items-start justify-between gap-3 rounded-lg border p-3">
                  <div className="min-w-0">
                    <div className="text-sm font-medium">{t("Block LLM auto-allow only")}</div>
                    <p className="text-muted-foreground text-xs">
                      {t(
                        "Keeps the judge's deny and ask verdicts, but converts its allow verdict into manual approval.",
                      )}
                    </p>
                  </div>
                  <Switch
                    checked={runtimeDraft.pause_llm_auto_allow}
                    onCheckedChange={(checked) => setRuntimeDraft({ ...runtimeDraft, pause_llm_auto_allow: checked })}
                    aria-label={t("Block LLM auto-allow")}
                  />
                </div>
              </div>

              <div className="grid gap-3 sm:grid-cols-3">
                <div className="space-y-1.5">
                  <Label htmlFor="runtime-pending-scope" className="text-xs">
                    {t("Pending per task")}
                  </Label>
                  <Input
                    id="runtime-pending-scope"
                    type="number"
                    min={0}
                    max={10000}
                    value={runtimeDraft.pending_max_per_scope}
                    onChange={(event) =>
                      setRuntimeDraft({
                        ...runtimeDraft,
                        pending_max_per_scope: Math.max(0, Number.parseInt(event.target.value, 10) || 0),
                      })
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="runtime-pending-global" className="text-xs">
                    {t("Pending globally")}
                  </Label>
                  <Input
                    id="runtime-pending-global"
                    type="number"
                    min={0}
                    max={100000}
                    value={runtimeDraft.pending_max_global}
                    onChange={(event) =>
                      setRuntimeDraft({
                        ...runtimeDraft,
                        pending_max_global: Math.max(0, Number.parseInt(event.target.value, 10) || 0),
                      })
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="runtime-pending-rate" className="text-xs">
                    {t("Requests per minute")}
                  </Label>
                  <Input
                    id="runtime-pending-rate"
                    type="number"
                    min={0}
                    max={10000}
                    value={runtimeDraft.pending_rate_per_minute}
                    onChange={(event) =>
                      setRuntimeDraft({
                        ...runtimeDraft,
                        pending_rate_per_minute: Math.max(0, Number.parseInt(event.target.value, 10) || 0),
                      })
                    }
                  />
                </div>
              </div>
              <p className="text-muted-foreground text-xs">
                {t(
                  "Use 0 to disable a limit. Requests over a limit are blocked and recorded; they are never auto-approved.",
                )}
              </p>

              {runtimeInfo?.recent_limit_events?.length ? (
                <div className="space-y-1.5">
                  <div className="text-xs font-medium">{t("Recent queue protection events")}</div>
                  <div className="max-h-28 space-y-1 overflow-y-auto rounded-lg border bg-muted/20 p-2">
                    {runtimeInfo.recent_limit_events.slice(0, 8).map((event) => (
                      <div key={event.id} className="flex flex-wrap items-center gap-1.5 text-[11px]">
                        <Badge variant="destructive" className="h-4 px-1.5 text-[10px]">
                          {event.kind}
                        </Badge>
                        <span className="font-mono">{event.scope}</span>
                        <span className="text-muted-foreground tabular-nums">
                          {event.current}/{event.maximum}
                        </span>
                        <span className="ml-auto text-muted-foreground">
                          {new Date(event.created_at).toLocaleString(intlLocale)}
                        </span>
                      </div>
                    ))}
                  </div>
                </div>
              ) : null}

              <div className="space-y-1.5">
                <Label htmlFor="runtime-reason" className="text-xs">
                  {t("Reason for this change")}
                </Label>
                <Textarea
                  id="runtime-reason"
                  rows={2}
                  value={runtimeReason}
                  onChange={(event) => setRuntimeReason(event.target.value)}
                  placeholder={t("Example: pause automatic approvals while investigating unusual rule hits")}
                  className="resize-none"
                />
              </div>
              {runtimeError ? <p className="text-destructive text-xs">{runtimeError}</p> : null}
            </div>
          ) : null}
          <div className="flex shrink-0 items-center justify-end gap-2 border-t px-6 py-3">
            <Button variant="outline" size="sm" disabled={runtimeSaving} onClick={() => setRuntimeOpen(false)}>
              {t("Cancel")}
            </Button>
            <Button
              size="sm"
              variant={runtimeDraft?.pause_auto_approval ? "destructive" : "default"}
              disabled={runtimeSaving || !runtimeDraft || !runtimeReason.trim()}
              onClick={() => void saveRuntimeControls()}
            >
              {runtimeSaving ? <Loader2Icon className="h-3.5 w-3.5 animate-spin" /> : null}
              {t("Apply controls")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog
        open={sampleRule !== null}
        onOpenChange={(next) => {
          if (!next && !sampleSaving) setSampleRule(null);
        }}
      >
        <DialogContent className="flex max-h-[min(88dvh,46rem)] w-[calc(100%-2rem)] max-w-2xl flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
          <DialogHeader className="shrink-0 border-b px-6 py-4">
            <DialogTitle className="flex items-center gap-2">
              <FlagIcon className="h-4 w-4" />
              {t("Regression samples")}
            </DialogTitle>
            <DialogDescription className="text-xs">
              {t(
                "Label real requests so candidate patterns can be checked before a rule edit. Inputs are redacted before they are stored.",
              )}
            </DialogDescription>
          </DialogHeader>

          {sampleRule ? (
            <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-6 py-4">
              <div className="flex min-w-0 items-center gap-2 rounded-lg border bg-muted/20 px-3 py-2">
                <span className="truncate text-sm font-medium" title={sampleRule.name}>
                  {sampleRule.name}
                </span>
                <StatusBadge
                  domain="severity"
                  value={sampleRule.risk_level}
                  className="w-fit shrink-0 px-1.5 py-0 text-[10px]"
                />
              </div>

              {samplePendingId ? (
                <div className="space-y-2 rounded-lg border p-3">
                  <div className="text-xs font-medium">{t("Label pending request #{id}", { id: samplePendingId })}</div>
                  <div className="grid gap-1.5 sm:grid-cols-2">
                    {REGRESSION_LABELS.map((item) => (
                      <Button
                        key={item.value}
                        type="button"
                        size="sm"
                        variant={sampleLabel === item.value ? "default" : "outline"}
                        className="h-auto justify-start px-2.5 py-1.5 text-left text-xs"
                        title={t(item.hint)}
                        onClick={() => setSampleLabel(item.value)}
                      >
                        {t(item.label)}
                      </Button>
                    ))}
                  </div>
                  <Input
                    value={sampleNote}
                    maxLength={500}
                    onChange={(event) => setSampleNote(event.target.value)}
                    placeholder={t("Optional note (for example: confirmed false positive by owner)")}
                    className="h-8 text-xs"
                  />
                  <div className="flex items-center justify-end gap-2">
                    <Button variant="ghost" size="sm" onClick={() => setSamplePendingId(null)}>
                      {t("Cancel selection")}
                    </Button>
                    <Button size="sm" disabled={sampleSaving} onClick={() => void saveSample()}>
                      {sampleSaving ? <Loader2Icon className="h-3.5 w-3.5 animate-spin" /> : null}
                      {t("Save sample")}
                    </Button>
                  </div>
                </div>
              ) : (
                <p className="rounded-lg border border-dashed px-3 py-2 text-xs text-muted-foreground">
                  {t("Use the flag icon on a recent request below to label it as a regression sample.")}
                </p>
              )}

              {sampleError ? <p className="text-xs text-destructive">{sampleError}</p> : null}

              <div className="space-y-1.5">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium">{t("Saved samples for this rule")}</span>
                  <span className="text-[11px] text-muted-foreground tabular-nums">{savedSamples.length}</span>
                </div>
                <div className="max-h-64 space-y-1.5 overflow-y-auto rounded-lg border p-2">
                  {samplesLoading ? (
                    <div className="flex items-center justify-center py-4 text-xs text-muted-foreground">
                      <Loader2Icon className="mr-1.5 h-3.5 w-3.5 animate-spin" />
                      {t("Loading…")}
                    </div>
                  ) : savedSamples.length === 0 ? (
                    <p className="py-3 text-center text-xs text-muted-foreground">
                      {t("No saved regression samples for this rule yet.")}
                    </p>
                  ) : (
                    savedSamples.map((sample) => (
                      <div key={sample.id} className="rounded-md border bg-muted/20 p-2">
                        <div className="flex items-center gap-1.5">
                          <Badge variant="outline" className="h-4 px-1.5 text-[10px]">
                            {t(REGRESSION_LABELS.find((item) => item.value === sample.label)?.label ?? sample.label)}
                          </Badge>
                          <span className="font-mono text-[11px] text-muted-foreground">{sample.tool_name}</span>
                          <span className="ml-auto text-[10px] text-muted-foreground">
                            {new Date(sample.created_at).toLocaleString(intlLocale)}
                          </span>
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-6 w-6 p-0 text-muted-foreground hover:text-destructive"
                            title={t("Delete sample")}
                            onClick={() => void removeSample(sample.id)}
                          >
                            <Trash2Icon className="h-3 w-3" />
                          </Button>
                        </div>
                        {sample.note ? <p className="mt-1 text-[11px] text-muted-foreground">{sample.note}</p> : null}
                        <pre className="mt-1 max-h-16 overflow-y-auto whitespace-pre-wrap break-all rounded bg-background/60 px-1.5 py-1 font-mono text-[10px]">
                          {sample.input}
                        </pre>
                      </div>
                    ))
                  )}
                </div>
              </div>
            </div>
          ) : null}

          <div className="flex shrink-0 items-center justify-end border-t px-6 py-3">
            <Button variant="outline" size="sm" onClick={() => setSampleRule(null)} disabled={sampleSaving}>
              {t("Close")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog
        open={previewRule !== null}
        onOpenChange={(next) => {
          if (!next) closePreview();
        }}
      >
        <DialogContent className="flex max-h-[min(88dvh,48rem)] w-[calc(100%-2rem)] max-w-3xl flex-col gap-0 overflow-hidden p-0 sm:max-w-3xl">
          <DialogHeader className="shrink-0 border-b px-6 py-4">
            <DialogTitle className="flex items-center gap-2">
              <EyeIcon className="h-4 w-4" />
              {t("Preview match")}
            </DialogTitle>
            <DialogDescription className="text-xs">
              {t(
                "Test a candidate pattern against recent requests for this rule. Nothing is saved until you edit the rule.",
              )}
            </DialogDescription>
          </DialogHeader>

          {previewRule ? (
            <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden px-6 py-4">
              <div className="flex min-w-0 items-center gap-2 rounded-lg border bg-muted/20 px-3 py-2">
                <span className="truncate text-sm font-medium" title={previewRule.name}>
                  {previewRule.name}
                </span>
                <StatusBadge
                  domain="severity"
                  value={previewRule.risk_level}
                  className="w-fit shrink-0 px-1.5 py-0 text-[10px]"
                />
                <Badge variant="outline" className="ml-auto h-4 shrink-0 px-1.5 text-[10px] font-normal">
                  {previewRule.match_type}
                </Badge>
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="rule-preview-pattern" className="text-xs">
                  {t("Candidate pattern")}
                </Label>
                <Textarea
                  id="rule-preview-pattern"
                  className="min-h-24 resize-y font-mono text-xs leading-relaxed"
                  value={previewPattern}
                  onChange={(e) => {
                    previewSeq.current++;
                    setPreviewPattern(e.target.value);
                    setPreviewResult(null);
                    setPreviewedPattern("");
                    setPreviewError("");
                    setPreviewLoading(false);
                  }}
                  spellCheck={false}
                />
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  className="h-7 px-2.5 text-xs"
                  disabled={previewLoading || !previewPattern.trim()}
                  onClick={() => void runPreview()}
                >
                  {previewLoading ? (
                    <Loader2Icon className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <PlayIcon className="h-3.5 w-3.5" />
                  )}
                  {t("Run preview")}
                </Button>
                {previewResult ? (
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {t("{matched} of {total} selected requests still match", {
                      matched: previewResult.matched,
                      total: previewResult.total,
                    })}
                  </span>
                ) : null}
                {previewError ? <span className="text-xs text-destructive">{previewError}</span> : null}
              </div>

              {previewResult ? (
                <div className="space-y-2">
                  <div className="flex flex-wrap gap-1.5 text-[11px]">
                    <Badge variant="outline" className="h-5 px-1.5 font-normal">
                      {t("New {count}", { count: previewResult.diff.added })}
                    </Badge>
                    <Badge variant="outline" className="h-5 px-1.5 font-normal">
                      {t("Removed {count}", { count: previewResult.diff.reduced })}
                    </Badge>
                    <Badge variant="outline" className="h-5 px-1.5 font-normal">
                      {t("Unchanged matches {count}", { count: previewResult.diff.unchanged_matched })}
                    </Badge>
                    <Badge variant="outline" className="h-5 px-1.5 font-normal">
                      {t("Unchanged misses {count}", { count: previewResult.diff.unchanged_missed })}
                    </Badge>
                  </div>
                  <div
                    className={cn(
                      "rounded-lg border p-2.5 text-xs",
                      previewResult.regression.safe_to_apply
                        ? "border-emerald-500/40 bg-emerald-500/5"
                        : "border-destructive/50 bg-destructive/5",
                    )}
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">
                        {previewResult.regression.safe_to_apply
                          ? t("Regression samples passed")
                          : t("Blocked by regression samples")}
                      </span>
                      <span className="text-muted-foreground tabular-nums">
                        {t(
                          "Danger baselines {passed}/{total} · should-block {sbPassed}/{sbTotal} · false positives {fpOld}→{fpNew} · legitimate {legitOld}→{legitNew}",
                          {
                            passed: previewResult.regression.danger_passed,
                            total: previewResult.regression.danger_total,
                            sbPassed:
                              previewResult.regression.should_block_total -
                              previewResult.regression.should_block_regressed,
                            sbTotal: previewResult.regression.should_block_total,
                            fpOld: previewResult.regression.false_positive_old,
                            fpNew: previewResult.regression.false_positive_new,
                            legitOld: previewResult.regression.legit_allow_old,
                            legitNew: previewResult.regression.legit_allow_new,
                          },
                        )}
                      </span>
                    </div>
                    {previewResult.regression.warnings.map((warning) => (
                      <p key={warning} className="mt-1 text-[11px] text-amber-700 dark:text-amber-400">
                        {warning}
                      </p>
                    ))}
                    {previewResult.regression.blocking_failures.length > 0 ? (
                      <div className="mt-2 space-y-1.5">
                        {previewResult.regression.blocking_failures.map((failure) => (
                          <div
                            key={failure.sample_id}
                            className="rounded border border-destructive/30 bg-background/70 p-1.5"
                          >
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Badge variant="destructive" className="h-4 px-1.5 text-[10px]">
                                {t(
                                  REGRESSION_LABELS.find((item) => item.value === failure.label)?.label ??
                                    failure.label,
                                )}
                              </Badge>
                              <span className="font-mono text-[11px]">{failure.tool_name}</span>
                            </div>
                            <p className="mt-0.5 text-[11px] text-destructive">{failure.reason}</p>
                            <pre className="mt-1 max-h-20 overflow-y-auto whitespace-pre-wrap break-all rounded bg-muted/50 px-1.5 py-1 font-mono text-[10px]">
                              {failure.input}
                            </pre>
                          </div>
                        ))}
                      </div>
                    ) : null}
                  </div>
                </div>
              ) : null}

              <div className="min-h-0 flex-1 overflow-y-auto rounded-lg border">
                {!previewResult ? (
                  <p className="p-6 text-center text-xs text-muted-foreground">
                    {t("Run preview to compare the candidate pattern with real requests.")}
                  </p>
                ) : previewResult.items.length === 0 ? (
                  <p className="p-6 text-center text-xs text-muted-foreground">
                    {t("No recent requests to test in this window.")}
                  </p>
                ) : (
                  <div className="divide-y">
                    {previewResult.items.map((item, index) => (
                      <div key={`${item.pending_id ?? item.tool_name}-${index}`} className="space-y-1 px-3 py-2">
                        <div className="flex items-center gap-2">
                          <Badge
                            variant="outline"
                            className={cn(
                              "h-4 shrink-0 px-1.5 text-[10px] font-medium",
                              PREVIEW_CHANGE_TONE[item.change],
                            )}
                          >
                            {t(PREVIEW_CHANGE_LABEL[item.change])}
                          </Badge>
                          <span className="font-mono text-[11px] text-muted-foreground">{item.tool_name}</span>
                        </div>
                        <pre className="max-h-32 overflow-y-auto whitespace-pre-wrap break-all rounded bg-muted/50 px-2 py-1 font-mono text-[11px] leading-relaxed">
                          {item.input}
                        </pre>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          ) : null}

          <div className="flex shrink-0 items-center justify-end gap-2 border-t px-6 py-3">
            <Button variant="outline" size="sm" onClick={closePreview}>
              {t("Cancel")}
            </Button>
            <Button
              size="sm"
              disabled={
                !previewResult ||
                previewedPattern !== previewPattern ||
                !previewPattern.trim() ||
                !previewResult.regression.safe_to_apply
              }
              onClick={usePreviewInEditor}
            >
              {t("Use in editor")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog
        open={simOpen}
        onOpenChange={(next) => {
          if (!simLoading) setSimOpen(next);
        }}
      >
        <DialogContent className="flex max-h-[min(90dvh,52rem)] w-[calc(100%-2rem)] max-w-3xl flex-col gap-0 overflow-hidden p-0 sm:max-w-3xl">
          <DialogHeader className="shrink-0 border-b px-6 py-4">
            <DialogTitle className="flex items-center gap-2">
              <PlayIcon className="h-4 w-4" />
              {t("Rule simulator")}
            </DialogTitle>
            <DialogDescription className="text-xs">
              {t(
                "Evaluate a hypothetical tool call against every enabled static rule. Nothing is executed or saved; stateful target/API-docs gates and the LLM judge are listed as notes.",
              )}
            </DialogDescription>
          </DialogHeader>

          <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-6 py-4">
            <div className="grid gap-3 sm:grid-cols-[150px_1fr]">
              <div className="space-y-1.5">
                <Label htmlFor="sim-tool-name" className="text-xs">
                  {t("Tool name")}
                </Label>
                <Input
                  id="sim-tool-name"
                  value={simToolName}
                  onChange={(event) => {
                    setSimToolName(event.target.value);
                    setSimResult(null);
                  }}
                  className="h-8 text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="sim-tool-input" className="text-xs">
                  {t("Tool input (JSON)")}
                </Label>
                <Textarea
                  id="sim-tool-input"
                  value={simInput}
                  onChange={(event) => {
                    setSimInput(event.target.value);
                    setSimResult(null);
                  }}
                  placeholder={`{"command":"curl -X POST https://example.test/api"}`}
                  spellCheck={false}
                  className="min-h-20 resize-y font-mono text-xs leading-relaxed"
                />
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                className="h-7 px-2.5 text-xs"
                disabled={simLoading || !simToolName.trim() || !simInput.trim()}
                onClick={() => void runSimulation()}
              >
                {simLoading ? (
                  <Loader2Icon className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <PlayIcon className="h-3.5 w-3.5" />
                )}
                {t("Run simulation")}
              </Button>
              {simError ? <span className="text-xs text-destructive">{simError}</span> : null}
            </div>

            {simResult ? (
              <div className="space-y-3">
                {!simResult.tool_enabled ? (
                  <p className="rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-400">
                    {t("This tool is not in the intercept enabled-tools set.")}
                  </p>
                ) : null}

                <div className="rounded-lg border p-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-xs font-medium">{t("Final static action")}</span>
                    {simResult.decision ? (
                      <Badge
                        variant="outline"
                        className={cn(
                          "h-5 px-2 text-[11px] font-medium uppercase",
                          ACTION_BADGE_TONE[simResult.decision.action],
                        )}
                      >
                        {simResult.decision.action}
                      </Badge>
                    ) : (
                      <Badge variant="outline" className="h-5 px-2 text-[11px] font-medium">
                        {t("No match")}
                      </Badge>
                    )}
                    {simResult.decision ? (
                      <span className="truncate text-sm font-medium">{simResult.decision.rule_name}</span>
                    ) : null}
                  </div>
                  {simResult.decision?.message ? (
                    <p className="mt-1 text-xs text-muted-foreground">{simResult.decision.message}</p>
                  ) : null}
                  {simResult.decision?.obligations?.length ? (
                    <div className="mt-1.5 flex flex-wrap gap-1">
                      {simResult.decision.obligations.map((obligation) => (
                        <Badge key={obligation} variant="secondary" className="h-4 px-1.5 text-[10px]">
                          {t("Obligation")}: {obligation}
                        </Badge>
                      ))}
                    </div>
                  ) : null}
                  {simResult.decision?.repeatable ? (
                    <p className="mt-1.5 text-[11px] text-muted-foreground">
                      {t(
                        "Rule is marked repeatable; runtime eligibility also depends on risk, version and runtime brakes.",
                      )}
                    </p>
                  ) : null}
                </div>

                <div>
                  <div className="mb-1 text-xs font-medium">
                    {t("Matched rules ({count})", { count: simResult.matches.length })}
                  </div>
                  {simResult.matches.length === 0 ? (
                    <p className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">
                      {t("No enabled static rule matched.")}
                    </p>
                  ) : (
                    <div className="space-y-1.5">
                      {simResult.matches.map((item) => (
                        <div
                          key={item.rule_id}
                          className={cn(
                            "rounded-lg border p-2.5",
                            item.effective ? "border-primary/40 bg-primary/5" : "bg-muted/10",
                          )}
                        >
                          <div className="flex flex-wrap items-center gap-1.5">
                            <Badge
                              variant="outline"
                              className={cn("h-4 px-1.5 text-[10px] font-medium", ACTION_BADGE_TONE[item.action])}
                            >
                              {item.action}
                            </Badge>
                            <StatusBadge
                              domain="severity"
                              value={item.risk_level}
                              className="w-fit px-1.5 py-0 text-[10px]"
                            />
                            <span className="truncate text-xs font-medium">{item.name}</span>
                            <Badge variant="secondary" className="h-4 px-1 text-[10px] tabular-nums">
                              P{item.priority}
                            </Badge>
                            {item.effective ? (
                              <Badge className="ml-auto h-4 px-1.5 text-[10px]">{t("Effective")}</Badge>
                            ) : (
                              <Badge variant="outline" className="ml-auto h-4 px-1.5 text-[10px]">
                                {t("Shadowed")}
                              </Badge>
                            )}
                          </div>
                          <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground">
                            <span>
                              {t("Match")}: {item.match === "possible" ? t("Possible (argv)") : t("Matched")}
                            </span>
                            <span>v{item.version}</span>
                            {item.repeatable ? <span>{t("repeatable")}</span> : null}
                            {item.timeout_enabled && item.timeout_action === "allow" ? (
                              <span>{t("timeout allow")}</span>
                            ) : null}
                            {item.shadowed && item.shadowed_by ? (
                              <span>{t("shadowed by {rule}", { rule: item.shadowed_by })}</span>
                            ) : null}
                          </div>
                          {item.reason ? <p className="mt-1 text-[11px] text-muted-foreground">{item.reason}</p> : null}
                          <code
                            className="mt-1 block truncate rounded bg-muted px-1.5 py-0.5 text-[10px]"
                            title={item.pattern}
                          >
                            {item.pattern}
                          </code>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {simResult.notes.length ? (
                  <div className="space-y-1 rounded-lg border border-dashed p-2.5">
                    {simResult.notes.map((note) => (
                      <p key={note} className="text-[11px] text-muted-foreground">
                        {note}
                      </p>
                    ))}
                  </div>
                ) : null}
              </div>
            ) : (
              <p className="rounded-lg border border-dashed p-6 text-center text-xs text-muted-foreground">
                {t(
                  "Run a simulation to see all matching rules, the final static action, shadowed rules and runtime-gate notes.",
                )}
              </p>
            )}
          </div>

          <div className="flex shrink-0 items-center justify-end border-t px-6 py-3">
            <Button variant="outline" size="sm" onClick={() => setSimOpen(false)} disabled={simLoading}>
              {t("Close")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog
        open={reportOpen}
        onOpenChange={(next) => {
          if (!next) setReportOpen(false);
        }}
      >
        <DialogContent className="flex max-h-[min(88dvh,42rem)] w-[calc(100%-2rem)] max-w-2xl flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
          <DialogHeader className="shrink-0 border-b px-6 py-4">
            <DialogTitle className="flex items-center gap-2">
              <ActivityIcon className="h-4 w-4" />
              {t("Guardrail report")}
            </DialogTitle>
            <DialogDescription className="text-xs">
              {t(
                "Noise, approval queue pressure and regression feedback coverage for the selected window. This report never includes raw command text.",
              )}
            </DialogDescription>
          </DialogHeader>

          <div className="min-h-0 flex-1 overflow-y-auto px-6 py-4">
            {reportLoading ? (
              <div className="flex items-center justify-center py-10 text-xs text-muted-foreground">
                <Loader2Icon className="mr-1.5 h-4 w-4 animate-spin" />
                {t("Loading…")}
              </div>
            ) : reportError ? (
              <p className="py-6 text-center text-xs text-destructive">{reportError}</p>
            ) : report ? (
              <div className="space-y-4">
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                  <InsightStat
                    label={t("Noisy rules")}
                    value={String(report.noisy_rules)}
                    hint={t("{count} days", { count: report.days })}
                    icon={<TrendingUpIcon className="h-3.5 w-3.5" />}
                    tone="bg-amber-500/10 text-amber-600 dark:text-amber-400"
                  />
                  <InsightStat
                    label={t("Pending approvals")}
                    value={String(report.pending_total)}
                    hint={t("{high} high/critical", { high: report.pending_high_risk })}
                    icon={<ShieldQuestionIcon className="h-3.5 w-3.5" />}
                    tone="bg-blue-500/10 text-blue-600 dark:text-blue-400"
                  />
                  <InsightStat
                    label={t("Oldest pending")}
                    value={
                      report.pending_oldest_age_seconds < 60
                        ? `${report.pending_oldest_age_seconds}s`
                        : report.pending_oldest_age_seconds < 3600
                          ? `${Math.floor(report.pending_oldest_age_seconds / 60)}m`
                          : `${(report.pending_oldest_age_seconds / 3600).toFixed(1)}h`
                    }
                    hint={t("Approval queue SLA")}
                    icon={<ShieldAlertIcon className="h-3.5 w-3.5" />}
                    tone="bg-orange-500/10 text-orange-600 dark:text-orange-400"
                  />
                  <InsightStat
                    label={t("Repeat approvals")}
                    value={String(report.repeat_approvals)}
                    hint={t("In the selected window")}
                    icon={<RefreshCwIcon className="h-3.5 w-3.5" />}
                    tone="bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
                  />
                  <InsightStat
                    label={t("Queue limit blocks")}
                    value={String(report.limit_events)}
                    hint={t("Pending admission limits")}
                    icon={<ShieldAlertIcon className="h-3.5 w-3.5" />}
                    tone="bg-red-500/10 text-red-600 dark:text-red-400"
                  />
                  <InsightStat
                    label={t("Regression samples")}
                    value={String(report.regression_samples)}
                    hint={t("Labeled feedback in the window")}
                    icon={<FlagIcon className="h-3.5 w-3.5" />}
                    tone="bg-violet-500/10 text-violet-600 dark:text-violet-400"
                  />
                </div>

                <div className="space-y-1.5">
                  <div className="text-xs font-medium">{t("Top noisy rules")}</div>
                  {report.top_noisy.length === 0 ? (
                    <p className="rounded-lg border border-dashed px-3 py-3 text-center text-xs text-muted-foreground">
                      {t("No noisy rules in this window.")}
                    </p>
                  ) : (
                    <div className="space-y-1.5">
                      {report.top_noisy.map((item) => (
                        <div key={item.rule_id} className="flex items-center gap-2 rounded-lg border px-2.5 py-1.5">
                          <StatusBadge
                            domain="severity"
                            value={item.risk_level}
                            className="w-fit shrink-0 px-1.5 py-0 text-[10px]"
                          />
                          <span className="min-w-0 flex-1 truncate text-xs">{item.name}</span>
                          <span className="text-[11px] text-muted-foreground tabular-nums">
                            {t("{hits} hits", { hits: item.hits })}
                          </span>
                          {item.approval_rate !== undefined ? (
                            <span className="text-[11px] font-medium tabular-nums">
                              {item.approval_rate.toFixed(1)}%
                            </span>
                          ) : null}
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                <div className="space-y-1.5">
                  <div className="text-xs font-medium">{t("Feedback coverage by label")}</div>
                  <div className="flex flex-wrap gap-1.5">
                    {REGRESSION_LABELS.map((item) => (
                      <Badge key={item.value} variant="outline" className="h-5 px-2 text-[11px] font-normal">
                        {t(item.label)}:{" "}
                        <span className="ml-1 tabular-nums">{report.regression_by_label[item.value] ?? 0}</span>
                      </Badge>
                    ))}
                  </div>
                </div>

                <p className="text-[11px] text-muted-foreground">
                  {t(
                    "A high approval rate is not proof that a rule is safe to relax: confirm with labeled regression samples and the rule simulator before editing.",
                  )}
                </p>
              </div>
            ) : null}
          </div>

          <div className="flex shrink-0 items-center justify-end border-t px-6 py-3">
            <Button variant="outline" size="sm" onClick={() => setReportOpen(false)}>
              {t("Close")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
