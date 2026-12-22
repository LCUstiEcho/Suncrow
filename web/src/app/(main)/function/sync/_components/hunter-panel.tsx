"use client";

import * as React from "react";

import { Building2Icon, Loader2Icon, PlugZapIcon, SearchIcon, ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { AssetSourceConfig, AssetSourceRunItem, Company } from "@/lib/types";
import { useActiveCompanyID } from "@/stores/company/company-store";

export function HunterPanel() {
  const activeCompanyID = useActiveCompanyID();
  const [config, setConfig] = React.useState<AssetSourceConfig | null>(null);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [companyID, setCompanyID] = React.useState(activeCompanyID ? String(activeCompanyID) : "");
  const [apiKey, setApiKey] = React.useState("");
  const [baseURL, setBaseURL] = React.useState("");
  const [enabled, setEnabled] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const [size, setSize] = React.useState("50");
  const [items, setItems] = React.useState<AssetSourceRunItem[]>([]);
  const [runID, setRunID] = React.useState(0);
  const [total, setTotal] = React.useState(0);
  const [authorized, setAuthorized] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState<"save" | "test" | "search" | "import" | "">("");
  const itemsPagination = useClientPagination(items, String(runID));

  const load = React.useCallback(async () => {
    try {
      const [cfg, list] = await Promise.all([api.hunterStatus(), api.companies()]);
      setConfig(cfg);
      setCompanies(list);
      setBaseURL(cfg.base_url || "");
      setEnabled(cfg.enabled);
    } catch (err) {
      toast.error(t("Failed to load Hunter settings: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  React.useEffect(() => {
    if (activeCompanyID) setCompanyID(String(activeCompanyID));
  }, [activeCompanyID]);

  const save = async () => {
    setBusy("save");
    try {
      const cfg = await api.hunterConfig({ enabled, base_url: baseURL, api_key: apiKey });
      setConfig(cfg);
      setApiKey("");
      toast.success(t("Hunter settings saved."));
    } catch (err) {
      toast.error(t("Failed to save Hunter settings: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const test = async () => {
    setBusy("test");
    try {
      const result = await api.hunterTest();
      if (result.ok) {
        toast.success(t("Hunter connection works ({total} results).", { total: result.total ?? 0 }));
      } else {
        toast.error(result.error || t("Hunter connection failed."));
      }
    } catch (err) {
      toast.error(t("Hunter connection failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const search = async () => {
    const id = Number(companyID);
    if (!id) {
      toast.error(t("Select a company first."));
      return;
    }
    if (!query.trim()) {
      toast.error(t("Enter a Hunter query first."));
      return;
    }
    setBusy("search");
    try {
      const result = await api.hunterSearch({
        company_id: id,
        query: query.trim(),
        page: 1,
        size: Number(size) || 50,
      });
      setItems(result.items ?? []);
      setRunID(result.run?.id ?? 0);
      setTotal(result.total ?? 0);
      toast.success(
        t("Hunter returned {count} rows (total {total}).", {
          count: result.items?.length ?? 0,
          total: result.total ?? 0,
        }),
      );
    } catch (err) {
      toast.error(t("Hunter search failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const importRows = async () => {
    if (!runID) return;
    if (!authorized) {
      toast.error(t("Confirm that you are authorized to import these assets."));
      return;
    }
    setBusy("import");
    try {
      const result = await api.assetSourceImportRun({
        run_id: runID,
        company_id: Number(companyID),
        confirm_authorized: true,
      });
      toast.success(
        t("Imported {imported} assets ({skipped} skipped).", {
          imported: result.imported,
          skipped: result.skipped,
        }),
      );
      setItems((rows) => rows.map((row) => ({ ...row, imported: true })));
    } catch (err) {
      toast.error(t("Failed to import Hunter rows: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  if (loading) {
    return <p className="py-10 text-center text-muted-foreground text-sm">{t("Loading Hunter settings…")}</p>;
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border bg-muted/20 px-3 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
            <Building2Icon className="size-4" />
          </span>
          <span className="whitespace-nowrap text-muted-foreground text-xs">{t("Target company")}</span>
          <Select value={companyID || undefined} onValueChange={setCompanyID}>
            <SelectTrigger size="sm" className="w-56 max-w-full">
              <SelectValue placeholder={t("Select a company")} />
            </SelectTrigger>
            <SelectContent className="min-w-64">
              {companies.map((company) => (
                <SelectItem key={company.id} value={String(company.id)}>
                  <span className="flex w-full items-center justify-between gap-3">
                    <span className="truncate">{company.name}</span>
                    <span className="text-muted-foreground text-xs tabular-nums">
                      {t("{count} assets", { count: company.asset_count })}
                    </span>
                  </span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="ml-auto">
          <Badge variant={config?.configured ? "default" : "secondary"}>
            {config?.configured ? t("API key stored") : t("Not configured yet")}
          </Badge>
        </div>
      </div>

      <div className="grid items-start gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <PlugZapIcon className="size-4" />
              {t("Hunter connection")}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="hunter-api-key">{t("API key")}</Label>
              <Input
                id="hunter-api-key"
                type="password"
                autoComplete="off"
                placeholder={config?.configured ? t("Stored — leave blank to keep it") : t("Paste your Hunter API key")}
                value={apiKey}
                onChange={(event) => setApiKey(event.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="hunter-base-url">{t("Base URL")}</Label>
              <Input
                id="hunter-base-url"
                value={baseURL}
                placeholder="https://hunter.qianxin.com"
                onChange={(event) => setBaseURL(event.target.value)}
              />
            </div>
            <div className="flex items-center gap-2">
              <Checkbox id="hunter-enabled" checked={enabled} onCheckedChange={(v) => setEnabled(v === true)} />
              <Label htmlFor="hunter-enabled">{t("Enable this connector")}</Label>
            </div>
            <div className="flex items-center gap-2">
              <Button size="sm" onClick={() => void save()} disabled={busy !== ""}>
                {busy === "save" ? <Loader2Icon className="size-4 animate-spin" /> : null}
                {t("Save")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => void test()}
                disabled={busy !== "" || !config?.configured}
              >
                {busy === "test" ? <Loader2Icon className="size-4 animate-spin" /> : null}
                {t("Test connection")}
              </Button>
            </div>
            {config?.last_error ? <p className="text-destructive text-xs">{config.last_error}</p> : null}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <SearchIcon className="size-4" />
              {t("Search and import")}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="hunter-query">{t("Query")}</Label>
              <Input
                id="hunter-query"
                value={query}
                placeholder='domain="example.com"'
                onChange={(event) => setQuery(event.target.value)}
              />
              <p className="text-muted-foreground text-xs">
                {t('Hunter query syntax, for example domain="example.com" or ip="1.2.3.4".')}
              </p>
            </div>
            <div className="flex items-end gap-2">
              <div className="w-28 space-y-1.5">
                <Label>{t("Page size")}</Label>
                <Select value={size} onValueChange={setSize}>
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {["10", "20", "50", "100"].map((value) => (
                      <SelectItem key={value} value={value}>
                        {value}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <Button onClick={() => void search()} disabled={busy !== "" || !companyID}>
                {busy === "search" ? (
                  <Loader2Icon className="size-4 animate-spin" />
                ) : (
                  <SearchIcon className="size-4" />
                )}
                {t("Search")}
              </Button>
            </div>
            <div className="flex items-start gap-2 rounded-md border bg-muted/20 p-2">
              <Checkbox
                id="hunter-authorized"
                checked={authorized}
                onCheckedChange={(value) => setAuthorized(value === true)}
              />
              <Label htmlFor="hunter-authorized" className="font-normal text-xs leading-5">
                {t("I confirm the target assets are authorized for this engagement.")}
              </Label>
            </div>
          </CardContent>
        </Card>
      </div>

      {runID > 0 ? (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between">
            <CardTitle className="flex items-center gap-2 text-base">
              <ShieldCheckIcon className="size-4" />
              {t("Preview")}
              <span className="font-normal text-muted-foreground text-xs">
                {t("{count} rows · {total} total", { count: items.length, total })}
              </span>
            </CardTitle>
            <Button size="sm" onClick={() => void importRows()} disabled={busy !== "" || items.length === 0}>
              {busy === "import" ? <Loader2Icon className="size-4 animate-spin" /> : null}
              {t("Import all rows")}
            </Button>
          </CardHeader>
          <CardContent>
            <div className="scrollbar-soft max-h-[60vh] overflow-auto rounded-md border [&>[data-slot=table-container]]:overflow-visible">
              <Table>
                <TableHeader className="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead>{t("Host")}</TableHead>
                    <TableHead>{t("IP")}</TableHead>
                    <TableHead>{t("Port")}</TableHead>
                    <TableHead>{t("Title")}</TableHead>
                    <TableHead>{t("Protocol")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {itemsPagination.pageItems.map((item) => (
                    <TableRow key={item.id}>
                      <TableCell className="max-w-[240px] truncate font-mono text-xs">{item.host || "—"}</TableCell>
                      <TableCell className="font-mono text-xs">{item.ip || "—"}</TableCell>
                      <TableCell className="tabular-nums">{item.port ?? "—"}</TableCell>
                      <TableCell className="max-w-[280px] truncate text-sm">{item.title || "—"}</TableCell>
                      <TableCell className="text-xs">{item.protocol || "—"}</TableCell>
                    </TableRow>
                  ))}
                  {items.length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={5} className="py-8 text-center text-muted-foreground text-sm">
                        {t("No rows returned.")}
                      </TableCell>
                    </TableRow>
                  ) : null}
                </TableBody>
              </Table>
            </div>
            <TablePagination
              page={itemsPagination.page}
              pageSize={itemsPagination.pageSize}
              total={itemsPagination.total}
              pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
              onPageChange={itemsPagination.setPage}
              onPageSizeChange={itemsPagination.onPageSizeChange}
            />
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}
