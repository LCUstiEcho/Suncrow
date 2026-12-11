"use client";

import * as React from "react";

import { AppleIcon, Building2Icon, Loader2Icon, PlugZapIcon, SearchIcon, ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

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
import { apiFetch } from "@/lib/api-fetch";
import type { AppStoreRow, AssetSourceConfig, Company } from "@/lib/types";
import { useActiveCompanyID } from "@/stores/company/company-store";

export function AppStorePanel() {
  const activeCompanyID = useActiveCompanyID();
  const [config, setConfig] = React.useState<AssetSourceConfig | null>(null);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [companyID, setCompanyID] = React.useState(activeCompanyID ? String(activeCompanyID) : "");
  const [baseURL, setBaseURL] = React.useState("");
  const [apiKey, setAPIKey] = React.useState("");
  const [enabled, setEnabled] = React.useState(false);
  const [term, setTerm] = React.useState("");
  const [platform, setPlatform] = React.useState("ios");
  const [country, setCountry] = React.useState("CN");
  const [limit, setLimit] = React.useState("25");
  const [items, setItems] = React.useState<AppStoreRow[]>([]);
  const [total, setTotal] = React.useState(0);
  const [authorized, setAuthorized] = React.useState(false);
  const [manual, setManual] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState<"save" | "test" | "search" | "import" | "manual" | "">("");

  const load = React.useCallback(async () => {
    try {
      const [cfg, list] = await Promise.all([api.appStoreStatus(), api.companies()]);
      setConfig(cfg);
      setCompanies(list);
      setBaseURL(cfg.base_url || "");
      setEnabled(cfg.enabled);
    } catch (err) {
      toast.error(t("Failed to load App Store settings: {error}", { error: (err as Error).message }));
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
      const cfg = await api.appStoreConfig({ enabled, base_url: baseURL, api_key: apiKey || undefined });
      setConfig(cfg);
      setAPIKey("");
      toast.success(t("App Store settings saved."));
    } catch (err) {
      toast.error(t("Failed to save App Store settings: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const test = async () => {
    setBusy("test");
    try {
      const result = await apiFetch(`/asset-sources/appstore/test?platform=${encodeURIComponent(platform)}`).then(
        (res) => res.json() as Promise<{ ok: boolean; total?: number; error?: string }>,
      );
      if (result.ok) toast.success(t("App Store connection works."));
      else toast.error(result.error || t("App Store connection failed."));
    } catch (err) {
      toast.error(t("App Store connection failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  const runSearch = async (doImport: boolean) => {
    const id = Number(companyID);
    if (!id) {
      toast.error(t("Select a company first."));
      return;
    }
    if (!term.trim()) {
      toast.error(t("Enter a search term first."));
      return;
    }
    if (doImport && !authorized) {
      toast.error(t("Confirm that you are authorized to import these apps."));
      return;
    }
    setBusy(doImport ? "import" : "search");
    try {
      const res = await apiFetch("/asset-sources/appstore/search", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          company_id: id,
          term: term.trim(),
          country,
          platform,
          limit: Number(limit) || 25,
          import: doImport,
          confirm_authorized: doImport,
        }),
      });
      if (!res.ok) {
        const payload = (await res.json().catch(() => ({}))) as { error?: string };
        throw new Error(payload.error || `${res.status} ${res.statusText}`);
      }
      const result = (await res.json()) as {
        items?: AppStoreRow[];
        total?: number;
        imported: number;
        skipped: number;
      };
      setItems(result.items ?? []);
      setTotal(result.total ?? 0);
      if (doImport) {
        toast.success(
          t("Imported {imported} apps ({skipped} skipped).", {
            imported: result.imported,
            skipped: result.skipped,
          }),
        );
      } else {
        toast.success(
          t("App Store returned {count} rows (total {total}).", {
            count: result.items?.length ?? 0,
            total: result.total ?? 0,
          }),
        );
      }
    } catch (err) {
      toast.error(t("App Store search failed: {error}", { error: (err as Error).message }));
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
    if (!authorized) {
      toast.error(t("Confirm that you are authorized to import these apps."));
      return;
    }
    const rows: AppStoreRow[] = [];
    for (const line of manual.split("\n")) {
      const parts = line.split(",").map((part) => part.trim());
      if (parts.length < 2 || !parts[1]) continue;
      rows.push({
        platform: parts[0] || "android",
        name: parts[1],
        bundle_id: parts[2] || "",
        category: parts[3] || "",
        developer: parts[4] || "",
        icp: parts[5] || "",
        external_id: "",
        description: "",
        icon_url: "",
        store_url: "",
        version: "",
      });
    }
    if (rows.length === 0) {
      toast.error(t("Enter at least one row: platform,name,bundle id,category,developer,ICP."));
      return;
    }
    setBusy("manual");
    try {
      const result = await api.appStoreImport({ company_id: id, rows, confirm_authorized: true });
      toast.success(
        t("Imported {imported} apps ({skipped} skipped).", { imported: result.imported, skipped: result.skipped }),
      );
      setManual("");
    } catch (err) {
      toast.error(t("Failed to import app rows: {error}", { error: (err as Error).message }));
    } finally {
      setBusy("");
    }
  };

  if (loading) {
    return <p className="py-10 text-center text-muted-foreground text-sm">{t("Loading App Store settings…")}</p>;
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
            {config?.configured ? t("Ready") : t("Not configured yet")}
          </Badge>
        </div>
      </div>

      <div className="grid items-start gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <PlugZapIcon className="size-4" />
              {t("App Store connection")}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="appstore-base-url">{t("Base URL")}</Label>
              <Input
                id="appstore-base-url"
                value={baseURL}
                placeholder="https://itunes.apple.com"
                onChange={(event) => setBaseURL(event.target.value)}
              />
              <p className="text-muted-foreground text-xs">
                {t(
                  "The public iTunes Search API needs no key. Android packages and mini programs can be imported manually.",
                )}
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="appstore-api-key">{t("API key")}</Label>
              <Input
                id="appstore-api-key"
                type="password"
                value={apiKey}
                placeholder={config?.configured ? "••••••••" : ""}
                onChange={(event) => setAPIKey(event.target.value)}
              />
            </div>
            <div className="flex items-center gap-2">
              <Checkbox id="appstore-enabled" checked={enabled} onCheckedChange={(v) => setEnabled(v === true)} />
              <Label htmlFor="appstore-enabled">{t("Enable this connector")}</Label>
            </div>
            <div className="flex gap-2">
              <Button size="sm" onClick={save} disabled={busy !== ""}>
                {busy === "save" ? <Loader2Icon className="size-4 animate-spin" /> : null}
                {t("Save")}
              </Button>
              <Button size="sm" variant="outline" onClick={test} disabled={busy !== ""}>
                {busy === "test" ? <Loader2Icon className="size-4 animate-spin" /> : null}
                {t("Test connection")}
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <AppleIcon className="size-4" />
              {t("Search the App Store")}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="grid gap-3 sm:grid-cols-[1fr_9rem_7rem_6rem]">
              <div className="space-y-1.5">
                <Label htmlFor="appstore-term">{t("Search term")}</Label>
                <Input
                  id="appstore-term"
                  value={term}
                  placeholder={t("Company name or app keyword")}
                  onChange={(event) => setTerm(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter") void runSearch(false);
                  }}
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t("Platform")}</Label>
                <Select value={platform} onValueChange={setPlatform}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {[
                      ["ios", "iOS"],
                      ["android", "Android"],
                      ["miniprogram", "Mini program"],
                      ["harmony", "HarmonyOS"],
                    ].map(([value, label]) => (
                      <SelectItem key={value} value={value}>
                        {label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>{t("Country")}</Label>
                <Select value={country} onValueChange={setCountry}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {["CN", "US", "JP", "GB", "DE", "SG", "HK", "TW"].map((code) => (
                      <SelectItem key={code} value={code}>
                        {code}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>{t("Limit")}</Label>
                <Select value={limit} onValueChange={setLimit}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {["10", "25", "50", "100", "200"].map((value) => (
                      <SelectItem key={value} value={value}>
                        {value}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
            <div className="flex items-center gap-2">
              <Checkbox
                id="appstore-authorized"
                checked={authorized}
                onCheckedChange={(v) => setAuthorized(v === true)}
              />
              <Label htmlFor="appstore-authorized" className="text-xs">
                {t("I confirm the target apps are authorized for this engagement.")}
              </Label>
            </div>
            <div className="flex gap-2">
              <Button size="sm" onClick={() => runSearch(false)} disabled={busy !== ""}>
                {busy === "search" ? (
                  <Loader2Icon className="size-4 animate-spin" />
                ) : (
                  <SearchIcon className="size-4" />
                )}
                {t("Search")}
              </Button>
              <Button size="sm" variant="outline" onClick={() => runSearch(true)} disabled={busy !== "" || !authorized}>
                {busy === "import" ? (
                  <Loader2Icon className="size-4 animate-spin" />
                ) : (
                  <ShieldCheckIcon className="size-4" />
                )}
                {t("Search and import")}
              </Button>
            </div>
          </CardContent>
        </Card>
      </div>

      {items.length > 0 ? (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">
              {t("Preview")}
              <span className="ml-2 font-normal text-muted-foreground text-xs">
                {t("{count} rows · {total} total", { count: items.length, total })}
              </span>
            </CardTitle>
          </CardHeader>
          <CardContent className="p-0">
            <div className="max-h-80 overflow-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("App")}</TableHead>
                    <TableHead>{t("Platform")}</TableHead>
                    <TableHead>{t("Bundle ID")}</TableHead>
                    <TableHead>{t("Developer")}</TableHead>
                    <TableHead>{t("Version")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((row) => (
                    <TableRow key={`${row.external_id}-${row.bundle_id}-${row.name}`}>
                      <TableCell className="max-w-64">
                        <div className="truncate font-medium">{row.name}</div>
                        <div className="truncate text-muted-foreground text-xs">{row.category}</div>
                      </TableCell>
                      <TableCell>{row.platform}</TableCell>
                      <TableCell className="max-w-56 truncate font-mono text-xs">{row.bundle_id}</TableCell>
                      <TableCell className="max-w-48 truncate">{row.developer}</TableCell>
                      <TableCell>{row.version}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">{t("Manual app import")}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <p className="text-muted-foreground text-xs">
            {t(
              "One row per line: platform,name,bundle id,category,developer,ICP. Platforms: ios, android, miniprogram, harmony.",
            )}
          </p>
          <Textarea
            value={manual}
            rows={4}
            placeholder={
              "android,Example App,com.example.app,Business,Example Inc.,京ICP备12345678号\nminiprogram,Example Mini,gh_1234567890,,Example Inc.,"
            }
            onChange={(event) => setManual(event.target.value)}
          />
          <Button size="sm" onClick={importManual} disabled={busy !== "" || !manual.trim() || !authorized}>
            {busy === "manual" ? <Loader2Icon className="size-4 animate-spin" /> : null}
            {t("Import rows")}
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
