"use client";

import type { ReactNode } from "react";

import {
  ArrowLeftIcon,
  ArrowRightIcon,
  BoxesIcon,
  ContainerIcon,
  GlobeIcon,
  NetworkIcon,
  PlusIcon,
  ServerIcon,
  ShieldCheckIcon,
} from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { t } from "@/i18n";
import type { ScanNode, ScanNodeStatus } from "@/lib/types";
import { cn } from "@/lib/utils";

type ArchitectureHardware = {
  hostname?: string;
  interfaces?: {
    name: string;
    addresses?: string[];
    state?: string;
    virtual?: boolean;
  }[];
};

type ArchitectureCapabilities = {
  arch?: string;
  runtime?: string;
  engines?: string[];
  max_concurrency?: number;
  egress_mode?: string;
  hardware?: ArchitectureHardware;
};

function capabilitiesOf(node: ScanNode): ArchitectureCapabilities {
  return (node.capabilities ?? {}) as ArchitectureCapabilities;
}

function nodeAddress(node: ScanNode): string {
  const interfaces = capabilitiesOf(node).hardware?.interfaces ?? [];
  const address = interfaces
    .filter((nic) => nic.state !== "down")
    .flatMap((nic) => nic.addresses ?? [])
    .map((value) => value.replace(/\/.*$/, ""))
    .find((value) => value && !value.startsWith("127.") && !value.startsWith("fe80:") && value !== "::1");
  return address ?? t("Address not reported");
}

function statusTone(status: ScanNodeStatus): string {
  if (status === "online") return "bg-emerald-500";
  if (status === "degraded") return "bg-amber-500";
  if (status === "offline") return "bg-destructive";
  return "bg-muted-foreground/50";
}

function statusLabel(status: ScanNodeStatus): string {
  if (status === "online") return t("Online");
  if (status === "degraded") return t("Degraded");
  if (status === "offline") return t("Offline");
  return t("Unknown");
}

export function ScanArchitectureDialog({
  open,
  onOpenChange,
  nodes,
  engines,
  onDeploy,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  nodes: ScanNode[];
  engines?: string[];
  onDeploy?: () => void;
}) {
  const online = nodes.filter((node) => node.status === "online").length;
  const engineCount = nodes.reduce((sum, node) => sum + (capabilitiesOf(node).engines?.length ?? 0), 0);
  const hasRemote = nodes.some((node) => node.kind === "remote");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[88dvh] flex-col gap-0 overflow-hidden p-0 sm:w-[94vw] sm:max-w-[1280px]">
        <DialogHeader className="border-b px-5 py-4">
          <DialogTitle className="flex items-center gap-2">
            <NetworkIcon className="size-4 text-primary" />
            {t("System architecture")}
          </DialogTitle>
          <DialogDescription>
            {t(
              "Distributed scan plane: the server schedules and aggregates, agents pull work, and engines run in hardened containers.",
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto lg:flex-row lg:overflow-hidden">
          <aside className="w-full shrink-0 space-y-4 border-b bg-muted/10 p-4 lg:w-[260px] lg:overflow-y-auto lg:border-r lg:border-b-0">
            <section>
              <h3 className="font-medium text-[10px] text-muted-foreground uppercase tracking-wide">
                {t("Architecture summary")}
              </h3>
              <div className="mt-2.5 space-y-3">
                <SummaryRow
                  icon={<ServerIcon className="size-3.5" />}
                  tone="bg-primary/10 text-primary"
                  title={t("Control plane")}
                  value={t("1 server")}
                  detail={t("Schedules work, enforces approvals, aggregates results")}
                />
                <SummaryRow
                  icon={<BoxesIcon className="size-3.5" />}
                  tone="bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
                  title={t("Agents")}
                  value={t("{count} nodes", { count: nodes.length })}
                  detail={t("{count} online", { count: online })}
                />
                <SummaryRow
                  icon={<ContainerIcon className="size-3.5" />}
                  tone="bg-sky-500/10 text-sky-600 dark:text-sky-400"
                  title={t("Engines")}
                  value={t("{count} engine capabilities", { count: engineCount })}
                  detail={t("Containerized execution")}
                />
              </div>
            </section>

            <section className="border-t pt-3">
              <h3 className="font-medium text-[10px] text-muted-foreground uppercase tracking-wide">
                {t("Link legend")}
              </h3>
              <div className="mt-2.5 space-y-3">
                <LegendRow
                  className="border-emerald-500/70 border-dashed"
                  label={t("Control link")}
                  detail={t("Task dispatch and heartbeat")}
                />
                <LegendRow
                  className="border-sky-500/70 border-dashed"
                  label={t("Local scheduling")}
                  detail={t("Agent starts engine containers")}
                />
                <LegendRow
                  className="border-muted-foreground/50"
                  label={t("Result return")}
                  detail={t("Engine → agent → server")}
                />
              </div>
            </section>
          </aside>

          <div className="min-h-0 min-w-0 flex-1 overflow-auto bg-[radial-gradient(circle,rgba(120,120,120,0.16)_1px,transparent_1px)] bg-[size:16px_16px]">
            <div className="flex min-h-[360px] min-w-[840px] items-center p-5">
              <div className="flex w-full items-stretch">
                <div className="flex w-[180px] shrink-0 items-center">
                  <ServerCard nodeCount={nodes.length} engineCount={engineCount} />
                </div>

                <div className="relative w-11 shrink-0">
                  <div className="absolute inset-y-10 left-1/2 border-emerald-500/50 border-l border-dashed" />
                  <div className="absolute top-1/2 left-0 w-1/2 border-emerald-500/50 border-t border-dashed" />
                  <span className="absolute top-1/2 left-1/2 size-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-emerald-500" />
                </div>

                <div className="min-w-0 flex-1 space-y-4">
                  {nodes.length === 0 ? (
                    <div className="flex min-h-[260px] items-center justify-center rounded-xl border border-dashed text-muted-foreground text-sm">
                      {t("No scan nodes registered.")}
                    </div>
                  ) : (
                    nodes.map((node) => <NodeGroup key={node.id} node={node} />)
                  )}
                  {!hasRemote && <RemoteNodeExample engines={engines ?? []} onDeploy={onDeploy} />}
                </div>
              </div>
            </div>
          </div>
        </div>

        <div className="flex items-start gap-2 border-t bg-muted/10 px-5 py-2 text-[10px] text-muted-foreground">
          <ShieldCheckIcon className="mt-0.5 size-3 shrink-0 text-emerald-500" />
          <p>
            {t(
              "Control links are outbound-only. Engines return results through their agent; the server never opens inbound ports on scan nodes.",
            )}
          </p>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function ServerCard({ nodeCount, engineCount }: { nodeCount: number; engineCount: number }) {
  return (
    <div className="w-full rounded-xl border bg-card p-3 shadow-sm">
      <div className="flex items-center gap-2">
        <span className="flex size-9 items-center justify-center rounded-lg bg-primary/10 text-primary">
          <ServerIcon className="size-4" />
        </span>
        <div className="min-w-0">
          <p className="font-semibold text-xs">{t("Server")}</p>
          <p className="text-[9px] text-muted-foreground">{t("Control plane")}</p>
        </div>
      </div>
      <p className="mt-2 text-[9px] text-muted-foreground leading-relaxed">
        {t("Schedules work, enforces approvals, aggregates results")}
      </p>
      <div className="mt-2 grid grid-cols-2 gap-1.5">
        <div className="rounded-md bg-muted/50 px-2 py-1.5">
          <p className="font-semibold text-sm tabular-nums">{nodeCount}</p>
          <p className="text-[9px] text-muted-foreground">{t("Agents")}</p>
        </div>
        <div className="rounded-md bg-muted/50 px-2 py-1.5">
          <p className="font-semibold text-sm tabular-nums">{engineCount}</p>
          <p className="text-[9px] text-muted-foreground">{t("Engines")}</p>
        </div>
      </div>
    </div>
  );
}

function NodeGroup({ node }: { node: ScanNode }) {
  const caps = capabilitiesOf(node);
  const engines = caps.engines ?? [];
  const maxConcurrency = caps.max_concurrency ?? node.max_concurrency;

  return (
    <div className="relative rounded-xl border border-border/80 border-dashed bg-background/55 p-3 backdrop-blur-[1px] before:absolute before:top-1/2 before:-left-6 before:w-6 before:border-emerald-500/50 before:border-t before:border-dashed">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate font-medium text-xs">{node.name}</span>
          <span className="font-mono text-[9px] text-muted-foreground">#{node.id}</span>
          <Badge variant="outline" className="text-[9px]">
            {node.kind === "local" ? t("Local") : t("Remote")}
          </Badge>
        </div>
        <div className="flex items-center gap-2 text-[9px] text-muted-foreground">
          <span className={cn("size-1.5 rounded-full", statusTone(node.status))} />
          <span>{statusLabel(node.status)}</span>
          <span className="text-muted-foreground/40">·</span>
          <span className="max-w-[180px] truncate font-mono">{nodeAddress(node)}</span>
        </div>
      </div>

      <div className="mt-3 grid grid-cols-[190px_52px_1fr] items-center">
        <AgentCard node={node} />

        <div className="relative h-12">
          <div className="absolute top-[35%] left-0 w-full border-sky-500/70 border-t border-dashed" />
          <ArrowRightIcon className="absolute top-[35%] right-0 size-3 -translate-y-1/2 text-sky-500" />
          <div className="absolute top-[70%] left-0 w-full border-muted-foreground/40 border-t" />
          <ArrowLeftIcon className="absolute top-[70%] left-0 size-3 -translate-y-1/2 text-muted-foreground" />
        </div>

        {engines.length > 0 ? (
          <div className="grid grid-cols-3 gap-1.5">
            {engines.map((engine) => (
              <div
                key={engine}
                className="flex min-w-0 items-center gap-2 rounded-md border bg-card/85 px-2 py-1.5 shadow-sm"
              >
                <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-sky-500/10 text-sky-600 dark:text-sky-400">
                  <ContainerIcon className="size-3.5" />
                </span>
                <div className="min-w-0">
                  <p className="truncate font-medium font-mono text-[10px]">{engine}</p>
                  <p className="truncate text-[8px] text-muted-foreground">{t("Containerized execution")}</p>
                </div>
              </div>
            ))}
          </div>
        ) : (
          <div className="flex min-h-12 items-center justify-center rounded-md border border-dashed text-[10px] text-muted-foreground">
            {t("No engines reported")}
          </div>
        )}
      </div>

      <div className="mt-2 flex flex-wrap items-center gap-1.5">
        <Badge variant="secondary" className="text-[9px]">
          {maxConcurrency} {t("slots")}
        </Badge>
        {caps.arch && (
          <Badge variant="outline" className="font-mono text-[9px]">
            {caps.arch}
          </Badge>
        )}
        {caps.runtime && (
          <Badge variant="outline" className="font-mono text-[9px]">
            {caps.runtime}
          </Badge>
        )}
        {caps.egress_mode && (
          <Badge variant="outline" className="font-mono text-[9px]">
            egress={caps.egress_mode}
          </Badge>
        )}
      </div>
    </div>
  );
}

function RemoteNodeExample({ engines, onDeploy }: { engines: string[]; onDeploy?: () => void }) {
  const samples = (engines.length > 0 ? engines : ["subfinder", "httpx", "nuclei"]).slice(0, 3);

  return (
    <div className="relative rounded-xl border border-border/60 border-dashed bg-muted/[0.04] p-3 before:absolute before:top-1/2 before:-left-6 before:w-6 before:border-emerald-500/30 before:border-t before:border-dashed">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate font-medium text-xs">{t("Remote node")}</span>
          <Badge variant="outline" className="border-dashed text-[9px] text-muted-foreground">
            {t("Example")}
          </Badge>
        </div>
        <span className="text-[9px] text-muted-foreground">{t("Pending enrollment")}</span>
      </div>

      <div className="mt-3 grid grid-cols-[190px_52px_1fr] items-center">
        <div className="rounded-lg border border-border/60 border-dashed bg-background/45 p-2.5">
          <div className="flex items-center gap-2">
            <span className="flex size-8 items-center justify-center rounded-lg bg-muted text-muted-foreground">
              <GlobeIcon className="size-3.5" />
            </span>
            <div className="min-w-0">
              <p className="truncate font-medium text-xs">{t("Remote Agent")}</p>
              <p className="truncate text-[9px] text-muted-foreground">edge-scan-02 · linux/amd64</p>
            </div>
          </div>
          <p className="mt-2 truncate text-[9px] text-muted-foreground">{t("Pulls work through an outbound link")}</p>
        </div>

        <div className="relative h-12">
          <div className="absolute top-[35%] left-0 w-full border-sky-500/40 border-t border-dashed" />
          <ArrowRightIcon className="absolute top-[35%] right-0 size-3 -translate-y-1/2 text-sky-500/60" />
          <div className="absolute top-[70%] left-0 w-full border-muted-foreground/30 border-t" />
          <ArrowLeftIcon className="absolute top-[70%] left-0 size-3 -translate-y-1/2 text-muted-foreground/60" />
        </div>

        <div className="grid grid-cols-3 gap-1.5">
          {samples.map((engine) => (
            <div
              key={engine}
              className="flex min-w-0 items-center gap-2 rounded-md border border-border/60 border-dashed bg-background/45 px-2 py-1.5 opacity-80"
            >
              <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
                <ContainerIcon className="size-3.5" />
              </span>
              <div className="min-w-0">
                <p className="truncate font-medium font-mono text-[10px]">{engine}</p>
                <p className="truncate text-[8px] text-muted-foreground">{t("Example container")}</p>
              </div>
            </div>
          ))}
        </div>
      </div>

      <div className="mt-2 flex items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="outline" className="border-dashed text-[9px] text-muted-foreground">
            remote
          </Badge>
          <Badge variant="outline" className="border-dashed text-[9px] text-muted-foreground">
            pull
          </Badge>
          <Badge variant="outline" className="border-dashed font-mono text-[9px] text-muted-foreground">
            HTTPS 443
          </Badge>
        </div>
        {onDeploy && (
          <Button variant="outline" size="xs" className="h-6 text-[10px]" onClick={onDeploy}>
            <PlusIcon className="size-3" /> {t("Deploy remote node")}
          </Button>
        )}
      </div>
    </div>
  );
}

function AgentCard({ node }: { node: ScanNode }) {
  const caps = capabilitiesOf(node);
  const engines = caps.engines?.length ?? 0;

  return (
    <div className="rounded-lg border bg-card p-2.5 shadow-sm">
      <div className="flex items-center gap-2">
        <span className="relative flex size-8 items-center justify-center rounded-lg bg-emerald-500/10 text-emerald-600 dark:text-emerald-400">
          <BoxesIcon className="size-3.5" />
          <span
            className={cn(
              "absolute -right-0.5 -bottom-0.5 size-2.5 rounded-full border-2 border-card",
              statusTone(node.status),
            )}
          />
        </span>
        <div className="min-w-0">
          <p className="truncate font-medium text-xs">{t("Agent node")}</p>
          <p className="truncate text-[9px] text-muted-foreground">
            {caps.runtime ?? "—"} · {caps.arch ?? "—"}
          </p>
        </div>
      </div>
      <p className="mt-2 truncate text-[9px] text-muted-foreground">
        {engines} {t("Engines")} · {caps.max_concurrency ?? node.max_concurrency} {t("slots")}
      </p>
    </div>
  );
}

function SummaryRow({
  icon,
  tone,
  title,
  value,
  detail,
}: {
  icon: ReactNode;
  tone: string;
  title: string;
  value: string;
  detail: string;
}) {
  return (
    <div className="flex gap-2">
      <span className={cn("mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full", tone)}>{icon}</span>
      <div className="min-w-0">
        <div className="flex items-baseline gap-1.5">
          <p className="font-medium text-xs">{title}</p>
          <p className="text-[10px] text-muted-foreground">{value}</p>
        </div>
        <p className="mt-0.5 text-[10px] text-muted-foreground leading-relaxed">{detail}</p>
      </div>
    </div>
  );
}

function LegendRow({ className, label, detail }: { className: string; label: string; detail: string }) {
  return (
    <div className="flex gap-2">
      <span className={cn("mt-2 h-px w-7 shrink-0 border-t", className)} />
      <div>
        <p className="font-medium text-[11px]">{label}</p>
        <p className="text-[9px] text-muted-foreground">{detail}</p>
      </div>
    </div>
  );
}
