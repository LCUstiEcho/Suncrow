"use client";

import * as React from "react";

import {
  Building2Icon,
  CheckCircle2Icon,
  ChevronLeftIcon,
  ChevronRightIcon,
  DatabaseIcon,
  DownloadIcon,
  EyeIcon,
  EyeOffIcon,
  HistoryIcon,
  Loader2Icon,
  PlayIcon,
  PlugZapIcon,
  RefreshCwIcon,
  SaveIcon,
  SearchIcon,
  ShieldAlertIcon,
  Trash2Icon,
  UserRoundIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { scopeFromLines } from "@/app/(main)/scan/_components/scan-shared";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type {
  AssetSourceConfig,
  AssetSourceImportResult,
  AssetSourceQuery,
  AssetSourceRun,
  AssetSourceRunItem,
  Company,
  FofaAccountInfo,
} from "@/lib/types";

const DEFAULT_FIELDS =
  "host,ip,port,protocol,domain,title,server,icp,link,icon_hash,jarm,cname,country,province,city,os";
const RUN_ITEMS_PAGE = 100;
const SYNC_MAX_ROWS = 5000;
const FIELD_OPTIONS = [
  "host",
  "ip",
  "port",
  "protocol",
  "domain",
  "title",
  "server",
  "icp",
  "link",
  "jarm",
  "cname",
  "country",
  "province",
  "city",
  "os",
  "lastupdatetime",
  "icon_hash",
  "product",
  "product_category",
  "banner",
  "header",
  "cert",
  "fid",
];

export function FofaPanel() {
  const [status, setStatus] = React.useState<AssetSourceConfig | null>(null);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [queries, setQueries] = React.useState<AssetSourceQuery[]>([]);
  const [runs, setRuns] = React.useState<AssetSourceRun[]>([]);
  const [companyId, setCompanyId] = React.useState("");
  const [baseURL, setBaseURL] = React.useState("https://fofa.info");
  const [apiKey, setApiKey] = React.useState("");
  const [showKey, setShowKey] = React.useState(false);
  const [enabled, setEnabled] = React.useState(false);
  const [queryText, setQueryText] = React.useState("");
  const [fields, setFields] = React.useState(DEFAULT_FIELDS);
  const [page, setPage] = React.useState(1);
  const [pageSize, setPageSize] = React.useState(100);
  const [pages, setPages] = React.useState(3);
  const [full, setFull] = React.useState(false);
  const [queryName, setQueryName] = React.useState("");
  const [busy, setBusy] = React.useState("");
  const [run, setRun] = React.useState<AssetSourceRun | null>(null);
  const [items, setItems] = React.useState<AssetSourceRunItem[]>([]);
  const [itemsTotal, setItemsTotal] = React.useState(0);
  const [itemOffset, setItemOffset] = React.useState(0);
  const [selected, setSelected] = React.useState<Set<string>>(new Set());
  const [confirmed, setConfirmed] = React.useState(false);
  const [importResult, setImportResult] = React.useState<AssetSourceImportResult | null>(null);
  const [scanBusy, setScanBusy] = React.useState(false);
  const [accountInfo, setAccountInfo] = React.useState<FofaAccountInfo | null>(null);
  const [effectiveFields, setEffectiveFields] = React.useState<string[]>([]);
  const [droppedFields, setDroppedFields] = React.useState<string[]>([]);
  const [syncSummary, setSyncSummary] = React.useState<{
    pages: number;
    rows: number;
    total: number;
    truncated: boolean;
    imported?: number;
    skipped?: number;
  } | null>(null);

  const refresh = React.useCallback(async () => {
    try {
      const [s, c, q, r] = await Promise.all([
        api.fofaStatus(),
        api.companies(),
        api.fofaQueries(companyId ? Number(companyId) : undefined),
        api.fofaRuns(companyId ? Number(companyId) : undefined),
      ]);
      setStatus(s);
      setBaseURL(s.base_url || "https://fofa.info");
      setAccountInfo(s.last_info ?? null);
      setEnabled(s.enabled);
      setCompanies(c);
      setQueries(q.queries ?? []);
      setRuns(r.runs ?? []);
    } catch (e) {
      toast.error(t("Failed to read FOFA status: {error}", { error: (e as Error).message }));
    }
  }, [companyId]);

  React.useEffect(() => {
    void refresh();
  }, [refresh]);

  const configured = !!status?.configured;
  const company = companies.find((c) => String(c.id) === companyId);
  const selectableItems = React.useMemo(() => items.filter((item) => !item.imported), [items]);
  const fieldTokens = React.useMemo(
    () =>
      fields
        .split(",")
        .map((v) => v.trim())
        .filter(Boolean),
    [fields],
  );
  const toggleField = (name: string) => {
    setFields((prev) => {
      const tokens = prev
        .split(",")
        .map((v) => v.trim())
        .filter(Boolean);
      const next = tokens.includes(name) ? tokens.filter((v) => v !== name) : [...tokens, name];
      return next.join(",");
    });
  };

  const loadRun = React.useCallback(async (runID: number, offset = 0) => {
    const [runResult, itemResult] = await Promise.all([
      api.fofaRun(runID),
      api.fofaRunItems(runID, RUN_ITEMS_PAGE, offset),
    ]);
    setRun(runResult.run);
    setItems(itemResult.items ?? []);
    setItemsTotal(itemResult.total ?? 0);
    setItemOffset(offset);
    setSelected(new Set());
    setConfirmed(false);
    setImportResult(null);
  }, []);

  const loadItems = async (runID: number, offset: number) => {
    setBusy("preview");
    try {
      const itemResult = await api.fofaRunItems(runID, RUN_ITEMS_PAGE, offset);
      setItems(itemResult.items ?? []);
      setItemsTotal(itemResult.total ?? 0);
      setItemOffset(offset);
    } catch (e) {
      toast.error(t("Failed to load FOFA run: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const resetPreview = React.useCallback(() => {
    setRun(null);
    setItems([]);
    setItemsTotal(0);
    setItemOffset(0);
    setSelected(new Set());
    setImportResult(null);
    setSyncSummary(null);
    setConfirmed(false);
    setEffectiveFields([]);
    setDroppedFields([]);
  }, []);

  const closePreview = React.useCallback(() => {
    resetPreview();
  }, [resetPreview]);

  const saveConfig = async () => {
    setBusy("config");
    try {
      const cfg = await api.fofaConfig({
        enabled,
        base_url: baseURL.trim(),
        api_key: apiKey.trim() || undefined,
      });
      setStatus(cfg);
      setApiKey("");
      toast.success(t("FOFA settings saved"));
      await refresh();
    } catch (e) {
      toast.error(t("Failed to save FOFA settings: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const testConnection = async () => {
    setBusy("test");
    try {
      const cfg = await api.fofaConfig({
        enabled,
        base_url: baseURL.trim(),
        api_key: apiKey.trim() || undefined,
      });
      setStatus(cfg);
      setApiKey("");
      const r = await api.fofaTest();
      setAccountInfo(r.info ?? null);
      toast.success(
        t("FOFA connection OK (account {user}, FOFA points {points})", {
          user: r.info?.username ?? "-",
          points: r.info?.fofa_point ?? 0,
        }),
      );
      await refresh();
    } catch (e) {
      toast.error(t("FOFA connection failed: {error}", { error: (e as Error).message }));
      await refresh();
    } finally {
      setBusy("");
    }
  };

  const search = async (queryID?: number, queryOverride?: string, fieldsOverride?: string) => {
    if (!companyId) {
      toast.error(t("Select the target company before searching"));
      return;
    }
    setBusy("search");
    setImportResult(null);
    setSyncSummary(null);
    setConfirmed(false);
    setSelected(new Set());
    try {
      const r = await api.fofaSearch({
        query_id: queryID,
        company_id: Number(companyId),
        query: queryOverride ?? queryText,
        fields: (fieldsOverride ?? fields)
          .split(",")
          .map((v) => v.trim())
          .filter(Boolean),
        page,
        size: pageSize,
        full,
      });
      setRun(r.run);
      setItems(r.items ?? []);
      setItemsTotal(r.stored ?? r.items?.length ?? 0);
      setItemOffset(0);
      setEffectiveFields(r.fields ?? []);
      setDroppedFields(r.dropped_fields ?? []);
      toast.success(t("FOFA returned {count} rows (total {total})", { count: r.items?.length ?? 0, total: r.total }));
      if ((r.dropped_fields ?? []).length > 0) {
        toast.info(
          t("Skipped fields without plan permission: {fields}", {
            fields: (r.dropped_fields ?? []).join(", "),
          }),
        );
      }
      setRuns((prev) => [r.run, ...prev.filter((x) => x.id !== r.run.id)].slice(0, 50));
    } catch (e) {
      toast.error(t("FOFA search failed: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const syncAll = async () => {
    if (!companyId) {
      toast.error(t("Select the target company before searching"));
      return;
    }
    if (!confirmed) {
      toast.error(t("Confirm these assets are authorized for the selected company"));
      return;
    }
    setBusy("sync");
    setImportResult(null);
    setSyncSummary(null);
    setSelected(new Set());
    try {
      const r = await api.fofaSync({
        company_id: Number(companyId),
        query: queryText,
        fields: fieldTokens,
        page,
        pages,
        size: pageSize,
        full,
        auto_import: true,
        confirm_authorized: true,
      });
      setRun(r.run);
      setItems(r.items ?? []);
      setItemsTotal(r.stored ?? r.items?.length ?? 0);
      setItemOffset(0);
      setEffectiveFields(r.fields ?? []);
      setDroppedFields(r.dropped_fields ?? []);
      setSyncSummary({
        pages: r.pages_fetched,
        rows: r.run.returned_count,
        total: r.total,
        truncated: r.truncated,
        imported: r.import?.imported,
        skipped: r.import?.skipped,
      });
      if (r.import) {
        setImportResult(r.import);
        toast.success(
          t("FOFA sync imported {imported} rows into {company}", {
            imported: r.import.imported,
            company: company?.name ?? "",
          }),
        );
      } else {
        toast.success(t("FOFA sync fetched {count} rows", { count: r.run.returned_count }));
      }
      if (r.truncated) {
        toast.info(t("FOFA sync stopped at the safety limit; narrow the query or fetch fewer pages."));
      }
      if ((r.dropped_fields ?? []).length > 0) {
        toast.info(
          t("Skipped fields without plan permission: {fields}", {
            fields: (r.dropped_fields ?? []).join(", "),
          }),
        );
      }
      await refresh();
    } catch (e) {
      toast.error(t("FOFA sync failed: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const saveQuery = async () => {
    if (!queryText.trim()) return toast.error(t("Query is required"));
    setBusy("save-query");
    try {
      await api.fofaCreateQuery({
        company_id: companyId ? Number(companyId) : undefined,
        name: queryName.trim() || queryText.trim().slice(0, 60),
        query: queryText.trim(),
        fields: fields
          .split(",")
          .map((v) => v.trim())
          .filter(Boolean),
        full,
        page_size: pageSize,
      });
      setQueryName("");
      toast.success(t("FOFA query saved"));
      await refresh();
    } catch (e) {
      toast.error(t("Failed to save query: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const deleteQuery = async (id: number) => {
    try {
      await api.fofaDeleteQuery(id);
      setQueries((prev) => prev.filter((q) => q.id !== id));
    } catch (e) {
      toast.error(t("Failed to delete query: {error}", { error: (e as Error).message }));
    }
  };

  const toggleSelected = (externalID: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(externalID)) next.delete(externalID);
      else next.add(externalID);
      return next;
    });
  };

  const selectAll = () => {
    const ids = selectableItems.map((item) => item.external_id).filter(Boolean);
    setSelected((prev) => {
      const next = new Set(prev);
      const allSelected = ids.length > 0 && ids.every((id) => next.has(id));
      for (const id of ids) {
        if (allSelected) next.delete(id);
        else next.add(id);
      }
      return next;
    });
  };

  const previewRun = async (runID: number) => {
    setBusy("preview");
    try {
      await loadRun(runID);
    } catch (e) {
      toast.error(t("Failed to load FOFA run: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const importSelected = async () => {
    if (!run || !companyId) return;
    if (!confirmed) return toast.error(t("Confirm these assets are authorized for the selected company"));
    const externalIDs =
      selected.size > 0 ? Array.from(selected) : selectableItems.map((item) => item.external_id).filter(Boolean);
    if (externalIDs.length === 0) return toast.error(t("Select at least one row"));
    setBusy("import");
    try {
      const result = await api.fofaImport({
        run_id: run.id,
        company_id: Number(companyId),
        external_ids: externalIDs,
        confirm_authorized: true,
      });
      await loadRun(run.id);
      setImportResult(result);
      toast.success(
        t("Imported {imported} FOFA rows into {company}", { imported: result.imported, company: company?.name ?? "" }),
      );
      await refresh();
    } catch (e) {
      toast.error(t("FOFA import failed: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const importAllRemaining = async () => {
    if (!run || !companyId) return;
    if (!confirmed) return toast.error(t("Confirm these assets are authorized for the selected company"));
    setBusy("import");
    try {
      const result = await api.fofaImport({
        run_id: run.id,
        company_id: Number(companyId),
        external_ids: [],
        confirm_authorized: true,
      });
      await loadRun(run.id);
      setImportResult(result);
      toast.success(
        t("Imported {imported} FOFA rows into {company}", { imported: result.imported, company: company?.name ?? "" }),
      );
      await refresh();
    } catch (e) {
      toast.error(t("FOFA import failed: {error}", { error: (e as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const createScan = async () => {
    if (!importResult || !companyId) return;
    setScanBusy(true);
    try {
      const targets = scanTargets(importResult.targets);
      const r = await api.scanCreateJob({
        name: `FOFA ${run?.query ?? ""}`.trim().slice(0, 120),
        company_id: Number(companyId),
        target_source: "fofa",
        target_source_ref: {
          run_id: importResult.run.id,
          query: importResult.run.query,
          run_items: importResult.run.returned_count,
        },
        scope: scopeFromLines(targets.join("\n")),
        start: false,
      });
      toast.success(t("Scan job {id} created from FOFA targets", { id: r.job.id }));
    } catch (e) {
      toast.error(t("Failed to create scan job: {error}", { error: (e as Error).message }));
    } finally {
      setScanBusy(false);
    }
  };

  return (
    <div className="space-y-4">
      <Card className="border-primary/20 bg-primary/[0.03]">
        <CardContent className="flex flex-col gap-4 py-4 lg:flex-row lg:items-center lg:justify-between">
          <div className="flex min-w-0 items-start gap-3">
            <div className="rounded-lg bg-primary/10 p-2 text-primary">
              <Building2Icon className="size-5" />
            </div>
            <div className="min-w-0 space-y-1.5">
              <p className="font-medium text-sm">{t("Target company")}</p>
              <Select
                value={companyId}
                onValueChange={(value) => {
                  setCompanyId(value);
                  resetPreview();
                }}
              >
                <SelectTrigger className="h-8 w-64 max-w-full">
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
              {!companyId && (
                <p className="text-amber-600 text-xs">{t("Select a company to search, import and scan.")}</p>
              )}
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2 self-start lg:self-auto">
            <Badge variant={fofaBadgeVariant(status, configured)}>{fofaStatusText(status, configured)}</Badge>
            <Button variant="ghost" size="sm" onClick={() => void refresh()}>
              <RefreshCwIcon className="size-4" /> {t("Refresh")}
            </Button>
          </div>
        </CardContent>
      </Card>

      <div className="grid items-stretch gap-4 xl:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-4">
          <Card>
            <CardHeader className="flex flex-row items-center justify-between">
              <CardTitle className="flex items-center gap-2 text-base">
                <PlugZapIcon className="size-4" /> {t("FOFA connection")}
              </CardTitle>
              <span className="text-muted-foreground text-xs">
                {configured ? t("API key stored") : t("Not configured yet")}
              </span>
            </CardHeader>
            <CardContent className="space-y-3">
              <p className="text-muted-foreground text-xs">
                {t(
                  "FOFA is an external asset index. Queries run on the control plane; the API key never reaches the browser or scan containers.",
                )}
              </p>
              {status?.last_error && (
                <p className="rounded-md border border-amber-500/30 bg-amber-500/5 px-2 py-1 text-amber-600 text-xs">
                  {status.last_error}
                </p>
              )}
              <div className="grid gap-3 md:grid-cols-2">
                <div className="space-y-1.5">
                  <Label>{t("API base URL")}</Label>
                  <Input value={baseURL} onChange={(e) => setBaseURL(e.target.value)} placeholder="https://fofa.info" />
                </div>
                <div className="space-y-1.5">
                  <Label>{t("API key (leave empty to keep the current value)")}</Label>
                  <div className="relative">
                    <Input
                      type={showKey ? "text" : "password"}
                      value={apiKey}
                      onChange={(e) => setApiKey(e.target.value)}
                      placeholder="••••••••"
                      className="pr-9"
                      autoComplete="new-password"
                    />
                    <button
                      type="button"
                      onClick={() => setShowKey((v) => !v)}
                      className="absolute inset-y-0 right-0 flex w-9 items-center justify-center text-muted-foreground hover:text-foreground"
                      aria-label={showKey ? t("Hide API key") : t("Show API key")}
                    >
                      {showKey ? <EyeOffIcon className="size-4" /> : <EyeIcon className="size-4" />}
                    </button>
                  </div>
                  <p className="text-muted-foreground text-[11px]">
                    {t("API Key authentication only; no email is required.")}
                  </p>
                </div>
                <label htmlFor="fofa-enabled" className="flex items-center gap-2 self-end pb-2 text-sm">
                  <Checkbox id="fofa-enabled" checked={enabled} onCheckedChange={(v) => setEnabled(v === true)} />
                  {t("Enable this asset source")}
                </label>
              </div>
              <div className="flex flex-wrap gap-2">
                <Button size="sm" onClick={() => void saveConfig()} disabled={busy === "config"}>
                  <SaveIcon className="size-4" /> {t("Save settings")}
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void testConnection()}
                  disabled={busy === "test" || (!configured && !apiKey.trim())}
                >
                  <CheckCircle2Icon className="size-4" /> {t("Test connection")}
                </Button>
              </div>
            </CardContent>
          </Card>

          <Card className="flex flex-1 flex-col">
            <CardHeader className="flex flex-row items-center justify-between gap-2">
              <CardTitle className="flex items-center gap-2 text-base">
                <UserRoundIcon className="size-4" />
                {t("Account info")}
              </CardTitle>
              {accountInfo && (
                <Badge variant="outline">{accountInfo.isvip ? `VIP ${accountInfo.vip_level ?? "-"}` : t("Free")}</Badge>
              )}
            </CardHeader>
            <CardContent className="flex flex-1 flex-col justify-between gap-4">
              {accountInfo ? (
                <>
                  <div className="grid gap-2 sm:grid-cols-3">
                    <AccountMetric label={t("FOFA points")} value={formatNumber(accountInfo.fofa_point)} accent />
                    <AccountMetric
                      label={t("Remaining API queries")}
                      value={formatNumber(accountInfo.remain_api_query)}
                    />
                    <AccountMetric
                      label={t("Remaining API data rows")}
                      value={formatNumber(accountInfo.remain_api_data)}
                    />
                  </div>
                  <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
                    <InfoStat label={t("Account")} value={accountInfo.username || accountInfo.email || "-"} />
                    <InfoStat label={t("Expires")} value={accountInfo.expiration || "-"} />
                    <InfoStat label={t("Remaining free points")} value={formatNumber(accountInfo.remain_free_point)} />
                    <InfoStat label={t("Last verified")} value={formatTime(status?.last_test_at)} />
                  </div>
                  <div className="rounded-lg border border-dashed bg-muted/20 px-3 py-2 text-[11px] text-muted-foreground">
                    {t(
                      "API key stays on the control plane; each sync is capped at 20 pages / 5,000 rows and deduplicated.",
                    )}
                  </div>
                </>
              ) : (
                <div className="flex flex-1 flex-col items-center justify-center gap-2 py-8 text-center">
                  <UserRoundIcon className="size-8 text-muted-foreground/40" />
                  <p className="max-w-56 text-muted-foreground text-xs">
                    {t("Test the connection to load account quota and expiry.")}
                  </p>
                </div>
              )}
            </CardContent>
          </Card>
        </div>

        <Card id="fofa-search-card" className="scroll-mt-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <SearchIcon className="size-4" /> {t("Search and preview")}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            {(!configured || !enabled) && (
              <p className="rounded-md border border-amber-500/30 bg-amber-500/5 px-3 py-2 text-amber-700 text-xs dark:text-amber-400">
                {t("Save and enable the FOFA asset source before searching.")}
              </p>
            )}
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label>{t("Start page")}</Label>
                <Input
                  type="number"
                  min={1}
                  max={100}
                  value={page}
                  onChange={(e) => setPage(Math.min(100, Math.max(1, Number(e.target.value) || 1)))}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t("Rows per page")}</Label>
                <Select value={String(pageSize)} onValueChange={(v) => setPageSize(Number(v))}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {[50, 100, 200].map((size) => (
                      <SelectItem key={size} value={String(size)}>
                        {size}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>{t("Pages to sync")}</Label>
                <Input
                  type="number"
                  min={1}
                  max={20}
                  value={pages}
                  onChange={(e) => setPages(Math.min(20, Math.max(1, Number(e.target.value) || 1)))}
                />
              </div>
              <label htmlFor="fofa-full" className="flex items-center gap-2 self-end pb-2 text-sm">
                <Checkbox id="fofa-full" checked={full} onCheckedChange={(v) => setFull(v === true)} />
                {t("Full search (uses more quota)")}
              </label>
            </div>
            <div className="space-y-1.5">
              <Label>{t("FOFA query")}</Label>
              <Textarea
                rows={4}
                value={queryText}
                onChange={(e) => setQueryText(e.target.value)}
                className="h-28 max-h-28 resize-none font-mono text-xs"
                placeholder={'domain="your-company.com" && country="CN"'}
                spellCheck={false}
                autoCapitalize="off"
              />
              <p className="text-muted-foreground text-[11px]">
                {t('Examples: domain="acme.com" · ip="1.2.3.4" · cert="acme" · title="login"')}
              </p>
            </div>
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Label>{t("Fields")}</Label>
                <span className="text-muted-foreground text-[11px]">
                  {t("Fields your plan cannot query are skipped automatically.")}
                </span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {FIELD_OPTIONS.map((name) => {
                  const active = fieldTokens.includes(name);
                  return (
                    <button
                      key={name}
                      type="button"
                      onClick={() => toggleField(name)}
                      className={
                        active
                          ? "rounded-full border border-primary bg-primary px-2 py-0.5 font-mono text-[11px] text-primary-foreground"
                          : "rounded-full border bg-background px-2 py-0.5 font-mono text-[11px] text-muted-foreground hover:bg-muted"
                      }
                    >
                      {name}
                    </button>
                  );
                })}
              </div>
              <Input
                value={fields}
                onChange={(e) => setFields(e.target.value)}
                className="font-mono text-xs"
                placeholder={DEFAULT_FIELDS}
              />
            </div>
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-52 flex-1 space-y-1.5">
                <Label>{t("Save as (optional)")}</Label>
                <Input value={queryName} onChange={(e) => setQueryName(e.target.value)} placeholder={t("Query name")} />
              </div>
              <Button variant="outline" size="sm" onClick={() => void saveQuery()} disabled={busy === "save-query"}>
                <SaveIcon className="size-4" /> {t("Save query")}
              </Button>
              <Button
                size="sm"
                onClick={() => void search()}
                disabled={busy === "search" || !configured || !enabled || !companyId}
              >
                {busy === "search" ? (
                  <Loader2Icon className="size-4 animate-spin" />
                ) : (
                  <SearchIcon className="size-4" />
                )}
                {t("Preview page")}
              </Button>
              <Button
                size="sm"
                onClick={() => void syncAll()}
                disabled={busy === "sync" || !configured || !enabled || !confirmed || !companyId}
              >
                {busy === "sync" ? (
                  <Loader2Icon className="size-4 animate-spin" />
                ) : (
                  <DownloadIcon className="size-4" />
                )}
                {t("Sync and import {pages} pages · up to {rows} rows", {
                  pages,
                  rows: Math.min(pages * pageSize, SYNC_MAX_ROWS),
                })}
              </Button>
            </div>
            <p className="text-muted-foreground text-[11px]">
              {pages * pageSize > SYNC_MAX_ROWS
                ? t("The request is truncated at {max} rows; narrow the query or fetch fewer pages.", {
                    max: SYNC_MAX_ROWS,
                  })
                : t("Reads {rows} rows at most across {pages} page(s).", {
                    rows: pages * pageSize,
                    pages,
                  })}
            </p>
            <label
              htmlFor="fofa-confirm"
              className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/5 px-3 py-2 text-xs"
            >
              <Checkbox
                id="fofa-confirm"
                checked={confirmed}
                onCheckedChange={(v) => setConfirmed(v === true)}
                className="mt-0.5"
              />
              <span>
                {t("I confirm these assets are authorized for {company}.", {
                  company: company?.name ?? t("the selected company"),
                })}
              </span>
            </label>
            {queries.length > 0 && (
              <div className="space-y-2">
                <p className="flex items-center gap-1 font-medium text-xs">
                  <HistoryIcon className="size-3.5" /> {t("Saved queries")}
                </p>
                <div className="flex flex-wrap gap-2">
                  {queries.map((q) => (
                    <span key={q.id} className="inline-flex items-center overflow-hidden rounded-md border">
                      <button
                        type="button"
                        className="px-2 py-1 text-xs hover:bg-muted"
                        onClick={() => {
                          setQueryText(q.query);
                          setFields(q.fields || DEFAULT_FIELDS);
                          setFull(q.full);
                          setPageSize(q.page_size);
                          setPage(1);
                          void search(q.id, q.query, q.fields);
                        }}
                      >
                        {q.name || q.query}
                      </button>
                      <button
                        type="button"
                        className="border-l px-1.5 py-1 text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
                        onClick={() => void deleteQuery(q.id)}
                        aria-label={t("Delete query")}
                      >
                        <Trash2Icon className="size-3.5" />
                      </button>
                    </span>
                  ))}
                </div>
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      <Sheet
        open={!!run}
        onOpenChange={(open) => {
          if (!open) closePreview();
        }}
      >
        <SheetContent side="right" className="w-[min(96vw,76rem)] overflow-y-auto p-0 sm:max-w-[76rem]">
          <SheetHeader className="sr-only">
            <SheetTitle>{t("FOFA preview")}</SheetTitle>
            <SheetDescription>
              {t("Review indexed rows before importing them into the selected company.")}
            </SheetDescription>
          </SheetHeader>
          {run && (
            <Card className="min-h-full rounded-none border-0 shadow-none">
              <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
                <CardTitle className="flex items-center gap-2 text-base">
                  <DatabaseIcon className="size-4" /> {t("Preview run #{id}", { id: run.id })}
                  <Badge variant="outline">{run.status}</Badge>
                  <Badge variant="secondary">
                    {t("Imported {imported} / {total}", { imported: run.imported_count, total: itemsTotal })}
                  </Badge>
                </CardTitle>
                <div className="flex flex-wrap items-center gap-2">
                  <p className="text-muted-foreground text-xs">
                    {t("Returned {returned} / total {total} · quota {points}", {
                      returned: run.returned_count,
                      total: run.total,
                      points: run.consumed_fpoint,
                    })}
                    {" · "}
                    {t("Page {page}", { page: run.page })}
                  </p>
                  <Button variant="ghost" size="sm" onClick={closePreview} aria-label={t("Close preview")}>
                    <XIcon className="size-4" />
                    {t("Close preview")}
                  </Button>
                </div>
              </CardHeader>
              <CardContent className="space-y-3">
                {syncSummary && (
                  <div className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/30 px-3 py-2 text-xs">
                    <DownloadIcon className="size-4 text-emerald-600" />
                    <span>
                      {t("Synced {pages} page(s), fetched {rows} rows / total {total}", {
                        pages: syncSummary.pages,
                        rows: syncSummary.rows,
                        total: syncSummary.total,
                      })}
                    </span>
                    {typeof syncSummary.imported === "number" && (
                      <Badge variant="secondary">
                        {t("Imported {imported}, skipped {skipped}", {
                          imported: syncSummary.imported,
                          skipped: syncSummary.skipped ?? 0,
                        })}
                      </Badge>
                    )}
                    {syncSummary.truncated && <Badge variant="destructive">{t("Truncated at safety limit")}</Badge>}
                  </div>
                )}
                {(effectiveFields.length > 0 || droppedFields.length > 0) && (
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                    {effectiveFields.length > 0 && (
                      <span className="text-muted-foreground">
                        {t("Effective fields: {fields}", { fields: effectiveFields.join(", ") })}
                      </span>
                    )}
                    {droppedFields.length > 0 && (
                      <Badge variant="outline" className="border-amber-500/40 text-amber-600">
                        {t("Skipped: {fields}", { fields: droppedFields.join(", ") })}
                      </Badge>
                    )}
                  </div>
                )}
                <div className="flex flex-wrap items-center gap-3 rounded-md border border-amber-500/30 bg-amber-500/5 px-3 py-2">
                  <ShieldAlertIcon className="size-4 text-amber-600" />
                  <p className="min-w-64 flex-1 text-xs">
                    {t(
                      "FOFA is a third-party index. Import does not add these assets to the company scope; confirm the operator authorization before importing or scanning.",
                    )}
                  </p>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                  <span className="text-muted-foreground">
                    {itemsTotal > 0
                      ? t("Showing {from}-{to} of {total}", {
                          from: itemOffset + 1,
                          to: Math.min(itemOffset + items.length, itemsTotal),
                          total: itemsTotal,
                        })
                      : t("No rows")}
                  </span>
                  <div className="flex items-center gap-1">
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={itemOffset === 0 || busy === "preview"}
                      onClick={() => void loadItems(run.id, Math.max(0, itemOffset - RUN_ITEMS_PAGE))}
                    >
                      <ChevronLeftIcon className="size-4" /> {t("Previous")}
                    </Button>
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={itemOffset + RUN_ITEMS_PAGE >= itemsTotal || busy === "preview"}
                      onClick={() => void loadItems(run.id, itemOffset + RUN_ITEMS_PAGE)}
                    >
                      {t("Next")} <ChevronRightIcon className="size-4" />
                    </Button>
                  </div>
                </div>
                <div className="max-h-[32rem] overflow-auto rounded-md border [&_th]:bg-background [&_thead]:sticky [&_thead]:top-0 [&_thead]:z-10">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead className="w-8">
                          <Checkbox
                            checked={selectableItems.length > 0 && selected.size === selectableItems.length}
                            onCheckedChange={selectAll}
                            disabled={selectableItems.length === 0}
                            aria-label={t("Select all")}
                          />
                        </TableHead>
                        <TableHead>{t("Host")}</TableHead>
                        <TableHead>{t("IP")}</TableHead>
                        <TableHead>{t("Port")}</TableHead>
                        <TableHead>{t("Protocol")}</TableHead>
                        <TableHead>{t("Title")}</TableHead>
                        <TableHead>{t("Server")}</TableHead>
                        <TableHead>{t("Indexed at")}</TableHead>
                        <TableHead>{t("Imported")}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {items.map((item) => (
                        <TableRow key={item.id}>
                          <TableCell>
                            <Checkbox
                              checked={item.imported || selected.has(item.external_id)}
                              onCheckedChange={() => {
                                if (!item.imported) toggleSelected(item.external_id);
                              }}
                              disabled={item.imported}
                              title={item.imported ? t("Already imported") : undefined}
                              aria-label={t("Select row")}
                            />
                          </TableCell>
                          <TableCell className="max-w-72 truncate font-mono text-xs">
                            {item.host || item.domain || item.ip}
                          </TableCell>
                          <TableCell className="font-mono text-xs">{item.ip}</TableCell>
                          <TableCell className="tabular-nums text-xs">{item.port ?? ""}</TableCell>
                          <TableCell className="text-xs">{item.protocol}</TableCell>
                          <TableCell className="max-w-64 truncate text-xs">{item.title}</TableCell>
                          <TableCell className="text-xs">{item.server}</TableCell>
                          <TableCell className="whitespace-nowrap text-muted-foreground text-xs">
                            {formatTime(item.observed_at)}
                          </TableCell>
                          <TableCell>
                            {item.imported ? <Badge variant="secondary">{t("Imported")}</Badge> : null}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    onClick={() => void importSelected()}
                    disabled={busy === "import" || !confirmed || selectableItems.length === 0}
                  >
                    {busy === "import" ? (
                      <Loader2Icon className="size-4 animate-spin" />
                    ) : (
                      <DatabaseIcon className="size-4" />
                    )}
                    {t("Import {count} rows", { count: selected.size > 0 ? selected.size : selectableItems.length })}
                  </Button>
                  {itemsTotal - run.imported_count > 0 && (
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => void importAllRemaining()}
                      disabled={busy === "import" || !confirmed}
                    >
                      <DownloadIcon className="size-4" />
                      {t("Import all remaining ({count})", { count: itemsTotal - run.imported_count })}
                    </Button>
                  )}
                  {run.raw_uri && (
                    <span className="text-muted-foreground text-xs">
                      {t("Raw response: {path}", { path: run.raw_uri })}
                    </span>
                  )}
                  <Button variant="ghost" size="sm" className="ml-auto" onClick={closePreview}>
                    <XIcon className="size-4" />
                    {t("Close preview")}
                  </Button>
                </div>
                {importResult && (
                  <div className="flex flex-wrap items-center gap-3 rounded-md border bg-muted/30 px-3 py-2">
                    <CheckCircle2Icon className="size-4 text-emerald-600" />
                    <p className="flex-1 text-xs">
                      {t("Imported {imported} rows into {company}; skipped {skipped}.", {
                        imported: importResult.imported,
                        company: company?.name ?? "",
                        skipped: importResult.skipped,
                      })}
                    </p>
                    <Button variant="outline" size="sm" onClick={() => void createScan()} disabled={scanBusy}>
                      {scanBusy ? <Loader2Icon className="size-4 animate-spin" /> : <PlayIcon className="size-4" />}
                      {t("Create FOFA scan job")}
                    </Button>
                  </div>
                )}
              </CardContent>
            </Card>
          )}
        </SheetContent>
      </Sheet>

      {runs.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <HistoryIcon className="size-4" /> {t("Query history")}
            </CardTitle>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("Run")}</TableHead>
                  <TableHead>{t("Query")}</TableHead>
                  <TableHead>{t("Status")}</TableHead>
                  <TableHead>{t("Returned")}</TableHead>
                  <TableHead>{t("Imported")}</TableHead>
                  <TableHead>{t("Quota")}</TableHead>
                  <TableHead>{t("Started")}</TableHead>
                  <TableHead>{t("Actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {runs.map((r) => (
                  <TableRow key={r.id}>
                    <TableCell className="font-mono text-xs">#{r.id}</TableCell>
                    <TableCell className="max-w-96 truncate font-mono text-xs">{r.query}</TableCell>
                    <TableCell>
                      <Badge variant={r.status === "failed" ? "destructive" : "outline"}>{r.status}</Badge>
                    </TableCell>
                    <TableCell className="tabular-nums text-xs">{r.returned_count}</TableCell>
                    <TableCell className="tabular-nums text-xs">{r.imported_count}</TableCell>
                    <TableCell className="tabular-nums text-xs">{r.consumed_fpoint}</TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground text-xs">
                      {formatTime(r.started_at)}
                    </TableCell>
                    <TableCell>
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => void previewRun(r.id)}
                        disabled={busy === "preview"}
                      >
                        <HistoryIcon className="size-3.5" /> {t("Preview")}
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}
    </div>
  );
}

function formatTime(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}

function formatNumber(value?: number) {
  if (value === undefined || value === null) return "-";
  return new Intl.NumberFormat().format(value);
}

function InfoStat({ label, value }: { label: string; value: string | number }) {
  return (
    <div className="min-w-0 space-y-0.5">
      <p className="text-muted-foreground text-[11px]">{label}</p>
      <p className="truncate font-medium text-xs tabular-nums">{value}</p>
    </div>
  );
}

function AccountMetric({ label, value, accent }: { label: string; value: string; accent?: boolean }) {
  return (
    <div
      className={`rounded-lg border px-3 py-2.5 ${accent ? "border-amber-500/25 bg-amber-500/[0.06]" : "bg-muted/20"}`}
    >
      <p className="text-[10px] text-muted-foreground">{label}</p>
      <p className={`mt-1 font-semibold text-base tabular-nums ${accent ? "text-amber-600" : ""}`}>{value}</p>
    </div>
  );
}

function fofaStatusText(status: AssetSourceConfig | null, configured: boolean) {
  if (status?.last_test_ok) return t("Verified");
  if (configured) return t("Configured");
  return t("Not configured");
}

function fofaBadgeVariant(status: AssetSourceConfig | null, configured: boolean) {
  if (status?.last_test_ok) return "default" as const;
  if (configured) return "secondary" as const;
  return "outline" as const;
}

function scanTargets(targets: string[]): string[] {
  const out = new Set<string>();
  for (const raw of targets) {
    const value = raw.trim();
    if (!value) continue;
    if (/^https?:\/\//i.test(value)) {
      out.add(value);
      continue;
    }
    if (value.startsWith("[")) {
      const end = value.indexOf("]");
      out.add(end > 1 ? value.slice(1, end) : value);
      continue;
    }
    if (/^[^:]+:\d+$/.test(value)) {
      out.add(value.slice(0, value.lastIndexOf(":")));
      continue;
    }
    out.add(value);
  }
  return Array.from(out);
}
