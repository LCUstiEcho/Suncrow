"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  ArrowRightIcon,
  BoxesIcon,
  Building2Icon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CircleAlertIcon,
  Clock3Icon,
  CloudIcon,
  DatabaseIcon,
  DownloadIcon,
  EyeIcon,
  EyeOffIcon,
  FileJsonIcon,
  FileSpreadsheetIcon,
  GitMergeIcon,
  LoaderCircleIcon,
  NetworkIcon,
  PlugZapIcon,
  RefreshCwIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  TablePropertiesIcon,
  TagIcon,
  TriangleAlertIcon,
  UserRoundPlusIcon,
  WaypointsIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { AssetDslSearch } from "@/components/asset-dsl-search";
import { RefreshButton } from "@/components/refresh-button";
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
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useQueryState } from "@/hooks/use-query-state";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { updateQuery } from "@/lib/navigation";
import type {
  AssetBatchResult,
  AssetFieldProvenance,
  AssetFieldProvenanceClaim,
  AssetLinks,
  AssetOwnerScope,
  AssetPlaneCapability,
  AssetPlaneDetail,
  AssetPlaneFacetGroup,
  AssetPlaneItem,
  AssetPlaneKind,
  AssetPlaneList,
  AssetPlaneOverview,
  AssetPlaneRelation,
  AssetSavedView,
  Company,
} from "@/lib/types";
import { cn } from "@/lib/utils";
import { useAuth } from "@/providers/auth-provider";

import { ArtifactImage } from "./artifact-image";
import { AssetArchiveDialog, type AssetArchiveDialogTarget } from "./asset-archive-dialog";
import { AssetColumnConfigMenu, resolveVisibleColumnKeys } from "./asset-column-config-menu";
import { AssetCorrectionDialog } from "./asset-correction-dialog";
import { AssetLinksPanel } from "./asset-links-panel";
import { AssetListToolbar } from "./asset-list-toolbar";
import { planeText } from "./asset-plane-i18n";
import {
  buildPlaneSummaryCards,
  capabilityLabel,
  capabilityStateMeta,
  isCapabilitySettled,
  joinStateLabel,
  type PlaneSummaryCard,
  planeHasConfiguredSource,
  planeTypeCountReady,
  planeTypeIcon,
  planeTypeLabel,
  planeTypes,
  sourceLabel,
  statusTone,
} from "./asset-plane-shared";
import { AssetPlaneSourcesManager } from "./asset-plane-sources-manager";
import { relationKindLabel } from "./asset-relation-labels";
import { AssetRiskIntelSection } from "./asset-risk-intel";
import {
  ALL_ASSET_SORT_KEYS,
  type AssetSortKey,
  AssetSortSelect,
  defaultSortOrder,
  PLANE_SORT_KEYS,
} from "./asset-sort-select";
import { type AssetViewQuery, AssetViewsMenu } from "./asset-views-menu";

type FilterState = {
  joinState?: string;
  domain?: string;
  facetA?: string;
  facetB?: string;
  source?: string;
  tag?: string;
  missing?: boolean;
  operatingSystem?: string;
  workgroupName?: string;
  hostname?: string;
  fqdn?: string;
  missingFields?: string;
  ip?: string;
  tenantId?: string;
  serviceProvider?: string;
  cloudEnvironment?: string;
  syncStatus?: string;
  freshness?: string;
  relationKind?: string;
  hasRelation?: boolean;
};

function queryText(value: string | undefined): string | null {
  const trimmed = value?.trim();
  return trimmed ? trimmed : null;
}

function queryMissing(value: boolean | undefined): "1" | "0" | null {
  if (value === undefined) return null;
  return value ? "1" : "0";
}

function parseMissingQuery(value: string | null): boolean | undefined {
  if (value === "1") return true;
  if (value === "0") return false;
  return undefined;
}

function parseBooleanQuery(value: string | null): boolean | undefined {
  if (value === "true" || value === "1") return true;
  if (value === "false" || value === "0") return false;
  return undefined;
}

function queryBoolean(value: boolean | undefined): "true" | "false" | null {
  if (value === undefined) return null;
  return value ? "true" : "false";
}

const PAGE_SIZES = [25, 50, 100];
const PLANE_EXPORT_MAX_ROWS = 200000;
const PLANE_XLSX_MAX_ROWS = 100000;
const SYNC_STATUS_FILTER_OPTIONS = [
  { value: "all", label: planeText("全部", "Any"), dot: "bg-muted-foreground/35" },
  { value: "ready", label: planeText("正常", "Ready"), dot: "bg-emerald-500" },
  { value: "syncing", label: planeText("同步中", "Syncing"), dot: "bg-sky-500" },
  { value: "stale", label: planeText("已过期", "Stale"), dot: "bg-amber-500" },
  { value: "error", label: planeText("异常", "Error"), dot: "bg-rose-500" },
  {
    value: "configured_not_synced",
    label: planeText("待同步", "Not synced"),
    dot: "bg-amber-500",
  },
  { value: "deleted", label: planeText("已删除", "Deleted"), dot: "bg-muted-foreground/45" },
] as const;
const PLANE_EXPORT_FORMATS = [
  { value: "xlsx", label: "Excel", icon: TablePropertiesIcon, tone: "text-blue-600", meta: ".xlsx" },
  { value: "csv", label: "CSV", icon: FileSpreadsheetIcon, tone: "text-emerald-600", meta: ".csv" },
  { value: "json", label: "JSON", icon: FileJsonIcon, tone: "text-sky-600", meta: ".json" },
] as const;

const FACET_LABEL_ZH: Record<string, string> = {
  "Join state": "加域状态",
  "Domain / workgroup": "AD域 / 工作组",
  "Verified domain": "验证域名",
  Source: "数据来源",
  Completeness: "补全状态",
  "Identity source": "身份来源",
  "Identity subtype": "身份子类型",
  Subtype: "子类型",
  Method: "请求方法",
  "Sync state": "同步状态",
  Origin: "来源",
  "App subtype": "应用子类型",
  "Join type": "加入类型",
  "Identity kind": "身份类型",
  "Consent state": "同意状态",
  "Management state": "管理状态",
  Protocol: "协议",
  "Auth method": "认证方式",
  Tags: "标签",
};

const FIELD_LABELS: Record<string, string> = {
  host_key: "主机标识 / Host key",
  hostname: "主机名 / Hostname",
  fqdn: "FQDN",
  ip_addresses: "IP 地址",
  mac_addresses: "MAC 地址",
  operating_system: "操作系统",
  join_state: "加域状态",
  workgroup_name: "工作组",
  critical_roles: "关键角色",
  domain_key: "域标识",
  domain_sid: "域 SID",
  netbios: "NetBIOS",
  forest_root_domain: "所属林根域",
  identity_key: "身份标识",
  identity_source: "身份来源",
  object_guid: "Object GUID",
  sid: "SID",
  username: "用户名",
  upn: "UPN",
  display_name: "显示名称",
  subtype: "子类型",
  account_enabled: "账号启用",
  is_admin: "管理员",
  roles: "角色 / 组",
  group_names: "所属组",
  service_key: "服务标识",
  sub_type: "细分类型",
  transport: "传输协议",
  port: "端口",
  protocol: "协议",
  service_name: "服务名称",
  product: "产品",
  version: "版本",
  banner: "Banner",
  auth_method: "认证方式",
  app_key: "应用标识",
  name: "名称",
  url: "URL",
  tech_stack: "技术栈",
  endpoint_key: "接口标识",
  path: "路径",
  method: "请求方法",
  tenant_id: "租户 ID",
  verified_domains: "验证域名",
  cloud_environment: "云环境",
  service_provider: "服务提供方",
  sync_status: "同步状态",
  object_id: "对象 ID",
  identity_kind: "身份类型",
  origin: "来源",
  on_prem_immutable_id: "本地不可变 ID",
  on_prem_sid: "本地 SID",
  pim_state: "PIM 状态",
  external_access: "外部访问",
  app_id: "App ID",
  registration_object_id: "应用注册对象 ID",
  service_principal_id: "Service Principal ID",
  home_tenant_id: "主租户 ID",
  app_sub_type: "应用子类型",
  publisher: "发布者",
  owners: "所有者",
  consent_state: "同意状态",
  external_tenant_count: "外部租户数",
  credential_status: "凭据状态",
  credential_expires_at: "凭据到期时间",
  redirect_uris: "重定向 URI",
  device_id: "设备 ID",
  join_type: "加入类型",
  management_state: "管理状态",
  compliance_state: "合规状态",
  owner_display: "所有者",
  last_sync_at: "最近同步",
  binding_kind: "绑定类型",
  target_key: "绑定目标",
  confidence: "置信度",
  source_kind: "来源类型",
  source_ref: "来源引用",
  ip_address: "IP 地址",
  mac_address: "MAC 地址",
  valid_from: "生效时间",
  valid_to: "失效时间",
  outside_address: "NAT 外部地址",
  outside_port: "NAT 外部端口",
  inside_address: "NAT 内部地址",
  inside_port: "NAT 内部端口",
  relation_direction: "信任方向",
  relation_role: "信任端点角色",
  stored_direction: "存储的信任方向",
  trust_type: "信任类型",
  trust_attributes: "信任属性",
  relation_state: "关系状态",
  relation_last_seen: "最近确认",
  ad_domain_fqdn: "AD 域",
  entra_tenant_name: "Entra 租户",
  entra_tenant_id: "Entra 租户 ID",
  local_identity_count: "本地身份数",
  local_admin_count: "本地管理员数",
  directory_binding_kinds: "目录绑定类型",
  forest_name: "所属林名称",
  domain_controller_count: "域控数量",
  domain_controllers: "域控列表",
  adcs_authority_count: "ADCS 机构数",
  trust_count: "域信任数量",
  trust_partners: "信任伙伴",
  federation_config_count: "联邦配置数",
  ad_identity_count: "AD 身份数",
  identity_subtype: "身份子类型",
  relation_kinds: "关联类型",
  host_fqdn: "主机 FQDN",
  host_hostname: "主机名",
  network_scope: "网络作用域",
  service_port: "服务端口",
  service_protocol: "服务协议",
  tenant_name: "共享租户名称",
  tenant_verified_domain: "租户验证域名",
  tenant_last_sync_at: "租户最近同步",
  on_prem_synced: "已与 AD 同步",
  external_or_guest: "外部 / 来宾身份",
  permission_grant_count: "权限授权数",
  linked_hosts: "关联主机",
  linked_host_count: "关联主机数",
  linked_ad_domains: "关联 AD 域",
  linked_ad_domain_count: "关联 AD 域数量",
};

function parsePlaneTagInput(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,\n，]+/)) {
    const tag = part.trim();
    if (!tag) continue;
    const key = tag.toLocaleLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(tag);
  }
  return out;
}

function planeBatchFailureDetail(result: AssetBatchResult): string {
  return result.results
    .filter((item) => !item.ok)
    .slice(0, 4)
    .map((item) => {
      const id = item.ref_id ?? item.asset_id;
      return `${id != null ? `#${id} ` : ""}${item.error_code ?? item.error ?? "failed"}`;
    })
    .join(", ");
}

const SKIP_DETAIL_FIELDS = new Set([
  "ref_id",
  "owner_scope_id",
  "created_at",
  "updated_at",
  "first_seen",
  "last_seen",
  "missing_fields",
  "extra",
  "status",
  "network_scope_id",
  "forest_ref_id",
  "host_ref_id",
  "service_ref_id",
  "app_ref_id",
  "ad_domain_ref_id",
  "cloud_tenant_ref_id",
]);

function facetTitle(group: AssetPlaneFacetGroup): string {
  if (group.key === "freshness") return planeText("新鲜度", "Freshness");
  if (group.key === "relation_kind") return planeText("关联类型", "Relation type");
  if (group.key === "completeness") return planeText("补全状态", "Completeness");
  if (group.key === "join_state") return planeText("加域状态", "Join state");
  if (group.key === "tag") return planeText("标签", "Tags");
  const zh = FACET_LABEL_ZH[group.label];
  return zh ? planeText(zh, group.label) : group.label;
}

function facetValueLabel(group: AssetPlaneFacetGroup, value: string): string {
  if (group.key === "relation_kind") return relationKindLabel(value);
  if (group.key === "freshness") {
    if (value === "active") return planeText("活跃", "Active");
    if (value === "aging") return planeText("变旧", "Aging");
    if (value === "stale") return planeText("陈旧", "Stale");
  }
  if (group.key === "join_state") return joinStateLabel(value);
  if (group.key === "completeness") {
    return value === "true" ? planeText("待补全", "Pending fields") : planeText("完整", "Complete");
  }
  if (group.key === "source") return sourceLabel(value);
  if (group.label === "Sync state") return syncStatusLabel(value);
  if (!value) return planeText("未填写", "Empty");
  return value;
}

function syncStatusLabel(value: string): string {
  return SYNC_STATUS_FILTER_OPTIONS.find((option) => option.value !== "all" && option.value === value)?.label ?? value;
}

function fieldLabel(key: string): string {
  return FIELD_LABELS[key] ?? key.replaceAll("_", " ");
}

function isEmptyDisplayValue(value: unknown): boolean {
  if (value == null) return true;
  if (typeof value === "string") return value.trim() === "";
  if (Array.isArray(value)) {
    return value.every((item) => isEmptyDisplayValue(item));
  }
  if (typeof value === "object") {
    return Object.values(value as Record<string, unknown>).every((item) => isEmptyDisplayValue(item));
  }
  return false;
}

function formatFieldValue(value: unknown): string {
  if (isEmptyDisplayValue(value)) return "";
  if (typeof value === "boolean") return value ? planeText("是", "Yes") : planeText("否", "No");
  if (Array.isArray(value)) {
    return value
      .map((item) => formatFieldValue(item))
      .filter(Boolean)
      .join(", ");
  }
  if (typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>)
      .map(([key, item]) => [key, formatFieldValue(item)] as const)
      .filter(([, text]) => Boolean(text));
    if (entries.length === 0) return "";
    return entries.map(([key, text]) => `${fieldLabel(key)}: ${text}`).join(" · ");
  }
  return String(value).trim();
}

function truncateDisplayText(text: string, limit: number): string {
  if (text.length <= limit) return text;
  return `${text.slice(0, Math.max(0, limit - 1)).trimEnd()}…`;
}

function ExpandableText({ text, limit = 220, className }: { text: string; limit?: number; className?: string }) {
  const [expandedText, setExpandedText] = React.useState<string | null>(null);
  const expanded = expandedText === text;
  if (text.length <= limit) {
    return <span className={className}>{text}</span>;
  }
  return (
    <span className={className}>
      {expanded ? text : truncateDisplayText(text, limit)}{" "}
      <button
        type="button"
        className="font-medium text-primary hover:underline"
        onClick={(event) => {
          event.stopPropagation();
          setExpandedText(expanded ? null : text);
        }}
      >
        {expanded ? planeText("收起", "Show less") : planeText("展开", "Show more")}
      </button>
    </span>
  );
}

const STRUCTURED_SKIP_FIELDS = new Set([
  "id",
  "owner_scope_id",
  "domain_ref_id",
  "object_ref_id",
  "trustee_ref_id",
  "cloud_tenant_ref_id",
  "principal_ref_id",
  "app_ref_id",
  "device_ref_id",
  "status",
  "created_at",
  "updated_at",
  "first_seen",
  "last_seen",
  "extra",
]);

function formatStructuredValue(value: unknown): string {
  return formatFieldValue(value);
}

function structuredTitle(row: Record<string, unknown>, keys: string[], index: number): string {
  for (const key of keys) {
    if (STRUCTURED_SKIP_FIELDS.has(key)) continue;
    const text = truncateDisplayText(formatStructuredValue(row[key]), 140);
    if (text) return text;
  }
  for (const [key, value] of Object.entries(row)) {
    if (STRUCTURED_SKIP_FIELDS.has(key)) continue;
    const text = truncateDisplayText(formatStructuredValue(value), 140);
    if (text) return text;
  }
  return planeText(`记录 ${index + 1}`, `Record ${index + 1}`);
}

function StructuredSection({
  title,
  rows,
  titleKeys,
  detailKeys,
}: {
  title: string;
  rows?: Record<string, unknown>[];
  titleKeys: string[];
  detailKeys: string[];
}) {
  const [expandedSignature, setExpandedSignature] = React.useState<string | null>(null);
  const rowSignature = (rows ?? [])
    .slice(0, 3)
    .map((row, index) => structuredTitle(row, titleKeys, index))
    .join("\u001f");
  const expanded = expandedSignature === rowSignature;
  if (!rows || rows.length === 0) return null;
  const visible = expanded ? rows : rows.slice(0, 6);
  return (
    <section>
      <h3 className="mb-2 flex items-center gap-1.5 font-medium text-muted-foreground text-xs">
        {title}
        <span className="font-mono text-[10px] opacity-70">{rows.length}</span>
      </h3>
      <div className="space-y-1.5">
        {visible.map((row, index) => {
          const heading = structuredTitle(row, titleKeys, index);
          const details = detailKeys
            .map((key) => ({ key, text: formatStructuredValue(row[key]) }))
            .filter((entry) => entry.text);
          return (
            <div
              key={`${heading}:${index}`}
              className="rounded-lg border border-border/70 bg-muted/10 px-3 py-2 text-xs"
            >
              <div className="break-words font-medium leading-relaxed">{heading}</div>
              {details.length > 0 && (
                <dl className="mt-1.5 grid gap-x-3 gap-y-1 sm:grid-cols-2">
                  {details.map((entry) => (
                    <div key={entry.key} className="min-w-0">
                      <dt className="text-[10px] text-muted-foreground">{fieldLabel(entry.key)}</dt>
                      <dd className="break-words text-[11px] leading-relaxed">
                        <ExpandableText text={entry.text} />
                      </dd>
                    </div>
                  ))}
                </dl>
              )}
            </div>
          );
        })}
      </div>
      {rows.length > 6 && (
        <Button
          variant="ghost"
          size="sm"
          className="mt-1 h-7 px-2 text-[11px]"
          onClick={() => setExpandedSignature(expanded ? null : rowSignature)}
        >
          {expanded
            ? planeText("收起", "Show less")
            : planeText(`显示全部 ${rows.length} 条`, `Show all ${rows.length}`)}
        </Button>
      )}
    </section>
  );
}

export function AssetPlanePanel({
  plane,
  ownerScope,
  type,
  onTypeChange,
  companies,
}: {
  plane: AssetPlaneKind;
  ownerScope: string;
  type: string;
  onTypeChange: (type: string) => void;
  companies: Company[];
}) {
  const types = React.useMemo(() => planeTypes(plane), [plane]);
  const effectiveType = React.useMemo(
    () =>
      type && type !== "all" && type !== "overview" && types.some((item) => item.key === type) ? type : "overview",
    [type, types],
  );
  const [overview, setOverview] = React.useState<AssetPlaneOverview | null>(null);
  const [overviewLoading, setOverviewLoading] = React.useState(true);
  const [list, setList] = React.useState<AssetPlaneList | null>(null);
  const [listLoading, setListLoading] = React.useState(true);
  const [queryInput, setQueryInput] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [filters, setFilters] = React.useState<FilterState>({});
  const [visibleColumnsByType, setVisibleColumnsByType] = React.useState<Record<string, string[]>>(() =>
    readPlaneColumnPrefs(plane),
  );
  const [urlReadyKey, setUrlReadyKey] = React.useState("");
  const preserveFiltersOnTypeChangeRef = React.useRef<string | null>(null);
  const [page, setPage] = React.useState(0);
  const [pageSize, setPageSize] = React.useState(25);
  const [refreshTick, setRefreshTick] = React.useState(0);
  const [filtersCollapsed, setFiltersCollapsed] = React.useState(false);
  const [filtersOpen, setFiltersOpen] = React.useState(false);
  const [selectedRefId, setSelectedRefId] = React.useState<number | null>(null);
  const [detail, setDetail] = React.useState<AssetPlaneDetail | null>(null);
  const [mergedFromRefId, setMergedFromRefId] = React.useState<number | null>(null);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [fieldProvenance, setFieldProvenance] = React.useState<AssetFieldProvenance | null>(null);
  const [fieldProvenanceLoading, setFieldProvenanceLoading] = React.useState(false);
  const [fieldProvenanceError, setFieldProvenanceError] = React.useState("");
  const [capabilityDialog, setCapabilityDialog] = React.useState<AssetPlaneCapability | null>(null);
  const [sourcesManagerOpen, setSourcesManagerOpen] = React.useState(false);
  const [reassignOpen, setReassignOpen] = React.useState(false);
  const [reassignTarget, setReassignTarget] = React.useState(ownerScope);
  const [reassigning, setReassigning] = React.useState(false);
  const [selectedRefs, setSelectedRefs] = React.useState<Set<number>>(() => new Set());
  const [bulkMutating, setBulkMutating] = React.useState(false);
  const [bulkOwnerOpen, setBulkOwnerOpen] = React.useState(false);
  const [bulkOwnerCompanyId, setBulkOwnerCompanyId] = React.useState("");
  const [bulkTagOpen, setBulkTagOpen] = React.useState(false);
  const [bulkTagMode, setBulkTagMode] = React.useState<"add" | "remove">("add");
  const [bulkTagDraft, setBulkTagDraft] = React.useState("");
  const [exportOpen, setExportOpen] = React.useState(false);
  const [exportFormat, setExportFormat] = React.useState<"csv" | "json" | "xlsx">("xlsx");
  const [exporting, setExporting] = React.useState(false);
  const [links, setLinks] = React.useState<AssetLinks | null>(null);
  const [linksLoading, setLinksLoading] = React.useState(false);
  const [linksError, setLinksError] = React.useState("");
  const [linksIncludeRejected, setLinksIncludeRejected] = React.useState(false);
  const [correctionOpen, setCorrectionOpen] = React.useState(false);
  const requestSeq = React.useRef(0);
  const router = useRouter();
  const { can } = useAuth();
  const canOperate = can("operate");
  const canCorrect = canOperate && ownerScope.startsWith("company:");
  const [urlSort, setUrlSort] = useQueryState("sort", "last_seen", ALL_ASSET_SORT_KEYS);
  const [urlOrder, setUrlOrder] = useQueryState("order", "", ["asc", "desc"]);
  const [urlRef, setUrlRef] = useQueryState("ref", "");
  const [urlArchived, setUrlArchived] = useQueryState("archived", "");
  const archivedOnly = urlArchived === "1";
  const sort = (PLANE_SORT_KEYS.includes(urlSort as AssetSortKey) ? urlSort : "last_seen") as AssetSortKey;
  const order: "asc" | "desc" = urlOrder === "asc" || urlOrder === "desc" ? urlOrder : defaultSortOrder(sort);

  const scopeKeyRef = React.useRef(`${plane}:${ownerScope}`);
  // biome-ignore lint/correctness/useExhaustiveDependencies: plane or owner scope changes reset local view state.
  React.useEffect(() => {
    const key = `${plane}:${ownerScope}`;
    if (scopeKeyRef.current === key) return;
    scopeKeyRef.current = key;
    setQueryInput("");
    setQuery("");
    setFilters({});
    setPage(0);
    setSelectedRefId(null);
    setSelectedRefs(new Set());
    setDetail(null);
    setMergedFromRefId(null);
    setFieldProvenance(null);
    setFieldProvenanceError("");
    setLinks(null);
    setLinksError("");
    setVisibleColumnsByType(readPlaneColumnPrefs(plane));
    setUrlArchived("");
    setUrlRef("");
  }, [plane, ownerScope, setUrlRef]);

  const scopeKey = `${plane}:${ownerScope}`;
  // biome-ignore lint/correctness/useExhaustiveDependencies: the scope key is the hydration trigger.
  React.useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const missingRaw = params.get("missing");
    const nextQuery = params.get("q") ?? "";
    setQueryInput(nextQuery);
    setQuery(nextQuery);
    setFilters({
      joinState: params.get("join_state") || undefined,
      domain: params.get("domain") || undefined,
      facetA: params.get("facet_a") || undefined,
      facetB: params.get("facet_b") || undefined,
      source: params.get("source") || undefined,
      tag: params.get("tag") || undefined,
      missing: parseMissingQuery(missingRaw),
      operatingSystem: params.get("operating_system") || undefined,
      workgroupName: params.get("workgroup_name") || undefined,
      hostname: params.get("hostname") || undefined,
      fqdn: params.get("fqdn") || undefined,
      missingFields: params.get("missing_fields") || undefined,
      ip: params.get("ip") || undefined,
      tenantId: params.get("tenant_id") || undefined,
      serviceProvider: params.get("service_provider") || undefined,
      cloudEnvironment: params.get("cloud_environment") || undefined,
      syncStatus: params.get("sync_status") || undefined,
      freshness: params.get("freshness") || undefined,
      relationKind: params.get("relation_kind") || undefined,
      hasRelation: parseBooleanQuery(params.get("has_relation")),
    });
    setPage(0);
    setUrlReadyKey(scopeKey);
  }, [scopeKey]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: URL updates follow committed filter state.
  React.useEffect(() => {
    if (urlReadyKey !== scopeKey || effectiveType === "overview") return;
    updateQuery(
      {
        q: queryText(query),
        join_state: queryText(filters.joinState),
        domain: queryText(filters.domain),
        facet_a: queryText(filters.facetA),
        facet_b: queryText(filters.facetB),
        source: queryText(filters.source),
        tag: queryText(filters.tag),
        missing: queryMissing(filters.missing),
        operating_system: queryText(filters.operatingSystem),
        workgroup_name: queryText(filters.workgroupName),
        hostname: queryText(filters.hostname),
        fqdn: queryText(filters.fqdn),
        missing_fields: queryText(filters.missingFields),
        ip: queryText(filters.ip),
        tenant_id: queryText(filters.tenantId),
        service_provider: queryText(filters.serviceProvider),
        cloud_environment: queryText(filters.cloudEnvironment),
        sync_status: queryText(filters.syncStatus),
        freshness: queryText(filters.freshness),
        relation_kind: queryText(filters.relationKind),
        has_relation: queryBoolean(filters.hasRelation),
      },
      "replace",
    );
  }, [effectiveType, filters, query, scopeKey, urlReadyKey]);

  React.useEffect(() => {
    try {
      window.localStorage.setItem(PLANE_COLUMN_STORAGE_PREFIX + plane, JSON.stringify(visibleColumnsByType));
    } catch {
      /* storage unavailable: keep the in-memory preference */
    }
  }, [plane, visibleColumnsByType]);

  // Deep links (`?plane=intranet&ref=<ref id>`) open the asset detail sheet.
  React.useEffect(() => {
    if (!urlRef) return;
    const refID = Number(urlRef);
    if (!Number.isFinite(refID) || refID <= 0) return;
    setSelectedRefId((current) => (current === refID ? current : refID));
  }, [urlRef]);

  const openItem = React.useCallback(
    (refID: number) => {
      setMergedFromRefId(null);
      setLinksIncludeRejected(false);
      setSelectedRefId(refID);
      setUrlRef(String(refID));
    },
    [setUrlRef],
  );

  const closeItem = React.useCallback(() => {
    setSelectedRefId(null);
    setDetail(null);
    setMergedFromRefId(null);
    setFieldProvenance(null);
    setFieldProvenanceError("");
    setLinks(null);
    setLinksError("");
    setLinksIncludeRejected(false);
    setUrlRef("");
  }, [setUrlRef]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: sort changes restart pagination.
  React.useEffect(() => {
    setPage(0);
  }, [sort, order]);

  const previousType = React.useRef(effectiveType);
  React.useEffect(() => {
    if (previousType.current !== effectiveType) {
      previousType.current = effectiveType;
      setPage(0);
      setSelectedRefs(new Set());
      if (preserveFiltersOnTypeChangeRef.current === effectiveType) {
        preserveFiltersOnTypeChangeRef.current = null;
      } else {
        setFilters({});
      }
    }
  }, [effectiveType]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: a changed result set invalidates row selection.
  React.useEffect(() => {
    setSelectedRefs(new Set());
  }, [plane, ownerScope, effectiveType, query, filters, sort, order, page, pageSize]);

  React.useEffect(() => {
    const timer = window.setTimeout(() => {
      setQuery(queryInput);
      setPage(0);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [queryInput]);

  const refresh = React.useCallback(() => setRefreshTick((value) => value + 1), []);

  // biome-ignore lint/correctness/useExhaustiveDependencies: refreshTick is an explicit manual reload trigger.
  React.useEffect(() => {
    let cancelled = false;
    setOverviewLoading(true);
    api
      .assetPlaneOverview(plane, ownerScope)
      .then((data) => {
        if (!cancelled) setOverview(data);
      })
      .catch((error) => {
        if (cancelled) return;
        setOverview(null);
        toast.error(
          planeText("加载资源域概览失败：", "Failed to load plane overview: ") +
            String((error as Error)?.message ?? error),
        );
      })
      .finally(() => {
        if (!cancelled) setOverviewLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [plane, ownerScope, refreshTick]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: refreshTick is an explicit manual reload trigger.
  React.useEffect(() => {
    if (effectiveType === "overview") {
      requestSeq.current++;
      setList(null);
      setListLoading(false);
      return;
    }
    const seq = ++requestSeq.current;
    let cancelled = false;
    setListLoading(true);
    api
      .assetPlaneItems(plane, {
        ownerScope,
        type: effectiveType,
        query,
        joinState: filters.joinState,
        domain: filters.domain,
        facetA: filters.facetA,
        facetB: filters.facetB,
        source: filters.source,
        tag: filters.tag,
        missing: filters.missing,
        operatingSystem: filters.operatingSystem,
        workgroupName: filters.workgroupName,
        hostname: filters.hostname,
        fqdn: filters.fqdn,
        missingFields: filters.missingFields,
        ip: filters.ip,
        tenantId: filters.tenantId,
        serviceProvider: filters.serviceProvider,
        cloudEnvironment: filters.cloudEnvironment,
        syncStatus: filters.syncStatus,
        freshness: filters.freshness,
        relationKind: filters.relationKind,
        hasRelation: filters.hasRelation,
        archived: archivedOnly,
        sort,
        order,
        limit: pageSize,
        offset: page * pageSize,
        facets: true,
      })
      .then((data) => {
        if (cancelled || seq !== requestSeq.current) return;
        setList(data);
        if (data.total > 0 && page * pageSize >= data.total) {
          setPage(Math.max(0, Math.ceil(data.total / pageSize) - 1));
        }
      })
      .catch((error) => {
        if (cancelled || seq !== requestSeq.current) return;
        setList(null);
        toast.error(
          planeText("加载资产失败：", "Failed to load assets: ") + String((error as Error)?.message ?? error),
        );
      })
      .finally(() => {
        if (!cancelled && seq === requestSeq.current) setListLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [plane, ownerScope, effectiveType, query, filters, sort, order, page, pageSize, refreshTick, archivedOnly]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: refreshTick is an explicit manual reload trigger.
  React.useEffect(() => {
    if (selectedRefId == null) {
      setDetail(null);
      return;
    }
    let cancelled = false;
    setDetailLoading(true);
    api
      .assetPlaneItem(plane, selectedRefId, ownerScope)
      .then((data) => {
        if (cancelled) return;
        setDetail(data);
        setMergedFromRefId(data.merged_from_ref_id ?? null);
      })
      .catch((error) => {
        if (cancelled) return;
        setSelectedRefId(null);
        setDetail(null);
        setMergedFromRefId(null);
        setUrlRef("");
        toast.error(
          planeText("加载资产详情失败：", "Failed to load asset details: ") +
            String((error as Error)?.message ?? error),
        );
      })
      .finally(() => {
        if (!cancelled) setDetailLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [plane, ownerScope, selectedRefId, refreshTick, setUrlRef]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: refreshTick is an explicit manual reload trigger.
  React.useEffect(() => {
    if (selectedRefId == null) {
      setFieldProvenance(null);
      setFieldProvenanceError("");
      setFieldProvenanceLoading(false);
      return;
    }
    let cancelled = false;
    setFieldProvenanceLoading(true);
    setFieldProvenanceError("");
    api
      .assetPlaneFieldProvenance(plane, selectedRefId, ownerScope)
      .then((data) => {
        if (!cancelled) setFieldProvenance(data);
      })
      .catch((error) => {
        if (cancelled) return;
        setFieldProvenance(null);
        setFieldProvenanceError(String((error as Error)?.message ?? error));
      })
      .finally(() => {
        if (!cancelled) setFieldProvenanceLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [plane, ownerScope, selectedRefId, refreshTick]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: refreshTick is an explicit manual reload trigger.
  React.useEffect(() => {
    if (selectedRefId == null) {
      setLinks(null);
      setLinksError("");
      setLinksIncludeRejected(false);
      return;
    }
    let cancelled = false;
    setLinksLoading(true);
    setLinksError("");
    api
      .assetPlaneLinks(plane, selectedRefId, ownerScope, linksIncludeRejected)
      .then((data) => {
        if (!cancelled) setLinks(data);
      })
      .catch((error) => {
        if (cancelled) return;
        setLinks(null);
        setLinksError(String((error as Error)?.message ?? error));
      })
      .finally(() => {
        if (!cancelled) setLinksLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [plane, ownerScope, selectedRefId, refreshTick, linksIncludeRejected]);

  const openRelation = React.useCallback(
    (relation: AssetPlaneRelation) => {
      if (relation.other_plane === plane) {
        openItem(relation.other_ref_id);
        return;
      }
      if (relation.other_plane === "external") {
        if (relation.other_local_id == null) {
          toast.error(
            planeText("目标资产不存在或不在可见范围内。", "The target asset is unavailable or outside your scope."),
          );
          return;
        }
        closeItem();
        router.push(`/function/assets?plane=external&ref=${relation.other_local_id}`);
        return;
      }
      if (relation.other_plane === "intranet" || relation.other_plane === "cloud") {
        closeItem();
        router.push(`/function/assets?plane=${relation.other_plane}&ref=${relation.other_ref_id}`);
        return;
      }
      toast.error(
        planeText("目标资产不存在或不在可见范围内。", "The target asset is unavailable or outside your scope."),
      );
    },
    [plane, openItem, closeItem, router],
  );

  const counts = overview?.counts ?? {};
  const capabilities = overview?.capabilities ?? [];

  const activeFilterCount = React.useMemo(
    () => Object.values(filters).filter((value) => value !== undefined && value !== "").length,
    [filters],
  );

  const facetGroups = React.useMemo(() => (list?.facets ?? []).filter((group) => group.key !== "kind"), [list?.facets]);

  const toggleFilter = (key: keyof FilterState, value: string) => {
    setPage(0);
    setFilters((current) => {
      if (key === "missing") {
        const next = value === "true";
        return { ...current, missing: current.missing === next ? undefined : next };
      }
      if (key === "hasRelation") {
        const next = value === "true";
        return { ...current, hasRelation: current.hasRelation === next ? undefined : next };
      }
      const currentValue = current[key];
      return { ...current, [key]: currentValue === value ? undefined : value };
    });
  };

  const clearFilters = () => {
    setFilters({});
    setQueryInput("");
    setQuery("");
    setPage(0);
  };

  const openReassign = () => {
    const current = detail
      ? detail.owner_scope.kind === "company" && detail.owner_scope.company_id
        ? `company:${detail.owner_scope.company_id}`
        : detail.owner_scope.kind
      : ownerScope;
    let next = current;
    if (current === "unassigned" || current === "all") {
      const firstCompany = companies[0];
      if (firstCompany) next = `company:${firstCompany.id}`;
      else next = plane === "intranet" ? "" : "unassigned";
    }
    setReassignTarget(next);
    setReassignOpen(true);
  };

  const confirmReassign = async () => {
    if (!detail || reassigning) return;
    const current =
      detail.owner_scope.kind === "company" && detail.owner_scope.company_id
        ? `company:${detail.owner_scope.company_id}`
        : detail.owner_scope.kind;
    if (reassignTarget === current) {
      setReassignOpen(false);
      return;
    }
    setReassigning(true);
    try {
      await api.reassignAssetPlaneOwner(plane, detail.item.ref_id, reassignTarget, ownerScope);
      toast.success(planeText("归属已更新", "Ownership updated"));
      setReassignOpen(false);
      setSelectedRefId(null);
      setDetail(null);
      setFieldProvenance(null);
      setFieldProvenanceError("");
      refresh();
    } catch (error) {
      toast.error(
        planeText("调整归属失败：", "Failed to update ownership: ") + String((error as Error)?.message ?? error),
      );
    } finally {
      setReassigning(false);
    }
  };

  const bulkTags = parsePlaneTagInput(bulkTagDraft);
  const bulkTagTooLong = bulkTags.some((tag) => Array.from(tag).length > 32);

  const applyBatchResult = (result: AssetBatchResult, ids: number[]) => {
    const failedIDs = result.results
      .filter((item) => !item.ok)
      .map((item) => item.ref_id ?? item.asset_id)
      .filter((id): id is number => id != null);
    let nextSelection: number[] = [];
    if (result.failed > 0) nextSelection = failedIDs.length > 0 ? failedIDs : ids;
    setSelectedRefs(new Set(nextSelection));
    if (result.failed === 0) {
      toast.success(planeText(`已完成 ${result.succeeded} 项`, `Completed ${result.succeeded} items`));
    } else if (result.succeeded === 0) {
      toast.error(planeText("批量更新失败", "Bulk update failed"), {
        description: planeBatchFailureDetail(result),
      });
    } else {
      toast.warning(
        planeText(
          `已完成 ${result.succeeded} 项，失败 ${result.failed} 项`,
          `Completed ${result.succeeded}, failed ${result.failed}`,
        ),
        { description: planeBatchFailureDetail(result) },
      );
    }
    const dropped = result.results.reduce((sum, item) => sum + (item.dropped_relations ?? 0), 0);
    if (dropped > 0) {
      toast.message(planeText(`已清理 ${dropped} 条跨归属关系`, `Removed ${dropped} cross-scope relations`));
    }
    if (result.succeeded > 0) refresh();
  };

  const openBulkOwner = () => {
    setBulkOwnerCompanyId("");
    setBulkOwnerOpen(true);
  };

  const submitBulkOwner = async () => {
    const ids = Array.from(selectedRefs);
    const companyID = Number(bulkOwnerCompanyId);
    if (ids.length === 0 || !Number.isFinite(companyID) || companyID <= 0 || bulkMutating) return;
    setBulkMutating(true);
    try {
      const result = await api.batchAssetPlaneOwner(plane, ids, companyID, ownerScope);
      if (result.succeeded > 0 && selectedRefId != null && ids.includes(selectedRefId)) {
        closeItem();
      }
      applyBatchResult(result, ids);
      setBulkOwnerOpen(false);
    } catch (error) {
      toast.error(
        planeText("批量调整归属失败：", "Failed to update ownership: ") + String((error as Error)?.message ?? error),
      );
    } finally {
      setBulkMutating(false);
    }
  };

  const openBulkTags = (mode: "add" | "remove") => {
    setBulkTagMode(mode);
    setBulkTagDraft("");
    setBulkTagOpen(true);
  };

  const submitBulkTags = async () => {
    const ids = Array.from(selectedRefs);
    if (ids.length === 0 || bulkTags.length === 0 || bulkTagTooLong || bulkMutating) return;
    setBulkMutating(true);
    try {
      const add = bulkTagMode === "add" ? bulkTags : [];
      const remove = bulkTagMode === "remove" ? bulkTags : [];
      const result = await api.batchAssetPlaneTags(plane, ids, add, remove, ownerScope);
      applyBatchResult(result, ids);
      setBulkTagOpen(false);
    } catch (error) {
      toast.error(
        planeText("批量更新标签失败：", "Failed to update tags: ") + String((error as Error)?.message ?? error),
      );
    } finally {
      setBulkMutating(false);
    }
  };

  const [archiveTarget, setArchiveTarget] = React.useState<AssetArchiveDialogTarget | null>(null);
  const [archiveReason, setArchiveReason] = React.useState("");
  const [archiveBusy, setArchiveBusy] = React.useState(false);

  const openArchive = (ids: number[], archived: boolean) => {
    if (ids.length === 0) return;
    setArchiveReason("");
    setArchiveTarget({ ids, archived });
  };

  const submitArchive = async () => {
    if (!archiveTarget || archiveBusy) return;
    const { ids, archived } = archiveTarget;
    const reason = archiveReason.trim();
    if (archived && !reason) {
      toast.error(planeText("归档必须填写原因。", "A reason is required to archive."));
      return;
    }
    setArchiveBusy(true);
    try {
      const result = await api.batchArchiveAssetPlaneItems(plane, ids, archived, reason, ownerScope);
      applyBatchResult(result, ids);
      if (result.failed === 0) setArchiveTarget(null);
    } catch (error) {
      toast.error(
        (archived ? planeText("归档失败：", "Archive failed: ") : planeText("恢复失败：", "Restore failed: ")) +
          String((error as Error)?.message ?? error),
      );
    } finally {
      setArchiveBusy(false);
    }
  };

  const currentOwnerLabel = React.useMemo(() => {
    if (overview?.owner_scope?.kind === "unassigned") return planeText("未归属", "Unassigned");
    if (overview?.owner_scope?.kind === "all") return planeText("全部企业", "All companies");
    if (overview?.owner_scope?.company_name) return overview.owner_scope.company_name;
    if (ownerScope.startsWith("company:")) {
      const id = Number(ownerScope.slice("company:".length));
      return companies.find((company) => company.id === id)?.name ?? ownerScope;
    }
    return ownerScope;
  }, [companies, overview?.owner_scope, ownerScope]);

  const ownerLabelForScope = React.useCallback(
    (scope?: AssetOwnerScope) => {
      if (!scope) return currentOwnerLabel;
      if (scope.kind === "unassigned") return planeText("未归属", "Unassigned");
      if (scope.kind === "all") return planeText("全部企业", "All companies");
      if (scope.company_name) return scope.company_name;
      if (scope.company_id) {
        return companies.find((company) => company.id === scope.company_id)?.name ?? `company:${scope.company_id}`;
      }
      return scope.value || currentOwnerLabel;
    },
    [companies, currentOwnerLabel],
  );

  const planeMeta =
    plane === "intranet"
      ? {
          icon: NetworkIcon,
          title: planeText("内网资产", "Intranet assets"),
          description: planeText(
            "主机、AD 域与身份，以及内网可横向访问的服务、应用和接口。",
            "Hosts, AD domains and identities, plus reachable internal services, apps and endpoints.",
          ),
          search: planeText(
            "搜索主机、域名、账号、服务、应用或接口…",
            "Search hosts, domains, accounts, services, apps or endpoints…",
          ),
        }
      : {
          icon: CloudIcon,
          title: planeText("云资产", "Cloud assets"),
          description: planeText(
            "以 Entra ID 云目录为核心：租户、身份主体、应用与服务主体、设备及其权限关系。",
            "Entra ID directory surface: tenants, identities, apps and service principals, devices and permissions.",
          ),
          search: planeText(
            "搜索租户、UPN、应用、App ID、设备或域…",
            "Search tenants, UPNs, apps, App IDs, devices or domains…",
          ),
        };

  const hasActiveSource = planeHasConfiguredSource(plane, overview);
  const summaryCards: PlaneSummaryCard[] = React.useMemo(
    () => buildPlaneSummaryCards(plane, overview),
    [plane, overview],
  );

  const columns = React.useMemo(() => columnsFor(plane, effectiveType), [plane, effectiveType]);
  const visibleColumnKeys = React.useMemo(
    () => resolveVisibleColumnKeys(columns, visibleColumnsByType[effectiveType]),
    [columns, effectiveType, visibleColumnsByType],
  );
  const visibleColumnSet = React.useMemo(() => new Set(visibleColumnKeys), [visibleColumnKeys]);
  const visibleColumns = React.useMemo(
    () => columns.filter((column) => visibleColumnSet.has(column.key)),
    [columns, visibleColumnSet],
  );
  const currentViewQuery = React.useMemo<AssetViewQuery>(() => {
    const out: AssetViewQuery = {
      type: effectiveType,
      sort,
      order,
      visible_columns: visibleColumnKeys,
    };
    if (query.trim()) out.q = query.trim();
    if (filters.joinState) out.join_state = filters.joinState;
    if (filters.domain) out.domain = filters.domain;
    if (filters.facetA) out.facet_a = filters.facetA;
    if (filters.facetB) out.facet_b = filters.facetB;
    if (filters.source) out.source = filters.source;
    if (filters.tag) out.tag = filters.tag;
    if (filters.missing !== undefined) out.missing = filters.missing;
    if (filters.operatingSystem?.trim()) out.operating_system = filters.operatingSystem.trim();
    if (filters.workgroupName?.trim()) out.workgroup_name = filters.workgroupName.trim();
    if (filters.hostname?.trim()) out.hostname = filters.hostname.trim();
    if (filters.fqdn?.trim()) out.fqdn = filters.fqdn.trim();
    if (filters.missingFields?.trim()) out.missing_fields = filters.missingFields.trim();
    if (filters.ip?.trim()) out.ip = filters.ip.trim();
    if (filters.tenantId?.trim()) out.tenant_id = filters.tenantId.trim();
    if (filters.serviceProvider?.trim()) out.service_provider = filters.serviceProvider.trim();
    if (filters.cloudEnvironment?.trim()) out.cloud_environment = filters.cloudEnvironment.trim();
    if (filters.syncStatus) out.sync_status = filters.syncStatus;
    if (filters.freshness) out.freshness = filters.freshness;
    if (filters.relationKind) out.relation_kind = filters.relationKind;
    if (filters.hasRelation !== undefined) out.has_relation = filters.hasRelation;
    return out;
  }, [effectiveType, filters, order, query, sort, visibleColumnKeys]);
  const applySavedView = React.useCallback(
    (view: AssetSavedView) => {
      const payload = view.query_json;
      const text = (key: string) => (typeof payload[key] === "string" ? String(payload[key]) : "");
      const requestedType = text("type");
      const nextType = types.some((item) => item.key === requestedType) ? requestedType : effectiveType;
      let missingValue: boolean | undefined;
      if (payload.missing === true || payload.missing === "true") missingValue = true;
      else if (payload.missing === false || payload.missing === "false") missingValue = false;
      let hasRelationValue: boolean | undefined;
      if (payload.has_relation === true || payload.has_relation === "true") hasRelationValue = true;
      else if (payload.has_relation === false || payload.has_relation === "false") hasRelationValue = false;
      const nextFilters: FilterState = {
        joinState: text("join_state") || undefined,
        domain: text("domain") || undefined,
        facetA: text("facet_a") || undefined,
        facetB: text("facet_b") || undefined,
        source: text("source") || undefined,
        tag: text("tag") || undefined,
        missing: missingValue,
        operatingSystem: text("operating_system") || undefined,
        workgroupName: text("workgroup_name") || undefined,
        hostname: text("hostname") || undefined,
        fqdn: text("fqdn") || undefined,
        missingFields: text("missing_fields") || undefined,
        ip: text("ip") || undefined,
        tenantId: text("tenant_id") || undefined,
        serviceProvider: text("service_provider") || undefined,
        cloudEnvironment: text("cloud_environment") || undefined,
        syncStatus: text("sync_status") || undefined,
        freshness: text("freshness") || undefined,
        relationKind: text("relation_kind") || undefined,
        hasRelation: hasRelationValue,
      };
      const nextQuery = text("q");
      setQueryInput(nextQuery);
      setQuery(nextQuery);
      setFilters(nextFilters);
      setPage(0);
      setSelectedRefs(new Set());
      if (nextType !== effectiveType) {
        preserveFiltersOnTypeChangeRef.current = nextType;
        onTypeChange(nextType === "overview" ? "" : nextType);
      }
      const nextSort = text("sort");
      if (PLANE_SORT_KEYS.includes(nextSort as AssetSortKey)) setUrlSort(nextSort);
      const nextOrder = text("order");
      if (nextOrder === "asc" || nextOrder === "desc") setUrlOrder(nextOrder);
      if (Array.isArray(payload.visible_columns)) {
        const requested = payload.visible_columns.filter((value): value is string => typeof value === "string");
        const options = columnsFor(plane, nextType);
        setVisibleColumnsByType((current) => ({
          ...current,
          [nextType]: resolveVisibleColumnKeys(options, requested),
        }));
      }
      updateQuery(
        {
          q: queryText(nextQuery),
          join_state: queryText(nextFilters.joinState),
          domain: queryText(nextFilters.domain),
          facet_a: queryText(nextFilters.facetA),
          facet_b: queryText(nextFilters.facetB),
          source: queryText(nextFilters.source),
          tag: queryText(nextFilters.tag),
          missing: queryMissing(nextFilters.missing),
          operating_system: queryText(nextFilters.operatingSystem),
          workgroup_name: queryText(nextFilters.workgroupName),
          hostname: queryText(nextFilters.hostname),
          fqdn: queryText(nextFilters.fqdn),
          missing_fields: queryText(nextFilters.missingFields),
          ip: queryText(nextFilters.ip),
          tenant_id: queryText(nextFilters.tenantId),
          service_provider: queryText(nextFilters.serviceProvider),
          cloud_environment: queryText(nextFilters.cloudEnvironment),
          sync_status: queryText(nextFilters.syncStatus),
          freshness: queryText(nextFilters.freshness),
          relation_kind: queryText(nextFilters.relationKind),
          has_relation: queryBoolean(nextFilters.hasRelation),
        },
        "replace",
      );
    },
    [effectiveType, onTypeChange, plane, setUrlOrder, setUrlSort, types],
  );
  const items = list?.items ?? [];
  const total = list?.total ?? 0;
  const lastPage = Math.max(0, Math.ceil(total / pageSize) - 1);
  const firstItem = total === 0 ? 0 : page * pageSize + 1;
  const lastItem = total === 0 ? 0 : Math.min(total, page * pageSize + items.length);
  const pageIds = items.map((item) => item.ref_id);
  const allPageSelected = pageIds.length > 0 && pageIds.every((id) => selectedRefs.has(id));
  const somePageSelected = pageIds.some((id) => selectedRefs.has(id));
  const togglePageSelection = () => {
    setSelectedRefs((current) => {
      const next = new Set(current);
      const remove = pageIds.length > 0 && pageIds.every((id) => current.has(id));
      for (const id of pageIds) {
        if (remove) next.delete(id);
        else next.add(id);
      }
      return next;
    });
  };
  const toggleRefSelection = (refID: number, checked: boolean) => {
    setSelectedRefs((current) => {
      const next = new Set(current);
      if (checked) next.add(refID);
      else next.delete(refID);
      return next;
    });
  };
  const exportLimit = exportFormat === "xlsx" ? PLANE_XLSX_MAX_ROWS : PLANE_EXPORT_MAX_ROWS;
  const exportTruncated = total > exportLimit;
  const exportItems = async () => {
    if (exporting || total === 0) return;
    setExporting(true);
    try {
      const result = await api.assetPlaneExport(plane, {
        format: exportFormat,
        ownerScope,
        type: effectiveType,
        query,
        joinState: filters.joinState,
        domain: filters.domain,
        facetA: filters.facetA,
        facetB: filters.facetB,
        source: filters.source,
        tag: filters.tag,
        missing: filters.missing,
        operatingSystem: filters.operatingSystem,
        workgroupName: filters.workgroupName,
        hostname: filters.hostname,
        fqdn: filters.fqdn,
        missingFields: filters.missingFields,
        ip: filters.ip,
        tenantId: filters.tenantId,
        serviceProvider: filters.serviceProvider,
        cloudEnvironment: filters.cloudEnvironment,
        syncStatus: filters.syncStatus,
        freshness: filters.freshness,
        relationKind: filters.relationKind,
        hasRelation: filters.hasRelation,
        archived: archivedOnly,
        sort,
        order,
      });
      const href = URL.createObjectURL(result.blob);
      const link = document.createElement("a");
      link.href = href;
      link.download = result.filename;
      document.body.appendChild(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(href);
      setExportOpen(false);
      if (result.truncated) {
        toast.warning(planeText("导出已截断", "Export truncated"), {
          description: planeText(
            `仅导出前 ${exportLimit} 条匹配记录`,
            `Only the first ${exportLimit} matching records were exported`,
          ),
        });
      } else {
        toast.success(planeText(`已导出 ${total} 条资产`, `Exported ${total} assets`));
      }
    } catch (error) {
      toast.error(planeText("导出失败：", "Export failed: ") + String((error as Error)?.message ?? error));
    } finally {
      setExporting(false);
    }
  };
  const handleTypeChange = (next: string) => {
    onTypeChange(next === "overview" ? "" : next);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-3">
        <div role="tablist" className="flex flex-wrap items-center gap-1">
          {types.map((item) => {
            const active = effectiveType === item.key;
            const count =
              overview == null ? null : item.key === "overview" ? (counts.total ?? 0) : (counts[item.key] ?? 0);
            const showCount =
              count != null && (item.key === "overview" || count > 0 || planeTypeCountReady(plane, item.key, overview));
            return (
              <button
                key={item.key}
                type="button"
                role="tab"
                aria-selected={active}
                onClick={() => handleTypeChange(item.key)}
                className={cn(
                  "inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition-colors",
                  active
                    ? "border-primary/35 bg-primary/8 text-foreground"
                    : "border-transparent text-muted-foreground hover:bg-muted/50 hover:text-foreground",
                )}
              >
                <item.icon className={cn("size-3.5", active && "text-primary")} />
                <span>{item.label}</span>
                {showCount && (
                  <span
                    className={cn(
                      "rounded px-1.5 py-0.5 text-[10px] tabular-nums",
                      active ? "bg-primary/10 text-primary" : "bg-muted text-muted-foreground",
                    )}
                  >
                    {count}
                  </span>
                )}
              </button>
            );
          })}
        </div>

        {effectiveType === "overview" ? (
          <PlaneOverview
            plane={plane}
            overview={overview}
            overviewLoading={overviewLoading}
            summaryCards={summaryCards}
            ownerLabel={currentOwnerLabel}
            onOpenType={handleTypeChange}
            onInspectCapability={setCapabilityDialog}
            onManageSources={() => setSourcesManagerOpen(true)}
            onRefresh={refresh}
          />
        ) : (
          <>
            <AssetListToolbar
              search={
                <AssetDslSearch
                  query={queryInput}
                  onChange={setQueryInput}
                  loading={listLoading}
                  error=""
                  placeholder={planeMeta.search}
                  dsl={false}
                  showStatus={false}
                />
              }
              count={total}
            >
              <Button
                variant={activeFilterCount > 0 ? "secondary" : "outline"}
                size="sm"
                className="h-8 shrink-0 gap-1.5 xl:hidden"
                onClick={() => setFiltersOpen(true)}
              >
                <SlidersHorizontalIcon className="size-3.5" />
                {planeText("筛选", "Filters")}
                {activeFilterCount > 0 && (
                  <span className="rounded bg-primary/10 px-1.5 text-[10px] text-primary tabular-nums">
                    {activeFilterCount}
                  </span>
                )}
              </Button>
              <AssetSortSelect
                value={sort}
                keys={PLANE_SORT_KEYS}
                onChange={(next) => setUrlSort(next)}
                order={order}
                onOrderChange={(next) => setUrlOrder(next)}
              />
              <AssetViewsMenu
                plane={plane}
                canOperate={canOperate}
                currentQuery={currentViewQuery}
                onApply={applySavedView}
                autoApplyDefault={effectiveType !== "overview" && !query.trim() && activeFilterCount === 0}
              />
              <AssetColumnConfigMenu
                options={columns}
                visibleKeys={visibleColumnKeys}
                onChange={(keys) => setVisibleColumnsByType((current) => ({ ...current, [effectiveType]: keys }))}
              />
              <Button
                variant={archivedOnly ? "secondary" : "outline"}
                size="sm"
                className="h-8 shrink-0"
                onClick={() => {
                  setUrlArchived(archivedOnly ? "" : "1");
                  setSelectedRefs(new Set());
                  setPage(0);
                }}
              >
                <ArchiveIcon className="size-3.5" />
                {archivedOnly
                  ? planeText("返回在用资产", "Back to active assets")
                  : planeText("仅看已归档", "Archived only")}
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="h-8 shrink-0"
                onClick={() => setExportOpen(true)}
                disabled={total === 0}
              >
                <DownloadIcon className="size-3.5" />
                {planeText("导出", "Export")}
              </Button>
              <RefreshButton busy={listLoading || overviewLoading} onClick={refresh} className="size-8" />
            </AssetListToolbar>

            <Sheet open={filtersOpen} onOpenChange={setFiltersOpen}>
              <SheetContent
                side="right"
                showCloseButton={false}
                className="w-[86vw]! max-w-[340px]! gap-0 p-0 sm:w-[340px]!"
              >
                <SheetHeader className="sr-only">
                  <SheetTitle>{planeText("筛选资产", "Filter assets")}</SheetTitle>
                  <SheetDescription>
                    {planeText(
                      "筛选条件仅作用于当前资产类型与企业范围。",
                      "Filters apply to the current asset type and company.",
                    )}
                  </SheetDescription>
                </SheetHeader>
                <PlaneFacetPanel
                  plane={plane}
                  filters={filters}
                  facetGroups={facetGroups}
                  listLoading={listLoading}
                  activeFilterCount={activeFilterCount}
                  onFiltersChange={(next) => {
                    setFilters(next);
                    setPage(0);
                  }}
                  onToggleFacet={toggleFilter}
                  onClear={clearFilters}
                  onClose={() => setFiltersOpen(false)}
                />
              </SheetContent>
            </Sheet>

            {selectedRefs.size > 0 && (
              <div
                role="status"
                aria-live="polite"
                className="flex flex-wrap items-center gap-2 rounded-xl border border-primary/20 bg-primary/[0.045] px-3 py-1.5"
              >
                <Badge variant="secondary" className="h-6 px-2 font-medium tabular-nums">
                  {planeText(`已选择 ${selectedRefs.size} 项`, `${selectedRefs.size} selected`)}
                </Badge>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2 text-muted-foreground text-xs"
                  onClick={() => setSelectedRefs(new Set())}
                >
                  <XIcon className="size-3.5" />
                  {planeText("取消选择", "Clear selection")}
                </Button>
                <div className="ml-auto flex flex-wrap items-center gap-2">
                  {!archivedOnly && (
                    <>
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={!canOperate || bulkMutating || companies.length === 0}
                        onClick={openBulkOwner}
                      >
                        <UserRoundPlusIcon className="size-3.5" />
                        {planeText("调整归属", "Change owner")}
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={!canOperate || bulkMutating}
                        onClick={() => openBulkTags("add")}
                      >
                        <TagIcon className="size-3.5" />
                        {planeText("添加标签", "Add tags")}
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={!canOperate || bulkMutating}
                        onClick={() => openBulkTags("remove")}
                      >
                        <TagIcon className="size-3.5" />
                        {planeText("移除标签", "Remove tags")}
                      </Button>
                    </>
                  )}
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!canOperate || archiveBusy}
                    onClick={() => openArchive(Array.from(selectedRefs), !archivedOnly)}
                  >
                    {archivedOnly ? <ArchiveRestoreIcon className="size-3.5" /> : <ArchiveIcon className="size-3.5" />}
                    {archivedOnly
                      ? planeText("恢复所选", "Restore selected")
                      : planeText("归档所选", "Archive selected")}
                  </Button>
                </div>
              </div>
            )}

            <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-border/70 bg-muted/15 px-3 py-2">
              <span className="mr-1 flex items-center gap-1.5 text-muted-foreground text-xs">
                <DatabaseIcon className="size-3.5" />
                {planeText("数据源", "Sources")}
              </span>
              {capabilities.map((capability) => {
                const meta = capabilityStateMeta(capability.state);
                return (
                  <button
                    key={capability.key}
                    type="button"
                    onClick={() => setCapabilityDialog(capability)}
                    className="inline-flex items-center gap-1.5 rounded-full border border-border/70 bg-background/70 px-2.5 py-1 text-[11px] transition-colors hover:border-foreground/25"
                  >
                    <span className={cn("size-1.5 rounded-full", meta.dot)} />
                    <span>{capabilityLabel(capability.key, capability.label)}</span>
                    <span className={cn("rounded px-1.5 py-0.5 text-[10px]", meta.badge)}>{meta.label}</span>
                  </button>
                );
              })}
              <span className="ml-auto flex items-center gap-2 text-[11px] text-muted-foreground">
                {overview?.missing_count ? (
                  <Badge
                    variant="outline"
                    className="border-amber-500/25 bg-amber-500/8 text-[10px] text-amber-700 dark:text-amber-400"
                  >
                    <TriangleAlertIcon className="size-3" />
                    {planeText("待补全 ", "Pending fields ")}
                    {overview.missing_count}
                  </Badge>
                ) : null}
                <span className="inline-flex items-center gap-1">
                  <WaypointsIcon className="size-3.5" />
                  {currentOwnerLabel}
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  className="h-7 px-2 text-[11px]"
                  onClick={() => setSourcesManagerOpen(true)}
                >
                  <DatabaseIcon className="size-3" />
                  {planeText("管理数据源", "Manage sources")}
                </Button>
              </span>
            </div>

            <div className="flex min-h-0 min-w-0 flex-1 gap-3">
              {filtersCollapsed ? (
                <aside className="hidden w-10 shrink-0 flex-col items-center gap-2 rounded-xl border bg-card py-2 xl:flex">
                  <Button
                    variant="ghost"
                    size="icon"
                    className="size-7 text-muted-foreground"
                    aria-label={planeText("展开筛选", "Expand filters")}
                    onClick={() => setFiltersCollapsed(false)}
                  >
                    <EyeOffIcon className="size-3.5" />
                  </Button>
                  <span className="font-medium text-[10px] text-muted-foreground uppercase tracking-widest [writing-mode:vertical-rl]">
                    {planeText("筛选", "Filters")}
                  </span>
                  {activeFilterCount > 0 && (
                    <Badge variant="secondary" className="h-5 px-1 text-[10px] tabular-nums">
                      {activeFilterCount}
                    </Badge>
                  )}
                </aside>
              ) : (
                <aside className="hidden w-[264px] shrink-0 flex-col overflow-hidden rounded-xl border bg-card xl:flex">
                  <PlaneFacetPanel
                    plane={plane}
                    filters={filters}
                    facetGroups={facetGroups}
                    listLoading={listLoading}
                    activeFilterCount={activeFilterCount}
                    onFiltersChange={(next) => {
                      setFilters(next);
                      setPage(0);
                    }}
                    onToggleFacet={toggleFilter}
                    onClear={clearFilters}
                    onCollapse={() => setFiltersCollapsed(true)}
                  />
                </aside>
              )}

              <Card className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden py-0">
                <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                  {items.length === 0 ? (
                    <>
                      <Table className="min-w-[1040px]" containerClassName="scrollbar-soft shrink-0 overflow-x-auto">
                        <PlaneTableHeader columns={visibleColumns} />
                      </Table>
                      <div className="scrollbar-soft min-h-0 flex-1 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
                        {listLoading && !list ? (
                          <div className="space-y-2 p-3">
                            {Array.from({ length: 8 }).map((_, index) => (
                              <Skeleton key={index} className="h-11 w-full rounded-lg" />
                            ))}
                          </div>
                        ) : (
                          <EmptyPlaneState
                            plane={plane}
                            hasActiveSource={hasActiveSource}
                            hasQuery={Boolean(query.trim())}
                            activeFilterCount={activeFilterCount}
                            capabilities={capabilities}
                            onClear={clearFilters}
                            onInspectCapability={() => setCapabilityDialog(capabilities[0] ?? null)}
                            onManageSources={() => setSourcesManagerOpen(true)}
                          />
                        )}
                      </div>
                    </>
                  ) : (
                    <div className="scrollbar-soft min-h-0 flex-1 overflow-auto [&>[data-slot=table-container]]:overflow-visible">
                      <Table className="min-w-[1040px]">
                        <PlaneTableHeader
                          columns={visibleColumns}
                          allSelected={allPageSelected}
                          someSelected={somePageSelected}
                          onToggleAll={togglePageSelection}
                        />
                        <TableBody>
                          {items.map((item) => (
                            <TableRow
                              key={item.ref_id}
                              tabIndex={0}
                              onClick={() => openItem(item.ref_id)}
                              onKeyDown={(event) => {
                                if (event.key === "Enter" || event.key === " ") {
                                  event.preventDefault();
                                  openItem(item.ref_id);
                                }
                              }}
                              className={cn(
                                "group h-14 cursor-pointer focus-visible:bg-muted/50 focus-visible:outline-none",
                                selectedRefs.has(item.ref_id) && "bg-primary/[0.045]",
                              )}
                            >
                              <TableCell
                                className="w-9 pr-0"
                                onClick={(event) => event.stopPropagation()}
                                onKeyDown={(event) => event.stopPropagation()}
                              >
                                <Checkbox
                                  checked={selectedRefs.has(item.ref_id)}
                                  onCheckedChange={(checked) => toggleRefSelection(item.ref_id, checked === true)}
                                  aria-label={planeText(`选择 ${item.name}`, `Select ${item.name}`)}
                                />
                              </TableCell>
                              {visibleColumns.map((column) => (
                                <TableCell key={column.key} className={column.className}>
                                  <PlaneTableCell
                                    plane={plane}
                                    column={column.key}
                                    item={item}
                                    ownerScope={ownerScope}
                                  />
                                </TableCell>
                              ))}
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </div>
                  )}
                </div>

                {total > 0 && (
                  <div className="flex shrink-0 items-center gap-2 border-t px-3 py-1.5 text-muted-foreground text-xs">
                    <span className="tabular-nums">
                      {firstItem}–{lastItem} / {total}
                    </span>
                    <div className="ml-auto flex items-center gap-2">
                      <Select
                        value={String(pageSize)}
                        onValueChange={(value) => {
                          setPageSize(Number(value));
                          setPage(0);
                        }}
                      >
                        <SelectTrigger
                          size="sm"
                          className="h-7 w-24 text-xs"
                          aria-label={planeText("每页数量", "Page size")}
                        >
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent position="popper">
                          <SelectGroup>
                            {PAGE_SIZES.map((size) => (
                              <SelectItem key={size} value={String(size)}>
                                {planeText(`${size} 条/页`, `${size} / page`)}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      {lastPage > 0 && (
                        <>
                          <Button
                            variant="outline"
                            size="icon"
                            className="size-7"
                            disabled={page <= 0 || listLoading}
                            onClick={() => setPage((value) => Math.max(0, value - 1))}
                            aria-label={planeText("上一页", "Previous page")}
                          >
                            <ChevronLeftIcon />
                          </Button>
                          <span className="tabular-nums">
                            {page + 1} / {lastPage + 1}
                          </span>
                          <Button
                            variant="outline"
                            size="icon"
                            className="size-7"
                            disabled={page >= lastPage || listLoading}
                            onClick={() => setPage((value) => Math.min(lastPage, value + 1))}
                            aria-label={planeText("下一页", "Next page")}
                          >
                            <ChevronRightIcon />
                          </Button>
                        </>
                      )}
                    </div>
                  </div>
                )}
              </Card>
            </div>
          </>
        )}
      </div>

      <Dialog
        open={bulkOwnerOpen}
        onOpenChange={(open) => {
          if (!bulkMutating) setBulkOwnerOpen(open);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
                <UserRoundPlusIcon className="size-4" />
              </span>
              {planeText("调整归属", "Change owner")}
            </DialogTitle>
            <DialogDescription>
              {planeText(
                `调整所选的 ${selectedRefs.size} 个资产的归属`,
                `Change the owner of ${selectedRefs.size} selected assets`,
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-4 py-1">
            <div className="grid gap-2">
              <span className="text-muted-foreground text-xs">{planeText("目标企业", "Target company")}</span>
              {companies.length === 0 ? (
                <p className="rounded-lg border border-dashed px-3 py-2.5 text-muted-foreground text-xs">
                  {planeText("还没有可归属的企业。", "No companies exist yet.")}
                </p>
              ) : (
                <Select value={bulkOwnerCompanyId} onValueChange={setBulkOwnerCompanyId} disabled={bulkMutating}>
                  <SelectTrigger className="w-full text-xs">
                    <SelectValue placeholder={planeText("选择企业", "Select a company")} />
                  </SelectTrigger>
                  <SelectContent position="popper">
                    <SelectGroup>
                      {companies.map((company) => (
                        <SelectItem key={company.id} value={String(company.id)}>
                          {company.name}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              )}
            </div>
            <p className="text-muted-foreground text-xs leading-relaxed">
              {planeText(
                "资产移动到新归属时，跨归属的关联关系会被自动清理并记录到审计日志。",
                "Cross-scope relations are removed and recorded in the audit log when assets move.",
              )}
            </p>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setBulkOwnerOpen(false)} disabled={bulkMutating}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button
              onClick={() => void submitBulkOwner()}
              disabled={bulkMutating || selectedRefs.size === 0 || !bulkOwnerCompanyId}
            >
              {bulkMutating ? <LoaderCircleIcon className="size-4 animate-spin" /> : null}
              {bulkMutating ? planeText("处理中…", "Updating…") : planeText("应用", "Apply")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={bulkTagOpen}
        onOpenChange={(open) => {
          if (!bulkMutating) setBulkTagOpen(open);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
                <TagIcon className="size-4" />
              </span>
              {bulkTagMode === "add" ? planeText("添加标签", "Add tags") : planeText("移除标签", "Remove tags")}
            </DialogTitle>
            <DialogDescription>
              {planeText("多个标签用逗号或换行分隔。", "Separate multiple tags with commas or new lines.")}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-2 py-1">
            <Input
              autoFocus
              value={bulkTagDraft}
              onChange={(event) => setBulkTagDraft(event.target.value)}
              placeholder={planeText("输入标签，多个用逗号分隔", "Enter tags, separated by commas")}
              disabled={bulkMutating}
            />
            <p className="text-muted-foreground text-xs">
              {planeText(
                "每个资产最多 20 个标签，每个标签最长 32 个字符；已有标签保持不变。",
                "Up to 20 tags per asset, each up to 32 characters; existing tags are kept.",
              )}
            </p>
            {bulkTagTooLong ? (
              <p className="text-destructive text-xs">
                {planeText("每个标签最长 32 个字符", "Each tag can be up to 32 characters")}
              </p>
            ) : null}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setBulkTagOpen(false)} disabled={bulkMutating}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button
              onClick={() => void submitBulkTags()}
              disabled={bulkMutating || selectedRefs.size === 0 || bulkTags.length === 0 || bulkTagTooLong}
            >
              {bulkMutating ? <LoaderCircleIcon className="size-4 animate-spin" /> : null}
              {bulkMutating ? planeText("处理中…", "Updating…") : planeText("应用", "Apply")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={exportOpen}
        onOpenChange={(open) => {
          if (!exporting) setExportOpen(open);
        }}
      >
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
                <DownloadIcon className="size-4" />
              </span>
              {planeText("导出资产", "Export assets")}
            </DialogTitle>
            <DialogDescription>
              {planeText(
                "导出当前类型、搜索和筛选条件下的全部匹配资产，而不是仅导出当前页。",
                "Export every matching asset for the current type, search, and filters, not just this page.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-5 py-1">
            <div className="grid gap-2">
              <span className="text-muted-foreground text-xs">{planeText("导出格式", "Export format")}</span>
              <div className="grid grid-cols-3 gap-2">
                {PLANE_EXPORT_FORMATS.map((item) => (
                  <button
                    key={item.value}
                    type="button"
                    onClick={() => setExportFormat(item.value)}
                    className={cn(
                      "rounded-xl border p-3 text-left transition-colors",
                      exportFormat === item.value
                        ? "border-primary/45 bg-primary/[0.06] shadow-sm"
                        : "border-border/70 bg-background/40 hover:border-border hover:bg-muted/30",
                    )}
                  >
                    <span className="flex items-center justify-between gap-2">
                      <span className="flex min-w-0 items-center gap-1.5 font-medium text-sm">
                        <item.icon className={cn("size-4 shrink-0", item.tone)} />
                        <span className="truncate">{item.label}</span>
                      </span>
                      <span
                        className={cn(
                          "size-3.5 shrink-0 rounded-full border",
                          exportFormat === item.value ? "border-primary bg-primary" : "border-border",
                        )}
                      />
                    </span>
                    <span className="mt-1.5 block font-mono text-[10px] text-muted-foreground">{item.meta}</span>
                  </button>
                ))}
              </div>
            </div>
            <div className="text-muted-foreground text-xs leading-relaxed">
              {planeText(
                `当前视图共 ${total} 条记录。CSV / JSON 最多导出 ${PLANE_EXPORT_MAX_ROWS} 条，Excel 最多导出 ${PLANE_XLSX_MAX_ROWS} 条。`,
                `The current view has ${total} records. CSV / JSON export up to ${PLANE_EXPORT_MAX_ROWS}; Excel exports up to ${PLANE_XLSX_MAX_ROWS}.`,
              )}
            </div>
            {exportTruncated ? (
              <div className="flex items-start gap-2.5 rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-3 py-2.5 text-amber-800 text-xs dark:text-amber-300">
                <TriangleAlertIcon className="mt-0.5 size-4 shrink-0" />
                <p className="leading-relaxed">
                  {planeText(
                    `结果超过上限，只会导出前 ${exportLimit} 条匹配记录。`,
                    `The result exceeds the limit; only the first ${exportLimit} matching records will be exported.`,
                  )}
                </p>
              </div>
            ) : null}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setExportOpen(false)} disabled={exporting}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button onClick={() => void exportItems()} disabled={exporting || total === 0}>
              {exporting ? <LoaderCircleIcon className="size-4 animate-spin" /> : <DownloadIcon className="size-4" />}
              {exporting ? planeText("导出中…", "Exporting…") : planeText(`导出 ${total} 条`, `Export ${total}`)}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Sheet
        open={selectedRefId != null}
        onOpenChange={(open) => {
          if (!open) {
            closeItem();
          }
        }}
      >
        <SheetContent className="w-full sm:max-w-xl">
          <SheetHeader className="border-b px-5 py-4">
            <div className="flex min-w-0 items-center gap-2 pr-8">
              <Badge variant="outline" className={cn("shrink-0", detail && statusTone(detail.item.status))}>
                {detail ? planeTypeLabel(plane, detail.item.kind) : planeText("详情", "Details")}
              </Badge>
              <SheetTitle className="truncate text-base">
                {detail?.item.name ?? (detailLoading ? planeText("加载中…", "Loading…") : "")}
              </SheetTitle>
              {detail?.item.archived_at ? (
                <Badge variant="outline" className="h-5 shrink-0 px-1.5 font-normal text-[10px] text-muted-foreground">
                  {planeText("已归档", "Archived")}
                </Badge>
              ) : null}
              {detail && canOperate ? (
                <Button
                  variant="outline"
                  size="sm"
                  className="ml-auto h-7 shrink-0 px-2 text-[11px]"
                  onClick={() => openArchive([detail.item.ref_id], !detail.item.archived_at)}
                >
                  {detail.item.archived_at ? (
                    <ArchiveRestoreIcon className="size-3.5" />
                  ) : (
                    <ArchiveIcon className="size-3.5" />
                  )}
                  {detail.item.archived_at ? planeText("恢复", "Restore") : planeText("归档", "Archive")}
                </Button>
              ) : null}
            </div>
            <SheetDescription className="truncate">
              {detail?.item.secondary || detail?.item.summary || planeMeta.description}
            </SheetDescription>
          </SheetHeader>
          <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-5 pb-5">
            {mergedFromRefId != null && detail && mergedFromRefId !== detail.item.ref_id && (
              <div className="mt-4 flex items-start gap-2 rounded-lg border border-sky-500/25 bg-sky-500/[0.06] px-3 py-2 text-[11px] text-sky-700 dark:text-sky-400">
                <GitMergeIcon className="mt-0.5 size-3.5 shrink-0" />
                <span className="min-w-0 flex-1">
                  {planeText(
                    `资产 #${mergedFromRefId} 已合并到 #${detail.item.ref_id}，当前展示最终资产。`,
                    `Asset #${mergedFromRefId} was merged into #${detail.item.ref_id}; showing the final asset.`,
                  )}
                </span>
                <Button
                  size="sm"
                  variant="ghost"
                  className="h-6 shrink-0 px-2 text-[11px]"
                  onClick={() => openItem(detail.item.ref_id)}
                >
                  {planeText("打开最终资产", "Open final asset")}
                </Button>
              </div>
            )}
            {detailLoading && !detail ? (
              <div className="space-y-3 pt-4">
                <Skeleton className="h-16 w-full rounded-lg" />
                <Skeleton className="h-32 w-full rounded-lg" />
              </div>
            ) : detail ? (
              <DetailBody
                detail={detail}
                ownerLabel={ownerLabelForScope(detail.owner_scope)}
                onReassign={openReassign}
                canReassign={
                  plane === "intranet" ? companies.length > 0 : Boolean(companies.length) || ownerScope !== "unassigned"
                }
                ownerScope={ownerScope}
                links={links}
                linksLoading={linksLoading}
                linksError={linksError}
                canReviewRelations={canOperate}
                linksIncludeRejected={linksIncludeRejected}
                onLinksIncludeRejectedChange={setLinksIncludeRejected}
                onRelationsChanged={refresh}
                fieldProvenance={fieldProvenance}
                fieldProvenanceLoading={fieldProvenanceLoading}
                fieldProvenanceError={fieldProvenanceError}
                onReloadFieldProvenance={refresh}
                onOpenFinding={(id) => {
                  closeItem();
                  router.push(`/function/findings/detail?id=${id}`);
                }}
                onOpenTask={(id) => {
                  closeItem();
                  router.push(`/function/tasks/detail?id=${id}`);
                }}
                onOpenRelation={openRelation}
                canCorrect={canCorrect}
                onCorrect={() => setCorrectionOpen(true)}
              />
            ) : null}
          </div>
        </SheetContent>
      </Sheet>

      <AssetCorrectionDialog
        open={correctionOpen && detail != null}
        onOpenChange={setCorrectionOpen}
        plane={plane}
        ownerScope={ownerScope}
        refId={detail?.item.ref_id ?? null}
        kind={detail?.item.kind ?? ""}
        name={detail?.item.name ?? ""}
        initial={(detail?.fields ?? {}) as Record<string, unknown>}
        onCorrected={() => {
          setCorrectionOpen(false);
          refresh();
        }}
      />

      <AssetArchiveDialog
        target={archiveTarget}
        reason={archiveReason}
        busy={archiveBusy}
        onReasonChange={setArchiveReason}
        onOpenChange={(open) => {
          if (!open && !archiveBusy) setArchiveTarget(null);
        }}
        onConfirm={() => void submitArchive()}
      />

      <Dialog open={reassignOpen} onOpenChange={(open) => !reassigning && setReassignOpen(open)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{planeText("调整资产归属", "Change asset ownership")}</DialogTitle>
            <DialogDescription>
              {planeText(
                "重新归属会保留对象 ID 与统一引用，并写入审计记录。如果目标企业已存在同一对象，会拒绝覆盖并提示冲突。",
                "Reassigning keeps the object ID and shared reference and writes an audit record. If the target already contains the same object, the move is refused instead of overwriting it.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="rounded-lg border bg-muted/20 px-3 py-2 text-sm">
              <span className="text-muted-foreground">{planeText("当前归属：", "Current owner: ")}</span>
              <span className="font-medium">{ownerLabelForScope(detail?.owner_scope)}</span>
            </div>
            <div className="space-y-1.5">
              <span className="text-muted-foreground text-xs">{planeText("目标归属", "Target owner")}</span>
              <Select value={reassignTarget} onValueChange={setReassignTarget}>
                <SelectTrigger className="w-full text-xs">
                  <SelectValue placeholder={planeText("选择归属", "Select owner")} />
                </SelectTrigger>
                <SelectContent position="popper">
                  <SelectGroup>
                    {plane !== "intranet" && (
                      <SelectItem value="unassigned">{planeText("未归属", "Unassigned")}</SelectItem>
                    )}
                    {companies.map((company) => (
                      <SelectItem key={company.id} value={`company:${company.id}`}>
                        {company.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
            {companies.length === 0 && (
              <p className="text-amber-600 text-xs dark:text-amber-400">
                {planeText("还没有可归属的企业，请先创建企业。", "No companies exist yet. Create a company first.")}
              </p>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" disabled={reassigning} onClick={() => setReassignOpen(false)}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button
              disabled={
                reassigning ||
                !reassignTarget ||
                reassignTarget === ownerScope ||
                (plane === "intranet" && !reassignTarget.startsWith("company:")) ||
                (ownerScope === "unassigned" && reassignTarget === "unassigned")
              }
              onClick={() => void confirmReassign()}
            >
              {reassigning ? planeText("处理中…", "Updating…") : planeText("确认调整", "Update owner")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(capabilityDialog)} onOpenChange={(open) => !open && setCapabilityDialog(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <PlugZapIcon className="size-4 text-primary" />
              {capabilityDialog ? capabilityLabel(capabilityDialog.key, capabilityDialog.label) : ""}
            </DialogTitle>
            <DialogDescription>
              {capabilityDialog && capabilityStateMeta(capabilityDialog.state).label}
            </DialogDescription>
          </DialogHeader>
          {capabilityDialog ? (
            <div className="space-y-3 text-sm">
              <div className="flex items-center justify-between gap-2 rounded-lg border bg-muted/20 px-3 py-2">
                <span className="text-muted-foreground">{planeText("能力状态", "Capability state")}</span>
                <Badge variant="outline" className={cn(capabilityStateMeta(capabilityDialog.state).badge)}>
                  {capabilityStateMeta(capabilityDialog.state).label}
                </Badge>
              </div>
              {capabilityDialog.source_name && (
                <div className="flex items-center justify-between gap-2 rounded-lg border bg-muted/20 px-3 py-2">
                  <span className="text-muted-foreground">{planeText("数据源", "Source")}</span>
                  <span className="truncate font-medium">{capabilityDialog.source_name}</span>
                </div>
              )}
              <div className="flex items-center justify-between gap-2 rounded-lg border bg-muted/20 px-3 py-2">
                <span className="text-muted-foreground">{planeText("最近成功", "Last success")}</span>
                <span className="tabular-nums">
                  {formatShortDateTime(capabilityDialog.last_success_at, {
                    seconds: false,
                    empty: planeText("尚未同步", "Never synced"),
                  })}
                </span>
              </div>
              {capabilityDialog.last_error && (
                <div className="rounded-lg border border-rose-500/25 bg-rose-500/8 px-3 py-2 text-rose-700 text-xs dark:text-rose-400">
                  {capabilityDialog.last_error}
                </div>
              )}
              {capabilityDialog.detail && Object.keys(capabilityDialog.detail).length > 0 && (
                <div className="space-y-2">
                  <h3 className="font-medium text-muted-foreground text-xs">
                    {planeText("采集摘要", "Collection summary")}
                  </h3>
                  <dl className="grid gap-2 sm:grid-cols-2">
                    {Object.entries(capabilityDialog.detail)
                      .filter(([, value]) => value != null)
                      .map(([key, value]) => {
                        const text = formatFieldValue(value);
                        if (!text) return null;
                        return (
                          <div
                            key={key}
                            className={cn(
                              "rounded-lg border border-border/70 bg-muted/15 px-3 py-2",
                              text.length > 48 && "sm:col-span-2",
                            )}
                          >
                            <dt className="text-[10px] text-muted-foreground uppercase tracking-wide">
                              {fieldLabel(key)}
                            </dt>
                            <dd className="mt-0.5 break-words text-xs leading-relaxed">
                              <ExpandableText text={text} limit={240} />
                            </dd>
                          </div>
                        );
                      })}
                  </dl>
                </div>
              )}
              {capabilityDialog.state === "not_configured" && (
                <p className="rounded-lg border border-dashed bg-muted/15 px-3 py-2.5 text-muted-foreground text-xs leading-relaxed">
                  {plane === "intranet"
                    ? planeText(
                        "内网扫描或 AD 目录连接器尚未配置。目录采集由后台连接器在受控环境中完成，浏览器不会直接连接 LDAP；连接器接入后，这里会反映同步状态、快照过期与错误摘要。",
                        "Neither internal scanning nor the AD directory connector is configured yet. Directory collection runs in the backend connector; the browser never talks to LDAP directly.",
                      )
                    : planeText(
                        "Entra / Microsoft Graph 连接器尚未配置。配置后由后台按权限采集租户、身份、应用和设备快照，浏览器不会直接访问 Microsoft Graph。",
                        "The Entra / Microsoft Graph connector is not configured yet. Once configured, the backend collects snapshots with scoped permissions; the browser never calls Graph directly.",
                      )}
                </p>
              )}
            </div>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setCapabilityDialog(null)}>
              {planeText("关闭", "Close")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AssetPlaneSourcesManager
        open={sourcesManagerOpen}
        onOpenChange={setSourcesManagerOpen}
        plane={plane}
        ownerScope={ownerScope}
        ownerLabel={currentOwnerLabel}
        companies={companies}
        onChanged={refresh}
      />
    </div>
  );
}

function PlaneOverview({
  plane,
  overview,
  overviewLoading,
  summaryCards,
  ownerLabel,
  onOpenType,
  onInspectCapability,
  onManageSources,
  onRefresh,
}: {
  plane: AssetPlaneKind;
  overview: AssetPlaneOverview | null;
  overviewLoading: boolean;
  summaryCards: PlaneSummaryCard[];
  ownerLabel: string;
  onOpenType: (type: string) => void;
  onInspectCapability: (capability: AssetPlaneCapability | null) => void;
  onManageSources: () => void;
  onRefresh: () => void;
}) {
  const types = React.useMemo(() => planeTypes(plane).filter((item) => item.key !== "overview"), [plane]);

  if (!overview) {
    return (
      <div className="scrollbar-soft min-h-0 flex-1 space-y-3 overflow-y-auto pb-2">
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
          {summaryCards.map((card) => (
            <SummaryCard
              key={card.key}
              card={card}
              loading={overviewLoading}
              onClick={() => onOpenType(card.nextType)}
            />
          ))}
        </div>
        <Card className="flex min-h-56 items-center justify-center">
          <div className="flex flex-col items-center gap-2 text-muted-foreground text-sm">
            <RefreshCwIcon className={cn("size-5", overviewLoading && "animate-spin")} />
            {overviewLoading
              ? planeText("加载总览…", "Loading overview…")
              : planeText("暂无总览数据", "No overview data.")}
          </div>
        </Card>
      </div>
    );
  }

  const counts = overview.counts ?? {};
  const capabilities = overview.capabilities ?? [];
  const total = counts.total ?? 0;

  return (
    <div className="scrollbar-soft min-h-0 flex-1 space-y-3 overflow-y-auto pb-2">
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        {summaryCards.map((card) => (
          <SummaryCard key={card.key} card={card} loading={false} onClick={() => onOpenType(card.nextType)} />
        ))}
      </div>

      <div className="grid gap-3 xl:grid-cols-[1.3fr_1fr]">
        <Card className="gap-0 py-0">
          <CardHeader className="border-b px-4 py-3">
            <div className="flex items-center justify-between gap-3">
              <CardTitle className="flex items-center gap-2 text-sm">
                <BoxesIcon className="size-4 text-sky-500" />
                {planeText("资产类型分布", "Asset type distribution")}
              </CardTitle>
              <span className="text-muted-foreground text-xs tabular-nums">
                {planeText(`共 ${total} 项`, `${total} items`)}
              </span>
            </div>
          </CardHeader>
          <CardContent className="space-y-1 p-2">
            {types.map((item) => {
              const count = counts[item.key] ?? 0;
              const pct = total > 0 ? Math.round((count / total) * 100) : 0;
              const ready = count > 0 || planeTypeCountReady(plane, item.key, overview);
              return (
                <button
                  key={item.key}
                  type="button"
                  onClick={() => onOpenType(item.key)}
                  className="group flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left transition-colors hover:bg-muted/55"
                >
                  <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted/60 text-muted-foreground">
                    <item.icon className="size-4" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="flex items-center justify-between gap-2">
                      <span className="font-medium text-xs">{item.label}</span>
                      <span className="text-muted-foreground text-xs tabular-nums">
                        {ready ? `${count} · ${pct}%` : planeText("未采集", "Not collected")}
                      </span>
                    </span>
                    <span className="mt-1.5 block h-1.5 overflow-hidden rounded-full bg-muted">
                      <span
                        className="block h-full rounded-full bg-sky-500/70 transition-[width]"
                        style={{ width: `${Math.max(count > 0 ? 2 : 0, pct)}%` }}
                      />
                    </span>
                  </span>
                  <ArrowRightIcon className="size-3.5 shrink-0 text-muted-foreground/50 transition-transform group-hover:translate-x-0.5 group-hover:text-foreground" />
                </button>
              );
            })}
          </CardContent>
        </Card>

        <div className="flex flex-col gap-3">
          <Card className="gap-0 py-0">
            <CardHeader className="border-b px-4 py-3">
              <div className="flex items-center justify-between gap-3">
                <CardTitle className="flex items-center gap-2 text-sm">
                  <PlugZapIcon className="size-4 text-violet-500" />
                  {planeText("采集能力", "Collection capabilities")}
                </CardTitle>
                <Button variant="outline" size="sm" className="h-7 px-2 text-[11px]" onClick={onManageSources}>
                  <DatabaseIcon className="size-3" />
                  {planeText("管理数据源", "Manage sources")}
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-1 p-2">
              {capabilities.length === 0 ? (
                <p className="px-2 py-8 text-center text-muted-foreground text-xs">
                  {planeText("暂无采集能力信息", "No capability information yet")}
                </p>
              ) : (
                capabilities.map((capability) => {
                  const meta = capabilityStateMeta(capability.state);
                  const lastSuccess = capability.last_success_at
                    ? formatShortDateTime(capability.last_success_at, { seconds: false, empty: "" })
                    : "";
                  const secondary = [capability.source_name, lastSuccess].filter(Boolean).join(" · ");
                  return (
                    <button
                      key={capability.key}
                      type="button"
                      onClick={() => onInspectCapability(capability)}
                      className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left transition-colors hover:bg-muted/55"
                    >
                      <span className={cn("size-2 shrink-0 rounded-full", meta.dot)} />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate font-medium text-xs">
                          {capabilityLabel(capability.key, capability.label)}
                        </span>
                        <span className="block truncate text-[11px] text-muted-foreground">
                          {secondary ||
                            planeText("点击查看能力状态与采集摘要", "Open capability status and collection summary")}
                        </span>
                      </span>
                      <span className={cn("shrink-0 rounded px-1.5 py-0.5 text-[10px]", meta.badge)}>{meta.label}</span>
                    </button>
                  );
                })
              )}
            </CardContent>
          </Card>

          <Card className="gap-0 py-0">
            <CardContent className="flex flex-wrap items-center justify-between gap-2 p-3">
              <div className="flex min-w-0 items-center gap-2 text-xs">
                <WaypointsIcon className="size-3.5 shrink-0 text-muted-foreground" />
                <span className="text-muted-foreground">{planeText("当前归属", "Owner scope")}</span>
                <span className="truncate font-medium">{ownerLabel}</span>
              </div>
              <div className="flex items-center gap-2">
                {overview.missing_count > 0 && (
                  <Badge
                    variant="outline"
                    className="border-amber-500/25 bg-amber-500/8 text-[10px] text-amber-700 dark:text-amber-400"
                  >
                    <TriangleAlertIcon className="size-3" />
                    {planeText("待补全 ", "Pending fields ")}
                    {overview.missing_count}
                  </Badge>
                )}
                <Button variant="outline" size="sm" className="h-8" onClick={onRefresh}>
                  <RefreshCwIcon className={cn("size-3.5", overviewLoading && "animate-spin")} />
                  {planeText("刷新", "Refresh")}
                </Button>
              </div>
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  );
}

function SummaryCard({ card, loading, onClick }: { card: PlaneSummaryCard; loading: boolean; onClick: () => void }) {
  const Icon = card.icon;
  if (loading) {
    return <Skeleton className="h-[104px] rounded-xl" />;
  }
  const pending = !isCapabilitySettled(card.capabilityState) && card.value === 0;
  const pendingLabel = capabilityStateMeta(card.capabilityState).label;
  return (
    <button
      type="button"
      onClick={onClick}
      className="group flex min-h-[104px] items-center gap-3 rounded-xl bg-card p-4 text-left ring-1 ring-foreground/10 transition-colors hover:bg-muted/25 hover:ring-foreground/20 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
    >
      <span className={cn("grid size-9 shrink-0 place-items-center rounded-lg ring-1 ring-inset", card.tone)}>
        <Icon className="size-4" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex items-center justify-between gap-2">
          <span className="truncate font-medium text-[11px] text-muted-foreground">{card.label}</span>
          <ArrowRightIcon className="size-3.5 shrink-0 text-muted-foreground/50 transition-transform group-hover:translate-x-0.5 group-hover:text-foreground" />
        </span>
        {pending ? (
          <span className="mt-1 block font-semibold text-base text-muted-foreground">{pendingLabel}</span>
        ) : (
          <span className="mt-1 block font-semibold text-2xl tabular-nums leading-none">{card.value}</span>
        )}
        <span className="mt-2 block truncate text-[11px] text-muted-foreground">
          {pending ? planeText("连接或同步数据源后采集", "Connect or sync a source to collect") : card.detail}
        </span>
      </span>
    </button>
  );
}

function EmptyPlaneState({
  plane,
  hasActiveSource,
  hasQuery,
  activeFilterCount,
  capabilities,
  onClear,
  onInspectCapability,
  onManageSources,
}: {
  plane: AssetPlaneKind;
  hasActiveSource: boolean;
  hasQuery: boolean;
  activeFilterCount: number;
  capabilities: AssetPlaneCapability[];
  onClear: () => void;
  onInspectCapability: () => void;
  onManageSources: () => void;
}) {
  if (!hasActiveSource && !hasQuery && activeFilterCount === 0) {
    return (
      <div className="flex h-full min-h-72 flex-col items-center justify-center gap-3 px-6 text-center">
        <span className="flex size-11 items-center justify-center rounded-2xl bg-muted/50 text-muted-foreground">
          {plane === "intranet" ? <NetworkIcon className="size-5" /> : <CloudIcon className="size-5" />}
        </span>
        <div>
          <p className="font-medium text-sm">
            {plane === "intranet"
              ? planeText("尚未接入内网数据源", "No intranet source connected yet")
              : planeText("尚未接入 Entra 目录", "No Entra directory connected yet")}
          </p>
          <p className="mx-auto mt-1 max-w-md text-muted-foreground text-xs leading-relaxed">
            {plane === "intranet"
              ? planeText(
                  "内网扫描或 AD 目录连接器同步后，这里会出现主机、域、身份、服务、应用和接口。",
                  "Hosts, domains, identities, services, apps and endpoints appear here after internal scanning or AD directory sync.",
                )
              : planeText(
                  "Microsoft Graph 连接器同步后，这里会出现租户、身份主体、应用与服务主体和设备。",
                  "Tenants, identity principals, apps and service principals, and devices appear here after Microsoft Graph sync.",
                )}
          </p>
        </div>
        <div className="flex flex-wrap items-center justify-center gap-2">
          <Button size="sm" onClick={onManageSources}>
            <PlugZapIcon className="size-3.5" />
            {planeText("配置数据源", "Configure sources")}
          </Button>
          <Button variant="outline" size="sm" onClick={onInspectCapability}>
            <DatabaseIcon className="size-3.5" />
            {planeText("查看能力状态", "View capability status")}
          </Button>
          <Badge variant="outline" className="text-[10px] font-normal text-muted-foreground">
            {planeText(
              `${capabilities.filter((item) => item.state === "not_configured").length} 项能力未配置`,
              `${capabilities.filter((item) => item.state === "not_configured").length} capabilities not configured`,
            )}
          </Badge>
        </div>
      </div>
    );
  }
  return (
    <div className="flex h-full min-h-64 flex-col items-center justify-center gap-2 px-6 text-center">
      <span className="flex size-10 items-center justify-center rounded-xl bg-muted/50 text-muted-foreground">
        <CircleAlertIcon className="size-5" />
      </span>
      <p className="font-medium text-sm">{planeText("没有符合条件的资产", "No assets match these filters")}</p>
      <p className="max-w-sm text-muted-foreground text-xs">
        {planeText(
          "调整搜索关键词或筛选条件，或清除当前筛选查看全部资产。",
          "Adjust your search or filters, or clear them to view all assets.",
        )}
      </p>
      {(hasQuery || activeFilterCount > 0) && (
        <Button variant="outline" size="sm" className="mt-1" onClick={onClear}>
          {planeText("清除筛选", "Clear filters")}
        </Button>
      )}
    </div>
  );
}

function provenancePolicyLabel(policy: string): string {
  switch (policy) {
    case "scalar":
      return planeText("单值优先", "Highest-ranked value");
    case "immutable":
      return planeText("不可变", "Immutable");
    case "set_union":
      return planeText("并集", "Set union");
    case "snapshot_set":
      return planeText("快照集合", "Snapshot set");
    default:
      return policy;
  }
}

function provenanceReasonLabel(reason?: string): string {
  switch (reason) {
    case "lower_priority":
      return planeText("来源优先级较低", "Lower source priority");
    case "lower_confidence":
      return planeText("置信度较低", "Lower confidence");
    case "older_observed_at":
      return planeText("观测时间较早", "Older observation");
    case "tie_break_source":
      return planeText("来源排序靠后", "Source tie-break");
    default:
      return reason ?? "";
  }
}

function ProvenanceClaimDetail({
  claim,
  showReason = false,
}: {
  claim: AssetFieldProvenanceClaim;
  showReason?: boolean;
}) {
  const value = formatFieldValue(claim.value) || "—";
  const confidence = Number.isFinite(claim.confidence) ? `${Math.round(claim.confidence * 100)}%` : "—";
  return (
    <div className="rounded-lg border border-border/70 bg-background/70 px-3 py-2">
      <div className="flex flex-wrap items-center gap-1.5 text-[10px]">
        <Badge variant="outline" className="font-normal">
          {sourceLabel(claim.source_kind)}
        </Badge>
        {claim.source_id && (
          <code className="max-w-44 truncate font-mono text-muted-foreground" title={claim.source_id}>
            {claim.source_id}
          </code>
        )}
        {claim.method && <span className="text-muted-foreground">{claim.method}</span>}
        <span className="text-muted-foreground tabular-nums">
          {formatShortDateTime(claim.observed_at, { seconds: false })}
        </span>
        <span className="text-muted-foreground tabular-nums">{confidence}</span>
        <span className="text-muted-foreground tabular-nums">P{claim.priority}</span>
        {showReason && claim.reason && (
          <Badge
            variant="outline"
            className="border-amber-500/30 bg-amber-500/[0.06] font-normal text-amber-700 dark:text-amber-400"
          >
            {provenanceReasonLabel(claim.reason)}
          </Badge>
        )}
      </div>
      <div className="mt-1.5 break-words text-xs leading-relaxed">{value}</div>
    </div>
  );
}

function FieldProvenanceSection({
  provenance,
  loading,
  error,
  onReload,
}: {
  provenance: AssetFieldProvenance | null;
  loading: boolean;
  error: string;
  onReload: () => void;
}) {
  const [expanded, setExpanded] = React.useState<Set<string>>(() => new Set());
  const fields = provenance?.fields ?? [];
  const toggle = (field: string) => {
    setExpanded((current) => {
      const next = new Set(current);
      if (next.has(field)) next.delete(field);
      else next.add(field);
      return next;
    });
  };
  return (
    <section>
      <h3 className="mb-1 flex items-center gap-1.5 font-medium text-muted-foreground text-xs">
        {planeText("字段来源", "Field provenance")}
        {!loading && !error && <span className="font-mono text-[10px] opacity-70">{fields.length}</span>}
      </h3>
      <p className="mb-2 text-muted-foreground text-[11px] leading-relaxed">
        {planeText(
          "展示每个字段当前生效的来源，以及被覆盖的主张；同一来源的历史旧值不会在此返回。",
          "Shows the effective source for each field and superseded claims. Previous values from the same source are not kept as history.",
        )}
      </p>
      {loading ? (
        <div className="space-y-2">
          <Skeleton className="h-16 w-full rounded-lg" />
          <Skeleton className="h-16 w-full rounded-lg" />
        </div>
      ) : error ? (
        <div className="flex items-start justify-between gap-3 rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-3 py-2.5 text-xs text-amber-800 dark:text-amber-300">
          <span className="min-w-0 break-words">
            {planeText("字段来源加载失败：", "Failed to load field provenance: ")}
            {error}
          </span>
          <Button variant="outline" size="sm" className="h-7 shrink-0 px-2 text-[11px]" onClick={onReload}>
            {planeText("重试", "Retry")}
          </Button>
        </div>
      ) : fields.length === 0 ? (
        <p className="rounded-lg border border-dashed bg-muted/10 px-3 py-3 text-muted-foreground text-xs">
          {planeText("暂无可追溯的字段主张。", "No field claims are available for provenance yet.")}
        </p>
      ) : (
        <div className="space-y-2">
          {fields.map((field) => {
            const isExpanded = expanded.has(field.field);
            const rejected = field.rejected ?? [];
            const members = field.members ?? [];
            return (
              <div key={field.field} className="overflow-hidden rounded-lg border border-border/70 bg-muted/10">
                <button
                  type="button"
                  className="flex w-full items-start gap-2 px-3 py-2.5 text-left transition-colors hover:bg-muted/20"
                  aria-expanded={isExpanded}
                  onClick={() => toggle(field.field)}
                >
                  <span className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-center gap-1.5">
                      <span className="font-medium text-xs">{fieldLabel(field.field)}</span>
                      <Badge variant="secondary" className="font-normal text-[10px]">
                        {provenancePolicyLabel(field.policy)}
                      </Badge>
                      {rejected.length > 0 && (
                        <span className="text-[10px] text-muted-foreground">
                          {planeText(`${rejected.length} 条落选`, `${rejected.length} rejected`)}
                        </span>
                      )}
                    </span>
                    <span className="mt-1 block break-words text-xs leading-relaxed">
                      {formatFieldValue(field.current.value) || "—"}
                    </span>
                    <span className="mt-1 flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
                      <Badge variant="outline" className="font-normal">
                        {sourceLabel(field.current.source_kind)}
                      </Badge>
                      <span className="tabular-nums">
                        {formatShortDateTime(field.current.observed_at, { seconds: false })}
                      </span>
                      {Number.isFinite(field.current.confidence) && (
                        <span className="tabular-nums">{Math.round(field.current.confidence * 100)}%</span>
                      )}
                      <span className="tabular-nums">P{field.current.priority}</span>
                    </span>
                  </span>
                  <ChevronRightIcon
                    className={cn(
                      "mt-1 size-3.5 shrink-0 text-muted-foreground transition-transform",
                      isExpanded && "rotate-90",
                    )}
                  />
                </button>
                {isExpanded && (
                  <div className="space-y-2.5 border-t border-border/70 px-3 py-2.5">
                    <div>
                      <div className="mb-1.5 font-medium text-[10px] text-muted-foreground">
                        {planeText("当前生效主张", "Effective claim")}
                      </div>
                      <ProvenanceClaimDetail claim={field.current} />
                    </div>
                    {members.length > 0 && (
                      <div>
                        <div className="mb-1.5 font-medium text-[10px] text-muted-foreground">
                          {planeText("生效来源", "Effective sources")} · {members.length}
                        </div>
                        <div className="space-y-1.5">
                          {members.map((claim, index) => (
                            <ProvenanceClaimDetail
                              key={`${claim.source_kind}:${claim.source_id ?? ""}:${claim.observed_at}:${index}`}
                              claim={claim}
                            />
                          ))}
                        </div>
                      </div>
                    )}
                    {rejected.length > 0 && (
                      <div>
                        <div className="mb-1.5 font-medium text-[10px] text-muted-foreground">
                          {planeText("落选主张", "Rejected claims")} · {rejected.length}
                        </div>
                        <div className="space-y-1.5">
                          {rejected.map((claim, index) => (
                            <ProvenanceClaimDetail
                              key={`${claim.source_kind}:${claim.source_id ?? ""}:${claim.observed_at}:${index}`}
                              claim={claim}
                              showReason
                            />
                          ))}
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}

function DetailBody({
  detail,
  ownerLabel,
  onReassign,
  canReassign,
  ownerScope,
  links,
  linksLoading,
  linksError,
  canReviewRelations,
  linksIncludeRejected,
  onLinksIncludeRejectedChange,
  onRelationsChanged,
  fieldProvenance,
  fieldProvenanceLoading,
  fieldProvenanceError,
  onReloadFieldProvenance,
  onOpenFinding,
  onOpenTask,
  onOpenRelation,
  canCorrect,
  onCorrect,
}: {
  detail: AssetPlaneDetail;
  ownerLabel: string;
  onReassign: () => void;
  canReassign: boolean;
  ownerScope: string;
  links: AssetLinks | null;
  linksLoading: boolean;
  linksError: string;
  canReviewRelations: boolean;
  linksIncludeRejected: boolean;
  onLinksIncludeRejectedChange: (value: boolean) => void;
  onRelationsChanged: () => void;
  fieldProvenance: AssetFieldProvenance | null;
  fieldProvenanceLoading: boolean;
  fieldProvenanceError: string;
  onReloadFieldProvenance: () => void;
  onOpenFinding: (id: number) => void;
  onOpenTask: (id: number) => void;
  onOpenRelation: (relation: AssetPlaneRelation) => void;
  canCorrect: boolean;
  onCorrect: () => void;
}) {
  const item = detail.item;
  const fields = Object.entries(detail.fields).flatMap(([key, value]) => {
    if (SKIP_DETAIL_FIELDS.has(key)) return [];
    const text = formatFieldValue(value);
    return text ? ([[key, text]] as const) : [];
  });
  const missingFields = item.missing_fields ?? [];
  const missingReasons = new Map(
    (fieldProvenance?.missing ?? []).flatMap((entry) => (entry.reason ? [[entry.field, entry.reason] as const] : [])),
  );
  const rawExtra = detail.fields.extra;
  const extraEntries =
    rawExtra && typeof rawExtra === "object" && !Array.isArray(rawExtra)
      ? Object.entries(rawExtra as Record<string, unknown>).flatMap(([key, value]) => {
          const text = formatFieldValue(value);
          return text ? ([[key, text]] as const) : [];
        })
      : [];
  const structured = detail.structured;
  const hasStructured =
    structured != null && Object.values(structured).some((rows) => Array.isArray(rows) && rows.length > 0);
  const metricItems: { label: string; value: string; hint?: string }[] = [];
  if (item.kind === "host") {
    const local = attrNumber(item, "local_identity_count");
    const admins = attrNumber(item, "local_admin_count");
    const services = (item.services ?? []).length;
    if (local > 0) {
      metricItems.push(
        { label: planeText("本地身份", "Local identities"), value: String(local) },
        { label: planeText("本地管理员", "Local admins"), value: String(admins) },
      );
    }
    if (services > 0) {
      metricItems.push({ label: planeText("开放服务", "Open services"), value: String(services) });
    }
  } else if (item.kind === "ad_domain") {
    const dc = attrList(item, "domain_controllers");
    const dcCount = Math.max(attrNumber(item, "domain_controller_count"), dc.length);
    const trustCount = attrNumber(item, "trust_count");
    const trustPartners = attrList(item, "trust_partners");
    const adcs = attrNumber(item, "adcs_authority_count");
    const identities = attrNumber(item, "ad_identity_count");
    if (dcCount > 0) {
      metricItems.push({
        label: planeText("域控", "Domain controllers"),
        value: String(dcCount),
        hint: joinSummary(dc, 2),
      });
    }
    if (trustCount > 0) {
      metricItems.push({
        label: planeText("域信任", "Domain trusts"),
        value: String(trustCount),
        hint: joinSummary(trustPartners, 2),
      });
    }
    if (adcs > 0) {
      metricItems.push({ label: "ADCS", value: String(adcs) });
    }
    if (identities > 0) {
      metricItems.push({ label: planeText("AD 身份", "AD identities"), value: String(identities) });
    }
  } else if (item.kind === "aad_tenant") {
    const linkedDomains = attrList(item, "linked_ad_domains");
    metricItems.push(
      {
        label: planeText("身份主体", "Identity principals"),
        value: String(attrNumber(item, "identity_count")),
      },
      {
        label: planeText("应用与服务主体", "Apps & SPs"),
        value: String(attrNumber(item, "app_count")),
      },
      { label: planeText("设备", "Devices"), value: String(attrNumber(item, "device_count")) },
      {
        label: planeText("关联 AD 域", "Linked AD domains"),
        value: String(attrNumber(item, "linked_ad_domain_count")),
        hint: joinSummary(linkedDomains, 2),
      },
    );
  }
  return (
    <>
      <div className="space-y-3 pt-4">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="outline" className={statusTone(item.status)}>
            {item.status === "active" ? planeText("活跃", "Active") : syncStatusLabel(item.status)}
          </Badge>
          {item.join_state && <Badge variant="outline">{joinStateLabel(item.join_state)}</Badge>}
          {item.scope && (
            <Badge variant="outline" className="max-w-full truncate font-normal">
              {item.scope}
            </Badge>
          )}
          {item.last_seen && (
            <span className="inline-flex items-center gap-1 text-muted-foreground text-xs">
              <Clock3Icon className="size-3.5" />
              {formatShortDateTime(item.last_seen, { seconds: false })}
            </span>
          )}
          <PlaneFreshnessBadge value={item.freshness} />
        </div>
        {item.summary && <p className="text-muted-foreground text-xs leading-relaxed">{item.summary}</p>}
        {metricItems.length > 0 && (
          <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
            {metricItems.map((metric) => (
              <div key={metric.label} className="rounded-lg border border-border/70 bg-muted/10 px-3 py-2">
                <div className="text-[10px] text-muted-foreground">{metric.label}</div>
                <div className="mt-0.5 font-semibold text-lg tabular-nums leading-none">{metric.value}</div>
                {metric.hint && (
                  <div className="mt-1 truncate text-[10px] text-muted-foreground" title={metric.hint}>
                    {metric.hint}
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
        <AssetRiskIntelSection assetRefId={item.ref_id} />
        <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/15 px-3 py-2">
          <span className="flex min-w-0 flex-1 items-center gap-1.5 text-xs">
            <Building2Icon className="size-3.5 shrink-0 text-muted-foreground" />
            <span className="text-muted-foreground">{planeText("当前归属", "Owner")}</span>
            <span className="truncate font-medium">{ownerLabel}</span>
          </span>
          <Button variant="outline" size="sm" className="h-7 px-2 text-xs" disabled={!canReassign} onClick={onReassign}>
            {detail.owner_scope.kind === "unassigned"
              ? planeText("归入企业", "Assign to company")
              : planeText("调整归属", "Change owner")}
          </Button>
          {canCorrect && (
            <Button variant="outline" size="sm" className="h-7 px-2 text-xs" onClick={onCorrect}>
              {planeText("人工修正", "Correct fields")}
            </Button>
          )}
        </div>
        {item.critical_roles && item.critical_roles.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {item.critical_roles.map((role) => (
              <Badge key={role} variant="secondary" className="text-[10px] font-normal">
                {role}
              </Badge>
            ))}
          </div>
        )}
      </div>

      {detail.plane === "intranet" && item.kind === "app" && item.screenshot_artifact_id ? (
        <section>
          <h3 className="mb-2 font-medium text-muted-foreground text-xs">{planeText("页面截图", "Screenshot")}</h3>
          <ArtifactImage
            artifactId={item.screenshot_artifact_id}
            alt={item.name}
            expandable
            loader={(thumb) => api.assetPlaneScreenshotBlob("intranet", item.ref_id, ownerScope, true, thumb)}
            loaderKey={`intranet:${item.ref_id}:${ownerScope}`}
            className="h-56 w-full rounded-lg border bg-muted/20 object-contain"
          />
        </section>
      ) : null}

      {missingFields.length > 0 && (
        <section className="rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-3 py-2.5">
          <div className="mb-1.5 flex items-center gap-1.5 font-medium text-amber-700 text-xs dark:text-amber-400">
            <TriangleAlertIcon className="size-3.5" />
            {planeText("待补全字段", "Fields pending completion")}
          </div>
          <div className="flex flex-wrap gap-1.5">
            {missingFields.map((field) => {
              const reason = missingReasons.get(field);
              return (
                <Badge
                  key={field}
                  variant="outline"
                  className="border-amber-500/25 bg-background/50 text-[10px] font-normal"
                >
                  {fieldLabel(field)}
                  {reason ? ` · ${provenanceReasonLabel(reason)}` : ""}
                </Badge>
              );
            })}
          </div>
        </section>
      )}

      {fields.length > 0 && (
        <section>
          <h3 className="mb-2 font-medium text-muted-foreground text-xs">{planeText("资产字段", "Asset fields")}</h3>
          <dl className="grid gap-2 sm:grid-cols-2">
            {fields.map(([key, text]) => {
              const wide = text.length > 56 || key === "banner" || key === "redirect_uris";
              return (
                <div
                  key={key}
                  className={cn("rounded-lg border border-border/70 bg-muted/15 px-3 py-2", wide && "sm:col-span-2")}
                >
                  <dt className="text-[10px] text-muted-foreground uppercase tracking-wide">{fieldLabel(key)}</dt>
                  <dd className="mt-0.5 break-words text-xs leading-relaxed">
                    <ExpandableText text={text} limit={320} />
                  </dd>
                </div>
              );
            })}
          </dl>
        </section>
      )}

      <FieldProvenanceSection
        provenance={fieldProvenance}
        loading={fieldProvenanceLoading}
        error={fieldProvenanceError}
        onReload={onReloadFieldProvenance}
      />

      {extraEntries.length > 0 && (
        <section>
          <h3 className="mb-2 font-medium text-muted-foreground text-xs">
            {planeText("目录与权限配置", "Directory & permission metadata")}
          </h3>
          <dl className="grid gap-2 sm:grid-cols-2">
            {extraEntries.map(([key, text]) => {
              const wide = text.length > 56;
              return (
                <div
                  key={key}
                  className={cn("rounded-lg border border-border/70 bg-muted/15 px-3 py-2", wide && "sm:col-span-2")}
                >
                  <dt className="text-[10px] text-muted-foreground uppercase tracking-wide">{fieldLabel(key)}</dt>
                  <dd className="mt-0.5 break-words text-xs leading-relaxed">
                    <ExpandableText text={text} limit={320} />
                  </dd>
                </div>
              );
            })}
          </dl>
        </section>
      )}

      {hasStructured && (
        <div className="space-y-4">
          <StructuredSection
            title={planeText("域信任关系", "Domain trusts")}
            rows={structured.trusts}
            titleKeys={["fqdn", "netbios"]}
            detailKeys={[
              "netbios",
              "domain_sid",
              "relation_role",
              "stored_direction",
              "relation_direction",
              "trust_type",
              "trust_attributes",
              "relation_state",
              "relation_last_seen",
            ]}
          />
          <StructuredSection
            title={planeText("地址历史", "Address history")}
            rows={structured.addresses}
            titleKeys={["ip_address"]}
            detailKeys={["mac_address", "valid_from", "valid_to", "source_kind", "last_seen"]}
          />
          <StructuredSection
            title={planeText("目录绑定", "Directory bindings")}
            rows={structured.directory_bindings}
            titleKeys={["target_key", "binding_kind"]}
            detailKeys={["binding_kind", "confidence", "source_kind", "source_ref", "first_seen", "last_seen"]}
          />
          <StructuredSection
            title={planeText("本地身份", "Local identities")}
            rows={structured.local_identities}
            titleKeys={["display_name", "username", "sid"]}
            detailKeys={[
              "username",
              "sid",
              "subtype",
              "account_enabled",
              "is_admin",
              "roles",
              "group_names",
              "last_seen",
            ]}
          />
          <StructuredSection
            title={planeText("开放服务", "Open services")}
            rows={structured.services}
            titleKeys={["service_name", "sub_type"]}
            detailKeys={["port", "transport", "protocol", "product", "version", "banner", "auth_method"]}
          />
          <StructuredSection
            title={planeText("主机应用", "Host applications")}
            rows={structured.apps}
            titleKeys={["name", "url"]}
            detailKeys={["url", "sub_type", "tech_stack", "auth_method", "last_seen"]}
          />
          <StructuredSection
            title={planeText("NAT 前视图", "NAT views")}
            rows={structured.nat_views}
            titleKeys={["outside_address"]}
            detailKeys={[
              "outside_port",
              "inside_address",
              "inside_port",
              "transport",
              "protocol",
              "confidence",
              "source_kind",
            ]}
          />
          <StructuredSection
            title={planeText("AD ACL 权限", "AD ACL entries")}
            rows={structured.acl_entries}
            titleKeys={["trustee_name", "trustee_sid"]}
            detailKeys={["object_name", "object_dn", "access_type", "rights", "inherited", "trustee_sid", "trustee_dn"]}
          />
          <StructuredSection
            title={planeText("ADCS 证书颁发机构", "ADCS certificate authorities")}
            rows={structured.adcs_authorities}
            titleKeys={["dns_host_name", "name"]}
            detailKeys={["display_name", "certificate_templates", "flags"]}
          />
          <StructuredSection
            title={planeText("ADCS 证书模板", "ADCS certificate templates")}
            rows={structured.adcs_templates}
            titleKeys={["display_name", "name"]}
            detailKeys={["indicators", "extended_key_usage", "schema_version", "enrollment_flags", "ra_signature"]}
          />
          <StructuredSection
            title={planeText("OU 组织单元", "Organizational units")}
            rows={structured.ous}
            titleKeys={["name"]}
            detailKeys={["dn", "linked_gpo_dns", "gpo_options"]}
          />
          <StructuredSection
            title={planeText("GPO 组策略", "Group Policy Objects")}
            rows={structured.gpos}
            titleKeys={["display_name"]}
            detailKeys={["dn", "sysvol_path", "version", "flags"]}
          />
          <StructuredSection
            title={planeText("PIM 角色分配", "PIM role assignments")}
            rows={structured.pim_assignments}
            titleKeys={["principal_display", "principal_object_id"]}
            detailKeys={["role_name", "assignment_type", "scope", "start_time", "end_time"]}
          />
          <StructuredSection
            title={planeText("条件访问策略", "Conditional Access policies")}
            rows={structured.conditional_access_policies}
            titleKeys={["display_name", "policy_id"]}
            detailKeys={["state", "target_summary", "grant_controls", "session_controls", "conditions"]}
          />
          <StructuredSection
            title={planeText("Azure RBAC 分配", "Azure RBAC assignments")}
            rows={structured.rbac_assignments}
            titleKeys={["principal_display", "principal_object_id"]}
            detailKeys={["role_name", "subscription_name", "scope"]}
          />
          <StructuredSection
            title={planeText("应用权限授权", "Application permission grants")}
            rows={structured.app_permission_grants}
            titleKeys={["resource_display", "resource_id"]}
            detailKeys={["grant_kind", "permission", "principal_type", "principal_id", "consent_type", "app_role_id"]}
          />
          <StructuredSection
            title={planeText("联合与混合同步配置", "Federation and hybrid sync")}
            rows={structured.federation_configs}
            titleKeys={["display_name", "identifier"]}
            detailKeys={["config_kind", "enabled", "details"]}
          />
          <StructuredSection
            title={planeText("外部租户", "External tenants")}
            rows={structured.external_tenants}
            titleKeys={["display_name", "external_tenant_id"]}
            detailKeys={["default_domain"]}
          />
          <StructuredSection
            title={planeText("Intune 设备记录", "Intune records")}
            rows={structured.intune_records}
            titleKeys={["device_name", "managed_device_id"]}
            detailKeys={[
              "compliance_state",
              "management_agent",
              "operating_system",
              "owner_type",
              "azure_ad_device_id",
            ]}
          />
        </div>
      )}

      {item.sources && item.sources.length > 0 && (
        <section>
          <h3 className="mb-2 font-medium text-muted-foreground text-xs">{planeText("数据来源", "Sources")}</h3>
          <div className="flex flex-wrap gap-1.5">
            {item.sources.map((source) => (
              <Badge key={source} variant="outline" className="font-normal">
                {sourceLabel(source)}
              </Badge>
            ))}
          </div>
        </section>
      )}

      <section>
        <h3 className="mb-2 font-medium text-muted-foreground text-xs">
          {planeText("来源观测", "Observations")}
          <span className="ml-1.5 font-mono text-[10px] opacity-70">{detail.observations.length}</span>
        </h3>
        {detail.observations.length === 0 ? (
          <p className="rounded-lg border border-dashed bg-muted/10 px-3 py-3 text-muted-foreground text-xs">
            {planeText("暂无来源观测记录。", "No observations recorded yet.")}
          </p>
        ) : (
          <div className="space-y-1.5">
            {detail.observations.map((observation, index) => (
              <div
                key={`${observation.source_kind}:${observation.source_id ?? ""}:${observation.method}:${index}`}
                className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/70 bg-muted/10 px-3 py-2 text-xs"
              >
                <span className="flex min-w-0 items-center gap-2">
                  <Badge variant="outline" className="text-[10px] font-normal">
                    {sourceLabel(observation.source_kind)}
                  </Badge>
                  <span className="truncate text-muted-foreground">{observation.method}</span>
                </span>
                <span className="text-muted-foreground text-[11px] tabular-nums">
                  {formatShortDateTime(observation.last_seen, { seconds: false })}
                </span>
              </div>
            ))}
          </div>
        )}
      </section>

      <section>
        <h3 className="mb-2 font-medium text-muted-foreground text-xs">
          {planeText("关联", "Related")}
          <span className="ml-1.5 font-mono text-[10px] opacity-70">
            {(links?.counts.findings ?? 0) +
              (links?.counts.tasks ?? 0) +
              (links?.counts.relations ?? detail.relations.length)}
          </span>
        </h3>
        <AssetLinksPanel
          key={detail.item.ref_id}
          links={links}
          loading={linksLoading}
          error={linksError}
          canReview={canReviewRelations}
          includeRejected={linksIncludeRejected}
          onIncludeRejectedChange={onLinksIncludeRejectedChange}
          onChanged={onRelationsChanged}
          onOpenFinding={onOpenFinding}
          onOpenTask={onOpenTask}
          onOpenRelation={onOpenRelation}
        />
      </section>
    </>
  );
}

type ColumnDef = { key: string; label: string; className?: string };

const ORIGIN_LABELS: Record<string, string> = {
  cloud: planeText("云端创建", "Cloud"),
  ad_synced: planeText("AD 同步", "AD synced"),
  guest: planeText("来宾", "Guest"),
  external: planeText("外部", "External"),
};

function attrString(item: AssetPlaneItem, key: string): string {
  const value = item.attrs?.[key];
  if (typeof value === "string") return value.trim();
  if (typeof value === "number" && Number.isFinite(value)) return String(value);
  return "";
}

function attrNumber(item: AssetPlaneItem, key: string): number {
  const value = item.attrs?.[key];
  if (typeof value === "number" && Number.isFinite(value)) return value;
  if (typeof value === "string" && value.trim() !== "") {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  return 0;
}

function attrBool(item: AssetPlaneItem, key: string): boolean {
  return item.attrs?.[key] === true;
}

function attrList(item: AssetPlaneItem, key: string): string[] {
  const value = item.attrs?.[key];
  if (!Array.isArray(value)) return [];
  return value.map((entry) => String(entry ?? "").trim()).filter(Boolean);
}

function hasItemSource(item: AssetPlaneItem, source: string): boolean {
  return (item.sources ?? []).includes(source);
}

function joinSummary(values: string[], limit = 3): string {
  const cleaned = values.map((value) => value.trim()).filter(Boolean);
  if (cleaned.length === 0) return "";
  if (cleaned.length <= limit) return cleaned.join(" · ");
  return `${cleaned.slice(0, limit).join(" · ")} +${cleaned.length - limit}`;
}

function firstNonEmpty(...values: Array<string | undefined>): string {
  for (const value of values) {
    if (value) return value;
  }
  return "";
}

function EmptyCell({ label }: { label?: string }) {
  return <span className="text-muted-foreground text-xs">{label ?? planeText("未采集", "Not collected")}</span>;
}

function TextCell({ text, mono, title }: { text: string; mono?: boolean; title?: string }) {
  return (
    <span
      className={cn("block truncate text-xs", mono && "font-mono text-[11px] text-muted-foreground")}
      title={firstNonEmpty(title, text)}
    >
      {text}
    </span>
  );
}

function columnsFor(plane: AssetPlaneKind, type: string): ColumnDef[] {
  const col = {
    asset: { key: "asset", label: planeText("资产", "Asset"), className: "min-w-[200px] max-w-[320px]" },
    thumbnail: { key: "thumbnail", label: planeText("截图", "Screenshot"), className: "w-[104px]" },
    kind: { key: "kind", label: planeText("类型", "Type") },
    roles: { key: "roles", label: planeText("关键角色", "Critical roles") },
    join: { key: "join", label: planeText("加域状态", "Join state") },
    joinType: { key: "joinType", label: planeText("加入类型", "Join type") },
    domain: { key: "domain", label: planeText("AD域 / 工作组", "Domain / workgroup") },
    scope: { key: "scope", label: planeText("范围 / 位置", "Scope / location") },
    networkScope: { key: "scope", label: planeText("网络位置", "Network location") },
    identitySummary: {
      key: "identitySummary",
      label: planeText("身份 / 权限摘要", "Identity / privilege"),
      className: "min-w-[170px] max-w-[260px]",
    },
    services: {
      key: "services",
      label: planeText("开放服务", "Open services"),
      className: "min-w-[140px] max-w-[240px]",
    },
    summary: { key: "summary", label: planeText("关键摘要", "Summary"), className: "min-w-[200px] max-w-[360px]" },
    lastSeen: { key: "lastSeen", label: planeText("最近发现", "Last seen") },
    lastSync: { key: "lastSync", label: planeText("最近同步", "Last sync") },
    secondary: { key: "secondary", label: planeText("标识", "Identifier") },
    forest: { key: "forest", label: planeText("所属林", "Forest") },
    domainControllers: { key: "domainControllers", label: planeText("域控", "Domain controllers") },
    trusts: { key: "trusts", label: planeText("域信任", "Domain trusts") },
    authServices: { key: "authServices", label: planeText("认证服务", "Auth services") },
    source: { key: "source", label: planeText("来源", "Source") },
    identitySubtype: { key: "identitySubtype", label: planeText("身份子类型", "Identity subtype") },
    identityAnchor: { key: "identityAnchor", label: planeText("AD域 / 所属主机", "Domain / host") },
    rolesGroups: { key: "rolesGroups", label: planeText("角色 / 组", "Roles / groups") },
    related: { key: "related", label: planeText("关联对象", "Related objects") },
    serviceSubtype: { key: "serviceSubtype", label: planeText("服务子类型", "Service subtype") },
    protocolPort: { key: "protocolPort", label: planeText("协议 / 端口", "Protocol / port") },
    host: { key: "host", label: planeText("所属主机", "Host") },
    productVersion: { key: "productVersion", label: planeText("产品 / 版本", "Product / version") },
    url: { key: "url", label: "URL" },
    hostService: { key: "hostService", label: planeText("所属主机 / 服务", "Host / service") },
    techStack: { key: "techStack", label: planeText("技术栈", "Tech stack") },
    authMethod: { key: "authMethod", label: planeText("认证方式", "Auth method") },
    path: { key: "path", label: planeText("路径 / URL", "Path / URL") },
    method: { key: "method", label: planeText("方法", "Method") },
    app: { key: "app", label: planeText("所属应用", "Application") },
    tenant: { key: "tenant", label: planeText("AAD租户", "AAD tenant") },
    verifiedDomains: { key: "verifiedDomains", label: planeText("验证域名", "Verified domains") },
    linkedAdDomains: { key: "linkedAdDomains", label: planeText("关联AD域", "Linked AD domains") },
    counts: { key: "counts", label: planeText("身份 / 应用 / 设备", "Identities / apps / devices") },
    subtype: { key: "subtype", label: planeText("子类型", "Subtype") },
    originSync: { key: "originSync", label: planeText("来源 / 同步", "Origin / sync") },
    externalAccess: { key: "externalAccess", label: planeText("外部访问 / 信任", "External access / trust") },
    permissions: {
      key: "permissions",
      label: planeText("权限 / 同意摘要", "Permissions / consent"),
      className: "min-w-[170px] max-w-[260px]",
    },
    credential: { key: "credential", label: planeText("凭据引用状态", "Credential status") },
    management: { key: "management", label: planeText("管理状态", "Management") },
    linkedHosts: { key: "linkedHosts", label: planeText("关联AD / 内网主机", "Linked AD / hosts") },
  } satisfies Record<string, ColumnDef>;
  if (plane === "intranet") {
    switch (type) {
      case "host":
        return [
          col.asset,
          col.roles,
          col.join,
          col.networkScope,
          col.domain,
          col.identitySummary,
          col.services,
          col.lastSeen,
        ];
      case "ad_domain":
        return [
          col.asset,
          col.forest,
          col.secondary,
          col.domainControllers,
          col.trusts,
          col.authServices,
          col.lastSeen,
        ];
      case "identity":
        return [
          col.asset,
          col.source,
          col.identitySubtype,
          col.identityAnchor,
          col.rolesGroups,
          col.related,
          col.lastSeen,
        ];
      case "service":
        return [
          col.asset,
          col.serviceSubtype,
          col.protocolPort,
          col.host,
          col.domain,
          col.productVersion,
          col.lastSeen,
        ];
      case "app":
        return [col.thumbnail, col.asset, col.url, col.hostService, col.techStack, col.authMethod, col.lastSeen];
      case "endpoint":
        return [col.asset, col.path, col.method, col.app, col.authMethod, col.lastSeen];
      default:
        return [col.asset, col.kind, col.join, col.networkScope, col.domain, col.summary, col.lastSeen];
    }
  }
  switch (type) {
    case "aad_tenant":
      return [col.asset, col.secondary, col.verifiedDomains, col.linkedAdDomains, col.counts, col.lastSync];
    case "identity_principal":
      return [col.asset, col.subtype, col.tenant, col.originSync, col.rolesGroups, col.externalAccess, col.lastSync];
    case "app_sp":
      return [col.asset, col.subtype, col.tenant, col.permissions, col.externalAccess, col.credential, col.lastSync];
    case "device":
      return [col.asset, col.joinType, col.tenant, col.management, col.linkedHosts, col.lastSync];
    default:
      return [col.asset, col.kind, col.tenant, col.originSync, col.summary, col.lastSync];
  }
}

function PlaneTableHeader({
  columns,
  allSelected = false,
  someSelected = false,
  onToggleAll,
}: {
  columns: ColumnDef[];
  allSelected?: boolean;
  someSelected?: boolean;
  onToggleAll?: () => void;
}) {
  let checked: boolean | "indeterminate" = false;
  if (allSelected) checked = true;
  else if (someSelected) checked = "indeterminate";
  return (
    <TableHeader className="[&_th]:sticky [&_th]:top-0 [&_th]:z-20 [&_th]:bg-card">
      <TableRow className="hover:bg-transparent">
        <TableHead className="w-9 pr-0">
          <Checkbox
            checked={checked}
            onCheckedChange={() => onToggleAll?.()}
            disabled={!onToggleAll}
            aria-label={planeText("选择当前页", "Select page")}
          />
        </TableHead>
        {columns.map((column) => (
          <TableHead
            key={column.key}
            className={cn("font-medium text-[11px] text-muted-foreground uppercase tracking-wide", column.className)}
          >
            {column.label}
          </TableHead>
        ))}
      </TableRow>
    </TableHeader>
  );
}

function PlaneFreshnessBadge({ value }: { value?: string }) {
  const meta =
    value === "active"
      ? {
          label: planeText("活跃", "Active"),
          className: "border-emerald-500/25 bg-emerald-500/8 text-emerald-700 dark:text-emerald-400",
        }
      : value === "aging"
        ? {
            label: planeText("变旧", "Aging"),
            className: "border-amber-500/25 bg-amber-500/8 text-amber-700 dark:text-amber-400",
          }
        : value === "stale"
          ? {
              label: planeText("陈旧", "Stale"),
              className: "border-slate-500/25 bg-slate-500/8 text-slate-600 dark:text-slate-300",
            }
          : null;
  if (!meta) return null;
  return (
    <Badge variant="outline" className={cn("h-4 shrink-0 px-1.5 font-normal text-[10px]", meta.className)}>
      {meta.label}
    </Badge>
  );
}

function PlaneTableCell({
  plane,
  column,
  item,
  ownerScope,
}: {
  plane: AssetPlaneKind;
  column: string;
  item: AssetPlaneItem;
  ownerScope: string;
}) {
  switch (column) {
    case "thumbnail": {
      if (!item.screenshot_artifact_id) {
        return <span className="text-muted-foreground text-xs">—</span>;
      }
      return (
        <ArtifactImage
          artifactId={item.screenshot_artifact_id}
          alt={item.name}
          thumbnail
          deferLoad
          loader={(thumb) => api.assetPlaneScreenshotBlob("intranet", item.ref_id, ownerScope, true, thumb)}
          loaderKey={`intranet:${item.ref_id}:${ownerScope}`}
          className="h-9 w-16 rounded-md border bg-muted/30 object-cover"
        />
      );
    }
    case "asset": {
      const Icon = planeTypeIcon(plane, item.kind);
      return (
        <div className="flex min-w-0 items-center gap-2.5">
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-transparent bg-muted text-muted-foreground">
            <Icon className="size-4" />
          </span>
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="block truncate font-mono font-medium text-xs" title={item.name}>
                {item.name}
              </span>
              {item.has_missing && (
                <TriangleAlertIcon
                  className="size-3 shrink-0 text-amber-500"
                  aria-label={planeText("待补全", "Pending fields")}
                />
              )}
              {item.archived_at && (
                <Badge variant="outline" className="h-5 shrink-0 px-1.5 font-normal text-[10px] text-muted-foreground">
                  {planeText("已归档", "Archived")}
                </Badge>
              )}
            </div>
            {item.secondary && item.secondary !== item.name && (
              <div className="mt-0.5 truncate text-[11px] text-muted-foreground" title={item.secondary}>
                {item.secondary}
              </div>
            )}
          </div>
        </div>
      );
    }
    case "kind": {
      const roles = item.critical_roles ?? [];
      const subtype = item.subtype && item.subtype !== item.kind ? item.subtype : "";
      return (
        <div className="space-y-0.5">
          <Badge variant="outline" className="text-[10px] font-normal">
            {planeTypeLabel(plane, item.kind)}
          </Badge>
          {subtype && <div className="truncate text-[11px] text-muted-foreground">{subtype}</div>}
          {roles.length > 0 && (
            <div className="truncate text-[11px] text-muted-foreground" title={roles.join(" · ")}>
              {joinSummary(roles, 2)}
            </div>
          )}
        </div>
      );
    }
    case "roles": {
      const roles = item.critical_roles ?? [];
      return roles.length > 0 ? <TextCell text={joinSummary(roles)} title={roles.join(" · ")} /> : <EmptyCell />;
    }
    case "join":
      return item.join_state ? (
        <Badge variant="outline" className="text-[10px] font-normal">
          {joinStateLabel(item.join_state)}
        </Badge>
      ) : (
        <EmptyCell />
      );
    case "joinType": {
      const value = firstNonEmpty(item.join_state, item.subtype);
      return value ? (
        <Badge variant="outline" className="text-[10px] font-normal">
          {joinStateLabel(value)}
        </Badge>
      ) : (
        <EmptyCell />
      );
    }
    case "subtype":
    case "serviceSubtype":
      return (
        <Badge variant="outline" className="text-[10px] font-normal">
          {item.subtype ? item.subtype : planeTypeLabel(plane, item.kind)}
        </Badge>
      );
    case "secondary":
      return item.secondary ? <TextCell text={item.secondary} mono /> : <EmptyCell />;
    case "domain":
      return item.domain ? <TextCell text={item.domain} /> : <EmptyCell />;
    case "scope":
      return item.scope ? <TextCell text={item.scope} /> : <EmptyCell />;
    case "summary":
      return item.summary ? <TextCell text={item.summary} /> : <EmptyCell />;
    case "lastSeen":
      return (
        <span className="flex items-center gap-1.5 text-muted-foreground text-xs tabular-nums">
          {formatShortDateTime(item.last_seen, { seconds: false, empty: planeText("未记录", "Not recorded") })}
          <PlaneFreshnessBadge value={item.freshness} />
        </span>
      );
    case "lastSync": {
      const value = attrString(item, "tenant_last_sync_at") || item.last_seen;
      return (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatShortDateTime(value, { seconds: false, empty: planeText("未同步", "Not synced") })}
        </span>
      );
    }
    case "forest": {
      const root = attrString(item, "forest_root_domain") || item.scope;
      const name = attrString(item, "forest_name");
      if (!root) return <EmptyCell />;
      return <TextCell text={name ? `${root} (${name})` : root} />;
    }
    case "domainControllers": {
      const names = attrList(item, "domain_controllers");
      const count = Math.max(attrNumber(item, "domain_controller_count"), names.length);
      if (count > 0) {
        return (
          <TextCell
            text={names.length > 0 ? `${count} · ${joinSummary(names, 2)}` : String(count)}
            title={names.join(" · ")}
          />
        );
      }
      return (
        <EmptyCell
          label={hasItemSource(item, "ad_directory") ? planeText("未发现域控", "No domain controllers") : undefined}
        />
      );
    }
    case "trusts": {
      const count = attrNumber(item, "trust_count");
      const partners = attrList(item, "trust_partners");
      if (count > 0) {
        return (
          <TextCell
            text={`${count} ${planeText("条", "trusts")}${partners.length ? ` · ${joinSummary(partners, 2)}` : ""}`}
            title={partners.join(" · ")}
          />
        );
      }
      return (
        <EmptyCell
          label={hasItemSource(item, "ad_directory") ? planeText("无域信任", "No domain trusts") : undefined}
        />
      );
    }
    case "authServices": {
      const adcs = attrNumber(item, "adcs_authority_count");
      const federation = attrNumber(item, "federation_config_count");
      const parts: string[] = [];
      if (adcs > 0) parts.push(`ADCS ${adcs}`);
      if (federation > 0) parts.push(planeText(`联邦 ${federation}`, `Federation ${federation}`));
      if (parts.length > 0) return <TextCell text={parts.join(" · ")} />;
      return (
        <EmptyCell
          label={
            hasItemSource(item, "ad_directory") ? planeText("未发现认证服务", "No auth services found") : undefined
          }
        />
      );
    }
    case "identitySummary": {
      const parts: string[] = [];
      const local = attrNumber(item, "local_identity_count");
      const admins = attrNumber(item, "local_admin_count");
      if (local > 0) {
        parts.push(planeText(`本地身份 ${local}（管理员 ${admins}）`, `Local ${local} (admins ${admins})`));
      }
      const bindings = attrList(item, "directory_binding_kinds").filter(
        (binding) => binding !== "workgroup" && binding !== "standalone",
      );
      if (bindings.length > 0) parts.push(bindings.join(" / "));
      const entra = attrString(item, "entra_tenant_name") || attrString(item, "entra_tenant_id");
      if (entra) parts.push(entra);
      if (parts.length === 0) return <EmptyCell />;
      return <TextCell text={parts.join(" · ")} title={parts.join(" · ")} />;
    }
    case "services": {
      const services = item.services ?? [];
      if (services.length > 0) {
        return <TextCell text={joinSummary(services)} title={services.join(" · ")} />;
      }
      return (
        <EmptyCell
          label={hasItemSource(item, "internal_scan") ? planeText("未发现开放服务", "No open services") : undefined}
        />
      );
    }
    case "source": {
      const raw = firstNonEmpty(item.subtype, item.facet_a);
      if (!raw) return <EmptyCell />;
      return (
        <Badge variant="outline" className="text-[10px] font-normal">
          {sourceLabel(raw)}
        </Badge>
      );
    }
    case "identitySubtype": {
      const subtype = attrString(item, "identity_subtype") || item.subtype;
      return subtype ? (
        <Badge variant="outline" className="text-[10px] font-normal">
          {subtype}
        </Badge>
      ) : (
        <EmptyCell />
      );
    }
    case "identityAnchor": {
      const anchor = firstNonEmpty(
        item.scope,
        attrString(item, "domain_fqdn"),
        attrString(item, "host_fqdn"),
        attrString(item, "host_hostname"),
      );
      return anchor ? <TextCell text={anchor} /> : <EmptyCell />;
    }
    case "rolesGroups": {
      const groups = attrList(item, "group_names");
      const all = [...(item.critical_roles ?? []), ...(groups.length > 0 ? groups : attrList(item, "groups"))];
      if (all.length === 0) return <EmptyCell />;
      return <TextCell text={joinSummary(all, 2)} title={all.join(" · ")} />;
    }
    case "related": {
      const kinds = attrList(item, "relation_kinds");
      if (kinds.length === 0) return <EmptyCell label={planeText("暂无关联", "No relations")} />;
      return <TextCell text={joinSummary(kinds)} title={kinds.join(" · ")} />;
    }
    case "protocolPort": {
      const protocol = attrString(item, "protocol") || attrString(item, "transport");
      const port = attrNumber(item, "port");
      const parts = [protocol, port > 0 ? String(port) : ""].filter(Boolean);
      if (parts.length === 0) return <EmptyCell />;
      return <TextCell text={parts.join("/")} mono />;
    }
    case "host": {
      const host = attrString(item, "host_fqdn") || attrString(item, "host_hostname") || item.domain;
      return host ? <TextCell text={host} /> : <EmptyCell />;
    }
    case "productVersion": {
      const text = [attrString(item, "product"), attrString(item, "version")].filter(Boolean).join(" ");
      if (text) return <TextCell text={text} />;
      return item.secondary ? <TextCell text={item.secondary} /> : <EmptyCell />;
    }
    case "url": {
      const url = firstNonEmpty(item.secondary, attrString(item, "url"), item.name);
      return url ? <TextCell text={url} /> : <EmptyCell />;
    }
    case "hostService": {
      const host = attrString(item, "host_fqdn") || attrString(item, "host_hostname");
      const serviceName = attrString(item, "service_name");
      const port = attrNumber(item, "service_port");
      const service = serviceName || port > 0 ? `${serviceName}${port > 0 ? `:${port}` : ""}` : "";
      const parts = [host, service].filter(Boolean);
      if (parts.length === 0) return <EmptyCell />;
      return <TextCell text={parts.join(" · ")} />;
    }
    case "techStack": {
      const stack = attrList(item, "tech_stack");
      return stack.length > 0 ? <TextCell text={joinSummary(stack)} title={stack.join(" · ")} /> : <EmptyCell />;
    }
    case "authMethod": {
      const method = attrString(item, "auth_method");
      return method ? <TextCell text={method} /> : <EmptyCell />;
    }
    case "path": {
      const path = attrString(item, "path") || item.name;
      const url = attrString(item, "url") || item.secondary;
      return path ? <TextCell text={path} mono title={firstNonEmpty(url, path)} /> : <EmptyCell />;
    }
    case "method": {
      const method = attrString(item, "method") || item.subtype;
      return method ? (
        <Badge variant="outline" className="text-[10px] font-normal">
          {method}
        </Badge>
      ) : (
        <EmptyCell />
      );
    }
    case "app": {
      const app = attrString(item, "app_name");
      return app ? <TextCell text={app} /> : <EmptyCell />;
    }
    case "tenant": {
      const tenant = firstNonEmpty(item.scope, attrString(item, "tenant_name"), attrString(item, "tenant_id"));
      return tenant ? <TextCell text={tenant} /> : <EmptyCell />;
    }
    case "verifiedDomains": {
      const domains = attrList(item, "verified_domains");
      if (domains.length > 0) {
        return <TextCell text={joinSummary(domains)} title={domains.join(" · ")} />;
      }
      return item.domain ? (
        <TextCell text={item.domain} />
      ) : (
        <EmptyCell label={planeText("未配置", "Not configured")} />
      );
    }
    case "linkedAdDomains": {
      const domains = attrList(item, "linked_ad_domains");
      if (domains.length === 0) return <EmptyCell label={planeText("未建立关联", "Not linked")} />;
      return <TextCell text={joinSummary(domains)} title={domains.join(" · ")} />;
    }
    case "counts": {
      const identities = attrNumber(item, "identity_count");
      const apps = attrNumber(item, "app_count");
      const devices = attrNumber(item, "device_count");
      return (
        <TextCell
          text={planeText(
            `身份 ${identities} · 应用 ${apps} · 设备 ${devices}`,
            `Idents ${identities} · Apps ${apps} · Devices ${devices}`,
          )}
        />
      );
    }
    case "originSync": {
      const raw = firstNonEmpty(item.facet_a, attrString(item, "origin"));
      if (!raw) return <EmptyCell />;
      const origin = ORIGIN_LABELS[raw] ?? sourceLabel(raw);
      const synced = attrBool(item, "on_prem_synced");
      return <TextCell text={synced ? `${origin} · ${planeText("已同步", "Synced")}` : origin} />;
    }
    case "externalAccess": {
      if (item.kind === "app_sp") {
        const external = attrNumber(item, "external_tenant_count");
        return (
          <TextCell
            text={
              external > 0
                ? planeText(`${external} 个外部租户`, `${external} external tenants`)
                : planeText("仅本租户", "Home tenant only")
            }
          />
        );
      }
      const access = attrString(item, "external_access");
      if (access) return <TextCell text={access} />;
      if (attrBool(item, "external_or_guest") || item.facet_a === "guest" || item.facet_a === "external") {
        return <TextCell text={planeText("来宾 / 外部", "Guest / external")} />;
      }
      return <TextCell text={planeText("仅内部", "Internal only")} />;
    }
    case "permissions": {
      const grants = attrNumber(item, "permission_grant_count");
      const consent = attrString(item, "consent_state");
      const summary = item.attrs?.permissions_summary;
      const summaryCount =
        summary && typeof summary === "object" && !Array.isArray(summary)
          ? Object.keys(summary as Record<string, unknown>).length
          : 0;
      const count = Math.max(grants, summaryCount);
      const parts: string[] = [];
      if (count > 0) parts.push(planeText(`授权 ${count} 项`, `Grants ${count}`));
      if (consent) parts.push(consent);
      if (parts.length === 0) return <EmptyCell />;
      return <TextCell text={parts.join(" · ")} />;
    }
    case "credential": {
      const status = attrString(item, "credential_status");
      const expires = attrString(item, "credential_expires_at");
      if (!status && !expires) return <EmptyCell label={planeText("未记录凭据", "No credential metadata")} />;
      const parts = [status, expires ? formatShortDateTime(expires, { seconds: false }) : ""].filter(Boolean);
      return <TextCell text={parts.join(" · ")} />;
    }
    case "management": {
      const parts = [attrString(item, "management_state"), attrString(item, "compliance_state")].filter(Boolean);
      return parts.length > 0 ? <TextCell text={parts.join(" · ")} /> : <EmptyCell />;
    }
    case "linkedHosts": {
      const hosts = attrList(item, "linked_hosts");
      if (hosts.length === 0) return <EmptyCell label={planeText("未关联主机", "No linked host")} />;
      return <TextCell text={joinSummary(hosts, 2)} title={hosts.join(" · ")} />;
    }
    default:
      return null;
  }
}

const PLANE_COLUMN_STORAGE_PREFIX = "suncrow.asset-columns.";

function readPlaneColumnPrefs(plane: AssetPlaneKind): Record<string, string[]> {
  if (typeof window === "undefined") return {};
  try {
    const parsed: unknown = JSON.parse(window.localStorage.getItem(PLANE_COLUMN_STORAGE_PREFIX + plane) ?? "{}");
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const output: Record<string, string[]> = {};
    for (const [type, value] of Object.entries(parsed as Record<string, unknown>)) {
      if (!Array.isArray(value)) continue;
      const columns = value.filter((entry): entry is string => typeof entry === "string");
      if (columns.length > 0) output[type] = columns;
    }
    return output;
  } catch {
    return {};
  }
}

type StructuredFilterKey =
  | "operatingSystem"
  | "workgroupName"
  | "hostname"
  | "fqdn"
  | "missingFields"
  | "ip"
  | "tenantId"
  | "serviceProvider"
  | "cloudEnvironment"
  | "syncStatus";

const PLANE_FACET_ICONS = {
  join_state: Building2Icon,
  facet_a: BoxesIcon,
  facet_b: BoxesIcon,
  domain: NetworkIcon,
  tag: TagIcon,
  source: DatabaseIcon,
  completeness: TriangleAlertIcon,
  freshness: Clock3Icon,
  relation_kind: GitMergeIcon,
} as const;

function PlaneFacetPanel({
  plane,
  filters,
  facetGroups,
  listLoading,
  activeFilterCount,
  onFiltersChange,
  onToggleFacet,
  onClear,
  onCollapse,
  onClose,
}: {
  plane: AssetPlaneKind;
  filters: FilterState;
  facetGroups: AssetPlaneFacetGroup[];
  listLoading: boolean;
  activeFilterCount: number;
  onFiltersChange: (next: FilterState) => void;
  onToggleFacet: (key: keyof FilterState, value: string) => void;
  onClear: () => void;
  onCollapse?: () => void;
  onClose?: () => void;
}) {
  const [searchOpen, setSearchOpen] = React.useState(false);
  const [term, setTerm] = React.useState("");
  const [expandedFacets, setExpandedFacets] = React.useState<Set<string>>(() => new Set());
  const normalizedTerm = term.trim().toLowerCase();
  const visibleFacetGroups = React.useMemo(() => {
    if (!normalizedTerm) return facetGroups;
    return facetGroups
      .map((group) => {
        if (facetTitle(group).toLowerCase().includes(normalizedTerm)) return group;
        return {
          ...group,
          values: group.values.filter((option) =>
            facetValueLabel(group, option.value).toLowerCase().includes(normalizedTerm),
          ),
        };
      })
      .filter((group) => group.values.length > 0);
  }, [facetGroups, normalizedTerm]);

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-1 border-b px-2 py-1.5">
        <Button
          variant="ghost"
          size="icon"
          className="size-7 text-muted-foreground"
          aria-label={planeText("搜索筛选项", "Search filters")}
          aria-pressed={searchOpen}
          onClick={() => {
            setSearchOpen((value) => {
              if (value) setTerm("");
              return !value;
            });
          }}
        >
          <SearchIcon className="size-3.5" />
        </Button>
        <span className="min-w-0 flex-1 truncate font-medium text-xs">{planeText("筛选", "Filters")}</span>
        {activeFilterCount > 0 && (
          <Badge variant="secondary" className="h-5 px-1.5 text-[10px] tabular-nums">
            {activeFilterCount}
          </Badge>
        )}
        {onCollapse && (
          <Button
            variant="ghost"
            size="icon"
            className="size-7 text-muted-foreground"
            aria-label={planeText("收起筛选", "Collapse filters")}
            onClick={onCollapse}
          >
            <EyeIcon className="size-3.5" />
          </Button>
        )}
        {onClose && (
          <Button
            variant="ghost"
            size="icon"
            className="size-7 text-muted-foreground"
            aria-label={planeText("关闭", "Close")}
            onClick={onClose}
          >
            <XIcon className="size-3.5" />
          </Button>
        )}
      </div>

      {searchOpen && (
        <div className="shrink-0 border-b px-2 py-1.5">
          <input
            // biome-ignore lint/a11y/noAutofocus: the field is only rendered after the user asks to search.
            autoFocus
            value={term}
            onChange={(event) => setTerm(event.target.value)}
            placeholder={planeText("搜索筛选项…", "Search filter values…")}
            aria-label={planeText("搜索筛选项…", "Search filter values…")}
            className="h-7 w-full rounded-md border bg-background px-2 text-xs outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
          />
        </div>
      )}

      <div className="scrollbar-soft min-h-0 flex-1 space-y-3 overflow-y-auto px-2 py-2">
        {!normalizedTerm && <StructuredPlaneFilters plane={plane} filters={filters} onChange={onFiltersChange} />}
        {visibleFacetGroups.length === 0 ? (
          <div className="rounded-lg border border-dashed px-2 py-2">
            <div className="flex items-center gap-1.5 font-medium text-[11px] text-muted-foreground">
              {listLoading ? (
                <LoaderCircleIcon className="size-3 animate-spin" />
              ) : (
                <SlidersHorizontalIcon className="size-3" />
              )}
              {listLoading
                ? planeText("加载筛选项…", "Loading filters…")
                : normalizedTerm
                  ? planeText("没有匹配的筛选项", "No matching filter values")
                  : planeText("暂无可选维度", "No filter dimensions yet")}
            </div>
            <p className="mt-1 text-[10px] text-muted-foreground/80 leading-relaxed">
              {listLoading
                ? planeText("正在汇总当前资产范围…", "Summarizing the current asset scope…")
                : normalizedTerm
                  ? planeText("换个关键词试试，或清除筛选搜索。", "Try another term or clear the filter search.")
                  : planeText(
                      "接入或同步数据后，可按来源、标签、状态等维度筛选。",
                      "After data is synced, filter by source, tag, status and more.",
                    )}
            </p>
          </div>
        ) : (
          visibleFacetGroups.map((group) => {
            const expanded = expandedFacets.has(group.key);
            const visibleValues = expanded ? group.values : group.values.slice(0, 8);
            const FacetIcon = PLANE_FACET_ICONS[group.key as keyof typeof PLANE_FACET_ICONS] ?? TagIcon;
            return (
              <section key={group.key}>
                <h3 className="flex items-center gap-1.5 px-1 pb-1 font-medium text-[10px] text-muted-foreground uppercase tracking-wide">
                  <FacetIcon className="size-3 shrink-0" />
                  <span className="min-w-0 flex-1 truncate">{facetTitle(group)}</span>
                  <span className="font-mono tabular-nums opacity-70">{group.values.length}</span>
                </h3>
                <div className="space-y-px">
                  {visibleValues.map((option) => {
                    const selected = isFacetSelected(filters, group.key, option.value);
                    return (
                      <button
                        key={`${group.key}:${option.value}`}
                        type="button"
                        aria-pressed={selected}
                        title={facetValueLabel(group, option.value)}
                        onClick={() => onToggleFacet(facetFilterKey(group.key), option.value)}
                        className={cn(
                          "flex w-full items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-xs transition-colors",
                          selected ? "bg-primary/10 text-primary" : "hover:bg-muted/70",
                        )}
                      >
                        <ChevronRightIcon
                          className={cn("size-3 shrink-0", selected ? "text-primary" : "text-muted-foreground/50")}
                        />
                        <span className="min-w-0 flex-1 truncate">{facetValueLabel(group, option.value)}</span>
                        <span
                          className={cn(
                            "shrink-0 tabular-nums",
                            selected ? "text-primary/70" : "text-muted-foreground",
                          )}
                        >
                          {option.count.toLocaleString()}
                        </span>
                      </button>
                    );
                  })}
                </div>
                {group.values.length > 8 && (
                  <button
                    type="button"
                    onClick={() =>
                      setExpandedFacets((current) => {
                        const next = new Set(current);
                        if (next.has(group.key)) next.delete(group.key);
                        else next.add(group.key);
                        return next;
                      })
                    }
                    className="mt-1 px-1.5 text-[11px] text-muted-foreground hover:text-foreground"
                  >
                    {expanded
                      ? planeText("收起", "Show less")
                      : planeText(`显示全部 (${group.values.length})`, `Show all (${group.values.length})`)}
                  </button>
                )}
              </section>
            );
          })
        )}
      </div>

      {activeFilterCount > 0 && (
        <div className="shrink-0 border-t px-2 py-1.5">
          <Button variant="ghost" size="sm" className="h-7 w-full text-xs" onClick={onClear}>
            {planeText("清除筛选", "Clear filters")}
          </Button>
        </div>
      )}
    </div>
  );
}

function StructuredPlaneFilters({
  plane,
  filters,
  onChange,
}: {
  plane: AssetPlaneKind;
  filters: FilterState;
  onChange: (next: FilterState) => void;
}) {
  const setText = (key: StructuredFilterKey, value: string) => {
    const trimmed = value.trim();
    onChange({ ...filters, [key]: trimmed || undefined });
  };
  const selectedSyncStatus = SYNC_STATUS_FILTER_OPTIONS.some(
    (option) => option.value !== "all" && option.value === filters.syncStatus,
  )
    ? (filters.syncStatus ?? "all")
    : "all";
  const textField = (key: StructuredFilterKey, label: string, placeholder: string) => (
    <label
      key={key}
      className="group flex h-8 min-w-0 items-center overflow-hidden rounded-lg border border-border/70 bg-background/50 transition-colors focus-within:border-primary/45 focus-within:bg-background hover:border-border"
    >
      <span
        className="flex h-full w-[68px] shrink-0 items-center border-border/60 border-r px-2 font-medium text-[10px] text-muted-foreground"
        title={label}
      >
        {label}
      </span>
      <Input
        value={typeof filters[key] === "string" ? filters[key] : ""}
        onChange={(event) => setText(key, event.target.value)}
        placeholder={placeholder}
        className="h-8 min-w-0 flex-1 rounded-none border-0 bg-transparent px-2 font-mono text-[11px] shadow-none focus-visible:border-0 focus-visible:ring-0 md:text-[11px] dark:bg-transparent"
      />
    </label>
  );

  return (
    <div className="space-y-3">
      <section className="space-y-1">
        <h3 className="flex items-center gap-1.5 px-1 pb-1 font-medium text-[10px] text-muted-foreground uppercase tracking-wide">
          <SlidersHorizontalIcon className="size-3 shrink-0" />
          <span>{planeText("精确筛选", "Exact filters")}</span>
        </h3>
        <div className="space-y-1">
          {plane === "intranet" ? (
            <>
              {textField("operatingSystem", planeText("操作系统", "OS"), "Windows Server 2022")}
              {textField("hostname", planeText("主机名", "Hostname"), "DC01")}
              {textField("fqdn", "FQDN", "dc01.corp.test")}
              {textField("workgroupName", planeText("工作组", "Workgroup"), "WORKGROUP")}
              {textField("missingFields", planeText("缺失字段", "Missing field"), "owner")}
              {textField("ip", "IP", "10.0.0.10")}
            </>
          ) : (
            <>
              {textField("tenantId", planeText("租户 ID", "Tenant ID"), "00000000-…")}
              {textField("serviceProvider", planeText("服务商", "Provider"), "microsoft")}
              {textField("cloudEnvironment", planeText("云环境", "Environment"), "global")}
              <div className="group flex h-8 min-w-0 items-center overflow-hidden rounded-lg border border-border/70 bg-background/50 transition-colors focus-within:border-primary/45 focus-within:bg-background hover:border-border">
                <span className="flex h-full w-[68px] shrink-0 items-center border-border/60 border-r px-2 font-medium text-[10px] text-muted-foreground">
                  {planeText("同步状态", "Sync")}
                </span>
                <Select
                  value={selectedSyncStatus}
                  onValueChange={(value) => setText("syncStatus", value === "all" ? "" : value)}
                >
                  <SelectTrigger
                    aria-label={planeText("同步状态", "Sync status")}
                    className="h-8 w-full min-w-0 flex-1 rounded-none border-0 bg-transparent px-2 text-[11px] shadow-none hover:bg-muted/30 focus-visible:border-0 focus-visible:ring-0 data-[state=open]:border-0 data-[state=open]:bg-muted/30 data-[state=open]:ring-0 dark:bg-transparent dark:hover:bg-muted/30 [&_svg]:size-3"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper" align="start" sideOffset={4} className="p-1">
                    {SYNC_STATUS_FILTER_OPTIONS.map((option) => (
                      <SelectItem
                        key={option.value}
                        value={option.value}
                        className="min-h-7 gap-1.5 py-1 pr-7 pl-2 text-[11px]"
                      >
                        <span className={cn("size-1.5 shrink-0 rounded-full", option.dot)} />
                        <span>{option.label}</span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </>
          )}
        </div>
      </section>
      <section className="space-y-1">
        <h3 className="flex items-center gap-1.5 px-1 pb-1 font-medium text-[10px] text-muted-foreground uppercase tracking-wide">
          <WaypointsIcon className="size-3" />
          <span>{planeText("关联", "Relations")}</span>
        </h3>
        <div className="space-y-px">
          {(
            [
              { value: "true", label: planeText("仅有关联", "Only with relations") },
              { value: "false", label: planeText("仅无关联", "Only without relations") },
            ] as const
          ).map((option) => {
            const selected = filters.hasRelation === (option.value === "true");
            return (
              <button
                key={option.value}
                type="button"
                aria-pressed={selected}
                onClick={() => onChange({ ...filters, hasRelation: selected ? undefined : option.value === "true" })}
                className={cn(
                  "flex w-full items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-xs transition-colors",
                  selected ? "bg-primary/10 text-primary" : "hover:bg-muted/70",
                )}
              >
                <ChevronRightIcon
                  className={cn("size-3 shrink-0", selected ? "text-primary" : "text-muted-foreground/50")}
                />
                <span className="min-w-0 flex-1 truncate">{option.label}</span>
              </button>
            );
          })}
        </div>
      </section>
    </div>
  );
}

function facetFilterKey(key: string): keyof FilterState {
  switch (key) {
    case "join_state":
      return "joinState";
    case "domain":
      return "domain";
    case "facet_a":
      return "facetA";
    case "facet_b":
      return "facetB";
    case "source":
      return "source";
    case "completeness":
      return "missing";
    case "tag":
      return "tag";
    case "freshness":
      return "freshness";
    case "relation_kind":
      return "relationKind";
    default:
      return "domain";
  }
}

function isFacetSelected(filters: FilterState, key: string, value: string): boolean {
  const filterKey = facetFilterKey(key);
  if (filterKey === "missing") return filters.missing === (value === "true");
  if (filterKey === "hasRelation") return filters.hasRelation === (value === "true");
  return filters[filterKey] === value;
}
