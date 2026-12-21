"use client";

import * as React from "react";

import {
  ActivityIcon,
  EyeIcon,
  Loader2Icon,
  PlayIcon,
  RefreshCwIcon,
  ShieldAlertIcon,
  ShieldQuestionIcon,
  TrendingUpIcon,
} from "lucide-react";
import { toast } from "sonner";

import { StatusBadge } from "@/components/status-badge";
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
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import type {
  InterceptAutoTuningConfig,
  InterceptInsights,
  InterceptPosture,
  InterceptRevisionInsight,
  InterceptRule,
  InterceptRuleInsight,
  InterceptRuleInsightRecommendation,
  InterceptRulePreview,
  InterceptRuntimeControls,
  InterceptRuntimeControlsResponse,
} from "@/lib/types";
import { cn } from "@/lib/utils";

const WINDOW_OPTIONS = [
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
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
    const nextRule = { ...previewRule, pattern: previewPattern };
    closePreview();
    onEdit(nextRule);
  }

  const activeRules = React.useMemo(() => (insights?.rules ?? []).filter((row) => row.hits > 0), [insights]);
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
                <SelectTrigger size="sm" className="w-[108px] text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="0">{t("Off")}</SelectItem>
                  <SelectItem value="600">{t("10 minutes")}</SelectItem>
                  <SelectItem value="1800">{t("30 minutes")}</SelectItem>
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

        <CardContent className="min-h-0 flex-1 overflow-auto p-0 [&_[data-slot=table-container]]:overflow-visible">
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
                {activeRules.map((row) => {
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
                          : row.samples?.map((sample) => ({ signature: sample, sample, count: 1 }))
                        )?.length ? (
                          <div className="flex flex-col gap-1">
                            {(row.sample_groups?.length
                              ? row.sample_groups
                              : (row.samples ?? []).map((sample) => ({ signature: sample, sample, count: 1 }))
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
                                    <Badge variant="secondary" className="h-4 shrink-0 px-1 text-[10px] tabular-nums">
                                      ×{group.count}
                                    </Badge>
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
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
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
                      <div key={`${item.tool_name}-${index}`} className="space-y-1 px-3 py-2">
                        <div className="flex items-center gap-2">
                          <Badge
                            variant="outline"
                            className={cn(
                              "h-4 shrink-0 px-1.5 text-[10px] font-medium",
                              item.matched
                                ? "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400"
                                : "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
                            )}
                          >
                            {item.matched ? t("Still matches") : t("No longer matches")}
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
              disabled={!previewResult || previewedPattern !== previewPattern || !previewPattern.trim()}
              onClick={usePreviewInEditor}
            >
              {t("Use in editor")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
