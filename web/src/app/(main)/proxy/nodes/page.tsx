"use client";

import * as React from "react";

import {
  ActivityIcon,
  BadgeCheckIcon,
  CircleAlertIcon,
  ClockIcon,
  PlusIcon,
  RefreshCwIcon,
  ServerCogIcon,
  ShieldAlertIcon,
  WifiOffIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { updateQuery } from "@/lib/navigation";
import type { Company, ProxyAccessAuditItem, ProxyAuditEvent, ProxyNode, ProxyNodeSummary } from "@/lib/types";
import { cn } from "@/lib/utils";

type ActionKind = "reject" | "drain" | "revoke";

const NODE_TABS = ["nodes", "audit"] as const;
const NODE_STATUSES = ["all", "pending", "approved", "online", "draining", "offline", "revoked"] as const;
const NODE_MODES = ["all", "worker", "tunnel"] as const;
const NODE_CHANNELS = ["all", "modern", "legacy"] as const;
const AUDIT_DECISIONS = ["all", "allow", "deny"] as const;
const AUDIT_KINDS = ["all", "connect", "dns", "handshake"] as const;
const AUDIT_RANGES = ["1h", "24h", "7d"] as const;

const EMPTY_SUMMARY: ProxyNodeSummary = {
  nodes: { online: 0, total: 0, pending: 0, offline: 0, draining: 0 },
  cert_expiring: 0,
  active_proxy_streams: 0,
  coverage: { covered: 0, gaps: 0, overreach: 0, unverified: 0 },
};

export default function ProxyNodesPage() {
  const [nodes, setNodes] = React.useState<ProxyNode[]>([]);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [summary, setSummary] = React.useState<ProxyNodeSummary>(EMPTY_SUMMARY);
  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const [queryInput, setQueryInput, query] = useDebouncedQueryParam("q");
  const [companyId, setCompanyId] = useQueryState("company", "all");
  const [status, setStatus] = useQueryState("status", "all", NODE_STATUSES);
  const [mode, setMode] = useQueryState("mode", "all", NODE_MODES);
  const [channel, setChannel] = useQueryState("channel", "all", NODE_CHANNELS);
  const [tab, setTab] = useQueryState("tab", "nodes", NODE_TABS);
  const [detailId, setDetailId] = useQueryState("node", "");
  const [createOpen, setCreateOpen] = React.useState(false);
  const [action, setAction] = React.useState<{ node: ProxyNode; kind: ActionKind } | null>(null);
  const loadSeq = React.useRef(0);

  const load = React.useCallback(
    async (quiet = false) => {
      const seq = ++loadSeq.current;
      if (!quiet) setRefreshing(true);
      try {
        const parsedCompany = Number(companyId);
        const cid =
          companyId !== "all" && Number.isSafeInteger(parsedCompany) && parsedCompany > 0 ? parsedCompany : undefined;
        const [nodeResp, summaryResp, companyResp] = await Promise.all([
          api.proxyNodes({
            company_id: cid,
            q: query.trim() || undefined,
            status: status === "all" ? undefined : status,
            mode: mode === "all" ? undefined : mode,
            channel: channel === "all" ? undefined : channel,
          }),
          api.proxySummary(cid),
          api.companies(),
        ]);
        if (seq !== loadSeq.current) return;
        setNodes(nodeResp.items ?? []);
        setSummary(summaryResp);
        setCompanies(companyResp ?? []);
      } catch (err) {
        if (seq !== loadSeq.current) return;
        toast.error(t("Failed to load proxy nodes: {error}", { error: (err as Error).message }));
      } finally {
        if (seq === loadSeq.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [companyId, query, status, mode, channel],
  );

  React.useEffect(() => {
    void load();
  }, [load]);

  const act = async (fn: () => Promise<unknown>, message: string) => {
    try {
      await fn();
      toast.success(message);
      setAction(null);
      await load(true);
    } catch (err) {
      toast.error((err as Error).message);
    }
  };

  const pending = summary.nodes.pending;
  let nodeContent: React.ReactNode;
  if (loading) {
    nodeContent = (
      <div className="space-y-2 p-4">
        {[0, 1, 2, 3].map((i) => (
          <Skeleton key={i} className="h-12 w-full" />
        ))}
      </div>
    );
  } else if (nodes.length === 0) {
    nodeContent = (
      <div className="flex flex-col items-center gap-3 px-4 py-14 text-center">
        <ServerCogIcon className="size-10 text-muted-foreground/50" />
        <div>
          <p className="font-medium">{t("No proxy nodes yet")}</p>
          <p className="mt-1 text-muted-foreground text-sm">
            {t("Create a node, install the agent, then approve it here.")}
          </p>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <PlusIcon className="size-4" /> {t("New proxy node")}
        </Button>
      </div>
    );
  } else {
    nodeContent = (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("Company")}</TableHead>
            <TableHead>{t("Name")}</TableHead>
            <TableHead>{t("Type")}</TableHead>
            <TableHead>{t("Status")}</TableHead>
            <TableHead>{t("Platform")}</TableHead>
            <TableHead>{t("Capacity")}</TableHead>
            <TableHead>{t("Heartbeat")}</TableHead>
            <TableHead>{t("Certificate")}</TableHead>
            <TableHead className="text-right">{t("Actions")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {nodes.map((node) => (
            <TableRow key={node.id} className="cursor-pointer" onClick={() => setDetailId(node.id)}>
              <TableCell>{node.company_name}</TableCell>
              <TableCell>
                <div className="font-medium">{node.name}</div>
                <div className="mt-0.5 flex flex-wrap gap-1">
                  {Object.entries(node.labels ?? {}).map(([k, v]) => (
                    <Badge key={k} variant="outline" className="px-1 py-0 text-[10px]">
                      {k}={v}
                    </Badge>
                  ))}
                </div>
              </TableCell>
              <TableCell>
                <div>{node.execution_mode === "worker" ? t("Execution node") : t("Egress node")}</div>
                <div className="text-[10px] text-muted-foreground">
                  {node.build_channel === "legacy" ? t("Compatibility") : t("Standard")}
                </div>
              </TableCell>
              <TableCell>
                <NodeStatusBadge node={node} />
              </TableCell>
              <TableCell>
                <div className="text-xs">{node.platform || "—"}</div>
                <div className="text-[10px] text-muted-foreground">{node.version || "—"}</div>
              </TableCell>
              <TableCell className="tabular-nums">
                {node.capacity}
                {node.execution_mode === "tunnel" ? " streams" : " tasks"}
              </TableCell>
              <TableCell className="text-xs">{formatAgo(node.last_seen_at)}</TableCell>
              <TableCell className="text-xs">{formatCert(node.cert_not_after)}</TableCell>
              <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                <NodeActions
                  node={node}
                  onAction={setAction}
                  onApprove={() =>
                    void act(async () => {
                      await api.proxyApproveNode(node.id);
                    }, t("Proxy node approved"))
                  }
                />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    );
  }
  const kpis = [
    {
      label: t("Online"),
      value: `${summary.nodes.online}/${summary.nodes.total}`,
      detail: t("{count} pending approval", { count: pending }),
      icon: <ActivityIcon className="size-4" />,
    },
    {
      label: t("Pending approval"),
      value: String(pending),
      detail: t("Approve before the node can serve tasks"),
      icon: <BadgeCheckIcon className="size-4" />,
    },
    {
      label: t("Certificate <30d"),
      value: String(summary.cert_expiring),
      detail: t("Rotate before expiry"),
      icon: <ClockIcon className="size-4" />,
    },
    {
      label: t("Offline"),
      value: String(summary.nodes.offline),
      detail: t("Heartbeat older than 60s"),
      icon: <WifiOffIcon className="size-4" />,
    },
    {
      label: t("Unverified scope"),
      value: String(summary.coverage.unverified),
      detail: t("Authorization registered; reachability probe pending"),
      icon: <ShieldAlertIcon className="size-4" />,
    },
  ];

  return (
    <div className="p-4 md:p-6">
      <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 font-semibold text-xl">
            <ServerCogIcon className="size-5 text-primary" /> {t("Proxy nodes")}
          </h1>
          <p className="mt-1 max-w-3xl text-muted-foreground text-sm">
            {t(
              "Manage outbound agents deployed inside target company networks. Execution nodes run tasks; egress nodes provide the controlled network exit.",
            )}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void load()} disabled={refreshing}>
            <RefreshCwIcon className={cn("size-4", refreshing && "animate-spin")} />
            {t("Refresh")}
          </Button>
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <PlusIcon className="size-4" /> {t("New proxy node")}
          </Button>
        </div>
      </div>

      {pending > 0 && (
        <div className="mb-4 flex items-center gap-2 rounded-lg border border-amber-500/30 bg-amber-500/5 px-3 py-2 text-sm">
          <CircleAlertIcon className="size-4 text-amber-600" />
          <span>{t("{count} node(s) are waiting for approval.", { count: pending })}</span>
          <Button variant="link" size="sm" className="h-auto px-0 text-amber-700" onClick={() => setStatus("pending")}>
            {t("Review now")}
          </Button>
        </div>
      )}

      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
        {kpis.map((kpi) => (
          <Card key={kpi.label}>
            <CardContent className="flex items-start justify-between gap-3 p-4">
              <div>
                <p className="text-muted-foreground text-xs">{kpi.label}</p>
                <p className="mt-1 font-semibold text-2xl tabular-nums">{kpi.value}</p>
                <p className="mt-1 text-[11px] text-muted-foreground">{kpi.detail}</p>
              </div>
              <span className="rounded-md bg-muted p-1.5 text-muted-foreground">{kpi.icon}</span>
            </CardContent>
          </Card>
        ))}
      </div>

      <Tabs value={tab} onValueChange={setTab} className="gap-3">
        <TabsList>
          <TabsTrigger value="nodes">{t("Nodes")}</TabsTrigger>
          <TabsTrigger value="audit">{t("Access audit")}</TabsTrigger>
        </TabsList>
        <TabsContent value="nodes">
          <Card>
            <CardHeader className="gap-3 border-b">
              <CardTitle className="text-base">{t("Nodes")}</CardTitle>
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  value={queryInput}
                  onChange={(e) => setQueryInput(e.target.value)}
                  placeholder={t("Search name, company, or label")}
                  className="h-8 w-64"
                />
                <FilterSelect
                  value={companyId}
                  onChange={setCompanyId}
                  placeholder={t("Company")}
                  options={[
                    ["all", t("All companies")],
                    ...companies.map((c) => [String(c.id), c.name] as [string, string]),
                  ]}
                />
                <FilterSelect
                  value={status}
                  onChange={setStatus}
                  placeholder={t("Status")}
                  options={[
                    ["all", t("All statuses")],
                    ["pending", t("Pending")],
                    ["approved", t("Approved")],
                    ["online", t("Online")],
                    ["draining", t("Draining")],
                    ["offline", t("Offline")],
                    ["revoked", t("Revoked")],
                  ]}
                />
                <FilterSelect
                  value={mode}
                  onChange={setMode}
                  placeholder={t("Node type")}
                  options={[
                    ["all", t("All types")],
                    ["worker", t("Execution node")],
                    ["tunnel", t("Egress node")],
                  ]}
                />
                <FilterSelect
                  value={channel}
                  onChange={setChannel}
                  placeholder={t("Install channel")}
                  options={[
                    ["all", t("All channels")],
                    ["modern", t("Standard")],
                    ["legacy", t("Compatibility")],
                  ]}
                />
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setQueryInput("");
                    updateQuery({ q: null, company: null, status: null, mode: null, channel: null }, "replace");
                  }}
                >
                  {t("Clear filters")}
                </Button>
              </div>
            </CardHeader>
            <CardContent className="p-0">{nodeContent}</CardContent>
          </Card>
        </TabsContent>
        <TabsContent value="audit">
          <AccessAuditPanel companies={companies} />
        </TabsContent>
      </Tabs>

      <CreateNodeDialog
        open={createOpen}
        companies={companies}
        onOpenChange={setCreateOpen}
        onCreated={async () => {
          setCreateOpen(false);
          await load(true);
        }}
      />

      <ReasonDialog
        action={action}
        onClose={() => setAction(null)}
        onSubmit={(reason) => {
          if (!action) return;
          const { node, kind } = action;
          if (kind === "reject") {
            void act(() => api.proxyRejectNode(node.id, reason), t("Proxy node rejected"));
          } else if (kind === "drain") {
            void act(() => api.proxyDrainNode(node.id, reason), t("Proxy node is draining"));
          } else {
            void act(() => api.proxyRevokeNode(node.id, reason), t("Proxy node revoked"));
          }
        }}
      />

      <NodeDetailSheet
        nodeId={detailId || null}
        onOpenChange={(open) => !open && setDetailId("")}
        onChanged={() => load(true)}
        onAction={(node, kind) => {
          setDetailId("");
          setAction({ node, kind });
        }}
      />
    </div>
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
      <SelectTrigger className="h-8 w-40">
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {options.map(([key, label]) => (
          <SelectItem key={key} value={key}>
            {label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function NodeStatusBadge({ node }: { node: ProxyNode }) {
  const tones: Record<ProxyNode["status"], string> = {
    online: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700",
    pending: "border-amber-500/30 bg-amber-500/10 text-amber-700",
    draining: "border-amber-500/30 bg-amber-500/10 text-amber-700",
    revoked: "border-destructive/30 bg-destructive/10 text-destructive",
    approved: "border-muted-foreground/30 bg-muted text-muted-foreground",
    offline: "border-muted-foreground/30 bg-muted text-muted-foreground",
  };
  const tone = tones[node.status];
  return (
    <div className="flex flex-col items-start gap-1">
      <Badge variant="outline" className={cn("capitalize", tone)}>
        {nodeStatusLabel(node.status)}
      </Badge>
      {node.desired_state !== "active" && (
        <span className="text-[10px] text-muted-foreground">
          {node.desired_state === "draining" ? t("Draining") : t("Revoked")}
        </span>
      )}
    </div>
  );
}

function nodeStatusLabel(status: ProxyNode["status"]): string {
  switch (status) {
    case "pending":
      return t("Pending approval");
    case "approved":
      return t("Approved");
    case "online":
      return t("Online");
    case "draining":
      return t("Draining");
    case "offline":
      return t("Offline");
    case "revoked":
      return t("Revoked");
  }
}

function NodeActions({
  node,
  onAction,
  onApprove,
}: {
  node: ProxyNode;
  onAction: (value: { node: ProxyNode; kind: ActionKind }) => void;
  onApprove: () => void;
}) {
  if (node.status === "pending") {
    return (
      <div className="flex justify-end gap-1">
        <Button size="sm" className="h-7 px-2 text-xs" onClick={onApprove}>
          {t("Approve")}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          className="h-7 px-2 text-destructive text-xs"
          onClick={() => onAction({ node, kind: "reject" })}
        >
          {t("Reject")}
        </Button>
      </div>
    );
  }
  if (node.status === "online" || node.status === "approved" || node.status === "offline") {
    return (
      <div className="flex justify-end gap-1">
        {node.status !== "offline" && (
          <Button
            variant="outline"
            size="sm"
            className="h-7 px-2 text-xs"
            onClick={() => onAction({ node, kind: "drain" })}
          >
            {t("Drain")}
          </Button>
        )}
        <Button
          variant="ghost"
          size="sm"
          className="h-7 px-2 text-destructive text-xs"
          onClick={() => onAction({ node, kind: "revoke" })}
        >
          {t("Revoke")}
        </Button>
      </div>
    );
  }
  return <span className="text-muted-foreground text-xs">{t("Read only")}</span>;
}

function CreateNodeDialog({
  open,
  companies,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  companies: Company[];
  onOpenChange: (open: boolean) => void;
  onCreated: () => Promise<void>;
}) {
  const [name, setName] = React.useState("");
  const [company, setCompany] = React.useState("");
  const [mode, setMode] = React.useState<"worker" | "tunnel">("tunnel");
  const [channel, setChannel] = React.useState<"modern" | "legacy">("modern");
  const [capacity, setCapacity] = React.useState("1");
  const [labels, setLabels] = React.useState("network=office");
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    if (open && !company && companies[0]) setCompany(String(companies[0].id));
  }, [open, company, companies]);

  async function submit() {
    if (!company) {
      toast.error(t("Select a company first"));
      return;
    }
    setSaving(true);
    try {
      await api.proxyCreateNode({
        name,
        company_id: Number(company),
        execution_mode: mode,
        build_channel: mode === "tunnel" ? channel : "modern",
        capacity: Number(capacity) || 1,
        labels: parseLabels(labels),
      });
      toast.success(t("Proxy node created"));
      setName("");
      await onCreated();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("New proxy node")}</DialogTitle>
          <DialogDescription>
            {t("The node starts as pending. Approve it only after you have installed the agent on the target host.")}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-4 py-2">
          <div className="grid gap-2">
            <Label>{t("Company")}</Label>
            <Select value={company} onValueChange={setCompany}>
              <SelectTrigger>
                <SelectValue placeholder={t("Select a company")} />
              </SelectTrigger>
              <SelectContent>
                {companies.map((c) => (
                  <SelectItem key={c.id} value={String(c.id)}>
                    {c.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="proxy-name">{t("Name")}</Label>
            <Input id="proxy-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="a-office" />
          </div>
          <div className="grid gap-2">
            <Label>{t("Node type")}</Label>
            <Select
              value={mode}
              onValueChange={(v) => {
                const next = v as "worker" | "tunnel";
                setMode(next);
                if (next === "worker") setChannel("modern");
              }}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="tunnel">{t("Egress node")}</SelectItem>
                <SelectItem value="worker">{t("Execution node")}</SelectItem>
              </SelectContent>
            </Select>
            <p className="text-[11px] text-muted-foreground">
              {mode === "tunnel"
                ? t("Provides a controlled outbound path. Windows Server only needs one exe.")
                : t("Runs task containers on Linux. Requires Docker Engine 24+.")}
            </p>
          </div>
          {mode === "tunnel" && (
            <div className="grid gap-2">
              <Label>{t("Install channel")}</Label>
              <Select value={channel} onValueChange={(v) => setChannel(v as "modern" | "legacy")}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="modern">{t("Standard")}</SelectItem>
                  <SelectItem value="legacy">{t("Compatibility")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          )}
          <div className="grid gap-2">
            <Label htmlFor="proxy-capacity">{t("Capacity")}</Label>
            <Input
              id="proxy-capacity"
              type="number"
              min={1}
              max={64}
              value={capacity}
              onChange={(e) => setCapacity(e.target.value)}
            />
            <p className="text-[11px] text-muted-foreground">
              {mode === "tunnel" ? t("Concurrent proxy streams") : t("Concurrent tasks")}
            </p>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="proxy-labels">{t("Labels")}</Label>
            <Input
              id="proxy-labels"
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
              placeholder="network=office,site=hq"
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={saving || !name.trim()}>
            {saving ? t("Creating...") : t("Create node")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ReasonDialog({
  action,
  onClose,
  onSubmit,
}: {
  action: { node: ProxyNode; kind: ActionKind } | null;
  onClose: () => void;
  onSubmit: (reason: string) => void;
}) {
  const [reason, setReason] = React.useState("");
  const actionKey = action ? `${action.node.id}:${action.kind}` : "";
  React.useEffect(() => {
    if (actionKey) setReason("");
  }, [actionKey]);
  const labels: Record<ActionKind, string> = {
    reject: t("Reject node"),
    drain: t("Drain node"),
    revoke: t("Revoke node"),
  };
  return (
    <Dialog open={!!action} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{action ? labels[action.kind] : ""}</DialogTitle>
          <DialogDescription>
            {action ? t("This action is audited. The reason is shown to operators.") : ""}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-2 py-2">
          <Label htmlFor="proxy-reason">{t("Reason")}</Label>
          <Input
            id="proxy-reason"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder={t("Why is this action needed?")}
          />
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("Cancel")}
          </Button>
          <Button
            variant={action?.kind === "revoke" ? "destructive" : "default"}
            onClick={() => onSubmit(reason.trim())}
            disabled={!reason.trim()}
          >
            {t("Confirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function NodeDetailSheet({
  nodeId,
  onOpenChange,
  onChanged,
  onAction,
}: {
  nodeId: string | null;
  onOpenChange: (open: boolean) => void;
  onChanged: () => Promise<void> | void;
  onAction: (node: ProxyNode, kind: ActionKind) => void;
}) {
  const [node, setNode] = React.useState<ProxyNode | null>(null);
  const [audit, setAudit] = React.useState<ProxyAuditEvent[]>([]);
  React.useEffect(() => {
    if (!nodeId) {
      setNode(null);
      setAudit([]);
      return;
    }
    let alive = true;
    setNode(null);
    setAudit([]);
    void api
      .proxyNode(nodeId)
      .then((resp) => {
        if (!alive) return;
        setNode(resp.node);
        setAudit(resp.audit_tail ?? []);
      })
      .catch((err) => {
        if (alive) toast.error((err as Error).message);
      });
    return () => {
      alive = false;
    };
  }, [nodeId]);

  return (
    <Sheet open={!!nodeId} onOpenChange={onOpenChange}>
      <SheetContent className="w-full overflow-y-auto sm:max-w-xl">
        <SheetHeader>
          <SheetTitle className="flex flex-wrap items-center gap-2">
            {node?.name ?? t("Proxy node")}
            {node && <NodeStatusBadge node={node} />}
          </SheetTitle>
          <SheetDescription>
            {node
              ? `${node.company_name} · ${node.execution_mode === "worker" ? t("Execution node") : t("Egress node")} · ${node.build_channel === "legacy" ? t("Compatibility") : t("Standard")}`
              : ""}
          </SheetDescription>
        </SheetHeader>
        {!node ? (
          <div className="space-y-2 px-4">
            <Skeleton className="h-20 w-full" />
            <Skeleton className="h-40 w-full" />
          </div>
        ) : (
          <div className="space-y-5 px-4 pb-6">
            <div className="grid grid-cols-2 gap-3 text-sm">
              <Detail label={t("Platform")} value={`${node.platform || "—"} ${node.version || ""}`} />
              <Detail label={t("Capacity")} value={String(node.capacity)} />
              <Detail label={t("Heartbeat")} value={formatAgo(node.last_seen_at)} />
              <Detail label={t("Certificate")} value={formatCert(node.cert_not_after)} />
              <Detail
                label={t("Labels")}
                value={
                  Object.entries(node.labels ?? {})
                    .map(([k, v]) => `${k}=${v}`)
                    .join(", ") || "—"
                }
              />
              <Detail label={t("Created")} value={formatDate(node.created_at)} />
            </div>
            {node.last_error && (
              <div className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-sm">
                <div className="font-medium text-destructive">{t("Last error")}</div>
                <p className="mt-1 whitespace-pre-wrap text-xs">{node.last_error}</p>
              </div>
            )}
            <div className="flex flex-wrap gap-2">
              {node.status === "pending" && (
                <Button
                  size="sm"
                  onClick={() => {
                    void api
                      .proxyApproveNode(node.id)
                      .then(async () => {
                        toast.success(t("Proxy node approved"));
                        await onChanged();
                        onOpenChange(false);
                      })
                      .catch((err) => toast.error((err as Error).message));
                  }}
                >
                  {t("Approve")}
                </Button>
              )}
              {(node.status === "online" || node.status === "approved") && (
                <Button variant="outline" size="sm" onClick={() => onAction(node, "drain")}>
                  {t("Drain")}
                </Button>
              )}
              {node.status !== "revoked" && (
                <Button variant="destructive" size="sm" onClick={() => onAction(node, "revoke")}>
                  {t("Revoke")}
                </Button>
              )}
            </div>
            <div>
              <h3 className="mb-2 font-medium text-sm">{t("Lifecycle audit")}</h3>
              {audit.length === 0 ? (
                <p className="text-muted-foreground text-xs">{t("No audit events yet.")}</p>
              ) : (
                <div className="space-y-2">
                  {audit.map((event) => (
                    <div key={event.id} className="rounded-md border p-2 text-xs">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-medium">{event.action}</span>
                        <span className="text-muted-foreground">{formatDate(event.occurred_at)}</span>
                      </div>
                      <p className="mt-1 text-muted-foreground">
                        {event.actor_type}:{event.actor_id || "—"} {event.target ? `· ${event.target}` : ""}
                      </p>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}
      </SheetContent>
    </Sheet>
  );
}

function AccessAuditPanel({ companies }: { companies: Company[] }) {
  const [items, setItems] = React.useState<ProxyAccessAuditItem[]>([]);
  const [companyId, setCompanyId] = useQueryState("audit_company", "all");
  const [decision, setDecision] = useQueryState("audit_decision", "all", AUDIT_DECISIONS);
  const [kind, setKind] = useQueryState("audit_kind", "all", AUDIT_KINDS);
  const [range, setRange] = useQueryState("audit_range", "24h", AUDIT_RANGES);
  const [queryInput, setQueryInput, query] = useDebouncedQueryParam("audit_q");
  const [loading, setLoading] = React.useState(true);
  const loadSeq = React.useRef(0);

  const load = React.useCallback(async () => {
    const seq = ++loadSeq.current;
    setLoading(true);
    try {
      const now = Date.now();
      let hours = 24;
      if (range === "1h") hours = 1;
      else if (range === "7d") hours = 168;
      const parsedCompany = Number(companyId);
      const resp = await api.proxyAudit({
        company_id:
          companyId !== "all" && Number.isSafeInteger(parsedCompany) && parsedCompany > 0 ? parsedCompany : undefined,
        decision: decision === "all" ? undefined : (decision as "allow" | "deny"),
        kind: kind === "all" ? undefined : (kind as "connect" | "dns" | "handshake"),
        q: query.trim() || undefined,
        from: new Date(now - hours * 3600_000).toISOString(),
        to: new Date(now).toISOString(),
        limit: 200,
      });
      if (seq !== loadSeq.current) return;
      setItems(resp.items ?? []);
    } catch (err) {
      if (seq !== loadSeq.current) return;
      toast.error(t("Failed to load access audit: {error}", { error: (err as Error).message }));
    } finally {
      if (seq === loadSeq.current) setLoading(false);
    }
  }, [companyId, decision, kind, range, query]);

  React.useEffect(() => {
    void load();
  }, [load]);

  let content: React.ReactNode;
  if (loading) {
    content = (
      <div className="space-y-2 p-4">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-12 w-full" />
        ))}
      </div>
    );
  } else if (items.length === 0) {
    content = (
      <div className="flex flex-col items-center gap-2 px-4 py-12 text-center">
        <ActivityIcon className="size-9 text-muted-foreground/50" />
        <p className="font-medium">{t("No access records in this window")}</p>
        <p className="max-w-md text-muted-foreground text-sm">
          {t(
            "Connection and rejection records appear after an agent serves a task. Lifecycle events stay in the node detail sheet.",
          )}
        </p>
      </div>
    );
  } else {
    content = (
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("Time")}</TableHead>
            <TableHead>{t("Company")}</TableHead>
            <TableHead>{t("Task")}</TableHead>
            <TableHead>{t("Node")}</TableHead>
            <TableHead>{t("Target")}</TableHead>
            <TableHead>{t("Result")}</TableHead>
            <TableHead>{t("Reason")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((item) => (
            <TableRow key={item.id}>
              <TableCell className="whitespace-nowrap text-xs">{formatDate(item.occurred_at)}</TableCell>
              <TableCell>{item.company_name}</TableCell>
              <TableCell className="text-xs">{item.task_id ? `#${item.task_id}` : "—"}</TableCell>
              <TableCell className="text-xs">{item.node_name || "—"}</TableCell>
              <TableCell className="font-mono text-xs">{item.target || "—"}</TableCell>
              <TableCell>
                <Badge
                  variant="outline"
                  className={
                    item.decision === "deny"
                      ? "border-destructive/30 bg-destructive/10 text-destructive"
                      : "border-emerald-500/30 bg-emerald-500/10 text-emerald-700"
                  }
                >
                  {item.decision === "deny" ? t("Denied") : t("Allowed")}
                </Badge>
              </TableCell>
              <TableCell className="text-xs">
                {item.reason || "—"}
                {item.scope_revision != null && (
                  <span className="ml-1 text-muted-foreground">r{item.scope_revision}</span>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    );
  }

  return (
    <Card>
      <CardHeader className="gap-3 border-b">
        <CardTitle className="text-base">{t("Access audit")}</CardTitle>
        <div className="flex flex-wrap items-center gap-2">
          <Input
            value={queryInput}
            onChange={(e) => setQueryInput(e.target.value)}
            placeholder={t("Search target or request ID")}
            className="h-8 w-64"
          />
          <FilterSelect
            value={companyId}
            onChange={setCompanyId}
            placeholder={t("Company")}
            options={[["all", t("All companies")], ...companies.map((c) => [String(c.id), c.name] as [string, string])]}
          />
          <FilterSelect
            value={decision}
            onChange={setDecision}
            placeholder={t("Result")}
            options={[
              ["all", t("All results")],
              ["allow", t("Allowed")],
              ["deny", t("Denied")],
            ]}
          />
          <FilterSelect
            value={kind}
            onChange={setKind}
            placeholder={t("Type")}
            options={[
              ["all", t("All types")],
              ["connect", t("Connection")],
              ["dns", "DNS"],
              ["handshake", t("Handshake")],
            ]}
          />
          <FilterSelect
            value={range}
            onChange={setRange}
            placeholder={t("Time range")}
            options={[
              ["1h", t("Last hour")],
              ["24h", t("Last 24 hours")],
              ["7d", t("Last 7 days")],
            ]}
          />
        </div>
      </CardHeader>
      <CardContent className="p-0">{content}</CardContent>
    </Card>
  );
}

function Detail({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <div className="text-muted-foreground text-xs">{label}</div>
      <div className="mt-0.5 break-words">{value}</div>
    </div>
  );
}

function parseLabels(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of raw.split(/[,\n]/)) {
    const [key, ...rest] = part.split("=");
    const k = key.trim();
    const v = rest.join("=").trim();
    if (k && v) out[k] = v;
  }
  return out;
}

function formatAgo(value?: string): string {
  if (!value) return "—";
  const delta = Date.now() - new Date(value).getTime();
  if (Number.isNaN(delta) || delta < 0) return "—";
  const sec = Math.floor(delta / 1000);
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m`;
  const hour = Math.floor(min / 60);
  if (hour < 24) return `${hour}h`;
  return `${Math.floor(hour / 24)}d`;
}

function formatCert(value?: string): string {
  if (!value) return "—";
  const days = Math.ceil((new Date(value).getTime() - Date.now()) / 86_400_000);
  if (Number.isNaN(days)) return "—";
  if (days < 0) return t("Expired");
  return `${days}d`;
}

function formatDate(value?: string): string {
  if (!value) return "—";
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? "—" : d.toLocaleString();
}

function useDebouncedValue<T>(value: T, delay: number): T {
  const [debounced, setDebounced] = React.useState(value);
  React.useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delay);
    return () => window.clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

function useDebouncedQueryParam(key: string) {
  const [param, setParam] = useQueryState(key, "");
  const [input, setInput] = React.useState(param);
  const debounced = useDebouncedValue(input, 300);

  React.useEffect(() => {
    if (debounced !== param) setParam(debounced);
  }, [debounced, param, setParam]);
  React.useEffect(() => {
    setInput((current) => (current === param ? current : param));
  }, [param]);

  return [input, setInput, param] as const;
}
