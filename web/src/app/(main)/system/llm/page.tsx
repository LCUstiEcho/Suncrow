"use client";

import * as React from "react";

import {
  ArrowLeftIcon,
  BellRingIcon,
  ChevronDownIcon,
  CircleAlertIcon,
  CircleCheckIcon,
  CoinsIcon,
  Loader2Icon,
  PlugZapIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SaveIcon,
  Settings2Icon,
  StarIcon,
  Trash2Icon,
  ZapIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import {
  OPENAI_COMPATIBLE_BASE_PLACEHOLDER,
  OPENAI_COMPATIBLE_PRESET,
  openAICompatiblePresetMissingBaseURL,
  openAICompatiblePresetSelected,
} from "@/lib/openai-compatible";
import { setVisibleInterval } from "@/lib/polling";
import type { LLMCheckMode, LLMPoolMember, LLMPoolStatus, LLMProfile, LLMProviderCheck, Settings } from "@/lib/types";
import { cn } from "@/lib/utils";

import { ProviderHealth } from "./_components/provider-health";
import { ProviderIcon, ProviderPicker } from "./_components/provider-picker";
import { ProfileRetryFields, RetryPolicyPanel, ZERO_OVERRIDE } from "./_components/retry";
import { PROVIDER_PRESETS, type ProviderPreset, presetForProfile } from "./_data/providers";
import { initialLLMPageState, llmPageReducer } from "./_state/llm-page.reducer";
import {
  createProfileSheetState,
  type ProfileForm,
  type ProfileFormat,
  profileSheetReducer,
} from "./_state/profile-sheet.reducer";

// Renders a translated string, turning <b>…</b> spans into bold elements, so a sentence with emphasis stays one key.
function rich(s: string): React.ReactNode[] {
  return s.split(/<b>(.*?)<\/b>/).map((part, i) => (i % 2 === 1 ? <b key={i}>{part}</b> : part));
}

function SettingsSection({
  title,
  description,
  configured,
  open,
  onOpenChange,
  children,
}: {
  title: string;
  description: string;
  configured: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  children: React.ReactNode;
}) {
  return (
    <Collapsible open={open} onOpenChange={onOpenChange}>
      <div className="overflow-hidden rounded-lg border">
        <CollapsibleTrigger asChild>
          <button
            type="button"
            className="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-muted/30"
          >
            <span className="min-w-0 flex-1">
              <span className="flex flex-wrap items-center gap-2">
                <span className="font-medium text-sm">{title}</span>
                {configured && (
                  <Badge variant="outline" className="px-1.5 py-0 font-normal text-[10px]">
                    {t("Configured")}
                  </Badge>
                )}
              </span>
              <span className="mt-0.5 block text-muted-foreground text-xs">{description}</span>
            </span>
            <ChevronDownIcon
              className={cn("size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-180")}
            />
          </button>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <div className="grid gap-4 border-t px-4 py-4">{children}</div>
        </CollapsibleContent>
      </div>
    </Collapsible>
  );
}

// The thinking switch (thinking.type) and the thinking effort (reasoning_effort) are two [independent] fields,
// each set on its own — some APIs have no thinking field and activate thinking via the effort parameter alone, hence the decoupling.
// An empty string in storage = the field is [not sent]; Radix Select rejects an empty value, so the UI uses "none"
// as the sentinel for not sent, converted to and from "" on load and save (NONE / fromStore / toStore).
const NONE = "none";
const fromStore = (v?: string) => (v ? v : NONE);
const toStore = (v: string) => (v === NONE ? "" : v);
const THINKING_TYPES: { value: string; label: string }[] = [
  { value: NONE, label: t("Not sent (default)") },
  { value: "disabled", label: t("Disabled") },
  { value: "enabled", label: t("Enabled") },
];
// Which request field name carries the output cap (only meaningful for the openai format). NONE ↔ "" shares the same sentinel conversion.
const MAX_TOKENS_FIELDS: { value: string; label: string }[] = [
  { value: NONE, label: t("max_tokens (default)") },
  { value: "max_completion_tokens", label: "max_completion_tokens" },
];
// The other formats hard-code their field names, so the option is meaningless for them; the hint texts spell this out.
const MAX_TOKENS_FIELD_HINTS: Record<string, string> = {
  openai: t(
    "Which key carries the cap. max_tokens is the default and the vast majority of compatible gateways only accept it; OpenAI's official reasoning models (the o series / GPT-5) conversely only accept max_completion_tokens and fail outright with unsupported_parameter when they receive max_tokens.",
  ),
  anthropic: t("Only selectable for the openai format. Anthropic's field name is fixed as max_tokens."),
  "openai-responses": t(
    "Only selectable for the openai format. The Responses API's field name is fixed as max_output_tokens.",
  ),
  ollama: t("Only selectable for the openai format. Ollama's field name is fixed as max_tokens."),
};
const OLLAMA_DEFAULT_BASE_URL = "http://127.0.0.1:11434/v1";
const EFFORT_LEVELS: { value: string; label: string }[] = [
  { value: NONE, label: t("Not sent (default)") },
  { value: "low", label: "low" },
  { value: "medium", label: "medium" },
  { value: "high", label: "high" },
  { value: "xhigh", label: "xhigh" },
  { value: "max", label: "max" },
];

function cooldownText(secs: number) {
  if (secs <= 0) return "";
  if (secs < 60) return t("{n}s", { n: secs });
  return t("{n}min", { n: Math.ceil(secs / 60) });
}

// The "healthy or not" badge a profile shows on its card. A profile without a Key cannot send any request at all — say that before the breaker;
// the exception is Ollama, a keyless local server that IS callable without a key. The other states come from the pool's breaker
// records (with polling off no new records appear, so "healthy" = no known failure).
type Health = { label: string; cls: string; hint?: string };
type TestResult = { ok: boolean; text: string; detail?: string; mode: "chat" | "agent" };
function healthOf(p: LLMProfile, m: LLMPoolMember | undefined, now: number): Health {
  if (!p.api_key_hint && p.format !== "ollama") {
    return {
      label: t("No Key configured"),
      cls: "border-muted-foreground/40 text-muted-foreground",
      hint: t("No API Key set; cannot be called"),
    };
  }
  if (m?.quota_blocked) {
    const resetSecs = m.quota_reset_at
      ? Math.ceil((Date.parse(m.quota_reset_at) - now) / 1000)
      : (m.quota_reset_secs ?? 0);
    return {
      label:
        resetSecs > 0 ? t("Quota exhausted · {cooldown}", { cooldown: cooldownText(resetSecs) }) : t("Quota exhausted"),
      cls: "border-orange-500/50 text-orange-600 dark:text-orange-400",
      hint: m.quota_reason
        ? t("Waiting for quota reset: {reason}", { reason: m.quota_reason })
        : t("Waiting for quota reset"),
    };
  }
  if (m?.state === "tripped") {
    return {
      label:
        m.cooldown_secs > 0 ? t("Tripped · {cooldown}", { cooldown: cooldownText(m.cooldown_secs) }) : t("Tripped"),
      cls: "border-destructive/50 text-destructive",
      hint: m.last_error,
    };
  }
  if (m?.state === "degraded") {
    return {
      label: t("Degraded · failed {count} times", { count: m.fails }),
      cls: "border-amber-500/50 text-amber-600 dark:text-amber-400",
      hint: m.last_error,
    };
  }
  return { label: t("Healthy"), cls: "border-emerald-500/50 text-emerald-600 dark:text-emerald-400" };
}

function summarizeChecks(checks: LLMProviderCheck[]) {
  return {
    total: checks.length,
    connected: checks.filter((check) => check.connection.status === "ok").length,
    connectionErrors: checks.filter((check) => check.connection.status === "error").length,
    quotaSources: checks.filter((check) => check.quota.status === "ok").length,
    quotaErrors: checks.filter((check) => check.quota.status === "error").length,
    unsupported: checks.filter((check) => check.quota.status === "unsupported").length,
  };
}

// ─────────────────────────────────────────────────────────────────────────────
// Pool settings dialog
// ─────────────────────────────────────────────────────────────────────────────

function PoolDialog({
  open,
  onOpenChange,
  pool,
  onReload,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  pool: LLMPoolStatus | null;
  onReload: () => Promise<void>;
}) {
  const [busy, setBusy] = React.useState(false);

  // The cooldown countdown is the remaining seconds computed by the backend — fetched on a timer only while the dialog is open and some profile is unhealthy, to keep it ticking.
  React.useEffect(() => {
    if (!open || !pool?.enabled || !pool.chain.some((m) => m.state !== "ok" || m.quota_blocked)) return;
    const stopPolling = setVisibleInterval(() => void onReload(), 10_000);
    return stopPolling;
  }, [open, pool, onReload]);

  async function toggle(patch: { llm_pool_enabled?: boolean; llm_pool_bind_fallback?: boolean }) {
    if (busy) return;
    setBusy(true);
    try {
      await api.setSettings(patch);
      await onReload();
      if (patch.llm_pool_enabled !== undefined) {
        toast.success(patch.llm_pool_enabled ? t("LLM pool enabled") : t("LLM pool disabled"));
      } else {
        toast.success(t("Fallback settings updated"));
      }
    } catch (e) {
      toast.error(t("Failed to apply settings: {error}", { error: (e as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  async function recover(id?: string) {
    try {
      await api.resetLLMPool(id);
      await onReload();
      toast.success(id ? t("Profile recovered") : t("All profiles recovered"));
    } catch (e) {
      toast.error(t("Recovery failed: {error}", { error: (e as Error).message }));
    }
  }

  const enabled = pool?.enabled ?? false;
  const chain = pool?.chain ?? [];
  // Members taking part in the pool (excluding those flagged "excluded from pool"), in the exact order the backend tries them.
  const inChain = chain.filter((m) => m.active || !m.excluded);
  const tripped = chain.filter((m) => m.state === "tripped");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <DialogHeader className="border-b px-6 py-4 pr-12 text-left">
          <DialogTitle className="flex items-center gap-2 text-lg">
            <ZapIcon className="size-4" /> {t("LLM Pool · Failover")}
          </DialogTitle>
          <DialogDescription>
            {rich(
              t(
                "When enabled, an Agent <b>without a pinned model</b> automatically fails over to the next config when the current one is unusable (insufficient balance / dead Key / rate limiting / service error).",
              ),
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-6 py-4">
          <div className="flex items-center justify-between gap-4 rounded-lg border p-3">
            <div className="grid gap-0.5">
              <Label className="text-sm">{t("Enable pool")}</Label>
              <p className="text-muted-foreground text-xs">
                {t("Off by default. When off, only the active profile is ever used and a failure stays a failure.")}
              </p>
            </div>
            <Switch
              checked={enabled}
              disabled={busy}
              onCheckedChange={(v) => void toggle({ llm_pool_enabled: v })}
              aria-label={t("LLM pool toggle")}
            />
          </div>

          {enabled && (
            <>
              <div className="flex items-center justify-between gap-4 rounded-lg border p-3">
                <div className="grid gap-0.5">
                  <Label className="text-sm">{t("Also fall back when a pinned config fails")}</Label>
                  <p className="text-muted-foreground text-xs">
                    {t(
                      "Off by default: when an Agent or task pins a config, only that config is used and a failure stays a failure (no silent switch to another model). When enabled, a failing pinned config also falls back to the pool chain below.",
                    )}
                  </p>
                </div>
                <Switch
                  checked={pool?.bind_fallback ?? false}
                  disabled={busy}
                  onCheckedChange={(v) => void toggle({ llm_pool_bind_fallback: v })}
                  aria-label={t("Bound-config failure fallback toggle")}
                />
              </div>

              <Separator />

              <div className="grid gap-2">
                <div className="flex items-center justify-between">
                  <Label className="text-sm">{t("Pool order")}</Label>
                  {tripped.length > 0 && (
                    <Button size="sm" variant="ghost" onClick={() => void recover()}>
                      <RotateCcwIcon /> {t("Recover all")}
                    </Button>
                  )}
                </div>
                {inChain.length < 2 && (
                  <p className="text-muted-foreground text-xs">
                    {t(
                      "Only {count} usable profile(s) right now, so the pool has no effect — at least 2 usable profiles (API Key set, or Ollama) with pool participation are required.",
                      { count: inChain.length },
                    )}
                  </p>
                )}
                {chain.map((m) => {
                  const excluded = m.excluded && !m.active;
                  const order = excluded ? null : inChain.findIndex((x) => x.profile_id === m.profile_id) + 1;
                  return (
                    <div
                      key={m.profile_id}
                      className={cn(
                        "grid gap-1 rounded-lg border p-2.5 text-sm",
                        excluded && "opacity-55",
                        m.state === "tripped" && "border-destructive/40",
                        m.quota_blocked && "border-orange-500/40",
                      )}
                    >
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="w-5 shrink-0 text-center font-mono text-muted-foreground text-xs">
                          {order ?? "—"}
                        </span>
                        <span className="font-medium">{m.name}</span>
                        {m.active && (
                          <Badge variant="outline" className="border-amber-400/50 text-amber-500">
                            {t("Active")}
                          </Badge>
                        )}
                        {excluded && <Badge variant="outline">{t("Excluded from pool")}</Badge>}
                        <div className="ml-auto flex items-center gap-2">
                          {m.quota_blocked && (
                            <span className="text-orange-600 text-xs dark:text-orange-400">
                              {m.quota_reset_secs && m.quota_reset_secs > 0
                                ? t("Quota reset {time}", { time: cooldownText(m.quota_reset_secs) })
                                : t("Quota exhausted")}
                            </span>
                          )}
                          {m.state === "tripped" && m.cooldown_secs > 0 && (
                            <span className="text-muted-foreground text-xs">
                              {t("Cooldown {time}", { time: cooldownText(m.cooldown_secs) })}
                            </span>
                          )}
                          {m.state === "degraded" && (
                            <span className="text-muted-foreground text-xs">
                              {t("{count} consecutive failures", { count: m.fails })}
                            </span>
                          )}
                          {m.state !== "ok" && (
                            <Button
                              size="icon"
                              variant="ghost"
                              className="size-7"
                              aria-label={t("Recover now")}
                              title={t("Recover now: clears the breaker so the next call retries this profile")}
                              onClick={() => void recover(m.profile_id)}
                            >
                              <RotateCcwIcon className="size-3.5" />
                            </Button>
                          )}
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 pl-7 text-muted-foreground text-xs">
                        <code className="truncate font-mono">{m.model}</code>
                        {!m.active && <span>{t("Priority {priority}", { priority: m.priority })}</span>}
                      </div>
                      {m.last_error && (
                        <p className="truncate pl-7 font-mono text-muted-foreground text-xs" title={m.last_error}>
                          {m.last_error}
                        </p>
                      )}
                      {m.quota_blocked && m.quota_reason && (
                        <p className="truncate pl-7 text-muted-foreground text-xs">
                          {t("Skipped until quota resets: {reason}", { reason: m.quota_reason })}
                        </p>
                      )}
                    </div>
                  );
                })}
                {chain.length === 0 && (
                  <div className="rounded-lg border border-dashed p-4 text-center text-muted-foreground text-sm">
                    {t("No profiles yet")}
                  </div>
                )}
              </div>

              <div className="rounded-lg border border-dashed p-3 text-muted-foreground text-xs leading-relaxed">
                {t(
                  "The active profile is always first; the rest follow priority from high to low (set per profile). After a failure a profile enters a cooldown (60s → 5min → 30min). A fresh quota check that is explicitly exhausted also skips the profile until its reported reset time. Context-window mismatches are skipped too. Agents and tasks with a pinned model do not join the pool by default.",
                )}
              </div>
            </>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

// ─────────────────────────────────────────────────────────────────────────────
// Cost accounting & task-budget defaults
// ─────────────────────────────────────────────────────────────────────────────

function CostBudgetDialog({
  open,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: (settings: Settings) => void;
}) {
  const [currency, setCurrency] = React.useState<"CNY" | "USD" | "EUR">("EUR");
  const [tokens, setTokens] = React.useState("0");
  const [turns, setTurns] = React.useState("0");
  const [alerts, setAlerts] = React.useState(true);
  const [loading, setLoading] = React.useState(false);
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setLoading(true);
    api
      .settings()
      .then((settings) => {
        if (cancelled) return;
        const next = settings.llm_price_currency;
        setCurrency(next === "CNY" || next === "USD" || next === "EUR" ? next : "EUR");
        setTokens(String(settings.task_budget_tokens ?? 0));
        setTurns(String(settings.task_budget_turns ?? 0));
        setAlerts(settings.llm_quota_alerts_enabled !== false);
      })
      .catch((e) => {
        if (!cancelled) toast.error(t("Failed to load settings: {error}", { error: (e as Error).message }));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open]);

  async function save() {
    const budgetTokens = Number(tokens) || 0;
    const budgetTurns = Number(turns) || 0;
    if (!Number.isInteger(budgetTokens) || budgetTokens < 0 || !Number.isInteger(budgetTurns) || budgetTurns < 0) {
      toast.error(t("Budgets must be whole numbers; 0 means unlimited."));
      return;
    }
    setSaving(true);
    try {
      const settings = await api.setSettings({
        llm_price_currency: currency,
        task_budget_tokens: budgetTokens,
        task_budget_turns: budgetTurns,
        llm_quota_alerts_enabled: alerts,
      });
      onSaved(settings);
      toast.success(t("Saved"));
      onOpenChange(false);
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: (e as Error).message }));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] flex-col gap-0 overflow-hidden p-0 sm:max-w-xl">
        <DialogHeader className="border-b px-6 py-4 pr-12 text-left">
          <DialogTitle className="flex items-center gap-2 text-lg">
            <CoinsIcon className="size-4" /> {t("Cost & budgets")}
          </DialogTitle>
          <DialogDescription>
            {t(
              "Set the accounting currency for profile prices, the default per-task run budget, and background quota alerts.",
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-6 py-4">
          <div className="grid gap-2">
            <Label htmlFor="llm-price-currency">{t("Accounting currency")}</Label>
            <Select value={currency} onValueChange={(value) => setCurrency(value as typeof currency)}>
              <SelectTrigger id="llm-price-currency">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="CNY">CNY · ¥</SelectItem>
                <SelectItem value="USD">USD · $</SelectItem>
                <SelectItem value="EUR">EUR · €</SelectItem>
              </SelectContent>
            </Select>
            <p className="text-muted-foreground text-xs">
              {t(
                "Prices are labels, not converted. Changing the currency relabels existing profile prices and cost totals.",
              )}
            </p>
          </div>

          <Separator />

          <div className="grid gap-2">
            <Label>{t("Default task budget")}</Label>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-1.5">
                <Label htmlFor="task-budget-tokens" className="text-muted-foreground text-xs">
                  {t("Tokens")}
                </Label>
                <Input
                  id="task-budget-tokens"
                  type="number"
                  min={0}
                  step={1}
                  value={tokens}
                  onChange={(e) => setTokens(e.target.value)}
                />
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor="task-budget-turns" className="text-muted-foreground text-xs">
                  {t("Turns")}
                </Label>
                <Input
                  id="task-budget-turns"
                  type="number"
                  min={0}
                  step={1}
                  value={turns}
                  onChange={(e) => setTurns(e.target.value)}
                />
              </div>
            </div>
            <p className="text-muted-foreground text-xs">
              {t("0 = unlimited. A task can inherit, override, or opt out of these defaults from its detail page.")}
            </p>
          </div>

          <div className="flex items-center justify-between gap-4 rounded-lg border p-3">
            <div className="grid gap-0.5">
              <Label className="flex items-center gap-1.5 text-sm">
                <BellRingIcon className="size-3.5" /> {t("LLM quota alerts")}
              </Label>
              <p className="text-muted-foreground text-xs">
                {t(
                  "Check enabled profiles every 30 minutes. A notification channel also needs its own quota-alert switch enabled.",
                )}
              </p>
            </div>
            <Switch checked={alerts} onCheckedChange={setAlerts} aria-label={t("LLM quota alerts")} />
          </div>
        </div>

        <div className="flex justify-end gap-2 border-t px-6 py-3">
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void save()} disabled={loading || saving}>
            {saving && <Loader2Icon className="animate-spin" />}
            {t("Save")}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

// ─────────────────────────────────────────────────────────────────────────────
// Model profile dialog (create / edit share the same form)
// ─────────────────────────────────────────────────────────────────────────────

function profileFormOf(profile: LLMProfile | null): ProfileForm {
  return {
    name: profile?.name ?? "",
    format:
      profile?.format === "openai" ||
      profile?.format === "openai-responses" ||
      profile?.format === "ollama" ||
      profile?.format === "bedrock-gateway"
        ? profile.format
        : "anthropic",
    // UI-only preset, never stored: re-derived from the saved base URL when a profile reopens.
    compatPreset: openAICompatiblePresetSelected(profile?.format, profile?.base_url),
    model: profile?.model ?? "",
    baseUrl: profile?.base_url ?? "",
    proxy: profile?.proxy ?? "",
    apiKey: "",
    rps: String(profile?.rate_per_second ?? 0),
    rpm: String(profile?.rate_per_minute ?? 0),
    cw: String(profile?.context_window_k ?? 0),
    prices: {
      input: String(profile?.price_input_per_m ?? 0),
      output: String(profile?.price_output_per_m ?? 0),
      cacheRead: String(profile?.price_cache_read_per_m ?? 0),
      cacheWrite: String(profile?.price_cache_write_per_m ?? 0),
    },
    thinkingType: fromStore(profile?.thinking_type),
    effort: fromStore(profile?.reasoning_effort),
    priority: String(profile?.priority ?? 0),
    poolExclude: profile?.pool_exclude ?? false,
    streaming: profile?.streaming ?? true,
    maxTokens: String(profile?.max_tokens ?? 0),
    maxTokensField: fromStore(profile?.max_tokens_field),
    sessionHeaderKey: profile?.session_header_key ?? "",
    userAgent: profile?.user_agent ?? "",
    customHeaders: "",
    clearCustomHeaders: false,
    retry: profile?.retry ?? ZERO_OVERRIDE,
  };
}

type ProfileSettingsSection = "network" | "limits" | "routing";

const CLOSED_PROFILE_SETTINGS: Record<ProfileSettingsSection, boolean> = {
  network: false,
  limits: false,
  routing: false,
};

function ProfileDialog({
  profile,
  open,
  startCustom,
  priceCurrency,
  onOpenChange,
  onSaved,
}: {
  profile: LLMProfile | null; // null = create
  open: boolean;
  startCustom: boolean;
  priceCurrency: "CNY" | "USD" | "EUR";
  onOpenChange: (o: boolean) => void;
  onSaved: (id: string) => void;
}) {
  const isNew = !profile;
  const [step, setStep] = React.useState<"pick" | "form">("form");
  const [presetId, setPresetId] = React.useState<string | null>(null);
  const [showAdvanced, setShowAdvanced] = React.useState(false);
  const [openSections, setOpenSections] =
    React.useState<Record<ProfileSettingsSection, boolean>>(CLOSED_PROFILE_SETTINGS);
  const [testResult, setTestResult] = React.useState<TestResult | null>(null);
  const preset = React.useMemo(() => PROVIDER_PRESETS.find((p) => p.id === presetId), [presetId]);
  const [state, dispatch] = React.useReducer(profileSheetReducer, null, () =>
    createProfileSheetState(profileFormOf(null), ""),
  );
  const { form, keyHint } = state;
  const {
    name,
    format,
    compatPreset,
    model,
    baseUrl,
    proxy,
    apiKey,
    rps,
    rpm,
    cw,
    prices,
    thinkingType,
    effort,
    priority,
    poolExclude,
    streaming,
    maxTokens,
    maxTokensField,
    sessionHeaderKey,
    userAgent,
    customHeaders,
    clearCustomHeaders,
    retry,
  } = form;
  const { items: models, open: modelsOpen, query: modelQuery } = state.models;
  const testing = state.requests.test.pending;
  const saving = state.requests.save.pending;
  const loadingModels = state.requests.models.pending;
  const setField = (patch: Partial<Omit<ProfileForm, "customHeaders" | "clearCustomHeaders">>) => {
    // A test result describes the exact fields that were sent; any edit makes
    // it stale, so clear it instead of leaving an old "Connected" badge behind.
    if (
      "apiKey" in patch ||
      "model" in patch ||
      "baseUrl" in patch ||
      "format" in patch ||
      "proxy" in patch ||
      "sessionHeaderKey" in patch ||
      "userAgent" in patch
    ) {
      setTestResult(null);
    }
    dispatch({ type: "formFieldChanged", patch });
  };

  // Every time it opens, the form is re-filled from the passed-in profile (reset to defaults when creating). Closing and reopening
  // the dialog is a clean start, leaving no leftovers from the previous profile.
  React.useEffect(() => {
    if (!open) return;
    const nextForm = profileFormOf(profile);
    if (!profile && startCustom) {
      nextForm.format = "openai";
      nextForm.compatPreset = true;
    }
    dispatch({ type: "opened", form: nextForm, keyHint: profile?.api_key_hint ?? "" });
    const matched = profile ? presetForProfile(profile) : undefined;
    setPresetId(matched ? matched.id : null);
    setShowAdvanced(false);
    setOpenSections(CLOSED_PROFILE_SETTINGS);
    setTestResult(null);
    setStep(profile || startCustom ? "form" : "pick");
  }, [open, profile, startCustom]);

  function choosePreset(next: ProviderPreset | null) {
    setPresetId(next?.id ?? null);
    setShowAdvanced(false);
    setTestResult(null);
    setStep("form");
    if (!next) {
      setField({
        name: "",
        format: "openai",
        baseUrl: "",
        model: "",
        compatPreset: true,
        sessionHeaderKey: "",
        userAgent: "",
      });
      return;
    }
    setField({
      name: next.name,
      format: next.format,
      baseUrl: next.baseUrl,
      model: next.models?.[0] ?? "",
      compatPreset: false,
      sessionHeaderKey: next.sessionHeaderKey ?? "",
      userAgent: next.userAgent ?? "",
    });
  }

  let dialogTitle: string;
  if (profile) {
    dialogTitle = t("Edit: {name}", { name: profile.name });
  } else {
    dialogTitle = step === "pick" ? t("Add provider") : t("New model profile");
  }
  let dialogDescription: string;
  if (isNew && step === "pick") {
    dialogDescription = t("Choose a provider");
  } else if (isNew) {
    dialogDescription = t(
      "New profiles are not activated automatically; use 'Set as active' on its card to enable it.",
    );
  } else {
    dialogDescription = t(
      "Click save after editing; saving the active profile takes effect immediately for all agents.",
    );
  }

  const profileId = profile ? Number(profile.id) : undefined;
  const effectiveApiKey = apiKey.trim() || (isNew ? (preset?.anonymousKey ?? "") : "");
  // A fixed cloud preset is a one-screen setup: paste the key and let the
  // recommended model test itself. Custom URLs, local servers, Azure/Bedrock
  // and endpoints with a placeholder still need the full form. Editing always
  // opens the full form so saved details remain visible.
  const canQuickSetup = Boolean(
    isNew &&
      preset &&
      preset.group !== "local" &&
      preset.format !== "bedrock-gateway" &&
      preset.baseUrl.trim() &&
      !preset.baseUrl.includes("{"),
  );
  const quickSetup = canQuickSetup && !showAdvanced;
  const allSectionsOpen = Object.values(openSections).every(Boolean);
  const networkConfigured = Boolean(
    proxy.trim() || sessionHeaderKey.trim() || userAgent.trim() || profile?.custom_headers_set || clearCustomHeaders,
  );
  const limitsConfigured =
    Number(rps) !== 0 ||
    Number(rpm) !== 0 ||
    Number(cw) !== 0 ||
    Object.values(prices).some((price) => Number(price) !== 0);
  const routingConfigured =
    Number(priority) !== 0 ||
    poolExclude ||
    Number(maxTokens) !== 0 ||
    thinkingType !== NONE ||
    effort !== NONE ||
    !streaming ||
    Object.values(retry).some((rule) => rule.attempts !== 0 || rule.interval_ms !== 0);

  function toggleAllSettings() {
    if (quickSetup) {
      setShowAdvanced(true);
      setOpenSections((current) => ({ ...current, network: true }));
      return;
    }
    const next = !allSectionsOpen;
    setOpenSections({ network: next, limits: next, routing: next });
  }

  // Case-insensitive substring filter, so a provider prefix ("deepseek/") or a
  // fragment ("flash") is enough to narrow a 400-entry list.
  const filteredModels = React.useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    if (!q) return models;
    return models.filter((m) => m.toLowerCase().includes(q));
  }, [models, modelQuery]);

  async function loadModels() {
    if (loadingModels) return;
    dispatch({ type: "modelsLoadStarted" });
    try {
      const r = await api.fetchLLMModels(
        format,
        baseUrl,
        effectiveApiKey,
        proxy,
        profileId,
        sessionHeaderKey.trim(),
        userAgent.trim(),
      );
      if (r.ok && r.models && r.models.length > 0) {
        dispatch({ type: "modelsLoaded", models: r.models });
        toast.success(t("Loaded {count} models", { count: r.models.length }));
      } else {
        toast.error(t("Failed to load models: {error}", { error: r.error ?? t("no models returned") }));
      }
    } catch (e) {
      toast.error(t("Error loading models: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "models" });
    }
  }

  async function testConnection(): Promise<boolean> {
    if (testing) return false;
    if (!model.trim()) {
      toast.error(t("Please fill in a name and a model"));
      return false;
    }
    setTestResult(null);
    dispatch({ type: "request/started", key: "test" });
    try {
      // Test with the thinking parameters the profile would actually run, so a model that does not support the field fails here,
      // not when a task is already running. Pass the profile id: with the Key input left empty, the stored Key is used.
      const r = await api.testLLM(
        format,
        model,
        baseUrl,
        effectiveApiKey,
        proxy,
        toStore(thinkingType),
        toStore(effort),
        profileId,
        streaming,
        sessionHeaderKey.trim(),
        userAgent.trim(),
        customHeaders,
        // Test with the output-cap key the profile would actually send (OpenAI reasoning models reject max_tokens).
        format === "openai" ? toStore(maxTokensField) : "",
        "agent",
      );
      // Show the reply too: only when the model demonstrably called the probe
      // tool and then spoke is this the same as working inside a session.
      if (r.ok)
        toast.success(
          t("Agent ready · {latency}ms · {model}", { latency: r.latency_ms ?? "?", model: r.model ?? model }),
          {
            description: r.reply ? t("Reply: {reply}", { reply: r.reply }) : undefined,
          },
        );
      else toast.error(t("Agent test failed: {error}", { error: r.error ?? t("unknown") }));
      setTestResult({
        ok: r.ok,
        text: r.ok
          ? t("Agent tools OK · {latency}ms · {model}", { latency: r.latency_ms ?? "?", model: r.model ?? model })
          : t("Agent test failed: {error}", { error: r.error ?? t("unknown") }),
        detail: r.ok && r.reply ? t("Reply: {reply}", { reply: r.reply }) : undefined,
        mode: "agent",
      });
      return r.ok;
    } catch (e) {
      toast.error(t("Agent test error: {error}", { error: (e as Error).message }));
      setTestResult({
        ok: false,
        text: t("Agent test error: {error}", { error: (e as Error).message }),
        mode: "agent",
      });
      return false;
    } finally {
      dispatch({ type: "request/finished", key: "test" });
    }
  }

  async function testAndCreate() {
    if (testing || saving) return;
    if (await testConnection()) await save();
  }

  async function save() {
    if (!name.trim() || !model.trim()) {
      toast.error(t("Please fill in a name and a model"));
      return;
    }
    if (openAICompatiblePresetMissingBaseURL(compatPreset, baseUrl)) {
      toast.error(t("A custom endpoint needs a base URL"));
      return;
    }
    if (saving) return;
    dispatch({ type: "request/started", key: "save" });
    try {
      const { id } = await api.saveLLMProfile({
        ...(profile ? { id: Number(profile.id) } : {}),
        name: name.trim(),
        format,
        model: model.trim(),
        base_url: baseUrl.trim(),
        proxy: proxy.trim(),
        api_key: effectiveApiKey,
        rate_per_second: Number(rps) || 0,
        rate_per_minute: Number(rpm) || 0,
        context_window_k: Number(cw) || 0,
        price_input_per_m: Math.max(0, Number(prices.input) || 0),
        price_output_per_m: Math.max(0, Number(prices.output) || 0),
        price_cache_read_per_m: Math.max(0, Number(prices.cacheRead) || 0),
        price_cache_write_per_m: Math.max(0, Number(prices.cacheWrite) || 0),
        thinking_type: toStore(thinkingType),
        reasoning_effort: toStore(effort),
        priority: Number(priority) || 0,
        pool_exclude: poolExclude,
        streaming,
        max_tokens: Math.max(0, Number(maxTokens) || 0),
        // The field-name switch only matters for openai (Chat Completions); every other format falls back to the default,
        // and the backend re-applies the same normalization; this just keeps the UI from sending contradictory values.
        max_tokens_field: format === "openai" ? toStore(maxTokensField) : "",
        session_header_key: sessionHeaderKey.trim(),
        user_agent: userAgent.trim(),
        custom_headers: format === "bedrock-gateway" ? customHeaders : "",
        clear_custom_headers: clearCustomHeaders,
        retry,
      });
      if (isNew)
        toast.success(t('Created: {name} (use "Set as active" on its card to enable it)', { name: name.trim() }));
      else
        toast.success(
          profile?.is_default ? t("Saved; the active profile takes effect immediately, no restart needed") : t("Saved"),
        );
      onSaved(String(id));
      onOpenChange(false);
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "save" });
    }
  }

  let keyPlaceholder = preset?.keyHint ?? "sk-…";
  let keyLabel = "API Key";
  let basePlaceholder = "https://api.openai.com/v1";
  if (format === "ollama") {
    keyPlaceholder = t("optional — local servers can run without a key");
    keyLabel = t("API Key (optional for local servers)");
    basePlaceholder = OLLAMA_DEFAULT_BASE_URL;
  } else if (format === "bedrock-gateway") {
    keyLabel = "Bearer token";
    basePlaceholder = "https://gateway.example.com/bedrock";
    if (keyHint) keyPlaceholder = t("Set ({hint}); leave empty to keep it", { hint: keyHint });
  } else if (keyHint) {
    keyPlaceholder = t("Set ({hint}); leave empty to keep it", { hint: keyHint });
  }
  if (preset?.keyOptional && format !== "ollama") {
    keyPlaceholder = t("optional for free models");
  }
  if (compatPreset) {
    // Shape only — no vendor host is prefilled, and an empty field still saves
    // as an empty base URL.
    basePlaceholder = OPENAI_COMPATIBLE_BASE_PLACEHOLDER;
  }
  let quickActionLabel = t("Test agent & add");
  if (testing) quickActionLabel = t("Testing…");
  else if (saving) quickActionLabel = t("Saving…");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100%-2rem)] flex-col gap-0 overflow-hidden p-0 sm:max-w-3xl">
        <DialogHeader className="border-b px-6 py-4 pr-12 text-left">
          <DialogTitle className="flex items-center gap-2 text-lg">
            {dialogTitle}
            {profile?.is_default && (
              <Badge variant="outline" className="border-amber-400/50 text-amber-500">
                {t("Active")}
              </Badge>
            )}
            {!(isNew && step === "pick") && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                className="ml-auto"
                onClick={toggleAllSettings}
                title={t("Custom settings")}
              >
                <Settings2Icon />
                <span className="hidden sm:inline">{t("Custom settings")}</span>
              </Button>
            )}
          </DialogTitle>
          <DialogDescription>{dialogDescription}</DialogDescription>
        </DialogHeader>

        {isNew && step === "pick" ? (
          <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-6 py-4">
            <ProviderPicker onPick={choosePreset} />
          </div>
        ) : (
          <>
            <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-6 py-4">
              {isNew && (
                <div className="flex items-center gap-3 rounded-lg border bg-muted/20 p-3">
                  <ProviderIcon preset={preset} className="size-9" />
                  <div className="min-w-0">
                    <div className="font-medium text-sm">{preset?.name ?? t("Custom")}</div>
                    <div className="truncate font-mono text-muted-foreground text-xs">
                      {baseUrl || OPENAI_COMPATIBLE_BASE_PLACEHOLDER}
                    </div>
                  </div>
                  <Button variant="ghost" size="sm" className="ml-auto" onClick={() => setStep("pick")}>
                    {t("Change provider")}
                  </Button>
                </div>
              )}
              {quickSetup ? (
                <div className="grid gap-5">
                  {preset?.hint && (
                    <p className="rounded-lg border bg-muted/20 px-3 py-2 text-muted-foreground text-xs">
                      {t(preset.hint)}
                    </p>
                  )}
                  <div className="grid gap-2">
                    <div className="flex items-center justify-between gap-3">
                      <Label htmlFor="p-api-key-quick">{keyLabel}</Label>
                      {preset?.keysUrl && (
                        <a
                          href={preset.keysUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="text-muted-foreground text-xs underline underline-offset-4 hover:text-foreground"
                        >
                          {t("Get API key")}
                        </a>
                      )}
                    </div>
                    <Input
                      id="p-api-key-quick"
                      type="password"
                      placeholder={keyPlaceholder}
                      value={apiKey}
                      onChange={(e) => setField({ apiKey: e.target.value })}
                      autoComplete="new-password"
                      spellCheck={false}
                      data-1p-ignore="true"
                      data-lpignore="true"
                      onKeyDown={(e) => {
                        if (e.key === "Enter") void testAndCreate();
                      }}
                    />
                    {preset?.keyHint && <p className="font-mono text-muted-foreground text-xs">{preset.keyHint}</p>}
                  </div>
                  {/* Presets with a recommended model keep the screen key-only,
                  but still show which model will be tested. Changing it opens
                  the full form instead of exposing every parameter here. */}
                  {preset?.models?.length ? (
                    <div className="flex items-center justify-between gap-3 rounded-lg border bg-muted/20 px-3 py-2">
                      <div className="min-w-0">
                        <div className="text-muted-foreground text-xs">{t("Model")}</div>
                        <div className="truncate font-mono text-xs">{model}</div>
                      </div>
                      <Button type="button" variant="ghost" size="sm" onClick={() => setShowAdvanced(true)}>
                        {t("Change")}
                      </Button>
                    </div>
                  ) : (
                    <div className="grid gap-2">
                      <Label htmlFor="p-model-quick">{t("Model")}</Label>
                      <Input
                        id="p-model-quick"
                        className="font-mono"
                        placeholder={format === "ollama" ? "llama3.2" : "model-id"}
                        value={model}
                        onChange={(e) => setField({ model: e.target.value })}
                      />
                    </div>
                  )}
                  <div className="flex justify-end">
                    <Button type="button" variant="ghost" size="sm" onClick={() => setShowAdvanced(true)}>
                      <Settings2Icon /> {t("Advanced settings")}
                    </Button>
                  </div>
                </div>
              ) : (
                <>
                  {canQuickSetup && (
                    <div className="flex justify-end">
                      <Button type="button" variant="ghost" size="sm" onClick={() => setShowAdvanced(false)}>
                        <ArrowLeftIcon /> {t("Back")}
                      </Button>
                    </div>
                  )}
                  <div className="grid gap-4 sm:grid-cols-2">
                    <div className="grid gap-2">
                      <Label htmlFor="p-name">{t("Name")}</Label>
                      <Input
                        id="p-name"
                        placeholder={t("e.g. OpenAI production")}
                        value={name}
                        onChange={(e) => setField({ name: e.target.value })}
                      />
                    </div>
                    <div className="grid gap-2">
                      <Label>{t("Format")}</Label>
                      <Select
                        value={compatPreset ? OPENAI_COMPATIBLE_PRESET : format}
                        onValueChange={(v) => {
                          // The preset is not a wire format: it selects openai and is
                          // remembered only for the placeholder and the hint below.
                          const preset = v === OPENAI_COMPATIBLE_PRESET;
                          setField({ compatPreset: preset, format: preset ? "openai" : (v as ProfileFormat) });
                        }}
                      >
                        <SelectTrigger>
                          <SelectValue placeholder={t("Select a format")} />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="anthropic">Anthropic</SelectItem>
                          <SelectItem value="openai">OpenAI (Chat Completions)</SelectItem>
                          <SelectItem value="openai-responses">OpenAI (Responses API)</SelectItem>
                          <SelectItem value={OPENAI_COMPATIBLE_PRESET}>Custom OpenAI-compatible</SelectItem>
                          <SelectItem value="ollama">{t("Ollama (local, no key needed)")}</SelectItem>
                          <SelectItem value="bedrock-gateway">Bedrock gateway</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                  </div>

                  <div className="grid gap-2">
                    <Label htmlFor="p-model">{t("Model")}</Label>
                    <div className="flex gap-2">
                      <Input
                        id="p-model"
                        className="font-mono"
                        placeholder={format === "ollama" ? "llama3.2" : "claude-opus-4-8"}
                        value={model}
                        onChange={(e) => setField({ model: e.target.value })}
                      />
                      {/* modal: this Popover's content is portaled to <body>, outside the Dialog's scroll lock,
                  so without modal the list renders but cannot scroll. modal lets it hold the topmost scroll lock itself. */}
                      <Popover
                        open={modelsOpen}
                        onOpenChange={(o) => dispatch({ type: "modelsOpenChanged", open: o })}
                        modal
                      >
                        <PopoverTrigger asChild>
                          <Button
                            type="button"
                            variant="outline"
                            size="icon"
                            className="shrink-0"
                            disabled={loadingModels || format === "bedrock-gateway"}
                            onClick={loadModels}
                            title={t("Load available models from the API")}
                          >
                            {loadingModels ? <Loader2Icon className="animate-spin" /> : <RefreshCwIcon />}
                          </Button>
                        </PopoverTrigger>
                        {models.length > 0 && (
                          <PopoverContent className="w-80 gap-0 p-0" align="end">
                            <div className="border-b p-1">
                              <Input
                                autoFocus
                                className="h-8 border-0 shadow-none focus-visible:ring-0 dark:bg-transparent"
                                placeholder={t("Search {count} models…", { count: models.length })}
                                value={modelQuery}
                                onChange={(e) => dispatch({ type: "modelQueryChanged", query: e.target.value })}
                                spellCheck={false}
                                aria-label={t("Search models")}
                              />
                            </div>
                            <div className="max-h-64 overflow-y-auto overscroll-contain p-1">
                              {filteredModels.length === 0 ? (
                                <p className="px-2 py-6 text-center text-muted-foreground text-xs">
                                  {t("No model matches “{query}”", { query: modelQuery.trim() })}
                                </p>
                              ) : (
                                filteredModels.map((m) => (
                                  <button
                                    key={m}
                                    type="button"
                                    className="w-full shrink-0 rounded-md px-2 py-1.5 text-left font-mono text-xs hover:bg-accent hover:text-accent-foreground"
                                    onClick={() => dispatch({ type: "modelPicked", model: m })}
                                  >
                                    {m}
                                  </button>
                                ))
                              )}
                            </div>
                          </PopoverContent>
                        )}
                      </Popover>
                    </div>
                    {preset?.models && preset.models.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="mr-1 text-muted-foreground text-xs">{t("Suggested models")}</span>
                        {preset.models.slice(0, 6).map((m) => (
                          <button
                            key={m}
                            type="button"
                            onClick={() => setField({ model: m })}
                            className={cn(
                              "rounded-md border px-2 py-1 font-mono text-xs transition-colors hover:border-foreground/30 hover:bg-accent/40",
                              model === m && "border-foreground/30 bg-accent/40",
                            )}
                          >
                            {m}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>

                  <div className="grid gap-2">
                    <Label htmlFor="p-base-url">
                      {format === "bedrock-gateway" ? "Gateway base URL (required)" : t("Base URL (optional)")}
                    </Label>
                    <Input
                      id="p-base-url"
                      className="font-mono"
                      placeholder={basePlaceholder}
                      value={baseUrl}
                      onChange={(e) => setField({ baseUrl: e.target.value })}
                    />
                    {compatPreset && (
                      <p className="text-muted-foreground text-xs">
                        End the base URL at <code className="font-mono">/v1</code> — the provider appends{" "}
                        <code className="font-mono">/chat/completions</code> itself. A full endpoint URL is accepted and
                        trimmed. Left empty, this profile uses OpenAI&apos;s public endpoint rather than your own.
                      </p>
                    )}
                  </div>

                  <div className="grid gap-2">
                    <Label htmlFor="p-api-key">{keyLabel}</Label>
                    <Input
                      id="p-api-key"
                      type="password"
                      placeholder={keyPlaceholder}
                      value={apiKey}
                      onChange={(e) => setField({ apiKey: e.target.value })}
                      // A masked field with no autocomplete hint looks like this site's
                      // login password: password managers fill it and Save persists the
                      // wrong secret over the stored key. new-password keeps them out.
                      autoComplete="new-password"
                      spellCheck={false}
                      data-1p-ignore="true"
                      data-lpignore="true"
                    />
                  </div>

                  <SettingsSection
                    title={t("Network & headers")}
                    description={t("Proxy, session header, User-Agent and gateway headers")}
                    configured={networkConfigured}
                    open={openSections.network}
                    onOpenChange={(open) => setOpenSections((current) => ({ ...current, network: open }))}
                  >
                    {format === "bedrock-gateway" && (
                      <div className="grid gap-2">
                        <Label htmlFor="p-custom-headers">Custom gateway headers (optional)</Label>
                        <textarea
                          id="p-custom-headers"
                          className="min-h-20 w-full rounded-md border bg-background px-3 py-2 font-mono text-sm"
                          placeholder="X-Example-Route: demo"
                          value={customHeaders}
                          onChange={(e) => dispatch({ type: "customHeadersChanged", customHeaders: e.target.value })}
                          spellCheck={false}
                        />
                        <p className="text-muted-foreground text-xs">
                          One Name: Value per line. Values are encrypted and cannot be viewed after saving. Leave blank
                          to keep saved headers.
                        </p>
                        {profile?.custom_headers_set && (
                          <label className="flex items-center gap-2 text-sm">
                            <input
                              type="checkbox"
                              checked={clearCustomHeaders}
                              onChange={(e) => dispatch({ type: "clearCustomHeadersChanged", clear: e.target.checked })}
                            />
                            Clear saved custom headers
                          </label>
                        )}
                      </div>
                    )}

                    <div className="grid gap-2">
                      <Label htmlFor="p-proxy">{t("Proxy (optional)")}</Label>
                      <Input
                        id="p-proxy"
                        className="font-mono"
                        placeholder="socks5://user:pass@127.0.0.1:1080 · http://127.0.0.1:8080"
                        value={proxy}
                        onChange={(e) => setField({ proxy: e.target.value })}
                      />
                      <p className="text-muted-foreground text-xs">
                        {t(
                          "Only outbound LLM requests go through this proxy; http/https/socks5 are supported, optionally with credentials (e.g. socks5://user:pass@host:port — URL-encode the password if it contains special characters). Leave empty for no proxy (direct connection).",
                        )}
                      </p>
                    </div>

                    <div className="grid gap-2">
                      <Label htmlFor="p-session-header">{t("Custom session header (optional)")}</Label>
                      <Input
                        id="p-session-header"
                        className="font-mono"
                        placeholder={t("e.g. x-session-id (empty = not sent)")}
                        value={sessionHeaderKey}
                        onChange={(e) => setField({ sessionHeaderKey: e.target.value })}
                      />
                      <p className="text-muted-foreground text-xs">
                        {rich(
                          t(
                            "Once a header name is set, every request carries this HTTP header, with the value filled in automatically as the <b>current session's session id</b> (chat sessions like conv-12, workers like exp3-worker-i87). Meant for gateways that do prompt caching / sticky routing on a session-id header; stable across turns of one session, distinct across sessions. Leave empty to not send it.",
                          ),
                        )}
                      </p>
                    </div>

                    <div className="grid gap-2">
                      <Label htmlFor="p-user-agent">{t("Custom User-Agent (optional)")}</Label>
                      <Input
                        id="p-user-agent"
                        className="font-mono"
                        placeholder={t("e.g. my-app/1.0 (empty = default UA)")}
                        value={userAgent}
                        onChange={(e) => setField({ userAgent: e.target.value })}
                      />
                      <p className="text-muted-foreground text-xs">
                        {rich(
                          t(
                            "Overrides the <b>User-Agent</b> header on every outbound LLM request. Useful for gateways that route or allow-list by User-Agent. Leave empty to keep the default User-Agent unchanged.",
                          ),
                        )}
                      </p>
                    </div>
                  </SettingsSection>

                  <SettingsSection
                    title={t("Limits & pricing")}
                    description={t("Rate limits, context window and optional token pricing")}
                    configured={limitsConfigured}
                    open={openSections.limits}
                    onOpenChange={(open) => setOpenSections((current) => ({ ...current, limits: open }))}
                  >
                    <div className="grid gap-4 sm:grid-cols-3">
                      <div className="grid gap-2">
                        <Label htmlFor="p-rps">{t("Rate limit per second")}</Label>
                        <Input
                          id="p-rps"
                          type="number"
                          min={0}
                          value={rps}
                          onChange={(e) => setField({ rps: e.target.value })}
                        />
                      </div>
                      <div className="grid gap-2">
                        <Label htmlFor="p-rpm">{t("Rate limit per minute")}</Label>
                        <Input
                          id="p-rpm"
                          type="number"
                          min={0}
                          value={rpm}
                          onChange={(e) => setField({ rpm: e.target.value })}
                        />
                      </div>
                      <div className="grid gap-2">
                        <Label htmlFor="p-cw">{t("Context window (K)")}</Label>
                        <Input
                          id="p-cw"
                          type="number"
                          min={0}
                          max={1000}
                          value={cw}
                          onChange={(e) => setField({ cw: e.target.value })}
                          placeholder="200"
                        />
                      </div>
                    </div>
                    <p className="-mt-2 text-muted-foreground text-xs">
                      {t(
                        "Rate limits of 0 mean unlimited, shared across all agents. The context window is in K (thousand tokens); 0 = the 200K default, capped at 1000 (i.e. 1M). Setting it too high keeps compression from ever triggering.",
                      )}
                    </p>

                    <div className="grid gap-4 sm:grid-cols-4">
                      {(
                        [
                          ["input", t("Input price")],
                          ["output", t("Output price")],
                          ["cacheRead", t("Cache read price")],
                          ["cacheWrite", t("Cache write price")],
                        ] as const
                      ).map(([key, label]) => (
                        <div key={key} className="grid gap-2">
                          <Label htmlFor={`p-price-${key}`}>{label}</Label>
                          <Input
                            id={`p-price-${key}`}
                            type="number"
                            min={0}
                            step="any"
                            value={prices[key]}
                            onChange={(e) => setField({ prices: { ...prices, [key]: e.target.value } })}
                          />
                        </div>
                      ))}
                    </div>
                    <p className="-mt-2 text-muted-foreground text-xs">
                      {t(
                        "Optional. {currency} per 1M tokens, used to compute the cost of this profile's token usage. 0 = not priced.",
                        { currency: priceCurrency },
                      )}
                    </p>
                  </SettingsSection>

                  <SettingsSection
                    title={t("Routing & model behavior")}
                    description={t("Pool priority, exclusions, streaming, output cap, thinking and retries")}
                    configured={routingConfigured}
                    open={openSections.routing}
                    onOpenChange={(open) => setOpenSections((current) => ({ ...current, routing: open }))}
                  >
                    <div className="grid gap-3 rounded-lg border p-3">
                      <div className="flex items-center justify-between gap-4">
                        <div className="grid gap-0.5">
                          <Label htmlFor="p-priority" className="text-sm">
                            {t("Pool priority")}
                          </Label>
                          <p className="text-muted-foreground text-xs">
                            {t(
                              "Higher numbers are picked first; the active profile is always first regardless of this value. Profiles with equal priority take turns leading, spreading quota naturally.",
                            )}
                          </p>
                        </div>
                        <Input
                          id="p-priority"
                          type="number"
                          className="w-24 shrink-0"
                          value={priority}
                          onChange={(e) => setField({ priority: e.target.value })}
                        />
                      </div>
                      <div className="flex items-center justify-between gap-4 border-t pt-3">
                        <div className="grid gap-0.5">
                          <Label className="text-sm">{t("Excluded from pool")}</Label>
                          <p className="text-muted-foreground text-xs">
                            {t(
                              "When enabled, this profile is never used as a failover target (Agents / tasks can still pin it explicitly). Suited to expensive profiles reserved for one specific Agent that should not be burned through by other agents' failures.",
                            )}
                          </p>
                        </div>
                        <Switch
                          checked={poolExclude}
                          onCheckedChange={(v) => setField({ poolExclude: v })}
                          aria-label={t("Excluded from pool")}
                        />
                      </div>
                      <div className="flex items-center justify-between gap-4 border-t pt-3">
                        <div className="grid gap-0.5">
                          <Label className="text-sm">{t("Streaming output")}</Label>
                          <p className="text-muted-foreground text-xs">
                            {t(
                              "On (default) streams over SSE, with live in-flight progress and real-time token counting. Off uses true non-streaming (stream:false, returning the full response in one shot) — a way around gateways with broken SSE implementations (empty frames / dropped thinking-field frames), at the cost of losing live in-flight progress.",
                            )}
                          </p>
                        </div>
                        <Switch
                          checked={streaming}
                          onCheckedChange={(v) => setField({ streaming: v })}
                          aria-label={t("Streaming output")}
                        />
                      </div>
                    </div>

                    <div className="grid gap-3 rounded-lg border p-3">
                      <div className="flex items-center justify-between gap-4">
                        <div className="grid gap-0.5">
                          <Label htmlFor="p-max-tokens" className="text-sm">
                            {t("Output cap · max tokens")}
                          </Label>
                          <p className="text-muted-foreground text-xs">
                            {t(
                              'How many tokens a single reply may generate at most; sent with every request. 0 (default) = the field is not sent, leaving it to the server default. This is not the same thing as the "context window" above: that is the model\'s total capacity, used only locally to compute the compression threshold. Set it too low and a reasoning model gets truncated mid-thinking, unable to emit even a one-word answer.',
                            )}
                          </p>
                        </div>
                        <Input
                          id="p-max-tokens"
                          type="number"
                          min={0}
                          className="w-28 shrink-0"
                          value={maxTokens}
                          onChange={(e) => setField({ maxTokens: e.target.value })}
                          placeholder="0"
                        />
                      </div>
                      <div className="flex items-center justify-between gap-4 border-t pt-3">
                        <div className="grid gap-0.5">
                          <Label className="text-sm">{t("Cap field name")}</Label>
                          <p className="text-muted-foreground text-xs">{MAX_TOKENS_FIELD_HINTS[format]}</p>
                        </div>
                        <Select
                          value={format === "openai" ? maxTokensField : NONE}
                          onValueChange={(v) => setField({ maxTokensField: v })}
                          disabled={format !== "openai"}
                        >
                          <SelectTrigger className="w-56 shrink-0">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {MAX_TOKENS_FIELDS.map((o) => (
                              <SelectItem key={o.value} value={o.value}>
                                {o.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    </div>

                    <div className="grid gap-3 rounded-lg border p-3">
                      <div className="flex items-center justify-between gap-4">
                        <div className="grid gap-0.5">
                          <Label className="text-sm">{t("Thinking switch · thinking.type")}</Label>
                          <p className="text-muted-foreground text-xs">
                            {t(
                              "Controls whether the thinking field is sent. Not sent = the field is omitted (compatible with models like MiniMax that lack support); Disabled = send disabled; Enabled = send enabled. Independent of the effort below.",
                            )}
                          </p>
                        </div>
                        <Select value={thinkingType} onValueChange={(v) => setField({ thinkingType: v })}>
                          <SelectTrigger className="w-32 shrink-0">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {THINKING_TYPES.map((o) => (
                              <SelectItem key={o.value} value={o.value}>
                                {o.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                      <div className="flex items-center justify-between gap-4 border-t pt-3">
                        <div className="grid gap-0.5">
                          <Label className="text-sm">{t("Thinking effort · reasoning_effort")}</Label>
                          <p className="text-muted-foreground text-xs">
                            {t(
                              "A separate effort knob (OpenAI reasoning_effort / Anthropic output_config.effort). Some APIs have no thinking field and activate thinking via effort alone, so it can be set on its own without sending the thinking switch.",
                            )}
                          </p>
                        </div>
                        <Select value={effort} onValueChange={(v) => setField({ effort: v })}>
                          <SelectTrigger className="w-32 shrink-0">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {EFFORT_LEVELS.map((o) => (
                              <SelectItem key={o.value} value={o.value}>
                                {o.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    </div>

                    <ProfileRetryFields value={retry} onChange={(r) => setField({ retry: r })} />
                  </SettingsSection>
                </>
              )}

              {testResult && (
                <div
                  className={cn(
                    "rounded-lg border px-3 py-2",
                    testResult.ok ? "border-emerald-500/40 bg-emerald-500/5" : "border-destructive/40 bg-destructive/5",
                  )}
                >
                  <div className="flex items-start gap-2">
                    {testResult.ok ? (
                      <CircleCheckIcon className="mt-0.5 size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                    ) : (
                      <CircleAlertIcon className="mt-0.5 size-4 shrink-0 text-destructive" />
                    )}
                    <div className="min-w-0 flex-1">
                      <p className="font-medium text-sm">{testResult.text}</p>
                      {testResult.detail && (
                        <pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap break-words font-mono text-muted-foreground text-xs">
                          {testResult.detail}
                        </pre>
                      )}
                    </div>
                  </div>
                </div>
              )}
            </div>

            <div className="flex gap-2 border-t px-6 py-3">
              {quickSetup ? (
                <Button onClick={testAndCreate} disabled={testing || saving} className="flex-1">
                  {testing || saving ? <Loader2Icon className="animate-spin" /> : <PlugZapIcon />}
                  {quickActionLabel}
                </Button>
              ) : (
                <>
                  <Button variant="outline" onClick={() => void testConnection()} disabled={testing}>
                    {testing ? <Loader2Icon className="animate-spin" /> : <PlugZapIcon />}
                    {testing ? t("Testing…") : t("Test agent")}
                  </Button>
                  <Button onClick={save} disabled={saving} className="flex-1">
                    {saving && <Loader2Icon className="animate-spin" />}
                    {!saving && (isNew ? <PlusIcon /> : <SaveIcon />)}
                    {isNew ? t("Create") : t("Save")}
                  </Button>
                </>
              )}
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

// ─────────────────────────────────────────────────────────────────────────────

export default function LLMPage() {
  const [tab, setTab] = useQueryState("tab", "profiles", ["profiles", "retry"]);
  const [state, dispatch] = React.useReducer(llmPageReducer, initialLLMPageState);
  const { profiles, pool, checks } = state.data;
  const { poolOpen } = state;
  const [now, setNow] = React.useState(() => Date.now());
  const [checkingIds, setCheckingIds] = React.useState<Record<string, LLMCheckMode>>({});
  const [batch, setBatch] = React.useState<{ mode: LLMCheckMode; done: number; total: number } | null>(null);
  const [createMode, setCreateMode] = React.useState<"pick" | "custom">("pick");
  const [costOpen, setCostOpen] = React.useState(false);
  const [settings, setSettings] = React.useState<Settings | null>(null);
  const pendingRef = React.useRef(new Set<string>());
  const batchBusyRef = React.useRef(false);
  // The dialog's open flag and its content are stored separately. editing = null means create.
  const { open: editOpen, profile: editing } = state.editor;
  const openEditor = React.useCallback((p: LLMProfile | null, mode: "pick" | "custom" = "pick") => {
    setCreateMode(mode);
    dispatch({ type: "editorOpened", profile: p });
  }, []);
  const setEditOpen = React.useCallback((open: boolean) => dispatch({ type: "editorOpenChanged", open }), []);
  const setPoolOpen = React.useCallback((open: boolean) => dispatch({ type: "poolOpenChanged", open }), []);

  const loadPool = React.useCallback(async () => {
    try {
      dispatch({ type: "poolLoaded", pool: await api.llmPool() });
    } catch {
      /* ignore */
    }
  }, []);

  const load = React.useCallback(async () => {
    try {
      dispatch({ type: "profilesLoaded", profiles: await api.llmProfiles() });
    } catch {
      /* ignore */
    }
    try {
      dispatch({ type: "checksLoaded", checks: await api.llmChecks() });
    } catch {
      /* ignore: older databases without the checks table still load profiles */
    }
    await loadPool();
  }, [loadPool]);

  React.useEffect(() => {
    void load();
  }, [load]);

  React.useEffect(() => {
    api
      .settings()
      .then(setSettings)
      .catch(() => undefined);
  }, []);

  React.useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 60_000);
    return () => window.clearInterval(timer);
  }, []);

  // The health badge on each card reads pool state by profile id.
  const health = React.useMemo(() => {
    const m = new Map<string, LLMPoolMember>();
    for (const c of pool?.chain ?? []) m.set(c.profile_id, c);
    return m;
  }, [pool]);

  const checkByProfile = React.useMemo(() => {
    const m = new Map<string, LLMProviderCheck>();
    for (const check of checks) m.set(check.profile_id, check);
    return m;
  }, [checks]);

  const runCheck = React.useCallback(
    async (
      id: string,
      mode: LLMCheckMode,
      notifyError: boolean,
      refreshPool = true,
    ): Promise<LLMProviderCheck | null> => {
      if (pendingRef.current.has(id)) return null;
      pendingRef.current.add(id);
      setCheckingIds((current) => ({ ...current, [id]: mode }));
      try {
        const result = await api.runLLMChecks([id], mode);
        if (result.length > 0) {
          dispatch({ type: "checksMerged", checks: result });
        }
        if (refreshPool && (mode === "both" || mode === "quota")) {
          await loadPool();
        }
        return result[0] ?? null;
      } catch (e) {
        if (notifyError) {
          toast.error(t("Provider check failed: {error}", { error: (e as Error).message }));
        }
        return null;
      } finally {
        pendingRef.current.delete(id);
        setCheckingIds((current) => {
          const next = { ...current };
          delete next[id];
          return next;
        });
      }
    },
    [loadPool],
  );

  const runBatch = React.useCallback(
    async (ids: string[] | undefined, mode: LLMCheckMode, notify: boolean) => {
      if (batchBusyRef.current) return;
      const targets = (ids ?? profiles.map((profile) => profile.id)).filter(Boolean);
      if (targets.length === 0) return;
      batchBusyRef.current = true;
      setBatch({ mode, done: 0, total: targets.length });
      const results: LLMProviderCheck[] = [];
      let cursor = 0;
      const worker = async () => {
        for (let index = cursor++; index < targets.length; index = cursor++) {
          const result = await runCheck(targets[index], mode, false, false);
          if (result) results.push(result);
          setBatch((current) => (current ? { ...current, done: Math.min(current.total, current.done + 1) } : current));
        }
      };
      try {
        await Promise.all(Array.from({ length: Math.min(3, targets.length) }, worker));
        if (mode === "both" || mode === "quota") await loadPool();
        if (notify) {
          const summary = summarizeChecks(results);
          let title = t("Provider checks complete");
          if (mode === "connection") title = t("Connection check complete");
          else if (mode === "quota") title = t("Quota refresh complete");
          toast.success(title, {
            description: t(
              "{connected}/{total} connected · {connectionErrors} connection errors · {quotaSources} quota sources · {quotaErrors} quota errors · {unsupported} unavailable",
              summary,
            ),
          });
        }
      } catch (e) {
        if (notify) toast.error(t("Provider check failed: {error}", { error: (e as Error).message }));
      } finally {
        batchBusyRef.current = false;
        setBatch(null);
      }
    },
    [loadPool, profiles, runCheck],
  );

  // Visible-tab refresh keeps balances and rolling quota windows current without
  // spending completion tokens from a hidden page. Connection and tool tests are
  // manual (or run once after saving), never on this timer.
  React.useEffect(() => {
    if (profiles.length === 0) return;
    return setVisibleInterval(() => void runBatch(undefined, "quota", false), 5 * 60_000);
  }, [profiles.length, runBatch]);

  // Breaker cooldowns and quota reset countdowns are cheap local state; refresh
  // them without sending any provider request.
  React.useEffect(() => {
    return setVisibleInterval(() => void loadPool(), 30_000);
  }, [loadPool]);

  async function activate(id: string, name: string) {
    try {
      await api.activateLLMProfile(id);
      toast.success(t("Activated: {name}", { name }));
      await load();
    } catch (e) {
      toast.error(t("Activation failed: {error}", { error: (e as Error).message }));
    }
  }

  async function remove(p: LLMProfile) {
    if (p.is_default) {
      toast.error(t("Cannot delete the active profile"));
      return;
    }
    try {
      await api.deleteLLMProfile(p.id);
      toast.success(t("Deleted: {name}", { name: p.name }));
      await load();
    } catch (e) {
      toast.error(t("Delete failed: {error}", { error: (e as Error).message }));
    }
  }

  const poolOn = pool?.enabled ?? false;

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="font-semibold text-xl tracking-tight">LLM</h1>
          <p className="text-muted-foreground text-sm">
            {t(
              "Format / model / rate-limit settings shared by all agents. Click a card to edit it; the starred card is the active profile.",
            )}
          </p>
        </div>
        <div className="flex flex-col items-end gap-1.5">
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={profiles.length === 0 || batch !== null}
              onClick={() => void runBatch(undefined, "connection", true)}
            >
              {batch?.mode === "connection" ? <Loader2Icon className="animate-spin" /> : <CircleCheckIcon />}
              {t("Check all connections")}
              {batch?.mode === "connection" && (
                <span className="font-mono text-[11px]">
                  {batch.done}/{batch.total}
                </span>
              )}
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={profiles.length === 0 || batch !== null}
              onClick={() => void runBatch(undefined, "quota", true)}
            >
              {batch?.mode === "quota" ? <Loader2Icon className="animate-spin" /> : <RefreshCwIcon />}
              {t("Refresh all quotas")}
              {batch?.mode === "quota" && (
                <span className="font-mono text-[11px]">
                  {batch.done}/{batch.total}
                </span>
              )}
            </Button>
            <Button size="sm" variant="outline" onClick={() => setPoolOpen(true)}>
              <ZapIcon /> {t("Pool settings")}
              {poolOn && (
                <Badge variant="outline" className="ml-1 border-emerald-500/50 text-emerald-600 dark:text-emerald-400">
                  {t("On")}
                </Badge>
              )}
            </Button>
            <Button size="sm" variant="outline" onClick={() => setCostOpen(true)}>
              <CoinsIcon /> {t("Cost & budgets")}
            </Button>
            <Button size="sm" variant="outline" onClick={() => openEditor(null, "custom")}>
              <Settings2Icon /> {t("Custom setup")}
            </Button>
            <Button size="sm" variant="outline" onClick={() => openEditor(null)}>
              <PlusIcon /> {t("Create")}
            </Button>
          </div>
          <span className="text-[11px] text-muted-foreground">
            {t("Quotas auto-refresh every 5 minutes while this page is visible; chat and tool tests are manual")}
          </span>
        </div>
      </div>

      <Tabs value={tab} onValueChange={setTab} className="flex-1">
        <TabsList>
          <TabsTrigger value="profiles">{t("Model profiles")}</TabsTrigger>
          <TabsTrigger value="retry">{t("Retry & backoff")}</TabsTrigger>
        </TabsList>

        <TabsContent value="profiles" className="mt-4">
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
            {profiles.map((p) => {
              const h = healthOf(p, health.get(p.id), now);
              return (
                // biome-ignore lint/a11y/useSemanticElements: the card contains its own action buttons; a native <button> would nest buttons (invalid HTML)
                <Card
                  key={p.id}
                  role="button"
                  tabIndex={0}
                  onClick={() => openEditor(p)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      openEditor(p);
                    }
                  }}
                  className={cn(
                    "cursor-pointer gap-0 py-4 outline-none transition-colors hover:border-foreground/30",
                    p.is_default && "border-amber-400/50 bg-amber-400/5",
                  )}
                >
                  <CardContent className="grid gap-2 px-4">
                    <div className="flex items-start gap-2">
                      <div className="relative mt-0.5 shrink-0">
                        <ProviderIcon preset={presetForProfile(p)} className="size-8 p-1" />
                        {p.is_default && (
                          <StarIcon className="absolute -top-1 -right-1 size-3 fill-amber-400 text-amber-400" />
                        )}
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate font-medium text-sm">{p.name}</span>
                          <Badge variant="outline" className="uppercase" lang="en">
                            {p.format}
                          </Badge>
                          <Badge variant="outline" className={cn("ml-auto", h.cls)} title={h.hint}>
                            {h.label}
                          </Badge>
                        </div>
                        <code className="mt-1 block truncate font-mono text-muted-foreground text-xs">{p.model}</code>
                      </div>
                    </div>

                    <div className="flex flex-wrap gap-x-3 gap-y-0.5 pl-10 text-muted-foreground text-xs">
                      {p.api_key_hint && <span>{p.api_key_hint}</span>}
                      <span>{t("{rps}/s · {rpm}/min", { rps: p.rate_per_second, rpm: p.rate_per_minute })}</span>
                      {p.proxy && <span className="truncate">{t("Proxy {proxy}", { proxy: p.proxy })}</span>}
                      {p.reasoning_effort && (
                        <span>
                          {t("Thinking {effort}", {
                            effort: p.reasoning_effort === "off" ? t("off") : p.reasoning_effort,
                          })}
                        </span>
                      )}
                      {/* The two pool-related fields only matter when the pool is on; when it is off they take no space */}
                      {poolOn &&
                        !p.is_default &&
                        (p.pool_exclude ? (
                          <span>{t("Excluded from pool")}</span>
                        ) : (
                          <span>{t("Priority {priority}", { priority: p.priority ?? 0 })}</span>
                        ))}
                    </div>

                    <ProviderHealth
                      check={checkByProfile.get(p.id)}
                      pendingMode={checkingIds[p.id]}
                      now={now}
                      onRefresh={() => void runCheck(p.id, "both", true)}
                      onTestAgent={() => void runCheck(p.id, "agent", true)}
                    />

                    <div className="mt-1 flex gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        className="flex-1"
                        disabled={p.is_default}
                        onClick={(e) => {
                          e.stopPropagation();
                          void activate(p.id, p.name);
                        }}
                      >
                        {p.is_default ? t("Active") : t("Set as active")}
                      </Button>
                      <Button
                        size="icon"
                        variant="outline"
                        aria-label={t("Delete profile")}
                        onClick={(e) => {
                          e.stopPropagation();
                          void remove(p);
                        }}
                      >
                        <Trash2Icon className="text-destructive" />
                      </Button>
                    </div>
                  </CardContent>
                </Card>
              );
            })}
            {profiles.length === 0 && (
              <div className="col-span-full rounded-lg border border-dashed p-10 text-center text-muted-foreground text-sm">
                {t('No model profiles yet — click "Create" in the top right to add the first one.')}
              </div>
            )}
          </div>
        </TabsContent>

        <TabsContent value="retry" className="mt-4">
          <RetryPolicyPanel />
        </TabsContent>
      </Tabs>

      <ProfileDialog
        profile={editing}
        open={editOpen}
        startCustom={createMode === "custom"}
        priceCurrency={settings?.llm_price_currency ?? "EUR"}
        onOpenChange={setEditOpen}
        onSaved={(id) => {
          void load().then(async () => {
            await runCheck(id, "agent", true, false);
            await runCheck(id, "quota", true, true);
          });
        }}
      />
      <PoolDialog open={poolOpen} onOpenChange={setPoolOpen} pool={pool} onReload={loadPool} />
      <CostBudgetDialog open={costOpen} onOpenChange={setCostOpen} onSaved={setSettings} />
    </div>
  );
}
