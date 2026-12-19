"use client";

import { Badge } from "@/components/ui/badge";
import { t } from "@/i18n";
import { cn } from "@/lib/utils";

const PLANE_META: Record<string, { label: string; className: string; dot: string }> = {
  external: {
    label: "External",
    className: "border-sky-500/25 bg-sky-500/8 text-sky-700 dark:text-sky-300",
    dot: "bg-sky-500",
  },
  intranet: {
    label: "Intranet",
    className: "border-violet-500/25 bg-violet-500/8 text-violet-700 dark:text-violet-300",
    dot: "bg-violet-500",
  },
  cloud: {
    label: "Cloud",
    className: "border-cyan-500/25 bg-cyan-500/8 text-cyan-700 dark:text-cyan-300",
    dot: "bg-cyan-500",
  },
};

const KIND_LABELS: Record<string, string> = {
  host: "Host",
  ad_domain: "AD domain",
  ad_forest: "AD forest",
  identity: "Identity",
  identity_principal: "Identity",
  service: "Service",
  app: "App",
  endpoint: "Endpoint",
  aad_tenant: "AAD tenant",
  app_sp: "App / SP",
  device: "Device",
  root_domain: "Root domain",
  subdomain: "Subdomain",
  ip: "IP",
};

export function assetRefPlaneLabel(plane: string): string {
  const label = PLANE_META[plane]?.label ?? plane;
  return t(label);
}

export function assetRefKindLabel(kind: string): string {
  const label = KIND_LABELS[kind];
  return label ? t(label) : kind;
}

export function AssetRefBadges({
  refs,
  max = 3,
  includeExternal = false,
  className,
}: {
  refs?: Array<{
    ref_id: string | number;
    plane: string;
    kind: string;
    name: string;
    ref_key?: string;
    archived_at?: string;
  }>;
  max?: number;
  includeExternal?: boolean;
  className?: string;
}) {
  const visible = (refs ?? []).filter((ref) => (includeExternal ? true : ref.plane !== "external"));
  if (visible.length === 0) return null;
  const shown = visible.slice(0, max);
  return (
    <div className={cn("flex min-w-0 flex-wrap items-center gap-1", className)}>
      {shown.map((ref) => {
        const meta = PLANE_META[ref.plane] ?? PLANE_META.external;
        const archived = Boolean(ref.archived_at);
        return (
          <Badge
            key={`${ref.plane}:${ref.kind}:${ref.ref_id}`}
            variant="outline"
            className={cn(
              "max-w-full gap-1.5 font-normal text-[10px]",
              archived ? "border-muted-foreground/25 bg-muted/40 text-muted-foreground line-through" : meta.className,
            )}
            title={`${assetRefPlaneLabel(ref.plane)} · ${assetRefKindLabel(ref.kind)} · ${ref.ref_key || ref.name}${archived ? ` · ${t("Archived")}` : ""}`}
          >
            <span className={cn("size-1.5 shrink-0 rounded-full", meta.dot)} />
            <span className="max-w-[11rem] truncate">{ref.name || ref.ref_key || `#${ref.ref_id}`}</span>
            <span className="shrink-0 opacity-65">{assetRefKindLabel(ref.kind)}</span>
            {archived ? <span className="shrink-0">{t("Archived")}</span> : null}
          </Badge>
        );
      })}
      {visible.length > shown.length ? (
        <span className="text-[10px] text-muted-foreground">+{visible.length - shown.length}</span>
      ) : null}
    </div>
  );
}
