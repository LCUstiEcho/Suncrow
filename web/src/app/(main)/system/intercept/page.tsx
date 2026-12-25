"use client";

import * as React from "react";

import {
  BotIcon,
  CircleAlertIcon,
  CircleCheckIcon,
  HistoryIcon,
  LayersIcon,
  ListFilterIcon,
  Loader2Icon,
  PencilIcon,
  PlusIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  ShieldQuestionIcon,
  ShieldXIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { StatusBadge } from "@/components/status-badge";
import { TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { useQueryState } from "@/hooks/use-query-state";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { formatTokens } from "@/lib/format";
import { statusMeta, toneClasses } from "@/lib/status";
import type {
  InterceptAction,
  InterceptRiskLevel,
  InterceptRule,
  InterceptRuleVersion,
  JudgeConfig,
  JudgeDayUsage,
  Tool,
} from "@/lib/types";
import { cn } from "@/lib/utils";

import { ConfirmDeleteDialog } from "./_components/confirm-delete-dialog";
import { RuleInsightsPanel } from "./_components/rule-insights-panel";
import { RuleStat } from "./_components/rule-stat";
import { initialInterceptPageState, interceptPageReducer, type RuleForm } from "./_state/intercept-page.reducer";
import {
  filterRules,
  RULE_RISK_LEVELS,
  type RuleActionFilter,
  type RuleRiskFilter,
  type RuleStats,
  type RuleStatusFilter,
  ruleRiskLevel,
  ruleSource,
  ruleStats,
} from "./_state/intercept-rule-view";
import { initialJudgeCardState, judgeCardReducer } from "./_state/judge-card.reducer";
import { AssetInterceptPanel } from "./assets/_components/asset-intercept-panel";

// tRich translates a sentence whose {placeholders} are rendered as React nodes (e.g. emphasised spans or code).
function tRich(key: string, nodes: Record<string, React.ReactNode>): React.ReactNode[] {
  return t(key)
    .split(/(\{\w+\})/)
    .map((part, i) => {
      const name = /^\{(\w+)\}$/.exec(part)?.[1];
      // biome-ignore lint/suspicious/noArrayIndexKey: static sentence fragments
      return name && name in nodes ? <React.Fragment key={i}>{nodes[name]}</React.Fragment> : part;
    });
}

// Audit trigger events are stored as lowercase identifiers (create/update/
// toggle/repeatable/delete); map them to translatable labels for display.
const RULE_VERSION_EVENT_LABEL: Record<string, string> = {
  create: "Create",
  update: "Update",
  toggle: "Toggle",
  repeatable: "Repeatable",
  delete: "Delete",
};

// JudgeStat is one stat tile (label + value).
function JudgeStat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border bg-muted/20 px-3 py-2">
      <div className="text-[10px] text-muted-foreground">{label}</div>
      <div className="mt-0.5 text-lg font-semibold tabular-nums">{value}</div>
    </div>
  );
}

// JudgeSparkbars draws a mini bar chart of daily consumption (input+output) over the last N days with plain divs, avoiding a chart library dependency.
function JudgeSparkbars({ daily }: { daily: JudgeDayUsage[] }) {
  const max = Math.max(1, ...daily.map((d) => d.input_tokens + d.output_tokens));
  return (
    <div className="flex h-16 items-end gap-0.5">
      {daily.map((d) => {
        const total = d.input_tokens + d.output_tokens;
        const h = Math.max(2, Math.round((total / max) * 100));
        return (
          <div
            key={d.date}
            title={t("{date} · {calls} calls · {tokens} tokens", {
              date: d.date,
              calls: d.calls,
              tokens: formatTokens(total),
            })}
            className="min-w-[2px] flex-1 rounded-sm bg-violet-500/60 hover:bg-violet-500"
            style={{ height: `${h}%` }}
          />
        );
      })}
    </div>
  );
}

// ---- tool scope ----

// SDK tools are intentionally not seeded into the DB (they apply to every agent
// and have no per-agent binding). We hardcode them here so they still appear in
// the scope dialog.
function sdkTool(key: string, description: string): Tool {
  return { key, system: true, description, schema: {}, agents: [], enabled: true, kind: "builtin" };
}

const SDK_EXEC: Tool[] = [
  sdkTool("Bash", t("Execute commands in a shell")),
  sdkTool("WebFetch", t("Make HTTP/HTTPS requests (with proxy support)")),
  sdkTool("web_search", t("Web search")),
  sdkTool("shell_open", t("Open a persistent PTY interactive session")),
  sdkTool("shell_send", t("Send input to an interactive session")),
  sdkTool("shell_read", t("Read output from an interactive session")),
  sdkTool("shell_close", t("Close an interactive session")),
  sdkTool("shell_list", t("List all interactive sessions")),
];

const SDK_WRITE: Tool[] = [
  sdkTool("Write", t("Write files")),
  sdkTool("Edit", t("Edit files (exact replacement)")),
  sdkTool("MultiEdit", t("Edit files in batch")),
];

const SDK_KEYS = new Set([...SDK_EXEC, ...SDK_WRITE].map((tool) => tool.key));

function groupTools(dbTools: Tool[]) {
  const sys: Tool[] = [],
    custom: Tool[] = [];
  for (const tool of dbTools) {
    if (SDK_KEYS.has(tool.key)) continue; // already covered by hardcoded groups
    if (tool.system) sys.push(tool);
    else custom.push(tool);
  }
  return [
    { label: t("Execution"), tools: SDK_EXEC },
    { label: t("Write/Edit"), tools: SDK_WRITE },
    { label: t("System tools"), tools: sys },
    { label: t("Custom tools"), tools: custom },
  ].filter((g) => g.tools.length > 0);
}

// An argv pattern (JSON array of tokens) shown as a prefix: ["nmap"] -> "nmap *".
function argvLabel(pattern: string): string {
  try {
    const tokens: unknown = JSON.parse(pattern);
    if (Array.isArray(tokens)) return `${tokens.join(" ")} *`;
  } catch {
    // not a JSON array: show the raw pattern
  }
  return pattern;
}

// ---- small components ----

function ActionBadge({ action }: { action: InterceptAction }) {
  if (action === "allow") {
    return (
      <Badge variant="outline" className="border-success/30 bg-success/10 text-success">
        {t("Allow")}
      </Badge>
    );
  }
  if (action === "deny") {
    return (
      <Badge variant="outline" className="border-destructive/30 bg-destructive/10 text-destructive-strong">
        {t("Block")}
      </Badge>
    );
  }
  return (
    <Badge variant="outline" className="border-warning/35 bg-warning/10 text-warning">
      {t("Ask")}
    </Badge>
  );
}

function RuleSourceBadge({ name }: { name: string }) {
  const source = ruleSource(name);
  const base = "h-[18px] shrink-0 px-1.5 text-[11px] font-medium";
  if (source === "hardening") {
    return (
      <Badge variant="outline" className={cn(base, "border-warning/35 bg-warning/10 text-warning")}>
        {t("Hardening")}
      </Badge>
    );
  }
  if (source === "guardrail") {
    return (
      <Badge variant="outline" className={cn(base, "border-info/35 bg-info/10 text-info")}>
        {t("Guardrail")}
      </Badge>
    );
  }
  if (source === "built-in") {
    return (
      <Badge variant="outline" className={cn(base, "border-border bg-muted text-foreground/80")}>
        {t("Built-in")}
      </Badge>
    );
  }
  return (
    <Badge variant="outline" className={cn(base, "border-border text-muted-foreground")}>
      {t("Custom")}
    </Badge>
  );
}

function RulesOverview({
  stats,
  actionFilter,
  statusFilter,
  riskFilter,
  queryActive,
  onClear,
  onAction,
  onStatus,
}: {
  stats: RuleStats;
  actionFilter: RuleActionFilter;
  statusFilter: RuleStatusFilter;
  riskFilter: RuleRiskFilter;
  queryActive: boolean;
  onClear: () => void;
  onAction: (action: RuleActionFilter) => void;
  onStatus: (status: RuleStatusFilter) => void;
}) {
  const enabledCount = (action: InterceptAction) => t("{count} enabled", { count: stats.byAction[action].enabled });
  const unfiltered = !queryActive && riskFilter === "all";
  return (
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 xl:grid-cols-5">
      <RuleStat
        label={t("Total rules")}
        value={stats.total}
        hint={t("Matched in priority order")}
        icon={<LayersIcon className="h-4 w-4" />}
        tone="neutral"
        active={unfiltered && actionFilter === "all" && statusFilter === "all"}
        onClick={onClear}
      />
      <RuleStat
        label={t("Enabled")}
        value={stats.enabled}
        hint={t("{count} disabled", { count: stats.disabled })}
        icon={<ShieldCheckIcon className="h-4 w-4" />}
        tone="emerald"
        active={unfiltered && actionFilter === "all" && statusFilter === "enabled"}
        onClick={() => onStatus(statusFilter === "enabled" ? "all" : "enabled")}
      />
      <RuleStat
        label={t("Block")}
        value={stats.byAction.deny.total}
        hint={enabledCount("deny")}
        icon={<ShieldXIcon className="h-4 w-4" />}
        tone="red"
        active={unfiltered && actionFilter === "deny" && statusFilter === "all"}
        onClick={() => onAction(actionFilter === "deny" ? "all" : "deny")}
      />
      <RuleStat
        label={t("Ask")}
        value={stats.byAction.ask.total}
        hint={enabledCount("ask")}
        icon={<ShieldQuestionIcon className="h-4 w-4" />}
        tone="amber"
        active={unfiltered && actionFilter === "ask" && statusFilter === "all"}
        onClick={() => onAction(actionFilter === "ask" ? "all" : "ask")}
      />
      <RuleStat
        label={t("Allow")}
        value={stats.byAction.allow.total}
        hint={enabledCount("allow")}
        icon={<CircleCheckIcon className="h-4 w-4" />}
        tone="slate"
        active={unfiltered && actionFilter === "allow" && statusFilter === "all"}
        onClick={() => onAction(actionFilter === "allow" ? "all" : "allow")}
      />
    </div>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="space-y-1.5">
      <Label className="text-xs font-medium text-muted-foreground uppercase tracking-wide">{label}</Label>
      {children}
    </div>
  );
}

// ---- LLM fallback judge card ----

const FOLLOW_ACTIVE = "0"; // profile_id 0 = follow the active/default profile

function JudgeCard() {
  const [state, dispatch] = React.useReducer(judgeCardReducer, initialJudgeCardState);
  const { cfg, profiles, loading, usage } = state;
  const saving = state.requests.save.pending;
  const [baseline, setBaseline] = React.useState<JudgeConfig | null>(null);
  const dirty = React.useMemo(
    () => baseline !== null && JSON.stringify(cfg) !== JSON.stringify(baseline),
    [cfg, baseline],
  );

  // Approval usage stats: failures must not break the config page; fetched only when enabled.
  const loadUsage = React.useCallback(async () => {
    try {
      dispatch({ type: "usageLoaded", usage: await api.interceptJudgeUsage(30) });
    } catch {
      // Ignore: stats being unavailable must not affect config editing
    }
  }, []);

  const load = React.useCallback(async () => {
    dispatch({ type: "loadStarted" });
    try {
      const [j, ps] = await Promise.all([api.interceptGetJudgeConfig(), api.llmProfiles()]);
      dispatch({ type: "configLoaded", cfg: j, profiles: ps });
      setBaseline(j);
    } catch (e) {
      toast.error(t("Failed to load model fallback config: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "loadFinished" });
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  // Once enabled (including when the first load reads the switch as true), fetch approval usage stats.
  React.useEffect(() => {
    if (cfg.enabled) void loadUsage();
  }, [cfg.enabled, loadUsage]);

  function patch(p: Partial<JudgeConfig>) {
    dispatch({ type: "configChanged", patch: p });
  }

  async function save() {
    dispatch({ type: "request/started", key: "save" });
    try {
      await api.interceptSetJudgeConfig(cfg);
      toast.success(t("Model fallback config saved"));
      await load(); // read back: if the prompt was cleared, the built-in template is refilled
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "save" });
    }
  }

  async function restorePrompt() {
    // Clear the prompt and save → the server then returns the full built-in template, refilled into the input.
    dispatch({ type: "request/started", key: "save" });
    try {
      await api.interceptSetJudgeConfig({ ...cfg, prompt: "" });
      const j = await api.interceptGetJudgeConfig();
      dispatch({ type: "configRestored", cfg: j });
      setBaseline(j);
      toast.success(t("Built-in default template restored"));
    } catch (e) {
      toast.error(t("Restore failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "save" });
    }
  }

  function discardChanges() {
    if (baseline) dispatch({ type: "configRestored", cfg: baseline });
  }

  return (
    <div className="space-y-4">
      {/* Enable switch — standalone highlighted bar */}
      <div
        className={`flex items-center justify-between gap-3 rounded-lg border px-4 py-3 ${
          cfg.enabled ? "border-violet-400/50 bg-violet-50/40 dark:bg-violet-950/20" : "bg-muted/40"
        }`}
      >
        <div className="flex items-center gap-2.5">
          <BotIcon className={`h-5 w-5 shrink-0 ${cfg.enabled ? "text-violet-600" : "text-muted-foreground"}`} />
          <div>
            <p className="text-sm font-semibold leading-tight">{t("Model fallback approval")}</p>
            <p className="text-xs text-muted-foreground mt-0.5">
              {tRich(
                "Only commands inside the {scope} that {norule} are semantically judged by the model (allow / escalate to human / block)",
                {
                  scope: <span className="font-medium text-foreground">{t("interception scope")}</span>,
                  norule: <span className="font-medium text-foreground">{t("match no interception rule")}</span>,
                },
              )}
            </p>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <span className="text-xs text-muted-foreground">{cfg.enabled ? t("Enabled") : t("Disabled")}</span>
          <Switch checked={cfg.enabled} disabled={loading} onCheckedChange={(v) => patch({ enabled: v })} />
        </div>
      </div>

      {dirty && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-amber-400/60 bg-amber-50/50 px-4 py-2.5 dark:bg-amber-950/20">
          <div className="flex items-center gap-2 text-sm">
            <CircleAlertIcon className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-500" />
            <span className="font-medium">{t("Unsaved changes")}</span>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={discardChanges} disabled={saving}>
              {t("Discard changes")}
            </Button>
            <Button size="sm" className="h-7 text-xs" onClick={save} disabled={saving}>
              {saving ? t("Saving…") : t("Save changes")}
            </Button>
          </div>
        </div>
      )}

      {/* Approval token usage stats (global cumulative, independent of per-model configs) */}
      {cfg.enabled && usage && (
        <Card>
          <CardContent className="p-4">
            <div className="mb-3 flex items-center justify-between">
              <div>
                <p className="text-sm font-medium">{t("Approval token consumption")}</p>
                <p className="text-xs text-muted-foreground">
                  {t(
                    "Cumulative model fallback approval usage, metered separately (worker=judge), not mixed with per-model config stats",
                  )}
                </p>
              </div>
              <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={loadUsage}>
                {t("Refresh")}
              </Button>
            </div>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
              <JudgeStat label={t("Approval calls")} value={usage.calls.toLocaleString(intlLocale)} />
              <JudgeStat label={t("Input tokens")} value={formatTokens(usage.input_tokens)} />
              <JudgeStat label={t("Output tokens")} value={formatTokens(usage.output_tokens)} />
              <JudgeStat label={t("Cache read")} value={formatTokens(usage.cache_read_tokens)} />
              <JudgeStat label={t("Cache write")} value={formatTokens(usage.cache_write_tokens)} />
            </div>
            {usage.daily.length > 0 && (
              <div className="mt-4">
                <p className="mb-2 text-[10px] uppercase tracking-wider text-muted-foreground">
                  {t("Daily consumption over the last 30 days (input + output)")}
                </p>
                <JudgeSparkbars daily={usage.daily} />
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {cfg.enabled && (
        <div className="grid gap-4 lg:grid-cols-5">
          {/* Left: prompt editor (expanded inline, main area) */}
          <Card className="lg:col-span-3">
            <CardContent className="flex h-full flex-col gap-2 p-4">
              <div className="flex items-center justify-between">
                <div>
                  <p className="text-sm font-medium">{t("Approval prompt")}</p>
                  <p className="text-xs text-muted-foreground">
                    {t("The model decides ALLOW / ASK / DENY based on this; directly editable")}
                  </p>
                </div>
                <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={restorePrompt} disabled={saving}>
                  {t("Restore default template")}
                </Button>
              </div>
              <Textarea
                className="min-h-[22rem] flex-1 resize-none font-mono text-xs leading-relaxed"
                value={cfg.prompt}
                onChange={(e) => patch({ prompt: e.target.value })}
                placeholder={t("Leave empty to use the built-in template")}
                spellCheck={false}
              />
              <p className="text-right text-[11px] text-muted-foreground">
                {t("{count} chars", { count: cfg.prompt.length })}
              </p>
            </CardContent>
          </Card>

          {/* Right: decision parameters (settings column) */}
          <Card className="lg:col-span-2">
            <CardContent className="space-y-5 p-4">
              <div className="space-y-4">
                <p className="text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
                  {t("Judge model and policy")}
                </p>
                <Field label={t("Approval model")}>
                  <Select value={String(cfg.profile_id || 0)} onValueChange={(v) => patch({ profile_id: Number(v) })}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={FOLLOW_ACTIVE}>{t("Follow active profile")}</SelectItem>
                      {profiles.map((p) => (
                        <SelectItem key={p.id} value={p.id}>
                          {p.name} ({p.model})
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
                <Field label={t("Judge mode")}>
                  <Select value={cfg.mode ?? "closed"} onValueChange={(v) => patch({ mode: v as JudgeConfig["mode"] })}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="closed">
                        {t("Closed questions (code decides; prompt is the operator policy; failure asks)")}
                      </SelectItem>
                      <SelectItem value="freeform">{t("Free-form prompt (model decides)")}</SelectItem>
                    </SelectContent>
                  </Select>
                </Field>
                <Field label={t("Model judge timeout (seconds)")}>
                  <Input
                    type="number"
                    min={1}
                    value={cfg.timeout_seconds}
                    onChange={(e) => {
                      const n = parseInt(e.target.value, 10);
                      if (n > 0) patch({ timeout_seconds: n });
                    }}
                  />
                </Field>
                <Field label={t("When the model fails (error / timeout / unparsable)")}>
                  <Select
                    value={cfg.fail_action}
                    onValueChange={(v) => patch({ fail_action: v as JudgeConfig["fail_action"] })}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="allow">{t("Allow")}</SelectItem>
                      <SelectItem value="ask">{t("Escalate to human approval")}</SelectItem>
                      <SelectItem value="deny">{t("Block")}</SelectItem>
                    </SelectContent>
                  </Select>
                </Field>
              </div>

              <Separator />

              <div className="space-y-4">
                <p className="text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
                  {t('Human approval (when the model decides "ask")')}
                </p>
                <Field label={t("Approval wait timeout (seconds)")}>
                  <Input
                    type="number"
                    min={5}
                    value={cfg.ask_timeout_seconds}
                    onChange={(e) => {
                      const n = parseInt(e.target.value, 10);
                      if (n > 0) patch({ ask_timeout_seconds: n });
                    }}
                  />
                </Field>
                <Field label={t("Default action after timeout")}>
                  <Select
                    value={cfg.ask_timeout_action}
                    onValueChange={(v) => patch({ ask_timeout_action: v as JudgeConfig["ask_timeout_action"] })}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="deny">{t("Block")}</SelectItem>
                      <SelectItem value="allow">{t("Allow")}</SelectItem>
                    </SelectContent>
                  </Select>
                </Field>
              </div>
            </CardContent>
          </Card>
        </div>
      )}

      <div className="flex justify-end">
        <Button size="sm" onClick={save} disabled={saving || loading || !dirty}>
          {saving ? t("Saving…") : t("Save config")}
        </Button>
      </div>
    </div>
  );
}

// ---- page ----

export default function InterceptPage() {
  const [tab, setTab] = useQueryState("tab", "rules", ["rules", "assets", "judge", "insights"]);
  const [state, dispatch] = React.useReducer(interceptPageReducer, initialInterceptPageState);
  const { items: rules } = state.list;
  const loading = !state.list.loaded;
  const { open, editing, form, regexWarn } = state.editor;
  const saving = state.requests.save.pending;
  const [pendingToggleIds, setPendingToggleIds] = React.useState<ReadonlySet<number>>(() => new Set());
  const [deleteTarget, setDeleteTarget] = React.useState<InterceptRule | null>(null);
  const [deletePending, setDeletePending] = React.useState(false);
  const [historyRule, setHistoryRule] = React.useState<InterceptRule | null>(null);
  const [historyVersions, setHistoryVersions] = React.useState<InterceptRuleVersion[]>([]);
  const [historyLoading, setHistoryLoading] = React.useState(false);
  const [historyError, setHistoryError] = React.useState("");
  const [rollbackReason, setRollbackReason] = React.useState("");
  const [rollbackPending, setRollbackPending] = React.useState<number | null>(null);
  const [assetCount, setAssetCount] = React.useState<number | null>(null);

  // ---- rules overview / filters ----
  const [query, setQuery] = React.useState("");
  const [actionFilter, setActionFilter] = React.useState<RuleActionFilter>("all");
  const [statusFilter, setStatusFilter] = React.useState<RuleStatusFilter>("all");
  const [riskFilter, setRiskFilter] = React.useState<RuleRiskFilter>("all");
  const stats = React.useMemo(() => ruleStats(rules), [rules]);
  const rows = React.useMemo(
    () => filterRules(rules, { query, action: actionFilter, status: statusFilter, risk: riskFilter }),
    [rules, query, actionFilter, statusFilter, riskFilter],
  );
  const rulesPagination = useClientPagination(rows, `${query}|${actionFilter}|${statusFilter}|${riskFilter}`);
  const queryActive = query.trim() !== "";
  const filtersActive = queryActive || actionFilter !== "all" || statusFilter !== "all" || riskFilter !== "all";

  function clearFilters() {
    setQuery("");
    setActionFilter("all");
    setStatusFilter("all");
    setRiskFilter("all");
  }

  function filterByAction(action: RuleActionFilter) {
    setActionFilter((current) => (current === action ? "all" : action));
    setStatusFilter("all");
  }

  function filterByStatus(status: RuleStatusFilter) {
    setStatusFilter((current) => (current === status ? "all" : status));
    setActionFilter("all");
  }

  function filterByRisk(risk: RuleRiskFilter) {
    setRiskFilter((current) => (current === risk ? "all" : risk));
  }

  // ---- tool scope dialog ----
  const { open: scopeOpen, allTools, enabledTools } = state.scope;
  const scopeLoading = state.requests.scopeLoad.pending;
  const scopeSaving = state.requests.scopeSave.pending;
  const { scopeTools, scopeLoaded, scopeError } = state; // header info bar: tools currently under interception

  // ---- data ----

  const loadScope = React.useCallback(async () => {
    try {
      const cfg = await api.interceptGetToolConfig();
      dispatch({ type: "scopeToolsLoaded", tools: cfg.enabled_tools });
    } catch {
      dispatch({ type: "scopeToolsFailed" });
    }
  }, []);

  const load = React.useCallback(async () => {
    try {
      const r = await api.interceptRules();
      dispatch({ type: "list/loaded", items: r });
    } catch {
      toast.error(t("Failed to load interception rules"));
    } finally {
      dispatch({ type: "list/loadFinished" });
    }
  }, []);

  React.useEffect(() => {
    void load();
    void loadScope();
  }, [load, loadScope]);

  React.useEffect(() => {
    if (form.match_type !== "regex" || !form.pattern) {
      dispatch({ type: "editorChanged", patch: { regexWarn: false } });
      return;
    }
    try {
      new RegExp(form.pattern);
      dispatch({ type: "editorChanged", patch: { regexWarn: false } });
    } catch {
      // JS RegExp does not support Go RE2 extended syntax (e.g. the (?i) inline flag).
      // This is only a preview validation failure, not proof of invalidity on the Go side; the server does the final check.
      dispatch({ type: "editorChanged", patch: { regexWarn: true } });
    }
  }, [form.pattern, form.match_type]);

  // ---- rule handlers ----

  function set(patch: Partial<RuleForm>) {
    dispatch({ type: "formFieldChanged", patch });
  }

  function openNew() {
    dispatch({ type: "newRuleOpened" });
  }

  function openEdit(rule: InterceptRule) {
    dispatch({ type: "editRuleOpened", rule });
  }

  async function handleSave() {
    if (!form.name.trim()) {
      toast.error(t("Name cannot be empty"));
      return;
    }
    if (!form.pattern.trim()) {
      toast.error(t("Pattern cannot be empty"));
      return;
    }
    const wantsRepeatable =
      form.action === "ask" && form.repeatable && form.risk_level !== "high" && form.risk_level !== "critical";
    const repeatChanged = wantsRepeatable !== Boolean(editing?.repeatable);
    if (wantsRepeatable && repeatChanged && !form.repeat_reason.trim()) {
      toast.error(t("A reason is required to enable repeat approval"));
      return;
    }
    dispatch({ type: "request/started", key: "save" });
    try {
      let saved: InterceptRule;
      if (editing) {
        saved = await api.updateInterceptRule(editing.id, form);
        toast.success(t("Rule updated"));
      } else {
        saved = await api.createInterceptRule(form);
        toast.success(t("Rule created"));
      }
      if (repeatChanged) {
        await api.setInterceptRuleRepeatable(saved.id, wantsRepeatable, form.repeat_reason.trim());
      }
      dispatch({ type: "editorChanged", patch: { open: false } });
      void load();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      dispatch({ type: "request/finished", key: "save" });
    }
  }

  async function confirmDelete() {
    if (!deleteTarget) return;
    setDeletePending(true);
    try {
      await api.deleteInterceptRule(deleteTarget.id);
      toast.success(t("Rule deleted"));
      setDeleteTarget(null);
      void load();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setDeletePending(false);
    }
  }

  async function handleToggle(rule: InterceptRule) {
    if (pendingToggleIds.has(rule.id)) return;
    setPendingToggleIds((prev) => new Set(prev).add(rule.id));
    try {
      await api.toggleInterceptRule(rule.id, !rule.enabled);
      await load();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setPendingToggleIds((prev) => {
        const next = new Set(prev);
        next.delete(rule.id);
        return next;
      });
    }
  }

  async function openHistory(rule: InterceptRule) {
    setHistoryRule(rule);
    setHistoryVersions([]);
    setHistoryError("");
    setRollbackReason("");
    setHistoryLoading(true);
    try {
      const res = await api.interceptRuleVersions(rule.id);
      setHistoryVersions(res.versions);
    } catch (e) {
      setHistoryError((e as Error).message);
    } finally {
      setHistoryLoading(false);
    }
  }

  async function handleRollback(version: InterceptRuleVersion) {
    if (!historyRule) return;
    const reason = rollbackReason.trim();
    if (!reason) {
      toast.error(t("A reason is required to roll back a rule"));
      return;
    }
    setRollbackPending(version.id);
    try {
      await api.rollbackInterceptRule(historyRule.id, version.id, historyRule.version ?? 0, reason);
      toast.success(t("Rule rolled back as a new version"));
      setHistoryRule(null);
      void load();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setRollbackPending(null);
    }
  }

  // ---- scope handlers ----

  async function openScope() {
    dispatch({ type: "scopeOpenChanged", open: true });
    dispatch({ type: "request/started", key: "scopeLoad" });
    try {
      const [tools, cfg] = await Promise.all([api.tools(), api.interceptGetToolConfig()]);
      dispatch({ type: "scopeLoaded", allTools: tools, enabledTools: cfg.enabled_tools });
      dispatch({ type: "scopeToolsLoaded", tools: cfg.enabled_tools });
    } catch (e) {
      toast.error(t("Load failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "scopeLoad" });
    }
  }

  function toggleTool(key: string, val: boolean) {
    dispatch({ type: "scopeToolChecked", key, checked: val });
  }

  async function saveScope() {
    dispatch({ type: "request/started", key: "scopeSave" });
    try {
      await api.interceptSetToolConfig([...enabledTools]);
      toast.success(t("Interception scope saved"));
      dispatch({ type: "scopeSaved", tools: [...enabledTools] });
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "scopeSave" });
    }
  }

  const toolGroups = React.useMemo(() => groupTools(allTools), [allTools]);

  // ---- render ----

  return (
    <div className="flex max-h-[calc(100svh-5rem)] min-h-0 flex-col gap-5 md:max-h-[calc(100svh-6rem)]">
      {/* ---- header ---- */}
      <PageHeader
        className="shrink-0"
        title={t("Interception")}
        description={t("Manage tool call rules, asset blocklists and model fallback in one place")}
        actions={
          <div className="flex items-center gap-2">
            {tab === "rules" || tab === "judge" ? (
              <Button variant="outline" size="sm" onClick={openScope}>
                <ListFilterIcon className="h-4 w-4" />
                {t("Adjust scope")}
              </Button>
            ) : null}
            {tab === "rules" ? (
              <Button size="sm" onClick={openNew}>
                <PlusIcon className="h-4 w-4" />
                {t("Create rule")}
              </Button>
            ) : null}
          </div>
        }
      />

      <Tabs value={tab} onValueChange={setTab} className="min-h-0 flex-1">
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
          <TabsList>
            <TabsTrigger value="rules">
              {t("Tool call rules")}
              {!loading && (
                <Badge variant="secondary" className="h-4 px-1.5 text-[10px] tabular-nums">
                  {rules.length}
                </Badge>
              )}
            </TabsTrigger>
            <TabsTrigger value="insights">{t("Rule tuning")}</TabsTrigger>
            <TabsTrigger value="assets">
              {t("Asset interception")}
              {assetCount !== null && (
                <Badge variant="secondary" className="h-4 px-1.5 text-[10px] tabular-nums">
                  {assetCount}
                </Badge>
              )}
            </TabsTrigger>
            <TabsTrigger value="judge">{t("Model config")}</TabsTrigger>
          </TabsList>
          {tab !== "insights" ? (
            <div
              className={`flex min-w-0 items-center gap-2 rounded-lg border px-3 py-1.5 text-xs ${
                tab !== "assets" && scopeLoaded && !scopeError && scopeTools.length === 0
                  ? "border-amber-400/60 bg-amber-50/50 dark:bg-amber-950/20"
                  : "bg-muted/40"
              }`}
            >
              {tab === "assets" ? (
                <>
                  <ShieldCheckIcon className="size-3.5 shrink-0 text-muted-foreground" />
                  <span className="shrink-0 font-medium">{t("Asset interception")}</span>
                  <span className="hidden truncate text-muted-foreground lg:inline">
                    {t("Matches by domain, IP and URL rules; the tool scope does not apply")}
                  </span>
                  <Badge variant="outline" className="shrink-0 text-muted-foreground">
                    {t("Not applicable")}
                  </Badge>
                </>
              ) : (
                <>
                  <ListFilterIcon className="size-3.5 shrink-0 text-muted-foreground" />
                  <span className="shrink-0 font-medium">{t("Interception scope")}</span>
                  {!scopeLoaded ? (
                    <span className="flex items-center gap-1.5 text-muted-foreground">
                      <Loader2Icon className="h-3 w-3 animate-spin" />
                      {t("Loading tool scope…")}
                    </span>
                  ) : scopeError ? (
                    <span className="truncate text-amber-700 dark:text-amber-500">
                      {t("Could not load the tool scope. Open Adjust scope to retry.")}
                    </span>
                  ) : scopeTools.length === 0 ? (
                    <span className="truncate text-amber-700 dark:text-amber-500">
                      {t("No tools enabled — neither interception rules nor the model fallback take effect")}
                    </span>
                  ) : (
                    <>
                      <Badge variant="secondary" className="shrink-0">
                        {t("{count} tools", { count: scopeTools.length })}
                      </Badge>
                      <span className="hidden truncate text-muted-foreground xl:inline" title={scopeTools.join(", ")}>
                        {scopeTools.join(", ")}
                      </span>
                    </>
                  )}
                </>
              )}
            </div>
          ) : null}
        </div>

        {/* ---- tab: interception rules ---- */}
        <TabsContent
          value="rules"
          forceMount
          className="mt-4 flex min-h-0 flex-1 flex-col gap-4 overflow-hidden data-[state=inactive]:hidden"
        >
          <Card className="flex min-h-[18rem] flex-1 flex-col overflow-hidden py-0">
            {!loading ? (
              <div className="shrink-0 border-b bg-muted/15 px-3 py-3">
                <RulesOverview
                  stats={stats}
                  actionFilter={actionFilter}
                  statusFilter={statusFilter}
                  riskFilter={riskFilter}
                  queryActive={queryActive}
                  onClear={clearFilters}
                  onAction={filterByAction}
                  onStatus={filterByStatus}
                />
              </div>
            ) : null}

            <div className="flex shrink-0 flex-wrap items-center gap-2 border-b px-3 py-2.5">
              <div className="relative min-w-[200px] flex-1 sm:max-w-[280px] 2xl:max-w-sm">
                <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder={t("Search name, pattern or message")}
                  aria-label={t("Search rules")}
                  className="h-8 pr-8 pl-8 text-xs"
                />
                {query && (
                  <button
                    type="button"
                    onClick={() => setQuery("")}
                    aria-label={t("Clear search")}
                    className="absolute top-1/2 right-2 -translate-y-1/2 text-muted-foreground transition-colors hover:text-foreground"
                  >
                    <XIcon className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Select value={actionFilter} onValueChange={(v) => setActionFilter(v as RuleActionFilter)}>
                  <SelectTrigger className="h-8 w-[120px] text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">{t("All actions")}</SelectItem>
                    <SelectItem value="deny">{t("Block")}</SelectItem>
                    <SelectItem value="ask">{t("Ask")}</SelectItem>
                    <SelectItem value="allow">{t("Allow")}</SelectItem>
                  </SelectContent>
                </Select>
                <Select value={statusFilter} onValueChange={(v) => setStatusFilter(v as RuleStatusFilter)}>
                  <SelectTrigger className="h-8 w-[120px] text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">{t("All statuses")}</SelectItem>
                    <SelectItem value="enabled">{t("Enabled")}</SelectItem>
                    <SelectItem value="disabled">{t("Disabled")}</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="hidden h-5 w-px bg-border sm:block" aria-hidden="true" />
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                <span className="mr-0.5 text-xs font-medium text-muted-foreground">{t("Risk distribution")}</span>
                {RULE_RISK_LEVELS.map((level) => {
                  const meta = statusMeta("severity", level);
                  const counts = stats.byRisk[level];
                  const active = riskFilter === level;
                  return (
                    <button
                      key={level}
                      type="button"
                      onClick={() => filterByRisk(level)}
                      aria-pressed={active}
                      title={`${meta.label} · ${t("{count} enabled", { count: counts.enabled })}`}
                      className={cn(
                        "inline-flex h-8 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium transition-colors hover:brightness-105 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50",
                        toneClasses[meta.tone],
                        active ? "ring-2 ring-foreground/40 ring-offset-1 ring-offset-card" : "",
                      )}
                    >
                      <span>{meta.label}</span>
                      <span className="rounded-full bg-foreground/10 px-1.5 py-px text-[10px] font-semibold leading-none tabular-nums">
                        {counts.total}
                      </span>
                    </button>
                  );
                })}
              </div>
              <div className="ml-auto flex items-center gap-1.5">
                <span className="whitespace-nowrap text-xs text-muted-foreground tabular-nums">
                  {t("{shown} of {total} rules", { shown: rows.length, total: rules.length })}
                </span>
                {filtersActive && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="h-8 rounded-lg px-2.5 text-xs text-muted-foreground hover:text-foreground"
                    onClick={clearFilters}
                  >
                    <XIcon className="h-3.5 w-3.5" />
                    {t("Clear filters")}
                  </Button>
                )}
              </div>
            </div>

            <CardContent className="flex min-h-0 flex-1 flex-col overflow-hidden p-0">
              {loading ? (
                <p className="p-6 text-sm text-muted-foreground">{t("Loading…")}</p>
              ) : rules.length === 0 ? (
                <div className="flex flex-col items-center justify-center gap-2 py-16 text-center">
                  <ShieldAlertIcon className="h-8 w-8 text-muted-foreground/40" />
                  <p className="text-sm text-muted-foreground">{t("No rules yet")}</p>
                  <Button size="sm" variant="outline" onClick={openNew}>
                    <PlusIcon className="h-4 w-4" />
                    {t("Create the first rule")}
                  </Button>
                </div>
              ) : rows.length === 0 ? (
                <div className="flex flex-col items-center justify-center gap-2 py-16 text-center">
                  <SearchIcon className="h-8 w-8 text-muted-foreground/40" />
                  <p className="text-sm text-muted-foreground">{t("No rules match the current filters")}</p>
                  <Button size="sm" variant="outline" onClick={clearFilters}>
                    {t("Clear filters")}
                  </Button>
                </div>
              ) : (
                <>
                  <div className="scrollbar-soft min-h-0 flex-1 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
                    <Table>
                      <TableHeader className="sticky top-0 z-10 bg-card">
                        <TableRow className="hover:bg-transparent">
                          <TableHead className="w-[44px] text-right" title={t("Priority (higher numbers match first)")}>
                            #
                          </TableHead>
                          <TableHead className="w-[72px]">{t("Priority")}</TableHead>
                          <TableHead>{t("Name")}</TableHead>
                          <TableHead className="w-[80px]">{t("Risk level")}</TableHead>
                          <TableHead className="w-[90px]">{t("Target")}</TableHead>
                          <TableHead className="w-[80px]">{t("Type")}</TableHead>
                          <TableHead>{t("Pattern")}</TableHead>
                          <TableHead className="w-[72px]">{t("Policy")}</TableHead>
                          <TableHead className="w-[64px] text-center">{t("Enabled")}</TableHead>
                          <TableHead className="w-[80px]" />
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {rulesPagination.pageItems.map(({ rule, index }) => {
                          const pattern = rule.match_type === "argv" ? argvLabel(rule.pattern) : rule.pattern;
                          return (
                            <TableRow
                              key={rule.id}
                              className={!rule.enabled ? "opacity-40 transition-opacity hover:opacity-100" : ""}
                            >
                              <TableCell className="text-right">
                                <span className="font-mono text-xs text-muted-foreground tabular-nums">
                                  {index + 1}
                                </span>
                              </TableCell>
                              <TableCell>
                                <span className="font-mono text-xs tabular-nums">{rule.priority}</span>
                              </TableCell>
                              <TableCell className="max-w-[320px]">
                                <div className="flex min-w-0 items-center gap-1.5">
                                  <button
                                    type="button"
                                    onClick={() => openEdit(rule)}
                                    className="min-w-0 flex-1 truncate text-left text-sm font-medium hover:underline focus-visible:underline focus-visible:outline-none"
                                    title={t("Edit rule")}
                                  >
                                    {rule.name}
                                  </button>
                                  <RuleSourceBadge name={rule.name} />
                                  {rule.repeatable ? (
                                    <Badge
                                      variant="outline"
                                      className="h-4 shrink-0 border-info/35 bg-info/10 px-1.5 text-[10px] font-normal text-info"
                                      title={t("Repeat approval is enabled for this rule")}
                                    >
                                      {t("Repeatable")}
                                    </Badge>
                                  ) : null}
                                </div>
                              </TableCell>
                              <TableCell>
                                <StatusBadge
                                  domain="severity"
                                  value={ruleRiskLevel(rule)}
                                  className="px-1.5 py-0 text-[10px]"
                                />
                              </TableCell>
                              <TableCell>
                                <span className="text-xs text-muted-foreground">
                                  {rule.match_target === "tool_name"
                                    ? t("Tool name")
                                    : rule.match_target === "api_docs"
                                      ? t("API docs (stateful)")
                                      : t("Input content")}
                                </span>
                              </TableCell>
                              <TableCell>
                                <span className="text-xs text-muted-foreground">
                                  {rule.match_type === "regex"
                                    ? t("Regex")
                                    : rule.match_type === "argv"
                                      ? t("Argv prefix")
                                      : t("String")}
                                </span>
                              </TableCell>
                              <TableCell className="max-w-[220px]">
                                <code
                                  className="block truncate rounded bg-muted px-1.5 py-0.5 text-xs font-mono"
                                  title={pattern}
                                >
                                  {pattern}
                                </code>
                              </TableCell>
                              <TableCell>
                                <ActionBadge action={rule.action} />
                              </TableCell>
                              <TableCell className="text-center">
                                <div className="flex items-center justify-center gap-1.5">
                                  <Switch
                                    checked={rule.enabled}
                                    disabled={pendingToggleIds.has(rule.id)}
                                    onCheckedChange={() => handleToggle(rule)}
                                    aria-label={rule.enabled ? t("Enabled") : t("Disabled")}
                                  />
                                  {pendingToggleIds.has(rule.id) && (
                                    <Loader2Icon className="h-3.5 w-3.5 animate-spin text-muted-foreground" />
                                  )}
                                </div>
                              </TableCell>
                              <TableCell>
                                <div className="flex items-center justify-end gap-0.5">
                                  <Button
                                    size="icon"
                                    variant="ghost"
                                    className="h-7 w-7"
                                    onClick={() => void openHistory(rule)}
                                    title={t("Version history")}
                                    aria-label={t("Version history")}
                                  >
                                    <HistoryIcon className="h-3.5 w-3.5" />
                                  </Button>
                                  <Button
                                    size="icon"
                                    variant="ghost"
                                    className="h-7 w-7"
                                    onClick={() => openEdit(rule)}
                                    title={t("Edit rule")}
                                    aria-label={t("Edit rule")}
                                  >
                                    <PencilIcon className="h-3.5 w-3.5" />
                                  </Button>
                                  <Button
                                    size="icon"
                                    variant="ghost"
                                    className="h-7 w-7 text-destructive hover:text-destructive"
                                    onClick={() => setDeleteTarget(rule)}
                                    title={t("Delete")}
                                    aria-label={t("Delete")}
                                  >
                                    <Trash2Icon className="h-3.5 w-3.5" />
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
                    page={rulesPagination.page}
                    pageSize={rulesPagination.pageSize}
                    total={rulesPagination.total}
                    pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                    onPageChange={rulesPagination.setPage}
                    onPageSizeChange={rulesPagination.onPageSizeChange}
                  />
                </>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        {/* ---- tab: asset interception ---- */}
        <TabsContent
          value="assets"
          forceMount
          className="mt-4 flex min-h-0 flex-1 flex-col overflow-hidden data-[state=inactive]:hidden"
        >
          <AssetInterceptPanel onCountChange={setAssetCount} />
        </TabsContent>

        {/* ---- tab: model config ---- */}
        <TabsContent
          value="judge"
          forceMount
          className="mt-4 min-h-0 flex-1 overflow-y-auto data-[state=inactive]:hidden"
        >
          <JudgeCard />
        </TabsContent>

        {/* ---- tab: approval insights ---- */}
        <TabsContent value="insights" className="mt-4 flex min-h-0 flex-1 flex-col overflow-hidden">
          <RuleInsightsPanel rules={rules} onEdit={openEdit} />
        </TabsContent>
      </Tabs>

      {/* ---- editor sheet ---- */}
      <Sheet open={open} onOpenChange={(next) => dispatch({ type: "editorChanged", patch: { open: next } })}>
        <SheetContent side="right" className="flex flex-col gap-0 p-0 sm:max-w-md">
          <SheetHeader className="border-b px-6 py-4">
            <SheetTitle>{editing ? t("Edit rule") : t("Create rule")}</SheetTitle>
            <SheetDescription className="text-xs">
              {t("Higher priority matches first; the first matching rule wins and the rest are skipped")}
            </SheetDescription>
          </SheetHeader>

          <div className="flex-1 min-h-0 overflow-y-auto px-6 py-5 space-y-5">
            <Field label={t("Name")}>
              <Input
                placeholder={t("Give the rule a name")}
                value={form.name}
                onChange={(e) => set({ name: e.target.value })}
              />
            </Field>

            <Field label={t("Priority (higher numbers match first)")}>
              <Input
                type="number"
                value={form.priority}
                onChange={(e) => set({ priority: Number.parseInt(e.target.value, 10) || 0 })}
              />
            </Field>

            <Field label={t("Risk level")}>
              <Select value={form.risk_level} onValueChange={(v) => set({ risk_level: v as InterceptRiskLevel })}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {RULE_RISK_LEVELS.map((level) => (
                    <SelectItem key={level} value={level}>
                      {statusMeta("severity", level).label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <p className="text-xs text-muted-foreground">
                {t("How damaging the matched operation would be if it ran; independent of the policy.")}
              </p>
            </Field>

            <Separator />

            <Field label={t("Match target")}>
              <Select
                value={form.match_target}
                onValueChange={(v) => set({ match_target: v as RuleForm["match_target"] })}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="tool_name">{t("Tool name (tool_name)")}</SelectItem>
                  <SelectItem value="tool_input">{t("Input content (tool_input JSON)")}</SelectItem>
                  <SelectItem value="api_docs">{t("API documentation (api_docs, stateful)")}</SelectItem>
                </SelectContent>
              </Select>
              {form.match_target === "api_docs" && (
                <p className="text-xs text-muted-foreground">
                  {t(
                    "The regex selects spec URLs. A non-mutating read of one arms approval for POST/PUT/PATCH to the same host in the same task (2h). GET stays free.",
                  )}
                </p>
              )}
            </Field>

            <Field label={t("Match type")}>
              <Select
                value={form.match_type}
                onValueChange={(v) => {
                  const match_type = v as RuleForm["match_type"];
                  // An argv rule always matches the Bash command in tool_input.
                  set(match_type === "argv" ? { match_type, match_target: "tool_input" } : { match_type });
                }}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="string">{t("String contains")}</SelectItem>
                  <SelectItem value="regex">{t("Regular expression")}</SelectItem>
                  <SelectItem value="argv">{t("Argv prefix (Bash only)")}</SelectItem>
                </SelectContent>
              </Select>
            </Field>

            <Field label={t("Pattern")}>
              <Input
                placeholder={
                  form.match_type === "regex" ? "^Bash$" : form.match_type === "argv" ? '["git","push"]' : "rm -rf"
                }
                value={form.pattern}
                onChange={(e) => set({ pattern: e.target.value })}
              />
              {regexWarn && (
                <p className="text-xs text-amber-600 mt-1">
                  {tRich(
                    "Contains Go RE2 extended syntax (e.g. {example}); the browser cannot preview it, and the server validates on submission",
                    {
                      example: <code className="font-mono">(?i)</code>,
                    },
                  )}
                </p>
              )}
              {form.match_type === "argv" && (
                <p className="text-xs text-amber-600 mt-1">
                  {t("JSON array of 1 to 8 tokens: the program and its subcommands, no flags.")}{" "}
                  {tRich("Matches a single simple Bash command whose prefix is exactly {prefix}.", {
                    prefix: <code className="font-mono">{argvLabel(form.pattern)}</code>,
                  })}{" "}
                  {tRich("Flags are not constrained: {pattern} also covers {command}.", {
                    pattern: <code className="font-mono">[&quot;git&quot;,&quot;push&quot;]</code>,
                    command: <code className="font-mono">git push --force</code>,
                  })}
                </p>
              )}
            </Field>

            <Separator />

            <Field label={t("Interception policy")}>
              <Select value={form.action} onValueChange={(v) => set({ action: v as InterceptAction })}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="allow">
                    {t("Allow — pass through directly, skipping the remaining rules")}
                  </SelectItem>
                  <SelectItem value="deny">
                    {t("Block — cut it off and return a denial message to the model")}
                  </SelectItem>
                  <SelectItem value="ask">{t("Ask the user — wait for approval")}</SelectItem>
                </SelectContent>
              </Select>
            </Field>

            {form.action !== "allow" && (
              <Field
                label={
                  form.action === "deny" ? t("Denial message (returned to the model)") : t("Approval note (optional)")
                }
              >
                <Textarea
                  placeholder={form.action === "deny" ? t("Blocked by the security policy") : ""}
                  value={form.message}
                  onChange={(e) => set({ message: e.target.value })}
                  rows={2}
                  className="resize-none"
                />
              </Field>
            )}

            {form.action === "ask" && (
              <>
                <Separator />
                <div className="flex items-center justify-between">
                  <div>
                    <p className="text-sm font-medium">{t("Enable approval timeout")}</p>
                    <p className="text-xs text-muted-foreground">
                      {t("Handle automatically after the timeout instead of waiting")}
                    </p>
                  </div>
                  <Switch checked={form.timeout_enabled} onCheckedChange={(v) => set({ timeout_enabled: v })} />
                </div>
                {form.timeout_enabled && (
                  <div className="flex items-end gap-3">
                    <Field label={t("Timeout (seconds)")}>
                      <Input
                        type="number"
                        min={5}
                        className="w-28"
                        value={form.timeout_seconds}
                        onChange={(e) => {
                          const n = parseInt(e.target.value, 10);
                          if (n > 0) set({ timeout_seconds: n });
                        }}
                      />
                    </Field>
                    <Field label={t("Timeout action")}>
                      <Select
                        value={form.timeout_action}
                        onValueChange={(v) => set({ timeout_action: v as "deny" | "allow" })}
                      >
                        <SelectTrigger className="w-32">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="deny">{t("Auto-deny")}</SelectItem>
                          <SelectItem
                            value="allow"
                            disabled={form.risk_level === "high" || form.risk_level === "critical"}
                          >
                            {t("Auto-allow")}
                          </SelectItem>
                        </SelectContent>
                      </Select>
                    </Field>
                  </div>
                )}
                <Separator />
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <p className="text-sm font-medium">{t("Allow repeat approval after one manual approval")}</p>
                    <p className="text-xs text-muted-foreground">
                      {t(
                        "Only applies to this rule when it is low/medium risk, has no stateful obligation, and the exact call context matches. High call risk and any policy change still force a new approval.",
                      )}
                    </p>
                  </div>
                  <Switch
                    checked={form.repeatable}
                    disabled={form.risk_level === "high" || form.risk_level === "critical"}
                    onCheckedChange={(v) => set({ repeatable: v })}
                    aria-label={t("Allow repeat approval")}
                  />
                </div>
                {form.repeatable && (
                  <Field label={t("Reason for enabling repeat approval")}>
                    <Textarea
                      value={form.repeat_reason}
                      onChange={(e) => set({ repeat_reason: e.target.value })}
                      placeholder={t("Why is it safe to reuse an approval for this rule?")}
                      rows={2}
                      className="resize-none"
                    />
                  </Field>
                )}
              </>
            )}

            <Separator />

            <div className="flex items-center gap-3">
              <Switch id="rule-enabled" checked={form.enabled} onCheckedChange={(v) => set({ enabled: v })} />
              <Label htmlFor="rule-enabled" className="cursor-pointer">
                {t("Enable this rule")}
              </Label>
            </div>
          </div>

          <SheetFooter className="border-t px-6 py-4 flex-row justify-end gap-2">
            <Button variant="outline" onClick={() => dispatch({ type: "editorChanged", patch: { open: false } })}>
              {t("Cancel")}
            </Button>
            <Button onClick={handleSave} disabled={saving}>
              {saving ? t("Saving…") : t("Save")}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>

      {/* ---- scope dialog ---- */}
      <Dialog open={scopeOpen} onOpenChange={(next) => dispatch({ type: "scopeOpenChanged", open: next })}>
        <DialogContent
          className="sm:max-w-lg flex flex-col overflow-hidden p-0 gap-0"
          style={{ maxHeight: "min(80vh, 560px)" }}
        >
          <DialogHeader className="shrink-0 border-b px-6 py-4">
            <DialogTitle className="flex items-center gap-2">
              <ListFilterIcon className="h-4 w-4" />
              {t("Interception scope")}
            </DialogTitle>
            <DialogDescription className="text-xs">
              {t(
                "Only tools with interception enabled go through rule matching; all other tools pass through directly",
              )}
            </DialogDescription>
          </DialogHeader>

          <div className="flex-1 min-h-0 overflow-y-auto px-6 py-4 space-y-5">
            {scopeLoading ? (
              <p className="text-sm text-muted-foreground py-4">{t("Loading…")}</p>
            ) : (
              toolGroups.map((group, gi) => (
                <div key={group.label}>
                  {gi > 0 && <Separator className="mb-5" />}
                  <p className="text-[10px] font-semibold text-muted-foreground uppercase tracking-wider mb-2">
                    {group.label}
                  </p>
                  <div className="space-y-0.5">
                    {group.tools.map((tool) => (
                      <div key={tool.key} className="flex items-center gap-3 rounded-md px-2 py-1.5 hover:bg-muted/50">
                        <Switch
                          id={`scope-${tool.key}`}
                          checked={enabledTools.has(tool.key)}
                          onCheckedChange={(v) => toggleTool(tool.key, v)}
                        />
                        <label htmlFor={`scope-${tool.key}`} className="flex-1 min-w-0 cursor-pointer">
                          <div className="flex items-center gap-1.5">
                            <span className="font-mono text-sm">{tool.key}</span>
                            {tool.kind && tool.kind !== "builtin" && (
                              <Badge variant="outline" className="px-1 py-0 text-[10px]">
                                {tool.kind}
                              </Badge>
                            )}
                          </div>
                          {tool.description && (
                            <p className="text-[11px] text-muted-foreground line-clamp-1">{tool.description}</p>
                          )}
                        </label>
                      </div>
                    ))}
                  </div>
                </div>
              ))
            )}
          </div>

          <div className="shrink-0 border-t px-6 py-3 flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => dispatch({ type: "scopeOpenChanged", open: false })}>
              {t("Cancel")}
            </Button>
            <Button size="sm" onClick={saveScope} disabled={scopeSaving || scopeLoading}>
              {scopeSaving ? t("Saving…") : t("Save")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog
        open={historyRule !== null}
        onOpenChange={(next) => {
          if (!next && rollbackPending === null) setHistoryRule(null);
        }}
      >
        <DialogContent
          className="flex flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl"
          style={{ maxHeight: "min(80vh, 640px)" }}
        >
          <DialogHeader className="border-b px-6 py-4">
            <DialogTitle>{t("Version history")}</DialogTitle>
            <DialogDescription>{historyRule?.name}</DialogDescription>
          </DialogHeader>
          <div className="min-h-0 flex-1 space-y-3 overflow-y-auto px-6 py-4">
            <Field label={t("Rollback reason")}>
              <Input
                value={rollbackReason}
                onChange={(e) => setRollbackReason(e.target.value)}
                placeholder={t("Why are you rolling back this rule?")}
              />
            </Field>
            {historyLoading ? (
              <div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
                <Loader2Icon className="h-4 w-4 animate-spin" />
                {t("Loading…")}
              </div>
            ) : historyError ? (
              <p className="py-4 text-sm text-destructive">{historyError}</p>
            ) : historyVersions.length === 0 ? (
              <p className="py-4 text-sm text-muted-foreground">{t("No version history yet.")}</p>
            ) : (
              <div className="space-y-2">
                {historyVersions.map((version) => (
                  <div key={version.id} className="flex items-start justify-between gap-3 rounded-lg border p-3">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant="outline" className="h-5 px-1.5 text-[11px] tabular-nums">
                          v{version.version}
                        </Badge>
                        <Badge variant="secondary" className="h-5 px-1.5 text-[11px]">
                          {t(RULE_VERSION_EVENT_LABEL[version.event] ?? version.event)}
                        </Badge>
                        <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                          rev {version.policy_revision}
                        </span>
                      </div>
                      <p className="text-xs">
                        {version.actor || t("system")}
                        {version.reason ? ` · ${version.reason}` : ""}
                      </p>
                      <p className="text-[11px] text-muted-foreground">
                        {new Date(version.created_at).toLocaleString(intlLocale)}
                      </p>
                      <code
                        className="block truncate rounded bg-muted px-1.5 py-0.5 text-[11px]"
                        title={String(version.snapshot.pattern ?? "")}
                      >
                        {String(version.snapshot.pattern ?? "")}
                      </code>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={rollbackPending !== null || version.id === historyRule?.version_id}
                      onClick={() => void handleRollback(version)}
                    >
                      {rollbackPending === version.id ? (
                        <Loader2Icon className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        t("Roll back to this version")
                      )}
                    </Button>
                  </div>
                ))}
              </div>
            )}
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmDeleteDialog
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next && !deletePending) setDeleteTarget(null);
        }}
        description={
          deleteTarget
            ? t('Are you sure you want to delete interception rule "{name}"?', { name: deleteTarget.name })
            : ""
        }
        pending={deletePending}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
