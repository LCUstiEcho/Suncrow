"use client";

import * as React from "react";

import Link from "next/link";

import {
  BugIcon,
  ChevronRightIcon,
  FileTextIcon,
  FilterXIcon,
  GitMergeIcon,
  LayersIcon,
  PlusIcon,
  RefreshCwIcon,
  ScanEyeIcon,
  SearchIcon,
} from "lucide-react";
import { toast } from "sonner";

import { StatCard } from "@/components/stat-card";
import { StatusBadge, ToneDot } from "@/components/status-badge";
import { StatusSelectItem } from "@/components/status-select-item";
import { TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { statusMeta, type Tone, toneText } from "@/lib/status";
import type {
  FindingCase,
  FindingCaseGlobalStats,
  FindingCaseSuggestion,
  FindingStatus,
  FindingTaskOption,
  Severity,
  VerificationStatus,
} from "@/lib/types";
import { cn } from "@/lib/utils";
import { useAuth } from "@/providers/auth-provider";
import { notifyExportJobsChanged } from "@/providers/export-jobs-provider";

import { FINDING_STATUSES, UNASSIGNED_TASK, VERIFICATION_META, VERIFICATION_STATUSES } from "./findings-table";
import { groupKindLabel, relationKindLabel, reportStatusLabel } from "./issue-labels";
import { IssueMergeDialog } from "./issue-merge-dialog";

function severityBadge(severity: Severity | "" | undefined) {
  if (!severity) return <Badge variant="outline">{t("Unrated")}</Badge>;
  return <StatusBadge domain="severity" value={severity} dot />;
}

type SuggestionChainStep = { finding_id?: number; role?: string; vulnclass?: string };

function suggestionChainSteps(chain: unknown): SuggestionChainStep[] {
  return Array.isArray(chain) ? (chain as SuggestionChainStep[]) : [];
}

const PAGE_SIZE_OPTIONS = [10, 20, 50];
const ISSUE_SEVERITIES: Severity[] = ["critical", "high", "medium", "low"];
const ISSUE_GROUP_KINDS = ["dedup", "same_root_cause", "composite", "mixed", "legacy"] as const;
const ISSUE_REPORT_STATES = ["dirty", "pending", "ready", "failed", "none"] as const;
const ISSUE_SORTS = ["recent", "severity", "members"] as const;
const ISSUE_REPORT_META: Record<(typeof ISSUE_REPORT_STATES)[number], { label: string; tone: Tone }> = {
  dirty: { label: t("Outdated"), tone: "amber" },
  pending: { label: t("Generating"), tone: "amber" },
  ready: { label: t("Ready"), tone: "green" },
  failed: { label: t("Failed"), tone: "red" },
  none: { label: t("Not generated"), tone: "slate" },
};
const ISSUE_STATE_META: Record<"active" | "dissolved", { label: string; tone: Tone }> = {
  active: { label: t("Active"), tone: "green" },
  dissolved: { label: t("Dissolved"), tone: "slate" },
};
const BATCH_ACTION_KEYS: Record<"recompute" | "regenerate" | "dissolve", string> = {
  recompute: "Recompute",
  regenerate: "Regenerate reports",
  dissolve: "Dissolve",
};

export function IssuesView({ company }: { company?: string }) {
  const { can } = useAuth();
  const canOperate = can("operate");
  const [state, setState] = React.useState<"active" | "dissolved" | "all">("active");
  const [severity, setSeverity] = React.useState<"all" | Severity>("all");
  const [groupKind, setGroupKind] = React.useState<"all" | (typeof ISSUE_GROUP_KINDS)[number]>("all");
  const [reportState, setReportState] = React.useState<"all" | (typeof ISSUE_REPORT_STATES)[number]>("all");
  const [sort, setSort] = React.useState<(typeof ISSUE_SORTS)[number]>("recent");
  const [findingStatus, setFindingStatus] = React.useState<"all" | FindingStatus>("all");
  const [verificationStatus, setVerificationStatus] = React.useState<"all" | VerificationStatus>("all");
  const [vulnclass, setVulnclass] = React.useState("all");
  const [task, setTask] = React.useState("all");
  const [vulnclasses, setVulnclasses] = React.useState<string[]>([]);
  const [taskOptions, setTaskOptions] = React.useState<FindingTaskOption[]>([]);
  const [searchInput, setSearchInput] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [page, setPage] = React.useState(1);
  const [pageSize, setPageSize] = React.useState(20);
  const [items, setItems] = React.useState<FindingCase[]>([]);
  const [total, setTotal] = React.useState(0);
  const [stats, setStats] = React.useState<FindingCaseGlobalStats | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [loaded, setLoaded] = React.useState(false);
  const [reloadKey, setReloadKey] = React.useState(0);
  const [openParam, setOpenParam] = useQueryState("open", "");
  const expanded = openParam && /^\d+$/.test(openParam) ? Number(openParam) : null;
  const [details, setDetails] = React.useState<Record<number, FindingCase>>({});
  const [detailLoading, setDetailLoading] = React.useState<number | null>(null);
  const [createOpen, setCreateOpen] = React.useState(false);
  const [suggestions, setSuggestions] = React.useState<FindingCaseSuggestion[]>([]);
  const [decidingId, setDecidingId] = React.useState<number | null>(null);
  const [ruleAutoAccept, setRuleAutoAccept] = React.useState(false);
  const [ruleBusy, setRuleBusy] = React.useState(false);
  const [memberPage, setMemberPage] = React.useState(1);
  const [memberPageSize, setMemberPageSize] = React.useState(5);
  const [reconcileBusy, setReconcileBusy] = React.useState(false);
  const [selectedIds, setSelectedIds] = React.useState<number[]>([]);
  const [batchBusy, setBatchBusy] = React.useState(false);
  const [batchDissolveOpen, setBatchDissolveOpen] = React.useState(false);
  const [batchReason, setBatchReason] = React.useState("");
  const [exportOpen, setExportOpen] = React.useState(false);
  const [exportFormat, setExportFormat] = React.useState<"json" | "md-single" | "md-zip">("json");
  const [exporting, setExporting] = React.useState(false);
  const [severityEdit, setSeverityEdit] = React.useState<{
    issue: FindingCase;
    severity: Severity;
    rationale: string;
  } | null>(null);
  const [severitySaving, setSeveritySaving] = React.useState(false);

  React.useEffect(() => {
    api
      .getFindingCaseRuleSettings()
      .then((s) => setRuleAutoAccept(Boolean(s.auto_accept)))
      .catch(() => undefined);
  }, []);

  React.useEffect(() => {
    let cancelled = false;
    api
      .findingStats(company ? { company } : {})
      .then((s) => {
        if (cancelled) return;
        setVulnclasses(s.vulnclasses ?? []);
        setTaskOptions(s.tasks ?? []);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [company]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: opening another issue resets member pagination.
  React.useEffect(() => {
    setMemberPage(1);
    setMemberPageSize(5);
  }, [openParam]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: filters and pagination reset the batch selection.
  React.useEffect(() => {
    setSelectedIds([]);
  }, [
    state,
    severity,
    groupKind,
    reportState,
    findingStatus,
    verificationStatus,
    vulnclass,
    task,
    sort,
    query,
    company,
    page,
    pageSize,
  ]);

  React.useEffect(() => {
    const timer = window.setTimeout(() => setQuery(searchInput.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: reloadKey is an explicit manual-refresh trigger.
  React.useEffect(() => {
    let cancelled = false;
    setLoading(true);
    const base: {
      company?: string;
      severity?: string;
      group_kind?: string;
      report_state?: string;
      status?: string;
      verification_status?: string;
      vulnclass?: string;
      task_id?: string;
      q?: string;
    } = {};
    if (company) base.company = company;
    if (severity !== "all") base.severity = severity;
    if (groupKind !== "all") base.group_kind = groupKind;
    if (reportState !== "all") base.report_state = reportState;
    if (findingStatus !== "all") base.status = findingStatus;
    if (verificationStatus !== "all") base.verification_status = verificationStatus;
    if (vulnclass !== "all") base.vulnclass = vulnclass;
    if (task !== "all") base.task_id = task;
    if (query) base.q = query;
    const params: typeof base & { state?: string; sort: string; limit: number; offset: number } = {
      ...base,
      sort,
      limit: pageSize,
      offset: (page - 1) * pageSize,
    };
    if (state !== "all") params.state = state;
    Promise.all([
      api.listGlobalFindingCases(params),
      api.findingCaseGlobalStats(base),
      api.listFindingCaseSuggestions("pending").catch(() => []),
    ])
      .then(([list, st, suggestionRes]) => {
        if (cancelled) return;
        setItems(list.items ?? []);
        setTotal(list.total ?? 0);
        setStats(st);
        const suggestionList = Array.isArray(suggestionRes)
          ? suggestionRes
          : ((suggestionRes as { items?: FindingCaseSuggestion[] })?.items ?? []);
        setSuggestions(suggestionList);
      })
      .catch((e) => {
        if (!cancelled) toast.error(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (cancelled) return;
        setLoading(false);
        setLoaded(true);
      });
    return () => {
      cancelled = true;
    };
  }, [
    state,
    severity,
    groupKind,
    reportState,
    findingStatus,
    verificationStatus,
    vulnclass,
    task,
    sort,
    query,
    company,
    page,
    pageSize,
    reloadKey,
  ]);

  const detailRequest = React.useRef(0);
  const fetchDetail = React.useCallback((id: number) => {
    const request = ++detailRequest.current;
    setDetailLoading(id);
    api
      .getFindingCase(String(id))
      .then((c) => {
        if (request !== detailRequest.current) return;
        setDetails((prev) => ({ ...prev, [id]: c }));
      })
      .catch((e) => {
        if (request === detailRequest.current) toast.error(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (request === detailRequest.current) setDetailLoading(null);
      });
  }, []);

  const toggleExpand = (id: number) => {
    if (expanded === id) {
      detailRequest.current++;
      setDetailLoading(null);
      setOpenParam("");
      return;
    }
    setOpenParam(String(id));
    if (details[id]) return;
    fetchDetail(id);
  };

  // Cached case details can go stale after any mutation (suggestions, reconcile, severity,
  // batch actions): drop them and reload the currently expanded issue in place.
  const refresh = React.useCallback(() => {
    setDetails({});
    if (expanded !== null) fetchDetail(expanded);
    setReloadKey((k) => k + 1);
  }, [expanded, fetchDetail]);

  const filterQueryString = () => {
    const qs = new URLSearchParams();
    if (state !== "all") qs.set("state", state);
    if (company) qs.set("company", company);
    if (severity !== "all") qs.set("severity", severity);
    if (groupKind !== "all") qs.set("group_kind", groupKind);
    if (reportState !== "all") qs.set("report_state", reportState);
    if (findingStatus !== "all") qs.set("status", findingStatus);
    if (verificationStatus !== "all") qs.set("verification_status", verificationStatus);
    if (vulnclass !== "all") qs.set("vulnclass", vulnclass);
    if (task !== "all") qs.set("task_id", task);
    if (query) qs.set("q", query);
    qs.set("sort", sort);
    return qs.toString();
  };

  const runRuleScan = async () => {
    setRuleBusy(true);
    try {
      const res = await api.runFindingCaseRuleSuggestions();
      const total = res.created + res.composite_created;
      if (total === 0) {
        toast.info(t("No new suggestions"));
      } else {
        toast.success(
          t("New suggestions: {total} (base rule {rule}, composite {composite}; auto-accepted {auto})", {
            total,
            rule: res.created,
            composite: res.composite_created,
            auto: res.auto_accepted,
          }),
        );
      }
      refresh();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setRuleBusy(false);
    }
  };

  const toggleRuleAutoAccept = async (next: boolean) => {
    setRuleBusy(true);
    try {
      const res = await api.setFindingCaseRuleSettings(next);
      setRuleAutoAccept(Boolean(res.auto_accept));
      toast.success(t("Saved"));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setRuleBusy(false);
    }
  };

  const runReconcile = async () => {
    setReconcileBusy(true);
    try {
      const res = await api.runFindingCaseReconcile();
      toast.success(
        t("Reconciled {checked} issues, repaired {repaired}", { checked: res.checked, repaired: res.repaired }),
      );
      refresh();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setReconcileBusy(false);
    }
  };

  const toggleSelectIssue = (id: number, checked: boolean) => {
    setSelectedIds((prev) => {
      if (checked) return prev.includes(id) ? prev : [...prev, id];
      return prev.filter((v) => v !== id);
    });
  };

  const runBatch = async (action: "recompute" | "regenerate" | "dissolve", reason = "") => {
    if (selectedIds.length === 0) return;
    setBatchBusy(true);
    try {
      const res = await api.batchFindingCaseAction({ action, case_ids: selectedIds, reason });
      const actionLabel = t(BATCH_ACTION_KEYS[action]);
      if (res.failed === 0) {
        toast.success(
          t("Batch {action}: {succeeded} succeeded, {failed} failed", {
            action: actionLabel,
            succeeded: res.succeeded,
            failed: res.failed,
          }),
        );
        setSelectedIds([]);
      } else {
        const failedIds = new Set((res.errors ?? []).map((item) => item.case_id));
        // Keep only the failed cases selected so the user can retry them directly.
        setSelectedIds((prev) => (failedIds.size > 0 ? prev.filter((id) => failedIds.has(id)) : prev));
        const detail = (res.errors ?? [])
          .slice(0, 3)
          .map((item) => `#${item.case_id}: ${item.error}`)
          .join("; ");
        toast.warning(
          t("Batch {action}: {succeeded} succeeded, {failed} failed. Failed issues stay selected.", {
            action: actionLabel,
            succeeded: res.succeeded,
            failed: res.failed,
          }),
          detail ? { description: detail } : undefined,
        );
      }
      setBatchDissolveOpen(false);
      setBatchReason("");
      refresh();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBatchBusy(false);
    }
  };

  const submitIssueExport = async () => {
    setExporting(true);
    try {
      await api.startFindingIssueExportJob({ format: exportFormat, filters: filterQueryString() });
      notifyExportJobsChanged();
      toast.success(t("Export started"));
      setExportOpen(false);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setExporting(false);
    }
  };

  const decideSuggestion = async (id: number, accept: boolean) => {
    setDecidingId(id);
    try {
      if (accept) await api.acceptFindingCaseSuggestion(id);
      else await api.rejectFindingCaseSuggestion(id);
      refresh();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setDecidingId(null);
    }
  };

  const openSeverityDialog = (issue: FindingCase) => {
    setSeverityEdit({
      issue,
      severity: issue.severity || "low",
      rationale: "",
    });
  };

  const replaceIssue = (updated: FindingCase) => {
    setItems((prev) => prev.map((x) => (x.id === updated.id ? { ...x, ...updated } : x)));
    setDetails((prev) => (prev[updated.id] ? { ...prev, [updated.id]: { ...prev[updated.id], ...updated } } : prev));
  };

  const confirmIssueSeverity = async () => {
    if (!severityEdit) return;
    const rationale = severityEdit.rationale.trim();
    if (!rationale) return;
    setSeveritySaving(true);
    try {
      const updated = await api.confirmFindingCaseSeverity(String(severityEdit.issue.id), {
        severity: severityEdit.severity,
        rationale,
      });
      replaceIssue(updated);
      setSeverityEdit(null);
      toast.success(t("Severity confirmed"));
      refresh();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSeveritySaving(false);
    }
  };

  const revokeIssueSeverity = async () => {
    if (!severityEdit) return;
    setSeveritySaving(true);
    try {
      const updated = await api.resetFindingCaseSeverity(String(severityEdit.issue.id));
      replaceIssue(updated);
      setSeverityEdit(null);
      toast.success(t("Severity confirmation revoked"));
      refresh();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSeveritySaving(false);
    }
  };

  const activeFindingStatus = findingStatus === "all" ? null : statusMeta("finding", findingStatus);
  const activeVerification = verificationStatus === "all" ? null : VERIFICATION_META[verificationStatus];
  const activeIssueReport = reportState === "all" ? null : ISSUE_REPORT_META[reportState];
  const activeIssueState = state === "all" ? null : ISSUE_STATE_META[state];
  const hasIssueFilters =
    state !== "active" ||
    severity !== "all" ||
    groupKind !== "all" ||
    reportState !== "all" ||
    findingStatus !== "all" ||
    verificationStatus !== "all" ||
    vulnclass !== "all" ||
    task !== "all" ||
    query !== "";
  const clearIssueFilters = () => {
    setState("active");
    setSeverity("all");
    setGroupKind("all");
    setReportState("all");
    setFindingStatus("all");
    setVerificationStatus("all");
    setVulnclass("all");
    setTask("all");
    setSearchInput("");
    setQuery("");
    setPage(1);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 md:gap-6">
      {stats && (
        <div className="flex flex-col gap-1.5">
          <span className="text-muted-foreground text-xs">{t("Issue summary counts include active issues only.")}</span>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <StatCard
              label={t("Active issues")}
              value={stats.issue_count}
              tone="primary"
              icon={<LayersIcon className="size-4" aria-hidden="true" />}
              compact
            />
            <StatCard
              label={t("Grouped issues")}
              value={stats.grouped_issue_count}
              tone="sky"
              icon={<GitMergeIcon className="size-4" aria-hidden="true" />}
              compact
            />
            <StatCard
              label={t("Standalone findings")}
              value={stats.standalone_issue_count}
              tone="amber"
              icon={<FileTextIcon className="size-4" aria-hidden="true" />}
              compact
            />
            <StatCard
              label={t("Observations")}
              value={stats.observation_count}
              tone="muted"
              icon={<ScanEyeIcon className="size-4" aria-hidden="true" />}
              compact
            />
          </div>
        </div>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <InputGroup className="w-full sm:w-72">
          <InputGroupInput
            type="search"
            className="text-xs md:text-xs"
            value={searchInput}
            onChange={(e) => {
              setSearchInput(e.target.value);
              setPage(1);
            }}
            placeholder={t("Search issues")}
            aria-label={t("Search issues")}
          />
          <InputGroupAddon>
            <SearchIcon aria-hidden="true" />
          </InputGroupAddon>
        </InputGroup>
        <ToggleGroup
          type="single"
          value={severity}
          onValueChange={(value) => {
            if (!value) return;
            setSeverity(value as "all" | Severity);
            setPage(1);
          }}
          variant="outline"
          spacing={0}
        >
          {(
            [
              ["all", t("All")],
              ["critical", t("Critical")],
              ["high", t("High")],
              ["medium", t("Medium")],
              ["low", t("Low")],
            ] as const
          ).map(([val, label]) => (
            <ToggleGroupItem
              key={val}
              value={val}
              className="text-xs"
              aria-label={t("Filter by {label} severity", { label })}
            >
              {label}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <Select
          value={state}
          onValueChange={(v) => {
            setState(v as "active" | "dissolved" | "all");
            setPage(1);
          }}
        >
          <SelectTrigger className="w-32 justify-center gap-1.5 px-2 text-xs" aria-label={t("Issue state")}>
            {activeIssueState ? (
              <>
                <ToneDot tone={activeIssueState.tone} />
                <span className={cn("truncate", toneText[activeIssueState.tone])}>{activeIssueState.label}</span>
              </>
            ) : (
              <span className="truncate">{t("All states")}</span>
            )}
          </SelectTrigger>
          <SelectContent position="popper">
            <SelectItem value="all" className="justify-center pl-8 text-center">
              {t("All states")}
            </SelectItem>
            <StatusSelectItem value="active" tone={ISSUE_STATE_META.active.tone}>
              {ISSUE_STATE_META.active.label}
            </StatusSelectItem>
            <StatusSelectItem value="dissolved" tone={ISSUE_STATE_META.dissolved.tone}>
              {ISSUE_STATE_META.dissolved.label}
            </StatusSelectItem>
          </SelectContent>
        </Select>
        <Select
          value={groupKind}
          onValueChange={(v) => {
            setGroupKind(v as "all" | (typeof ISSUE_GROUP_KINDS)[number]);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-40 text-xs" aria-label={t("Group kind")}>
            <SelectValue placeholder={t("Group kind")} />
          </SelectTrigger>
          <SelectContent position="popper">
            <SelectItem value="all">{t("All group kinds")}</SelectItem>
            {ISSUE_GROUP_KINDS.map((k) => (
              <SelectItem key={k} value={k}>
                {groupKindLabel(k)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={reportState}
          onValueChange={(v) => {
            setReportState(v as "all" | (typeof ISSUE_REPORT_STATES)[number]);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-36 justify-center gap-1.5 px-2 text-xs">
            {activeIssueReport ? (
              <>
                <ToneDot tone={activeIssueReport.tone} />
                <span className={cn("truncate", toneText[activeIssueReport.tone])}>{activeIssueReport.label}</span>
              </>
            ) : (
              <span className="truncate">{t("Any report state")}</span>
            )}
          </SelectTrigger>
          <SelectContent position="popper">
            <SelectItem value="all" className="justify-center pl-8 text-center">
              {t("Any report state")}
            </SelectItem>
            {ISSUE_REPORT_STATES.map((r) => (
              <StatusSelectItem key={r} value={r} tone={ISSUE_REPORT_META[r].tone}>
                {ISSUE_REPORT_META[r].label}
              </StatusSelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={findingStatus}
          onValueChange={(v) => {
            setFindingStatus(v as "all" | FindingStatus);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-[7.5rem] justify-center gap-1.5 px-2 text-xs">
            {activeFindingStatus ? (
              <>
                <ToneDot tone={activeFindingStatus.tone} />
                <span className={cn("truncate", toneText[activeFindingStatus.tone])}>{activeFindingStatus.label}</span>
              </>
            ) : (
              <span className="truncate">{t("All statuses")}</span>
            )}
          </SelectTrigger>
          <SelectContent position="popper">
            <SelectItem value="all" className="justify-center pl-8 text-center">
              {t("All statuses")}
            </SelectItem>
            {FINDING_STATUSES.map((st) => (
              <StatusSelectItem key={st} value={st} tone={statusMeta("finding", st).tone}>
                {statusMeta("finding", st).label}
              </StatusSelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={verificationStatus}
          onValueChange={(v) => {
            setVerificationStatus(v as "all" | VerificationStatus);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-44 justify-center gap-1.5 px-2 text-xs">
            {activeVerification ? (
              <>
                <ToneDot tone={activeVerification.tone} />
                <span className={cn("truncate", toneText[activeVerification.tone])}>{activeVerification.label}</span>
              </>
            ) : (
              <span className="truncate">{t("All verification states")}</span>
            )}
          </SelectTrigger>
          <SelectContent position="popper">
            <SelectItem value="all" className="justify-center pl-8 text-center">
              {t("All verification states")}
            </SelectItem>
            {VERIFICATION_STATUSES.map((st) => (
              <StatusSelectItem key={st} value={st} tone={VERIFICATION_META[st].tone}>
                {VERIFICATION_META[st].label}
              </StatusSelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={vulnclass}
          onValueChange={(v) => {
            setVulnclass(v);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-40 text-xs" aria-label={t("Vulnerability type")}>
            <SelectValue placeholder={t("Vulnerability type")} />
          </SelectTrigger>
          <SelectContent position="popper">
            <SelectItem value="all">{t("All types")}</SelectItem>
            {vulnclasses.map((vc) => (
              <SelectItem key={vc} value={vc}>
                {vc}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={task}
          onValueChange={(v) => {
            setTask(v);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-48 text-xs" aria-label={t("Task")}>
            <SelectValue placeholder={t("Task")} />
          </SelectTrigger>
          <SelectContent position="popper">
            <SelectItem value="all">{t("All tasks")}</SelectItem>
            <SelectItem value={UNASSIGNED_TASK}>{t("Unlinked / task deleted")}</SelectItem>
            {taskOptions.map((option) => {
              const id = String(option.id);
              const label = option.name || option.description || t("Task #{id} (deleted)", { id });
              return (
                <SelectItem key={id} value={id}>
                  <span className="flex w-full items-center gap-2">
                    <span className="max-w-[14rem] truncate" title={label}>
                      {label}
                    </span>
                    <span className="inline-flex items-center gap-1 text-muted-foreground tabular-nums">
                      <BugIcon className="size-3.5" aria-hidden="true" />
                      {option.count}
                    </span>
                  </span>
                </SelectItem>
              );
            })}
          </SelectContent>
        </Select>
        <Select
          value={sort}
          onValueChange={(v) => {
            setSort(v as (typeof ISSUE_SORTS)[number]);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-36 text-xs" aria-label={t("Sort")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="recent">{t("Recently seen")}</SelectItem>
            <SelectItem value="severity">{t("By severity")}</SelectItem>
            <SelectItem value="members">{t("By members")}</SelectItem>
          </SelectContent>
        </Select>
        {hasIssueFilters && (
          <Button variant="ghost" size="sm" className="h-8 text-xs" onClick={clearIssueFilters}>
            <FilterXIcon className="size-3.5" />
            {t("Clear filters")}
          </Button>
        )}
        <span className="text-muted-foreground text-xs">
          {stats
            ? t("{issues} issues / {observations} observations", {
                issues: stats.issue_count,
                observations: stats.observation_count,
              })
            : null}
        </span>
        <div className="ml-auto flex items-center gap-2">
          {canOperate && selectedIds.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-1">
              <span className="text-muted-foreground text-xs">
                {t("{count} selected", { count: selectedIds.length })}
              </span>
              <Button
                size="sm"
                variant="outline"
                className="h-8 text-xs"
                onClick={() => void runBatch("recompute")}
                disabled={batchBusy}
              >
                {t("Recompute")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                className="h-8 text-xs"
                onClick={() => void runBatch("regenerate")}
                disabled={batchBusy}
              >
                {t("Regenerate reports")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                className="h-8 text-xs text-destructive"
                onClick={() => {
                  setBatchReason("");
                  setBatchDissolveOpen(true);
                }}
                disabled={batchBusy}
              >
                {t("Dissolve")}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                className="h-8 text-xs"
                onClick={() => setSelectedIds([])}
                disabled={batchBusy}
              >
                {t("Clear selection")}
              </Button>
            </div>
          )}
          {canOperate && (
            <>
              <Badge variant="outline" title={t("Applies to all companies, regardless of the current company filter")}>
                {t("Global actions")}
              </Badge>
              <Button
                size="sm"
                variant={ruleAutoAccept ? "secondary" : "outline"}
                className="h-8 text-xs"
                onClick={() => void toggleRuleAutoAccept(!ruleAutoAccept)}
                disabled={ruleBusy}
                title={t("Auto-accept base rule suggestions")}
              >
                {ruleAutoAccept
                  ? t("Auto-accept base rule suggestions: on")
                  : t("Auto-accept base rule suggestions: off")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                className="h-8 text-xs"
                onClick={() => void runRuleScan()}
                disabled={ruleBusy}
              >
                {t("Scan now")}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                className="h-8 text-xs"
                onClick={() => void runReconcile()}
                disabled={reconcileBusy}
                title={t("Reconcile issue caches and relations")}
              >
                {t("Reconcile")}
              </Button>
            </>
          )}
          <Button size="sm" variant="outline" className="h-8 text-xs" onClick={() => setExportOpen(true)}>
            {t("Export issues")}
          </Button>
          <Button size="sm" variant="outline" className="h-8 text-xs" onClick={refresh} disabled={loading}>
            <RefreshCwIcon className={cn(loading && "animate-spin")} /> {t("Refresh")}
          </Button>
          {canOperate && (
            <Button size="sm" className="h-8 text-xs" onClick={() => setCreateOpen(true)}>
              <PlusIcon /> {t("New issue")}
            </Button>
          )}
        </div>
      </div>

      {suggestions.length > 0 && (
        <Card className="gap-0 border-dashed">
          <CardContent className="flex flex-col gap-2 px-4 py-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium text-sm">{t("Pending suggestions")}</span>
              <Badge variant="secondary">{suggestions.length}</Badge>
              <span className="text-muted-foreground text-xs">
                {ruleAutoAccept
                  ? t(
                      "Only same-asset/same-vulnclass rule suggestions are applied automatically. AI and composite suggestions still need confirmation.",
                    )
                  : t("Suggestions are proposals from rules or AI and never change issues automatically.")}
              </span>
            </div>
            {suggestions.map((s) => (
              <div key={s.id} className="flex flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-xs">
                <Badge variant="outline">{s.action}</Badge>
                <Badge variant="outline">{relationKindLabel(s.relation_kind)}</Badge>
                {s.proposed_severity && (
                  <span className="inline-flex items-center gap-1 text-muted-foreground">
                    {s.relation_kind === "composite_escalation"
                      ? t("Accepting confirms issue severity")
                      : t("Suggested severity")}
                    {severityBadge(s.proposed_severity as Severity)}
                  </span>
                )}
                <span className="min-w-0 flex-1 truncate">
                  #{s.finding_id}
                  {s.other_finding_ids && s.other_finding_ids.length > 0
                    ? ` + ${s.other_finding_ids.map((id) => `#${id}`).join(", ")}`
                    : ""}
                  {s.rationale ? ` · ${s.rationale}` : ""}
                </span>
                {canOperate && (
                  <>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={decidingId === s.id}
                      onClick={() => void decideSuggestion(s.id, true)}
                    >
                      {t("Accept suggestion")}
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={decidingId === s.id}
                      onClick={() => void decideSuggestion(s.id, false)}
                    >
                      {t("Reject suggestion")}
                    </Button>
                  </>
                )}
                {suggestionChainSteps(s.chain).length > 0 && (
                  <div className="basis-full pl-0.5 text-[11px] text-muted-foreground">
                    {t("Chain")}:{" "}
                    {suggestionChainSteps(s.chain)
                      .map((step) => `#${step.finding_id ?? "?"} ${step.vulnclass ?? step.role ?? ""}`.trim())
                      .join(" → ")}
                  </div>
                )}
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      {loading && !loaded ? (
        <div className="flex min-h-36 flex-1 items-center justify-center">
          <Spinner />
        </div>
      ) : items.length === 0 ? (
        <Card className="gap-0">
          <CardContent className="flex flex-col items-center gap-2 px-4 py-10 text-center">
            <p className="font-medium text-sm">{t("No issues yet")}</p>
            <p className="text-muted-foreground text-sm">
              {t("Issues appear here once related findings are grouped.")}
            </p>
          </CardContent>
        </Card>
      ) : (
        <Card className="flex min-h-0 flex-1 flex-col gap-0 overflow-hidden py-0">
          <CardContent className="flex min-h-0 flex-1 flex-col px-0">
            <div className="scrollbar-soft min-h-0 flex-1 divide-y overflow-y-auto overscroll-contain">
              {items.map((c) => {
                const open = expanded === c.id;
                const detail = details[c.id];
                const members = detail?.members ?? [];
                const memberTotal = members.length;
                const memberPages = Math.max(1, Math.ceil(memberTotal / memberPageSize));
                const safeMemberPage = Math.min(memberPage, memberPages);
                const pageMembers = members.slice(
                  (safeMemberPage - 1) * memberPageSize,
                  safeMemberPage * memberPageSize,
                );
                return (
                  <div key={c.id}>
                    <div className="flex flex-wrap items-center gap-3 px-4 py-3">
                      {canOperate && (
                        <Checkbox
                          checked={selectedIds.includes(c.id)}
                          onCheckedChange={(v) => toggleSelectIssue(c.id, v === true)}
                          aria-label={t("Select issue")}
                        />
                      )}
                      <Link
                        href={`/function/findings/issue?id=${c.id}`}
                        className="w-14 shrink-0 text-right font-mono text-muted-foreground text-xs tabular-nums hover:text-primary hover:underline"
                        title={t("Issue #{id}", { id: c.id })}
                      >
                        #{c.id}
                      </Link>
                      <button
                        type="button"
                        className="shrink-0 rounded-md transition-opacity hover:opacity-80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-default disabled:hover:opacity-100"
                        onClick={() => openSeverityDialog(c)}
                        disabled={!canOperate || c.state !== "active"}
                        aria-label={t("Edit severity")}
                        title={canOperate && c.state === "active" ? t("Edit severity") : undefined}
                      >
                        {severityBadge(c.severity)}
                      </button>
                      <button
                        type="button"
                        className="shrink-0 rounded-md p-1 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        aria-expanded={open}
                        aria-label={t("Toggle issue members")}
                        onClick={() => toggleExpand(c.id)}
                      >
                        <ChevronRightIcon className={cn("size-4 shrink-0 transition-transform", open && "rotate-90")} />
                      </button>
                      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                        <Link
                          href={`/function/findings/issue?id=${c.id}`}
                          className="truncate font-medium text-sm hover:underline"
                        >
                          {c.title || t("Issue #{id}", { id: c.id })}
                        </Link>
                        <span className="truncate text-muted-foreground text-xs">
                          {c.relation_summary || c.root_cause || c.summary || t("Issue #{id}", { id: c.id })}
                        </span>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant="secondary">{groupKindLabel(c.group_kind)}</Badge>
                        <Badge variant="outline">
                          {t("{count} members", { count: c.member_count ?? c.members?.length ?? 0 })}
                        </Badge>
                        {typeof c.matched_member_count === "number" &&
                          c.matched_member_count > 0 &&
                          c.matched_member_count < (c.member_count ?? 0) && (
                            <Badge variant="outline">
                              {t("Matched {matched} of {total}", {
                                matched: c.matched_member_count,
                                total: c.member_count ?? 0,
                              })}
                            </Badge>
                          )}
                        <Badge
                          variant={
                            c.report_dirty ? "destructive" : c.report_status === "ready" ? "secondary" : "outline"
                          }
                        >
                          {c.report_dirty ? t("Outdated") : reportStatusLabel(c.report_status)}
                        </Badge>
                        {c.state === "dissolved" && <Badge variant="outline">{t("Dissolved")}</Badge>}
                        {c.last_seen_at && (
                          <span className="text-muted-foreground text-xs tabular-nums">
                            {formatShortDateTime(c.last_seen_at)}
                          </span>
                        )}
                        <Button asChild size="sm" variant="ghost">
                          <Link href={`/function/findings/issue?id=${c.id}`}>{t("Open issue")}</Link>
                        </Button>
                        <Button asChild size="sm" variant="ghost">
                          <Link href={`/function/findings/issue?id=${c.id}&tab=report`}>{t("Summary report")}</Link>
                        </Button>
                      </div>
                    </div>
                    {open && (
                      <div className="border-t bg-muted/20 px-4 py-2.5 pl-10">
                        {detailLoading === c.id || !detail ? (
                          <div className="flex min-h-12 items-center justify-center">
                            <Spinner />
                          </div>
                        ) : (
                          <div className="flex flex-col gap-1.5">
                            {pageMembers.map((m) => (
                              <div key={m.finding_id} className="flex flex-wrap items-center gap-2 text-xs">
                                {severityBadge(m.severity)}
                                <Link
                                  href={`/function/findings/detail?id=${m.finding_id}`}
                                  className="min-w-0 max-w-[28rem] truncate font-medium hover:underline"
                                >
                                  {m.name || m.vulnclass || `#${m.finding_id}`}
                                </Link>
                                <Link
                                  href={`/function/findings/detail?id=${m.finding_id}`}
                                  className="shrink-0 font-mono text-muted-foreground text-xs tabular-nums hover:text-primary hover:underline"
                                >
                                  #{m.finding_id}
                                </Link>
                                <span className="text-muted-foreground">· {m.status}</span>
                              </div>
                            ))}
                            {detail.relations && detail.relations.length > 0 && (
                              <div className="mt-1 flex flex-wrap gap-1.5">
                                {detail.relations.map((rel) => (
                                  <Badge key={rel.id} variant="outline">
                                    {relationKindLabel(rel.relation_kind)}
                                    {rel.direction && rel.direction !== "none" ? ` · ${rel.direction}` : ""}
                                  </Badge>
                                ))}
                              </div>
                            )}
                            {memberTotal > 5 && (
                              <div className="-mx-4">
                                <TablePagination
                                  page={safeMemberPage}
                                  pageSize={memberPageSize}
                                  total={memberTotal}
                                  onPageChange={setMemberPage}
                                  onPageSizeChange={(nextSize) => {
                                    setMemberPageSize(nextSize);
                                    setMemberPage(1);
                                  }}
                                  pageSizeOptions={[5, 10, 20]}
                                />
                              </div>
                            )}
                            <div className="pt-1">
                              <Button asChild size="sm" variant="link" className="h-auto px-0">
                                <Link href={`/function/findings/issue?id=${c.id}`}>
                                  {t("View report and all members")}
                                </Link>
                              </Button>
                            </div>
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
            <TablePagination
              page={page}
              pageSize={pageSize}
              total={total}
              onPageChange={setPage}
              onPageSizeChange={(nextSize) => {
                setPageSize(nextSize);
                setPage(1);
              }}
              pageSizeOptions={PAGE_SIZE_OPTIONS}
            />
          </CardContent>
        </Card>
      )}

      <IssueMergeDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        company={company}
        onDone={(c) => {
          toast.success(t("Issue #{id} created", { id: c.id }));
          refresh();
        }}
      />

      <Dialog open={batchDissolveOpen} onOpenChange={setBatchDissolveOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Dissolve {count} issues", { count: selectedIds.length })}</DialogTitle>
            <DialogDescription>
              {t("Members and relations are released; findings are kept. This cannot be undone.")}
            </DialogDescription>
          </DialogHeader>
          <Textarea
            value={batchReason}
            onChange={(e) => setBatchReason(e.target.value)}
            rows={3}
            placeholder={t("Reason (required)")}
          />
          <DialogFooter>
            <Button variant="outline" onClick={() => setBatchDissolveOpen(false)} disabled={batchBusy}>
              {t("Cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => void runBatch("dissolve", batchReason.trim())}
              disabled={batchBusy || !batchReason.trim()}
            >
              {t("Dissolve")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={exportOpen} onOpenChange={setExportOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Export issues")}</DialogTitle>
            <DialogDescription>
              {t("Exports the current filtered issues with their summary report and member index.")}
            </DialogDescription>
          </DialogHeader>
          <Select value={exportFormat} onValueChange={(v) => setExportFormat(v as typeof exportFormat)}>
            <SelectTrigger aria-label={t("Format")}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="json">JSON</SelectItem>
              <SelectItem value="md-single">{t("Markdown")}</SelectItem>
              <SelectItem value="md-zip">{t("Markdown (ZIP)")}</SelectItem>
            </SelectContent>
          </Select>
          <DialogFooter>
            <Button variant="outline" onClick={() => setExportOpen(false)} disabled={exporting}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitIssueExport()} disabled={exporting}>
              {exporting ? <Spinner /> : null}
              {t("Export")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={severityEdit !== null}
        onOpenChange={(open) => {
          if (!open && !severitySaving) setSeverityEdit(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Edit severity")}</DialogTitle>
            <DialogDescription>
              #{severityEdit?.issue.id}{" "}
              {severityEdit?.issue.title || t("Issue #{id}", { id: severityEdit?.issue.id ?? "" })}
            </DialogDescription>
          </DialogHeader>
          {severityEdit && (
            <FieldGroup>
              <Field>
                <FieldLabel>{t("Severity")}</FieldLabel>
                <Select
                  value={severityEdit.severity}
                  onValueChange={(v) => setSeverityEdit((cur) => (cur ? { ...cur, severity: v as Severity } : cur))}
                >
                  <SelectTrigger size="sm" className="w-40" aria-label={t("Severity")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper" className="min-w-[8rem]">
                    <SelectGroup>
                      {ISSUE_SEVERITIES.map((s) => (
                        <StatusSelectItem key={s} value={s} tone={statusMeta("severity", s).tone}>
                          {statusMeta("severity", s).label}
                        </StatusSelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel htmlFor="issue-severity-rationale">{t("Rationale (required)")}</FieldLabel>
                <Textarea
                  id="issue-severity-rationale"
                  value={severityEdit.rationale}
                  onChange={(e) => setSeverityEdit((cur) => (cur ? { ...cur, rationale: e.target.value } : cur))}
                  rows={3}
                  placeholder={t("Explain why the combined severity is higher than any single finding")}
                />
              </Field>
              {severityEdit.issue.severity_mode === "combined_confirmed" && severityEdit.issue.severity_rationale && (
                <p className="text-muted-foreground text-xs">
                  {t("Confirmed by {name}", { name: severityEdit.issue.severity_confirmed_by || "-" })} ·{" "}
                  {severityEdit.issue.severity_rationale}
                </p>
              )}
            </FieldGroup>
          )}
          <DialogFooter>
            {severityEdit?.issue.severity_mode === "combined_confirmed" && (
              <Button
                variant="ghost"
                className="text-destructive sm:mr-auto"
                onClick={() => void revokeIssueSeverity()}
                disabled={severitySaving}
              >
                {t("Revoke confirmation")}
              </Button>
            )}
            <Button variant="outline" onClick={() => setSeverityEdit(null)} disabled={severitySaving}>
              {t("Cancel")}
            </Button>
            <Button
              onClick={() => void confirmIssueSeverity()}
              disabled={severitySaving || !severityEdit?.rationale.trim()}
            >
              {severitySaving ? <Spinner /> : null}
              {t("Confirm severity")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
