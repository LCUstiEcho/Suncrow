"use client";

import * as React from "react";

import { ChevronDownIcon, Loader2Icon, PencilIcon, PlusIcon, RefreshCwIcon, StarIcon, Trash2Icon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { t } from "@/i18n";
import type { LLMCheckMode, LLMPoolMember, LLMProfile, LLMProviderCheck } from "@/lib/types";
import { cn } from "@/lib/utils";

import type { LLMProfileGroup } from "../_state/profile-groups";
import { ProviderHealth, windowLabel } from "./provider-health";
import { ProviderIcon } from "./provider-picker";

type Health = { label: string; cls: string; hint?: string };

function cooldownText(secs: number) {
  if (secs <= 0) return "";
  if (secs < 60) return t("{n}s", { n: secs });
  return t("{n}min", { n: Math.ceil(secs / 60) });
}

function healthOf(profile: LLMProfile, member: LLMPoolMember | undefined, now: number): Health {
  if (!profile.api_key_hint && profile.format !== "ollama") {
    return {
      label: t("No Key configured"),
      cls: "border-muted-foreground/40 text-muted-foreground",
      hint: t("No API Key set; cannot be called"),
    };
  }
  if (member?.quota_blocked) {
    const resetSecs = member.quota_reset_at
      ? Math.ceil((Date.parse(member.quota_reset_at) - now) / 1000)
      : (member.quota_reset_secs ?? 0);
    return {
      label:
        resetSecs > 0 ? t("Quota exhausted · {cooldown}", { cooldown: cooldownText(resetSecs) }) : t("Quota exhausted"),
      cls: "border-orange-500/50 text-orange-600 dark:text-orange-400",
      hint: member.quota_reason
        ? t("Waiting for quota reset: {reason}", { reason: member.quota_reason })
        : t("Waiting for quota reset"),
    };
  }
  if (member?.state === "tripped") {
    return {
      label:
        member.cooldown_secs > 0
          ? t("Tripped · {cooldown}", { cooldown: cooldownText(member.cooldown_secs) })
          : t("Tripped"),
      cls: "border-destructive/50 text-destructive",
      hint: member.last_error,
    };
  }
  if (member?.state === "degraded") {
    return {
      label: t("Degraded · failed {count} times", { count: member.fails }),
      cls: "border-amber-500/50 text-amber-600 dark:text-amber-400",
      hint: member.last_error,
    };
  }
  return { label: t("Healthy"), cls: "border-emerald-500/50 text-emerald-600 dark:text-emerald-400" };
}

function CompactQuota({ check }: { check?: LLMProviderCheck }) {
  const quota = check?.quota;
  if (!quota || quota.status === "unchecked" || quota.status === "unsupported") return null;
  if (quota.status === "error") {
    return <span className="text-destructive">{t("Quota check failed")}</span>;
  }
  return (
    <>
      {quota.balance && (
        <span>
          {t("Balance")} <span className="font-mono">{quota.balance.display}</span>
        </span>
      )}
      {(quota.windows ?? []).slice(0, 2).map((item) => (
        <span key={item.name}>
          {windowLabel(item.name)}{" "}
          <span className="font-mono">
            {item.unlimited ? t("Unlimited") : `${Math.round(Math.max(0, Math.min(100, item.used)))}%`}
          </span>
        </span>
      ))}
    </>
  );
}

/**
 * The group header already names the provider, so a key called
 * "OpenCode Go - 1" only needs a neutral number. Custom labels survive:
 * "OpenCode Go - 工作号" becomes "工作号".
 */
function keyLabel(profile: LLMProfile, groupName: string, index: number): string {
  const name = profile.name.trim();
  const provider = groupName.trim();
  let suffix = name;
  if (provider && name.toLowerCase().startsWith(provider.toLowerCase())) {
    suffix = name
      .slice(provider.length)
      .replace(/^[\s·•—–\-_|/]+/, "")
      .trim();
  }
  if (!suffix || /^(?:key\s*)?\d+(?:\s*\(\d+\))?$/i.test(suffix)) return t("Key {n}", { n: index + 1 });
  return suffix;
}

function KeyRow({
  profile,
  label,
  member,
  check,
  checking,
  now,
  poolOn,
  onEdit,
  onActivate,
  onRemove,
  onCheck,
  leading,
  showStar = true,
  subtitle,
}: {
  profile: LLMProfile;
  label?: string;
  member?: LLMPoolMember;
  check?: LLMProviderCheck;
  checking?: LLMCheckMode;
  now: number;
  poolOn: boolean;
  onEdit: () => void;
  onActivate: () => void;
  onRemove: () => void;
  onCheck: (mode: LLMCheckMode) => void;
  leading?: React.ReactNode;
  showStar?: boolean;
  subtitle?: string;
}) {
  const [open, setOpen] = React.useState(false);
  const health = healthOf(profile, member, now);
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <div className={cn("px-4 py-3", profile.is_default && "bg-amber-400/5")}>
        <div className="flex items-start gap-2">
          {leading}
          <CollapsibleTrigger asChild>
            <button type="button" className="flex min-w-0 flex-1 items-start gap-2 text-left">
              {showStar && (
                <StarIcon
                  className={cn(
                    "mt-0.5 size-3.5 shrink-0",
                    profile.is_default ? "fill-amber-400 text-amber-400" : "text-muted-foreground/35",
                  )}
                />
              )}
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-center gap-2">
                  <span className="truncate font-medium text-sm" title={profile.name}>
                    {label ?? profile.name}
                  </span>
                  {profile.is_default && (
                    <Badge variant="outline" className="border-amber-400/50 text-amber-600 dark:text-amber-400">
                      {t("Active")}
                    </Badge>
                  )}
                  <Badge variant="outline" className={health.cls} title={health.hint}>
                    {health.label}
                  </Badge>
                  {profile.supports_vision && (
                    <Badge
                      variant="outline"
                      className="border-sky-500/50 text-sky-600 dark:text-sky-400"
                      title={t("Image recognition check passed for this profile")}
                    >
                      {t("Vision ready")}
                    </Badge>
                  )}
                  {poolOn && !profile.is_default && (
                    <span className="text-muted-foreground text-xs">
                      {t("Priority {priority}", { priority: profile.priority ?? 0 })}
                    </span>
                  )}
                </span>
                <span className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-muted-foreground text-xs">
                  {subtitle && <span className="font-mono">{subtitle}</span>}
                  {profile.api_key_hint && <span className="font-mono">{profile.api_key_hint}</span>}
                  <CompactQuota check={check} />
                  {check?.quota.plan && (
                    <span className="rounded border px-1.5 py-0.5 text-[10px]">{check.quota.plan}</span>
                  )}
                </span>
              </span>
              <ChevronDownIcon
                className={cn("mt-1 size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-180")}
              />
            </button>
          </CollapsibleTrigger>

          <span className="flex shrink-0 gap-0.5">
            <Button
              size="icon"
              variant="ghost"
              className="size-7"
              aria-label={t("Edit: {name}", { name: profile.name })}
              title={t("Edit: {name}", { name: profile.name })}
              onClick={onEdit}
            >
              <PencilIcon className="size-3.5" />
            </Button>
            <Button
              size="icon"
              variant="ghost"
              className="size-7"
              disabled={checking !== undefined}
              aria-label={t("Refresh chat and quota")}
              title={t("Refresh chat and quota")}
              onClick={() => onCheck("both")}
            >
              {checking && checking !== "agent" && checking !== "vision" ? (
                <Loader2Icon className="size-3.5 animate-spin" />
              ) : (
                <RefreshCwIcon className="size-3.5" />
              )}
            </Button>
            <Button
              size="icon"
              variant="ghost"
              className="size-7"
              disabled={profile.is_default}
              aria-label={t("Set as active")}
              title={t("Set as active")}
              onClick={onActivate}
            >
              <StarIcon className="size-3.5" />
            </Button>
            <Button
              size="icon"
              variant="ghost"
              className="size-7"
              aria-label={t("Delete key")}
              title={t("Delete key")}
              onClick={onRemove}
            >
              <Trash2Icon className="size-3.5 text-destructive" />
            </Button>
          </span>
        </div>

        <CollapsibleContent>
          <div className="mt-3 pl-5">
            <ProviderHealth
              check={check}
              pendingMode={checking}
              now={now}
              onRefresh={() => onCheck("both")}
              onTestAgent={() => onCheck("agent")}
              onTestVision={() => onCheck("vision")}
            />
          </div>
        </CollapsibleContent>
      </div>
    </Collapsible>
  );
}

export function ProfileGroupCard({
  group,
  poolOn,
  health,
  checks,
  checkingIds,
  now,
  onEdit,
  onAddKey,
  onActivate,
  onRemove,
  onCheck,
  onCheckGroup,
  onEnablePool,
}: {
  group: LLMProfileGroup;
  poolOn: boolean;
  health: Map<string, LLMPoolMember>;
  checks: Map<string, LLMProviderCheck>;
  checkingIds: Record<string, LLMCheckMode>;
  now: number;
  onEdit: (profile: LLMProfile) => void;
  onAddKey: (group: LLMProfileGroup) => void;
  onActivate: (profile: LLMProfile) => void;
  onRemove: (profile: LLMProfile) => void;
  onCheck: (id: string, mode: LLMCheckMode) => void;
  onCheckGroup: (group: LLMProfileGroup) => void;
  onEnablePool: () => void;
}) {
  const active = group.profiles.some((profile) => profile.is_default);
  const busy = group.profiles.some((profile) => checkingIds[profile.id] !== undefined);

  if (group.profiles.length === 1) {
    const profile = group.profiles[0];
    return (
      <Card className={cn("gap-0 overflow-hidden py-0", active && "border-amber-400/50")}>
        <CardContent className="p-0">
          <KeyRow
            profile={profile}
            member={health.get(profile.id)}
            check={checks.get(profile.id)}
            checking={checkingIds[profile.id]}
            now={now}
            poolOn={poolOn}
            onEdit={() => onEdit(profile)}
            onActivate={() => onActivate(profile)}
            onRemove={() => onRemove(profile)}
            onCheck={(mode) => onCheck(profile.id, mode)}
            leading={
              <span className="relative mt-0.5 shrink-0">
                <ProviderIcon preset={group.preset} className="size-8 p-1" />
                {profile.is_default && (
                  <StarIcon className="absolute -top-1 -right-1 size-3 fill-amber-400 text-amber-400" />
                )}
              </span>
            }
            showStar={false}
            subtitle={profile.model}
          />
          <div className="border-t px-4 py-2">
            <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => onAddKey(group)}>
              <PlusIcon className="size-3.5" />
              {t("Add key")}
            </Button>
          </div>
        </CardContent>
      </Card>
    );
  }

  return (
    <Card className={cn("gap-0 overflow-hidden py-0", active && "border-amber-400/50")}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5 border-b bg-muted/20 px-4 py-2">
        <ProviderIcon preset={group.preset} className="size-6 shrink-0 p-0.5" />
        <span className="truncate font-medium text-xs">{group.name}</span>
        <code className="min-w-0 truncate font-mono text-[11px] text-muted-foreground">{group.profiles[0].model}</code>
        <Badge variant="outline" className="px-1.5 text-[10px]">
          {t("{count} keys", { count: group.profiles.length })}
        </Badge>
        <div className="ml-auto flex items-center gap-1">
          <Button
            size="sm"
            variant="ghost"
            className="h-7 px-2 text-xs"
            disabled={busy}
            onClick={() => onCheckGroup(group)}
          >
            {busy ? <Loader2Icon className="animate-spin" /> : <RefreshCwIcon />}
            {t("Refresh all quotas")}
          </Button>
          <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => onAddKey(group)}>
            <PlusIcon />
            {t("Add key")}
          </Button>
        </div>
      </div>
      {group.profiles.length > 1 && !poolOn && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b bg-amber-400/5 px-4 py-2 text-amber-700 text-xs dark:text-amber-300">
          <span>{t("Failover is off — other keys stay idle.")}</span>
          <Button size="sm" variant="link" className="h-auto px-0 text-xs" onClick={onEnablePool}>
            {t("Enable failover")}
          </Button>
        </div>
      )}
      <CardContent className="divide-y p-0">
        {group.profiles.map((profile, index) => (
          <KeyRow
            key={profile.id}
            profile={profile}
            label={keyLabel(profile, group.name, index)}
            member={health.get(profile.id)}
            check={checks.get(profile.id)}
            checking={checkingIds[profile.id]}
            now={now}
            poolOn={poolOn}
            onEdit={() => onEdit(profile)}
            onActivate={() => onActivate(profile)}
            onRemove={() => onRemove(profile)}
            onCheck={(mode) => onCheck(profile.id, mode)}
          />
        ))}
      </CardContent>
    </Card>
  );
}
