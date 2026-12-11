"use client";

import * as React from "react";

import Link from "next/link";

import { CircleAlertIcon, CrosshairIcon, RadarIcon, RefreshCwIcon, ServerCogIcon, ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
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
import { Textarea } from "@/components/ui/textarea";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Company, CompanyAuthorization, ProxyCoverageResponse, ProxyNode } from "@/lib/types";
import { cn } from "@/lib/utils";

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
    { label: t("Covered"), value: data.summary.covered, tone: "text-emerald-700" },
    { label: t("Gaps"), value: data.summary.gaps, tone: "text-amber-700" },
    { label: t("Overreach"), value: data.summary.overreach, tone: "text-destructive" },
    { label: t("Unverified"), value: data.summary.unverified, tone: "text-muted-foreground" },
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
      <Table>
        <TableHeader>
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
          {data.items.map((item) => (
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
    );
  }

  return (
    <div>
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
          <Card key={kpi.label}>
            <CardContent className="p-4">
              <p className="text-muted-foreground text-xs">{kpi.label}</p>
              <p className={cn("mt-1 font-semibold text-2xl tabular-nums", kpi.tone)}>{kpi.value}</p>
            </CardContent>
          </Card>
        ))}
      </div>

      <Card>
        <CardHeader className="border-b">
          <CardTitle className="text-base">{t("Coverage matrix")}</CardTitle>
        </CardHeader>
        <CardContent className="p-0">{content}</CardContent>
      </Card>

      <p className="mt-3 text-muted-foreground text-xs">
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
      <AuthorizationDialog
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

function localInputValue(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function splitScopeLines(raw: string): string[] {
  return raw
    .split(/[\n,]+/)
    .map((value) => value.trim())
    .filter(Boolean);
}

function AuthorizationStatusBadge({ status }: { status: CompanyAuthorization["status"] }) {
  const map = {
    active: { label: t("Active"), cls: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700" },
    scheduled: { label: t("Scheduled"), cls: "border-sky-500/30 bg-sky-500/10 text-sky-700" },
    expired: { label: t("Expired"), cls: "border-amber-500/30 bg-amber-500/10 text-amber-700" },
    revoked: { label: t("Revoked"), cls: "border-destructive/30 bg-destructive/10 text-destructive" },
  }[status];
  return (
    <Badge variant="outline" className={map.cls}>
      {map.label}
    </Badge>
  );
}

function AuthorizationDialog({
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
  const [items, setItems] = React.useState<CompanyAuthorization[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [creating, setCreating] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [authorizedBy, setAuthorizedBy] = React.useState("");
  const [reference, setReference] = React.useState("");
  const [startsAt, setStartsAt] = React.useState(() => localInputValue(new Date()));
  const [endsAt, setEndsAt] = React.useState(() => localInputValue(new Date(Date.now() + 30 * 86400 * 1000)));
  const [documentURL, setDocumentURL] = React.useState("");
  const [domains, setDomains] = React.useState("");
  const [cidrs, setCIDRs] = React.useState("");

  const load = React.useCallback(async (companyID: number) => {
    setLoading(true);
    try {
      const resp = await api.companyAuthorizations(companyID);
      setItems(resp.items ?? []);
    } catch (err) {
      toast.error(t("Failed to load authorizations: {error}", { error: (err as Error).message }));
      setItems([]);
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    if (!open) return;
    const selected = defaultCompany ? String(defaultCompany) : companies[0] ? String(companies[0].id) : "";
    setCompany(selected);
    setCreating(false);
    if (selected) void load(Number(selected));
  }, [open, defaultCompany, companies, load]);

  function selectCompany(value: string) {
    setCompany(value);
    setCreating(false);
    if (value) void load(Number(value));
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const companyID = Number(company);
    if (!companyID || !authorizedBy.trim() || !reference.trim() || !startsAt || !endsAt) {
      toast.error(t("Company, authorizer, reference and both times are required"));
      return;
    }
    const start = new Date(startsAt);
    const end = new Date(endsAt);
    if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime()) || end <= start) {
      toast.error(t("The authorization end must be after its start"));
      return;
    }
    setBusy(true);
    try {
      await api.companyCreateAuthorization(companyID, {
        authorized_by: authorizedBy.trim(),
        authorization_ref: reference.trim(),
        starts_at: start.toISOString(),
        ends_at: end.toISOString(),
        document_url: documentURL.trim(),
        scope: { domains: splitScopeLines(domains), cidrs: splitScopeLines(cidrs) },
      });
      toast.success(t("Authorization recorded"));
      setCreating(false);
      setReference("");
      setDocumentURL("");
      setDomains("");
      setCIDRs("");
      await load(companyID);
      onDone();
    } catch (err) {
      toast.error(t("Failed to create authorization: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  async function revoke(item: CompanyAuthorization) {
    if (
      !window.confirm(
        t("Revoke authorization {ref}? Running tasks lose egress immediately.", { ref: item.authorization_ref }),
      )
    ) {
      return;
    }
    setBusy(true);
    try {
      await api.companyRevokeAuthorization(item.company_id, item.id, "revoked by operator");
      toast.success(t("Authorization revoked"));
      await load(item.company_id);
      onDone();
    } catch (err) {
      toast.error(t("Failed to revoke authorization: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("Company authorizations")}</DialogTitle>
          <DialogDescription>
            {t(
              "An active authorization is required before a task can bind an execution location and egress path. The optional scope snapshot can only narrow the approved company scope.",
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-wrap items-center gap-2">
          <Select value={company} onValueChange={selectCompany}>
            <SelectTrigger className="w-56">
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
          <Button
            type="button"
            size="sm"
            variant={creating ? "outline" : "default"}
            onClick={() => setCreating((v) => !v)}
          >
            {creating ? t("Cancel") : t("New authorization")}
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => company && void load(Number(company))}
            disabled={loading}
          >
            <RefreshCwIcon className="size-4" /> {t("Refresh")}
          </Button>
        </div>

        {creating && (
          <form onSubmit={submit} className="space-y-3 rounded-md border p-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <Label htmlFor="auth-by">{t("Authorized by")}</Label>
                <Input
                  id="auth-by"
                  value={authorizedBy}
                  onChange={(e) => setAuthorizedBy(e.target.value)}
                  placeholder="Security lead"
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-ref">{t("Authorization reference")}</Label>
                <Input
                  id="auth-ref"
                  value={reference}
                  onChange={(e) => setReference(e.target.value)}
                  placeholder="SOW-2026-014"
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-start">{t("Starts at")}</Label>
                <Input
                  id="auth-start"
                  type="datetime-local"
                  value={startsAt}
                  onChange={(e) => setStartsAt(e.target.value)}
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-end">{t("Ends at")}</Label>
                <Input id="auth-end" type="datetime-local" value={endsAt} onChange={(e) => setEndsAt(e.target.value)} />
              </div>
            </div>
            <div className="space-y-1">
              <Label htmlFor="auth-url">{t("Document URL (optional)")}</Label>
              <Input
                id="auth-url"
                value={documentURL}
                onChange={(e) => setDocumentURL(e.target.value)}
                placeholder="https://…"
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <Label htmlFor="auth-domains">{t("Scope domains (optional)")}</Label>
                <Textarea
                  id="auth-domains"
                  rows={4}
                  value={domains}
                  onChange={(e) => setDomains(e.target.value)}
                  placeholder={"corp.example\nlab.example"}
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-cidrs">{t("Scope CIDRs (optional)")}</Label>
                <Textarea
                  id="auth-cidrs"
                  rows={4}
                  value={cidrs}
                  onChange={(e) => setCIDRs(e.target.value)}
                  placeholder={"10.10.0.0/16\n192.168.20.0/24"}
                />
              </div>
            </div>
            <p className="text-muted-foreground text-xs">
              {t("Leave both scope fields empty to use the whole approved company scope.")}
            </p>
            <DialogFooter>
              <Button type="submit" disabled={busy}>
                {busy ? t("Saving…") : t("Record authorization")}
              </Button>
            </DialogFooter>
          </form>
        )}

        <div className="overflow-hidden rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Reference")}</TableHead>
                <TableHead>{t("Window")}</TableHead>
                <TableHead>{t("Scope")}</TableHead>
                <TableHead>{t("Status")}</TableHead>
                <TableHead className="text-right">{t("Action")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {loading ? (
                <TableRow>
                  <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                    {t("Loading…")}
                  </TableCell>
                </TableRow>
              ) : items.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                    {t("No authorizations yet. Create one before binding a task.")}
                  </TableCell>
                </TableRow>
              ) : (
                items.map((item) => (
                  <TableRow key={item.id}>
                    <TableCell>
                      <div className="font-medium">{item.authorization_ref}</div>
                      <div className="text-muted-foreground text-xs">{item.authorized_by}</div>
                    </TableCell>
                    <TableCell className="text-xs">
                      <div>{new Date(item.starts_at).toLocaleString()}</div>
                      <div className="text-muted-foreground">{new Date(item.ends_at).toLocaleString()}</div>
                    </TableCell>
                    <TableCell className="text-xs">
                      {item.scope_entries > 0
                        ? t("{count} snapshot entries", { count: item.scope_entries })
                        : t("Whole company scope")}
                    </TableCell>
                    <TableCell>
                      <AuthorizationStatusBadge status={item.status} />
                    </TableCell>
                    <TableCell className="text-right">
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        disabled={busy || !item.active}
                        onClick={() => void revoke(item)}
                      >
                        {t("Revoke")}
                      </Button>
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>
      </DialogContent>
    </Dialog>
  );
}
