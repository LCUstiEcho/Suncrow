"use client";

import * as React from "react";

import { AlertTriangleIcon, CheckCircle2Icon, CircleSlashIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type {
  MCPServer,
  ScanEnginePack,
  ScanNode,
  SkillItem,
  ToolEnvironment,
  ToolEnvironmentBinary,
} from "@/lib/types";

const LAYER_ORDER = ["recon", "web", "network", "dns", "cracking", "browser", "reverse", "runtime"];

const LAYER_LABEL: Record<string, string> = {
  recon: "Recon",
  web: "Web / DB",
  network: "Network",
  dns: "DNS",
  cracking: "Cracking",
  browser: "Browser",
  reverse: "Reverse engineering",
  runtime: "Runtime",
};

function groupByLayer(bins: ToolEnvironmentBinary[]): [string, ToolEnvironmentBinary[]][] {
  const groups = new Map<string, ToolEnvironmentBinary[]>();
  for (const bin of bins) {
    const layer = LAYER_LABEL[bin.layer] ? bin.layer : "runtime";
    const list = groups.get(layer) ?? [];
    list.push(bin);
    groups.set(layer, list);
  }
  return [...groups.entries()].sort(
    (a, b) => LAYER_ORDER.indexOf(a[0]) - LAYER_ORDER.indexOf(b[0]),
  );
}

function BinaryChip({ bin }: { bin: ToolEnvironmentBinary }) {
  return (
    <span
      className={
        bin.available
          ? "bg-muted/60 inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 font-mono text-[11px]"
          : "text-muted-foreground inline-flex items-center gap-1 rounded-md bg-destructive/10 px-1.5 py-0.5 font-mono text-[11px] line-through"
      }
      title={bin.path ?? t("not installed")}
    >
      {bin.name}
    </span>
  );
}

function BinaryGroups({ bins }: { bins: ToolEnvironmentBinary[] }) {
  return (
    <div className="flex flex-col gap-2">
      {groupByLayer(bins).map(([layer, list]) => (
        <div key={layer} className="flex flex-wrap items-baseline gap-1.5">
          <span className="text-muted-foreground w-28 shrink-0 text-[11px] uppercase tracking-wide">
            {t(LAYER_LABEL[layer] ?? layer)}
          </span>
          <div className="flex flex-1 flex-wrap gap-1">
            {list.map((bin) => (
              <BinaryChip key={bin.name} bin={bin} />
            ))}
          </div>
        </div>
      ))}
    </div>
  );
}

export function EnvironmentTab() {
  const [env, setEnv] = React.useState<ToolEnvironment | null>(null);
  const [engines, setEngines] = React.useState<ScanEnginePack[]>([]);
  const [nodes, setNodes] = React.useState<ScanNode[]>([]);
  const [skills, setSkills] = React.useState<SkillItem[]>([]);
  const [mcp, setMcp] = React.useState<MCPServer[]>([]);
  const [failed, setFailed] = React.useState(false);

  React.useEffect(() => {
    let cancelled = false;
    Promise.allSettled([
      api.toolEnvironment(),
      api.scanEnginePacks(),
      api.scanNodes(),
      api.skills(),
      api.mcpServers(),
    ]).then((results) => {
      if (cancelled) return;
      if (results[0].status === "fulfilled") setEnv(results[0].value);
      if (results[1].status === "fulfilled") setEngines(results[1].value.engine_packs ?? []);
      if (results[2].status === "fulfilled") setNodes(results[2].value.nodes ?? []);
      if (results[3].status === "fulfilled") setSkills(results[3].value);
      if (results[4].status === "fulfilled") setMcp(results[4].value);
      if (results.some((r) => r.status === "rejected")) setFailed(true);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const onlineNodes = nodes.filter((n) => n.status === "online");
  const enabledMcp = mcp.filter((m) => m.enabled);
  const mcpToolCount = enabledMcp.reduce((sum, m) => sum + (m.tools?.length ?? 0), 0);
  const enabledMcpNames = new Set(enabledMcp.map((m) => m.name));

  const engineNodes = (engine: string) =>
    onlineNodes.filter((n) => {
      const caps = (n.capabilities ?? {}) as { engines?: unknown };
      return Array.isArray(caps.engines) && caps.engines.includes(engine);
    }).length;

  const panelMissing = (env?.panel ?? []).filter((b) => !b.available);

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            {t("Panel image toolbox")}
            <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
              {t("{count} tools", { count: env?.panel.length ?? 0 })}
            </Badge>
          </CardTitle>
          <CardDescription>
            {t(
              "Probed live with PATH lookup. These binaries run in the panel container — agent-generated scripts can use them only through the paths below.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {env ? <BinaryGroups bins={env.panel} /> : <p className="text-muted-foreground text-sm">{t("Loading…")}</p>}
          {panelMissing.length > 0 && (
            <p className="text-destructive flex items-center gap-1.5 text-xs">
              <AlertTriangleIcon className="size-3.5" />
              {t("{count} declared binaries are missing from this image", { count: panelMissing.length })}
            </p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            {t("Task worker sandbox")}
            <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">
              {env?.sandbox_mode ?? "required"}
            </Badge>
          </CardTitle>
          <CardDescription>
            {t(
              "Bash inside a task runs in the worker image ({source}). Anything not listed here is NOT callable from a task, even when the panel image ships it.",
              { source: env?.worker_image_source ?? "Dockerfile.worker" },
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {env ? <BinaryGroups bins={env.worker} /> : <p className="text-muted-foreground text-sm">{t("Loading…")}</p>}
          <p className="text-muted-foreground flex items-start gap-1.5 text-xs">
            <AlertTriangleIcon className="mt-0.5 size-3.5 shrink-0" />
            {t(
              "Bulk scanning belongs in create_scan_job (scan plane), not in task Bash: subfinder/httpx/nuclei/ffuf are only on scan nodes.",
            )}
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            {t("Scan engines")}
            <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
              {t("{count} engines", { count: engines.length })}
            </Badge>
          </CardTitle>
          <CardDescription>
            {t("{online} / {total} nodes online. A job is leased only to a node that reports the engine.", {
              online: onlineNodes.length,
              total: nodes.length,
            })}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-1.5">
          {engines.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t("No engine packs registered yet")}</p>
          ) : (
            engines.map((engine) => {
              const avail = engineNodes(engine.engine);
              return (
                <div key={engine.id} className="flex items-center justify-between gap-2 text-xs">
                  <span className="font-mono">
                    {engine.engine} <span className="text-muted-foreground">{engine.version}</span>
                  </span>
                  <span
                    className={
                      avail > 0
                        ? "text-muted-foreground flex items-center gap-1"
                        : "text-destructive flex items-center gap-1"
                    }
                  >
                    {avail > 0 ? <CheckCircle2Icon className="size-3.5" /> : <CircleSlashIcon className="size-3.5" />}
                    {t("{count} nodes", { count: avail })}
                  </span>
                </div>
              );
            })
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            {t("Skills and MCP")}
            <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
              {t("{skills} skills · {mcp} MCP tools", { skills: skills.length, mcp: mcpToolCount })}
            </Badge>
          </CardTitle>
          <CardDescription>
            {t("Skills are workflow knowledge; an MCP-backed skill only works when its server is enabled.")}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          <div className="flex flex-wrap gap-1">
            {skills.map((skill) => {
              const missing = (skill.mcps ?? []).filter((name) => !enabledMcpNames.has(name));
              return (
                <Badge
                  key={skill.name}
                  variant={missing.length > 0 ? "outline" : "secondary"}
                  className={
                    missing.length > 0
                      ? "border-destructive/50 text-destructive px-1.5 py-0 font-mono text-[10px]"
                      : "px-1.5 py-0 font-mono text-[10px]"
                  }
                  title={
                    missing.length > 0
                      ? t("Needs MCP: {names}", { names: missing.join(", ") })
                      : (skill.description ?? "")
                  }
                >
                  {skill.name}
                </Badge>
              );
            })}
          </div>
          <div className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-[11px]">
            {mcp.map((server) => (
              <span key={server.id} className="flex items-center gap-1">
                {server.enabled ? (
                  <CheckCircle2Icon className="size-3" />
                ) : (
                  <CircleSlashIcon className="size-3" />
                )}
                {server.name}
                <span className="opacity-70">({server.tools?.length ?? 0})</span>
              </span>
            ))}
          </div>
          {failed && (
            <p className="text-destructive flex items-center gap-1.5 text-xs">
              <AlertTriangleIcon className="size-3.5" />
              {t("Some runtime data could not be loaded.")}
            </p>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
