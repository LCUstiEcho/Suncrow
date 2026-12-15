"use client";

import * as React from "react";

import {
  ArrowRightIcon,
  Building2Icon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CircleAlertIcon,
  Clock3Icon,
  CloudIcon,
  DatabaseIcon,
  NetworkIcon,
  PlugZapIcon,
  RefreshCwIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  TriangleAlertIcon,
  WaypointsIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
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
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type {
  AssetOwnerScope,
  AssetPlaneCapability,
  AssetPlaneDetail,
  AssetPlaneFacetGroup,
  AssetPlaneItem,
  AssetPlaneKind,
  AssetPlaneList,
  AssetPlaneOverview,
  Company,
} from "@/lib/types";
import { cn } from "@/lib/utils";

import { planeText } from "./asset-plane-i18n";
import {
  buildPlaneSummaryCards,
  capabilityLabel,
  capabilityStateMeta,
  isCapabilitySettled,
  joinStateLabel,
  type PlaneSummaryCard,
  planeHasConfiguredSource,
  planeTypeIcon,
  planeTypeLabel,
  planeTypes,
  sourceLabel,
  statusTone,
} from "./asset-plane-shared";

type FilterState = {
  joinState?: string;
  domain?: string;
  facetA?: string;
  facetB?: string;
  source?: string;
  missing?: boolean;
};

const PAGE_SIZES = [25, 50, 100];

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
};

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

function typeCount(type: string, counts: Record<string, number>): number {
  if (type === "all") {
    const total = counts.total;
    if (Number.isFinite(total)) return total;
    return Object.entries(counts)
      .filter(
        ([key]) => key !== "total" && key !== "domain_controller" && key !== "ad_identity" && key !== "local_identity",
      )
      .reduce((sum, [, value]) => sum + value, 0);
  }
  return counts[type] ?? 0;
}

function facetTitle(group: AssetPlaneFacetGroup): string {
  if (group.key === "completeness") return planeText("补全状态", "Completeness");
  if (group.key === "join_state") return planeText("加域状态", "Join state");
  const zh = FACET_LABEL_ZH[group.label];
  return zh ? planeText(zh, group.label) : group.label;
}

function facetValueLabel(group: AssetPlaneFacetGroup, value: string): string {
  if (group.key === "join_state") return joinStateLabel(value);
  if (group.key === "completeness") {
    return value === "true" ? planeText("待补全", "Pending fields") : planeText("完整", "Complete");
  }
  if (group.key === "source") return sourceLabel(value);
  if (!value) return planeText("未填写", "Empty");
  return value;
}

function fieldLabel(key: string): string {
  return FIELD_LABELS[key] ?? key.replaceAll("_", " ");
}

function formatFieldValue(value: unknown): string {
  if (value == null) return "";
  if (typeof value === "boolean") return value ? planeText("是", "Yes") : planeText("否", "No");
  if (Array.isArray(value)) {
    return value
      .map((item) => (typeof item === "object" ? JSON.stringify(item) : String(item)))
      .filter(Boolean)
      .join(", ");
  }
  if (typeof value === "object") return JSON.stringify(value);
  return String(value);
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
    () => (type && type !== "all" && types.some((item) => item.key === type) ? type : "all"),
    [type, types],
  );
  const [overview, setOverview] = React.useState<AssetPlaneOverview | null>(null);
  const [overviewLoading, setOverviewLoading] = React.useState(true);
  const [list, setList] = React.useState<AssetPlaneList | null>(null);
  const [listLoading, setListLoading] = React.useState(true);
  const [queryInput, setQueryInput] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [filters, setFilters] = React.useState<FilterState>({});
  const [page, setPage] = React.useState(0);
  const [pageSize, setPageSize] = React.useState(25);
  const [refreshTick, setRefreshTick] = React.useState(0);
  const [expandedFacets, setExpandedFacets] = React.useState<Set<string>>(() => new Set());
  const [selectedRefId, setSelectedRefId] = React.useState<number | null>(null);
  const [detail, setDetail] = React.useState<AssetPlaneDetail | null>(null);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [capabilityDialog, setCapabilityDialog] = React.useState<AssetPlaneCapability | null>(null);
  const [reassignOpen, setReassignOpen] = React.useState(false);
  const [reassignTarget, setReassignTarget] = React.useState(ownerScope);
  const [reassigning, setReassigning] = React.useState(false);
  const requestSeq = React.useRef(0);

  // biome-ignore lint/correctness/useExhaustiveDependencies: plane or owner scope changes reset local view state.
  React.useEffect(() => {
    setQueryInput("");
    setQuery("");
    setFilters({});
    setPage(0);
    setSelectedRefId(null);
    setDetail(null);
    setExpandedFacets(new Set());
  }, [plane, ownerScope]);

  const previousType = React.useRef(effectiveType);
  React.useEffect(() => {
    if (previousType.current !== effectiveType) {
      previousType.current = effectiveType;
      setFilters({});
      setPage(0);
    }
  }, [effectiveType]);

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
        missing: filters.missing,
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
  }, [plane, ownerScope, effectiveType, query, filters, page, pageSize, refreshTick]);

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
        if (!cancelled) setDetail(data);
      })
      .catch((error) => {
        if (cancelled) return;
        setSelectedRefId(null);
        setDetail(null);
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
  }, [plane, ownerScope, selectedRefId, refreshTick]);

  const counts = overview?.counts ?? {};
  const capabilities = overview?.capabilities ?? [];

  const activeFilterCount = React.useMemo(
    () => Object.values(filters).filter((value) => value !== undefined && value !== "" && value !== false).length,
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
    const next =
      current === "unassigned" || current === "all"
        ? companies[0]
          ? `company:${companies[0].id}`
          : "unassigned"
        : current;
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
      refresh();
    } catch (error) {
      toast.error(
        planeText("调整归属失败：", "Failed to update ownership: ") + String((error as Error)?.message ?? error),
      );
    } finally {
      setReassigning(false);
    }
  };

  const currentOwnerLabel = React.useMemo(() => {
    if (overview?.owner_scope.kind === "unassigned") return planeText("未归属", "Unassigned");
    if (overview?.owner_scope.kind === "all") return planeText("全部企业", "All companies");
    if (overview?.owner_scope.company_name) return overview.owner_scope.company_name;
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
  const items = list?.items ?? [];
  const total = list?.total ?? 0;
  const lastPage = Math.max(0, Math.ceil(total / pageSize) - 1);
  const firstItem = total === 0 ? 0 : page * pageSize + 1;
  const lastItem = total === 0 ? 0 : Math.min(total, page * pageSize + items.length);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        {summaryCards.map((card) => (
          <SummaryCard
            key={card.key}
            card={card}
            loading={overviewLoading && !overview}
            onClick={() => onTypeChange(effectiveType === card.nextType ? "" : card.nextType)}
          />
        ))}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <div className="flex flex-wrap items-center gap-1">
          {types.map((item) => {
            const active = effectiveType === item.key;
            const count = list ? typeCount(item.key, counts) : null;
            const Icon = item.icon;
            const showCount =
              count != null && (count > 0 || (item.key !== "all" && hasActiveSource) || item.key === "all");
            return (
              <button
                key={item.key}
                type="button"
                onClick={() => onTypeChange(item.key === "all" ? "" : item.key)}
                className={cn(
                  "inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition-colors",
                  active
                    ? "border-primary/35 bg-primary/8 text-foreground"
                    : "border-transparent text-muted-foreground hover:bg-muted/50 hover:text-foreground",
                )}
              >
                <Icon className={cn("size-3.5", active && "text-primary")} />
                {item.label}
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
        <div className="ml-auto flex min-w-[220px] flex-1 items-center justify-end gap-2 sm:max-w-xl">
          <div className="relative w-full max-w-md">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={queryInput}
              onChange={(event) => setQueryInput(event.target.value)}
              placeholder={planeMeta.search}
              className="h-9 bg-background pl-8 pr-8"
              aria-label={planeText("搜索资产", "Search assets")}
            />
            {queryInput && (
              <button
                type="button"
                onClick={() => setQueryInput("")}
                className="absolute top-1/2 right-2.5 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                aria-label={planeText("清除搜索", "Clear search")}
              >
                <XIcon className="size-3.5" />
              </button>
            )}
          </div>
          <Button variant="outline" size="sm" className="h-9 shrink-0" onClick={refresh}>
            <RefreshCwIcon className={cn("size-3.5", (listLoading || overviewLoading) && "animate-spin")} />
          </Button>
        </div>
      </div>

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
        </span>
      </div>

      <div className="flex min-h-0 min-w-0 flex-1 gap-3">
        <aside className="hidden w-52 shrink-0 flex-col overflow-hidden rounded-xl border border-border/70 bg-muted/15 md:flex">
          <div className="flex items-center justify-between gap-2 border-b px-3 py-2.5">
            <span className="flex items-center gap-1.5 font-medium text-xs">
              <SlidersHorizontalIcon className="size-3.5 text-muted-foreground" />
              {planeText("筛选", "Filters")}
              {activeFilterCount > 0 && (
                <Badge variant="secondary" className="h-4 px-1.5 text-[10px] tabular-nums">
                  {activeFilterCount}
                </Badge>
              )}
            </span>
            {activeFilterCount > 0 && (
              <button
                type="button"
                onClick={clearFilters}
                className="text-[11px] text-muted-foreground hover:text-foreground"
              >
                {planeText("清除", "Clear")}
              </button>
            )}
          </div>
          <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-2.5 py-3">
            {facetGroups.length === 0 ? (
              <p className="px-1 py-6 text-center text-muted-foreground text-xs">
                {listLoading ? planeText("加载筛选项…", "Loading filters…") : planeText("暂无筛选项", "No filters yet")}
              </p>
            ) : (
              facetGroups.map((group) => {
                const expanded = expandedFacets.has(group.key);
                const visibleValues = expanded ? group.values : group.values.slice(0, 8);
                return (
                  <div key={group.key}>
                    <div className="mb-1 flex items-center justify-between gap-2 px-1 text-[11px] text-muted-foreground">
                      <span className="truncate">{facetTitle(group)}</span>
                      <span className="font-mono text-[10px] tabular-nums opacity-70">{group.values.length}</span>
                    </div>
                    <div className="space-y-0.5">
                      {visibleValues.map((option) => {
                        const selected = isFacetSelected(filters, group.key, option.value);
                        return (
                          <button
                            key={`${group.key}:${option.value}`}
                            type="button"
                            onClick={() => toggleFilter(facetFilterKey(group.key), option.value)}
                            className={cn(
                              "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors",
                              selected
                                ? "bg-primary/10 text-foreground"
                                : "text-muted-foreground hover:bg-background/70 hover:text-foreground",
                            )}
                          >
                            <span className="min-w-0 flex-1 truncate" title={facetValueLabel(group, option.value)}>
                              {facetValueLabel(group, option.value)}
                            </span>
                            <span className="text-[10px] text-muted-foreground tabular-nums">{option.count}</span>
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
                        className="mt-1 px-2 text-[11px] text-muted-foreground hover:text-foreground"
                      >
                        {expanded
                          ? planeText("收起", "Show less")
                          : planeText(`显示全部 (${group.values.length})`, `Show all (${group.values.length})`)}
                      </button>
                    )}
                  </div>
                );
              })
            )}
          </div>
        </aside>

        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-xl border border-border/70 bg-card">
          <div className="flex items-center justify-between gap-2 border-b px-3 py-2">
            <div className="flex min-w-0 items-center gap-2">
              <planeMeta.icon className="size-4 shrink-0 text-primary" />
              <span className="truncate font-medium text-sm">
                {effectiveType === "all"
                  ? planeMeta.title
                  : planeTypeLabel(plane, effectiveType) + planeText(" · ", " · ") + currentOwnerLabel}
              </span>
              {activeFilterCount > 0 && (
                <Button variant="ghost" size="sm" className="h-7 px-2 text-xs md:hidden" onClick={clearFilters}>
                  {planeText("清除筛选", "Clear filters")}
                </Button>
              )}
            </div>
            <span className="shrink-0 text-muted-foreground text-xs tabular-nums">
              {listLoading ? planeText("加载中…", "Loading…") : `${firstItem}-${lastItem} / ${total}`}
            </span>
          </div>

          <div className="min-h-0 flex-1 overflow-auto">
            {listLoading && !list ? (
              <div className="space-y-2 p-3">
                {Array.from({ length: 8 }).map((_, index) => (
                  <Skeleton key={index} className="h-11 w-full rounded-lg" />
                ))}
              </div>
            ) : items.length === 0 ? (
              <EmptyPlaneState
                plane={plane}
                hasActiveSource={hasActiveSource}
                hasQuery={Boolean(query.trim())}
                activeFilterCount={activeFilterCount}
                capabilities={capabilities}
                onClear={clearFilters}
                onInspectCapability={() => setCapabilityDialog(capabilities[0] ?? null)}
              />
            ) : (
              <Table containerClassName="overflow-visible">
                <TableHeader className="sticky top-0 z-10 bg-card shadow-[inset_0_-1px_0_var(--border)]">
                  <TableRow className="hover:bg-transparent">
                    {columns.map((column) => (
                      <TableHead key={column.key} className="h-9 bg-card px-3 text-[11px] text-muted-foreground">
                        {column.label}
                      </TableHead>
                    ))}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((item) => (
                    <TableRow
                      key={item.ref_id}
                      tabIndex={0}
                      onClick={() => setSelectedRefId(item.ref_id)}
                      onKeyDown={(event) => {
                        if (event.key === "Enter" || event.key === " ") {
                          event.preventDefault();
                          setSelectedRefId(item.ref_id);
                        }
                      }}
                      className="cursor-pointer focus-visible:bg-muted/50 focus-visible:outline-none"
                    >
                      {columns.map((column) => (
                        <TableCell key={column.key} className={cn("px-3 py-2.5", column.className)}>
                          <PlaneTableCell plane={plane} column={column.key} item={item} />
                        </TableCell>
                      ))}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 border-t px-3 py-2 text-xs">
            <span className="text-muted-foreground">
              {planeText("共 ", "Total ")}
              <span className="font-medium text-foreground tabular-nums">{total}</span>
              {planeText(" 项", " items")}
            </span>
            <div className="flex items-center gap-2">
              <NativeSelect
                size="sm"
                value={String(pageSize)}
                onChange={(event) => {
                  setPageSize(Number(event.target.value));
                  setPage(0);
                }}
                aria-label={planeText("每页数量", "Page size")}
              >
                {PAGE_SIZES.map((size) => (
                  <NativeSelectOption key={size} value={String(size)}>
                    {size}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              <Button
                variant="outline"
                size="icon-sm"
                disabled={page <= 0 || listLoading}
                onClick={() => setPage((value) => Math.max(0, value - 1))}
                aria-label={planeText("上一页", "Previous page")}
              >
                <ChevronLeftIcon className="size-3.5" />
              </Button>
              <span className="min-w-16 text-center text-muted-foreground tabular-nums">
                {page + 1} / {lastPage + 1}
              </span>
              <Button
                variant="outline"
                size="icon-sm"
                disabled={page >= lastPage || listLoading}
                onClick={() => setPage((value) => Math.min(lastPage, value + 1))}
                aria-label={planeText("下一页", "Next page")}
              >
                <ChevronRightIcon className="size-3.5" />
              </Button>
            </div>
          </div>
        </div>
      </div>

      <Sheet
        open={selectedRefId != null}
        onOpenChange={(open) => {
          if (!open) {
            setSelectedRefId(null);
            setDetail(null);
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
            </div>
            <SheetDescription className="truncate">
              {detail?.item.secondary || detail?.item.summary || planeMeta.description}
            </SheetDescription>
          </SheetHeader>
          <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-5 pb-5">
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
                canReassign={Boolean(companies.length) || ownerScope !== "unassigned"}
              />
            ) : null}
          </div>
        </SheetContent>
      </Sheet>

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
              <NativeSelect
                className="w-full"
                value={reassignTarget}
                onChange={(event) => setReassignTarget(event.target.value)}
              >
                <NativeSelectOption value="unassigned">{planeText("未归属", "Unassigned")}</NativeSelectOption>
                {companies.map((company) => (
                  <NativeSelectOption key={company.id} value={`company:${company.id}`}>
                    {company.name}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
            {ownerScope === "unassigned" && companies.length === 0 && (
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
                reassignTarget === ownerScope ||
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
      className="group flex min-h-[104px] items-start gap-3 rounded-xl border border-border/70 bg-card p-3 text-left transition-colors hover:border-foreground/20 hover:bg-muted/20"
    >
      <span className={cn("flex size-9 shrink-0 items-center justify-center rounded-xl", card.tone)}>
        <Icon className="size-4" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex items-center justify-between gap-2">
          <span className="text-muted-foreground text-xs">{card.label}</span>
          <ArrowRightIcon className="size-3.5 text-muted-foreground/40 transition-transform group-hover:translate-x-0.5 group-hover:text-foreground" />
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
}: {
  plane: AssetPlaneKind;
  hasActiveSource: boolean;
  hasQuery: boolean;
  activeFilterCount: number;
  capabilities: AssetPlaneCapability[];
  onClear: () => void;
  onInspectCapability: () => void;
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
          <Button variant="outline" size="sm" onClick={onInspectCapability}>
            <PlugZapIcon className="size-3.5" />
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

function DetailBody({
  detail,
  ownerLabel,
  onReassign,
  canReassign,
}: {
  detail: AssetPlaneDetail;
  ownerLabel: string;
  onReassign: () => void;
  canReassign: boolean;
}) {
  const item = detail.item;
  const fields = Object.entries(detail.fields).filter(
    ([key, value]) =>
      !SKIP_DETAIL_FIELDS.has(key) &&
      value != null &&
      !(typeof value === "string" && value.trim() === "") &&
      !(Array.isArray(value) && value.length === 0),
  );
  const missingFields = item.missing_fields ?? [];
  return (
    <>
      <div className="space-y-3 pt-4">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="outline" className={statusTone(item.status)}>
            {item.status === "active" ? planeText("活跃", "Active") : item.status}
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
        </div>
        {item.summary && <p className="text-muted-foreground text-xs leading-relaxed">{item.summary}</p>}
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

      {missingFields.length > 0 && (
        <section className="rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-3 py-2.5">
          <div className="mb-1.5 flex items-center gap-1.5 font-medium text-amber-700 text-xs dark:text-amber-400">
            <TriangleAlertIcon className="size-3.5" />
            {planeText("待补全字段", "Fields pending completion")}
          </div>
          <div className="flex flex-wrap gap-1.5">
            {missingFields.map((field) => (
              <Badge
                key={field}
                variant="outline"
                className="border-amber-500/25 bg-background/50 text-[10px] font-normal"
              >
                {fieldLabel(field)}
              </Badge>
            ))}
          </div>
        </section>
      )}

      {fields.length > 0 && (
        <section>
          <h3 className="mb-2 font-medium text-muted-foreground text-xs">{planeText("资产字段", "Asset fields")}</h3>
          <dl className="grid gap-2 sm:grid-cols-2">
            {fields.map(([key, value]) => {
              const text = formatFieldValue(value);
              if (!text) return null;
              const wide = text.length > 56 || key === "banner" || key === "redirect_uris";
              return (
                <div
                  key={key}
                  className={cn("rounded-lg border border-border/70 bg-muted/15 px-3 py-2", wide && "sm:col-span-2")}
                >
                  <dt className="text-[10px] text-muted-foreground uppercase tracking-wide">{fieldLabel(key)}</dt>
                  <dd className="mt-0.5 break-words text-xs leading-relaxed">{text}</dd>
                </div>
              );
            })}
          </dl>
        </section>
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
          {planeText("关系", "Relations")}
          <span className="ml-1.5 font-mono text-[10px] opacity-70">{detail.relations.length}</span>
        </h3>
        {detail.relations.length === 0 ? (
          <p className="rounded-lg border border-dashed bg-muted/10 px-3 py-3 text-muted-foreground text-xs">
            {planeText("暂未建立跨对象关系。", "No relations recorded yet.")}
          </p>
        ) : (
          <div className="space-y-1.5">
            {detail.relations.map((relation, index) => (
              <div
                key={`${relation.other_ref_id}:${relation.relation_kind}:${index}`}
                className="rounded-lg border border-border/70 bg-muted/10 px-3 py-2 text-xs"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="flex min-w-0 items-center gap-1.5">
                    <WaypointsIcon className="size-3.5 shrink-0 text-muted-foreground" />
                    <span className="truncate font-medium">{relation.relation_kind}</span>
                  </span>
                  <Badge variant="outline" className="text-[10px] font-normal">
                    {relation.state}
                  </Badge>
                </div>
                <div className="mt-1 flex flex-wrap items-center gap-1.5 text-muted-foreground text-[11px]">
                  <span>{relation.endpoint_role === "outgoing" ? "→" : "←"}</span>
                  <span>
                    {planeTypeLabel(relation.other_plane === "cloud" ? "cloud" : "intranet", relation.other_kind)}
                  </span>
                  <span className="truncate text-foreground">{relation.other_name}</span>
                  <span>· {relation.other_plane}</span>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>
    </>
  );
}

type ColumnDef = { key: string; label: string; className?: string };

function columnsFor(plane: AssetPlaneKind, type: string): ColumnDef[] {
  const col = {
    asset: { key: "asset", label: planeText("资产", "Asset"), className: "min-w-[220px] max-w-[360px]" },
    kind: { key: "kind", label: planeText("类型", "Type") },
    join: { key: "join", label: planeText("加域状态", "Join state") },
    domain: { key: "domain", label: planeText("AD域 / 工作组", "Domain / workgroup") },
    scope: { key: "scope", label: planeText("范围 / 位置", "Scope / location") },
    summary: { key: "summary", label: planeText("关键摘要", "Summary"), className: "min-w-[220px] max-w-[420px]" },
    lastSeen: { key: "lastSeen", label: planeText("最近发现", "Last seen") },
    secondary: { key: "secondary", label: planeText("标识", "Identifier") },
  } satisfies Record<string, ColumnDef>;
  if (plane === "intranet") {
    switch (type) {
      case "host":
        return [col.asset, col.join, col.domain, col.scope, col.summary, col.lastSeen];
      case "ad_domain":
        return [
          col.asset,
          { key: "scope", label: planeText("所属林", "Forest") },
          col.secondary,
          col.summary,
          col.lastSeen,
        ];
      case "identity":
        return [
          col.asset,
          { key: "subtype", label: planeText("来源", "Source") },
          col.domain,
          col.scope,
          col.summary,
          col.lastSeen,
        ];
      case "service":
      case "app":
      case "endpoint":
        return [col.asset, col.secondary, col.domain, col.scope, col.summary, col.lastSeen];
      default:
        return [col.asset, col.kind, col.join, col.scope, col.summary, col.lastSeen];
    }
  }
  switch (type) {
    case "aad_tenant":
      return [
        col.asset,
        col.secondary,
        { key: "domain", label: planeText("验证域名", "Verified domain") },
        col.summary,
        col.lastSeen,
      ];
    case "identity_principal":
      return [col.asset, col.secondary, col.scope, col.summary, col.lastSeen];
    case "app_sp":
      return [col.asset, col.secondary, col.scope, col.summary, col.lastSeen];
    case "device":
      return [col.asset, col.secondary, col.scope, col.summary, col.lastSeen];
    default:
      return [col.asset, col.kind, col.scope, col.summary, col.lastSeen];
  }
}

function PlaneTableCell({ plane, column, item }: { plane: AssetPlaneKind; column: string; item: AssetPlaneItem }) {
  switch (column) {
    case "asset": {
      const Icon = planeTypeIcon(plane, item.kind);
      return (
        <div className="flex min-w-0 items-start gap-2">
          <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg bg-muted/50 text-muted-foreground">
            <Icon className="size-3.5" />
          </span>
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="truncate font-medium text-xs" title={item.name}>
                {item.name}
              </span>
              {item.has_missing && (
                <TriangleAlertIcon
                  className="size-3 shrink-0 text-amber-500"
                  aria-label={planeText("待补全", "Pending fields")}
                />
              )}
            </div>
            {item.secondary && item.secondary !== item.name && (
              <div className="truncate text-[11px] text-muted-foreground" title={item.secondary}>
                {item.secondary}
              </div>
            )}
          </div>
        </div>
      );
    }
    case "kind":
      return (
        <Badge variant="outline" className="text-[10px] font-normal">
          {planeTypeLabel(plane, item.kind)}
        </Badge>
      );
    case "join":
      return item.join_state ? (
        <Badge variant="outline" className="text-[10px] font-normal">
          {joinStateLabel(item.join_state)}
        </Badge>
      ) : (
        <span className="text-muted-foreground text-xs">{planeText("未采集", "Not collected")}</span>
      );
    case "subtype":
      return (
        <Badge variant="outline" className="text-[10px] font-normal">
          {item.subtype ? item.subtype : planeTypeLabel(plane, item.kind)}
        </Badge>
      );
    case "secondary":
      return (
        <span className="font-mono text-[11px] text-muted-foreground">{item.secondary ? item.secondary : "—"}</span>
      );
    case "domain":
      return item.domain ? (
        <span className="text-xs">{item.domain}</span>
      ) : (
        <span className="text-muted-foreground text-xs">{planeText("未采集", "Not collected")}</span>
      );
    case "scope":
      return item.scope ? (
        <span className="text-xs" title={item.scope}>
          {item.scope}
        </span>
      ) : (
        <span className="text-muted-foreground text-xs">—</span>
      );
    case "summary":
      return (
        <span className="block truncate text-xs text-muted-foreground" title={item.summary ? item.summary : ""}>
          {item.summary ? item.summary : "—"}
        </span>
      );
    case "lastSeen":
      return (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatShortDateTime(item.last_seen, { seconds: false, empty: "—" })}
        </span>
      );
    default:
      return null;
  }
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
    default:
      return "domain";
  }
}

function isFacetSelected(filters: FilterState, key: string, value: string): boolean {
  const filterKey = facetFilterKey(key);
  if (filterKey === "missing") return filters.missing === (value === "true");
  return filters[filterKey] === value;
}
