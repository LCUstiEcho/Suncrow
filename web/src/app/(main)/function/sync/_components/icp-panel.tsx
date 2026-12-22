"use client";

import * as React from "react";

import { Building2Icon, Loader2Icon, PlugZapIcon, RefreshCwIcon } from "lucide-react";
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
import { Textarea } from "@/components/ui/textarea";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { AssetSourceConfig, Company, ICPLookupRow } from "@/lib/types";
import { useActiveCompanyID } from "@/stores/company/company-store";

export function ICPPanel() {
  const activeCompanyID = useActiveCompanyID();
  const [config, setConfig] = React.useState<AssetSourceConfig | null>(null);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [companyID, setCompanyID] = React.useState(activeCompanyID ? String(activeCompanyID) : "");
  const [endpoint, setEndpoint] = React.useState("");
  const [apiKey, setApiKey] = React.useState("");
  const [enabled, setEnabled] = React.useState(false);
  const [overwrite, setOverwrite] = React.useState(false);
  const [rows, setRows] = React.useState<ICPLookupRow[]>([]);
  const rowsPagination = useClientPagination(rows, `${rows.length}:${rows[0]?.domain ?? ""}:${rows[0]?.icp ?? ""}`);
  const [manual, setManual] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState<"save" | "test" | "lookup" | "manual" | "">("");

  const load = React.useCallback(async () => {
    try {
      const [cfg, list] = await Promise.all([api.icpStatus(), api.companies()]);
      setConfig(cfg);
      setCompanies(list);
      setEndpoint(cfg.base_url || "");
      setEnabled(cfg.enabled);
    } catch (err) {
      toast.error(t("Failed to load ICP settings: {error}", { error: (err as Error).message }));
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
      const cfg = await api.icpConfig({ enabled, base_url: endpoint, api_key: apiKey });
      setConfig(cfg);
      setApiKey("");
      toast.success(t("ICP settings saved."));
    } catch (err) {
      toast.error(t("Failed to save ICP settings: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const test = async () => {
    setBusy("test");
    try {
      const result = await api.icpTest();
      if (result.ok) toast.success(t("ICP provider works ({icp}).", { icp: result.icp || "" }));
      else toast.error(result.error || t("ICP provider test failed."));
    } catch (err) {
      toast.error(t("ICP provider test failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const lookup = async () => {
    const id = Number(companyID);
    if (!id) {
      toast.error(t("Select a company first."));
      return;
    }
    setBusy("lookup");
    try {
      const result = await api.icpLookup({ company_id: id, import: true, overwrite });
      setRows(result.items ?? []);
      toast.success(t("ICP lookup finished: {updated} assets updated.", { updated: result.updated }));
    } catch (err) {
      toast.error(t("ICP lookup failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const importManual = async () => {
    const id = Number(companyID);
    if (!id) {
      toast.error(t("Select a company first."));
      return;
    }
    const records = manual
      .split("\n")
      .map((line) => line.split(",").map((part) => part.trim()))
      .filter((parts) => parts.length >= 2 && parts[0] && parts[1])
      .map((parts) => ({ domain: parts[0], icp: parts[1], company: parts[2] || "" }));
    if (records.length === 0) {
      toast.error(t("Enter at least one row: domain,ICP,company."));
      return;
    }
    setBusy("manual");
    try {
      const result = await api.icpImport({ company_id: id, records, overwrite });
      toast.success(
        t("ICP records imported: {updated} updated, {skipped} skipped.", {
          updated: result.updated,
          skipped: result.skipped,
        }),
      );
      setManual("");
    } catch (err) {
      toast.error(t("Failed to import ICP records: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  if (loading) {
    return <p className="py-10 text-center text-muted-foreground text-sm">{t("Loading ICP settings…")}</p>;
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
                  {company.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="ml-auto">
          <Badge variant={config?.configured ? "default" : "secondary"}>
            {config?.configured ? t("Ready") : t("Manual import only")}
          </Badge>
        </div>
      </div>

      <div className="grid items-start gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <PlugZapIcon className="size-4" />
              {t("ICP provider")}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="icp-endpoint">{t("Lookup URL")}</Label>
              <Input
                id="icp-endpoint"
                value={endpoint}
                placeholder="https://provider.example/lookup?domain={domain}"
                onChange={(event) => setEndpoint(event.target.value)}
              />
              <p className="text-muted-foreground text-xs">
                {t("Use {domain} as the placeholder. Without a provider you can still import filing records manually.")}
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="icp-api-key">{t("API key")}</Label>
              <Input
                id="icp-api-key"
                type="password"
                autoComplete="off"
                placeholder={config?.configured ? t("Stored — leave blank to keep it") : t("Optional bearer token")}
                value={apiKey}
                onChange={(event) => setApiKey(event.target.value)}
              />
            </div>
            <div className="flex items-center gap-2">
              <Checkbox id="icp-enabled" checked={enabled} onCheckedChange={(v) => setEnabled(v === true)} />
              <Label htmlFor="icp-enabled">{t("Enable this connector")}</Label>
            </div>
            <div className="flex gap-2">
              <Button size="sm" onClick={save} disabled={busy !== ""}>
                {busy === "save" ? <Loader2Icon className="size-4 animate-spin" /> : null}
                {t("Save")}
              </Button>
              <Button size="sm" variant="outline" onClick={test} disabled={busy !== "" || !endpoint.trim()}>
                {busy === "test" ? <Loader2Icon className="size-4 animate-spin" /> : null}
                {t("Test connection")}
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <RefreshCwIcon className="size-4" />
              {t("Backfill company ICP")}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <p className="text-muted-foreground text-xs">
              {t(
                "Looks up the selected company's root domains (up to 50) and writes the filing number to matching assets.",
              )}
            </p>
            <div className="flex items-center gap-2">
              <Checkbox id="icp-overwrite" checked={overwrite} onCheckedChange={(v) => setOverwrite(v === true)} />
              <Label htmlFor="icp-overwrite" className="text-xs">
                {t("Overwrite existing ICP values")}
              </Label>
            </div>
            <Button size="sm" onClick={lookup} disabled={busy !== "" || !endpoint.trim()}>
              {busy === "lookup" ? (
                <Loader2Icon className="size-4 animate-spin" />
              ) : (
                <RefreshCwIcon className="size-4" />
              )}
              {t("Lookup and update")}
            </Button>
          </CardContent>
        </Card>
      </div>

      {rows.length > 0 ? (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">{t("Lookup results")}</CardTitle>
          </CardHeader>
          <CardContent className="p-0">
            <div className="scrollbar-soft max-h-72 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
              <Table>
                <TableHeader className="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead>{t("Domain")}</TableHead>
                    <TableHead>{t("ICP")}</TableHead>
                    <TableHead>{t("Company")}</TableHead>
                    <TableHead>{t("Status")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rowsPagination.pageItems.map((row) => (
                    <TableRow key={row.domain}>
                      <TableCell className="font-mono text-xs">{row.domain}</TableCell>
                      <TableCell>{row.icp || "—"}</TableCell>
                      <TableCell className="max-w-56 truncate">{row.company || "—"}</TableCell>
                      <TableCell>
                        <Badge variant={icpStatusVariant(row.status)}>{row.status}</Badge>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <TablePagination
              page={rowsPagination.page}
              pageSize={rowsPagination.pageSize}
              total={rowsPagination.total}
              pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
              onPageChange={rowsPagination.setPage}
              onPageSizeChange={rowsPagination.onPageSizeChange}
            />
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">{t("Manual ICP import")}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <p className="text-muted-foreground text-xs">{t("One row per line: domain,ICP,company.")}</p>
          <Textarea
            value={manual}
            rows={4}
            placeholder={"example.com,京ICP备12345678号,Example Technology Co."}
            onChange={(event) => setManual(event.target.value)}
          />
          <Button size="sm" onClick={importManual} disabled={busy !== "" || !manual.trim()}>
            {busy === "manual" ? <Loader2Icon className="size-4 animate-spin" /> : null}
            {t("Import records")}
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}

function icpStatusVariant(status: ICPLookupRow["status"]) {
  if (status === "found") return "default";
  if (status === "error") return "destructive";
  return "secondary";
}
