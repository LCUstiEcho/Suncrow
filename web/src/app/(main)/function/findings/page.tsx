"use client";

import * as React from "react";

import Link from "next/link";

import {
  ArrowUpRightIcon,
  BugIcon,
  ChevronRightIcon,
  CircleCheckIcon,
  ClockIcon,
  DownloadIcon,
  FileUpIcon,
  FilterXIcon,
  InfoIcon,
  RotateCcwIcon,
  SearchIcon,
  ShieldAlertIcon,
  TriangleAlertIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { FindingRetestDialog } from "@/components/finding-retest-dialog";
import { PageHeader } from "@/components/page-header";
import { StatCard } from "@/components/stat-card";
import { StatusBadge, ToneDot } from "@/components/status-badge";
import { StatusSelectItem } from "@/components/status-select-item";
import { TablePagination } from "@/components/table-pagination";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { ApiError } from "@/lib/api-fetch";
import { formatShortDateTime } from "@/lib/format";
import { getLocalStorageValue, setLocalStorageValue } from "@/lib/local-storage.client";
import { updateQuery } from "@/lib/navigation";
import { setVisibleInterval } from "@/lib/polling";
import { statusMeta, toneText } from "@/lib/status";
import type {
  ActiveFindingRetest,
  ExportJob,
  Finding,
  FindingGroup,
  FindingReportState,
  FindingStatus,
  Severity,
  VerificationStatus,
} from "@/lib/types";
import { cn } from "@/lib/utils";
import { notifyExportJobsChanged } from "@/providers/export-jobs-provider";
import { useActiveCompany } from "@/stores/company/company-store";

import { AssetTree, assetPathOf } from "./_components/asset-tree";
import {
  FINDING_REPORT_STATES,
  FINDING_STATUSES,
  FindingsTable,
  findingRowKey,
  isSameFinding,
  REPORT_STATE_META,
  SEVERITIES,
  UNASSIGNED_TASK,
  VERIFICATION_META,
  VERIFICATION_STATUSES,
} from "./_components/findings-table";
import { IssuesView } from "./_components/issues-view";
import {
  createInitialFindingsPageState,
  type ExportFormat,
  type ExportScope,
  FINDING_VIEWS,
  type FindingEditUpdate,
  type FindingListPreferences,
  type FindingView,
  findingsPageReducer,
} from "./_state/findings-page.reducer";

const FINDING_LIST_PREFERENCE_KEY = "suncrow_finding_list_preferences";

function findingGroupKey(group: FindingGroup) {
  return group.task_id === null ? UNASSIGNED_TASK : String(group.task_id);
}

export default function FindingsPage() {
  // The sidebar's company switcher narrows everything below on the server: the
  // flat and grouped lists, the asset tree and the stat cards all send `company`.
  // Undefined means all companies.
  const company = useActiveCompany();
  const [urlView, setUrlView] = useQueryState("view", "flat", FINDING_VIEWS);
  const [activeRetestOnly, setActiveRetestOnly] = useQueryState("retest", "", ["", "active"]);
  const activeRetest: "" | "active" = activeRetestOnly === "active" ? "active" : "";
  const [state, dispatch] = React.useReducer(findingsPageReducer, urlView as FindingView, (initialView) => ({
    ...createInitialFindingsPageState(),
    view: initialView,
  }));
  React.useEffect(() => {
    dispatch({ type: "viewChanged", view: urlView as FindingView });
  }, [urlView]);
  const view = urlView as FindingView;
  const { filters, flat, asset, grouped, exportDialog, deepen, retest, expandedRow, reports, requests } = state;
  const { severity, status, reportState, verificationStatus, vulnclass, task, sort, search, query, includeBody } =
    filters;
  const showDuplicates = false;
  const { page: flatPage, size: flatPageSize } = state.pagination;
  const { tree: assetTree, scope: assetScope } = asset;
  const { groups, groupTotal, expanded: expandedGroups, findings: groupFindings } = grouped;
  const activeAssetScope = view === "asset" ? assetScope : null;
  const hasActiveFilters =
    severity !== "all" ||
    status !== "all" ||
    reportState !== "all" ||
    verificationStatus !== "all" ||
    vulnclass !== "all" ||
    task !== "all" ||
    activeRetest === "active" ||
    includeBody ||
    search.trim() !== "" ||
    (view === "asset" && assetScope !== null);
  const clearFilters = () => {
    dispatch({
      type: "filterChanged",
      patch: {
        severity: "all",
        status: "all",
        reportState: "all",
        verificationStatus: "all",
        vulnclass: "all",
        task: "all",
        search: "",
        query: "",
        includeBody: false,
      },
    });
    dispatch({ type: "assetScopeSelected", scope: null });
    setActiveRetestOnly("");
  };
  const { page, size: pageSize } = state.groupPagination;
  const { data: stats, loaded: statsLoaded, failed: statsFailed } = state.stats;
  const { flatError } = state;
  const { preferencesHydrated } = state;
  const selectedIds = state.selection;
  const bulkBusy = requests.bulkUpdate.pending;
  const { key: expanded, edit } = expandedRow;
  const saving = requests.save.pending;
  const exporting = requests.export.pending;
  const [exportJobs, setExportJobs] = React.useState<ExportJob[]>([]);
  const [exportJobsLoading, setExportJobsLoading] = React.useState(false);
  const [activeExportJobID, setActiveExportJobID] = React.useState<number | null>(null);
  const deepenFinding = deepen.finding;
  const deepening = requests.deepen.pending;
  const retestFinding = retest.finding;
  const activeRetests = retest.active;
  const activeRetestFingerprint = Object.values(activeRetests)
    .map((item) => item.id)
    .join(",");
  const retestRefreshVersion = React.useRef(0);
  // The query keys are deliberately split: sort/reload only reorder or re-page the same result
  // set, while scope changes invalidate selection, cached reports and derived totals.
  const scopeKey = JSON.stringify([
    severity,
    status,
    reportState,
    verificationStatus,
    vulnclass,
    task,
    query,
    includeBody,
    company,
    showDuplicates,
    activeRetest,
  ]);
  const statsKey = JSON.stringify([scopeKey, activeAssetScope]);
  const listKey = JSON.stringify([scopeKey, sort, activeAssetScope]);
  const groupKey = JSON.stringify([scopeKey, sort]);
  const activeScopeKey = React.useRef(scopeKey);
  const activeStatsKey = React.useRef(statsKey);
  const activeListKey = React.useRef(listKey);
  const activeGroupKey = React.useRef(groupKey);
  activeScopeKey.current = scopeKey;
  activeStatsKey.current = statsKey;
  activeListKey.current = listKey;
  activeGroupKey.current = groupKey;

  // One lightweight request covers all rows/views, avoiding per-row fetches of full retest history; wait for the previous round to finish before polling again.
  React.useEffect(() => {
    let disposed = false;
    let failed = false;
    async function refreshRetests() {
      const version = retestRefreshVersion.current;
      try {
        const rows = await api.activeFindingRetests();
        if (disposed || version !== retestRefreshVersion.current) return;
        dispatch({
          type: "activeRetestsLoaded",
          active: Object.fromEntries(rows.map((item) => [item.finding_id, item])),
        });
        failed = false;
      } catch (error) {
        if (!disposed && !failed)
          toast.error(t("Failed to load retest status: {error}", { error: (error as Error).message }));
        failed = true;
      }
    }
    void refreshRetests();
    const stopPolling = setVisibleInterval(refreshRetests, 15_000);
    return () => {
      disposed = true;
      stopPolling();
    };
  }, []);

  React.useEffect(() => {
    const raw = getLocalStorageValue(FINDING_LIST_PREFERENCE_KEY);
    let restoredView: FindingView | undefined;
    const restored: Partial<FindingListPreferences> = {};
    if (raw) {
      try {
        const parsed = JSON.parse(raw) as {
          view?: unknown;
          severity?: unknown;
          status?: unknown;
          reportState?: unknown;
          verificationStatus?: unknown;
          vulnclass?: unknown;
          task?: unknown;
          sort?: unknown;
          includeBody?: unknown;
          showDuplicates?: unknown;
        };
        if (FINDING_VIEWS.includes(parsed.view as FindingView)) restoredView = parsed.view as FindingView;
        if (parsed.severity === "all" || SEVERITIES.includes(parsed.severity as Severity)) {
          restored.severity = parsed.severity as "all" | Severity;
        }
        if (parsed.status === "all" || FINDING_STATUSES.includes(parsed.status as FindingStatus)) {
          restored.status = parsed.status as "all" | FindingStatus;
        }
        if (parsed.reportState === "all" || FINDING_REPORT_STATES.includes(parsed.reportState as FindingReportState)) {
          restored.reportState = parsed.reportState as "all" | FindingReportState;
        }
        if (
          parsed.verificationStatus === "all" ||
          VERIFICATION_STATUSES.includes(parsed.verificationStatus as VerificationStatus)
        ) {
          restored.verificationStatus = parsed.verificationStatus as "all" | VerificationStatus;
        }
        if (typeof parsed.vulnclass === "string" && parsed.vulnclass) restored.vulnclass = parsed.vulnclass;
        if (typeof parsed.task === "string" && parsed.task) restored.task = parsed.task;
        if (parsed.sort === "severity" || parsed.sort === "time") restored.sort = parsed.sort;
        if (typeof parsed.includeBody === "boolean") restored.includeBody = parsed.includeBody;
        if (typeof parsed.showDuplicates === "boolean") restored.showDuplicates = parsed.showDuplicates;
      } catch {
        // Ignore malformed or legacy preferences and retain the defaults.
      }
    }
    const initialParams = new URLSearchParams(window.location.search);
    const hasExplicitView = initialParams.has("view");
    const linkedSeverity = initialParams.get("severity");
    if (linkedSeverity && SEVERITIES.includes(linkedSeverity as Severity)) {
      restored.severity = linkedSeverity as Severity;
    }
    const linkedVerification = initialParams.get("verification_status");
    if (linkedVerification && VERIFICATION_STATUSES.includes(linkedVerification as VerificationStatus)) {
      restored.verificationStatus = linkedVerification as VerificationStatus;
    }
    const linkedStatus = initialParams.get("status");
    if (linkedStatus && FINDING_STATUSES.includes(linkedStatus as FindingStatus)) {
      restored.status = linkedStatus as FindingStatus;
    }
    if (!hasExplicitView) {
      const nextView: FindingView = restoredView ?? "flat";
      updateQuery({ view: nextView }, "replace");
      dispatch({ type: "preferencesRestored", view: nextView, filters: restored });
    } else {
      dispatch({ type: "preferencesRestored", filters: restored });
    }
  }, []);

  React.useEffect(() => {
    if (!preferencesHydrated) return;
    setLocalStorageValue(
      FINDING_LIST_PREFERENCE_KEY,
      JSON.stringify({
        view,
        severity,
        status,
        reportState,
        verificationStatus,
        vulnclass,
        task,
        sort,
        includeBody,
        showDuplicates,
      }),
    );
  }, [
    includeBody,
    preferencesHydrated,
    reportState,
    severity,
    sort,
    status,
    task,
    verificationStatus,
    view,
    vulnclass,
  ]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: the reducer reads the latest search; re-arm on every keystroke.
  React.useEffect(() => {
    const timer = window.setTimeout(() => dispatch({ type: "searchDebounced" }), 300);
    return () => window.clearTimeout(timer);
  }, [search]);

  // setFindings rewrites the same finding in both view caches at once, so switching views never shows stale state.
  const setFindings = React.useCallback((update: (current: Finding[]) => Finding[]) => {
    dispatch({ type: "findingsUpdated", update });
  }, []);

  const toggleSelected = React.useCallback((id: string, checked: boolean) => {
    dispatch({ type: "selectionToggled", ids: [id], checked });
  }, []);

  const toggleSelectedPage = React.useCallback((ids: string[], checked: boolean) => {
    dispatch({ type: "selectionToggled", ids, checked });
  }, []);

  // When opening the export dialog, default the scope to "Selected" if any rows are checked, else "Current filter".
  function openExport() {
    dispatch({ type: "exportOpened" });
  }

  const refreshExportJobs = React.useCallback(async (silent = false) => {
    setExportJobsLoading(true);
    try {
      const result = await api.exportJobs(20, { kind: "findings" });
      const items = result.items ?? [];
      setExportJobs(items);
      // Re-attach to an export that was already running before this page loaded, instead of
      // showing a static snapshot until the user presses Refresh.
      setActiveExportJobID((current) => {
        if (current !== null) return current;
        const running = items.find((job) => job.status === "queued" || job.status === "running");
        return running ? running.id : null;
      });
    } catch (error) {
      if (!silent) {
        toast.error(t("Failed to load export jobs"), {
          description: error instanceof Error ? error.message : undefined,
        });
      }
    } finally {
      setExportJobsLoading(false);
    }
  }, []);

  React.useEffect(() => {
    if (exportDialog.open) void refreshExportJobs();
  }, [exportDialog.open, refreshExportJobs]);

  // On a fresh page load, pick up any findings export that is still running in the background
  // so it keeps updating and reports completion even if the dialog is never opened.
  React.useEffect(() => {
    if (!preferencesHydrated) return;
    void refreshExportJobs(true);
  }, [preferencesHydrated, refreshExportJobs]);

  React.useEffect(() => {
    if (activeExportJobID === null) return;
    let cancelled = false;
    const poll = async () => {
      try {
        const job = await api.exportJob(activeExportJobID);
        if (cancelled) return;
        setExportJobs((items) => [job, ...items.filter((item) => item.id !== job.id)]);
        if (job.status === "queued" || job.status === "running") return;
        setActiveExportJobID(null);
        if (job.status === "succeeded") {
          await api.downloadExportJob(job.id);
          toast.success(t("Export ready"), { description: job.filename });
        } else if (job.status === "failed") {
          toast.error(t("Export failed"), { description: job.error });
        }
      } catch (error) {
        if (!cancelled) {
          setActiveExportJobID(null);
          toast.error(t("Export task status unavailable"), {
            description: error instanceof Error ? error.message : undefined,
          });
        }
      }
    };
    void poll();
    // Pause when the tab is hidden; resume with an immediate check when it becomes visible again.
    const stopPolling = setVisibleInterval(poll, 1000);
    return () => {
      cancelled = true;
      stopPolling();
    };
  }, [activeExportJobID]);

  const cancelExportJob = React.useCallback(
    async (job: ExportJob) => {
      try {
        const next = await api.cancelExportJob(job.id);
        setExportJobs((items) => items.map((item) => (item.id === next.id ? next : item)));
        if (activeExportJobID === job.id) setActiveExportJobID(null);
        toast.success(t("Export cancelled"));
      } catch (error) {
        toast.error(t("Failed to cancel export"), {
          description: error instanceof Error ? error.message : undefined,
        });
      }
    },
    [activeExportJobID],
  );

  const retryExportJob = React.useCallback(async (job: ExportJob) => {
    try {
      const next = await api.retryExportJob(job.id);
      setExportJobs((items) => [next, ...items.filter((item) => item.id !== next.id)]);
      setActiveExportJobID(next.id);
      toast.success(t("Export queued again"));
    } catch (error) {
      toast.error(t("Failed to retry export"), {
        description: error instanceof Error ? error.message : undefined,
      });
    }
  }, []);

  const downloadExportJob = React.useCallback(async (job: ExportJob) => {
    try {
      await api.downloadExportJob(job.id);
    } catch (error) {
      toast.error(t("Export download failed"), {
        description: error instanceof Error ? error.message : undefined,
      });
    }
  }, []);

  async function doExport() {
    dispatch({ type: "request/started", key: "export" });
    try {
      const options = {
        format: exportDialog.format,
        scope: exportDialog.scope,
        filters: {
          severity,
          status,
          reportState,
          verificationStatus,
          vulnclass,
          task,
          query,
          includeBody,
          sort,
          assetScope: activeAssetScope ?? undefined,
          company,
          showDuplicates,
        },
        ids: [...selectedIds],
      };
      const job = await api.startFindingExport(options);
      setExportJobs((items) => [job, ...items.filter((item) => item.id !== job.id)]);
      setActiveExportJobID(job.id);
      dispatch({ type: "exportDialogChanged", patch: { open: false } });
      notifyExportJobsChanged();
      toast.success(t("Export moved to the background"), {
        description: t("Progress, cancel, retry and download stay available here."),
      });
    } catch (e) {
      toast.error(t("Export failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "export" });
    }
  }

  const flatRequest = React.useRef(0);
  const assetTreeRequest = React.useRef(0);
  const groupRequests = React.useRef<Record<string, number>>({});
  const groupsRequest = React.useRef(0);
  const flatStateRef = React.useRef(flat);
  const expandedGroupsRef = React.useRef(expandedGroups);
  const groupFindingsRef = React.useRef(groupFindings);
  const visibleGroupKeysRef = React.useRef<Set<string>>(new Set());
  flatStateRef.current = flat;
  expandedGroupsRef.current = expandedGroups;
  groupFindingsRef.current = groupFindings;
  visibleGroupKeysRef.current = new Set(groups.map(findingGroupKey));

  // A company switch drops the picked asset node: the node may belong to the
  // company we just left, and the tree is about to be reloaded under the new one.
  React.useEffect(() => {
    // company is a trigger here, not a value the effect reads.
    void company;
    dispatch({ type: "assetTreeCleared" });
  }, [company]);

  // The asset view's right-hand list = the flat list + a filter for the selected subtree, so both views share one list state.
  // Statistics, groups, tree and export share this exact filter object (sort is applied only to list ordering).
  const statsFilter = React.useMemo(
    () => ({
      severity,
      status,
      reportState,
      verificationStatus,
      vulnclass,
      task,
      query,
      includeBody,
      assetScope: activeAssetScope ?? undefined,
      company,
      showDuplicates,
      retest: activeRetest,
    }),
    [
      activeAssetScope,
      activeRetest,
      company,
      includeBody,
      query,
      reportState,
      severity,
      status,
      task,
      verificationStatus,
      vulnclass,
    ],
  );

  const statsRequest = React.useRef(0);
  // Every stats refresh goes through this guarded loader: only the newest request for the
  // current scope key may update the cards, so an older response can never overwrite a new filter.
  const loadStats = React.useCallback(async () => {
    const requestKey = statsKey;
    const request = ++statsRequest.current;
    try {
      const result = await api.findingStats(statsFilter);
      if (request !== statsRequest.current || activeStatsKey.current !== requestKey) return;
      dispatch({ type: "statsLoaded", stats: result });
    } catch {
      if (request !== statsRequest.current || activeStatsKey.current !== requestKey) return;
      dispatch({ type: "statsLoadFailed" });
    }
  }, [statsFilter, statsKey]);

  // loadFlat fetches the flat view's current page; the task filter goes to the backend, sharing the same filter set as the grouped view.
  const loadFlat = React.useCallback(async () => {
    const requestKey = listKey;
    if (activeListKey.current !== requestKey) return;
    const request = ++flatRequest.current;
    dispatch({ type: "list/loadStarted" });
    try {
      const result = await api.findingsPage({
        page: flatPage,
        pageSize: flatPageSize,
        severity,
        status,
        reportState,
        verificationStatus,
        vulnclass,
        task,
        query,
        includeBody,
        sort,
        assetScope: activeAssetScope ?? undefined,
        company,
        showDuplicates,
        retest: activeRetest,
      });
      if (request !== flatRequest.current || activeListKey.current !== requestKey) return;
      dispatch({ type: "list/loaded", items: result.items, total: result.total });
      dispatch({ type: "list/loadFinished" });
    } catch {
      if (request !== flatRequest.current || activeListKey.current !== requestKey) return;
      // With a previous snapshot the UI shows a stale banner; without one it shows an error card.
      dispatch({ type: "list/loadFailed" });
    }
  }, [
    activeAssetScope,
    listKey,
    company,
    flatPage,
    flatPageSize,
    includeBody,
    severity,
    status,
    reportState,
    verificationStatus,
    vulnclass,
    task,
    query,
    sort,
    activeRetest,
  ]);

  // loadAssetTree fetches the whole asset tree. The tree doesn't change with the selected node (otherwise
  // picking one would collapse it into a single chain), so no picked node here — only the active company.
  const loadAssetTree = React.useCallback(async () => {
    const requestKey = scopeKey;
    if (activeScopeKey.current !== requestKey) return;
    const request = ++assetTreeRequest.current;
    dispatch({ type: "assetTreeLoadStarted" });
    try {
      const result = await api.findingAssetTree({
        severity,
        status,
        reportState,
        verificationStatus,
        vulnclass,
        task,
        query,
        includeBody,
        company,
        showDuplicates,
        retest: activeRetest,
      });
      if (request !== assetTreeRequest.current || activeScopeKey.current !== requestKey) return;
      dispatch({
        type: "assetTreeLoaded",
        nodes: result.nodes ?? [],
        findingTotal: result.finding_total ?? 0,
        truncated: Boolean(result.truncated),
        droppedKinds: result.dropped_kinds ?? [],
      });
    } catch (e) {
      if (request !== assetTreeRequest.current || activeScopeKey.current !== requestKey) return;
      dispatch({ type: "assetTreeLoadFailed" });
      toast.error(t("Failed to load the asset tree: {error}", { error: (e as Error).message }));
    }
  }, [
    company,
    includeBody,
    reportState,
    severity,
    scopeKey,
    activeRetest,
    status,
    verificationStatus,
    vulnclass,
    task,
    query,
  ]);

  const refreshGroups = React.useCallback(async () => {
    const requestKey = groupKey;
    if (activeGroupKey.current !== requestKey) return;
    const request = ++groupsRequest.current;
    dispatch({ type: "groupsLoadStarted" });
    try {
      const result = await api.findingGroups({
        page,
        pageSize,
        severity,
        status,
        reportState,
        verificationStatus,
        vulnclass,
        task,
        query,
        includeBody,
        sort,
        company,
        showDuplicates,
        retest: activeRetest,
      });
      if (request !== groupsRequest.current || activeGroupKey.current !== requestKey) return;
      dispatch({
        type: "groupsLoaded",
        groups: result.items,
        groupTotal: result.total,
        findingTotal: result.finding_total,
      });
    } catch {
      if (request !== groupsRequest.current || activeGroupKey.current !== requestKey) return;
      dispatch({ type: "groupsLoadFailed" });
    }
  }, [
    company,
    groupKey,
    includeBody,
    page,
    pageSize,
    reportState,
    severity,
    status,
    verificationStatus,
    vulnclass,
    task,
    query,
    sort,
    activeRetest,
  ]);

  const loadGroup = React.useCallback(
    async (key: string, groupPage: number, groupPageSize: number) => {
      const request = (groupRequests.current[key] ?? 0) + 1;
      const requestKey = groupKey;
      if (activeGroupKey.current !== requestKey) return;
      groupRequests.current[key] = request;
      dispatch({ type: "groupLoadStarted", key, page: groupPage, pageSize: groupPageSize });
      try {
        const result = await api.findingsPage({
          page: groupPage,
          pageSize: groupPageSize,
          severity,
          status,
          reportState,
          verificationStatus,
          vulnclass,
          task: key,
          query,
          includeBody,
          sort,
          company,
          showDuplicates,
          retest: activeRetest,
        });
        if (groupRequests.current[key] !== request || activeGroupKey.current !== requestKey) return;
        dispatch({
          type: "groupLoaded",
          key,
          items: result.items,
          total: result.total,
          page: result.page,
          pageSize: result.page_size,
        });
      } catch {
        if (groupRequests.current[key] !== request || activeGroupKey.current !== requestKey) return;
        dispatch({ type: "groupLoadFailed", key, page: groupPage, pageSize: groupPageSize });
      }
    },
    [
      company,
      groupKey,
      includeBody,
      reportState,
      severity,
      activeRetest,
      status,
      verificationStatus,
      vulnclass,
      query,
      sort,
    ],
  );

  React.useEffect(() => {
    for (const [key, state] of Object.entries(groupFindings)) {
      if (!state.loaded || state.loading) continue;
      const lastPage = Math.max(1, Math.ceil(state.total / state.pageSize));
      if (state.page > lastPage) void loadGroup(key, lastPage, state.pageSize);
    }
  }, [groupFindings, loadGroup]);

  const toggleGroup = React.useCallback(
    (key: string) => {
      const opening = !expandedGroups.has(key);
      dispatch({ type: "groupToggled", key, open: opening });
      const state = groupFindings[key];
      if (opening && !state?.loaded && !state?.loading) {
        void loadGroup(key, state?.page ?? 1, state?.pageSize ?? 10);
      }
    },
    [expandedGroups, groupFindings, loadGroup],
  );

  // Refresh whatever the user is currently looking at after a mutation: flat/asset reload their
  // list (asset also recounts the tree); grouped reloads group headers plus every expanded group.
  const refreshCurrentView = React.useCallback(() => {
    if (view === "flat") {
      void loadFlat();
      return;
    }
    if (view === "asset") {
      void loadFlat();
      void loadAssetTree();
      return;
    }
    void refreshGroups();
    for (const key of expandedGroupsRef.current) {
      if (!visibleGroupKeysRef.current.has(key)) continue;
      const state = groupFindingsRef.current[key];
      if (state?.loading) continue;
      void loadGroup(key, state?.page ?? 1, state?.pageSize ?? 10);
    }
  }, [loadAssetTree, loadFlat, loadGroup, refreshGroups, view]);

  // Reset every view's pagination, expansion, selection, reports and derived totals when a shared
  // filter/scope changes. The selected asset node survives until the reloaded tree proves it is gone.
  React.useEffect(() => {
    void scopeKey;
    dispatch({ type: "filterFingerprintChanged" });
  }, [scopeKey]);

  // Changing only the sort order keeps the asset node, tree, stats and selection.
  React.useEffect(() => {
    void sort;
    dispatch({ type: "sortChanged" });
  }, [sort]);

  // Switching asset nodes means a different result set; go back to page one.
  React.useEffect(() => {
    void assetScope;
    dispatch({ type: "pagination/pageChanged", page: 1 });
  }, [assetScope]);

  // The asset tree is queried once on view entry / filter change (plus actively re-pulled by
  // refreshAfterMutation after this page mutates a finding); no polling.
  React.useEffect(() => {
    if (!preferencesHydrated || view !== "asset") return;
    void activeRetestFingerprint; // a finished retest may change asset counts under the status filter.
    void loadAssetTree();
  }, [activeRetestFingerprint, loadAssetTree, preferencesHydrated, view]);

  // Poll only the current view: the flat view refreshes its page, the grouped view refreshes group headers and every expanded group (their paginations are independent).
  // The asset view queries once (see the return below); its left tree is a navigation structure, no need to recompute it every 5 seconds.
  // Wait for preferences to hydrate before the first request, otherwise one fetch fires with the default view/filters for nothing.
  React.useEffect(() => {
    if (!preferencesHydrated) return;
    void activeRetestFingerprint; // including the non-polling asset view, refresh triage status after a retest finishes.
    const refresh = () => {
      if (view === "flat" || view === "asset") {
        if (!flatStateRef.current.loading) void loadFlat();
        return;
      }
      void refreshGroups();
      for (const key of expandedGroupsRef.current) {
        if (!visibleGroupKeysRef.current.has(key)) continue;
        const state = groupFindingsRef.current[key];
        if (state?.loading) continue;
        void loadGroup(key, state?.page ?? 1, state?.pageSize ?? 10);
      }
    };
    refresh();
    if (view === "asset") return;
    const stopPolling = setVisibleInterval(refresh, 30_000);
    return stopPolling;
  }, [activeRetestFingerprint, loadFlat, loadGroup, preferencesHydrated, refreshGroups, view]);

  React.useEffect(() => {
    const lastPage = Math.max(1, Math.ceil(groupTotal / pageSize));
    if (page > lastPage)
      dispatch({ type: "groupPagination", action: { type: "pagination/pageChanged", page: lastPage } });
  }, [groupTotal, page, pageSize]);

  React.useEffect(() => {
    if (!flat.loaded) return;
    const lastPage = Math.max(1, Math.ceil(flat.total / flatPageSize));
    if (flatPage > lastPage) dispatch({ type: "pagination/pageChanged", page: lastPage });
  }, [flat.loaded, flat.total, flatPage, flatPageSize]);

  // Whole-table aggregates (stat cards + vuln-class options) — independent of the
  // current page, so they stay exact.
  React.useEffect(() => {
    void loadStats();
    return setVisibleInterval(() => void loadStats(), 30_000);
  }, [loadStats]);

  React.useEffect(() => {
    if (!statsLoaded) return;
    if (vulnclass !== "all" && !stats.vulnclasses.includes(vulnclass)) {
      dispatch({ type: "filterChanged", patch: { vulnclass: "all" } });
    }
    if (
      task !== "all" &&
      task !== UNASSIGNED_TASK &&
      !(stats.tasks ?? []).some((option) => String(option.id) === task)
    ) {
      dispatch({ type: "filterChanged", patch: { task: "all" } });
    }
  }, [stats, statsLoaded, task, vulnclass]);

  // Detailed reports are cached per row key. Every fetch is bound to the scope key it started
  // under, so a filter change or a newer request can never write an old report into the cache.
  const reportRequests = React.useRef<Record<string, number>>({});
  const fetchFindingDetail = React.useCallback(
    (f: Finding) => {
      if (!f.finding_id) return;
      const key = findingRowKey(f);
      const fid = f.finding_id;
      const request = (reportRequests.current[key] ?? 0) + 1;
      reportRequests.current[key] = request;
      const requestScope = scopeKey;
      dispatch({ type: "reportLoadStarted", key });
      api
        .getFinding(fid)
        .then((full) => {
          if (reportRequests.current[key] !== request || activeScopeKey.current !== requestScope) return;
          setFindings((current) =>
            current.map((item) =>
              isSameFinding(item, f)
                ? {
                    ...item,
                    evidence: full.evidence ?? "",
                    verification_note: full.verification_note ?? "",
                    counterevidence: full.counterevidence ?? "",
                    confidence_rationale: full.confidence_rationale ?? "",
                  }
                : item,
            ),
          );
          dispatch({
            type: "reportLoaded",
            key,
            text: full.report ?? "",
            textZh: full.report_zh ?? "",
            stale: full.report_stale,
          });
        })
        .catch(() => {
          if (reportRequests.current[key] !== request || activeScopeKey.current !== requestScope) return;
          dispatch({ type: "reportLoadFailed", key });
        });
    },
    [scopeKey, setFindings],
  );

  // Drop a cached report after a mutation; if that row is open, refetch it right away so the
  // expanded panel keeps showing current content instead of a permanent loading line.
  const invalidateReport = React.useCallback(
    (f: Finding, refetchIfOpen = true) => {
      const key = findingRowKey(f);
      reportRequests.current[key] = (reportRequests.current[key] ?? 0) + 1;
      dispatch({ type: "reportInvalidated", key });
      if (refetchIfOpen && expanded === key) fetchFindingDetail(f);
    },
    [expanded, fetchFindingDetail],
  );

  const invalidateReportsForFindingIds = React.useCallback(
    (ids: Iterable<string>) => {
      const idSet = new Set(ids);
      for (const id of idSet) {
        const key = `finding:${id}`;
        reportRequests.current[key] = (reportRequests.current[key] ?? 0) + 1;
        dispatch({ type: "reportInvalidated", key });
      }
      const expandedFindingId = expanded?.startsWith("finding:") === true ? expanded.slice("finding:".length) : null;
      if (!expandedFindingId || !idSet.has(expandedFindingId)) return;
      const openFinding = [
        ...flatStateRef.current.items,
        ...Object.values(groupFindingsRef.current).flatMap((group) => group.items),
      ].find((item) => item.finding_id === expandedFindingId);
      if (openFinding) fetchFindingDetail(openFinding);
    },
    [expanded, fetchFindingDetail],
  );

  // updateStatus optimistically flips one finding's triage state, reverting on error.
  const updateStatus = React.useCallback(
    async (f: Finding, next: FindingStatus) => {
      if (!f.finding_id || next === f.status) return;
      const prev = f.status;
      setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, status: next } : x)));
      try {
        await api.setFindingStatus(f.finding_id, next);
        toast.success(t('Marked as "{label}"', { label: statusMeta("finding", next).label }));
        // refresh stat cards (pending count) and drop the row if it no longer matches the status filter
        void loadStats();
        invalidateReport(f);
        if (status !== "all" && next !== status) {
          setFindings((cur) => cur.filter((x) => !isSameFinding(x, f)));
          dispatch({ type: "findingTotalsDecremented" });
        }
        refreshCurrentView();
      } catch (e) {
        setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, status: prev } : x)));
        toast.error(t("Update failed: {error}", { error: (e as Error).message }));
      }
    },
    [invalidateReport, loadStats, refreshCurrentView, setFindings, status],
  );

  const updateReportState = React.useCallback(
    async (f: Finding, next: FindingReportState) => {
      if (!f.finding_id || next === (f.report_state ?? "none")) return;
      const prev = f.report_state ?? "none";
      setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, report_state: next } : x)));
      try {
        await api.setFindingReportState(f.finding_id, next);
        toast.success(t('Report stage set to "{label}"', { label: REPORT_STATE_META[next].label }));
        void loadStats();
        invalidateReport(f);
        if (reportState !== "all" && next !== reportState) {
          setFindings((cur) => cur.filter((x) => !isSameFinding(x, f)));
          dispatch({ type: "findingTotalsDecremented" });
        }
        refreshCurrentView();
      } catch (e) {
        setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, report_state: prev } : x)));
        toast.error(t("Update failed: {error}", { error: (e as Error).message }));
      }
    },
    [invalidateReport, loadStats, refreshCurrentView, reportState, setFindings],
  );

  const updateSeverity = React.useCallback(
    async (f: Finding, next: Severity) => {
      if (!f.finding_id || next === f.severity) return;
      const prev = f.severity;
      setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, severity: next } : x)));
      try {
        const updated = await api.updateFinding(f.finding_id, { severity: next });
        toast.success(t("Saved"));
        void loadStats();
        invalidateReport(f);
        if (severity !== "all" && updated.severity !== severity) {
          setFindings((cur) => cur.filter((x) => !isSameFinding(x, f)));
          dispatch({ type: "findingTotalsDecremented" });
        }
        refreshCurrentView();
      } catch (e) {
        setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, severity: prev } : x)));
        toast.error(t("Update failed: {error}", { error: (e as Error).message }));
      }
    },
    [invalidateReport, loadStats, refreshCurrentView, setFindings, severity],
  );

  // Keep only the ids the server could not resolve selected, so a partial bulk update is
  // visible and the missing rows can be retried without re-selecting them by hand.
  const retainUnresolvedSelection = React.useCallback(
    (results: { id: number; found: boolean }[], previous: Set<string>) => {
      const resolved = new Set(results.filter((row) => row.found).map((row) => String(row.id)));
      const unresolved = [...previous].filter((id) => !resolved.has(id));
      dispatch({ type: "selection/set", ids: unresolved });
      return unresolved.length;
    },
    [],
  );

  // applyBulkStatus sets the same triage status on every selected finding, then
  // reloads the current view so rows hidden by the status filter disappear.
  const applyBulkStatus = React.useCallback(
    async (next: FindingStatus) => {
      if (selectedIds.size === 0 || bulkBusy) return;
      dispatch({ type: "request/started", key: "bulkUpdate" });
      try {
        const previous = new Set(selectedIds);
        const r = await api.bulkSetFindingStatus([...previous], next);
        const missing = retainUnresolvedSelection(r.results, previous);
        invalidateReportsForFindingIds(previous);
        const label = statusMeta("finding", next).label;
        if (missing > 0) {
          toast.warning(
            t("Updated {updated} findings; {missing} missing and kept selected", {
              updated: r.updated,
              missing,
            }),
            { description: t('Marked as "{label}"', { label }) },
          );
        } else {
          toast.success(t('Marked {count} findings as "{label}"', { count: r.updated, label }));
        }
        refreshCurrentView();
        void loadStats();
      } catch (e) {
        toast.error(t("Bulk update failed: {error}", { error: (e as Error).message }));
      } finally {
        dispatch({ type: "request/finished", key: "bulkUpdate" });
      }
    },
    [bulkBusy, invalidateReportsForFindingIds, loadStats, refreshCurrentView, retainUnresolvedSelection, selectedIds],
  );

  const applyBulkReportState = React.useCallback(
    async (next: FindingReportState) => {
      if (selectedIds.size === 0 || bulkBusy) return;
      dispatch({ type: "request/started", key: "bulkUpdate" });
      try {
        const previous = new Set(selectedIds);
        const r = await api.bulkSetFindingReportState([...previous], next);
        const missing = retainUnresolvedSelection(r.results, previous);
        invalidateReportsForFindingIds(previous);
        const label = REPORT_STATE_META[next].label;
        if (missing > 0) {
          toast.warning(
            t("Updated report stage of {updated} findings; {missing} missing and kept selected", {
              updated: r.updated,
              missing,
            }),
            { description: t('Report stage set to "{label}"', { label }) },
          );
        } else {
          toast.success(t('Set report stage of {count} findings to "{label}"', { count: r.updated, label }));
        }
        refreshCurrentView();
        void loadStats();
      } catch (e) {
        toast.error(t("Bulk update failed: {error}", { error: (e as Error).message }));
      } finally {
        dispatch({ type: "request/finished", key: "bulkUpdate" });
      }
    },
    [bulkBusy, invalidateReportsForFindingIds, loadStats, refreshCurrentView, retainUnresolvedSelection, selectedIds],
  );

  // The inline expanded detailed-report cache is keyed by the globally stable row key. report is long-form
  // Markdown the list query doesn't include, so it is fetched once by finding_id on expand; done with empty text = no report yet.
  // Inline editable buffer: the expanded row's name/category/severity, initialized from the row on expand and cleared on collapse.
  // Only one row expands at a time, so one buffer suffices.
  // FindingsTable's onEditChange takes a SetStateAction (it uses functional updates); the reducer applies it to the current buffer.
  const setEdit = React.useCallback((next: FindingEditUpdate) => dispatch({ type: "editChanged", edit: next }), []);

  // toggle expands/collapses a row; a fresh expand initializes the edit buffer and (if not yet fetched) pulls the report cache once by finding_id.
  const toggleRow = React.useCallback(
    (f: Finding) => {
      const key = findingRowKey(f);
      const willOpen = expanded !== key;
      if (!willOpen) {
        dispatch({ type: "rowCollapsed" });
        return;
      }
      dispatch({
        type: "rowExpanded",
        key,
        edit: { name: f.name ?? "", vulnclass: f.vulnclass, severity: f.severity },
      });
      if (!f.finding_id) return;
      const cached = reports[key];
      if (!cached || cached.status === "error") fetchFindingDetail(f);
    },
    [expanded, fetchFindingDetail, reports],
  );

  const generateReportZh = React.useCallback(
    async (f: Finding, key: string) => {
      if (!f.finding_id) return;
      const report = reports[key];
      if (!report || report.status !== "done" || report.zhStatus === "loading" || report.stale) return;
      dispatch({ type: "reportZhStarted", key });
      try {
        const result = await api.ensureFindingReportZH(f.finding_id);
        dispatch({ type: "reportZhLoaded", key, textZh: result.report_zh });
      } catch (e) {
        if (e instanceof ApiError && e.status === 409) {
          try {
            const full = await api.getFinding(f.finding_id);
            dispatch({
              type: "reportLoaded",
              key,
              text: full.report ?? "",
              textZh: full.report_zh ?? "",
              stale: full.report_stale,
            });
            return;
          } catch {
            // Fall through to the surfaced translation error below.
          }
        }
        dispatch({ type: "reportZhFailed", key, error: (e as Error).message });
      }
    },
    [reports],
  );

  // saveEdit saves the expanded row's name/category/severity, writes back to the local list and refreshes stats (the category dropdown / severity counts may change).
  const saveEdit = React.useCallback(
    async (f: Finding) => {
      if (!f.finding_id || !edit) return;
      dispatch({ type: "request/started", key: "save" });
      try {
        const updated = await api.updateFinding(f.finding_id, {
          name: edit.name.trim(),
          vulnclass: edit.vulnclass.trim(),
          severity: edit.severity,
        });
        setFindings((cur) =>
          cur.map((x) =>
            isSameFinding(x, f)
              ? { ...x, name: updated.name, vulnclass: updated.vulnclass, severity: updated.severity }
              : x,
          ),
        );
        toast.success(t("Saved"));
        void loadStats();
        invalidateReport(f);
        refreshCurrentView();
      } catch (e) {
        toast.error(t("Save failed: {error}", { error: (e as Error).message }));
      } finally {
        dispatch({ type: "request/finished", key: "save" });
      }
    },
    [edit, invalidateReport, loadStats, refreshCurrentView, setFindings],
  );

  // deleteFinding deletes one vulnerability (with confirmation): on success it removes it from the list, collapses the row, and refreshes stats.
  const deleteFinding = React.useCallback(
    async (f: Finding) => {
      if (!f.finding_id) return;
      try {
        await api.deleteFinding(f.finding_id);
        setFindings((cur) => cur.filter((x) => !isSameFinding(x, f)));
        const rowKey = findingRowKey(f);
        dispatch({ type: "findingDeleted", findingId: f.finding_id as string, rowKey });
        invalidateReport(f, false);
        toast.success(t("Vulnerability deleted"));
        void loadStats();
        refreshCurrentView();
      } catch (e) {
        toast.error(t("Delete failed: {error}", { error: (e as Error).message }));
      }
    },
    [invalidateReport, loadStats, refreshCurrentView, setFindings],
  );

  const openDeepen = React.useCallback((f: Finding) => {
    dispatch({ type: "deepenOpened", finding: f });
  }, []);

  const setRetestFinding = React.useCallback((finding: Finding | null) => {
    dispatch({ type: "retestTargetChanged", finding });
  }, []);

  const setAssetScope = React.useCallback((scope: string | null) => {
    dispatch({ type: "assetScopeSelected", scope });
  }, []);

  async function submitDeepen() {
    if (!deepenFinding?.finding_id || !deepen.description.trim() || deepening) return;
    dispatch({ type: "request/started", key: "deepen" });
    try {
      const result = await api.deepenFinding(deepenFinding.finding_id, deepen.description.trim());
      toast.success(
        result.queued
          ? t("Deepen intent #{id} has entered the task queue", { id: result.intent_id })
          : t("Created high-priority worker intent #{id}", { id: result.intent_id }),
      );
      refreshCurrentView();
      dispatch({ type: "deepenClosed" });
    } catch (error) {
      toast.error(t("Submit failed: {error}", { error: (error as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "deepen" });
    }
  }

  const statCards = [
    { label: t("Total findings"), value: stats.total, tone: "primary" as const, icon: BugIcon },
    { label: t("Pending"), value: stats.pending, tone: "amber" as const, icon: ClockIcon },
    { label: t("Submitted"), value: stats.submitted, tone: "sky" as const, icon: FileUpIcon },
    { label: t("Accepted"), value: stats.accepted, tone: "emerald" as const, icon: CircleCheckIcon },
    { label: t("Critical"), value: stats.critical, tone: "red" as const, icon: ShieldAlertIcon },
    { label: t("High"), value: stats.high, tone: "red" as const, icon: TriangleAlertIcon },
    { label: t("Medium"), value: stats.medium, tone: "amber" as const, icon: TriangleAlertIcon },
    { label: t("Low"), value: stats.low, tone: "muted" as const, icon: InfoIcon },
  ];

  // The "current filter" count in the export dialog: both views share the same filters, only the counting source differs.
  // The flat and asset views share the flat list state; the grouped view's figure comes from the group API's finding_total.
  const filteredTotal = view === "grouped" ? grouped.findingTotal : flat.total;
  const assetPath = React.useMemo(
    () => (view === "asset" ? assetPathOf(assetTree.nodes, assetScope) : []),
    [assetScope, assetTree.nodes, view],
  );

  const rowProps = {
    selectedIds,
    onToggleSelected: toggleSelected,
    onToggleSelectedPage: toggleSelectedPage,
    expandedKey: expanded,
    onToggleRow: toggleRow,
    reports,
    onGenerateReportZh: generateReportZh,
    edit,
    onEditChange: setEdit,
    saving,
    onSave: saveEdit,
    onSeverityChange: updateSeverity,
    onStatusChange: updateStatus,
    onReportStateChange: updateReportState,
    onRetest: setRetestFinding,
    activeRetests,
    onDeepen: openDeepen,
    onDelete: deleteFinding,
  };

  // The flat view and the asset view's right side are the same table + pagination, differing only in filter conditions.
  const flatListCard = (
    <Card className="flex min-h-0 flex-1 flex-col gap-0 overflow-hidden py-0">
      <CardContent className="flex min-h-0 flex-1 flex-col px-0">
        {flat.loading && !flat.loaded ? (
          <div className="flex min-h-36 flex-1 items-center justify-center">
            <Spinner />
          </div>
        ) : flatError && !flat.loaded ? (
          <div
            className="flex min-h-36 flex-1 flex-col items-center justify-center gap-3 px-4 text-center"
            role="alert"
          >
            <TriangleAlertIcon className="size-5 text-destructive" aria-hidden="true" />
            <p className="text-sm text-muted-foreground">{t("Failed to load findings.")}</p>
            <Button size="sm" variant="outline" className="h-8 text-xs" onClick={() => void loadFlat()}>
              <RotateCcwIcon className="size-3.5" aria-hidden="true" />
              {t("Retry")}
            </Button>
          </div>
        ) : (
          <>
            {flatError && flat.loaded && (
              <div
                className="flex items-center gap-2 border-b bg-amber-500/10 px-4 py-2 text-xs text-amber-700 dark:text-amber-400"
                role="status"
              >
                <TriangleAlertIcon className="size-3.5 shrink-0" aria-hidden="true" />
                <span className="min-w-0 flex-1">{t("Refresh failed; showing the last successful results.")}</span>
                <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => void loadFlat()}>
                  {t("Retry")}
                </Button>
              </div>
            )}
            <FindingsTable
              items={flat.items}
              selectAllLabel={t("Select all on this page")}
              containerClassName="scrollbar-soft min-h-0 flex-1 overflow-y-auto overscroll-contain"
              {...rowProps}
            />
            <TablePagination
              page={flatPage}
              pageSize={flatPageSize}
              total={flat.total}
              onPageChange={(nextPage) => dispatch({ type: "pagination/pageChanged", page: nextPage })}
              onPageSizeChange={(nextSize) => {
                dispatch({ type: "pagination/sizeChanged", size: nextSize });
              }}
              pageSizeOptions={[10, 20, 50, 100]}
            />
          </>
        )}
      </CardContent>
    </Card>
  );

  const activeFindingStatus = status === "all" ? null : statusMeta("finding", status);
  const activeReportState = reportState === "all" ? null : REPORT_STATE_META[reportState];
  const activeVerification = verificationStatus === "all" ? null : VERIFICATION_META[verificationStatus];

  return (
    <div className="flex h-full min-h-0 flex-col gap-4 md:gap-6">
      <PageHeader
        title={t("Findings")}
        description={t("Cross-task vulnerability overview")}
        tabs={
          <Tabs
            value={view}
            onValueChange={(v) => {
              const next = v as FindingView;
              setUrlView(next);
              dispatch({ type: "viewChanged", view: next });
            }}
          >
            <TabsList>
              <TabsTrigger value="flat">{t("All findings")}</TabsTrigger>
              <TabsTrigger value="issues">{t("By issue")}</TabsTrigger>
              <TabsTrigger value="grouped">{t("By task")}</TabsTrigger>
              <TabsTrigger value="asset">{t("By asset")}</TabsTrigger>
            </TabsList>
          </Tabs>
        }
      />
      {view === "issues" ? (
        <IssuesView company={company} />
      ) : (
        <div className="flex min-h-0 flex-1 flex-col gap-4 md:gap-6">
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 2xl:grid-cols-8">
            {statCards.map((stat) => {
              const StatIcon = stat.icon;
              return (
                <StatCard
                  key={stat.label}
                  label={stat.label}
                  value={stat.value}
                  tone={stat.tone}
                  icon={<StatIcon className="size-4" aria-hidden="true" />}
                  compact
                />
              );
            })}
          </div>
          {statsFailed && (
            <div
              className="flex items-center gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-400"
              role="status"
            >
              <TriangleAlertIcon className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="min-w-0 flex-1">{t("Failed to refresh summary statistics.")}</span>
              <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => void loadStats()}>
                {t("Retry")}
              </Button>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-2">
            <InputGroup className="w-full sm:w-72">
              <InputGroupInput
                type="search"
                className="text-xs md:text-xs"
                value={search}
                onChange={(event) => dispatch({ type: "filterChanged", patch: { search: event.target.value } })}
                placeholder={t("Search findings")}
                aria-label={t("Search findings")}
              />
              <InputGroupAddon>
                <SearchIcon aria-hidden="true" />
              </InputGroupAddon>
            </InputGroup>
            <Button
              type="button"
              size="sm"
              variant={includeBody ? "secondary" : "outline"}
              className="h-8 text-xs"
              aria-pressed={includeBody}
              title={t("Search evidence and reports")}
              onClick={() => dispatch({ type: "filterChanged", patch: { includeBody: !includeBody } })}
            >
              {t("Search evidence and reports")}
            </Button>

            <ToggleGroup
              type="single"
              value={severity}
              onValueChange={(value) =>
                value && dispatch({ type: "filterChanged", patch: { severity: value as "all" | Severity } })
              }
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
              value={status}
              onValueChange={(v) => dispatch({ type: "filterChanged", patch: { status: v as "all" | FindingStatus } })}
            >
              <SelectTrigger className="w-[7.5rem] justify-center gap-1.5 px-2 text-xs">
                {activeFindingStatus ? (
                  <>
                    <ToneDot tone={activeFindingStatus.tone} />
                    <span className={cn("truncate", toneText[activeFindingStatus.tone])}>
                      {activeFindingStatus.label}
                    </span>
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
              value={reportState}
              onValueChange={(v) =>
                dispatch({ type: "filterChanged", patch: { reportState: v as "all" | FindingReportState } })
              }
            >
              <SelectTrigger className="w-36 justify-center gap-1.5 px-2 text-xs">
                {activeReportState ? (
                  <>
                    <ToneDot tone={activeReportState.tone} />
                    <span className={cn("truncate", toneText[activeReportState.tone])}>{activeReportState.label}</span>
                  </>
                ) : (
                  <span className="truncate">{t("All report stages")}</span>
                )}
              </SelectTrigger>
              <SelectContent position="popper">
                <SelectItem value="all" className="justify-center pl-8 text-center">
                  {t("All report stages")}
                </SelectItem>
                {FINDING_REPORT_STATES.map((st) => (
                  <StatusSelectItem key={st} value={st} tone={REPORT_STATE_META[st].tone}>
                    {REPORT_STATE_META[st].label}
                  </StatusSelectItem>
                ))}
              </SelectContent>
            </Select>

            <Select
              value={verificationStatus}
              onValueChange={(v) =>
                dispatch({ type: "filterChanged", patch: { verificationStatus: v as "all" | VerificationStatus } })
              }
            >
              <SelectTrigger className="w-44 justify-center gap-1.5 px-2 text-xs">
                {activeVerification ? (
                  <>
                    <ToneDot tone={activeVerification.tone} />
                    <span className={cn("truncate", toneText[activeVerification.tone])}>
                      {activeVerification.label}
                    </span>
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
              onValueChange={(v) => dispatch({ type: "filterChanged", patch: { vulnclass: v } })}
            >
              <SelectTrigger className="w-40 text-xs">
                <SelectValue placeholder={t("Vulnerability type")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("All types")}</SelectItem>
                {stats.vulnclasses.map((vc) => (
                  <SelectItem key={vc} value={vc}>
                    {vc}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>

            <Select value={task} onValueChange={(v) => dispatch({ type: "filterChanged", patch: { task: v } })}>
              <SelectTrigger className="w-48 text-xs">
                <SelectValue placeholder={t("Task")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("All tasks")}</SelectItem>
                <SelectItem value={UNASSIGNED_TASK}>{t("Unlinked / task deleted")}</SelectItem>
                {(stats.tasks ?? []).map((option) => {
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
              onValueChange={(v) => dispatch({ type: "filterChanged", patch: { sort: v as "severity" | "time" } })}
            >
              <SelectTrigger className="w-36 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="severity">{t("By severity")}</SelectItem>
                <SelectItem value="time">{t("By time")}</SelectItem>
              </SelectContent>
            </Select>

            {hasActiveFilters && (
              <Button variant="ghost" size="sm" className="h-8 text-xs" onClick={clearFilters}>
                <FilterXIcon className="size-3.5" />
                {t("Clear filters")}
              </Button>
            )}

            <div className="ml-auto flex items-center gap-3">
              {selectedIds.size > 0 && (
                <div className="flex items-center gap-2">
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {t("{count} selected", { count: selectedIds.size })}
                  </span>
                  <Select
                    value=""
                    onValueChange={(v) => {
                      if (v) void applyBulkStatus(v as FindingStatus);
                    }}
                    disabled={bulkBusy}
                  >
                    <SelectTrigger className="w-32 text-xs" aria-label={t("Set the status of the selected findings")}>
                      <SelectValue placeholder={bulkBusy ? t("Updating…") : t("Set status")} />
                    </SelectTrigger>
                    <SelectContent>
                      {FINDING_STATUSES.map((st) => (
                        <StatusSelectItem key={st} value={st} tone={statusMeta("finding", st).tone}>
                          {statusMeta("finding", st).label}
                        </StatusSelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <Select
                    value=""
                    onValueChange={(v) => {
                      if (v) void applyBulkReportState(v as FindingReportState);
                    }}
                    disabled={bulkBusy}
                  >
                    <SelectTrigger
                      className="w-36 text-xs"
                      aria-label={t("Set the report stage of the selected findings")}
                    >
                      <SelectValue placeholder={bulkBusy ? t("Updating…") : t("Set report stage")} />
                    </SelectTrigger>
                    <SelectContent>
                      {FINDING_REPORT_STATES.map((st) => (
                        <StatusSelectItem key={st} value={st} tone={REPORT_STATE_META[st].tone}>
                          {REPORT_STATE_META[st].label}
                        </StatusSelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}
              <Button size="sm" variant="outline" className="h-8 text-xs" onClick={openExport}>
                <DownloadIcon /> {t("Export")}
              </Button>
            </div>
          </div>

          {view === "flat" && flatListCard}

          {view === "asset" && (
            <div className="grid min-h-0 flex-1 items-stretch gap-4 lg:auto-rows-fr lg:grid-cols-[20rem_minmax(0,1fr)] xl:grid-cols-[24rem_minmax(0,1fr)]">
              <Card className="gap-0 self-start py-3 lg:sticky lg:top-4">
                <CardContent className="flex flex-col px-3">
                  {assetTree.loading && !assetTree.loaded ? (
                    <div className="flex min-h-36 items-center justify-center">
                      <Spinner />
                    </div>
                  ) : (
                    <AssetTree
                      nodes={assetTree.nodes}
                      selected={assetScope}
                      onSelect={setAssetScope}
                      loading={assetTree.loading}
                      truncated={assetTree.truncated}
                      droppedKinds={assetTree.droppedKinds}
                      findingTotal={assetTree.findingTotal}
                      onRefresh={() => void loadAssetTree()}
                    />
                  )}
                </CardContent>
              </Card>
              <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-1 text-sm text-muted-foreground">
                  <button
                    type="button"
                    className={cn("hover:text-foreground", assetScope === null && "font-medium text-foreground")}
                    onClick={() => setAssetScope(null)}
                  >
                    {t("All assets")}
                  </button>
                  {assetPath.map((node) => (
                    <React.Fragment key={node.key}>
                      <ChevronRightIcon className="size-3.5 shrink-0" aria-hidden="true" />
                      <button
                        type="button"
                        className={cn(
                          "max-w-[16rem] truncate hover:text-foreground",
                          node.key === assetScope && "font-medium text-foreground",
                        )}
                        title={node.label}
                        onClick={() => setAssetScope(node.key)}
                      >
                        {node.display}
                      </button>
                    </React.Fragment>
                  ))}
                  <span className="ml-auto shrink-0 text-xs tabular-nums">
                    {t("{count} in total", { count: flat.total })}
                  </span>
                </div>
                {flatListCard}
              </div>
            </div>
          )}

          {view === "grouped" && (
            <div className="flex flex-col gap-3">
              {grouped.failed && (
                <div
                  className="flex items-center gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-400"
                  role="status"
                >
                  <TriangleAlertIcon className="size-3.5 shrink-0" aria-hidden="true" />
                  <span className="min-w-0 flex-1">{t("Failed to refresh task groups.")}</span>
                  <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => void refreshGroups()}>
                    {t("Retry")}
                  </Button>
                </div>
              )}
              {grouped.loading && !grouped.loaded ? (
                <div className="flex min-h-36 items-center justify-center">
                  <Spinner />
                </div>
              ) : (
                <>
                  {groups.map((group) => {
                    const key = findingGroupKey(group);
                    const groupOpen = expandedGroups.has(key);
                    const state = groupFindings[key] ?? {
                      items: [],
                      total: group.count,
                      page: 1,
                      pageSize: 10,
                      loaded: false,
                      loading: false,
                    };
                    return (
                      <Card key={key} className="gap-0 py-0">
                        <CardHeader className="px-4 py-3">
                          <div className="flex min-w-0 flex-wrap items-center gap-3">
                            <button
                              type="button"
                              className="flex min-w-0 flex-1 items-center gap-3 text-left"
                              aria-expanded={groupOpen}
                              onClick={() => toggleGroup(key)}
                            >
                              <ChevronRightIcon
                                className={cn(
                                  "size-4 shrink-0 text-muted-foreground transition-transform",
                                  groupOpen && "rotate-90",
                                )}
                              />
                              <div className="flex min-w-0 flex-col gap-1">
                                <CardTitle className="truncate text-sm">
                                  {group.task_id === null
                                    ? t("Unlinked / task deleted")
                                    : group.task_name
                                      ? t("{name} (task #{id})", { name: group.task_name, id: group.task_id })
                                      : t("Task #{id}", { id: group.task_id })}
                                </CardTitle>
                                <CardDescription className="truncate" title={group.task_description}>
                                  {group.task_description || t("Source task unavailable")}
                                </CardDescription>
                              </div>
                            </button>
                            <div className="flex flex-wrap items-center gap-2">
                              {group.task_status && <StatusBadge domain="task" value={group.task_status} dot />}
                              {SEVERITIES.map((level) => {
                                const count = group[level];
                                if (count === 0) return null;
                                return (
                                  <span key={level} className="inline-flex items-center gap-1">
                                    <StatusBadge domain="severity" value={level} dot />
                                    <span className="text-xs tabular-nums text-muted-foreground">{count}</span>
                                  </span>
                                );
                              })}
                              <span className="text-xs tabular-nums text-muted-foreground">
                                {formatShortDateTime(group.last_found_at, { seconds: false })}
                              </span>
                              {group.task_id !== null && (
                                <Button size="icon-sm" variant="ghost" asChild>
                                  <Link
                                    href={`/function/tasks/detail?id=${group.task_id}`}
                                    aria-label={t("View task #{id}", { id: group.task_id })}
                                  >
                                    <ArrowUpRightIcon />
                                  </Link>
                                </Button>
                              )}
                            </div>
                          </div>
                        </CardHeader>
                        {groupOpen && (
                          <CardContent className="px-0">
                            {state.loading && !state.loaded ? (
                              <div className="flex min-h-36 items-center justify-center">
                                <Spinner />
                              </div>
                            ) : (
                              <>
                                <FindingsTable
                                  items={state.items}
                                  selectAllLabel={t("Select all on this page in this group")}
                                  {...rowProps}
                                />
                                <TablePagination
                                  page={state.page}
                                  pageSize={state.pageSize}
                                  total={state.total}
                                  onPageChange={(nextPage) => void loadGroup(key, nextPage, state.pageSize)}
                                  onPageSizeChange={(nextSize) => void loadGroup(key, 1, nextSize)}
                                />
                              </>
                            )}
                          </CardContent>
                        )}
                      </Card>
                    );
                  })}
                  {groups.length === 0 && grouped.loaded && (
                    <Card>
                      <CardContent className="py-12 text-center text-sm text-muted-foreground">
                        {t("No matching findings.")}
                      </CardContent>
                    </Card>
                  )}
                  {groups.length > 0 && (
                    <TablePagination
                      page={page}
                      pageSize={pageSize}
                      total={groupTotal}
                      onPageChange={(nextPage) =>
                        dispatch({
                          type: "groupPagination",
                          action: { type: "pagination/pageChanged", page: nextPage },
                        })
                      }
                      onPageSizeChange={(nextPageSize) => {
                        dispatch({
                          type: "groupPagination",
                          action: { type: "pagination/sizeChanged", size: nextPageSize },
                        });
                      }}
                      pageSizeOptions={[5, 10, 20]}
                    />
                  )}
                </>
              )}
            </div>
          )}
        </div>
      )}

      {retestFinding?.finding_id ? (
        <FindingRetestDialog
          key={retestFinding.finding_id}
          findingId={retestFinding.finding_id}
          findingName={retestFinding.name || retestFinding.vulnclass || retestFinding.summary}
          onStarted={(retest) => {
            const findingId = retestFinding.finding_id;
            if (!findingId || retest.conversation_id == null || !["pending", "running"].includes(retest.status)) return;
            retestRefreshVersion.current++;
            const active: ActiveFindingRetest = {
              id: retest.id,
              finding_id: findingId,
              conversation_id: retest.conversation_id,
              status: retest.status === "pending" ? "pending" : "running",
            };
            dispatch({ type: "retestStarted", retest: active });
          }}
          onClose={() => setRetestFinding(null)}
        />
      ) : null}

      <Dialog
        open={deepenFinding !== null}
        onOpenChange={(open) => {
          if (open || deepening) return;
          dispatch({ type: "deepenClosed" });
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("Deepen exploitation")}</DialogTitle>
            <DialogDescription className="break-words">
              {t(
                "A priority-10 worker intent will be created in the original task #{id} to run secondary verification based on this vulnerability:",
                { id: deepenFinding?.task_id ?? "" },
              )}{" "}
              {deepenFinding?.name || deepenFinding?.vulnclass || deepenFinding?.summary}
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="finding-deepen-description">{t("Exploitation description")}</FieldLabel>
              <Textarea
                id="finding-deepen-description"
                value={deepen.description}
                onChange={(event) => dispatch({ type: "deepenDescriptionChanged", description: event.target.value })}
                maxLength={4000}
                placeholder={t(
                  "Describe the exploitation path to verify, boundary conditions, targets, or expected evidence",
                )}
                disabled={deepening}
              />
              <FieldDescription className="flex justify-between gap-3">
                <span>{t("The new intent inherits this vulnerability's asset anchors.")}</span>
                <span className="shrink-0 tabular-nums">{deepen.description.length} / 4000</span>
              </FieldDescription>
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                dispatch({ type: "deepenClosed" });
              }}
              disabled={deepening}
            >
              {t("Cancel")}
            </Button>
            <Button onClick={submitDeepen} disabled={deepening || !deepen.description.trim()}>
              {deepening && <Spinner data-icon="inline-start" />}
              {t("Create deepen intent")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={exportDialog.open}
        onOpenChange={(open) => dispatch({ type: "exportDialogChanged", patch: { open } })}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("Export findings")}</DialogTitle>
            <DialogDescription>
              {t("Choose the export scope and format; the browser downloads the file automatically once generated.")}
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-5 py-1">
            <div className="flex flex-col gap-2">
              <span className="text-xs text-muted-foreground">{t("Export scope")}</span>
              <RadioGroup
                value={exportDialog.scope}
                onValueChange={(v) => dispatch({ type: "exportDialogChanged", patch: { scope: v as ExportScope } })}
              >
                <label htmlFor="export-scope-filtered" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-scope-filtered" value="filtered" />{" "}
                  {t("Export the current filter results ({count} items)", { count: filteredTotal })}
                </label>
                <label htmlFor="export-scope-all" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-scope-all" value="all" /> {t("Export all")}
                </label>
                <label
                  htmlFor="export-scope-selected"
                  className={cn("flex items-center gap-2 text-sm", selectedIds.size === 0 && "text-muted-foreground")}
                >
                  <RadioGroupItem id="export-scope-selected" value="selected" disabled={selectedIds.size === 0} />
                  {t("Export the {count} selected items", { count: selectedIds.size })}
                </label>
              </RadioGroup>
            </div>

            <div className="flex flex-col gap-2">
              <span className="text-xs text-muted-foreground">{t("Export format")}</span>
              <RadioGroup
                value={exportDialog.format}
                onValueChange={(v) => dispatch({ type: "exportDialogChanged", patch: { format: v as ExportFormat } })}
              >
                <label htmlFor="export-format-md-single" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-md-single" value="md-single" />{" "}
                  {t("Markdown summary report (a single .md file)")}
                </label>
                <label htmlFor="export-format-md-zip" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-md-zip" value="md-zip" />{" "}
                  {t("Markdown per finding (one .md per vulnerability, packaged as .zip)")}
                </label>
                <label htmlFor="export-format-csv" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-csv" value="csv" /> {t("CSV table (.csv)")}
                </label>
                <label htmlFor="export-format-json" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-json" value="json" /> JSON (.json)
                </label>
              </RadioGroup>
            </div>

            <div className="flex flex-col gap-2 border-t pt-4">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs text-muted-foreground">{t("Recent background exports")}</span>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2 text-xs"
                  disabled={exportJobsLoading}
                  onClick={() => void refreshExportJobs()}
                >
                  {t("Refresh")}
                </Button>
              </div>
              {exportJobs.length === 0 ? (
                <p className="rounded-md border border-dashed px-3 py-2 text-muted-foreground text-xs">
                  {t("No background exports yet.")}
                </p>
              ) : (
                <div className="max-h-44 space-y-1.5 overflow-y-auto pr-1">
                  {exportJobs.map((job) => {
                    const activeJob = job.status === "queued" || job.status === "running";
                    return (
                      <div
                        key={job.id}
                        className="flex items-center gap-2 rounded-md border bg-muted/15 px-2.5 py-2 text-xs"
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <span className="font-medium">#{job.id}</span>
                            <span className="text-muted-foreground">{job.format}</span>
                            <span className="text-muted-foreground">
                              {job.status === "queued"
                                ? t("Queued")
                                : job.status === "running"
                                  ? `${job.progress}% · ${job.stage}`
                                  : job.status === "succeeded"
                                    ? t("Ready")
                                    : job.status === "failed"
                                      ? t("Failed")
                                      : t("Cancelled")}
                            </span>
                          </div>
                          {job.error ? (
                            <div className="mt-0.5 truncate text-[10px] text-rose-500" title={job.error}>
                              {job.error}
                            </div>
                          ) : null}
                        </div>
                        {activeJob ? (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-7 px-2 text-[11px]"
                            onClick={() => void cancelExportJob(job)}
                          >
                            <XIcon className="size-3" />
                            {t("Cancel")}
                          </Button>
                        ) : job.status === "succeeded" ? (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-7 px-2 text-[11px]"
                            onClick={() => void downloadExportJob(job)}
                          >
                            <DownloadIcon className="size-3" />
                            {t("Download")}
                          </Button>
                        ) : (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-7 px-2 text-[11px]"
                            onClick={() => void retryExportJob(job)}
                          >
                            <RotateCcwIcon className="size-3" />
                            {t("Retry")}
                          </Button>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>

          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => dispatch({ type: "exportDialogChanged", patch: { open: false } })}
              disabled={exporting}
            >
              {t("Cancel")}
            </Button>
            <Button
              onClick={doExport}
              disabled={exporting || (exportDialog.scope === "selected" && selectedIds.size === 0)}
            >
              <DownloadIcon /> {exporting ? t("Exporting…") : t("Export")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
