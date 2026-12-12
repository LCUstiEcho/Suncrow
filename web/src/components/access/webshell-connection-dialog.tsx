"use client";

import * as React from "react";

import { toast } from "sonner";

import { Button } from "@/components/ui/button";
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
import { Switch } from "@/components/ui/switch";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Asset, Company, WebShellConnection, WebShellConnectionInput } from "@/lib/types";
import { useAuth } from "@/providers/auth-provider";

type FormState = {
  companyId: string;
  assetId: string;
  transport: string;
  name: string;
  url: string;
  shellType: string;
  authParam: string;
  cmdParam: string;
  password: string;
  encoding: string;
  targetOS: string;
  cwd: string;
  tlsMode: string;
  tlsFingerprint: string;
  allowUnlistedPort: boolean;
};

function initialForm(connection: WebShellConnection | null, defaultCompanyID: number | null): FormState {
  return {
    companyId: connection ? String(connection.company_id) : defaultCompanyID ? String(defaultCompanyID) : "",
    assetId: connection?.asset_id ? String(connection.asset_id) : "",
    transport: connection?.transport || "direct",
    name: connection?.name || "",
    url: connection?.url || "",
    shellType: connection?.shell_type || "php",
    authParam: connection?.auth_param || "pass",
    cmdParam: connection?.cmd_param || "cmd",
    password: "",
    encoding: connection?.encoding || "utf-8",
    targetOS: connection?.target_os || "linux",
    cwd: connection?.cwd || "",
    tlsMode: connection?.tls_mode || "verify",
    tlsFingerprint: connection?.tls_fingerprint || "",
    allowUnlistedPort: connection?.allow_unlisted_port || false,
  };
}

export function WebShellConnectionDialog({
  open,
  onOpenChange,
  companies,
  defaultCompanyID,
  connection,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  companies: Company[];
  defaultCompanyID: number | null;
  connection: WebShellConnection | null;
  onSaved: (connection: WebShellConnection) => void;
}) {
  const { can } = useAuth();
  const isAdmin = can("system_admin");
  const [form, setForm] = React.useState<FormState>(() => initialForm(connection, defaultCompanyID));
  const [assets, setAssets] = React.useState<Asset[]>([]);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState("");

  React.useEffect(() => {
    if (open) {
      setForm(initialForm(connection, defaultCompanyID));
      setError("");
    }
  }, [open, connection, defaultCompanyID]);

  const companyID = Number(form.companyId);
  const isEdit = Boolean(connection);
  const isHTTPS = form.url.trim().toLowerCase().startsWith("https://");

  React.useEffect(() => {
    if (!open || !Number.isSafeInteger(companyID) || companyID <= 0) {
      setAssets([]);
      return;
    }
    let live = true;
    api
      .assets("", 200, 0, companyID)
      .then((r) => {
        if (live) setAssets(r.assets);
      })
      .catch(() => {
        if (live) setAssets([]);
      });
    return () => {
      live = false;
    };
  }, [open, companyID]);

  const set = <K extends keyof FormState>(key: K, value: FormState[K]) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  const submit = async () => {
    setError("");
    if (!Number.isSafeInteger(companyID) || companyID <= 0) {
      setError(t("Select a company."));
      return;
    }
    if (!form.name.trim() || !form.url.trim()) {
      setError(t("Name and URL are required."));
      return;
    }
    const assetID = Number(form.assetId);
    if (!Number.isSafeInteger(assetID) || assetID <= 0) {
      setError(t("Select an asset."));
      return;
    }
    if (!isEdit && form.password === "") {
      setError(t("A password or auth token is required."));
      return;
    }
    const payload: WebShellConnectionInput = {
      asset_id: assetID,
      transport: form.transport,
      name: form.name.trim(),
      url: form.url.trim(),
      shell_type: form.shellType,
      auth_param: form.authParam.trim() || "pass",
      cmd_param: form.cmdParam.trim() || "cmd",
      encoding: form.encoding,
      target_os: form.targetOS,
      cwd: form.cwd.trim(),
      tls_mode: isHTTPS ? form.tlsMode : "verify",
      tls_fingerprint: isHTTPS ? form.tlsFingerprint.trim() : "",
      allow_unlisted_port: isAdmin ? form.allowUnlistedPort : false,
    };
    if (!isEdit) payload.company_id = companyID;
    if (form.password !== "") payload.secret = { password: form.password };

    setSaving(true);
    try {
      const saved = connection
        ? await api.updateWebShellConnection(connection.id, payload)
        : await api.createWebShellConnection(payload);
      toast.success(isEdit ? t("Connection updated; probe it again.") : t("Connection created."));
      onSaved(saved);
      onOpenChange(false);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{isEdit ? t("Edit WebShell connection") : t("New WebShell connection")}</DialogTitle>
          <DialogDescription>
            {t("The secret is write-only. Changing URL, asset or transport invalidates the current session.")}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="grid gap-1.5">
            <Label>{t("Company")}</Label>
            <Select value={form.companyId} onValueChange={(v) => set("companyId", v)} disabled={isEdit}>
              <SelectTrigger>
                <SelectValue placeholder={t("Select a company")} />
              </SelectTrigger>
              <SelectContent>
                {companies.map((company) => (
                  <SelectItem key={company.id} value={String(company.id)}>
                    {company.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Asset")}</Label>
            <Select value={form.assetId} onValueChange={(v) => set("assetId", v)}>
              <SelectTrigger>
                <SelectValue placeholder={t("Select an asset")} />
              </SelectTrigger>
              <SelectContent>
                {assets.map((asset) => (
                  <SelectItem key={asset.id} value={String(asset.id)}>
                    {asset.domain || asset.ip || asset.url || `#${asset.id}`}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Name")}</Label>
            <Input value={form.name} onChange={(e) => set("name", e.target.value)} placeholder="web-prod-01" />
          </div>
          <div className="grid gap-1.5">
            <Label>{t("URL")}</Label>
            <Input value={form.url} onChange={(e) => set("url", e.target.value)} placeholder="https://host/shell.php" />
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Shell type")}</Label>
            <Select value={form.shellType} onValueChange={(v) => set("shellType", v)}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="php">PHP</SelectItem>
                <SelectItem value="aspx">ASPX</SelectItem>
                <SelectItem value="jsp">JSP</SelectItem>
                <SelectItem value="custom">Custom</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Transport")}</Label>
            <Select value={form.transport} onValueChange={(v) => set("transport", v)} disabled={!isAdmin}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="direct">{t("Direct")}</SelectItem>
                <SelectItem value="task_egress">{t("Task egress")}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Password / token")}</Label>
            <Input
              type="password"
              autoComplete="new-password"
              value={form.password}
              onChange={(e) => set("password", e.target.value)}
              placeholder={connection?.secret_set ? t("Configured (leave empty to keep)") : ""}
            />
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Encoding")}</Label>
            <Select value={form.encoding} onValueChange={(v) => set("encoding", v)}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="utf-8">UTF-8</SelectItem>
                <SelectItem value="gbk">GBK</SelectItem>
                <SelectItem value="latin-1">Latin-1</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Target OS")}</Label>
            <Select value={form.targetOS} onValueChange={(v) => set("targetOS", v)}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="linux">Linux</SelectItem>
                <SelectItem value="windows">Windows</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label>{t("TLS")}</Label>
            <Select value={form.tlsMode} onValueChange={(v) => set("tlsMode", v)} disabled={!isHTTPS}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="verify">verify</SelectItem>
                <SelectItem value="pinned">pinned</SelectItem>
                <SelectItem value="insecure" disabled={!isAdmin}>
                  insecure
                </SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5 sm:col-span-2">
            <Label>{t("TLS fingerprint")}</Label>
            <Input
              value={form.tlsFingerprint}
              onChange={(e) => set("tlsFingerprint", e.target.value)}
              disabled={!isHTTPS || form.tlsMode !== "pinned"}
              placeholder="sha256:…"
            />
          </div>
          <div className="grid gap-1.5 sm:col-span-2">
            <Label>{t("Working directory")}</Label>
            <Input value={form.cwd} onChange={(e) => set("cwd", e.target.value)} placeholder="/var/www" />
          </div>
          {isAdmin && (
            <div className="flex items-center justify-between gap-3 rounded-md border p-2.5 sm:col-span-2">
              <div>
                <p className="font-medium text-sm">{t("Allow unlisted port")}</p>
                <p className="text-muted-foreground text-xs">
                  {t("Only enable when the asset record does not contain the WebShell port.")}
                </p>
              </div>
              <Switch checked={form.allowUnlistedPort} onCheckedChange={(v) => set("allowUnlistedPort", v)} />
            </div>
          )}
          {!isHTTPS && form.url.trim() !== "" && (
            <p className="rounded-md border border-amber-500/30 bg-amber-500/10 p-2 text-amber-600 text-xs sm:col-span-2 dark:text-amber-400">
              {t("HTTP is not encrypted: the password will be sent in plain text.")}
            </p>
          )}
        </div>
        {error && (
          <p className="rounded-md border border-red-500/30 bg-red-500/10 p-2 text-red-600 text-sm dark:text-red-400">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={saving}>
            {saving ? t("Saving…") : t("Save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
