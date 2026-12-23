"use client";

import * as React from "react";

import Link from "next/link";

import { CircleAlertIcon, CrosshairIcon, RadarIcon, ServerCogIcon, ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { CompanyAuthorizationDialog } from "@/components/company-authorization-dialog";
import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import { StatCard } from "@/components/stat-card";
import { TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Company, ProxyCoverageResponse, ProxyNode } from "@/lib/types";

const EMPTY: ProxyCoverageResponse = {
  summary: { covered: 0, gaps: 0, overreach: 0, unverified: 0 },
  items: [],
};

export default function ProxyCoveragePage() {
  const [data, setData] = React.useState<ProxyCoverageResponse>(EMPTY);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [companyId, setCompanyId] = useQueryState("company", "all");
  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const [probeOpen, setProbeOpen] = React.useState(false);
  const [authorizationOpen, setAuthorizationOpen] = React.useState(false);
  const [authorizeRequested, setAuthorizeRequested] = useQueryState("authorize", "0");
  const pagination = useClientPagination(data.items, companyId);

  React.useEffect(() => {
    if (authorizeRequested !== "1") return;
    setAuthorizationOpen(true);
    setAuthorizeRequested("0");
  }, [authorizeRequested, setAuthorizeRequested]);

  const load = React.useCallback(async () => {
    setRefreshing(true);
    try {
      const cid = companyId === "all" ? undefined : Number(companyId);
      const [coverage, companyResp] = await Promise.all([api.proxyCoverage(cid), api.companies()]);
      setData(coverage);
      setCompanies(companyResp ?? []);
    } catch (err) {
      toast.error(t("Failed to load network coverage: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, [companyId]);

  React.useEffect(() => {
    void load();
  }, [load]);

  const kpis = [
    {
      label: t("Covered"),
      value: data.summary.covered,
      tone: "emerald" as const,
      icon: <ShieldCheckIcon className="size-4" />,
    },
    {
      label: t("Gaps"),
      value: data.summary.gaps,
      tone: "amber" as const,
      icon: <CircleAlertIcon className="size-4" />,
    },
    {
      label: t("Overreach"),
      value: data.summary.overreach,
      tone: "red" as const,
      icon: <CrosshairIcon className="size-4" />,
    },
    {
      label: t("Unverified"),
      value: data.summary.unverified,
      tone: "muted" as const,
      icon: <RadarIcon className="size-4" />,
    },
  ];
  let content: React.ReactNode;
  if (loading) {
    content = (
      <div className="space-y-2 p-4">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-12 w-full" />
        ))}
      </div>
    );
  } else if (data.items.length === 0) {
    content = (
      <div className="flex flex-col items-center gap-3 px-4 py-14 text-center">
        <RadarIcon className="size-10 text-muted-foreground/50" />
        <div>
          <p className="font-medium">{t("No coverage rows yet")}</p>
          <p className="mt-1 max-w-lg text-muted-foreground text-sm">
            {t(
              "Register the company authorization and install at least one proxy node. Reachability is populated after the first reachability probe.",
            )}
          </p>
        </div>
        <div className="flex gap-2">
          <Button asChild size="sm">
            <Link href="/proxy/nodes">
              <ServerCogIcon className="size-4" /> {t("Open proxy nodes")}
            </Link>
          </Button>
          {(data.authorizations ?? 0) > 0 && (
            <Badge variant="outline" className="border-amber-500/30 bg-amber-500/10 text-amber-700">
              <CircleAlertIcon className="size-3" />{" "}
              {t("{count} authorization(s) registered", { count: data.authorizations ?? 0 })}
            </Badge>
          )}
        </div>
      </div>
    );
  } else {
    content = (
      <div className="scrollbar-soft min-h-0 flex-1 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
        <Table>
          <TableHeader className="sticky top-0 z-10 bg-card">
            <TableRow>
              <TableHead>{t("Company")}</TableHead>
              <TableHead>{t("Authorized scope")}</TableHead>
              <TableHead>{t("Probe port")}</TableHead>
              <TableHead>{t("Reachable nodes")}</TableHead>
              <TableHead>{t("Last verified")}</TableHead>
              <TableHead>{t("Status")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {pagination.pageItems.map((item) => (
              <TableRow key={`${item.company_id}-${item.scope}-${item.port ?? ""}`}>
                <TableCell>{item.company_name}</TableCell>
                <TableCell className="font-mono text-xs">{item.scope}</TableCell>
                <TableCell>{item.port ?? "—"}</TableCell>
                <TableCell>{item.nodes.join(", ") || "—"}</TableCell>
                <TableCell className="text-xs">{item.last_verified_at ?? "—"}</TableCell>
                <TableCell>
                  <CoverageBadge status={item.status} />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <PageHeader
        className="mb-5"
        title={t("Network coverage")}
        description={t(
          "Read-only view of authorized scope versus reachable proxy nodes. Gaps mean a company has permission but no online node can reach the target.",
        )}
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => setAuthorizationOpen(true)}>
              <ShieldCheckIcon className="size-4" /> {t("Authorizations")}
            </Button>
            <Button size="sm" onClick={() => setProbeOpen(true)}>
              <CrosshairIcon className="size-4" /> {t("Probe reachability")}
            </Button>
            <RefreshButton busy={refreshing} onClick={() => void load()} />
          </>
        }
      />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Select value={companyId} onValueChange={setCompanyId}>
          <SelectTrigger className="h-8 w-52">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("All companies")}</SelectItem>
            {companies.map((company) => (
              <SelectItem key={company.id} value={String(company.id)}>
                {company.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <span className="text-muted-foreground text-xs">
          {t("Rows come from company authorizations, not asset ownership.")}
        </span>
      </div>

      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {kpis.map((kpi) => (
          <StatCard key={kpi.label} label={kpi.label} value={kpi.value} tone={kpi.tone} icon={kpi.icon} />
        ))}
      </div>

      <Card className="flex min-h-0 flex-1 flex-col overflow-hidden py-0">
        <CardHeader className="border-b">
          <CardTitle className="text-base">{t("Coverage matrix")}</CardTitle>
        </CardHeader>
        <CardContent className="flex min-h-0 flex-1 flex-col p-0">
          {content}
          {!loading && data.items.length > 0 && (
            <TablePagination
              page={pagination.page}
              pageSize={pagination.pageSize}
              total={pagination.total}
              pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
              onPageChange={pagination.setPage}
              onPageSizeChange={pagination.onPageSizeChange}
            />
          )}
        </CardContent>
      </Card>

      <p className="mt-3 shrink-0 text-muted-foreground text-xs">
        {t(
          "This view never creates or edits network ranges. Company scope remains the source of truth for ownership; authorizations gate task launch.",
        )}
      </p>

      <ProbeDialog
        open={probeOpen}
        onOpenChange={setProbeOpen}
        companies={companies}
        defaultCompany={companyId === "all" ? undefined : Number(companyId)}
        onDone={() => void load()}
      />
      <CompanyAuthorizationDialog
        open={authorizationOpen}
        onOpenChange={setAuthorizationOpen}
        companies={companies}
        defaultCompany={companyId === "all" ? undefined : Number(companyId)}
        onDone={() => void load()}
      />
    </div>
  );
}

function ProbeDialog({
  open,
  onOpenChange,
  companies,
  defaultCompany,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  companies: Company[];
  defaultCompany?: number;
  onDone: () => void;
}) {
  const [company, setCompany] = React.useState("");
  const [target, setTarget] = React.useState("");
  const [port, setPort] = React.useState("443");
  const [scheme, setScheme] = React.useState<"http-connect" | "socks5">("http-connect");
  const [nodeId, setNodeId] = React.useState("auto");
  const [nodes, setNodes] = React.useState<ProxyNode[]>([]);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    if (defaultCompany) {
      setCompany(String(defaultCompany));
      return;
    }
    setCompany(companies[0] ? String(companies[0].id) : "");
  }, [open, defaultCompany, companies]);

  React.useEffect(() => {
    if (!open || !company) {
      setNodes([]);
      return;
    }
    let cancelled = false;
    setNodeId("auto");
    void api
      .proxyNodes({ company_id: Number(company), status: "online", mode: "tunnel", limit: 200 })
      .then((resp) => {
        if (!cancelled) setNodes(resp.items ?? []);
      })
      .catch(() => {
        if (!cancelled) setNodes([]);
      });
    return () => {
      cancelled = true;
    };
  }, [open, company]);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const cid = Number(company);
    const targetPort = Number(port);
    if (!cid || !target.trim() || !targetPort) {
      toast.error(t("Company, target and port are required"));
      return;
    }
    setBusy(true);
    try {
      const result = await api.proxyReachabilityProbe({
        company_id: cid,
        node_id: nodeId === "auto" ? undefined : nodeId,
        target: target.trim(),
        port: targetPort,
        scheme,
      });
      if (result.reachable) {
        toast.success(t("Reachable via {node} in {ms} ms", { node: result.node_name, ms: result.latency_ms }));
        onOpenChange(false);
      } else {
        toast.error(t("Probe failed: {error}", { error: result.error ?? t("unreachable") }));
      }
      onDone();
    } catch (err) {
      toast.error(t("Probe failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{t("Probe reachability")}</DialogTitle>
            <DialogDescription>
              {t(
                "Opens one short-lived stream through an online egress node. The target must already be inside the company's approved scope.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label>{t("Company")}</Label>
            <Select value={company} onValueChange={setCompany}>
              <SelectTrigger className="w-full">
                <SelectValue placeholder={t("Select a company")} />
              </SelectTrigger>
              <SelectContent>
                {companies.map((item) => (
                  <SelectItem key={item.id} value={String(item.id)}>
                    {item.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label>{t("Target node")}</Label>
            <Select value={nodeId} onValueChange={setNodeId}>
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="auto">{t("Auto (first online)")}</SelectItem>
                {nodes.map((node) => (
                  <SelectItem key={node.id} value={node.id}>
                    {node.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label htmlFor="probe-target">{t("Target host or IP")}</Label>
            <Input
              id="probe-target"
              value={target}
              onChange={(event) => setTarget(event.target.value)}
              placeholder="10.10.1.5"
              autoComplete="off"
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div className="space-y-2">
              <Label htmlFor="probe-port">{t("Port")}</Label>
              <Input
                id="probe-port"
                type="number"
                min={1}
                max={65535}
                value={port}
                onChange={(event) => setPort(event.target.value)}
              />
            </div>
            <div className="space-y-2">
              <Label>{t("Protocol")}</Label>
              <Select value={scheme} onValueChange={(value) => setScheme(value as "http-connect" | "socks5")}>
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="http-connect">HTTP CONNECT</SelectItem>
                  <SelectItem value="socks5">SOCKS5</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
              {t("Cancel")}
            </Button>
            <Button type="submit" disabled={busy}>
              {busy ? t("Probing…") : t("Run probe")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function CoverageBadge({ status }: { status: "covered" | "gap" | "overreach" | "unverified" }) {
  const map = {
    covered: {
      label: t("Covered"),
      cls: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700",
      icon: ShieldCheckIcon,
    },
    gap: { label: t("Gap"), cls: "border-amber-500/30 bg-amber-500/10 text-amber-700", icon: CircleAlertIcon },
    overreach: {
      label: t("Overreach"),
      cls: "border-destructive/30 bg-destructive/10 text-destructive",
      icon: CircleAlertIcon,
    },
    unverified: {
      label: t("Unverified"),
      cls: "border-muted-foreground/30 bg-muted text-muted-foreground",
      icon: CircleAlertIcon,
    },
  }[status];
  const Icon = map.icon;
  return (
    <Badge variant="outline" className={map.cls}>
      <Icon className="size-3" /> {map.label}
    </Badge>
  );
}
