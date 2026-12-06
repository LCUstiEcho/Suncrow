"use client";

import * as React from "react";

import Link from "next/link";

import { CircleAlertIcon, RadarIcon, RefreshCwIcon, ServerCogIcon, ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Company, ProxyCoverageResponse } from "@/lib/types";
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
              "Register the company authorization and install at least one proxy node. Reachability is populated after the agent enrollment slice.",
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
    <div className="p-4 md:p-6">
      <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 font-semibold text-xl">
            <RadarIcon className="size-5 text-primary" /> {t("Network coverage")}
          </h1>
          <p className="mt-1 max-w-3xl text-muted-foreground text-sm">
            {t(
              "Read-only view of authorized scope versus reachable proxy nodes. Gaps mean a company has permission but no online node can reach the target.",
            )}
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={() => void load()} disabled={refreshing}>
          <RefreshCwIcon className={cn("size-4", refreshing && "animate-spin")} />
          {t("Refresh")}
        </Button>
      </div>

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
    </div>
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
