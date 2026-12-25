"use client";

import * as React from "react";

import {
  ActivityIcon,
  ArrowUpCircleIcon,
  CheckIcon,
  ChevronDownIcon,
  CircleAlertIcon,
  ClockIcon,
  CopyIcon,
  CpuIcon,
  HardDriveIcon,
  KeyRoundIcon,
  MemoryStickIcon,
  NetworkIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  PowerIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  ServerIcon,
  ServerOffIcon,
  Settings2Icon,
  ShieldCheckIcon,
  SquareTerminalIcon,
  Trash2Icon,
  TriangleAlertIcon,
  WrenchIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import { buildInstallCommand } from "@/lib/scan-install";
import type {
  ScanEnginePack,
  ScanInstallContext,
  ScanNode,
  ScanNodeAutoUpgrade,
  ScanNodeDesiredState,
  ScanNodeEvent,
  ScanRegistrationToken,
} from "@/lib/types";
import { cn, copyText } from "@/lib/utils";

import { ScanArchitectureDialog } from "../_components/scan-architecture-dialog";
import { JsonBlock, ScanNodeStatusBadge, ScanTime } from "../_components/scan-shared";

type NodeStats = {
  nodes: number;
  online: number;
  active_leases: number;
  running_runs: number;
};

type NodeCapabilities = {
  arch?: string;
  runtime?: string;
  engines?: string[];
  max_concurrency?: number;
  egress_mode?: string;
  hardware?: NodeHardware;
};

type NodeHardware = {
  os?: string;
  kernel?: string;
  hostname?: string;
  cpu_model?: string;
  cpu_cores?: number;
  cpu_mhz?: number;
  load_1?: number;
  load_5?: number;
  load_15?: number;
  mem_total_bytes?: number;
  mem_available_bytes?: number;
  disk_path?: string;
  disk_total_bytes?: number;
  disk_free_bytes?: number;
  interfaces?: NodeInterface[];
  collected_at?: string;
};

type NodeInterface = {
  name: string;
  addresses?: string[];
  mtu?: number;
  state?: string;
  speed_mbps?: number;
  rx_bytes?: number;
  tx_bytes?: number;
  virtual?: boolean;
};

const EMPTY_STATS: NodeStats = { nodes: 0, online: 0, active_leases: 0, running_runs: 0 };
const PINNED_DIGEST = /^sha256:[0-9a-f]{64}$/;

export default function ScanNodesPage() {
  const [nodes, setNodes] = React.useState<ScanNode[]>([]);
  const [autoUpgrade, setAutoUpgrade] = React.useState<ScanNodeAutoUpgrade | null>(null);
  const [tokens, setTokens] = React.useState<ScanRegistrationToken[]>([]);
  const [enginePacks, setEnginePacks] = React.useState<ScanEnginePack[]>([]);
  const [stats, setStats] = React.useState<NodeStats>(EMPTY_STATS);
  const [loading, setLoading] = React.useState(true);
  const [statusFilter, setStatusFilter] = React.useState("all");
  const [kindFilter, setKindFilter] = React.useState("all");
  const [desiredFilter, setDesiredFilter] = React.useState("all");
  const [engineFilter, setEngineFilter] = React.useState("all");
  const [deployOpen, setDeployOpen] = React.useState(false);
  const [architectureOpen, setArchitectureOpen] = React.useState(false);
  const [eventNode, setEventNode] = React.useState<ScanNode | null>(null);
  const [decommissionNode, setDecommissionNode] = React.useState<ScanNode | null>(null);
  const [rotateNode, setRotateNode] = React.useState<ScanNode | null>(null);
  const [upgradeNode, setUpgradeNode] = React.useState<ScanNode | null>(null);
  const [deleteToken, setDeleteToken] = React.useState<ScanRegistrationToken | null>(null);
  const [revokeToken, setRevokeToken] = React.useState<ScanRegistrationToken | null>(null);
  const [purgeOpen, setPurgeOpen] = React.useState(false);
  const [confirmBusy, setConfirmBusy] = React.useState(false);
  const [rotatedToken, setRotatedToken] = React.useState("");
  const [rotating, setRotating] = React.useState(false);
  const [labelsNode, setLabelsNode] = React.useState<ScanNode | null>(null);
  const [labelsDraft, setLabelsDraft] = React.useState("");
  const [savingLabels, setSavingLabels] = React.useState(false);
  const [renameNode, setRenameNode] = React.useState<ScanNode | null>(null);
  const [showTokenHistory, setShowTokenHistory] = React.useState(false);

  const load = React.useCallback(async () => {
    try {
      const [nodeResp, tokenResp, packResp] = await Promise.all([
        api.scanNodes(),
        api.scanRegistrationTokens(),
        api.scanEnginePacks(),
      ]);
      setNodes(nodeResp.nodes ?? []);
      setStats(nodeResp.stats ?? EMPTY_STATS);
      setAutoUpgrade(nodeResp.auto_upgrade ?? null);
      setTokens(tokenResp.tokens ?? []);
      setEnginePacks(packResp.engine_packs ?? []);
    } catch (err) {
      toast.error(t("Failed to load scan nodes: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);
  React.useEffect(() => setVisibleInterval(load, 5000), [load]);

  const engines = React.useMemo(() => {
    const out = new Set<string>();
    for (const pack of enginePacks) out.add(pack.engine);
    for (const node of nodes) {
      for (const engine of capabilitiesOf(node).engines ?? []) out.add(engine);
    }
    return [...out].sort();
  }, [enginePacks, nodes]);

  const existingNodeIDs = React.useMemo(() => new Set(nodes.map((node) => node.id)), [nodes]);

  const tokenBuckets = React.useMemo(() => {
    const active: ScanRegistrationToken[] = [];
    const inactive: ScanRegistrationToken[] = [];
    for (const token of tokens) {
      (tokenState(token) === "active" ? active : inactive).push(token);
    }
    const newestFirst = (a: ScanRegistrationToken, b: ScanRegistrationToken) => b.id - a.id;
    return { active: active.sort(newestFirst), inactive: inactive.sort(newestFirst) };
  }, [tokens]);

  const filtered = React.useMemo(
    () =>
      nodes.filter((node) => {
        if (statusFilter !== "all" && node.status !== statusFilter) return false;
        if (kindFilter !== "all" && node.kind !== kindFilter) return false;
        if (desiredFilter !== "all" && node.desired_state !== desiredFilter) return false;
        if (engineFilter !== "all" && !(capabilitiesOf(node).engines ?? []).includes(engineFilter)) return false;
        return true;
      }),
    [nodes, statusFilter, kindFilter, desiredFilter, engineFilter],
  );

  const counts = React.useMemo(() => {
    const out = { local: 0, remote: 0, degraded: 0, offline: 0, disabled: 0 };
    for (const node of nodes) {
      if (node.kind === "local") out.local++;
      else out.remote++;
      if (node.status === "degraded") out.degraded++;
      if (node.status === "offline") out.offline++;
      if (node.desired_state === "disabled") out.disabled++;
    }
    return out;
  }, [nodes]);

  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn();
      toast.success(ok);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    }
  };

  const deleteTokenRecord = async (token: ScanRegistrationToken) => {
    setConfirmBusy(true);
    try {
      await api.scanDeleteRegistrationToken(token.id);
      toast.success(t("Registration token record deleted"));
      setDeleteToken(null);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setConfirmBusy(false);
    }
  };

  const purgeTokenRecords = async () => {
    setConfirmBusy(true);
    try {
      const resp = await api.scanPurgeRegistrationTokens();
      toast.success(t("Deleted {count} inactive token records", { count: resp.deleted }));
      setShowTokenHistory(false);
      setPurgeOpen(false);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setConfirmBusy(false);
    }
  };

  const revokeTokenRecord = async (token: ScanRegistrationToken) => {
    setConfirmBusy(true);
    try {
      await api.scanRevokeRegistrationToken(token.id);
      toast.success(t("Registration token revoked"));
      setRevokeToken(null);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setConfirmBusy(false);
    }
  };

  return (
    <div>
      <PageHeader
        className="mb-5"
        title={t("Scan nodes")}
        description={t(
          "The built-in local node is ready without enrollment. Remote nodes pull work with a short-lived, single-use token and never receive database credentials.",
        )}
        actions={
          <>
            <RefreshButton busy={loading} onClick={() => void load()} />
            <Button variant="outline" size="sm" onClick={() => setArchitectureOpen(true)}>
              <NetworkIcon className="size-4" /> {t("System architecture")}
            </Button>
            <Button size="sm" onClick={() => setDeployOpen(true)}>
              <PlusIcon className="size-4" /> {t("Deploy remote node")}
            </Button>
          </>
        }
      />

      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
        <StatCard
          label={t("Nodes")}
          value={stats.nodes}
          detail={`${counts.local} ${t("local")} · ${counts.remote} ${t("remote")}`}
          icon={<ServerIcon className="size-4" />}
          tone="primary"
        />
        <StatCard
          label={t("Online")}
          value={stats.online}
          detail={`${counts.degraded} ${t("degraded")}`}
          icon={<ActivityIcon className="size-4" />}
          tone="emerald"
        />
        <StatCard
          label={t("Active leases")}
          value={stats.active_leases}
          detail={`${stats.running_runs} ${t("running runs")}`}
          icon={<CpuIcon className="size-4" />}
          tone="sky"
        />
        <StatCard
          label={t("Offline")}
          value={counts.offline}
          detail={t("heartbeat older than 30s")}
          icon={<ServerOffIcon className="size-4" />}
          tone="amber"
        />
        <StatCard
          label={t("Disabled")}
          value={counts.disabled}
          detail={t("operator intent")}
          icon={<PowerIcon className="size-4" />}
          tone="muted"
        />
      </div>

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <FilterSelect
          value={statusFilter}
          onChange={setStatusFilter}
          placeholder={t("Status")}
          options={[
            ["all", t("All statuses")],
            ["online", t("Online")],
            ["degraded", t("Degraded")],
            ["offline", t("Offline")],
            ["unknown", t("Unknown")],
          ]}
        />
        <FilterSelect
          value={kindFilter}
          onChange={setKindFilter}
          placeholder={t("Node kind")}
          options={[
            ["all", t("All node kinds")],
            ["local", t("Local")],
            ["remote", t("Remote")],
          ]}
        />
        <FilterSelect
          value={desiredFilter}
          onChange={setDesiredFilter}
          placeholder={t("Desired state")}
          options={[
            ["all", t("All desired states")],
            ["active", t("Active")],
            ["draining", t("Draining")],
            ["maintenance", t("Maintenance")],
            ["disabled", t("Disabled")],
          ]}
        />
        <FilterSelect
          value={engineFilter}
          onChange={setEngineFilter}
          placeholder={t("Engine capability")}
          options={[["all", t("All engines")], ...engines.map((engine) => [engine, engine] as [string, string])]}
        />
        {autoUpgrade && <AutoUpgradeBadge settings={autoUpgrade} />}
        <span className="text-muted-foreground text-xs">{t("{count} nodes", { count: filtered.length })}</span>
      </div>

      {loading ? (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-56 rounded-xl" />
          ))}
        </div>
      ) : filtered.length === 0 ? (
        <div className="space-y-3">
          <Card>
            <CardContent className="flex flex-col items-center gap-3 py-14 text-center">
              <ServerIcon className="size-10 text-muted-foreground/50" />
              <div>
                <p className="font-medium">{t("No nodes match these filters")}</p>
                <p className="mt-1 text-muted-foreground text-sm">
                  {t("Clear the filters, or deploy a remote extension node.")}
                </p>
              </div>
            </CardContent>
          </Card>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            <AddNodeCard onClick={() => setDeployOpen(true)} />
          </div>
        </div>
      ) : (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {filtered.map((node) => (
            <NodeCard
              key={node.id}
              node={node}
              autoUpgradeReady={!!autoUpgrade?.enabled && !!autoUpgrade?.ready}
              onEvents={() => setEventNode(node)}
              onAction={(action, ok) => act(() => api.scanNodeAction(node.id, action), ok)}
              onDecommission={() => setDecommissionNode(node)}
              onRotate={() => {
                setRotatedToken("");
                setRotateNode(node);
              }}
              onUpgrade={() => setUpgradeNode(node)}
              onEditLabels={() => {
                setLabelsDraft(formatLabelInput(node.labels));
                setLabelsNode(node);
              }}
              onRename={() => setRenameNode(node)}
            />
          ))}
          <AddNodeCard onClick={() => setDeployOpen(true)} />
        </div>
      )}

      <Card className="mt-5 gap-0 py-0">
        <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3 border-b px-5 py-4">
          <div className="min-w-0">
            <CardTitle className="flex items-center gap-2 text-base">
              <KeyRoundIcon className="size-4" /> {t("Registration tokens")}
              {tokenBuckets.active.length > 0 && (
                <Badge
                  variant="outline"
                  className="border-emerald-500/20 bg-emerald-500/10 text-[10px] text-emerald-600 dark:text-emerald-400"
                >
                  {t("Active")} {tokenBuckets.active.length}
                </Badge>
              )}
            </CardTitle>
            <p className="mt-1 max-w-3xl text-muted-foreground text-xs">
              {t(
                "Tokens are hashed at rest, expire quickly, are single-use by default, and can be revoked before first use.",
              )}
            </p>
          </div>
          {tokenBuckets.inactive.length > 0 && (
            <Button variant="outline" size="sm" className="h-8 gap-1.5 text-xs" onClick={() => setPurgeOpen(true)}>
              <Trash2Icon className="size-3.5" />
              {t("Clean up inactive")}
            </Button>
          )}
        </CardHeader>
        <CardContent className="p-0">
          {tokenBuckets.active.length === 0 ? (
            <div className="flex flex-col items-center gap-2 px-5 py-8 text-center">
              <span className="flex size-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
                <KeyRoundIcon className="size-4" />
              </span>
              <p className="text-sm font-medium">
                {tokens.length === 0 ? t("No registration tokens yet.") : t("No active registration tokens.")}
              </p>
              <p className="max-w-md text-xs text-muted-foreground">
                {t("Create one while deploying a remote node; it is shown only once.")}
              </p>
              <Button variant="outline" size="sm" className="mt-1 gap-1.5" onClick={() => setDeployOpen(true)}>
                <PlusIcon className="size-3.5" />
                {t("Deploy remote node")}
              </Button>
            </div>
          ) : (
            <>
              <div className="hidden grid-cols-[minmax(0,1.6fr)_7rem_5rem_9rem_9rem_4.5rem] items-center gap-4 border-b bg-muted/30 px-5 py-2 text-[10px] font-medium text-muted-foreground uppercase tracking-wide md:grid">
                <span>{t("Token")}</span>
                <span>{t("Status")}</span>
                <span>{t("Uses")}</span>
                <span>{t("Expires")}</span>
                <span>{t("Created")}</span>
                <span className="text-right">{t("Actions")}</span>
              </div>
              <div className="divide-y">
                {tokenBuckets.active.map((token) => (
                  <TokenRow key={token.id} token={token} onRevoke={() => setRevokeToken(token)} />
                ))}
              </div>
            </>
          )}
          {tokenBuckets.inactive.length > 0 && (
            <div className="border-t">
              <button
                type="button"
                className="flex w-full items-center gap-2 px-5 py-2.5 text-left text-xs text-muted-foreground transition-colors hover:bg-muted/30"
                onClick={() => setShowTokenHistory((value) => !value)}
              >
                <ChevronDownIcon className={cn("size-3.5 transition-transform", showTokenHistory && "rotate-180")} />
                <span className="font-medium">{t("Inactive tokens")}</span>
                <Badge variant="outline" className="text-[10px]">
                  {tokenBuckets.inactive.length}
                </Badge>
                <span className="ml-auto">{showTokenHistory ? t("Collapse") : t("Expand")}</span>
              </button>
              {showTokenHistory && (
                <div className="divide-y border-t bg-muted/10">
                  {tokenBuckets.inactive.map((token) => (
                    <TokenRow key={token.id} token={token} onDelete={() => setDeleteToken(token)} />
                  ))}
                </div>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      <DeployDialog
        open={deployOpen}
        onOpenChange={setDeployOpen}
        enginePacks={enginePacks}
        existingNodeIDs={existingNodeIDs}
        onEnrolled={async () => {
          await load();
        }}
      />

      <ScanArchitectureDialog
        open={architectureOpen}
        onOpenChange={setArchitectureOpen}
        nodes={nodes}
        engines={engines}
        onDeploy={() => {
          setArchitectureOpen(false);
          setDeployOpen(true);
        }}
      />

      <NodeEventsDialog node={eventNode} onOpenChange={(open) => !open && setEventNode(null)} />

      <UpgradeNodeDialog
        node={upgradeNode}
        enginePacks={enginePacks}
        onOpenChange={(open) => !open && setUpgradeNode(null)}
        onQueued={async () => {
          setUpgradeNode(null);
          await load();
        }}
      />

      <Dialog
        open={!!rotateNode}
        onOpenChange={(open) => {
          if (!open) {
            setRotateNode(null);
            setRotatedToken("");
          }
        }}
      >
        <DialogContent className="max-w-lg gap-0 overflow-hidden p-0">
          <div className="flex items-start gap-3 border-b bg-muted/20 px-5 py-4">
            <span className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-amber-500/10 text-amber-600 ring-1 ring-amber-500/20 dark:text-amber-400">
              <KeyRoundIcon className="size-4" />
            </span>
            <div className="min-w-0 flex-1 pr-6">
              <DialogHeader className="gap-1 text-left">
                <DialogTitle className="text-base">{t("Rotate node token")}</DialogTitle>
                <DialogDescription className="text-[11px] leading-relaxed">
                  {rotatedToken
                    ? t("This is the only time the token is shown. Store it securely.")
                    : t(
                        "Rotating the token invalidates the current token immediately. Deploy the new token to the node and restart it.",
                      )}
                </DialogDescription>
              </DialogHeader>
            </div>
          </div>
          <div className="px-5 py-4">
            {rotatedToken ? (
              <div className="space-y-2">
                <Label className="text-xs">{t("New node token")}</Label>
                <div className="flex gap-2">
                  <Input readOnly value={rotatedToken} className="h-9 font-mono text-xs" />
                  <Button
                    variant="outline"
                    onClick={async () => {
                      if (await copyText(rotatedToken)) toast.success(t("Token copied"));
                      else toast.error(t("Copy failed; select the text manually to copy"));
                    }}
                  >
                    <CopyIcon className="size-4" /> {t("Copy")}
                  </Button>
                </div>
              </div>
            ) : (
              <div className="flex items-start gap-3 rounded-xl border border-amber-500/25 bg-amber-500/[0.07] p-3.5">
                <CircleAlertIcon className="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400" />
                <div className="min-w-0">
                  <p className="text-xs font-medium">{rotateNode?.name}</p>
                  <p className="mt-1 text-[11px] leading-relaxed text-muted-foreground">
                    {t("The node will stop authenticating until the new token is deployed.")}
                  </p>
                </div>
              </div>
            )}
          </div>
          <div className="flex justify-end gap-2 border-t bg-muted/20 px-5 py-3">
            <Button
              variant="outline"
              onClick={() => {
                setRotateNode(null);
                setRotatedToken("");
              }}
            >
              {rotatedToken ? t("Close") : t("Cancel")}
            </Button>
            {!rotatedToken && (
              <Button
                disabled={rotating}
                onClick={async () => {
                  const node = rotateNode;
                  if (!node) return;
                  setRotating(true);
                  try {
                    const result = await api.scanRotateNodeToken(node.id);
                    setRotatedToken(result.node_token);
                    toast.success(t("Node token rotated"));
                    await load();
                  } catch (err) {
                    toast.error(t("Failed to rotate node token: {error}", { error: (err as Error).message }));
                  } finally {
                    setRotating(false);
                  }
                }}
              >
                <KeyRoundIcon className="size-4" /> {t("Rotate token")}
              </Button>
            )}
          </div>
        </DialogContent>
      </Dialog>

      <RenameNodeDialog
        node={renameNode}
        onClose={() => setRenameNode(null)}
        onRenamed={() => {
          setRenameNode(null);
          void load();
        }}
      />

      <Dialog
        open={!!labelsNode}
        onOpenChange={(open) => {
          if (!open) setLabelsNode(null);
        }}
      >
        <DialogContent className="max-w-lg gap-0 overflow-hidden p-0">
          <div className="flex items-start gap-3 border-b bg-muted/20 px-5 py-4">
            <span className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary ring-1 ring-primary/15">
              <Settings2Icon className="size-4" />
            </span>
            <div className="min-w-0 flex-1 pr-6">
              <DialogHeader className="gap-1 text-left">
                <DialogTitle className="text-base">{t("Edit node labels")}</DialogTitle>
                <DialogDescription className="text-[11px] leading-relaxed">
                  {t(
                    "Labels control placement and egress. Set egress=proxy-a to mark the node as proxy-backed, or egress=direct for direct egress.",
                  )}
                </DialogDescription>
              </DialogHeader>
            </div>
          </div>
          <div className="px-5 py-4">
            <div className="grid gap-1.5">
              <Label className="text-xs">{t("Labels")}</Label>
              <Input
                value={labelsDraft}
                onChange={(event) => setLabelsDraft(event.target.value)}
                className="h-9 font-mono text-xs"
                placeholder="region=hk,egress=proxy-a"
              />
              <p className="text-[11px] leading-relaxed text-muted-foreground">
                {t(
                  "Comma-separated key=value pairs. Changing egress applies to the next lease; work already running keeps its label.",
                )}
              </p>
            </div>
          </div>
          <div className="flex justify-end gap-2 border-t bg-muted/20 px-5 py-3">
            <Button variant="outline" onClick={() => setLabelsNode(null)}>
              {t("Cancel")}
            </Button>
            <Button
              disabled={savingLabels}
              onClick={() => {
                const node = labelsNode;
                if (!node) return;
                const labels = parseLabelInput(labelsDraft);
                if (!labels) {
                  toast.error(t("Labels must be comma-separated key=value pairs."));
                  return;
                }
                setSavingLabels(true);
                api
                  .scanUpdateNodeLabels(node.id, labels)
                  .then(() => {
                    toast.success(t("Node labels updated"));
                    setLabelsNode(null);
                    void load();
                  })
                  .catch((err) =>
                    toast.error(t("Failed to update node labels: {error}", { error: (err as Error).message })),
                  )
                  .finally(() => setSavingLabels(false));
              }}
            >
              {savingLabels ? t("Saving…") : t("Save labels")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={!!decommissionNode} onOpenChange={(open) => !open && setDecommissionNode(null)}>
        <DialogContent className="max-w-lg gap-0 overflow-hidden p-0">
          <div className="flex items-start gap-3 border-b bg-muted/20 px-5 py-4">
            <span className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-destructive/10 text-destructive ring-1 ring-destructive/20">
              <Trash2Icon className="size-4" />
            </span>
            <div className="min-w-0 flex-1 pr-6">
              <DialogHeader className="gap-1 text-left">
                <DialogTitle className="text-base">{t("Decommission remote node")}</DialogTitle>
                <DialogDescription className="text-[11px] leading-relaxed">
                  {t(
                    "This removes the node registration and token. Historical jobs and artifacts remain. The built-in local node cannot be decommissioned.",
                  )}
                </DialogDescription>
              </DialogHeader>
            </div>
          </div>
          <div className="px-5 py-4">
            <div className="flex items-start gap-3 rounded-xl border border-destructive/25 bg-destructive/[0.05] p-3.5">
              <CircleAlertIcon className="mt-0.5 size-4 shrink-0 text-destructive" />
              <div className="min-w-0">
                <p className="text-xs font-medium">{decommissionNode?.name}</p>
                <p className="mt-1 text-[11px] leading-relaxed text-muted-foreground">
                  {t("The node must not be actively executing work. Drain it first when possible.")}
                </p>
              </div>
            </div>
          </div>
          <div className="flex justify-end gap-2 border-t bg-muted/20 px-5 py-3">
            <Button variant="outline" onClick={() => setDecommissionNode(null)}>
              {t("Cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                const node = decommissionNode;
                setDecommissionNode(null);
                if (node) void act(() => api.scanDecommissionNode(node.id), t("Node decommissioned"));
              }}
            >
              <Trash2Icon className="size-4" /> {t("Decommission")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!revokeToken}
        onOpenChange={(open) => !open && setRevokeToken(null)}
        title={t("Revoke registration token")}
        description={t(
          "Revocation blocks new enrollments with this token. A node that already registered keeps its own node token and stays online.",
        )}
        confirmLabel={t("Revoke")}
        busy={confirmBusy}
        onConfirm={() => revokeToken && void revokeTokenRecord(revokeToken)}
      >
        {revokeToken && <TokenRecordSummary token={revokeToken} />}
      </ConfirmDialog>

      <ConfirmDialog
        open={!!deleteToken}
        onOpenChange={(open) => !open && setDeleteToken(null)}
        title={t("Delete registration token record")}
        description={t(
          "This only removes the historical record. It does not affect nodes that already registered with it.",
        )}
        confirmLabel={t("Delete")}
        busy={confirmBusy}
        destructive
        onConfirm={() => deleteToken && void deleteTokenRecord(deleteToken)}
      >
        {deleteToken && <TokenRecordSummary token={deleteToken} />}
      </ConfirmDialog>

      <ConfirmDialog
        open={purgeOpen}
        onOpenChange={setPurgeOpen}
        title={t("Clean up inactive token records")}
        description={t(
          "Deletes every expired, revoked and used record. Active tokens are kept, and registered nodes keep working.",
        )}
        confirmLabel={t("Delete {count} records", { count: tokenBuckets.inactive.length })}
        busy={confirmBusy}
        destructive
        onConfirm={() => void purgeTokenRecords()}
      >
        <div className="rounded-lg border bg-muted/20 px-3 py-2 text-xs">
          <span className="tabular-nums">{tokenBuckets.inactive.length}</span>{" "}
          {t("records: {expired} expired, {revoked} revoked, {used} used", {
            expired: tokenBuckets.inactive.filter((token) => tokenState(token) === "expired").length,
            revoked: tokenBuckets.inactive.filter((token) => tokenState(token) === "revoked").length,
            used: tokenBuckets.inactive.filter((token) => tokenState(token) === "used").length,
          })}
        </div>
      </ConfirmDialog>
    </div>
  );
}

function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  busy,
  destructive,
  onConfirm,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  confirmLabel: string;
  busy: boolean;
  destructive?: boolean;
  onConfirm: () => void;
  children?: React.ReactNode;
}) {
  return (
    <AlertDialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {children}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t("Cancel")}</AlertDialogCancel>
          <AlertDialogAction
            disabled={busy}
            className={cn(destructive && "bg-destructive text-white hover:bg-destructive/90")}
            onClick={(event) => {
              event.preventDefault();
              onConfirm();
            }}
          >
            {busy ? t("Working…") : confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

function TokenRecordSummary({ token }: { token: ScanRegistrationToken }) {
  return (
    <div className="rounded-lg border bg-muted/20 px-3 py-2 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        <span className="truncate font-medium">{token.name_hint || t("Unnamed token")}</span>
        <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
          #{token.id}
        </span>
        <TokenStatusBadge token={token} />
      </div>
      <p className="mt-1 text-[11px] text-muted-foreground">
        {t("{used}/{max} uses · expires {time}", {
          used: token.used_count,
          max: token.max_uses,
          time: formatShortDateTime(token.expires_at),
        })}
      </p>
    </div>
  );
}

function StatCard({
  label,
  value,
  detail,
  icon,
  tone,
}: {
  label: string;
  value: number;
  detail: string;
  icon: React.ReactNode;
  tone: "primary" | "emerald" | "sky" | "amber" | "muted";
}) {
  const tones = {
    primary: {
      icon: "bg-primary/10 text-primary",
      pill: "bg-primary/10 text-primary",
      bar: "bg-primary/50",
    },
    emerald: {
      icon: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
      pill: "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
      bar: "bg-emerald-500/50",
    },
    sky: {
      icon: "bg-sky-500/10 text-sky-600 dark:text-sky-400",
      pill: "bg-sky-500/10 text-sky-700 dark:text-sky-300",
      bar: "bg-sky-500/50",
    },
    amber: {
      icon: "bg-amber-500/10 text-amber-600 dark:text-amber-400",
      pill: "bg-amber-500/10 text-amber-700 dark:text-amber-300",
      bar: "bg-amber-500/50",
    },
    muted: {
      icon: "bg-muted text-muted-foreground",
      pill: "bg-muted text-muted-foreground",
      bar: "bg-muted-foreground/30",
    },
  }[tone];

  return (
    <Card className="relative overflow-hidden border-border/60 py-0 transition-colors hover:bg-muted/20">
      <CardContent className="flex items-center gap-3 px-3.5 py-3">
        <span className={cn("flex size-9 shrink-0 items-center justify-center rounded-xl", tones.icon)}>{icon}</span>
        <div className="min-w-0 flex-1">
          <div className="flex items-center justify-between gap-2">
            <p className="truncate text-[10px] text-muted-foreground">{label}</p>
            <span className={cn("max-w-[65%] truncate rounded-full px-1.5 py-0.5 text-[9px]", tones.pill)}>
              {detail}
            </span>
          </div>
          <p className="mt-1 font-semibold text-xl tabular-nums leading-none">{value}</p>
        </div>
      </CardContent>
      <div className={cn("absolute inset-x-0 bottom-0 h-px", tones.bar)} />
    </Card>
  );
}

function AddNodeCard({ onClick }: { onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="group flex min-h-[260px] flex-col items-center justify-center gap-4 rounded-xl border border-dashed bg-muted/[0.06] p-6 text-center transition-colors hover:border-primary/40 hover:bg-primary/[0.03]"
    >
      <div className="relative flex size-14 items-center justify-center rounded-2xl border bg-muted/30 text-muted-foreground transition-colors group-hover:border-primary/30 group-hover:text-primary">
        <ServerIcon className="size-6" />
        <span className="absolute -right-1 -bottom-1 flex size-5 items-center justify-center rounded-full border bg-background">
          <PlusIcon className="size-3" />
        </span>
      </div>
      <div>
        <p className="font-medium text-sm">{t("Add agent node")}</p>
        <p className="mt-1 text-muted-foreground text-xs">{t("Deploy a new execution node to the scan cluster")}</p>
      </div>
      <span className="font-medium text-primary text-xs underline-offset-4 group-hover:underline">
        {t("Open installer")}
      </span>
    </button>
  );
}

function FilterSelect({
  value,
  onChange,
  placeholder,
  options,
}: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  options: [string, string][];
}) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger className="h-8 w-[170px] text-xs">
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {options.map(([optionValue, label]) => (
          <SelectItem key={optionValue} value={optionValue}>
            {label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function AutoUpgradeBadge({ settings }: { settings: ScanNodeAutoUpgrade }) {
  const label = !settings.enabled
    ? t("Auto-upgrade off")
    : settings.ready
      ? t("Auto-upgrade on")
      : t("Auto-upgrade not configured");
  const detail = !settings.enabled
    ? t("Automatic upgrades are disabled. Use the manual Upgrade action.")
    : settings.ready
      ? t(
          "Remote nodes upgrade automatically when idle. They enter maintenance during the upgrade and resume when the new build reports back.",
        )
      : t("Automatic upgrades need a pinned scan-engine image and digest.");
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge
          variant="outline"
          className={cn(
            "cursor-help gap-1 text-[10px]",
            !settings.enabled
              ? "text-muted-foreground"
              : settings.ready
                ? "border-emerald-500/25 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
                : "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400",
          )}
          tabIndex={0}
        >
          <ArrowUpCircleIcon className="size-3" />
          {label}
        </Badge>
      </TooltipTrigger>
      <TooltipContent className="max-w-72">{detail}</TooltipContent>
    </Tooltip>
  );
}

function NodeCard({
  node,
  autoUpgradeReady,
  onEvents,
  onAction,
  onDecommission,
  onRotate,
  onUpgrade,
  onEditLabels,
  onRename,
}: {
  node: ScanNode;
  autoUpgradeReady: boolean;
  onEvents: () => void;
  onAction: (action: "disable" | "enable" | "drain" | "maintenance" | "resume", ok: string) => void;
  onDecommission: () => void;
  onRotate: () => void;
  onUpgrade: () => void;
  onEditLabels: () => void;
  onRename: () => void;
}) {
  const caps = capabilitiesOf(node);
  const health = node.health;
  const labels = Object.entries((node.labels ?? {}) as Record<string, unknown>).filter(([, value]) => value !== "");
  const lastHeartbeat = relativeTime(node.last_heartbeat);
  const maxConcurrency = caps.max_concurrency ?? node.max_concurrency;
  const workload = node.workload ?? { active_work_items: 0, running: 0, leased: 0, active_jobs: 0 };
  const effectiveCapacity = health?.effective_concurrency ?? maxConcurrency;
  const activeWork = workload.active_work_items;
  const loadPct =
    effectiveCapacity > 0
      ? Math.min(100, Math.round((activeWork / effectiveCapacity) * 100))
      : activeWork > 0
        ? 100
        : 0;
  const claimable = node.status === "online" && node.desired_state === "active" && !node.deleted_at;
  const loadState = !claimable
    ? "unavailable"
    : effectiveCapacity <= 0
      ? "blocked"
      : activeWork <= 0
        ? "idle"
        : activeWork >= effectiveCapacity
          ? "full"
          : "working";
  const loadLabel =
    loadState === "unavailable"
      ? t("Unavailable")
      : loadState === "blocked"
        ? t("No capacity")
        : loadState === "idle"
          ? t("Idle")
          : loadState === "full"
            ? t("Full load")
            : t("Working");
  const drift = !!health?.version_drift;
  const automaticCommand = node.last_command?.requested_by === "system:auto-upgrade";
  const offline = node.status === "offline";
  const localNote = t(
    "Runs on the control-plane host. It is built in, cannot be deleted, and shares CPU, memory and disk with Suncrow.",
  );

  return (
    <Card className={cn("overflow-hidden", node.kind === "local" && "border-primary/25")}>
      <CardHeader className="gap-2 pb-2">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0 flex-1">
            <CardTitle className="flex min-w-0 flex-wrap items-center gap-2 text-base">
              <span className="truncate">{node.name}</span>
              {node.kind === "remote" && (
                <Tooltip>
                  <TooltipTrigger asChild>
                    <button
                      type="button"
                      aria-label={t("Rename node")}
                      onClick={onRename}
                      className="-mx-0.5 inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                    >
                      <PencilIcon className="size-3.5" />
                    </button>
                  </TooltipTrigger>
                  <TooltipContent>{t("Rename node")}</TooltipContent>
                </Tooltip>
              )}
              <span className="font-mono text-muted-foreground text-xs">#{node.id}</span>
              {node.kind === "local" ? (
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Badge variant="default" className="cursor-help text-[10px]" tabIndex={0}>
                      {t("Local")}
                    </Badge>
                  </TooltipTrigger>
                  <TooltipContent className="max-w-64">{localNote}</TooltipContent>
                </Tooltip>
              ) : (
                <Badge variant="outline" className="text-[10px]">
                  {t("Remote")}
                </Badge>
              )}
              <ScanNodeStatusBadge status={node.status} />
              <DesiredStateBadge state={node.desired_state} />
              <Badge
                variant="outline"
                className={cn(
                  "text-[10px]",
                  loadState === "working"
                    ? "border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-400"
                    : loadState === "full"
                      ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
                      : loadState === "blocked"
                        ? "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400"
                        : "text-muted-foreground",
                )}
              >
                <ActivityIcon className="size-3" />
                {loadLabel}
              </Badge>
              {health && health.resource_state !== "ok" && health.resource_state !== "unknown" && (
                <Badge
                  variant="outline"
                  className={cn(
                    "text-[10px]",
                    health.resource_state === "critical"
                      ? "border-destructive/30 bg-destructive/10 text-destructive"
                      : "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400",
                  )}
                >
                  <TriangleAlertIcon className="size-3" />
                  {health.resource_state === "critical" ? t("Resource critical") : t("Resource pressure")}
                </Badge>
              )}
            </CardTitle>
            <p className="mt-1 text-[10px] text-muted-foreground">
              {node.managed_by} · {t("instance")} {node.instance_id ? node.instance_id.slice(0, 12) : "—"}
              {health
                ? ` · ${t("{effective}/{configured} effective slots", {
                    effective: health.effective_concurrency,
                    configured: health.configured_concurrency,
                  })}`
                : ""}
            </p>
            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
              <span className="text-[10px] text-muted-foreground">{t("Version")}</span>
              <Badge variant="outline" className="font-mono text-[10px]">
                {node.version || t("unknown")}
              </Badge>
              {drift ? (
                <>
                  <span className="text-[10px] text-muted-foreground">→</span>
                  <Badge
                    variant="outline"
                    className="border-amber-500/30 bg-amber-500/10 font-mono text-[10px] text-amber-700 dark:text-amber-400"
                  >
                    {health?.expected_version}
                  </Badge>
                  <span className="text-[10px] text-amber-700 dark:text-amber-400">
                    {node.kind === "local"
                      ? t("Waiting for the deploy to rebuild this node")
                      : autoUpgradeReady
                        ? t("Auto-upgrade when idle")
                        : t("Upgrade available")}
                  </span>
                </>
              ) : node.kind === "local" ? (
                <span className="text-[10px] text-muted-foreground">{t("Follows the control-plane version")}</span>
              ) : node.version ? (
                <span className="flex items-center gap-1 text-[10px] text-emerald-600 dark:text-emerald-400">
                  <CheckIcon className="size-3" /> {t("Up to date")}
                </span>
              ) : (
                <span className="text-[10px] text-muted-foreground">{t("Version not reported")}</span>
              )}
              {node.kind === "remote" && (
                <>
                  <span aria-hidden="true" className="mx-0.5 h-3 w-px bg-border" />
                  <span className="text-[10px] text-muted-foreground">{t("Control plane")}</span>
                  <Badge
                    variant="outline"
                    className="max-w-[16rem] truncate font-mono text-[10px]"
                    title={node.control_plane_url ? node.control_plane_url : t("Not reported")}
                  >
                    {node.control_plane_url ? node.control_plane_url : t("Not reported")}
                  </Badge>
                  {health?.control_plane_drift && health.expected_control_plane_url && (
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <Badge
                          variant="outline"
                          className="cursor-help border-amber-500/30 bg-amber-500/10 text-[10px] text-amber-700 dark:text-amber-400"
                          tabIndex={0}
                        >
                          <TriangleAlertIcon className="size-3" />
                          {t("Endpoint drift")}
                        </Badge>
                      </TooltipTrigger>
                      <TooltipContent className="max-w-[28rem] break-all">
                        {t("Expected: {url}", { url: health.expected_control_plane_url })}
                      </TooltipContent>
                    </Tooltip>
                  )}
                </>
              )}
            </div>
          </div>
          <div className="flex shrink-0 flex-col items-end gap-1 border-l pl-3 text-right text-[10px] text-muted-foreground">
            <span className="inline-flex items-center gap-1.5">
              <span
                className={cn(
                  "size-1.5 shrink-0 rounded-full",
                  offline ? "bg-muted-foreground/40" : "bg-emerald-500 shadow-[0_0_0_2px] shadow-emerald-500/15",
                )}
              />
              <span>{t("Heartbeat")}</span>
              <span className="font-medium text-foreground tabular-nums">{lastHeartbeat}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <ClockIcon className="size-3 shrink-0" />
              <span>{t("Registered")}</span>
              <ScanTime value={node.registered_at} className="text-[10px] text-foreground/80" />
            </span>
          </div>
        </div>
      </CardHeader>
      <CardContent className="flex flex-1 flex-col gap-2">
        <div className="grid grid-cols-2 gap-2">
          <Field label={t("Architecture")} value={caps.arch ?? "—"} />
          <Field label={t("Runtime")} value={caps.runtime ?? "—"} />
          <Field label={t("Concurrency")} value={`${maxConcurrency} ${t("slots")}`} />
          <Field label={t("Egress")} value={caps.egress_mode ?? "—"} />
        </div>

        <div>
          <div className="mb-1 flex items-center justify-between text-[10px] text-muted-foreground">
            <span className="inline-flex items-center gap-1.5">
              <ActivityIcon className="size-3" />
              {t("Current load")}
              <span className="font-medium text-foreground tabular-nums">
                {activeWork}/{Math.max(0, effectiveCapacity)} {t("slots")}
              </span>
            </span>
            <span className="tabular-nums">{loadPct}%</span>
          </div>
          <Progress value={loadPct} className="h-1.5" />
          <div className="mt-1 flex flex-wrap items-center gap-x-1.5 text-[10px] text-muted-foreground">
            <span>{t("{count} active jobs", { count: workload.active_jobs })}</span>
            <span aria-hidden="true">·</span>
            <span>{t("{count} running", { count: workload.running })}</span>
            {workload.leased > 0 ? (
              <>
                <span aria-hidden="true">·</span>
                <span>{t("{count} starting", { count: workload.leased })}</span>
              </>
            ) : null}
          </div>
        </div>

        <div>
          <div className="mb-1 flex items-center justify-between text-[10px] text-muted-foreground">
            <span className="flex items-center gap-1">
              {t("Effective capacity")}
              {health?.concurrency_mode === "auto" ? (
                <span className="rounded border px-1 text-[9px] uppercase leading-4">{t("Auto")}</span>
              ) : null}
            </span>
            <span className="tabular-nums">
              {health?.effective_concurrency ?? maxConcurrency}/{health?.configured_concurrency ?? maxConcurrency}
            </span>
          </div>
          <Progress
            value={Math.min(
              100,
              ((health?.effective_concurrency ?? maxConcurrency) /
                Math.max(1, health?.configured_concurrency ?? maxConcurrency)) *
                100,
            )}
            className="h-1.5"
          />
        </div>

        <HardwarePanel hardware={caps.hardware} />

        <div className="flex flex-wrap gap-1">
          {(caps.engines ?? []).map((engine) => (
            <Badge key={engine} variant="secondary" className="font-mono text-[10px]">
              {engine}
            </Badge>
          ))}
          {(caps.engines ?? []).length === 0 && (
            <span className="text-[10px] text-muted-foreground">{t("No engine capabilities reported")}</span>
          )}
        </div>

        {labels.length > 0 && (
          <div className="flex flex-wrap gap-1">
            {labels.map(([key, value]) => (
              <Badge key={key} variant="outline" className="font-mono text-[10px]">
                {key}={String(value)}
              </Badge>
            ))}
          </div>
        )}

        {node.last_error && (
          <div className="rounded-md border border-destructive/30 bg-destructive/5 p-2 text-destructive text-xs">
            {node.last_error}
          </div>
        )}

        {health && (health.resource_warnings?.length ?? 0) > 0 && (
          <div className="flex flex-wrap gap-1">
            {health.resource_warnings?.map((warning) => (
              <Badge
                key={warning}
                variant="outline"
                className={cn(
                  "text-[10px]",
                  health.resource_state === "critical"
                    ? "border-destructive/30 text-destructive"
                    : "border-amber-500/30 text-amber-700 dark:text-amber-400",
                )}
              >
                {resourceWarningLabel(warning)}
              </Badge>
            ))}
          </div>
        )}

        {node.last_command && node.last_command.status !== "succeeded" && (
          <div className="flex items-center gap-1.5 rounded-md border bg-muted/20 px-2 py-1.5 text-[10px] text-muted-foreground">
            <ArrowUpCircleIcon className="size-3 shrink-0" />
            <span className="truncate">
              {automaticCommand
                ? node.last_command.status === "claimed"
                  ? t("Automatic upgrade in progress; node is in maintenance.")
                  : t("Automatic upgrade queued; waiting for the next heartbeat.")
                : t("Upgrade {status} → {version}", {
                    status: node.last_command.status,
                    version: node.last_command.target_version,
                  })}
            </span>
          </div>
        )}

        <div className="mt-auto flex min-h-8 flex-wrap items-center gap-1 border-t pt-2">
          {node.desired_state === "active" ? (
            <>
              <Button
                variant="ghost"
                size="sm"
                className="h-7 px-2 text-xs"
                onClick={() => onAction("disable", t("Node disabled"))}
              >
                <PowerIcon className="size-3.5" /> {t("Disable")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                className="h-7 px-2 text-xs"
                onClick={() => onAction("drain", t("Node draining"))}
              >
                <PauseIcon className="size-3.5" /> {t("Drain")}
              </Button>
              <IconAction
                label={t("Maintenance")}
                icon={<WrenchIcon className="size-3.5" />}
                onClick={() => onAction("maintenance", t("Node in maintenance"))}
              />
            </>
          ) : (
            <Button
              variant="ghost"
              size="sm"
              className="h-7 px-2 text-xs"
              onClick={() => onAction(node.desired_state === "disabled" ? "enable" : "resume", t("Node resumed"))}
            >
              {node.desired_state === "disabled" ? (
                <PlayIcon className="size-3.5" />
              ) : (
                <RotateCcwIcon className="size-3.5" />
              )}
              {t("Resume")}
            </Button>
          )}
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={onEvents}>
            <ActivityIcon className="size-3.5" /> {t("Events")}
          </Button>
          <IconAction label={t("Labels")} icon={<Settings2Icon className="size-3.5" />} onClick={onEditLabels} />
          {node.kind === "local" && (
            <IconAction label={t("Not removable")} icon={<Trash2Icon className="size-3.5" />} disabled />
          )}
          {node.kind === "remote" && (
            <>
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    variant="ghost"
                    size="icon"
                    className={cn("size-7", drift && "text-amber-600 dark:text-amber-400")}
                    onClick={onUpgrade}
                    disabled={offline}
                    aria-label={
                      drift
                        ? t("Manually upgrade to {version}", { version: health?.expected_version ?? "" })
                        : t("Manual upgrade")
                    }
                  >
                    <ArrowUpCircleIcon className="size-3.5" />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>
                  {offline
                    ? t("The node is offline; the upgrade runs after it reconnects.")
                    : drift
                      ? t("Manually upgrade to {version}", { version: health?.expected_version ?? "" })
                      : t("Manual upgrade")}
                </TooltipContent>
              </Tooltip>
              <IconAction label={t("Rotate token")} icon={<KeyRoundIcon className="size-3.5" />} onClick={onRotate} />
            </>
          )}
          {node.deletable && node.kind === "remote" && (
            <IconAction
              label={t("Decommission")}
              icon={<Trash2Icon className="size-3.5" />}
              onClick={onDecommission}
              destructive
            />
          )}
        </div>
      </CardContent>
    </Card>
  );
}

function IconAction({
  label,
  icon,
  onClick,
  disabled,
  destructive,
}: {
  label: string;
  icon: React.ReactNode;
  onClick?: () => void;
  disabled?: boolean;
  destructive?: boolean;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className={cn("size-7", destructive && "text-destructive hover:text-destructive")}
          onClick={onClick}
          disabled={disabled}
          aria-label={label}
        >
          {icon}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

function RenameNodeDialog({
  node,
  onClose,
  onRenamed,
}: {
  node: ScanNode | null;
  onClose: () => void;
  onRenamed: () => void;
}) {
  const [draft, setDraft] = React.useState("");
  const [saving, setSaving] = React.useState(false);
  React.useEffect(() => {
    if (node) setDraft(node.name);
  }, [node]);
  const trimmed = draft.trim();
  const length = Array.from(trimmed).length;
  const invalid = length === 0 || length > 120;
  const unchanged = !!node && trimmed === node.name;
  const submit = async () => {
    if (!node || invalid || unchanged || saving) return;
    setSaving(true);
    try {
      await api.scanRenameNode(node.id, trimmed);
      toast.success(t("Node renamed"));
      onRenamed();
    } catch (err) {
      toast.error(t("Failed to rename node: {error}", { error: (err as Error).message }));
    } finally {
      setSaving(false);
    }
  };
  return (
    <Dialog open={!!node} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg gap-0 overflow-hidden p-0">
        <div className="flex items-start gap-3 border-b bg-muted/20 px-5 py-4">
          <span className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary ring-1 ring-primary/15">
            <PencilIcon className="size-4" />
          </span>
          <div className="min-w-0 flex-1 pr-6">
            <DialogHeader className="gap-1 text-left">
              <DialogTitle className="text-base">{t("Rename node")}</DialogTitle>
              <DialogDescription className="text-[11px] leading-relaxed">
                {t(
                  "Display name shown on the node card. Renaming does not affect enrollment, the node token, or running work.",
                )}
              </DialogDescription>
            </DialogHeader>
          </div>
        </div>
        <div className="px-5 py-4">
          <div className="grid gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <Label htmlFor="scan-node-rename" className="text-xs">
                {t("Node name")}
              </Label>
              <span
                className={cn("text-[10px] tabular-nums", length > 120 ? "text-destructive" : "text-muted-foreground")}
              >
                {length}/120
              </span>
            </div>
            <Input
              id="scan-node-rename"
              autoFocus
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.preventDefault();
                  void submit();
                }
              }}
              className="h-9 text-sm"
              placeholder={t("Node name")}
            />
            {invalid && draft.length > 0 && (
              <p className="text-[11px] text-destructive">{t("Node name must be 1-120 characters.")}</p>
            )}
          </div>
        </div>
        <div className="flex justify-end gap-2 border-t bg-muted/20 px-5 py-3">
          <Button variant="outline" onClick={onClose}>
            {t("Cancel")}
          </Button>
          <Button disabled={invalid || unchanged || saving} onClick={() => void submit()}>
            {saving ? t("Saving…") : t("Save name")}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function HardwarePanel({ hardware }: { hardware?: NodeHardware }) {
  if (!hardware) return null;
  const memUsed =
    hardware.mem_total_bytes != null && hardware.mem_available_bytes != null
      ? hardware.mem_total_bytes - hardware.mem_available_bytes
      : undefined;
  const memPercent =
    hardware.mem_total_bytes && memUsed != null ? Math.round((memUsed / hardware.mem_total_bytes) * 100) : undefined;
  const diskUsed =
    hardware.disk_total_bytes != null && hardware.disk_free_bytes != null
      ? hardware.disk_total_bytes - hardware.disk_free_bytes
      : undefined;
  const diskPercent =
    hardware.disk_total_bytes && diskUsed != null
      ? Math.round((diskUsed / hardware.disk_total_bytes) * 100)
      : undefined;
  const system = [hardware.os, hardware.kernel].filter(Boolean).join(" · ");
  const interfaces = hardware.interfaces ?? [];
  const visibleInterfaces = [...interfaces]
    .sort(
      (a, b) =>
        Number(b.state === "up") - Number(a.state === "up") ||
        Number(a.virtual) - Number(b.virtual) ||
        a.name.localeCompare(b.name),
    )
    .slice(0, 6);
  const hiddenInterfaces = interfaces.length - visibleInterfaces.length;
  const upInterfaces = interfaces.filter((nic) => nic.state === "up").length;
  const cpuSummary = hardware.cpu_cores ? t("{count} cores", { count: hardware.cpu_cores }) : "—";
  const memSummary = [
    hardware.mem_total_bytes ? formatBytes(hardware.mem_total_bytes) : "—",
    memPercent != null ? `${memPercent}%` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  const diskSummary = [
    hardware.disk_total_bytes ? formatBytes(hardware.disk_total_bytes) : "—",
    diskPercent != null ? `${diskPercent}%` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  const nicSummary = interfaces.length > 0 ? `${upInterfaces}/${interfaces.length} NIC` : "";

  return (
    <div className="rounded-lg border bg-muted/10 p-2">
      <div className="flex flex-wrap items-center justify-between gap-1.5 text-[10px] text-muted-foreground">
        <span className="flex items-center gap-1.5 font-medium text-foreground">{t("Host hardware")}</span>
        <span className="truncate font-mono">
          {system || "—"}
          {hardware.hostname ? ` · ${hardware.hostname}` : ""}
        </span>
      </div>
      <div className="mt-1.5 flex flex-wrap items-center gap-1">
        <HardwareChip icon={<CpuIcon className="size-3" />} label={t("CPU")} value={cpuSummary} />
        <HardwareChip icon={<MemoryStickIcon className="size-3" />} label={t("Memory")} value={memSummary} />
        <HardwareChip icon={<HardDriveIcon className="size-3" />} label={t("Disk")} value={diskSummary} />
        {nicSummary && (
          <HardwareChip icon={<NetworkIcon className="size-3" />} label={t("Network interfaces")} value={nicSummary} />
        )}
        <Popover>
          <PopoverTrigger asChild>
            <button
              type="button"
              className="ml-auto inline-flex h-6 items-center gap-0.5 rounded-md px-1.5 text-[10px] text-muted-foreground hover:bg-muted hover:text-foreground"
            >
              {t("Details")}
              <ChevronDownIcon className="size-3" />
            </button>
          </PopoverTrigger>
          <PopoverContent align="end" className="w-[22rem] max-w-[calc(100vw-2rem)] p-3">
            <div className="space-y-2">
              <div className="grid gap-1.5 sm:grid-cols-3">
                <HardwareTile
                  icon={<CpuIcon className="size-3.5" />}
                  label={t("CPU")}
                  value={cpuSummary}
                  detail={
                    [
                      hardware.cpu_model,
                      hardware.cpu_mhz ? `${Math.round(hardware.cpu_mhz)} MHz` : "",
                      hardware.load_1 != null ? `${t("Load")} ${hardware.load_1.toFixed(2)}` : "",
                    ]
                      .filter(Boolean)
                      .join(" · ") || t("Not reported")
                  }
                />
                <HardwareTile
                  icon={<MemoryStickIcon className="size-3.5" />}
                  label={t("Memory")}
                  value={hardware.mem_total_bytes ? formatBytes(hardware.mem_total_bytes) : "—"}
                  detail={
                    memUsed != null
                      ? t("{used} used of {total}", {
                          used: formatBytes(memUsed),
                          total: formatBytes(hardware.mem_total_bytes ?? 0),
                        })
                      : t("Not reported")
                  }
                  percent={memPercent}
                />
                <HardwareTile
                  icon={<HardDriveIcon className="size-3.5" />}
                  label={t("Disk")}
                  value={hardware.disk_total_bytes ? formatBytes(hardware.disk_total_bytes) : "—"}
                  detail={
                    diskUsed != null
                      ? t("{used} used of {total}", {
                          used: formatBytes(diskUsed),
                          total: formatBytes(hardware.disk_total_bytes ?? 0),
                        })
                      : t("Not reported")
                  }
                  percent={diskPercent}
                />
              </div>
              {interfaces.length > 0 && (
                <div className="space-y-1">
                  <p className="flex items-center gap-1 text-[9px] text-muted-foreground uppercase tracking-wide">
                    <NetworkIcon className="size-3" />
                    {t("Network interfaces")}
                  </p>
                  <div className="grid gap-1 sm:grid-cols-2">
                    {visibleInterfaces.map((nic) => (
                      <div
                        key={nic.name}
                        className="flex min-w-0 items-center justify-between gap-2 rounded-md border bg-background/50 px-2 py-1"
                      >
                        <div className="min-w-0">
                          <p className="truncate font-mono text-[10px]">
                            {nic.name}
                            {nic.virtual ? ` · ${t("virtual")}` : ""}
                          </p>
                          <p className="truncate font-mono text-[9px] text-muted-foreground">
                            {(nic.addresses ?? []).join(", ") || t("No address")}
                          </p>
                        </div>
                        <div className="shrink-0 text-right text-[9px] text-muted-foreground">
                          <p>{nic.speed_mbps ? `${nic.speed_mbps} Mbps` : "—"}</p>
                          <p>{nic.state || (nic.mtu ? `MTU ${nic.mtu}` : "—")}</p>
                        </div>
                      </div>
                    ))}
                    {hiddenInterfaces > 0 && (
                      <div className="flex items-center justify-center rounded-md border border-dashed px-2 py-1 text-[9px] text-muted-foreground">
                        {t("+{count} more interfaces", { count: hiddenInterfaces })}
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          </PopoverContent>
        </Popover>
      </div>
    </div>
  );
}

function HardwareChip({ icon, label, value }: { icon: React.ReactNode; label: string; value: string }) {
  return (
    <span
      className="inline-flex items-center gap-1 rounded-md border bg-background/60 px-1.5 py-1 text-[10px] tabular-nums"
      title={label}
    >
      <span className="text-muted-foreground">{icon}</span>
      <span className="font-medium">{value}</span>
    </span>
  );
}

function HardwareTile({
  icon,
  label,
  value,
  detail,
  percent,
}: {
  icon: React.ReactNode;
  label: string;
  value: string;
  detail: string;
  percent?: number;
}) {
  return (
    <div className="rounded-md border bg-background/50 px-2 py-1.5">
      <p className="flex items-center gap-1 text-[9px] text-muted-foreground uppercase tracking-wide">
        {icon}
        {label}
      </p>
      <p className="mt-0.5 font-semibold text-xs tabular-nums">{value}</p>
      <p className="mt-0.5 line-clamp-2 text-[9px] text-muted-foreground" title={detail}>
        {detail}
      </p>
      {percent != null && <Progress value={Math.min(100, Math.max(0, percent))} className="mt-1 h-1" />}
    </div>
  );
}

function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  const idx = Math.min(units.length - 1, Math.floor(Math.log(value) / Math.log(1024)));
  const scaled = value / 1024 ** idx;
  return `${scaled >= 100 ? Math.round(scaled) : scaled.toFixed(1)} ${units[idx]}`;
}

function resourceWarningLabel(code: string): string {
  switch (code) {
    case "cpu_pressure":
      return t("CPU pressure");
    case "cpu_saturated":
      return t("CPU saturated");
    case "memory_pressure":
      return t("Memory low");
    case "memory_saturated":
      return t("Memory critical");
    case "disk_pressure":
      return t("Disk low");
    case "disk_saturated":
      return t("Disk critical");
    case "network_unavailable":
      return t("No usable NIC");
    default:
      return code;
  }
}

function Field({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-md border bg-muted/20 px-2 py-1.5">
      <p className="text-[9px] text-muted-foreground uppercase tracking-wide">{label}</p>
      <p className="mt-0.5 truncate font-mono text-[10px]">{value}</p>
    </div>
  );
}

function DesiredStateBadge({ state }: { state: ScanNodeDesiredState }) {
  const label =
    state === "active"
      ? t("Active")
      : state === "draining"
        ? t("Draining")
        : state === "maintenance"
          ? t("Maintenance")
          : t("Disabled");
  return (
    <Badge variant="outline" className="text-[10px]">
      {label}
    </Badge>
  );
}

function formatLabelInput(raw: unknown): string {
  if (!raw || typeof raw !== "object") return "";
  return Object.entries(raw as Record<string, unknown>)
    .filter(([, value]) => value !== "" && value != null)
    .map(([key, value]) => `${key}=${String(value)}`)
    .join(",");
}

function parseLabelInput(raw: string): Record<string, string> | null {
  const out: Record<string, string> = {};
  for (const part of raw.split(",")) {
    const item = part.trim();
    if (!item) continue;
    const eq = item.indexOf("=");
    if (eq <= 0) return null;
    const key = item.slice(0, eq).trim();
    const value = item.slice(eq + 1).trim();
    if (!key || !value) return null;
    out[key] = value;
  }
  return out;
}

function TokenRow({
  token,
  onRevoke,
  onDelete,
}: {
  token: ScanRegistrationToken;
  onRevoke?: () => void;
  onDelete?: () => void;
}) {
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1.5 px-5 py-3 transition-colors hover:bg-muted/25 md:grid-cols-[minmax(0,1.6fr)_7rem_5rem_9rem_9rem_4.5rem]">
      <div className="min-w-0">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate font-medium text-sm">{token.name_hint || t("Unnamed token")}</span>
          <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
            #{token.id}
          </span>
        </div>
        <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 md:hidden">
          <TokenStatusBadge token={token} />
          <span className="text-[10px] text-muted-foreground tabular-nums">
            {token.used_count}/{token.max_uses} {t("uses")}
          </span>
          <span className="text-[10px] text-muted-foreground">·</span>
          <span className="text-[10px] text-muted-foreground">
            {t("Expires")} <ScanTime value={token.expires_at} className="text-[10px]" />
          </span>
        </div>
      </div>
      <div className="hidden md:block">
        <TokenStatusBadge token={token} />
      </div>
      <div className="hidden text-xs text-muted-foreground tabular-nums md:block">
        {token.used_count} / {token.max_uses}
      </div>
      <div className="hidden md:block">
        <ScanTime value={token.expires_at} />
      </div>
      <div className="hidden md:block">
        <ScanTime value={token.created_at} />
      </div>
      <div className="justify-self-end">
        {onRevoke && (
          <Button
            variant="ghost"
            size="sm"
            className="h-7 px-2 text-muted-foreground text-xs hover:text-destructive"
            onClick={onRevoke}
          >
            {t("Revoke")}
          </Button>
        )}
        {onDelete && (
          <Button
            variant="ghost"
            size="sm"
            className="h-7 gap-1 px-2 text-muted-foreground text-xs hover:text-destructive"
            onClick={onDelete}
          >
            <Trash2Icon className="size-3.5" />
            {t("Delete")}
          </Button>
        )}
      </div>
    </div>
  );
}

function TokenStatusBadge({ token }: { token: ScanRegistrationToken }) {
  const state = tokenState(token);
  const cls =
    state === "active"
      ? "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
      : state === "used"
        ? "bg-sky-500/10 text-sky-600 dark:text-sky-400"
        : state === "expired"
          ? "bg-amber-500/10 text-amber-600 dark:text-amber-400"
          : "bg-muted text-muted-foreground";
  const dot =
    state === "active"
      ? "bg-emerald-500"
      : state === "used"
        ? "bg-sky-500"
        : state === "expired"
          ? "bg-amber-500"
          : "bg-muted-foreground/50";
  return (
    <Badge variant="outline" className={cn("gap-1 border-transparent text-[10px]", cls)}>
      <span className={cn("size-1.5 rounded-full", dot)} />
      {t(state[0].toUpperCase() + state.slice(1))}
    </Badge>
  );
}

function tokenState(token: ScanRegistrationToken): "active" | "used" | "expired" | "revoked" {
  if (token.revoked_at) return "revoked";
  if (token.used_count >= token.max_uses) return "used";
  if (new Date(token.expires_at).getTime() <= Date.now()) return "expired";
  return "active";
}

function UpgradeNodeDialog({
  node,
  enginePacks,
  onOpenChange,
  onQueued,
}: {
  node: ScanNode | null;
  enginePacks: ScanEnginePack[];
  onOpenChange: (open: boolean) => void;
  onQueued: () => Promise<void>;
}) {
  const [targetVersion, setTargetVersion] = React.useState("");
  const [image, setImage] = React.useState("");
  const [digest, setDigest] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const initializedFor = React.useRef<number | null>(null);

  React.useEffect(() => {
    if (!node) {
      initializedFor.current = null;
      return;
    }
    if (initializedFor.current === node.id) return;
    initializedFor.current = node.id;
    const pack = [...enginePacks].sort((a, b) => b.id - a.id).find((item) => item.image);
    setTargetVersion(node.health?.expected_version || node.version || "");
    setImage(pack?.image || "ghcr.io/lcustiecho/suncrow-scan-engine");
    setDigest(pack?.image_digest?.startsWith("sha256:") ? pack.image_digest : "");
  }, [node, enginePacks]);

  const submit = async () => {
    if (!node) return;
    setBusy(true);
    try {
      const resp = await api.scanUpgradeNode(node.id, {
        target_version: targetVersion.trim(),
        image: image.trim(),
        image_digest: digest.trim(),
      });
      toast.success(
        resp.created ? t("Upgrade queued; the node drains before replacing its image.") : t("Upgrade request updated."),
      );
      await onQueued();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const commandInFlight =
    node?.last_command && (node.last_command.status === "pending" || node.last_command.status === "claimed");

  return (
    <Dialog open={!!node} onOpenChange={onOpenChange}>
      <DialogContent className="gap-0 overflow-hidden p-0 sm:max-w-xl">
        <div className="flex items-start gap-3 border-b bg-muted/20 px-5 py-4">
          <span className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-sky-500/10 text-sky-600 ring-1 ring-sky-500/20 dark:text-sky-400">
            <ArrowUpCircleIcon className="size-4" />
          </span>
          <div className="min-w-0 flex-1 pr-6">
            <DialogHeader className="gap-1 text-left">
              <DialogTitle className="text-base">{t("Upgrade scan node")}</DialogTitle>
              <DialogDescription className="text-[11px] leading-relaxed">
                {t(
                  "Manual fallback: the node drains first, then replaces its container with the pinned image digest. The new process must report the target version.",
                )}
              </DialogDescription>
            </DialogHeader>
          </div>
        </div>
        <div className="space-y-3 px-5 py-4">
          <div className="grid gap-2 rounded-lg border bg-muted/15 p-3 text-xs sm:grid-cols-2">
            <div>
              <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Node")}</p>
              <p className="mt-0.5 truncate font-medium">{node?.name}</p>
            </div>
            <div>
              <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Current build")}</p>
              <p className="mt-0.5 truncate font-mono">{node?.version || "—"}</p>
            </div>
            <div>
              <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Effective slots")}</p>
              <p className="mt-0.5 tabular-nums">
                {node?.health?.effective_concurrency ?? node?.max_concurrency ?? "—"}
                {" / "}
                {node?.health?.configured_concurrency ?? node?.max_concurrency ?? "—"}
              </p>
            </div>
            <div>
              <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Active leases")}</p>
              <p className="mt-0.5">{t("Upgrade waits for leases to finish")}</p>
            </div>
          </div>

          <div className="space-y-1.5">
            <Label className="text-xs">{t("Target version")}</Label>
            <Input
              value={targetVersion}
              onChange={(event) => setTargetVersion(event.target.value)}
              className="h-9 font-mono text-xs"
              placeholder="v1.2.3"
            />
          </div>
          <div className="space-y-1.5">
            <Label className="text-xs">{t("Image repository")}</Label>
            <Input
              value={image}
              onChange={(event) => setImage(event.target.value)}
              className="h-9 font-mono text-xs"
              placeholder="ghcr.io/org/suncrow-scan-engine"
            />
          </div>
          <div className="space-y-1.5">
            <Label className="text-xs">{t("Pinned image digest")}</Label>
            <Input
              value={digest}
              onChange={(event) => setDigest(event.target.value)}
              className="h-9 font-mono text-xs"
              placeholder="sha256:…"
            />
            <p className="text-[10px] leading-relaxed text-muted-foreground">
              {t(
                "Only a sha256 digest is accepted. The control plane never sends an arbitrary shell command to a node.",
              )}
            </p>
          </div>

          {commandInFlight && (
            <div className="flex items-start gap-2 rounded-lg border border-sky-500/25 bg-sky-500/[0.06] p-2.5 text-[11px]">
              <ClockIcon className="mt-0.5 size-3.5 shrink-0 text-sky-600 dark:text-sky-400" />
              <span>
                {t("An upgrade is already {status}. Re-submitting updates the pending target.", {
                  status: node?.last_command?.status ?? "",
                })}
              </span>
            </div>
          )}
          {node?.kind === "local" && (
            <div className="rounded-lg border border-amber-500/25 bg-amber-500/[0.06] p-2.5 text-[11px] text-amber-800 dark:text-amber-300">
              {t("The local node is upgraded by the deployment script, not by a remote image pull.")}
            </div>
          )}
        </div>
        <div className="flex items-center justify-between gap-2 border-t bg-muted/20 px-5 py-3">
          <p className="text-[10px] text-muted-foreground">
            {node?.health?.version_drift
              ? t("Drift detected: {current} → {expected}", {
                  current: node.version || t("unknown"),
                  expected: node.health.expected_version,
                })
              : t("Node already matches the control-plane build.")}
          </p>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => onOpenChange(false)}>
              {t("Cancel")}
            </Button>
            <Button
              size="sm"
              disabled={busy || node?.kind === "local" || !image.trim() || !digest.trim()}
              onClick={() => void submit()}
            >
              <ArrowUpCircleIcon className="size-4" />
              {busy ? t("Queuing…") : t("Queue upgrade")}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function NodeEventsDialog({ node, onOpenChange }: { node: ScanNode | null; onOpenChange: (open: boolean) => void }) {
  const [events, setEvents] = React.useState<ScanNodeEvent[]>([]);
  const [loading, setLoading] = React.useState(false);

  React.useEffect(() => {
    if (!node) return;
    setEvents([]);
    setLoading(true);
    api
      .scanNode(node.id)
      .then((resp) => setEvents(resp.events ?? []))
      .catch((err) => toast.error((err as Error).message))
      .finally(() => setLoading(false));
  }, [node]);

  const groups = React.useMemo(() => {
    const out: { event: ScanNodeEvent; count: number; latestAt: string; oldestAt: string }[] = [];
    for (const event of events) {
      const last = out[out.length - 1];
      if (last && last.event.event === event.event && last.event.reason === event.reason) {
        last.count += 1;
        last.oldestAt = event.created_at;
      } else {
        out.push({ event, count: 1, latestAt: event.created_at, oldestAt: event.created_at });
      }
    }
    return out;
  }, [events]);

  const copyInstance = async () => {
    if (!node?.instance_id) return;
    if (await copyText(node.instance_id)) toast.success(t("Copied"));
    else toast.error(t("Copy failed; select the text manually to copy"));
  };

  return (
    <Dialog open={!!node} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[88vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <DialogHeader className="border-b px-5 py-4">
          <DialogTitle className="flex flex-wrap items-center gap-2">
            <ActivityIcon className="size-4 text-primary" />
            {t("Node events: {name}", { name: node?.name ?? "" })}
            {node && <ScanNodeStatusBadge status={node.status} />}
          </DialogTitle>
          <DialogDescription>
            {t("Append-only lifecycle history, including stale results, instance replacement and lease recovery.")}
          </DialogDescription>
        </DialogHeader>
        {node && (
          <div className="grid gap-3 border-b bg-muted/20 px-5 py-4 sm:grid-cols-2">
            <div className="min-w-0">
              <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Instance")}</p>
              <div className="mt-1 flex items-center gap-1">
                <span className="truncate font-mono text-[11px]" title={node.instance_id || undefined}>
                  {node.instance_id ? `${node.instance_id.slice(0, 18)}…` : "—"}
                </span>
                {node.instance_id && (
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    className="shrink-0 text-muted-foreground"
                    onClick={() => void copyInstance()}
                    title={t("Copy")}
                  >
                    <CopyIcon className="size-3" />
                  </Button>
                )}
              </div>
            </div>
            <div>
              <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Last heartbeat")}</p>
              <ScanTime value={node.last_heartbeat} className="text-foreground" />
            </div>
            <div className="flex items-start gap-4">
              <div>
                <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Status")}</p>
                <ScanNodeStatusBadge status={node.status} />
              </div>
              <div>
                <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Desired state")}</p>
                <DesiredStateBadge state={node.desired_state} />
              </div>
            </div>
            <div>
              <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Events")}</p>
              <p className="mt-0.5 text-xs">{t("{count} events", { count: events.length })}</p>
            </div>
          </div>
        )}
        <div className="min-h-0 flex-1 overflow-y-auto">
          <div className="space-y-2 p-5">
            {loading && (
              <div className="space-y-2">
                <Skeleton className="h-16 rounded-lg" />
                <Skeleton className="h-16 rounded-lg" />
                <Skeleton className="h-16 rounded-lg" />
              </div>
            )}
            {!loading && events.length === 0 && (
              <div className="flex flex-col items-center gap-2 py-10 text-center">
                <ActivityIcon className="size-8 text-muted-foreground/40" />
                <p className="text-muted-foreground text-sm">{t("No node events yet.")}</p>
              </div>
            )}
            {!loading &&
              groups.map((group) => {
                const meta = eventMeta(group.event.event);
                return (
                  <div key={group.event.id} className="rounded-lg border bg-card/60 p-3">
                    <div className="flex items-start gap-2.5">
                      <span className={meta.tone}>{meta.icon}</span>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-medium text-xs">{meta.label}</span>
                          {group.count > 1 && (
                            <Badge variant="secondary" className="text-[9px]">
                              ×{group.count}
                            </Badge>
                          )}
                          <span className="ml-auto font-mono text-[10px] text-muted-foreground">
                            {formatShortDateTime(group.latestAt, { seconds: false })}
                          </span>
                        </div>
                        <p className="mt-1 text-muted-foreground text-xs">{eventReason(group.event.reason)}</p>
                        {group.count > 1 && (
                          <p className="mt-1 text-[10px] text-muted-foreground">
                            {t("{count} occurrences", { count: group.count })} ·{" "}
                            {t("Since {time}", { time: formatShortDateTime(group.oldestAt, { seconds: false }) })}
                          </p>
                        )}
                        {group.event.payload && Object.keys(group.event.payload).length > 0 && (
                          <details className="mt-2">
                            <summary className="cursor-pointer select-none text-[10px] text-muted-foreground hover:text-foreground">
                              {t("Details")}
                            </summary>
                            <JsonBlock value={group.event.payload} className="mt-1 max-h-32" />
                          </details>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function eventMeta(event: string): { label: string; icon: React.ReactNode; tone: string } {
  const base = "flex size-7 shrink-0 items-center justify-center rounded-full";
  switch (event) {
    case "registered":
      return {
        label: t("Node registered"),
        icon: <CheckIcon className="size-3.5" />,
        tone: cn(base, "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"),
      };
    case "instance_superseded":
      return {
        label: t("Instance replaced"),
        icon: <RefreshCwIcon className="size-3.5" />,
        tone: cn(base, "bg-amber-500/10 text-amber-600 dark:text-amber-400"),
      };
    case "offline":
      return {
        label: t("Node offline"),
        icon: <ServerOffIcon className="size-3.5" />,
        tone: cn(base, "bg-destructive/10 text-destructive"),
      };
    case "version_drift":
      return {
        label: t("Build drift detected"),
        icon: <ArrowUpCircleIcon className="size-3.5" />,
        tone: cn(base, "bg-amber-500/10 text-amber-600 dark:text-amber-400"),
      };
    case "version_recovered":
      return {
        label: t("Build matches control plane"),
        icon: <CheckIcon className="size-3.5" />,
        tone: cn(base, "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"),
      };
    case "upgrade_queued":
      return {
        label: t("Upgrade queued"),
        icon: <ArrowUpCircleIcon className="size-3.5" />,
        tone: cn(base, "bg-sky-500/10 text-sky-600 dark:text-sky-400"),
      };
    case "upgrade_claimed":
      return {
        label: t("Upgrade claimed"),
        icon: <ArrowUpCircleIcon className="size-3.5" />,
        tone: cn(base, "bg-sky-500/10 text-sky-600 dark:text-sky-400"),
      };
    case "upgrade_succeeded":
      return {
        label: t("Upgrade succeeded"),
        icon: <CheckIcon className="size-3.5" />,
        tone: cn(base, "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"),
      };
    case "upgrade_failed":
      return {
        label: t("Upgrade failed"),
        icon: <TriangleAlertIcon className="size-3.5" />,
        tone: cn(base, "bg-destructive/10 text-destructive"),
      };
    case "resource_pressure":
      return {
        label: t("Resource pressure"),
        icon: <TriangleAlertIcon className="size-3.5" />,
        tone: cn(base, "bg-amber-500/10 text-amber-600 dark:text-amber-400"),
      };
    case "resource_recovered":
      return {
        label: t("Resource pressure cleared"),
        icon: <CheckIcon className="size-3.5" />,
        tone: cn(base, "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"),
      };
    case "online":
      return {
        label: t("Node online"),
        icon: <ActivityIcon className="size-3.5" />,
        tone: cn(base, "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"),
      };
    case "token_rotated":
      return {
        label: t("Token rotated"),
        icon: <KeyRoundIcon className="size-3.5" />,
        tone: cn(base, "bg-sky-500/10 text-sky-600 dark:text-sky-400"),
      };
    case "decommissioned":
      return {
        label: t("Node decommissioned"),
        icon: <Trash2Icon className="size-3.5" />,
        tone: cn(base, "bg-muted text-muted-foreground"),
      };
    case "labels_updated":
      return {
        label: t("Labels updated"),
        icon: <Settings2Icon className="size-3.5" />,
        tone: cn(base, "bg-sky-500/10 text-sky-600 dark:text-sky-400"),
      };
    case "renamed":
      return {
        label: t("Node renamed"),
        icon: <PencilIcon className="size-3.5" />,
        tone: cn(base, "bg-sky-500/10 text-sky-600 dark:text-sky-400"),
      };
    case "lease_expired":
      return {
        label: t("Lease expired"),
        icon: <ClockIcon className="size-3.5" />,
        tone: cn(base, "bg-amber-500/10 text-amber-600 dark:text-amber-400"),
      };
    case "work_requeued":
      return {
        label: t("Work requeued"),
        icon: <RotateCcwIcon className="size-3.5" />,
        tone: cn(base, "bg-amber-500/10 text-amber-600 dark:text-amber-400"),
      };
    case "stale_result_rejected":
      return {
        label: t("Stale result rejected"),
        icon: <CircleAlertIcon className="size-3.5" />,
        tone: cn(base, "bg-destructive/10 text-destructive"),
      };
    case "disabled":
      return {
        label: t("Node disabled"),
        icon: <PauseIcon className="size-3.5" />,
        tone: cn(base, "bg-muted text-muted-foreground"),
      };
    case "enabled":
      return {
        label: t("Node enabled"),
        icon: <PlayIcon className="size-3.5" />,
        tone: cn(base, "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"),
      };
    case "drain_started":
      return {
        label: t("Drain started"),
        icon: <WrenchIcon className="size-3.5" />,
        tone: cn(base, "bg-amber-500/10 text-amber-600 dark:text-amber-400"),
      };
    case "maintenance_started":
      return {
        label: t("Maintenance started"),
        icon: <WrenchIcon className="size-3.5" />,
        tone: cn(base, "bg-amber-500/10 text-amber-600 dark:text-amber-400"),
      };
    case "maintenance_finished":
      return {
        label: t("Maintenance finished"),
        icon: <CheckIcon className="size-3.5" />,
        tone: cn(base, "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"),
      };
    default:
      return {
        label: humanizeEvent(event),
        icon: <ActivityIcon className="size-3.5" />,
        tone: cn(base, "bg-sky-500/10 text-sky-600 dark:text-sky-400"),
      };
  }
}

function humanizeEvent(event: string): string {
  const text = event.replace(/[_-]+/g, " ").trim();
  return text ? text.charAt(0).toUpperCase() + text.slice(1) : event;
}

function eventReason(reason: string): string {
  const reasons: Record<string, string> = {
    "a new process instance replaced the old one": t("A new process instance replaced the old one"),
    "heartbeat timeout": t("Heartbeat timeout"),
    "late result did not match the current lease": t("Late result did not match the current lease"),
    "remote node enrolled": t("Remote node enrolled"),
    "work item lease expired": t("Work item lease expired"),
    "operator disabled": t("Operator disabled"),
    "operator enabled": t("Operator enabled"),
    "operator drain_started": t("Operator drain started"),
    "operator maintenance_started": t("Operator maintenance started"),
    "operator maintenance_finished": t("Operator maintenance finished"),
    "operator labels update": t("Operator labels update"),
  };
  if (reasons[reason]) return reasons[reason];
  if (reason.startsWith("operator ")) {
    return t("Operator: {action}", { action: humanizeEvent(reason.slice("operator ".length)) });
  }
  return reason || "—";
}

function DeployDialog({
  open,
  onOpenChange,
  enginePacks,
  existingNodeIDs,
  onEnrolled,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  enginePacks: ScanEnginePack[];
  existingNodeIDs: Set<number>;
  onEnrolled: () => Promise<void>;
}) {
  const [nameHint, setNameHint] = React.useState("");
  const [ttl, setTtl] = React.useState("900");
  const [labels, setLabels] = React.useState("region=default,egress=direct");
  const [busy, setBusy] = React.useState(false);
  const [issued, setIssued] = React.useState<{ token: string; expires: string; issuedAt: number } | null>(null);
  const [waiting, setWaiting] = React.useState(false);
  const [enrolledNode, setEnrolledNode] = React.useState<ScanNode | null>(null);
  const [installContext, setInstallContext] = React.useState<ScanInstallContext | null>(null);
  const [contextError, setContextError] = React.useState("");
  const [contextLoading, setContextLoading] = React.useState(false);
  const [contextNonce, setContextNonce] = React.useState(0);
  const [autoInstall, setAutoInstall] = React.useState(true);
  const [caFile, setCaFile] = React.useState("");
  const [insecureTLS, setInsecureTLS] = React.useState(false);
  const [checkOnly, setCheckOnly] = React.useState(false);

  const pack =
    enginePacks.find((item) => item.enabled && PINNED_DIGEST.test(item.image_digest)) ??
    enginePacks.find((item) => item.enabled) ??
    enginePacks[0];

  React.useEffect(() => {
    if (!open) {
      setIssued(null);
      setWaiting(false);
      setEnrolledNode(null);
      setInstallContext(null);
      setContextError("");
      setContextLoading(false);
      setAutoInstall(true);
      setCaFile("");
      setInsecureTLS(false);
      setCheckOnly(false);
      setNameHint("");
      setTtl("900");
      setLabels("region=default,egress=direct");
    }
  }, [open]);

  React.useEffect(() => {
    if (!open) return;
    // Reviewing a stale readiness result is a manual action: contextNonce is
    // intentionally read only to re-run this effect when the operator rechecks.
    void contextNonce;
    let cancelled = false;
    setContextLoading(true);
    setContextError("");
    api
      .scanInstallContext()
      .then((context) => {
        if (!cancelled) setInstallContext(context);
      })
      .catch((err) => {
        if (!cancelled) setContextError((err as Error).message);
      })
      .finally(() => {
        if (!cancelled) setContextLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, contextNonce]);

  React.useEffect(() => {
    if (!open || !issued || !waiting) return;
    let cancelled = false;
    const check = async () => {
      try {
        const resp = await api.scanNodes();
        const found = (resp.nodes ?? []).find(
          (node) =>
            node.kind === "remote" &&
            !existingNodeIDs.has(node.id) &&
            new Date(node.registered_at).getTime() >= issued.issuedAt,
        );
        if (found && !cancelled) {
          setEnrolledNode(found);
          setWaiting(false);
          toast.success(t("Node {name} is online", { name: found.name }));
          await onEnrolled();
        }
      } catch {
        // Keep waiting; the page-level poll surfaces connection errors.
      }
    };
    void check();
    const timer = window.setInterval(() => void check(), 4000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [open, issued, waiting, existingNodeIDs, onEnrolled]);

  const createToken = async () => {
    setBusy(true);
    try {
      const resp = await api.scanCreateRegistrationToken({
        name_hint: nameHint.trim() || undefined,
        ttl_seconds: Number(ttl) || 900,
        max_uses: 1,
        labels: parseLabels(labels),
      });
      setIssued({ token: resp.token, expires: resp.registration_token.expires_at, issuedAt: Date.now() });
      setWaiting(true);
      await onEnrolled();
    } catch (err) {
      toast.error(t("Failed to create registration token: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  };

  const installCommand = issued
    ? buildInstallCommand(
        installContext?.base_url ?? "",
        issued.token,
        installContext?.engine_image || pack?.image || "ghcr.io/example/suncrow-scan-engine",
        installContext?.engine_digest || pack?.image_digest || "sha256:REPLACE_ME",
        { autoInstall, caFile, insecureTLS, checkOnly },
      )
    : "";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[86vh] w-[min(60rem,calc(100%-2rem))] max-w-[calc(100%-2rem)] gap-0 overflow-hidden p-0 sm:max-w-[60rem]">
        <div className="border-b bg-gradient-to-br from-primary/[0.07] via-background to-background px-6 pt-5 pb-4">
          <div className="flex items-start gap-3.5">
            <span className="mt-0.5 flex size-11 shrink-0 items-center justify-center rounded-2xl bg-primary/10 text-primary ring-1 ring-primary/15">
              <ServerIcon className="size-5" />
            </span>
            <div className="min-w-0 flex-1 pr-7">
              <DialogHeader className="gap-1 text-left">
                <div className="flex flex-wrap items-center gap-2">
                  <DialogTitle className="text-lg">{t("Deploy remote scan node")}</DialogTitle>
                  <Badge variant="outline" className="text-[10px]">
                    Linux
                  </Badge>
                </div>
                <DialogDescription className="max-w-[44rem] text-xs leading-relaxed">
                  {t(
                    "Generate a short-lived token, run the command on a Linux host, then wait for the first heartbeat. The token is shown only once.",
                  )}
                </DialogDescription>
              </DialogHeader>
            </div>
          </div>
          <DeploySteps current={enrolledNode ? 3 : issued ? 2 : 1} />
        </div>

        <div className="max-h-[58vh] overflow-y-auto px-6 py-5">
          {!issued ? (
            <div className="grid gap-4">
              <div className="flex items-start gap-3 rounded-xl border border-primary/15 bg-primary/[0.04] p-3.5">
                <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                  <ShieldCheckIcon className="size-4" />
                </span>
                <div className="min-w-0">
                  <p className="text-xs font-medium">{t("Outbound-only enrollment")}</p>
                  <p className="mt-1 text-[11px] leading-relaxed text-muted-foreground">
                    {t(
                      "The node receives only work claims and scoped engine metadata. It never receives PostgreSQL credentials, the operator JWT or LLM keys.",
                    )}
                  </p>
                </div>
              </div>

              <div
                className={cn(
                  "rounded-xl border p-3.5",
                  contextError || (installContext && !installContext.remote_allowed)
                    ? "border-destructive/30 bg-destructive/[0.04]"
                    : "border-emerald-500/25 bg-emerald-500/[0.05]",
                )}
              >
                <div className="flex items-start gap-3">
                  <span
                    className={cn(
                      "mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg",
                      contextError || (installContext && !installContext.remote_allowed)
                        ? "bg-destructive/10 text-destructive"
                        : installContext?.remote_allowed
                          ? "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
                          : "bg-muted text-muted-foreground",
                    )}
                  >
                    {contextLoading ? (
                      <RefreshCwIcon className="size-4 animate-spin" />
                    ) : installContext?.remote_allowed ? (
                      <ShieldCheckIcon className="size-4" />
                    ) : (
                      <CircleAlertIcon className="size-4" />
                    )}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="text-xs font-medium">{t("Install readiness")}</p>
                      {installContext && (
                        <>
                          <Badge variant="outline" className="max-w-full truncate font-mono text-[10px]">
                            {installContext.base_url}
                          </Badge>
                          <Badge variant="outline" className="text-[10px]">
                            {installContext.secure ? "HTTPS" : "HTTP"}
                          </Badge>
                          <Badge variant="outline" className="text-[10px]">
                            {installContext.source === "env" ? t("Configured URL") : t("Request host")}
                          </Badge>
                        </>
                      )}
                    </div>
                    <p className="mt-1 text-[11px] leading-relaxed text-muted-foreground">
                      {contextLoading
                        ? t("Checking the control-plane URL and engine digest…")
                        : contextError
                          ? t("Install context unavailable: {error}", { error: contextError })
                          : installContext?.remote_allowed
                            ? t("The node can reach this address and pull the pinned engine image.")
                            : t("Remote installation is blocked until these issues are fixed:")}
                    </p>
                    {(installContext?.warnings.length ?? 0) > 0 && (
                      <ul className="mt-1.5 list-disc space-y-0.5 pl-4 text-[11px] text-muted-foreground">
                        {installContext?.warnings.map((warning) => (
                          <li key={warning}>{warning}</li>
                        ))}
                      </ul>
                    )}
                    {installContext && (
                      <p className="mt-1.5 break-all font-mono text-[10px] text-muted-foreground">
                        {installContext.engine_image || "—"}@{installContext.engine_digest || "—"}
                      </p>
                    )}
                    {(contextError || (installContext && !installContext.remote_allowed)) && (
                      <div className="mt-2 flex flex-wrap items-center gap-2">
                        <Button
                          variant="outline"
                          size="sm"
                          className="h-7 gap-1 px-2 text-[11px]"
                          onClick={() => setContextNonce((nonce) => nonce + 1)}
                        >
                          <RefreshCwIcon className="size-3" /> {t("Re-check")}
                        </Button>
                        <span className="text-[10px] text-muted-foreground">
                          {t(
                            "Set SUNCROW_SCAN_PUBLIC_URL to an HTTPS URL and pin the engine digest, then restart the server.",
                          )}
                        </span>
                      </div>
                    )}
                  </div>
                </div>
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <div className="grid gap-1.5">
                  <Label className="text-xs">{t("Node name hint")}</Label>
                  <Input
                    value={nameHint}
                    onChange={(event) => setNameHint(event.target.value)}
                    placeholder="scan-hk-01"
                    className="h-9"
                  />
                </div>
                <div className="grid gap-1.5">
                  <Label className="text-xs">{t("Token lifetime")}</Label>
                  <Select value={ttl} onValueChange={setTtl}>
                    <SelectTrigger className="h-9">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="900">{t("15 minutes")}</SelectItem>
                      <SelectItem value="1800">{t("30 minutes")}</SelectItem>
                      <SelectItem value="3600">{t("60 minutes")}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>

              <div className="grid gap-1.5">
                <Label className="text-xs">{t("Labels")}</Label>
                <Input
                  value={labels}
                  onChange={(event) => setLabels(event.target.value)}
                  className="h-9 font-mono text-xs"
                  placeholder="region=hk,egress=proxy-a"
                />
                <p className="text-[11px] leading-relaxed text-muted-foreground">
                  {t("Comma-separated key=value pairs. Labels are copied to the node when it registers.")}
                </p>
              </div>

              <div className="flex items-start justify-between gap-4 rounded-xl border bg-muted/20 p-3.5">
                <div className="flex min-w-0 items-start gap-3">
                  <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-background text-muted-foreground ring-1 ring-border">
                    <WrenchIcon className="size-4" />
                  </span>
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="text-xs font-medium">{t("Dependency auto-install")}</p>
                      {autoInstall && (
                        <Badge
                          variant="outline"
                          className="border-emerald-500/30 bg-emerald-500/10 text-[10px] text-emerald-700 dark:text-emerald-400"
                        >
                          {t("Recommended")}
                        </Badge>
                      )}
                    </div>
                    <p className="mt-1 text-[11px] leading-relaxed text-muted-foreground">
                      {autoInstall
                        ? t(
                            "Missing Linux runtime dependencies (curl, Docker Engine, CA certificates and base commands) are installed automatically, then Docker is started.",
                          )
                        : t("Only checks the environment; installation stops if a required dependency is missing.")}
                    </p>
                  </div>
                </div>
                <Switch
                  checked={autoInstall}
                  onCheckedChange={setAutoInstall}
                  aria-label={t("Dependency auto-install")}
                  className="mt-1"
                />
              </div>

              <details className="rounded-xl border bg-muted/20 p-3.5">
                <summary className="cursor-pointer select-none text-xs font-medium">
                  {t("HTTPS & private CA options")}
                </summary>
                <div className="mt-3 grid gap-3">
                  <div className="grid gap-1.5">
                    <Label htmlFor="scan-ca-file" className="text-xs">
                      {t("CA bundle path on the target host")}
                    </Label>
                    <Input
                      id="scan-ca-file"
                      value={caFile}
                      onChange={(event) => setCaFile(event.target.value)}
                      className="h-9 font-mono text-xs"
                      placeholder="/etc/ssl/certs/corporate-ca.pem"
                    />
                    <p className="text-[11px] leading-relaxed text-muted-foreground">
                      {t(
                        "Used for both the installer download and the install script. Leave empty to use the system trust store.",
                      )}
                    </p>
                  </div>
                  <div className="flex items-start gap-2 text-xs">
                    <Switch
                      checked={insecureTLS}
                      onCheckedChange={setInsecureTLS}
                      aria-label={t("Allow self-signed certificate for the installer download")}
                      className="mt-0.5"
                    />
                    <span>
                      {t("Allow a self-signed certificate for the installer download (not recommended)")}
                      <span className="mt-0.5 block text-[11px] text-muted-foreground">
                        {t(
                          "Useful only while rolling out a private CA. Enrollment still pins the agent CA fingerprint.",
                        )}
                      </span>
                    </span>
                  </div>
                  <div className="flex items-start gap-2 text-xs">
                    <Switch
                      checked={checkOnly}
                      onCheckedChange={setCheckOnly}
                      aria-label={t("Run environment checks only")}
                      className="mt-0.5"
                    />
                    <span>
                      {t("Run environment checks only")}
                      <span className="mt-0.5 block text-[11px] text-muted-foreground">
                        {t(
                          "Checks root/sudo, curl, CA trust, the control-plane connection, Docker and disk without changing the host.",
                        )}
                      </span>
                    </span>
                  </div>
                </div>
              </details>

              <div className="flex items-start gap-3 rounded-xl border bg-muted/20 p-3">
                <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-background text-muted-foreground ring-1 ring-border">
                  <CpuIcon className="size-4" />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <p className="text-[11px] font-medium">{t("Engine image")}</p>
                    {pack?.version && (
                      <Badge variant="outline" className="text-[10px]">
                        {pack.version}
                      </Badge>
                    )}
                  </div>
                  <p className="mt-1 break-all font-mono text-[10px] text-muted-foreground">
                    {pack ? `${pack.image}@${pack.image_digest}` : t("No engine pack configured")}
                  </p>
                </div>
              </div>

              {!PINNED_DIGEST.test(pack?.image_digest ?? "") && (
                <div className="flex items-start gap-3 rounded-xl border border-amber-500/25 bg-amber-500/[0.07] p-3.5">
                  <CircleAlertIcon className="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400" />
                  <div className="min-w-0">
                    <p className="text-xs font-medium">{t("No pinned engine digest")}</p>
                    <p className="mt-1 text-[11px] leading-relaxed text-muted-foreground">
                      {t(
                        "Configure SUNCROW_SCAN_ENGINE_DIGEST with a sha256 digest before using remote nodes in production.",
                      )}
                    </p>
                  </div>
                </div>
              )}
            </div>
          ) : (
            <div className="grid gap-4">
              <div className="flex items-start gap-3 rounded-xl border border-primary/15 bg-primary/[0.04] p-3.5">
                <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                  <KeyRoundIcon className="size-4" />
                </span>
                <div className="min-w-0">
                  <p className="text-xs font-medium">{t("One-time token issued")}</p>
                  <p className="mt-1 text-[11px] leading-relaxed text-muted-foreground">
                    {t(
                      "Copy this command now. The plaintext token is not stored and cannot be shown again. It expires at {time}.",
                      { time: new Date(issued.expires).toLocaleString() },
                    )}
                  </p>
                </div>
              </div>

              <DeployCodePanel
                icon={<KeyRoundIcon className="size-3.5" />}
                title={t("Registration token")}
                value={issued.token}
                successMessage={t("Token copied")}
                maxHeight="max-h-24"
              />

              <DeployCodePanel
                icon={<SquareTerminalIcon className="size-3.5" />}
                title={t("Installation command")}
                value={installCommand}
                successMessage={t("Installation command copied")}
                maxHeight="max-h-64"
              />

              <div
                className={cn(
                  "flex items-center gap-3 rounded-xl border px-3.5 py-3",
                  enrolledNode ? "border-emerald-500/25 bg-emerald-500/[0.06]" : "bg-muted/20",
                )}
              >
                {enrolledNode ? (
                  <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-emerald-500/15 text-emerald-600 dark:text-emerald-400">
                    <CheckIcon className="size-4" />
                  </span>
                ) : (
                  <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary">
                    <RefreshCwIcon className="size-4 animate-spin" />
                  </span>
                )}
                <p className="min-w-0 text-xs leading-relaxed">
                  {enrolledNode
                    ? t("Node {name} registered and sent its first heartbeat.", { name: enrolledNode.name })
                    : t("Waiting for first heartbeat. This page refreshes automatically.")}
                </p>
              </div>
            </div>
          )}
        </div>

        <div className="flex items-center justify-end gap-2 border-t bg-muted/30 px-6 py-3">
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {issued ? t("Close") : t("Cancel")}
          </Button>
          {!issued && (
            <Button
              onClick={() => void createToken()}
              disabled={busy || contextLoading || !installContext?.remote_allowed}
            >
              {busy ? t("Generating…") : t("Generate token and command")}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

function DeploySteps({ current }: { current: 1 | 2 | 3 }) {
  const steps = [
    { id: 1, label: t("Token") },
    { id: 2, label: t("Command") },
    { id: 3, label: t("Online") },
  ];
  return (
    <ol className="mt-4 flex items-center gap-2">
      {steps.map((step, index) => {
        const complete = step.id < current;
        const active = step.id === current;
        return (
          <li key={step.id} className="flex min-w-0 items-center gap-2">
            <span
              className={cn(
                "flex size-6 shrink-0 items-center justify-center rounded-full text-[11px] font-medium ring-1 transition-colors",
                complete
                  ? "bg-emerald-500/15 text-emerald-600 ring-emerald-500/25 dark:text-emerald-400"
                  : active
                    ? "bg-primary text-primary-foreground ring-primary/40"
                    : "bg-background text-muted-foreground ring-border",
              )}
            >
              {complete ? <CheckIcon className="size-3.5" /> : step.id}
            </span>
            <span
              className={cn("truncate text-[11px]", active ? "font-medium text-foreground" : "text-muted-foreground")}
            >
              {step.label}
            </span>
            {index < steps.length - 1 && (
              <span className={cn("mx-1 h-px w-8 shrink-0 sm:w-14", complete ? "bg-emerald-500/30" : "bg-border")} />
            )}
          </li>
        );
      })}
    </ol>
  );
}

function DeployCodePanel({
  icon,
  title,
  value,
  successMessage,
  maxHeight,
}: {
  icon: React.ReactNode;
  title: string;
  value: string;
  successMessage: string;
  maxHeight: string;
}) {
  const preRef = React.useRef<HTMLPreElement | null>(null);
  const timer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const [state, setState] = React.useState<"idle" | "copied" | "failed">("idle");

  React.useEffect(() => {
    return () => {
      if (timer.current) clearTimeout(timer.current);
    };
  }, []);

  const handleCopy = async () => {
    const pre = preRef.current;
    const container = (pre?.closest('[data-slot="dialog-content"]') as HTMLElement | null) ?? null;
    const ok = await copyText(value, { container });
    if (ok) {
      setState("copied");
      toast.success(successMessage);
    } else {
      setState("failed");
      if (pre) {
        const range = document.createRange();
        range.selectNodeContents(pre);
        const selection = window.getSelection();
        selection?.removeAllRanges();
        selection?.addRange(range);
      }
      toast.error(t("Copy failed; the text is selected, press Ctrl+C"));
    }
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setState("idle"), 2000);
  };

  return (
    <div className="overflow-hidden rounded-xl border bg-card">
      <div className="flex items-center justify-between gap-2 border-b bg-muted/30 px-3 py-2">
        <p className="flex min-w-0 items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
          {icon}
          <span className="truncate">{title}</span>
        </p>
        <Button variant="ghost" size="sm" className="h-6 gap-1 px-2 text-[11px]" onClick={() => void handleCopy()}>
          {state === "copied" ? (
            <CheckIcon className="size-3" />
          ) : state === "failed" ? (
            <CircleAlertIcon className="size-3 text-destructive" />
          ) : (
            <CopyIcon className="size-3" />
          )}
          {state === "copied" ? t("Copied") : state === "failed" ? t("Selected") : t("Copy")}
        </Button>
      </div>
      <pre
        ref={preRef}
        className={cn(
          "overflow-auto bg-zinc-950 px-3 py-2.5 font-mono text-[11px] whitespace-pre-wrap break-all text-zinc-100 leading-relaxed selection:bg-primary/40",
          maxHeight,
        )}
      >
        {value}
      </pre>
    </div>
  );
}

function parseLabels(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of raw.split(",")) {
    const [key, ...rest] = part.trim().split("=");
    const value = rest.join("=").trim();
    if (key?.trim() && value) out[key.trim()] = value;
  }
  return out;
}

function capabilitiesOf(node: ScanNode): NodeCapabilities {
  return (node.capabilities ?? {}) as NodeCapabilities;
}

function relativeTime(value?: string): string {
  if (!value) return t("Never");
  const diff = Date.now() - new Date(value).getTime();
  if (!Number.isFinite(diff)) return "—";
  const abs = Math.abs(diff);
  if (abs < 60_000) return t("{count}s ago", { count: Math.max(1, Math.round(abs / 1000)) });
  if (abs < 3_600_000) return t("{count}m ago", { count: Math.round(abs / 60_000) });
  if (abs < 86_400_000) return t("{count}h ago", { count: Math.round(abs / 3_600_000) });
  return t("{count}d ago", { count: Math.round(abs / 86_400_000) });
}
