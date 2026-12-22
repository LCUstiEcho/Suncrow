"use client";

import * as React from "react";

import Link from "next/link";
import { useRouter } from "next/navigation";

import {
  ActivityIcon,
  CrosshairIcon,
  PlusIcon,
  RadioTowerIcon,
  ShieldAlertIcon,
  Trash2Icon,
  UnlinkIcon,
} from "lucide-react";
import { toast } from "sonner";

import { AccessAttributionBadge, AccessNetworkPathBadge, AccessStatusBadge } from "@/components/access/access-badges";
import { AccessEmptyState } from "@/components/access/access-empty";
import { AccessPostureBanner } from "@/components/access/access-posture-banner";
import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import { StatCard } from "@/components/stat-card";
import { DEFAULT_TABLE_PAGE_SIZE, TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAccessStatus } from "@/hooks/use-access-status";
import { useDebouncedQueryParam } from "@/hooks/use-debounced-query-param";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { AccessCounts, PostexSession, WebShellConnection } from "@/lib/types";
import { useAuth } from "@/providers/auth-provider";
import { useCompanyStore } from "@/stores/company/company-store";

const KINDS = ["all", "webshell", "c2"] as const;
const STATUSES = ["all", "active", "idle", "stale", "offline", "closing", "closed", "killed"] as const;

const EMPTY_COUNTS: AccessCounts = {
  active_sessions: 0,
  awaiting_approval: 0,
  degraded_c2_servers: 0,
  unattributed_sessions: 0,
};

function formatTime(value?: string): string {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}

export default function AccessOverviewPage() {
  const router = useRouter();
  const { can } = useAuth();
  const { status, loading: statusLoading } = useAccessStatus();
  const companyId = useCompanyStore((s) => s.companyId);
  const [kind, setKind] = useQueryState("kind", "all", KINDS);
  const [statusFilter, setStatusFilter] = useQueryState("status", "all", STATUSES);
  const [queryInput, setQueryInput, query] = useDebouncedQueryParam("q");

  const [sessions, setSessions] = React.useState<PostexSession[]>([]);
  const [total, setTotal] = React.useState(0);
  const [connections, setConnections] = React.useState<WebShellConnection[]>([]);
  const [counts, setCounts] = React.useState<AccessCounts>(EMPTY_COUNTS);
  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const [gcBusy, setGcBusy] = React.useState(false);
  const [page, setPage] = React.useState(1);
  const [pageSize, setPageSize] = React.useState(DEFAULT_TABLE_PAGE_SIZE);
  const seq = React.useRef(0);

  const c2Visible = Boolean(status?.c2_enabled) || can("system_admin");

  const load = React.useCallback(
    async (quiet = false) => {
      if (!status?.enabled) return;
      const id = ++seq.current;
      if (!quiet) setRefreshing(true);
      try {
        const [sessionResp, countResp, connectionResp] = await Promise.all([
          api.accessSessions({
            company: companyId,
            kind: kind === "all" ? undefined : kind,
            status: statusFilter === "all" ? undefined : statusFilter,
            q: query.trim() || undefined,
            limit: pageSize,
            offset: (page - 1) * pageSize,
          }),
          api.accessOverview(companyId),
          api.webshellConnections(companyId).catch(() => ({ connections: [], count: 0 })),
        ]);
        if (id !== seq.current) return;
        const nextTotal = sessionResp.total ?? sessionResp.sessions.length;
        if (nextTotal === 0 && page > 1) {
          setPage(1);
        } else if (nextTotal > 0 && (page - 1) * pageSize >= nextTotal) {
          setPage(Math.max(1, Math.ceil(nextTotal / pageSize)));
        }
        setSessions(sessionResp.sessions);
        setTotal(nextTotal);
        setCounts(countResp);
        setConnections(connectionResp.connections);
      } catch (err) {
        if (id === seq.current) toast.error((err as Error).message);
      } finally {
        if (id === seq.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [status?.enabled, companyId, kind, statusFilter, query, page, pageSize],
  );

  React.useEffect(() => {
    void load();
  }, [load]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: filters reset pagination.
  React.useEffect(() => {
    setPage(1);
  }, [companyId, kind, statusFilter, query]);

  React.useEffect(() => {
    if (!status?.enabled) return;
    return setVisibleInterval(() => void load(true), 15000);
  }, [status?.enabled, load]);

  const transportByConnection = React.useMemo(() => {
    const map = new Map<number, string>();
    for (const connection of connections) map.set(connection.id, connection.transport);
    return map;
  }, [connections]);

  const purgeArtifacts = async () => {
    setGcBusy(true);
    try {
      const result = await api.accessArtifactGC();
      toast.success(t("Expired artifacts removed: {count}.", { count: result.removed }));
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setGcBusy(false);
    }
  };

  if (statusLoading) {
    return (
      <div className="flex flex-1 flex-col gap-4">
        <Skeleton className="h-16 w-full" />
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-24 w-full" />
          ))}
        </div>
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }

  if (!status?.enabled) {
    return (
      <div className="flex flex-1 flex-col gap-4">
        <PageHeader
          title={t("Access overview")}
          description={t("C2 and WebShell sessions, scoped to the active company.")}
        />
        <AccessEmptyState
          icon={<ShieldAlertIcon />}
          title={t("Access Plane is disabled")}
          description={t("A SystemAdmin can enable it under System Settings → Access Plane.")}
        />
      </div>
    );
  }

  return (
    <div className="flex flex-1 flex-col gap-4">
      <PageHeader
        title={t("Access overview")}
        description={t("C2 and WebShell sessions, scoped to the active company.")}
        actions={
          <>
            <RefreshButton onClick={() => void load()} busy={refreshing} />
            {can("system_admin") && (
              <Button variant="outline" size="sm" onClick={() => void purgeArtifacts()} disabled={gcBusy}>
                <Trash2Icon className="size-4" />
                {gcBusy ? t("Cleaning…") : t("Purge expired artifacts")}
              </Button>
            )}
            {can("operate") && (
              <Button size="sm" asChild>
                <Link prefetch={false} href="/access/webshell?create=1">
                  <PlusIcon className="size-4" />
                  {t("New connection")}
                </Link>
              </Button>
            )}
          </>
        }
      />

      <AccessPostureBanner counts={counts} status={status} />

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard
          label={t("Active sessions")}
          value={counts.active_sessions}
          icon={<ActivityIcon className="size-4" />}
          tone="emerald"
        />
        <StatCard
          label={t("Awaiting approval")}
          value={counts.awaiting_approval}
          icon={<ShieldAlertIcon className="size-4" />}
          tone={counts.awaiting_approval > 0 ? "amber" : "muted"}
        />
        <StatCard
          label={t("Unattributed sessions")}
          value={counts.unattributed_sessions}
          icon={<UnlinkIcon className="size-4" />}
          tone={counts.unattributed_sessions > 0 ? "amber" : "muted"}
        />
        {c2Visible && (
          <StatCard
            label={t("Degraded C2 servers")}
            value={counts.degraded_c2_servers}
            icon={<RadioTowerIcon className="size-4" />}
            tone={counts.degraded_c2_servers > 0 ? "red" : "muted"}
          />
        )}
      </div>

      <Card className="flex min-h-0 flex-1 flex-col overflow-hidden py-0">
        <CardContent className="flex min-h-0 flex-1 flex-col gap-3 p-3">
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={queryInput}
              onChange={(e) => setQueryInput(e.target.value)}
              placeholder={t("Search target, host or user…")}
              className="h-8 max-w-xs"
            />
            <Select value={kind} onValueChange={setKind}>
              <SelectTrigger size="sm" className="w-36">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("All kinds")}</SelectItem>
                <SelectItem value="webshell">{t("WebShell")}</SelectItem>
                {c2Visible && <SelectItem value="c2">{t("C2")}</SelectItem>}
              </SelectContent>
            </Select>
            <Select value={statusFilter} onValueChange={setStatusFilter}>
              <SelectTrigger size="sm" className="w-36">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {STATUSES.map((value) => (
                  <SelectItem key={value} value={value}>
                    {value === "all" ? t("All statuses") : value.charAt(0).toUpperCase() + value.slice(1)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <span className="ml-auto text-muted-foreground text-xs">{t("{count} sessions", { count: total })}</span>
            <RefreshButton onClick={() => void load()} busy={refreshing} />
          </div>

          {loading ? (
            <div className="space-y-2">
              {[0, 1, 2, 3].map((i) => (
                <Skeleton key={i} className="h-11 w-full" />
              ))}
            </div>
          ) : sessions.length === 0 ? (
            <AccessEmptyState
              icon={<CrosshairIcon />}
              title={t("No Access sessions yet")}
              description={
                c2Visible
                  ? t("Probe a WebShell connection or sync a C2 server to create a session.")
                  : t("Probe a WebShell connection to create a session.")
              }
              actionLabel={can("operate") ? t("Open WebShell") : undefined}
              onAction={can("operate") ? () => router.push("/access/webshell") : undefined}
            />
          ) : (
            <div className="scrollbar-soft min-h-0 flex-1 overflow-auto rounded-md border [&>[data-slot=table-container]]:overflow-visible">
              <Table>
                <TableHeader className="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead>{t("Target")}</TableHead>
                    <TableHead>{t("Kind")}</TableHead>
                    <TableHead>{t("Company")}</TableHead>
                    <TableHead>{t("Asset")}</TableHead>
                    <TableHead>{t("Status")}</TableHead>
                    <TableHead>{t("Network")}</TableHead>
                    <TableHead>{t("Pending")}</TableHead>
                    <TableHead>{t("Last seen")}</TableHead>
                    <TableHead>{t("Owner")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {sessions.map((session) => {
                    const target = session.hostname || session.target_host || `#${session.id}`;
                    const transport = session.webshell_connection_id
                      ? transportByConnection.get(session.webshell_connection_id)
                      : undefined;
                    const path = session.kind === "c2" ? "provider" : (transport ?? "direct");
                    const href =
                      session.kind === "c2"
                        ? `/access/c2/detail?id=${session.id}`
                        : `/access/webshell?id=${session.webshell_connection_id ?? ""}&session=${session.id}`;
                    return (
                      <TableRow key={session.id} className="cursor-pointer" onClick={() => router.push(href)}>
                        <TableCell className="font-medium">
                          <div className="flex flex-col">
                            <span>{target}</span>
                            <span className="font-mono text-[11px] text-muted-foreground">
                              #{session.id} {session.username ? `· ${session.username}` : ""}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell className="capitalize">{session.kind}</TableCell>
                        <TableCell>{session.company_name || session.company_id}</TableCell>
                        <TableCell>
                          <div className="flex flex-col gap-1">
                            <span className="text-sm">
                              {session.asset_label || (session.asset_id ? `#${session.asset_id}` : "—")}
                            </span>
                            <AccessAttributionBadge
                              status={session.attribution_status}
                              method={session.attribution_method}
                            />
                          </div>
                        </TableCell>
                        <TableCell>
                          <AccessStatusBadge status={session.status} />
                        </TableCell>
                        <TableCell>
                          <AccessNetworkPathBadge path={path} />
                        </TableCell>
                        <TableCell className="tabular-nums">
                          {session.pending_action_count > 0 ? (
                            <span className="font-medium text-amber-600 dark:text-amber-400">
                              {session.pending_action_count}
                            </span>
                          ) : (
                            "—"
                          )}
                        </TableCell>
                        <TableCell className="whitespace-nowrap text-muted-foreground text-xs">
                          {formatTime(session.last_seen_at)}
                        </TableCell>
                        <TableCell className="text-muted-foreground text-xs">
                          {session.owner_user_id ? `#${session.owner_user_id}` : "—"}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
        <TablePagination
          page={page}
          pageSize={pageSize}
          total={total}
          pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
          onPageChange={setPage}
          onPageSizeChange={(nextSize) => {
            setPageSize(nextSize);
            setPage(1);
          }}
        />
      </Card>
    </div>
  );
}
