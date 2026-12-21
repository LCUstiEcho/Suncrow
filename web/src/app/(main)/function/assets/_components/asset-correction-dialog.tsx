"use client";

import * as React from "react";

import { Loader2Icon } from "lucide-react";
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
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { AssetPlane } from "@/lib/types";

import { planeText } from "./asset-plane-i18n";

type FieldKind = "text" | "textarea" | "list" | "number" | "bool";
type CorrectionField = { key: string; label: string; kind: FieldKind };

// Only fields accepted by assetplane.NormalizeAndValidateItem are listed here;
// the server whitelist remains the security boundary.
const CORRECTION_FIELDS: Record<string, CorrectionField[]> = {
  "external:root_domain": [{ key: "icp", label: planeText("ICP 备案号", "ICP record"), kind: "text" }],
  "external:ip": [{ key: "bound_domains", label: planeText("绑定域名", "Bound domains"), kind: "list" }],
  "external:subdomain": [
    { key: "icp", label: planeText("ICP 备案号", "ICP record"), kind: "text" },
    { key: "record_type", label: planeText("记录类型", "Record type"), kind: "text" },
    { key: "record_value", label: planeText("记录值", "Record value"), kind: "list" },
  ],
  "external:app": [
    { key: "app_name", label: planeText("应用名称", "App name"), kind: "text" },
    { key: "bundle_id", label: "Bundle ID", kind: "text" },
    { key: "category", label: planeText("分类", "Category"), kind: "text" },
    { key: "description", label: planeText("描述", "Description"), kind: "textarea" },
    { key: "app_icp", label: planeText("应用备案号", "App ICP record"), kind: "text" },
  ],
  "external:service": [
    { key: "page_title", label: planeText("页面标题", "Page title"), kind: "text" },
    { key: "status_code", label: planeText("HTTP 状态码", "HTTP status"), kind: "number" },
    { key: "content_length", label: planeText("内容长度", "Content length"), kind: "number" },
    { key: "technologies", label: planeText("技术栈", "Technologies"), kind: "list" },
    { key: "product", label: planeText("产品", "Product"), kind: "text" },
    { key: "version", label: planeText("版本", "Version"), kind: "text" },
    { key: "cpe", label: "CPE", kind: "list" },
    { key: "favicon_mmh3", label: "Favicon MMH3", kind: "text" },
    { key: "favicon_url", label: "Favicon URL", kind: "text" },
  ],
  "external:endpoint": [
    { key: "url", label: "URL", kind: "text" },
    { key: "method", label: planeText("请求方法", "Method"), kind: "text" },
    { key: "ip", label: "IP", kind: "text" },
    { key: "domain", label: planeText("域名", "Domain"), kind: "text" },
  ],
  "intranet:host": [
    { key: "hostname", label: planeText("主机名", "Hostname"), kind: "text" },
    { key: "fqdn", label: "FQDN", kind: "text" },
    { key: "ip_addresses", label: planeText("IP 地址", "IP addresses"), kind: "list" },
    { key: "mac_addresses", label: planeText("MAC 地址", "MAC addresses"), kind: "list" },
    { key: "operating_system", label: planeText("操作系统", "Operating system"), kind: "text" },
    { key: "join_state", label: planeText("加域状态", "Join state"), kind: "text" },
    { key: "workgroup_name", label: planeText("工作组", "Workgroup"), kind: "text" },
    { key: "critical_roles", label: planeText("关键角色", "Critical roles"), kind: "list" },
    { key: "roles", label: planeText("角色", "Roles"), kind: "list" },
  ],
  "intranet:ad_domain": [
    { key: "fqdn", label: "FQDN", kind: "text" },
    { key: "netbios", label: "NetBIOS", kind: "text" },
    { key: "domain_sid", label: "Domain SID", kind: "text" },
    { key: "forest_root_domain", label: planeText("林根域", "Forest root domain"), kind: "text" },
    { key: "trust_partner", label: planeText("信任伙伴", "Trust partner"), kind: "text" },
    { key: "trust_direction", label: planeText("信任方向", "Trust direction"), kind: "text" },
    { key: "trust_type", label: planeText("信任类型", "Trust type"), kind: "text" },
    { key: "is_trust", label: planeText("是否为信任域", "Is trust"), kind: "bool" },
  ],
  "intranet:identity": [
    { key: "identity_source", label: planeText("身份来源", "Identity source"), kind: "text" },
    { key: "username", label: planeText("用户名", "Username"), kind: "text" },
    { key: "upn", label: "UPN", kind: "text" },
    { key: "display_name", label: planeText("显示名称", "Display name"), kind: "text" },
    { key: "subtype", label: planeText("子类型", "Subtype"), kind: "text" },
    { key: "account_enabled", label: planeText("账号启用", "Account enabled"), kind: "bool" },
    { key: "is_admin", label: planeText("管理员", "Administrator"), kind: "bool" },
    { key: "roles", label: planeText("角色", "Roles"), kind: "list" },
    { key: "group_names", label: planeText("所属组", "Groups"), kind: "list" },
  ],
  "intranet:service": [
    { key: "service_name", label: planeText("服务名称", "Service name"), kind: "text" },
    { key: "product", label: planeText("产品", "Product"), kind: "text" },
    { key: "version", label: planeText("版本", "Version"), kind: "text" },
    { key: "banner", label: "Banner", kind: "textarea" },
    { key: "cpe", label: "CPE", kind: "list" },
    { key: "protocol", label: planeText("协议", "Protocol"), kind: "text" },
    { key: "sub_type", label: planeText("子类型", "Subtype"), kind: "text" },
    { key: "auth_method", label: planeText("认证方式", "Auth method"), kind: "text" },
  ],
  "intranet:app": [
    { key: "name", label: planeText("应用名称", "App name"), kind: "text" },
    { key: "url", label: "URL", kind: "text" },
    { key: "sub_type", label: planeText("子类型", "Subtype"), kind: "text" },
    { key: "tech_stack", label: planeText("技术栈", "Tech stack"), kind: "list" },
    { key: "technologies", label: planeText("技术栈", "Technologies"), kind: "list" },
    { key: "favicon_hash", label: "Favicon hash", kind: "text" },
    { key: "category", label: planeText("分类", "Category"), kind: "text" },
    { key: "description", label: planeText("描述", "Description"), kind: "textarea" },
    { key: "auth_method", label: planeText("认证方式", "Auth method"), kind: "text" },
    { key: "banner", label: "Banner", kind: "textarea" },
  ],
  "intranet:endpoint": [
    { key: "url", label: "URL", kind: "text" },
    { key: "path", label: "Path", kind: "text" },
    { key: "method", label: planeText("请求方法", "Method"), kind: "text" },
    { key: "status_code", label: planeText("状态码", "Status code"), kind: "number" },
    { key: "content_type", label: "Content-Type", kind: "text" },
    { key: "auth_method", label: planeText("认证方式", "Auth method"), kind: "text" },
  ],
  "cloud:aad_tenant": [
    { key: "display_name", label: planeText("显示名称", "Display name"), kind: "text" },
    { key: "verified_domains", label: planeText("验证域名", "Verified domains"), kind: "list" },
    { key: "cloud_environment", label: planeText("云环境", "Cloud environment"), kind: "text" },
    { key: "service_provider", label: planeText("服务提供商", "Service provider"), kind: "text" },
  ],
  "cloud:identity_principal": [
    { key: "identity_kind", label: planeText("身份类型", "Identity kind"), kind: "text" },
    { key: "origin", label: planeText("来源", "Origin"), kind: "text" },
    { key: "upn", label: "UPN", kind: "text" },
    { key: "display_name", label: planeText("显示名称", "Display name"), kind: "text" },
    { key: "account_enabled", label: planeText("账号启用", "Account enabled"), kind: "bool" },
    { key: "roles", label: planeText("角色", "Roles"), kind: "list" },
    { key: "groups", label: planeText("所属组", "Groups"), kind: "list" },
    { key: "pim_state", label: "PIM", kind: "text" },
    { key: "external_access", label: planeText("外部访问", "External access"), kind: "text" },
  ],
  "cloud:app_sp": [
    { key: "display_name", label: planeText("显示名称", "Display name"), kind: "text" },
    { key: "home_tenant_id", label: planeText("主租户 ID", "Home tenant ID"), kind: "text" },
    { key: "app_sub_type", label: planeText("应用子类型", "App subtype"), kind: "text" },
    { key: "publisher", label: planeText("发布者", "Publisher"), kind: "text" },
    { key: "owners", label: planeText("所有者", "Owners"), kind: "list" },
    { key: "permissions_summary", label: planeText("权限摘要", "Permissions summary"), kind: "textarea" },
    { key: "consent_state", label: planeText("同意状态", "Consent state"), kind: "text" },
    { key: "external_tenant_count", label: planeText("外部租户数", "External tenant count"), kind: "number" },
    { key: "credential_status", label: planeText("凭据状态", "Credential status"), kind: "text" },
    { key: "credential_expires_at", label: planeText("凭据到期时间", "Credential expiry"), kind: "text" },
    { key: "redirect_uris", label: planeText("重定向 URI", "Redirect URIs"), kind: "list" },
  ],
  "cloud:device": [
    { key: "display_name", label: planeText("显示名称", "Display name"), kind: "text" },
    { key: "join_type", label: planeText("加入类型", "Join type"), kind: "text" },
    { key: "management_state", label: planeText("管理状态", "Management state"), kind: "text" },
    { key: "compliance_state", label: planeText("合规状态", "Compliance state"), kind: "text" },
    { key: "owner_display", label: planeText("所有者", "Owner"), kind: "text" },
    { key: "hostname", label: planeText("主机名", "Hostname"), kind: "text" },
    { key: "ip_addresses", label: planeText("IP 地址", "IP addresses"), kind: "list" },
  ],
};

function initialText(kind: FieldKind, value: unknown): string {
  if (value == null) return "";
  if (kind === "list") {
    if (Array.isArray(value)) {
      return value
        .map((item) => (typeof item === "string" ? item : typeof item === "number" ? String(item) : ""))
        .filter(Boolean)
        .join(", ");
    }
    return typeof value === "string" ? value : "";
  }
  if (kind === "bool") {
    if (typeof value === "boolean") return value ? "true" : "false";
    if (value === "true" || value === "1" || value === 1) return "true";
    if (value === "false" || value === "0" || value === 0) return "false";
    return "";
  }
  if (typeof value === "object") return "";
  return String(value);
}

function parseList(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((item) => item.trim())
    .filter(Boolean);
}

export function AssetCorrectionDialog({
  open,
  onOpenChange,
  plane,
  ownerScope,
  refId,
  kind,
  name,
  initial,
  onCorrected,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  plane: AssetPlane;
  ownerScope: string;
  refId: number | null;
  kind: string;
  name: string;
  initial: Record<string, unknown>;
  onCorrected: () => void;
}) {
  const fields = React.useMemo(() => CORRECTION_FIELDS[`${plane}:${kind}`] ?? [], [plane, kind]);
  const [values, setValues] = React.useState<Record<string, string>>({});
  const [reason, setReason] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  // biome-ignore lint/correctness/useExhaustiveDependencies: reopen or target change re-seeds the form.
  React.useEffect(() => {
    if (!open) return;
    const next: Record<string, string> = {};
    for (const field of fields) {
      next[field.key] = initialText(field.kind, initial[field.key]);
    }
    setValues(next);
    setReason("");
  }, [open, refId, kind, plane]);

  const submit = async () => {
    if (saving || refId == null) return;
    const trimmedReason = reason.trim();
    if (!trimmedReason) {
      toast.error(planeText("请填写修正原因。", "Please provide a correction reason."));
      return;
    }
    const payload: Record<string, unknown> = {};
    for (const field of fields) {
      const raw = values[field.key] ?? "";
      const original = initialText(field.kind, initial[field.key]);
      if (raw === original) continue;
      if (field.kind === "list") {
        payload[field.key] = parseList(raw);
      } else if (field.kind === "bool") {
        if (raw === "true" || raw === "false") payload[field.key] = raw === "true";
      } else if (field.kind === "number") {
        const trimmed = raw.trim();
        if (!trimmed) continue;
        const parsed = Number(trimmed);
        if (!Number.isFinite(parsed)) {
          toast.error(planeText(`${field.label} 必须是数字。`, `${field.label} must be a number.`));
          return;
        }
        payload[field.key] = parsed;
      } else {
        payload[field.key] = raw;
      }
    }
    if (Object.keys(payload).length === 0) {
      toast.error(planeText("没有需要提交的字段变更。", "No field changes to submit."));
      return;
    }
    setSaving(true);
    try {
      await api.correctAssetPlaneItem(plane, ownerScope, refId, { fields: payload, reason: trimmedReason });
      toast.success(planeText("人工修正已提交", "Correction submitted"));
      onOpenChange(false);
      onCorrected();
    } catch (error) {
      toast.error(planeText("人工修正失败：", "Correction failed: ") + String((error as Error)?.message ?? error));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{planeText("人工修正", "Manual correction")}</DialogTitle>
          <DialogDescription>
            {planeText(
              `仅提交白名单内的可修正字段，修正原因必填并写入审计。目标：${name || `#${refId ?? ""}`}`,
              `Only whitelisted fields are submitted; the reason is required and audited. Target: ${name || `#${refId ?? ""}`}`,
            )}
          </DialogDescription>
        </DialogHeader>
        {fields.length === 0 ? (
          <p className="rounded-lg border border-dashed px-3 py-4 text-muted-foreground text-xs">
            {planeText("当前资产类型没有可人工修正的字段。", "This asset type has no correctable fields.")}
          </p>
        ) : (
          <div className="max-h-[55vh] space-y-3 overflow-y-auto pr-1">
            {fields.map((field) => {
              const fieldId = `asset-correction-${field.key}`;
              return (
                <div key={field.key} className="block space-y-1">
                  <label htmlFor={fieldId} className="text-muted-foreground text-xs">
                    {field.label}
                  </label>
                  {field.kind === "textarea" ? (
                    <Textarea
                      id={fieldId}
                      value={values[field.key] ?? ""}
                      onChange={(event) => setValues((current) => ({ ...current, [field.key]: event.target.value }))}
                      rows={3}
                      className="text-sm"
                    />
                  ) : field.kind === "bool" ? (
                    <Select
                      value={values[field.key] || "unset"}
                      onValueChange={(value) =>
                        setValues((current) => ({ ...current, [field.key]: value === "unset" ? "" : value }))
                      }
                    >
                      <SelectTrigger id={fieldId} className="h-9 w-full text-sm">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent position="popper">
                        <SelectGroup>
                          <SelectItem value="unset">{planeText("未设置", "Unset")}</SelectItem>
                          <SelectItem value="true">{planeText("是", "Yes")}</SelectItem>
                          <SelectItem value="false">{planeText("否", "No")}</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  ) : (
                    <Input
                      id={fieldId}
                      value={values[field.key] ?? ""}
                      inputMode={field.kind === "number" ? "numeric" : undefined}
                      placeholder={field.kind === "list" ? planeText("多个值用逗号分隔", "Comma separated") : undefined}
                      onChange={(event) => setValues((current) => ({ ...current, [field.key]: event.target.value }))}
                      className="h-9 text-sm"
                    />
                  )}
                </div>
              );
            })}
            <div className="block space-y-1">
              <span className="text-muted-foreground text-xs">
                {planeText("修正原因（必填）", "Correction reason (required)")}
              </span>
              <Textarea
                aria-label={planeText("修正原因（必填）", "Correction reason (required)")}
                value={reason}
                onChange={(event) => setReason(event.target.value)}
                rows={2}
                maxLength={500}
                placeholder={planeText(
                  "例如：根据现场核对修正主机名",
                  "e.g. hostname corrected after on-site verification",
                )}
                className="text-sm"
              />
            </div>
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={saving} onClick={() => onOpenChange(false)}>
            {planeText("取消", "Cancel")}
          </Button>
          <Button disabled={saving || fields.length === 0 || refId == null} onClick={() => void submit()}>
            {saving && <Loader2Icon className="size-3.5 animate-spin" />}
            {saving ? planeText("提交中…", "Submitting…") : planeText("提交修正", "Submit correction")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
