"use client";

import * as React from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { ArrowUpRightIcon, BuildingIcon, NetworkIcon } from "lucide-react";
import { toast } from "sonner";

import { BackLink } from "@/components/back-link";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type { Company, ScanJob, ScopeRow } from "@/lib/types";

const ASSET_TYPES = ["root_domain", "ip", "subdomain", "app", "service", "endpoint"] as const;

export default function CompanyDetailPage() {
  const params = useSearchParams();
  const id = Number(params?.get("id") ?? "");
  const [company, setCompany] = React.useState<Company | null>(null);
  const [scope, setScope] = React.useState<ScopeRow[]>([]);
  const [counts, setCounts] = React.useState<Record<string, number>>({});
  const [jobs, setJobs] = React.useState<ScanJob[]>([]);
  const [loading, setLoading] = React.useState(true);

  const typeLabel = React.useCallback((type: string) => {
    switch (type) {
      case "root_domain":
        return t("Root domains");
      case "ip":
        return "IP";
      case "subdomain":
        return t("Subdomains");
      case "app":
        return t("Apps");
      case "service":
        return t("Services");
      case "endpoint":
        return t("Endpoints");
      default:
        return type;
    }
  }, []);

  React.useEffect(() => {
    if (!Number.isInteger(id) || id <= 0) {
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    Promise.all([api.company(id), api.assetCounts("", id), api.scanJobs({ company_id: id, limit: 8 })])
      .then(([detail, typeCounts, jobsResp]) => {
        if (cancelled) return;
        setCompany(detail.company);
        setScope(detail.scope ?? []);
        setCounts(typeCounts ?? {});
        setJobs(jobsResp.jobs ?? []);
      })
      .catch((err) => {
        if (!cancelled) toast.error(t("Failed to load company: {error}", { error: (err as Error).message }));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [id]);

  if (loading) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-28 rounded-xl" />
        <div className="grid gap-3 md:grid-cols-3">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-28 rounded-xl" />
          ))}
        </div>
        <Skeleton className="h-64 rounded-xl" />
      </div>
    );
  }
  if (!company) {
    return (
      <Card>
        <CardContent className="py-16 text-center text-muted-foreground text-sm">{t("Company not found.")}</CardContent>
      </Card>
    );
  }

  const total = ASSET_TYPES.reduce((sum, type) => sum + (counts[type] ?? 0), 0);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <BackLink fallback="/function/companies" label={t("Back to companies")} className="px-2 py-1" />
        <div className="ml-auto flex gap-2">
          <Button variant="outline" size="sm" asChild>
            <Link href={`/function/assets?company_id=${company.id}`}>
              <NetworkIcon className="size-4" />
              {t("View assets")}
            </Link>
          </Button>
        </div>
      </div>

      <Card>
        <CardContent className="flex flex-wrap items-start gap-4 py-5">
          <span className="flex size-12 items-center justify-center rounded-xl bg-primary/10 text-primary">
            <BuildingIcon className="size-6" />
          </span>
          <div className="min-w-0 flex-1">
            <h1 className="truncate font-semibold text-xl">{company.name}</h1>
            <p className="mt-1 text-muted-foreground text-xs">
              #{company.id} · {t("{count} assets", { count: total })} ·{" "}
              {t("{count} scope rules", { count: scope.length })}
            </p>
          </div>
        </CardContent>
      </Card>

      <div className="grid gap-3 md:grid-cols-3">
        {ASSET_TYPES.map((type) => (
          <Card key={type}>
            <CardHeader className="pb-1">
              <CardTitle className="text-muted-foreground text-xs uppercase tracking-wide">{typeLabel(type)}</CardTitle>
            </CardHeader>
            <CardContent>
              <div className="flex items-end justify-between gap-2">
                <span className="font-semibold text-2xl tabular-nums">{counts[type] ?? 0}</span>
                <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" asChild>
                  <Link href={`/function/assets?company_id=${company.id}&tab=${type}`}>
                    {t("Open")} <ArrowUpRightIcon className="size-3.5" />
                  </Link>
                </Button>
              </div>
            </CardContent>
          </Card>
        ))}
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">{t("Scope rules")}</CardTitle>
        </CardHeader>
        <CardContent>
          {scope.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t("No scope set")}</p>
          ) : (
            <div className="flex flex-wrap gap-1.5">
              {scope.map((rule) => (
                <Badge key={rule.id} variant="outline" className="max-w-full gap-1 font-mono text-[10px]">
                  <span className="text-muted-foreground">{rule.kind}</span>
                  <span className="truncate">{rule.raw}</span>
                </Badge>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">{t("Recent scan jobs")}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          {jobs.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t("No scan jobs yet")}</p>
          ) : (
            jobs.map((job) => (
              <Link
                key={job.id}
                href={`/scan/jobs/detail?id=${job.id}`}
                className="flex items-center justify-between gap-3 rounded-lg border p-2.5 text-sm transition-colors hover:bg-muted/40"
              >
                <span className="flex min-w-0 items-center gap-2">
                  <Badge variant="outline" className="text-[10px]">
                    {job.status}
                  </Badge>
                  <span className="truncate">
                    #{job.id} {job.name}
                  </span>
                </span>
                <span className="shrink-0 text-muted-foreground text-xs">
                  {formatShortDateTime(job.created_at, { seconds: false, empty: "—" })}
                </span>
              </Link>
            ))
          )}
        </CardContent>
      </Card>
    </div>
  );
}
