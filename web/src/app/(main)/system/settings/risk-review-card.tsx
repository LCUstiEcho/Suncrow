"use client";

import * as React from "react";

import { ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Settings } from "@/lib/types";

import { SettingsCardDescription } from "./settings-card-description";

type RiskFlagKey =
  | "risk_ai_review_enabled"
  | "risk_ai_refresh_outdated"
  | "risk_rule_auto_apply"
  | "risk_verify_enabled"
  | "risk_verify_auto"
  | "risk_poc_enabled";

export function RiskReviewCard() {
  const [settings, setSettings] = React.useState<Settings | null>(null);
  const [saving, setSaving] = React.useState(false);
  const [dailyLimit, setDailyLimit] = React.useState("");

  const applySettings = React.useCallback((next: Settings) => {
    setSettings(next);
    setDailyLimit(String(next.risk_ai_daily_limit ?? 200));
  }, []);

  React.useEffect(() => {
    let active = true;
    api
      .settings()
      .then((next) => {
        if (active) applySettings(next);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [applySettings]);

  const saveFlag = (key: RiskFlagKey, value: boolean) => {
    if (!settings || saving) return;
    setSettings({ ...settings, [key]: value });
    setSaving(true);
    api
      .setSettings({ [key]: value } as Partial<Settings>)
      .then((next) => {
        applySettings(next);
        toast.success(t("Risk automation settings saved"));
      })
      .catch((error) => {
        toast.error(t("Save failed: {error}", { error: (error as Error).message }));
        return api.settings().then(applySettings);
      })
      .finally(() => setSaving(false));
  };

  const saveDailyLimit = () => {
    if (!settings || saving) return;
    const value = Number(dailyLimit);
    if (!Number.isInteger(value) || value < 1 || value > 100000) {
      toast.error(t("Daily AI call limit must be between 1 and 100000"));
      return;
    }
    setSaving(true);
    api
      .setSettings({ risk_ai_daily_limit: value })
      .then((next) => {
        applySettings(next);
        toast.success(t("Daily AI call limit saved"));
      })
      .catch((error) => toast.error(t("Save failed: {error}", { error: (error as Error).message })))
      .finally(() => setSaving(false));
  };

  const ready = Boolean(settings);
  const aiEnabled = Boolean(settings?.risk_ai_review_enabled);
  const verifyEnabled = Boolean(settings?.risk_verify_enabled);
  const pocEnabled = Boolean(settings?.risk_poc_enabled);

  const toggleRow = (
    id: string,
    label: string,
    description: string,
    key: RiskFlagKey,
    checked: boolean,
    disabled = false,
  ) => (
    <div className="flex items-start justify-between gap-4 rounded-md border px-3 py-2.5">
      <div className="space-y-0.5">
        <Label htmlFor={id} className="text-sm font-normal">
          {label}
        </Label>
        <p className="text-muted-foreground text-xs">{description}</p>
      </div>
      <Switch
        id={id}
        checked={checked}
        disabled={!ready || saving || disabled}
        onCheckedChange={(value) => saveFlag(key, value)}
      />
    </div>
  );

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <ShieldCheckIcon className="size-4" />
          {t("Risk review automation")}
        </CardTitle>
        <SettingsCardDescription collapsible>
          {t(
            "Deterministic rules and AI review run first. Only uncertain items and a review of the first two layers need an operator. Automatic actions stay bounded: AI never closes a risk, and auto verification is read-only and requires an active authorization window.",
          )}
        </SettingsCardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-2.5">
        {toggleRow(
          "risk-ai-review-enabled",
          t("AI review"),
          t("AI suggestions are advisory; they never change triage state or evidence."),
          "risk_ai_review_enabled",
          aiEnabled,
        )}
        {toggleRow(
          "risk-ai-refresh-outdated",
          t("Refresh outdated AI suggestions"),
          t("Refresh suggestions produced by an older prompt version within the daily budget."),
          "risk_ai_refresh_outdated",
          Boolean(settings?.risk_ai_refresh_outdated),
          !aiEnabled,
        )}
        {toggleRow(
          "risk-rule-auto-apply",
          t("Rule auto-apply"),
          t(
            "Deterministically close untouched pending matches covered by linked findings, and reopen them when that no longer holds.",
          ),
          "risk_rule_auto_apply",
          Boolean(settings?.risk_rule_auto_apply),
        )}
        {toggleRow(
          "risk-verify-enabled",
          t("Controlled verification"),
          t("Allow operator-confirmed, read-only verification requests."),
          "risk_verify_enabled",
          verifyEnabled,
        )}
        {toggleRow(
          "risk-verify-auto",
          t("Automatic verification"),
          t(
            "Automatically verify fresh high-signal recommendations within the concurrency limit, only when the company authorization window covers the target host.",
          ),
          "risk_verify_auto",
          verifyEnabled && Boolean(settings?.risk_verify_auto),
          !verifyEnabled,
        )}
        {toggleRow(
          "risk-poc-enabled",
          t("POC validation jobs"),
          t(
            "Enable explicitly triggered nuclei POC jobs for authorized external assets. POC validation never runs automatically and is dispatched through the scan plane.",
          ),
          "risk_poc_enabled",
          pocEnabled,
        )}
        <div className="flex flex-wrap items-center gap-2 rounded-md border px-3 py-2.5">
          <div className="min-w-48 flex-1 space-y-0.5">
            <Label htmlFor="risk-ai-daily-limit" className="text-sm font-normal">
              {t("Daily AI call limit")}
            </Label>
            <p className="text-muted-foreground text-xs">
              {t("UTC-day global model call budget, enforced atomically in PostgreSQL.")}
            </p>
          </div>
          <Input
            id="risk-ai-daily-limit"
            type="number"
            min={1}
            max={100000}
            className="h-8 w-28 font-mono text-sm"
            value={dailyLimit}
            disabled={!ready || saving}
            onChange={(event) => setDailyLimit(event.target.value)}
          />
          <Button type="button" variant="outline" size="sm" disabled={!ready || saving} onClick={saveDailyLimit}>
            {t("Save limit")}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
