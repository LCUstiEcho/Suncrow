"use client";

import * as React from "react";

import {
  FileJsonIcon,
  HistoryIcon,
  KeyRoundIcon,
  PlayIcon,
  PowerIcon,
  PuzzleIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { intlLocale, locale } from "@/i18n";
import { apiFetch, errorMessage } from "@/lib/api-fetch";

import { ScanResourcesTabs } from "../_components/scan-resources-tabs";

type Company = { id: number; name: string };

type Plugin = {
  id: number;
  slug: string;
  version: string;
  name: string;
  kind: string;
  description?: string;
  license?: string;
  source_url?: string;
  manifest: Record<string, unknown>;
  manifest_sha256: string;
  key_id?: string;
  signature?: string;
  trust: "signed" | "unsigned" | string;
  enabled: boolean;
  created_by?: string;
  created_at: string;
  updated_at: string;
};

type PluginKey = {
  key_id: string;
  label: string;
  public_key: string;
  created_by?: string;
  created_at: string;
};

type PluginCredential = {
  plugin_id: number;
  fields: string[];
  updated_by?: string;
  updated_at: string;
};

type PluginRun = {
  id: number;
  plugin_id: number;
  company_id?: number;
  status: string;
  targets: number;
  imported: number;
  skipped: number;
  error?: string;
  stats?: Record<string, unknown>;
  created_by?: string;
  started_at: string;
  finished_at?: string;
};

type RunResult = {
  plugin: Plugin;
  run_id?: number;
  dry_run: boolean;
  targets: number;
  imported: number;
  skipped: number;
  rows?: Array<Record<string, string>>;
  asset_ids?: number[];
  errors?: string[];
};

function tx(zh: string, en: string) {
  return locale === "zh-CN" ? zh : en;
}

function fmtTime(value?: string) {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString(intlLocale);
}

function manifestHosts(plugin: Plugin) {
  const egress = plugin.manifest?.egress;
  if (!egress || typeof egress !== "object") return [];
  const hosts = (egress as { allow_hosts?: unknown }).allow_hosts;
  return Array.isArray(hosts) ? hosts.filter((item): item is string => typeof item === "string") : [];
}

function manifestURL(plugin: Plugin) {
  const action = plugin.manifest?.action;
  if (!action || typeof action !== "object") return "—";
  const value = (action as { url_template?: unknown }).url_template;
  return typeof value === "string" ? value : "—";
}

function requiredCredentialHeaders(plugin: Plugin) {
  const action = plugin.manifest?.action;
  if (!action || typeof action !== "object") return [];
  const raw = (action as { credential_headers?: unknown }).credential_headers;
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((item) => {
    if (!item || typeof item !== "object") return [];
    const record = item as Record<string, unknown>;
    if (typeof record.header !== "string" || typeof record.secret !== "string") return [];
    return [{
      header: record.header,
      secret: record.secret,
      prefix: typeof record.prefix === "string" ? record.prefix : "",
    }];
  });
}

function trustBadge(plugin: Plugin) {
  if (plugin.trust === "signed") {
    return (
      <Badge variant="outline" className="gap-1 font-normal">
        <ShieldCheckIcon className="size-3" />
        {tx("已签名", "Signed")}
      </Badge>
    );
  }
  return (
    <Badge variant="secondary" className="gap-1 font-normal">
      <ShieldAlertIcon className="size-3" />
      {tx("未签名", "Unsigned")}
    </Badge>
  );
}

function runBadge(status: string) {
  const variant =
    status === "succeeded"
      ? "default"
      : status === "partial"
        ? "secondary"
        : status === "failed"
          ? "destructive"
          : "outline";
  return (
    <Badge variant={variant} className="font-normal capitalize">
      {status || "—"}
    </Badge>
  );
}

export default function CollectionPluginsPage() {
  const [plugins, setPlugins] = React.useState<Plugin[]>([]);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [keys, setKeys] = React.useState<PluginKey[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [query, setQuery] = React.useState("");
  const [trustFilter, setTrustFilter] = React.useState("all");
  const [importOpen, setImportOpen] = React.useState(false);
  const [manifestText, setManifestText] = React.useState("");
  const [signature, setSignature] = React.useState("");
  const [keyID, setKeyID] = React.useState("");
  const [ackUnsigned, setAckUnsigned] = React.useState(false);
  const [importing, setImporting] = React.useState(false);
  const [runTarget, setRunTarget] = React.useState<Plugin | null>(null);
  const [companyID, setCompanyID] = React.useState("");
  const [targetsText, setTargetsText] = React.useState("");
  const [dryRun, setDryRun] = React.useState(true);
  const [running, setRunning] = React.useState(false);
  const [result, setResult] = React.useState<RunResult | null>(null);
  const [historyTarget, setHistoryTarget] = React.useState<Plugin | null>(null);
  const [history, setHistory] = React.useState<PluginRun[]>([]);
  const [historyLoading, setHistoryLoading] = React.useState(false);
  const [credentialTarget, setCredentialTarget] = React.useState<Plugin | null>(null);
  const [credentialMeta, setCredentialMeta] = React.useState<PluginCredential | null>(null);
  const [credentialValues, setCredentialValues] = React.useState<Record<string, string>>({});
  const [credentialLoading, setCredentialLoading] = React.useState(false);
  const [savingCredential, setSavingCredential] = React.useState(false);
  const [keysOpen, setKeysOpen] = React.useState(false);
  const [keyIDDraft, setKeyIDDraft] = React.useState("");
  const [keyLabelDraft, setKeyLabelDraft] = React.useState("");
  const [publicKeyDraft, setPublicKeyDraft] = React.useState("");
  const [savingKey, setSavingKey] = React.useState(false);
  const fileInput = React.useRef<HTMLInputElement>(null);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const [pluginRes, companyRes] = await Promise.all([
        apiFetch("/scan/collection-plugins"),
        apiFetch("/companies"),
      ]);
      if (!pluginRes.ok) {
        throw new Error(await errorMessage(pluginRes, tx("加载采集插件失败", "Failed to load collector plugins")));
      }
      if (!companyRes.ok) {
        throw new Error(await errorMessage(companyRes, tx("加载企业失败", "Failed to load companies")));
      }
      const pluginPayload = (await pluginRes.json()) as { plugins?: Plugin[] };
      const companyPayload = (await companyRes.json()) as Company[];
      setPlugins(pluginPayload.plugins ?? []);
      setCompanies(Array.isArray(companyPayload) ? companyPayload : []);
      setCompanyID((current) => current || (companyPayload[0] ? String(companyPayload[0].id) : ""));
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  const loadKeys = React.useCallback(async () => {
    try {
      const res = await apiFetch("/scan/collection-plugins/keys");
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("加载签名密钥失败", "Failed to load signing keys")));
      }
      const payload = (await res.json()) as { keys?: PluginKey[] };
      setKeys(payload.keys ?? []);
    } catch (err) {
      toast.error((err as Error).message);
    }
  }, []);

  const filtered = React.useMemo(() => {
    const needle = query.trim().toLowerCase();
    return plugins.filter((plugin) => {
      if (trustFilter !== "all" && plugin.trust !== trustFilter) return false;
      if (!needle) return true;
      return [
        plugin.name,
        plugin.slug,
        plugin.version,
        plugin.description,
        plugin.license,
        plugin.key_id,
        ...manifestHosts(plugin),
      ]
        .filter(Boolean)
        .some((value) => String(value).toLowerCase().includes(needle));
    });
  }, [plugins, query, trustFilter]);

  const manifestPreview = React.useMemo(() => {
    if (!manifestText.trim()) return null;
    try {
      const parsed = JSON.parse(manifestText) as Record<string, unknown>;
      const manifest =
        parsed.manifest && typeof parsed.manifest === "object"
          ? (parsed.manifest as Record<string, unknown>)
          : parsed;
      return {
        name: String(manifest.name ?? ""),
        slug: String(manifest.slug ?? ""),
        version: String(manifest.version ?? ""),
        license: String(manifest.license ?? ""),
      };
    } catch {
      return null;
    }
  }, [manifestText]);

  const openImport = () => {
    setManifestText("");
    setSignature("");
    setKeyID("");
    setAckUnsigned(false);
    if (fileInput.current) fileInput.current.value = "";
    setImportOpen(true);
    if (!keys.length) void loadKeys();
  };

  const chooseFile = async (file: File | null) => {
    if (!file) return;
    try {
      const text = await file.text();
      setManifestText(text);
      try {
        const parsed = JSON.parse(text) as Record<string, unknown>;
        if (typeof parsed.signature === "string") setSignature(parsed.signature);
        if (typeof parsed.key_id === "string") setKeyID(parsed.key_id);
      } catch {
        /* the JSON validation below reports the useful error */
      }
    } catch (err) {
      toast.error((err as Error).message);
    }
  };

  const importPlugin = async () => {
    let parsed: Record<string, unknown>;
    try {
      parsed = JSON.parse(manifestText) as Record<string, unknown>;
    } catch (err) {
      toast.error(`${tx("清单不是有效 JSON", "Manifest is not valid JSON")}: ${(err as Error).message}`);
      return;
    }
    const manifest =
      parsed.manifest && typeof parsed.manifest === "object"
        ? (parsed.manifest as Record<string, unknown>)
        : parsed;
    if (!signature.trim() && !ackUnsigned) {
      toast.error(tx("未签名插件必须显式确认", "Unsigned plugins require explicit acknowledgement"));
      return;
    }
    if (signature.trim() && !keyID.trim()) {
      toast.error(tx("已签名插件必须填写 Key ID", "Signed plugins require a key ID"));
      return;
    }
    setImporting(true);
    try {
      const res = await apiFetch("/scan/collection-plugins/import", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          manifest,
          signature: signature.trim(),
          key_id: keyID.trim(),
          acknowledge_unsigned: ackUnsigned,
        }),
      });
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("导入采集插件失败", "Failed to import collector plugin")));
      }
      const payload = (await res.json()) as { plugin?: Plugin };
      toast.success(
        tx(
          `插件 ${payload.plugin?.name ?? ""} 已导入`,
          `Plugin ${payload.plugin?.name ?? ""} imported`,
        ),
      );
      setImportOpen(false);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setImporting(false);
    }
  };

  const togglePlugin = async (plugin: Plugin) => {
    try {
      const res = await apiFetch(`/scan/collection-plugins/${plugin.id}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled: !plugin.enabled }),
      });
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("更新插件状态失败", "Failed to update plugin state")));
      }
      toast.success(
        plugin.enabled
          ? tx("插件已禁用", "Plugin disabled")
          : tx("插件已启用", "Plugin enabled"),
      );
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    }
  };

  const openRun = (plugin: Plugin) => {
    setRunTarget(plugin);
    setTargetsText("");
    setDryRun(!plugin.enabled);
    setResult(null);
  };

  const executeRun = async () => {
    if (!runTarget) return;
    const targets = targetsText
      .split(/\r?\n|,/)
      .map((target) => target.trim())
      .filter(Boolean);
    if (!companyID || !targets.length) {
      toast.error(tx("请选择企业并填写至少一个目标", "Choose a company and enter at least one target"));
      return;
    }
    setRunning(true);
    try {
      const res = await apiFetch(`/scan/collection-plugins/${runTarget.id}/run`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          company_id: Number(companyID),
          targets,
          dry_run: dryRun,
        }),
      });
      const payload = (await res.json().catch(() => ({}))) as {
        result?: RunResult;
        error?: string;
      };
      if (payload.result) setResult(payload.result);
      if (!res.ok) {
        throw new Error(payload.error || (await errorMessage(res, tx("运行采集插件失败", "Collector run failed"))));
      }
      toast.success(
        dryRun
          ? tx("试运行完成", "Dry run completed")
          : tx("采集插件已执行", "Collector run completed"),
      );
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setRunning(false);
    }
  };

  const openHistory = async (plugin: Plugin) => {
    setHistoryTarget(plugin);
    setHistory([]);
    setHistoryLoading(true);
    try {
      const res = await apiFetch(`/scan/collection-plugins/${plugin.id}/runs?limit=100`);
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("加载运行记录失败", "Failed to load run history")));
      }
      const payload = (await res.json()) as { runs?: PluginRun[] };
      setHistory(payload.runs ?? []);
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setHistoryLoading(false);
    }
  };

  const openCredentials = async (plugin: Plugin) => {
    setCredentialTarget(plugin);
    setCredentialMeta(null);
    setCredentialValues({});
    setCredentialLoading(true);
    try {
      const res = await apiFetch(`/scan/collection-plugins/${plugin.id}/credentials`);
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("加载插件凭据失败", "Failed to load plugin credentials")));
      }
      const payload = (await res.json()) as { credential?: PluginCredential | null };
      setCredentialMeta(payload.credential ?? null);
      const fields = new Set([
        ...requiredCredentialHeaders(plugin).map((item) => item.secret),
        ...(payload.credential?.fields ?? []),
      ]);
      setCredentialValues(Object.fromEntries([...fields].map((name) => [name, ""])));
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setCredentialLoading(false);
    }
  };

  const saveCredentials = async () => {
    if (!credentialTarget) return;
    const values = Object.fromEntries(
      Object.entries(credentialValues)
        .map(([name, value]) => [name, value.trim()] as const)
        .filter(([, value]) => value),
    );
    if (!Object.keys(values).length) {
      toast.error(tx("请至少填写一个凭据值", "Enter at least one credential value"));
      return;
    }
    setSavingCredential(true);
    try {
      const res = await apiFetch(`/scan/collection-plugins/${credentialTarget.id}/credentials`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ values }),
      });
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("保存插件凭据失败", "Failed to save plugin credentials")));
      }
      const payload = (await res.json()) as { credential?: PluginCredential };
      setCredentialMeta(payload.credential ?? null);
      toast.success(tx("插件凭据已保存", "Plugin credentials saved"));
      setCredentialTarget(null);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setSavingCredential(false);
    }
  };

  const deleteCredentials = async () => {
    if (!credentialTarget || !credentialMeta) return;
    if (!window.confirm(tx("删除该插件的全部凭据？", "Delete all credentials for this plugin?"))) return;
    setSavingCredential(true);
    try {
      const res = await apiFetch(`/scan/collection-plugins/${credentialTarget.id}/credentials`, {
        method: "DELETE",
      });
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("删除插件凭据失败", "Failed to delete plugin credentials")));
      }
      toast.success(tx("插件凭据已删除", "Plugin credentials deleted"));
      setCredentialTarget(null);
      setCredentialMeta(null);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setSavingCredential(false);
    }
  };

  const openKeys = () => {
    setKeysOpen(true);
    setKeyIDDraft("");
    setKeyLabelDraft("");
    setPublicKeyDraft("");
    void loadKeys();
  };

  const registerKey = async () => {
    if (!keyIDDraft.trim() || !publicKeyDraft.trim()) {
      toast.error(tx("Key ID 和公钥为必填项", "Key ID and public key are required"));
      return;
    }
    setSavingKey(true);
    try {
      const res = await apiFetch("/scan/collection-plugins/keys", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          key_id: keyIDDraft.trim(),
          label: keyLabelDraft.trim(),
          public_key: publicKeyDraft.trim(),
        }),
      });
      if (!res.ok) {
        throw new Error(await errorMessage(res, tx("登记签名公钥失败", "Failed to register signing key")));
      }
      toast.success(tx("签名公钥已登记", "Signing key registered"));
      setKeyIDDraft("");
      setKeyLabelDraft("");
      setPublicKeyDraft("");
      await loadKeys();
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setSavingKey(false);
    }
  };

  const signedCount = plugins.filter((plugin) => plugin.trust === "signed").length;
  const enabledCount = plugins.filter((plugin) => plugin.enabled).length;

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <PageHeader
        title={tx("采集插件", "Collector plugins")}
        description={tx(
          "声明式、可签名的 HTTP JSON 采集器。插件只保留出网白名单、限速和字段映射，不执行任意代码。",
          "Declarative, signed HTTP JSON collectors with egress allowlists, rate limits and field mapping. No arbitrary code execution.",
        )}
        tabs={<ScanResourcesTabs active="collectors" />}
        actions={
          <div className="flex items-center gap-2">
            <RefreshButton onClick={() => void load()} />
            <Button size="sm" variant="outline" onClick={openKeys}>
              <KeyRoundIcon className="size-4" />
              {tx("签名密钥", "Signing keys")}
            </Button>
            <Button size="sm" onClick={openImport}>
              <UploadIcon className="size-4" />
              {tx("导入插件", "Import plugin")}
            </Button>
          </div>
        }
      />

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <Card className="py-0">
          <CardContent className="flex items-center gap-3 p-4">
            <div className="rounded-lg bg-primary/10 p-2 text-primary">
              <PuzzleIcon className="size-4" />
            </div>
            <div>
              <div className="text-xs text-muted-foreground">{tx("插件总数", "Plugins")}</div>
              <div className="text-2xl font-semibold tabular-nums">{plugins.length}</div>
            </div>
          </CardContent>
        </Card>
        <Card className="py-0">
          <CardContent className="flex items-center gap-3 p-4">
            <div className="rounded-lg bg-emerald-500/10 p-2 text-emerald-600 dark:text-emerald-400">
              <ShieldCheckIcon className="size-4" />
            </div>
            <div>
              <div className="text-xs text-muted-foreground">{tx("已签名", "Signed")}</div>
              <div className="text-2xl font-semibold tabular-nums">{signedCount}</div>
            </div>
          </CardContent>
        </Card>
        <Card className="py-0">
          <CardContent className="flex items-center gap-3 p-4">
            <div className="rounded-lg bg-sky-500/10 p-2 text-sky-600 dark:text-sky-400">
              <PowerIcon className="size-4" />
            </div>
            <div>
              <div className="text-xs text-muted-foreground">{tx("已启用", "Enabled")}</div>
              <div className="text-2xl font-semibold tabular-nums">{enabledCount}</div>
            </div>
          </CardContent>
        </Card>
        <Card className="py-0">
          <CardContent className="flex items-center gap-3 p-4">
            <div className="rounded-lg bg-amber-500/10 p-2 text-amber-600 dark:text-amber-400">
              <ShieldAlertIcon className="size-4" />
            </div>
            <div>
              <div className="text-xs text-muted-foreground">{tx("未签名", "Unsigned")}</div>
              <div className="text-2xl font-semibold tabular-nums">{plugins.length - signedCount}</div>
            </div>
          </CardContent>
        </Card>
      </div>

      <Card className="min-h-0 flex-1 overflow-hidden">
        <CardHeader className="gap-1 border-b px-4 py-3">
          <CardTitle className="text-sm">{tx("插件清单", "Plugin inventory")}</CardTitle>
          <CardDescription className="text-xs">
            {tx(
              "未签名插件导入后默认禁用，只能试运行；确认来源后手动启用。",
              "Unsigned plugins are imported disabled and dry-run only until you explicitly enable them.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex h-full min-h-0 flex-col gap-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary" className="h-6 px-2 tabular-nums">
              {filtered.length} / {plugins.length}
            </Badge>
            <div className="ml-auto flex items-center gap-2">
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder={tx("搜索名称、来源主机或 Key ID", "Search name, host or key ID")}
                className="h-8 w-64"
              />
              <NativeSelect
                value={trustFilter}
                onChange={(event) => setTrustFilter(event.target.value)}
                className="h-8 w-36"
              >
                <NativeSelectOption value="all">{tx("全部信任级别", "All trust levels")}</NativeSelectOption>
                <NativeSelectOption value="signed">{tx("已签名", "Signed")}</NativeSelectOption>
                <NativeSelectOption value="unsigned">{tx("未签名", "Unsigned")}</NativeSelectOption>
              </NativeSelect>
            </div>
          </div>

          <div className="min-h-0 flex-1 overflow-auto rounded-lg border">
            <Table>
              <TableHeader className="sticky top-0 z-10 bg-background">
                <TableRow>
                  <TableHead>{tx("插件", "Plugin")}</TableHead>
                  <TableHead className="w-28">{tx("版本", "Version")}</TableHead>
                  <TableHead className="w-32">{tx("信任", "Trust")}</TableHead>
                  <TableHead className="w-24">{tx("状态", "State")}</TableHead>
                  <TableHead>{tx("出网白名单", "Egress allowlist")}</TableHead>
                  <TableHead className="w-44">{tx("动作", "Action")}</TableHead>
                  <TableHead className="w-40 text-right">{tx("操作", "Actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {loading ? (
                  <TableRow>
                    <TableCell colSpan={7} className="h-32 text-center text-muted-foreground">
                      {tx("加载中…", "Loading…")}
                    </TableCell>
                  </TableRow>
                ) : filtered.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={7} className="h-40 text-center">
                      <div className="flex flex-col items-center gap-2 text-muted-foreground">
                        <PuzzleIcon className="size-8 opacity-40" />
                        <span>{tx("还没有采集插件", "No collector plugins yet")}</span>
                        <Button size="sm" variant="outline" onClick={openImport}>
                          <UploadIcon className="size-4" />
                          {tx("导入第一个插件", "Import the first plugin")}
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ) : (
                  filtered.map((plugin) => (
                    <TableRow key={plugin.id}>
                      <TableCell>
                        <div className="flex max-w-[360px] flex-col gap-1">
                          <div className="flex items-center gap-2">
                            <PuzzleIcon className="size-4 shrink-0 text-primary" />
                            <span className="truncate font-medium">{plugin.name}</span>
                            <span className="shrink-0 font-mono text-[10px] text-muted-foreground">
                              {plugin.slug}
                            </span>
                          </div>
                          <span className="line-clamp-1 text-xs text-muted-foreground">
                            {plugin.description || manifestURL(plugin)}
                          </span>
                          {plugin.license ? (
                            <span className="text-[10px] text-muted-foreground">{plugin.license}</span>
                          ) : null}
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-xs">{plugin.version}</TableCell>
                      <TableCell>{trustBadge(plugin)}</TableCell>
                      <TableCell>
                        <Badge variant={plugin.enabled ? "default" : "secondary"} className="font-normal">
                          {plugin.enabled ? tx("已启用", "Enabled") : tx("已禁用", "Disabled")}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        <div className="flex max-w-[280px] flex-wrap gap-1">
                          {manifestHosts(plugin).map((host) => (
                            <Badge key={host} variant="outline" className="font-mono text-[10px] font-normal">
                              {host}
                            </Badge>
                          ))}
                        </div>
                      </TableCell>
                      <TableCell className="max-w-[220px] truncate font-mono text-[10px] text-muted-foreground">
                        {manifestURL(plugin)}
                      </TableCell>
                      <TableCell>
                        <div className="flex justify-end gap-1">
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-7 px-2"
                            onClick={() => openRun(plugin)}
                          >
                            <PlayIcon className="size-3.5" />
                            {tx("运行", "Run")}
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-7 px-2"
                            onClick={() => void openHistory(plugin)}
                          >
                            <HistoryIcon className="size-3.5" />
                            {tx("记录", "History")}
                          </Button>
                          {requiredCredentialHeaders(plugin).length ? (
                            <Button
                              size="icon"
                              variant="ghost"
                              className="size-7"
                              title={tx("插件凭据", "Plugin credentials")}
                              onClick={() => void openCredentials(plugin)}
                            >
                              <KeyRoundIcon className="size-3.5" />
                            </Button>
                          ) : null}
                          <Button
                            size="sm"
                            variant="ghost"
                            className="h-7 px-2"
                            onClick={() => void togglePlugin(plugin)}
                          >
                            <PowerIcon className={plugin.enabled ? "size-3.5 text-destructive" : "size-3.5"} />
                            {plugin.enabled ? tx("禁用", "Disable") : tx("启用", "Enable")}
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>

      <Dialog open={importOpen} onOpenChange={setImportOpen}>
        <DialogContent className="flex max-h-[90dvh] flex-col overflow-hidden sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{tx("导入采集插件", "Import collector plugin")}</DialogTitle>
            <DialogDescription>
              {tx(
                "导入的是数据清单，不是可执行代码。服务端会在每次运行前重新校验签名、白名单和上限。",
                "The imported artifact is data, not code. Signature, allowlist and limits are revalidated before every run.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="grid min-h-0 flex-1 gap-4 overflow-auto py-1 md:grid-cols-[minmax(0,1fr)_280px]">
            <div className="flex min-h-[320px] flex-col gap-2">
              <div className="flex items-center justify-between">
                <Label htmlFor="collector-manifest">{tx("清单 JSON", "Manifest JSON")}</Label>
                <div className="flex items-center gap-2">
                  <input
                    ref={fileInput}
                    type="file"
                    accept=".json,application/json"
                    className="hidden"
                    onChange={(event) => void chooseFile(event.target.files?.[0] ?? null)}
                  />
                  <Button
                    size="sm"
                    variant="outline"
                    className="h-7"
                    onClick={() => fileInput.current?.click()}
                  >
                    <FileJsonIcon className="size-3.5" />
                    {tx("选择文件", "Choose file")}
                  </Button>
                </div>
              </div>
              <Textarea
                id="collector-manifest"
                value={manifestText}
                onChange={(event) => setManifestText(event.target.value)}
                placeholder={'{\n  "schema": "suncrow.collector/v1",\n  "slug": "example-feed",\n  "name": "Example Feed",\n  ...\n}'}
                className="min-h-[300px] flex-1 resize-none font-mono text-xs"
                spellCheck={false}
              />
            </div>
            <div className="flex flex-col gap-4">
              <div className="rounded-lg border bg-muted/30 p-3 text-xs">
                <div className="mb-2 flex items-center gap-2 font-medium">
                  <FileJsonIcon className="size-4" />
                  {tx("清单摘要", "Manifest summary")}
                </div>
                {manifestPreview ? (
                  <div className="space-y-1 text-muted-foreground">
                    <div className="text-foreground">{manifestPreview.name || "—"}</div>
                    <div className="font-mono">
                      {manifestPreview.slug || "—"}@{manifestPreview.version || "—"}
                    </div>
                    <div>{manifestPreview.license || tx("未声明许可证", "No license declared")}</div>
                  </div>
                ) : (
                  <div className="text-muted-foreground">
                    {manifestText.trim()
                      ? tx("JSON 尚未通过解析", "JSON is not valid yet")
                      : tx("粘贴或选择插件清单", "Paste or choose a manifest")}
                  </div>
                )}
              </div>
              <div className="space-y-2">
                <Label htmlFor="collector-signature">{tx("签名（可选）", "Signature (optional)")}</Label>
                <Textarea
                  id="collector-signature"
                  value={signature}
                  onChange={(event) => setSignature(event.target.value)}
                  className="min-h-20 resize-none font-mono text-[11px]"
                  placeholder="base64 Ed25519 signature"
                  spellCheck={false}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="collector-key">{tx("签名 Key ID", "Signing key ID")}</Label>
                {keys.length ? (
                  <NativeSelect value={keyID} onChange={(event) => setKeyID(event.target.value)} className="w-full">
                    <NativeSelectOption value="">{tx("选择已登记密钥", "Choose a registered key")}</NativeSelectOption>
                    {keys.map((key) => (
                      <NativeSelectOption key={key.key_id} value={key.key_id}>
                        {key.key_id}{key.label ? ` · ${key.label}` : ""}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                ) : (
                  <Input
                    id="collector-key"
                    value={keyID}
                    onChange={(event) => setKeyID(event.target.value)}
                    placeholder="key-id"
                  />
                )}
              </div>
              <label className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/5 p-3 text-xs">
                <Checkbox
                  checked={ackUnsigned}
                  onCheckedChange={(checked) => setAckUnsigned(checked === true)}
                  className="mt-0.5"
                />
                <span>
                  <span className="block font-medium">{tx("允许未签名插件", "Allow unsigned plugin")}</span>
                  <span className="text-muted-foreground">
                    {tx(
                      "仅用于本地开发。导入后保持禁用，启用前请检查来源和出网白名单。",
                      "Local development only. It stays disabled; review its source and egress allowlist before enabling.",
                    )}
                  </span>
                </span>
              </label>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setImportOpen(false)}>
              {tx("取消", "Cancel")}
            </Button>
            <Button onClick={() => void importPlugin()} disabled={importing || !manifestText.trim()}>
              <UploadIcon className="size-4" />
              {importing ? tx("导入中…", "Importing…") : tx("导入", "Import")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={!!runTarget}
        onOpenChange={(open) => {
          if (!open) {
            setRunTarget(null);
            setResult(null);
          }
        }}
      >
        <DialogContent className="flex max-h-[90dvh] flex-col overflow-hidden sm:max-w-4xl">
          <DialogHeader>
            <DialogTitle>{tx("运行采集插件", "Run collector plugin")}</DialogTitle>
            <DialogDescription>
              {runTarget?.name} · {runTarget?.slug}@{runTarget?.version}
            </DialogDescription>
          </DialogHeader>
          <div className="grid min-h-0 flex-1 gap-4 overflow-auto md:grid-cols-[300px_minmax(0,1fr)]">
            <div className="space-y-4">
              <div className="space-y-2">
                <Label>{tx("目标企业", "Company")}</Label>
                <NativeSelect
                  value={companyID}
                  onChange={(event) => setCompanyID(event.target.value)}
                  className="w-full"
                >
                  {companies.map((company) => (
                    <NativeSelectOption key={company.id} value={String(company.id)}>
                      {company.name}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
              <div className="space-y-2">
                <Label htmlFor="collector-targets">{tx("目标（每行一个）", "Targets (one per line)")}</Label>
                <Textarea
                  id="collector-targets"
                  value={targetsText}
                  onChange={(event) => setTargetsText(event.target.value)}
                  placeholder={"example.com\nopen.example.com\n203.0.113.10"}
                  className="min-h-44 resize-none font-mono text-xs"
                  spellCheck={false}
                />
              </div>
              <label className="flex items-start gap-2 rounded-lg border p-3 text-xs">
                <Checkbox
                  checked={dryRun}
                  onCheckedChange={(checked) => setDryRun(checked === true)}
                  className="mt-0.5"
                />
                <span>
                  <span className="block font-medium">{tx("试运行", "Dry run")}</span>
                  <span className="text-muted-foreground">
                    {tx(
                      "只请求并展示映射结果，不写入资产。未启用插件只能试运行。",
                      "Fetch and preview mapped rows without writing assets. Disabled plugins can only dry-run.",
                    )}
                  </span>
                </span>
              </label>
              <Button onClick={() => void executeRun()} disabled={running} className="w-full">
                <PlayIcon className="size-4" />
                {running
                  ? tx("执行中…", "Running…")
                  : dryRun
                    ? tx("开始试运行", "Start dry run")
                    : tx("正式运行并导入资产", "Run and import assets")}
              </Button>
            </div>
            <div className="min-h-0 rounded-lg border">
              <div className="flex items-center justify-between border-b px-3 py-2">
                <div className="text-sm font-medium">{tx("运行结果", "Run result")}</div>
                {result ? (
                  <div className="flex items-center gap-2 text-xs text-muted-foreground">
                    <span>{tx("目标", "Targets")} {result.targets}</span>
                    <span>{tx("导入", "Imported")} {result.imported}</span>
                    <span>{tx("跳过", "Skipped")} {result.skipped}</span>
                  </div>
                ) : null}
              </div>
              {!result ? (
                <div className="flex h-full min-h-[280px] items-center justify-center p-6 text-center text-sm text-muted-foreground">
                  {tx(
                    "运行后将在这里展示映射后的资产预览和错误摘要。",
                    "Mapped asset rows and errors will appear here after the run.",
                  )}
                </div>
              ) : (
                <Tabs defaultValue="rows" className="flex h-full min-h-0 flex-col">
                  <div className="border-b px-3 py-2">
                    <TabsList>
                      <TabsTrigger value="rows">
                        {tx("结果预览", "Rows")}
                        <Badge variant="secondary" className="ml-1.5 h-5 px-1.5 text-[10px]">
                          {result.rows?.length ?? 0}
                        </Badge>
                      </TabsTrigger>
                      <TabsTrigger value="errors">
                        {tx("错误", "Errors")}
                        <Badge variant="secondary" className="ml-1.5 h-5 px-1.5 text-[10px]">
                          {result.errors?.length ?? 0}
                        </Badge>
                      </TabsTrigger>
                    </TabsList>
                  </div>
                  <TabsContent value="rows" className="m-0 min-h-0 flex-1 overflow-auto">
                    {result.rows?.length ? (
                      <Table>
                        <TableHeader className="sticky top-0 bg-background">
                          <TableRow>
                            {Object.keys(result.rows[0]).map((key) => (
                              <TableHead key={key}>{key}</TableHead>
                            ))}
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {result.rows.slice(0, 200).map((row, index) => (
                            <TableRow key={index}>
                              {Object.keys(result.rows?.[0] ?? {}).map((key) => (
                                <TableCell key={key} className="max-w-[260px] truncate font-mono text-[11px]">
                                  {row[key] ?? ""}
                                </TableCell>
                              ))}
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    ) : (
                      <div className="flex h-full min-h-40 items-center justify-center text-sm text-muted-foreground">
                        {tx("没有可展示的映射结果", "No mapped rows returned")}
                      </div>
                    )}
                  </TabsContent>
                  <TabsContent value="errors" className="m-0 min-h-0 flex-1 overflow-auto p-3">
                    {result.errors?.length ? (
                      <div className="space-y-2">
                        {result.errors.map((error, index) => (
                          <div key={index} className="rounded-md border border-destructive/30 bg-destructive/5 p-2 font-mono text-[11px] text-destructive">
                            {error}
                          </div>
                        ))}
                      </div>
                    ) : (
                      <div className="flex h-full min-h-40 items-center justify-center text-sm text-muted-foreground">
                        {tx("没有错误", "No errors")}
                      </div>
                    )}
                  </TabsContent>
                </Tabs>
              )}
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRunTarget(null)}>
              {tx("关闭", "Close")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!historyTarget} onOpenChange={(open) => !open && setHistoryTarget(null)}>
        <DialogContent className="flex max-h-[88dvh] flex-col overflow-hidden sm:max-w-5xl">
          <DialogHeader>
            <DialogTitle>{tx("运行记录", "Run history")}</DialogTitle>
            <DialogDescription>
              {historyTarget?.name} · {historyTarget?.slug}@{historyTarget?.version}
            </DialogDescription>
          </DialogHeader>
          <div className="min-h-0 flex-1 overflow-auto rounded-lg border">
            <Table>
              <TableHeader className="sticky top-0 bg-background">
                <TableRow>
                  <TableHead className="w-24">{tx("状态", "Status")}</TableHead>
                  <TableHead className="w-24 text-right">{tx("目标", "Targets")}</TableHead>
                  <TableHead className="w-24 text-right">{tx("导入", "Imported")}</TableHead>
                  <TableHead className="w-24 text-right">{tx("跳过", "Skipped")}</TableHead>
                  <TableHead className="w-44">{tx("开始", "Started")}</TableHead>
                  <TableHead className="w-44">{tx("结束", "Finished")}</TableHead>
                  <TableHead>{tx("错误", "Error")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {historyLoading ? (
                  <TableRow>
                    <TableCell colSpan={7} className="h-28 text-center text-muted-foreground">
                      {tx("加载中…", "Loading…")}
                    </TableCell>
                  </TableRow>
                ) : history.length ? (
                  history.map((run) => (
                    <TableRow key={run.id}>
                      <TableCell>{runBadge(run.status)}</TableCell>
                      <TableCell className="text-right tabular-nums">{run.targets}</TableCell>
                      <TableCell className="text-right tabular-nums">{run.imported}</TableCell>
                      <TableCell className="text-right tabular-nums">{run.skipped}</TableCell>
                      <TableCell className="text-xs">{fmtTime(run.started_at)}</TableCell>
                      <TableCell className="text-xs">{fmtTime(run.finished_at)}</TableCell>
                      <TableCell className="max-w-[360px] truncate text-xs text-destructive" title={run.error}>
                        {run.error || "—"}
                      </TableCell>
                    </TableRow>
                  ))
                ) : (
                  <TableRow>
                    <TableCell colSpan={7} className="h-32 text-center text-muted-foreground">
                      {tx("还没有正式运行记录", "No formal runs yet")}
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setHistoryTarget(null)}>
              {tx("关闭", "Close")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={!!credentialTarget}
        onOpenChange={(open) => {
          if (!open) {
            setCredentialTarget(null);
            setCredentialMeta(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{tx("插件凭据", "Plugin credentials")}</DialogTitle>
            <DialogDescription>
              {credentialTarget?.name} · {tx(
                "凭据只加密保存在服务端，接口和清单都不会返回明文。留空的字段保持原值。",
                "Credentials are encrypted server-side and never returned in plaintext. Blank fields keep their current value.",
              )}
            </DialogDescription>
          </DialogHeader>
          {credentialLoading ? (
            <div className="flex h-48 items-center justify-center text-sm text-muted-foreground">
              {tx("加载中…", "Loading…")}
            </div>
          ) : (
            <div className="space-y-4 py-1">
              <div className="rounded-lg border bg-muted/30 p-3">
                <div className="mb-2 text-xs font-medium">{tx("清单请求的 Header", "Headers requested by the manifest")}</div>
                <div className="space-y-1.5">
                  {(credentialTarget ? requiredCredentialHeaders(credentialTarget) : []).map((credential) => (
                    <div key={credential.header} className="flex items-center justify-between gap-3 font-mono text-[11px]">
                      <span className="truncate">{credential.header}</span>
                      <span className="shrink-0 text-muted-foreground">
                        {credential.prefix ? `${JSON.stringify(credential.prefix)} + ` : ""}
                        {credential.secret}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 text-xs">
                <span className="text-muted-foreground">{tx("已配置字段", "Configured fields")}:</span>
                {credentialMeta?.fields.length ? (
                  credentialMeta.fields.map((field) => (
                    <Badge key={field} variant="secondary" className="font-mono text-[10px] font-normal">
                      {field}
                    </Badge>
                  ))
                ) : (
                  <Badge variant="outline" className="font-normal">
                    {tx("尚未配置", "Not configured")}
                  </Badge>
                )}
              </div>
              <div className="grid gap-3 sm:grid-cols-2">
                {Object.keys(credentialValues).sort().map((name) => (
                  <div key={name} className="space-y-2">
                    <Label htmlFor={`credential-${name}`} className="font-mono text-xs">
                      {name}
                    </Label>
                    <Input
                      id={`credential-${name}`}
                      type="password"
                      autoComplete="new-password"
                      value={credentialValues[name] ?? ""}
                      onChange={(event) =>
                        setCredentialValues((current) => ({ ...current, [name]: event.target.value }))
                      }
                      placeholder={
                        credentialMeta?.fields.includes(name)
                          ? tx("留空保持原值", "Leave blank to keep current value")
                          : tx("输入凭据值", "Enter credential value")
                      }
                    />
                  </div>
                ))}
              </div>
              {Object.keys(credentialValues).length === 0 ? (
                <div className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">
                  {tx("该插件没有声明可注入的凭据字段", "This plugin does not declare injectable credential fields")}
                </div>
              ) : null}
            </div>
          )}
          <DialogFooter className="gap-2">
            {credentialMeta ? (
              <Button
                variant="destructive"
                className="mr-auto"
                onClick={() => void deleteCredentials()}
                disabled={savingCredential}
              >
                {tx("删除全部凭据", "Delete all credentials")}
              </Button>
            ) : null}
            <Button variant="outline" onClick={() => setCredentialTarget(null)}>
              {tx("取消", "Cancel")}
            </Button>
            <Button
              onClick={() => void saveCredentials()}
              disabled={savingCredential || credentialLoading || Object.keys(credentialValues).length === 0}
            >
              <KeyRoundIcon className="size-4" />
              {savingCredential ? tx("保存中…", "Saving…") : tx("保存凭据", "Save credentials")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={keysOpen} onOpenChange={setKeysOpen}>
        <DialogContent className="flex max-h-[88dvh] flex-col overflow-hidden sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{tx("签名公钥", "Signing keys")}</DialogTitle>
            <DialogDescription>
              {tx(
                "登记 Ed25519 公钥后，已签名插件会在导入和每次运行时重新校验。公钥不是秘密，私钥绝不能上传。",
                "Register Ed25519 public keys for signed manifests. Public keys are safe to store here; never upload a private key.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="grid min-h-0 flex-1 gap-4 overflow-auto md:grid-cols-[320px_minmax(0,1fr)]">
            <div className="space-y-3 rounded-lg border p-3">
              <div className="text-sm font-medium">{tx("登记公钥", "Register public key")}</div>
              <div className="space-y-2">
                <Label htmlFor="key-id">{tx("Key ID", "Key ID")}</Label>
                <Input
                  id="key-id"
                  value={keyIDDraft}
                  onChange={(event) => setKeyIDDraft(event.target.value)}
                  placeholder="release-2026"
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="key-label">{tx("标签（可选）", "Label (optional)")}</Label>
                <Input
                  id="key-label"
                  value={keyLabelDraft}
                  onChange={(event) => setKeyLabelDraft(event.target.value)}
                  placeholder={tx("发布签名密钥", "Release signing key")}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="public-key">{tx("Ed25519 公钥（base64）", "Ed25519 public key (base64)")}</Label>
                <Textarea
                  id="public-key"
                  value={publicKeyDraft}
                  onChange={(event) => setPublicKeyDraft(event.target.value)}
                  className="min-h-24 resize-none font-mono text-[11px]"
                  placeholder="MCowBQYDK2VwAyEA..."
                  spellCheck={false}
                />
              </div>
              <Button onClick={() => void registerKey()} disabled={savingKey} className="w-full">
                <KeyRoundIcon className="size-4" />
                {savingKey ? tx("保存中…", "Saving…") : tx("登记公钥", "Register key")}
              </Button>
            </div>
            <div className="min-h-0 rounded-lg border">
              <div className="border-b px-3 py-2 text-sm font-medium">{tx("已登记密钥", "Registered keys")}</div>
              <div className="max-h-[420px] overflow-auto">
                {keys.length ? (
                  <div className="divide-y">
                    {keys.map((key) => (
                      <div key={key.key_id} className="space-y-1 p-3">
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-mono text-xs font-medium">{key.key_id}</span>
                          <span className="text-[10px] text-muted-foreground">{fmtTime(key.created_at)}</span>
                        </div>
                        <div className="text-xs text-muted-foreground">{key.label || "—"}</div>
                        <div className="break-all font-mono text-[10px] text-muted-foreground">
                          {key.public_key}
                        </div>
                      </div>
                    ))}
                  </div>
                ) : (
                  <div className="flex h-40 items-center justify-center text-sm text-muted-foreground">
                    {tx("还没有登记签名公钥", "No signing keys registered")}
                  </div>
                )}
              </div>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setKeysOpen(false)}>
              {tx("关闭", "Close")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
