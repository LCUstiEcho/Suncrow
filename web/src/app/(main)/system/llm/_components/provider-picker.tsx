"use client";

import * as React from "react";

import { BracesIcon, SearchIcon } from "lucide-react";

import { Input } from "@/components/ui/input";
import { t } from "@/i18n";
import { cn } from "@/lib/utils";

import { PROVIDER_PRESETS, type ProviderGroup, type ProviderPreset, presetIconSrc } from "../_data/providers";

const GROUP_ORDER: ProviderGroup[] = ["plan", "vendor", "relay", "local"];

function groupLabel(group: ProviderGroup): string {
  switch (group) {
    case "plan":
      return t("Subscription plans");
    case "relay":
      return t("Aggregators");
    case "local":
      return t("Local");
    default:
      return t("Model vendors");
  }
}

/**
 * A provider's mark on a neutral tile. Mono SVGs paint with currentColor, so
 * they are drawn as a mask and follow the theme; colour marks stay untouched.
 */
export function ProviderIcon({ preset, className }: { preset?: ProviderPreset; className?: string }) {
  const src = preset ? presetIconSrc(preset) : null;
  const tile = cn("flex size-6 shrink-0 items-center justify-center rounded-md", className);

  if (!preset || !src) {
    return (
      <span
        className={cn(
          tile,
          "bg-gradient-to-br from-sky-500/15 via-violet-500/10 to-transparent text-sky-600 ring-1 ring-border/70 ring-inset dark:text-sky-400",
        )}
        aria-hidden
      >
        <BracesIcon className="size-1/2" strokeWidth={2.25} />
      </span>
    );
  }
  if (preset.mono) {
    return (
      <span
        aria-hidden
        className={cn(tile, "bg-current")}
        style={{
          maskImage: `url(${src})`,
          WebkitMaskImage: `url(${src})`,
          maskPosition: "center",
          WebkitMaskPosition: "center",
          maskRepeat: "no-repeat",
          WebkitMaskRepeat: "no-repeat",
          maskSize: "contain",
          WebkitMaskSize: "contain",
        }}
      />
    );
  }
  return (
    // biome-ignore lint/performance/noImgElement: vendor marks are static SVG assets, not content images
    <img src={src} alt="" className={cn(tile, "bg-muted/50 object-contain p-0.5")} />
  );
}

export function ProviderPicker({ onPick }: { onPick: (preset: ProviderPreset | null) => void }) {
  const [query, setQuery] = React.useState("");
  const q = query.trim().toLowerCase();
  const matches = q
    ? PROVIDER_PRESETS.filter(
        (p) =>
          p.name.toLowerCase().includes(q) ||
          p.id.includes(q) ||
          (p.aliases ?? "").toLowerCase().includes(q) ||
          (p.keyHint ?? "").toLowerCase().includes(q),
      )
    : PROVIDER_PRESETS;

  return (
    <div className="flex min-h-0 flex-col gap-3">
      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          autoFocus
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={t("Search providers")}
          className="pl-9"
        />
      </div>

      <button
        type="button"
        onClick={() => onPick(null)}
        className="flex items-center gap-2 rounded-lg border border-dashed p-3 text-left text-sm transition-colors hover:border-foreground/30 hover:bg-accent/40"
      >
        <ProviderIcon className="size-7" />
        <span className="min-w-0">
          <span className="block font-medium">{t("Custom OpenAI-compatible")}</span>
          <span className="block truncate text-muted-foreground text-xs">
            {t("Any endpoint that speaks the OpenAI API")}
          </span>
        </span>
      </button>

      <div className="scrollbar-soft flex max-h-[52vh] min-h-0 flex-col gap-4 overflow-y-auto pr-1">
        {GROUP_ORDER.map((group) => {
          const rows = matches
            .filter((p) => p.group === group)
            .sort((a, b) => Number(Boolean(b.featured)) - Number(Boolean(a.featured)));
          if (rows.length === 0) return null;
          return (
            <section key={group} className="grid gap-2">
              <h3 className="font-medium text-[11px] text-muted-foreground uppercase tracking-wider">
                {groupLabel(group)}
              </h3>
              <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                {rows.map((preset) => (
                  <button
                    key={preset.id}
                    type="button"
                    onClick={() => onPick(preset)}
                    title={preset.name}
                    className="flex min-w-0 items-center gap-2.5 rounded-lg border bg-card p-2.5 text-left transition-colors hover:border-foreground/30 hover:bg-accent/40"
                  >
                    <ProviderIcon preset={preset} className="size-7" />
                    <span className="truncate font-medium text-[13px]">{preset.name}</span>
                  </button>
                ))}
              </div>
            </section>
          );
        })}
      </div>
    </div>
  );
}
