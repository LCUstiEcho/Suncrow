"use client";

import { CloudIcon, GlobeIcon, NetworkIcon } from "lucide-react";

import type { AssetPlane } from "@/lib/types";
import { cn } from "@/lib/utils";

import { planeText } from "./asset-plane-i18n";

const PLANES: { value: AssetPlane; label: string; icon: typeof GlobeIcon }[] = [
  { value: "external", label: planeText("外网", "External"), icon: GlobeIcon },
  { value: "intranet", label: planeText("内网", "Intranet"), icon: NetworkIcon },
  { value: "cloud", label: planeText("云", "Cloud"), icon: CloudIcon },
];

export function AssetPlaneSwitch({
  value,
  onChange,
  className,
  compact = false,
}: {
  value: AssetPlane;
  onChange: (plane: AssetPlane) => void;
  className?: string;
  compact?: boolean;
}) {
  return (
    <div
      role="tablist"
      aria-label={planeText("资产资源域", "Asset resource planes")}
      className={cn(
        "inline-flex w-fit items-center gap-1 rounded-xl border border-border/70 bg-muted/25 p-1",
        className,
      )}
    >
      {PLANES.map((item) => {
        const active = item.value === value;
        const Icon = item.icon;
        return (
          <button
            key={item.value}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(item.value)}
            className={cn(
              "inline-flex items-center gap-1.5 rounded-lg font-medium transition-all",
              compact ? "h-7 px-2.5 text-xs" : "h-8 px-3.5 text-sm",
              active
                ? "bg-background text-foreground shadow-sm ring-1 ring-border/70"
                : "text-muted-foreground hover:bg-background/60 hover:text-foreground",
            )}
          >
            <Icon className={cn("size-3.5", active ? "text-primary" : "opacity-70")} />
            {item.label}
          </button>
        );
      })}
    </div>
  );
}
