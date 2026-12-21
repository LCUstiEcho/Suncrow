"use client";

import * as React from "react";

import {
  ActivityIcon,
  Loader2Icon,
  RefreshCwIcon,
  ShieldAlertIcon,
  ShieldQuestionIcon,
  TrendingUpIcon,
} from "lucide-react";

import { StatusBadge } from "@/components/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type {
  InterceptInsights,
  InterceptRule,
  InterceptRuleInsight,
  InterceptRuleInsightRecommendation,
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
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");

  React.useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError("");
    api
      .interceptInsights(Number(days))
      .then((data) => {
        if (!cancelled) setInsights(data);
      })
      .catch((e: Error) => {
        if (!cancelled) setError(e.message);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [days, reload]);

  const activeRules = React.useMemo(() => (insights?.rules ?? []).filter((row) => row.hits > 0), [insights]);
  const ruleByID = React.useMemo(() => new Map(rules.map((rule) => [rule.id, rule])), [rules]);
  const approvalRate = insights?.approval_rate === undefined ? "—" : `${insights.approval_rate.toFixed(1)}%`;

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
                  <TableHead className="w-[92px]" />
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
                        {row.samples?.length ? (
                          <div className="flex flex-col gap-1">
                            {row.samples.slice(0, 2).map((sample, index) => (
                              <code
                                key={`${row.rule_id}-${index}`}
                                className="block truncate rounded bg-muted px-1.5 py-0.5 text-[11px]"
                                title={sample}
                              >
                                {sample}
                              </code>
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
                        <Button
                          size="sm"
                          variant="outline"
                          className="h-7 px-2 text-xs"
                          disabled={!rule}
                          onClick={() => rule && onEdit(rule)}
                        >
                          {t("Edit rule")}
                        </Button>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
