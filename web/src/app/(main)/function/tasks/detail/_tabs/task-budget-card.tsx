"use client";

import * as React from "react";

import { CoinsIcon, PencilIcon, RotateCcwIcon, SaveIcon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatTokens } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import type { TaskBudgetStatus } from "@/lib/types";
import { cn } from "@/lib/utils";

function percent(spent: number, cap: number | null): number {
  if (cap == null || cap <= 0) return 0;
  return Math.min(100, Math.max(0, (spent / cap) * 100));
}

function BudgetBar({
  label,
  spent,
  cap,
  format,
}: {
  label: string;
  spent: number;
  cap: number | null;
  format: (n: number) => string;
}) {
  const value = percent(spent, cap);
  const color = value >= 95 ? "bg-red-500" : value >= 80 ? "bg-amber-500" : "bg-emerald-500";
  return (
    <div className="grid gap-1.5">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="text-muted-foreground">{label}</span>
        <span className="font-mono tabular-nums">
          {format(spent)}
          {cap == null ? "" : ` / ${format(cap)}`}
        </span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted">
        {cap == null ? (
          <div className="h-full w-full bg-emerald-500/25" />
        ) : (
          <div className={cn("h-full rounded-full transition-all", color)} style={{ width: `${value}%` }} />
        )}
      </div>
    </div>
  );
}

function stateView(status: TaskBudgetStatus): { label: string; cls: string } {
  if (status.wrapup)
    return { label: t("Wrapping up"), cls: "border-orange-500/50 text-orange-600 dark:text-orange-400" };
  switch (status.state) {
    case "exhausted":
      return { label: t("Exhausted"), cls: "border-red-500/50 text-red-600 dark:text-red-400" };
    case "at_margin":
      return { label: t("Near limit"), cls: "border-amber-500/50 text-amber-600 dark:text-amber-400" };
    case "healthy":
      return { label: t("Healthy"), cls: "border-emerald-500/50 text-emerald-600 dark:text-emerald-400" };
    default:
      return { label: t("Unlimited"), cls: "border-muted-foreground/40 text-muted-foreground" };
  }
}

export function TaskBudgetCard({ taskId }: { taskId: string }) {
  const [status, setStatus] = React.useState<TaskBudgetStatus | null>(null);
  const [editing, setEditing] = React.useState(false);
  const [tokens, setTokens] = React.useState("0");
  const [turns, setTurns] = React.useState("0");
  const [saving, setSaving] = React.useState(false);
  const taskRef = React.useRef(taskId);
  taskRef.current = taskId;

  const load = React.useCallback(async () => {
    try {
      const next = await api.taskBudget(taskId);
      if (taskRef.current === taskId) setStatus(next);
    } catch {
      // The card is optional; the next poll retries.
    }
  }, [taskId]);

  React.useEffect(() => {
    setStatus(null);
    setEditing(false);
    void load();
    return setVisibleInterval(() => void load(), 5000);
  }, [load]);

  function beginEdit() {
    setTokens(String(status?.override_tokens ?? 0));
    setTurns(String(status?.override_turns ?? 0));
    setEditing(true);
  }

  async function save(nextTokens: number, nextTurns: number) {
    setSaving(true);
    try {
      await api.setTaskBudget(taskId, { budget_tokens: nextTokens, budget_turns: nextTurns });
      await load();
      setEditing(false);
      toast.success(t("Saved"));
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: (e as Error).message }));
    } finally {
      setSaving(false);
    }
  }

  function saveForm() {
    const nextTokens = Number(tokens);
    const nextTurns = Number(turns);
    if (!Number.isInteger(nextTokens) || nextTokens < -1 || !Number.isInteger(nextTurns) || nextTurns < -1) {
      toast.error(t("Use -1 for unlimited, 0 to inherit, or a positive cap."));
      return;
    }
    void save(nextTokens, nextTurns);
  }

  const view = status ? stateView(status) : null;
  const tokenCap = status?.task.tokens ?? null;
  const turnCap = status?.task.turns ?? null;
  const remaining = status?.task.remaining;

  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between gap-2 space-y-0">
        <CardTitle className="flex flex-wrap items-center gap-2 text-base">
          <CoinsIcon className="size-4 text-amber-500" /> {t("LLM run budget")}
          {view && (
            <Badge variant="outline" className={view.cls}>
              {view.label}
            </Badge>
          )}
          <span className="text-muted-foreground text-xs font-normal">
            {t("(task-level guardrail, metered from llm_usage)")}
          </span>
        </CardTitle>
        {!editing && (
          <Button size="sm" variant="outline" onClick={beginEdit} disabled={!status}>
            <PencilIcon className="size-3.5" /> {t("Edit")}
          </Button>
        )}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {!status ? (
          <p className="text-muted-foreground text-sm">{t("Loading budget…")}</p>
        ) : editing ? (
          <div className="grid gap-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-1.5">
                <Label htmlFor={`budget-tokens-${taskId}`}>{t("Token cap")}</Label>
                <Input
                  id={`budget-tokens-${taskId}`}
                  type="number"
                  step={1}
                  min={-1}
                  value={tokens}
                  onChange={(e) => setTokens(e.target.value)}
                />
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor={`budget-turns-${taskId}`}>{t("Turn cap")}</Label>
                <Input
                  id={`budget-turns-${taskId}`}
                  type="number"
                  step={1}
                  min={-1}
                  value={turns}
                  onChange={(e) => setTurns(e.target.value)}
                />
              </div>
            </div>
            <p className="text-muted-foreground text-xs">
              {t(
                "-1 = unlimited, 0 = inherit the global default, a positive number = cap. Global default: {tokens} tokens / {turns} turns.",
                {
                  tokens: status.default_tokens || t("Unlimited"),
                  turns: status.default_turns || t("Unlimited"),
                },
              )}
            </p>
            <div className="flex flex-wrap gap-2">
              <Button size="sm" onClick={saveForm} disabled={saving}>
                {saving ? <RotateCcwIcon className="animate-spin" /> : <SaveIcon />}
                {t("Save")}
              </Button>
              <Button size="sm" variant="outline" onClick={() => void save(0, 0)} disabled={saving}>
                <RotateCcwIcon /> {t("Reset to inherit")}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setEditing(false)} disabled={saving}>
                <XIcon /> {t("Cancel")}
              </Button>
            </div>
          </div>
        ) : (
          <>
            <div className="grid gap-3 sm:grid-cols-2">
              <BudgetBar label={t("Tokens")} spent={status.spent.tokens} cap={tokenCap} format={formatTokens} />
              <BudgetBar label={t("Turns")} spent={status.spent.turns} cap={turnCap} format={(n) => String(n)} />
            </div>
            <div className="flex flex-wrap gap-x-4 gap-y-1 text-muted-foreground text-xs">
              {remaining && (
                <span>
                  {t("Remaining")}: {remaining.tokens != null ? formatTokens(remaining.tokens) : "—"} /{" "}
                  {remaining.turns ?? "—"}
                </span>
              )}
              <span>
                {t("Worker estimate")}: {formatTokens(status.worker_estimate.tokens)} / {status.worker_estimate.turns}
              </span>
              <span>
                {t("Planner estimate")}: {formatTokens(status.planner_estimate.tokens)} /{" "}
                {status.planner_estimate.turns}
              </span>
              {!status.configured && <span>{t("No cap; spend is still metered.")}</span>}
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
