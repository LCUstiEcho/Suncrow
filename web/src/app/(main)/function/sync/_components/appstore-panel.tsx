"use client";

import * as React from "react";

import {
  AppleIcon,
  Building2Icon,
  KeyRoundIcon,
  Loader2Icon,
  PencilIcon,
  PlugZapIcon,
  PlusIcon,
  SearchIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { TablePagination } from "@/components/table-pagination";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { apiFetch } from "@/lib/api-fetch";
import type { AppStoreConnector, AppStoreRow, AssetSourceConfig, Company } from "@/lib/types";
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
  const [connectors, setConnectors] = React.useState<AppStoreConnector[]>([]);
  const [connectorID, setConnectorID] = React.useState("");
  const [connectorDialogOpen, setConnectorDialogOpen] = React.useState(false);
  const [editingConnector, setEditingConnector] = React.useState<AppStoreConnector | null>(null);
  const [deleteConnector, setDeleteConnector] = React.useState<AppStoreConnector | null>(null);
  const [connectorForm, setConnectorForm] = React.useState({
    platform: "android",
    name: "",
    base_url: "",
    api_key: "",
    enabled: true,
    priority: "0",
  });
  const [connectorBusy, setConnectorBusy] = React.useState<"save" | "test" | "delete" | "">("");
  const [total, setTotal] = React.useState(0);
  const [authorized, setAuthorized] = React.useState(false);
  const [manual, setManual] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState<"save" | "test" | "search" | "import" | "manual" | "">("");
  const connectorsPagination = useClientPagination(connectors, companyID);
  const itemsPagination = useClientPagination(items, `${term}:${platform}:${country}:${limit}:${connectorID}`);

  const load = React.useCallback(async () => {
    try {
      const [cfg, list, connectorResult] = await Promise.all([
        api.appStoreStatus(),
        api.companies(),
        api.appStoreConnectors(),
      ]);
      setConfig(cfg);
      setCompanies(list);
      setConnectors(connectorResult.items ?? []);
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

  const refreshConnectors = React.useCallback(async () => {
    const result = await api.appStoreConnectors();
    setConnectors(result.items ?? []);
  }, []);

  React.useEffect(() => {
    if (
      connectorID &&
      connectors.some((item) => String(item.id) === connectorID && item.platform === platform && item.enabled)
    ) {
      return;
    }
    const first = connectors.find((item) => item.platform === platform && item.enabled);
    setConnectorID(first ? String(first.id) : "");
  }, [connectors, connectorID, platform]);

  const switchPlatform = (value: string) => {
    setPlatform(value);
    const first = connectors.find((item) => item.platform === value && item.enabled);
    setConnectorID(first ? String(first.id) : "");
  };

  const openCreateConnector = () => {
    setEditingConnector(null);
    setConnectorForm({
      platform: platform === "ios" ? "android" : platform,
      name: "",
      base_url: "",
      api_key: "",
      enabled: true,
      priority: "0",
    });
    setConnectorDialogOpen(true);
  };

  const openEditConnector = (item: AppStoreConnector) => {
    setEditingConnector(item);
    setConnectorForm({
      platform: item.platform,
      name: item.name,
      base_url: item.base_url,
      api_key: "",
      enabled: item.enabled,
      priority: String(item.priority),
    });
    setConnectorDialogOpen(true);
  };

  const saveConnector = async () => {
    if (!connectorForm.base_url.trim()) {
      toast.error(t("Base URL is required."));
      return;
    }
    setConnectorBusy("save");
    try {
      const body = {
        platform: connectorForm.platform,
        name: connectorForm.name.trim() || undefined,
        base_url: connectorForm.base_url.trim(),
        api_key: connectorForm.api_key.trim() || undefined,
        enabled: connectorForm.enabled,
        priority: Number(connectorForm.priority) || 0,
      };
      if (editingConnector) {
        await api.appStoreConnectorUpdate(editingConnector.id, body);
      } else {
        await api.appStoreConnectorCreate(body);
      }
      await refreshConnectors();
      setConnectorDialogOpen(false);
      toast.success(editingConnector ? t("Connector updated.") : t("Connector added."));
    } catch (err) {
      toast.error(t("Failed to save connector: {error}", { error: (err as Error).message }));
    } finally {
      setConnectorBusy("");
    }
  };

  const testConnector = async (item: AppStoreConnector) => {
    setConnectorBusy("test");
    try {
      const result = await api.appStoreConnectorTest(item.id);
      await refreshConnectors();
      if (result.ok) toast.success(t("Connector works."));
      else toast.error(result.error || t("Connector test failed."));
    } catch (err) {
      toast.error(t("Connector test failed: {error}", { error: (err as Error).message }));
    } finally {
      setConnectorBusy("");
    }
  };

  const removeConnector = async () => {
    if (!deleteConnector) return;
    setConnectorBusy("delete");
    try {
      await api.appStoreConnectorDelete(deleteConnector.id);
      await refreshConnectors();
      setDeleteConnector(null);
      toast.success(t("Connector deleted."));
    } catch (err) {
      toast.error(t("Failed to delete connector: {error}", { error: (err as Error).message }));
    } finally {
      setConnectorBusy("");
    }
  };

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
          connector_id: connectorID ? Number(connectorID) : undefined,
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

  const platformConnectors = connectors.filter((item) => item.platform === platform && item.enabled);
  const selectedConnector = connectors.find((item) => String(item.id) === connectorID) ?? null;
  let connectorStatus: React.ReactNode = null;
  if (selectedConnector) {
    connectorStatus = (
      <Badge variant={selectedConnector.credential_configured ? "default" : "secondary"}>
        {selectedConnector.credential_configured ? t("Key set") : t("No key")}
      </Badge>
    );
  } else if (platform !== "ios") {
    connectorStatus = (
      <span className="text-amber-600 text-xs">{t("Add an authorized connector for this platform.")}</span>
    );
  } else {
    connectorStatus = <span className="text-muted-foreground text-xs">{t("Public iTunes API fallback")}</span>;
  }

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
                <Select value={platform} onValueChange={switchPlatform}>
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
            <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/15 px-3 py-2">
              <KeyRoundIcon className="size-4 text-muted-foreground" />
              <span className="whitespace-nowrap text-muted-foreground text-xs">{t("Authorized connector")}</span>
              <Select
                value={connectorID || "auto"}
                onValueChange={(value) => setConnectorID(value === "auto" ? "" : value)}
              >
                <SelectTrigger size="sm" className="w-64 max-w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="min-w-72">
                  <SelectItem value="auto">{t("Auto: highest priority")}</SelectItem>
                  {platformConnectors.map((item) => (
                    <SelectItem key={item.id} value={String(item.id)}>
                      {item.name} · {item.base_url}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {connectorStatus}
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

      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
          <div className="space-y-1">
            <CardTitle className="flex items-center gap-2 text-base">
              <PlugZapIcon className="size-4" />
              {t("Authorized store connectors")}
            </CardTitle>
            <p className="text-muted-foreground text-xs">
              {t(
                "Android, mini programs and HarmonyOS use separate authorized endpoints. iOS falls back to the public iTunes API when no connector is configured.",
              )}
            </p>
          </div>
          <Button size="sm" variant="outline" onClick={openCreateConnector}>
            <PlusIcon className="size-4" />
            {t("Add connector")}
          </Button>
        </CardHeader>
        <CardContent className="p-0">
          {connectors.length === 0 ? (
            <div className="m-4 rounded-lg border border-dashed bg-muted/15 p-6 text-center text-muted-foreground text-xs">
              {t("No connectors yet. Add one authorized endpoint per platform.")}
            </div>
          ) : (
            <>
              <div className="scrollbar-soft max-h-[420px] overflow-auto [&>[data-slot=table-container]]:overflow-visible">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead>{t("Connector")}</TableHead>
                      <TableHead>{t("Platform")}</TableHead>
                      <TableHead>{t("Base URL")}</TableHead>
                      <TableHead>{t("Key")}</TableHead>
                      <TableHead>{t("Priority")}</TableHead>
                      <TableHead>{t("Last test")}</TableHead>
                      <TableHead className="text-right">{t("Actions")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {connectorsPagination.pageItems.map((item) => (
                      <TableRow key={item.id}>
                        <TableCell>
                          <div className="font-medium text-xs">{item.name || item.platform}</div>
                          <div className="text-[10px] text-muted-foreground">
                            {item.enabled ? t("Enabled") : t("Disabled")}
                          </div>
                        </TableCell>
                        <TableCell>
                          <Badge variant="outline" className="text-[10px] uppercase">
                            {item.platform}
                          </Badge>
                        </TableCell>
                        <TableCell className="max-w-72 truncate font-mono text-[11px]" title={item.base_url}>
                          {item.base_url}
                        </TableCell>
                        <TableCell>
                          <Badge variant={item.credential_configured ? "default" : "secondary"}>
                            {item.credential_configured ? t("Set") : t("None")}
                          </Badge>
                        </TableCell>
                        <TableCell className="text-xs tabular-nums">{item.priority}</TableCell>
                        <TableCell className="max-w-44">
                          <div className="text-[11px]">
                            {item.last_test_at ? new Date(item.last_test_at).toLocaleString() : t("Untested")}
                          </div>
                          {item.last_error && (
                            <div className="truncate text-[10px] text-destructive" title={item.last_error}>
                              {item.last_error}
                            </div>
                          )}
                        </TableCell>
                        <TableCell className="text-right">
                          <div className="flex justify-end gap-1">
                            <Button
                              variant="ghost"
                              size="sm"
                              className="h-7 px-2 text-xs"
                              disabled={connectorBusy !== ""}
                              onClick={() => void testConnector(item)}
                            >
                              {connectorBusy === "test" ? (
                                <Loader2Icon className="size-3 animate-spin" />
                              ) : (
                                <PlugZapIcon className="size-3" />
                              )}
                              {t("Test")}
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="size-7"
                              onClick={() => openEditConnector(item)}
                            >
                              <PencilIcon className="size-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="size-7 text-destructive hover:text-destructive"
                              onClick={() => setDeleteConnector(item)}
                            >
                              <Trash2Icon className="size-3.5" />
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={connectorsPagination.page}
                pageSize={connectorsPagination.pageSize}
                total={connectorsPagination.total}
                onPageChange={connectorsPagination.setPage}
                onPageSizeChange={connectorsPagination.onPageSizeChange}
              />
            </>
          )}
        </CardContent>
      </Card>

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
            <div className="scrollbar-soft max-h-80 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
              <Table>
                <TableHeader className="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead>{t("App")}</TableHead>
                    <TableHead>{t("Platform")}</TableHead>
                    <TableHead>{t("Bundle ID")}</TableHead>
                    <TableHead>{t("Developer")}</TableHead>
                    <TableHead>{t("Version")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {itemsPagination.pageItems.map((row) => (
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
            <TablePagination
              page={itemsPagination.page}
              pageSize={itemsPagination.pageSize}
              total={itemsPagination.total}
              onPageChange={itemsPagination.setPage}
              onPageSizeChange={itemsPagination.onPageSizeChange}
            />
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

      <Dialog open={connectorDialogOpen} onOpenChange={setConnectorDialogOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{editingConnector ? t("Edit connector") : t("Add connector")}</DialogTitle>
            <DialogDescription>
              {t(
                "Use only an endpoint you are authorized to query. The API key is stored encrypted and never returned.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label>{t("Platform")}</Label>
                <Select
                  value={connectorForm.platform}
                  onValueChange={(value) => setConnectorForm((form) => ({ ...form, platform: value }))}
                >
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
                <Label htmlFor="connector-name">{t("Name")}</Label>
                <Input
                  id="connector-name"
                  value={connectorForm.name}
                  placeholder={t("Optional display name")}
                  onChange={(event) => setConnectorForm((form) => ({ ...form, name: event.target.value }))}
                />
              </div>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="connector-base-url">{t("Base URL")}</Label>
              <Input
                id="connector-base-url"
                value={connectorForm.base_url}
                placeholder="https://partner.example.com/apps/search"
                onChange={(event) => setConnectorForm((form) => ({ ...form, base_url: event.target.value }))}
              />
              <p className="text-muted-foreground text-xs">
                {t("Supports {term}, {country}, {platform} and {limit} placeholders, or query parameters.")}
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="connector-api-key">{t("API key")}</Label>
              <Input
                id="connector-api-key"
                type="password"
                value={connectorForm.api_key}
                placeholder={editingConnector?.credential_configured ? "••••••••" : ""}
                onChange={(event) => setConnectorForm((form) => ({ ...form, api_key: event.target.value }))}
              />
              <p className="text-muted-foreground text-xs">
                {editingConnector?.credential_configured
                  ? t("Leave blank to keep the current key.")
                  : t("Optional for endpoints that do not require a key.")}
              </p>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="connector-priority">{t("Priority")}</Label>
                <Input
                  id="connector-priority"
                  type="number"
                  min={0}
                  max={1000}
                  value={connectorForm.priority}
                  onChange={(event) => setConnectorForm((form) => ({ ...form, priority: event.target.value }))}
                />
              </div>
              <div className="flex items-end pb-1">
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="connector-enabled"
                    checked={connectorForm.enabled}
                    onCheckedChange={(value) => setConnectorForm((form) => ({ ...form, enabled: value === true }))}
                  />
                  <Label htmlFor="connector-enabled">{t("Enabled")}</Label>
                </div>
              </div>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setConnectorDialogOpen(false)} disabled={connectorBusy !== ""}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void saveConnector()} disabled={connectorBusy !== ""}>
              {connectorBusy === "save" ? <Loader2Icon className="size-4 animate-spin" /> : null}
              {t("Save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={!!deleteConnector} onOpenChange={(open) => !open && setDeleteConnector(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Delete connector?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("This removes the stored endpoint and its encrypted API key. Imported assets are not deleted.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={connectorBusy !== ""}>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              disabled={connectorBusy !== ""}
              onClick={(event) => {
                event.preventDefault();
                void removeConnector();
              }}
            >
              {connectorBusy === "delete" ? <Loader2Icon className="size-4 animate-spin" /> : null}
              {t("Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
