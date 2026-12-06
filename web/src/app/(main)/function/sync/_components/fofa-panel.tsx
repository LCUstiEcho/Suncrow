"use client";

import * as React from "react";

import {
  CheckCircle2Icon,
  DatabaseIcon,
  HistoryIcon,
  Loader2Icon,
  PlayIcon,
  PlugZapIcon,
  RefreshCwIcon,
  SaveIcon,
  SearchIcon,
  ShieldAlertIcon,
  Trash2Icon,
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
} from "@/lib/types";

const DEFAULT_FIELDS = "host,ip,port,protocol,domain,title,server,icp,lastupdatetime,link,icon_hash";

export function FofaPanel() {
  const [status, setStatus] = React.useState<AssetSourceConfig | null>(null);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [queries, setQueries] = React.useState<AssetSourceQuery[]>([]);
  const [runs, setRuns] = React.useState<AssetSourceRun[]>([]);
  const [companyId, setCompanyId] = React.useState("");
  const [baseURL, setBaseURL] = React.useState("https://fofa.info");
  const [email, setEmail] = React.useState("");
  const [apiKey, setApiKey] = React.useState("");
  const [enabled, setEnabled] = React.useState(false);
  const [queryText, setQueryText] = React.useState('domain="example.com"');
  const [fields, setFields] = React.useState(DEFAULT_FIELDS);
  const [page, setPage] = React.useState(1);
  const [pageSize, setPageSize] = React.useState(100);
  const [full, setFull] = React.useState(false);
  const [queryName, setQueryName] = React.useState("");
  const [busy, setBusy] = React.useState("");
  const [run, setRun] = React.useState<AssetSourceRun | null>(null);
  const [items, setItems] = React.useState<AssetSourceRunItem[]>([]);
  const [selected, setSelected] = React.useState<Set<string>>(new Set());
  const [confirmed, setConfirmed] = React.useState(false);
  const [importResult, setImportResult] = React.useState<AssetSourceImportResult | null>(null);
  const [scanBusy, setScanBusy] = React.useState(false);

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
      setEmail(s.email ?? "");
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

  const loadRun = React.useCallback(async (runID: number) => {
    const [runResult, itemResult] = await Promise.all([api.fofaRun(runID), api.fofaRunItems(runID, 200, 0)]);
    setRun(runResult.run);
    setItems(itemResult.items ?? []);
    setSelected(new Set());
    setConfirmed(false);
    setImportResult(null);
  }, []);

  const saveConfig = async () => {
    setBusy("config");
    try {
      const cfg = await api.fofaConfig({
        enabled,
        base_url: baseURL.trim(),
        email: email.trim(),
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
      const r = await api.fofaTest();
      toast.success(
        t("FOFA connection OK (account {user}, points {points})", {
          user: r.info?.username ?? "-",
          points: r.info?.fpoint ?? 0,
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
      toast.success(t("FOFA returned {count} rows (total {total})", { count: r.items?.length ?? 0, total: r.total }));
      setRuns((prev) => [r.run, ...prev.filter((x) => x.id !== r.run.id)].slice(0, 50));
    } catch (e) {
      toast.error(t("FOFA search failed: {error}", { error: (e as Error).message }));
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
    setSelected((prev) => (prev.size === ids.length ? new Set() : new Set(ids)));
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
      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <CardTitle className="flex items-center gap-2 text-base">
            <PlugZapIcon className="size-4" /> {t("FOFA connection")}
            <Badge variant={fofaBadgeVariant(status, configured)}>{fofaStatusText(status, configured)}</Badge>
          </CardTitle>
          <Button variant="ghost" size="sm" onClick={() => void refresh()}>
            <RefreshCwIcon className="size-4" /> {t("Refresh")}
          </Button>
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
              <Label>{t("FOFA account email")}</Label>
              <Input value={email} onChange={(e) => setEmail(e.target.value)} placeholder="security@example.com" />
            </div>
            <div className="space-y-1.5">
              <Label>{t("API key (leave empty to keep the current value)")}</Label>
              <Input
                type="password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder="••••••••"
              />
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
              disabled={busy === "test" || !configured}
            >
              <CheckCircle2Icon className="size-4" /> {t("Test connection")}
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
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
          <div className="grid gap-3 md:grid-cols-4">
            <div className="space-y-1.5">
              <Label>{t("Target company")}</Label>
              <Select value={companyId} onValueChange={setCompanyId}>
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
            <div className="space-y-1.5">
              <Label>{t("Page")}</Label>
              <Input
                type="number"
                min={1}
                max={100}
                value={page}
                onChange={(e) => setPage(Math.min(100, Math.max(1, Number(e.target.value) || 1)))}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t("Article / result limit")}</Label>
              <Input
                type="number"
                min={1}
                max={200}
                value={pageSize}
                onChange={(e) => setPageSize(Math.min(200, Math.max(1, Number(e.target.value) || 100)))}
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
              rows={3}
              value={queryText}
              onChange={(e) => setQueryText(e.target.value)}
              className="font-mono text-xs"
              placeholder={'domain="example.com" && country="CN"'}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t("Fields (comma separated)")}</Label>
            <Input value={fields} onChange={(e) => setFields(e.target.value)} className="font-mono text-xs" />
          </div>
          <div className="flex flex-wrap items-end gap-2">
            <div className="min-w-52 flex-1 space-y-1.5">
              <Label>{t("Save as (optional)")}</Label>
              <Input value={queryName} onChange={(e) => setQueryName(e.target.value)} placeholder={t("Query name")} />
            </div>
            <Button variant="outline" size="sm" onClick={() => void saveQuery()} disabled={busy === "save-query"}>
              <SaveIcon className="size-4" /> {t("Save query")}
            </Button>
            <Button size="sm" onClick={() => void search()} disabled={busy === "search" || !configured || !enabled}>
              {busy === "search" ? <Loader2Icon className="size-4 animate-spin" /> : <SearchIcon className="size-4" />}
              {t("Search FOFA")}
            </Button>
          </div>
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

      {run && (
        <Card>
          <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
            <CardTitle className="flex items-center gap-2 text-base">
              <DatabaseIcon className="size-4" /> {t("Preview run #{id}", { id: run.id })}
              <Badge variant="outline">{run.status}</Badge>
            </CardTitle>
            <p className="text-muted-foreground text-xs">
              {t("Returned {returned} / total {total} · quota {points}", {
                returned: run.returned_count,
                total: run.total,
                points: run.consumed_fpoint,
              })}
              {" · "}
              {t("Page {page}", { page: run.page })}
            </p>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex flex-wrap items-center gap-3 rounded-md border border-amber-500/30 bg-amber-500/5 px-3 py-2">
              <ShieldAlertIcon className="size-4 text-amber-600" />
              <p className="min-w-64 flex-1 text-xs">
                {t(
                  "FOFA is a third-party index. Import does not add these assets to the company scope; confirm the operator authorization before importing or scanning.",
                )}
              </p>
              <label htmlFor="fofa-confirm" className="flex items-center gap-2 text-xs">
                <Checkbox id="fofa-confirm" checked={confirmed} onCheckedChange={(v) => setConfirmed(v === true)} />
                {t("I confirm these assets are authorized for {company}", {
                  company: company?.name ?? t("the selected company"),
                })}
              </label>
            </div>
            <div className="overflow-x-auto">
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
                      <TableCell>{item.imported ? <Badge variant="secondary">{t("Imported")}</Badge> : null}</TableCell>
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
              {run.raw_uri && (
                <span className="text-muted-foreground text-xs">
                  {t("Raw response: {path}", { path: run.raw_uri })}
                </span>
              )}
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
