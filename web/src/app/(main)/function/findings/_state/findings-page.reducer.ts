import { createList, isListAction, type ListAction, type ListState, listReducer } from "@/lib/reducers/list";
import {
  createPagination,
  isPaginationAction,
  type Pagination,
  type PaginationAction,
  paginationReducer,
  toFirstPage,
} from "@/lib/reducers/pagination";
import {
  createRequests,
  isRequestAction,
  type RequestAction,
  type Requests,
  requestReducer,
} from "@/lib/reducers/request";
import { isSelectionAction, type SelectionAction, selectionReducer } from "@/lib/reducers/selection";
import { mergePatch, setSlice } from "@/lib/reducers/slice";
import type {
  ActiveFindingRetest,
  Finding,
  FindingAssetNode,
  FindingGroup,
  FindingReportState,
  FindingStats,
  FindingStatus,
  Severity,
  VerificationStatus,
} from "@/lib/types";

import type { FindingEdit, FindingReport } from "../_components/findings-table";

// List views: flat = one big cross-task table (default); grouped = collapsible groups by task;
// asset = left asset tree + the findings under that subtree on the right.
export type FindingView = "issues" | "flat" | "grouped" | "asset";

export const FINDING_VIEWS: FindingView[] = ["flat", "issues", "grouped", "asset"];

// One-shot snapshot of the asset tree. Unlike the other two views, the asset view doesn't poll:
// it re-queries on view entry, filter changes, or finding mutations made on this page.
export interface AssetTreeState {
  nodes: FindingAssetNode[];
  findingTotal: number;
  truncated: boolean;
  droppedKinds: string[];
  loaded: boolean;
  loading: boolean;
}

export const EMPTY_ASSET_TREE: AssetTreeState = {
  nodes: [],
  findingTotal: 0,
  truncated: false,
  droppedKinds: [],
  loaded: false,
  loading: false,
};

// In the grouped view, every expanded task group carries its own pagination state, independent of the others.
export interface GroupFindingsState {
  items: Finding[];
  total: number;
  page: number;
  pageSize: number;
  loaded: boolean;
  loading: boolean;
}

// The flat view's list (shared list slice). Its page number lives in its own pagination slice (not inside the
// snapshot), so a filter change resets it and triggers a reload.
export const EMPTY_FLAT_STATE: ListState<Finding> = createList();

export const EMPTY_STATS: FindingStats = {
  total: 0,
  pending: 0,
  submitted: 0,
  accepted: 0,
  critical: 0,
  high: 0,
  medium: 0,
  low: 0,
  vulnclasses: [],
  tasks: [],
};

export type FindingSort = "severity" | "time";
export type ExportScope = "filtered" | "all" | "selected";
export type ExportFormat = "md-single" | "md-zip" | "csv" | "json";

/** Finding filters shared by every view. */
export type FindingsFilters = {
  severity: "all" | Severity;
  status: "all" | FindingStatus;
  reportState: "all" | FindingReportState;
  verificationStatus: "all" | VerificationStatus;
  vulnclass: string;
  task: string;
  sort: FindingSort;
  /** Raw search box value, updated on every keystroke. */
  search: string;
  /** Trimmed, debounced search actually sent to the API. */
  query: string;
  /** Also search evidence, reports and translated reports. Defaults to off. */
  includeBody: boolean;
  /** Show duplicate observations (canonical findings stay visible either way). */
  showDuplicates: boolean;
};

/** Filters persisted to localStorage (everything except the search box). */
export type FindingListPreferences = Omit<FindingsFilters, "search" | "query">;

export type AssetViewState = {
  tree: AssetTreeState;
  /** Selected asset node key; null = all assets. */
  scope: string | null;
};

export type GroupedViewState = {
  groups: FindingGroup[];
  groupTotal: number;
  /** Findings across all groups under the current filters (the group API's finding_total). */
  findingTotal: number;
  loading: boolean;
  loaded: boolean;
  failed: boolean;
  expanded: Set<string>;
  findings: Record<string, GroupFindingsState>;
};

export type FindingStatsState = {
  data: FindingStats;
  loaded: boolean;
  failed: boolean;
};

/** User-triggered requests: bulk status/report-stage update, export, deepen submit, inline save. */
export type FindingsRequestKey = "bulkUpdate" | "export" | "deepen" | "save";

/** Export dialog: scope (current filter / all / selected) × format (single md / per-finding md zip / csv / json). */
export type ExportDialogState = {
  open: boolean;
  scope: ExportScope;
  format: ExportFormat;
};

export type DeepenDialogState = {
  finding: Finding | null;
  description: string;
};

export type RetestState = {
  /** Finding shown in the retest dialog. */
  finding: Finding | null;
  /** Active retests keyed by finding_id. */
  active: Record<string, ActiveFindingRetest>;
};

/** The single expanded row and its inline edit buffer (name/category/severity). */
export type ExpandedRowState = {
  /** The expanded row's findingRowKey; null = all collapsed. */
  key: string | null;
  edit: FindingEdit | null;
};

export type FindingsPageState = {
  view: FindingView;
  /** False until saved list preferences have been read from localStorage. */
  preferencesHydrated: boolean;
  filters: FindingsFilters;
  flat: ListState<Finding>;
  /** True when the most recent flat-list request failed (first load or background refresh). */
  flatError: boolean;
  /** The flat (and asset) view's pager; one-based pages. */
  pagination: Pagination;
  asset: AssetViewState;
  grouped: GroupedViewState;
  /** The grouped view's pager over task groups; one-based pages. */
  groupPagination: Pagination;
  stats: FindingStatsState;
  /** Export selection: tracked by finding_id (the standalone table's id), preserved across pages. */
  selection: Set<string>;
  requests: Requests<FindingsRequestKey>;
  exportDialog: ExportDialogState;
  deepen: DeepenDialogState;
  retest: RetestState;
  expandedRow: ExpandedRowState;
  /** Detailed-report cache keyed by findingRowKey. */
  reports: Record<string, FindingReport>;
};

export type FindingEditUpdate = FindingEdit | null | ((current: FindingEdit | null) => FindingEdit | null);

export type FindingsPageAction =
  | PaginationAction
  | ListAction<Finding>
  | SelectionAction<string>
  | RequestAction<FindingsRequestKey>
  /** A `pagination/*` action for the grouped view's pager. */
  | { type: "groupPagination"; action: PaginationAction }
  | { type: "viewChanged"; view: FindingView }
  | { type: "preferencesRestored"; view?: FindingView; filters: Partial<FindingListPreferences> }
  | { type: "filterChanged"; patch: Partial<FindingsFilters> }
  | { type: "searchDebounced" }
  /** Shared filter/scope changed: invalidate derived state, selection, reports and stats. */
  | { type: "filterFingerprintChanged" }
  /** Only the sort order changed: reset list pagination/snapshots, keep scope/tree/stats/selection. */
  | { type: "sortChanged" }
  | { type: "assetScopeSelected"; scope: string | null }
  | { type: "assetTreeCleared" }
  | { type: "assetTreeLoadStarted" }
  | {
      type: "assetTreeLoaded";
      nodes: FindingAssetNode[];
      findingTotal: number;
      truncated: boolean;
      droppedKinds: string[];
    }
  | { type: "assetTreeLoadFailed" }
  | { type: "groupsLoadStarted" }
  | { type: "groupsLoaded"; groups: FindingGroup[]; groupTotal: number; findingTotal: number }
  | { type: "groupsLoadFailed" }
  | { type: "groupToggled"; key: string; open: boolean }
  | { type: "groupLoadStarted"; key: string; page: number; pageSize: number }
  | { type: "groupLoaded"; key: string; items: Finding[]; total: number; page: number; pageSize: number }
  | { type: "groupLoadFailed"; key: string; page: number; pageSize: number }
  | { type: "findingsUpdated"; update: (current: Finding[]) => Finding[] }
  | { type: "findingTotalsDecremented" }
  | { type: "findingDeleted"; findingId: string; rowKey: string }
  | { type: "statsLoaded"; stats: FindingStats }
  | { type: "statsRefreshed"; stats: FindingStats }
  | { type: "statsLoadFailed" }
  | { type: "selectionToggled"; ids: string[]; checked: boolean }
  | { type: "exportOpened" }
  | { type: "exportDialogChanged"; patch: Partial<ExportDialogState> }
  | { type: "deepenOpened"; finding: Finding }
  | { type: "deepenClosed" }
  | { type: "deepenDescriptionChanged"; description: string }
  | { type: "retestTargetChanged"; finding: Finding | null }
  | { type: "activeRetestsLoaded"; active: Record<string, ActiveFindingRetest> }
  | { type: "retestStarted"; retest: ActiveFindingRetest }
  | { type: "rowExpanded"; key: string; edit: FindingEdit }
  | { type: "rowCollapsed" }
  | { type: "editChanged"; edit: FindingEditUpdate }
  | { type: "reportLoadStarted"; key: string }
  | { type: "reportLoaded"; key: string; text: string; textZh?: string; stale?: boolean }
  | { type: "reportLoadFailed"; key: string }
  | { type: "reportInvalidated"; key: string }
  | { type: "reportZhStarted"; key: string }
  | { type: "reportZhLoaded"; key: string; textZh: string }
  | { type: "reportZhFailed"; key: string; error: string };

export function createInitialFindingsPageState(): FindingsPageState {
  return {
    view: "flat",
    preferencesHydrated: false,
    filters: {
      severity: "all",
      status: "all",
      reportState: "all",
      verificationStatus: "all",
      vulnclass: "all",
      task: "all",
      sort: "severity",
      search: "",
      query: "",
      includeBody: false,
      showDuplicates: false,
    },
    flat: EMPTY_FLAT_STATE,
    flatError: false,
    pagination: createPagination(20, 1),
    asset: { tree: EMPTY_ASSET_TREE, scope: null },
    grouped: {
      groups: [],
      groupTotal: 0,
      findingTotal: 0,
      loading: false,
      loaded: false,
      failed: false,
      expanded: new Set(),
      findings: {},
    },
    groupPagination: createPagination(10, 1),
    stats: { data: EMPTY_STATS, loaded: false, failed: false },
    selection: new Set(),
    requests: createRequests(["bulkUpdate", "export", "deepen", "save"]),
    exportDialog: { open: false, scope: "filtered", format: "md-single" },
    deepen: { finding: null, description: "" },
    retest: { finding: null, active: {} },
    expandedRow: { key: null, edit: null },
    reports: {},
  };
}

function withFilters(state: FindingsPageState, patch: Partial<FindingsFilters>): FindingsPageState {
  const keys = Object.keys(patch) as (keyof FindingsFilters)[];
  if (keys.every((key) => patch[key] === undefined || patch[key] === state.filters[key])) return state;
  return { ...state, filters: { ...state.filters, ...patch } };
}

function withGroupFindings(state: FindingsPageState, findings: Record<string, GroupFindingsState>): FindingsPageState {
  return { ...state, grouped: { ...state.grouped, findings } };
}

function withReport(state: FindingsPageState, key: string, report: FindingReport): FindingsPageState {
  return { ...state, reports: { ...state.reports, [key]: report } };
}

export function findingsPageReducer(state: FindingsPageState, action: FindingsPageAction): FindingsPageState {
  if (isPaginationAction(action)) return setSlice(state, "pagination", paginationReducer(state.pagination, action));
  if (isListAction<Finding>(action)) {
    const flat = listReducer(state.flat, action);
    let flatError = state.flatError;
    if (action.type === "list/loadFailed") flatError = true;
    else if (
      action.type === "list/loadStarted" ||
      action.type === "list/loaded" ||
      action.type === "list/loadFinished" ||
      action.type === "list/cleared"
    ) {
      flatError = false;
    }
    if (flat === state.flat && flatError === state.flatError) return state;
    return { ...state, flat, flatError };
  }
  if (isSelectionAction<string>(action)) return setSlice(state, "selection", selectionReducer(state.selection, action));
  if (isRequestAction<FindingsRequestKey>(action)) {
    return setSlice(state, "requests", requestReducer(state.requests, action));
  }
  switch (action.type) {
    case "groupPagination":
      return setSlice(state, "groupPagination", paginationReducer(state.groupPagination, action.action));
    case "viewChanged":
      if (action.view === state.view) return state;
      return { ...state, view: action.view };
    case "preferencesRestored": {
      const restored = withFilters(state, action.filters);
      return { ...restored, view: action.view ?? restored.view, preferencesHydrated: true };
    }
    case "filterChanged":
      return withFilters(state, action.patch);
    case "searchDebounced":
      return withFilters(state, { query: state.filters.search.trim() });
    // Reset every view's pagination and expansion when a shared finding filter changes. Selection,
    // cached reports and derived totals all belong to the previous query and must not leak across it.
    // The asset scope/tree stay until the reloaded tree proves the node is gone (assetTreeLoaded).
    case "filterFingerprintChanged":
      return {
        ...state,
        flat: EMPTY_FLAT_STATE,
        flatError: false,
        pagination: toFirstPage(state.pagination),
        // In the asset view a selected node is kept until the reloaded tree proves it is gone;
        // every other view (or an unscoped asset view) drops the stale tree snapshot.
        asset:
          state.view === "asset" && state.asset.scope !== null ? state.asset : { tree: EMPTY_ASSET_TREE, scope: null },
        grouped: {
          groups: [],
          groupTotal: 0,
          findingTotal: 0,
          loading: false,
          loaded: false,
          failed: false,
          expanded: new Set(),
          findings: {},
        },
        groupPagination: toFirstPage(state.groupPagination),
        stats: { data: EMPTY_STATS, loaded: false, failed: false },
        selection: new Set(),
        reports: {},
        expandedRow: { ...state.expandedRow, key: null },
      };
    // Sorting only reorders the same result set: keep the selected asset scope/tree, stat cards,
    // selection and the open row. List snapshots and pagination restart from page one.
    case "sortChanged": {
      const findings: Record<string, GroupFindingsState> = {};
      for (const [key, group] of Object.entries(state.grouped.findings)) {
        findings[key] = {
          items: [],
          total: group.total,
          page: 1,
          pageSize: group.pageSize,
          loaded: false,
          loading: false,
        };
      }
      return {
        ...state,
        flat: EMPTY_FLAT_STATE,
        flatError: false,
        pagination: toFirstPage(state.pagination),
        grouped: { ...state.grouped, findings },
        groupPagination: toFirstPage(state.groupPagination),
      };
    }
    case "assetScopeSelected":
      if (action.scope === state.asset.scope) return state;
      // A different asset subtree is a different result set: drop the previous selection.
      return { ...state, asset: { ...state.asset, scope: action.scope }, selection: new Set() };
    case "assetTreeCleared":
      return { ...state, asset: { tree: EMPTY_ASSET_TREE, scope: null }, selection: new Set() };
    case "assetTreeLoadStarted":
      return { ...state, asset: { ...state.asset, tree: { ...state.asset.tree, loading: true } } };
    case "assetTreeLoaded": {
      // Filter changes keep the selected node while the tree reloads; fall back to "All assets"
      // only when the reloaded, untruncated tree no longer contains that node.
      const scope = state.asset.scope;
      const scopeStillExists = scope === null || action.truncated || action.nodes.some((node) => node.key === scope);
      return {
        ...state,
        asset: {
          ...state.asset,
          scope: scopeStillExists ? scope : null,
          tree: {
            nodes: action.nodes,
            findingTotal: action.findingTotal,
            truncated: action.truncated,
            droppedKinds: action.droppedKinds,
            loaded: true,
            loading: false,
          },
        },
      };
    }
    case "assetTreeLoadFailed":
      return { ...state, asset: { ...state.asset, tree: { ...state.asset.tree, loading: false } } };
    case "groupsLoadStarted":
      return { ...state, grouped: { ...state.grouped, loading: true } };
    case "groupsLoaded":
      return {
        ...state,
        grouped: {
          ...state.grouped,
          groups: action.groups,
          groupTotal: action.groupTotal,
          findingTotal: action.findingTotal,
          loading: false,
          loaded: true,
          failed: false,
        },
      };
    case "groupsLoadFailed":
      return { ...state, grouped: { ...state.grouped, loading: false, failed: true } };
    case "groupToggled": {
      const expanded = new Set(state.grouped.expanded);
      if (action.open) expanded.add(action.key);
      else expanded.delete(action.key);
      return { ...state, grouped: { ...state.grouped, expanded } };
    }
    case "groupLoadStarted": {
      const current = state.grouped.findings[action.key];
      return withGroupFindings(state, {
        ...state.grouped.findings,
        [action.key]: {
          items: current?.items ?? [],
          total: current?.total ?? 0,
          page: action.page,
          pageSize: action.pageSize,
          loaded: current?.loaded ?? false,
          loading: true,
        },
      });
    }
    case "groupLoaded":
      return withGroupFindings(state, {
        ...state.grouped.findings,
        [action.key]: {
          items: action.items,
          total: action.total,
          page: action.page,
          pageSize: action.pageSize,
          loaded: true,
          loading: false,
        },
      });
    case "groupLoadFailed":
      return withGroupFindings(state, {
        ...state.grouped.findings,
        [action.key]: {
          ...(state.grouped.findings[action.key] ?? {
            items: [],
            total: 0,
            page: action.page,
            pageSize: action.pageSize,
            loaded: false,
          }),
          loading: false,
        },
      });
    // Rewrites the same findings in both view caches at once, so switching views never shows stale state.
    case "findingsUpdated": {
      const findings: Record<string, GroupFindingsState> = {};
      for (const [key, group] of Object.entries(state.grouped.findings)) {
        findings[key] = { ...group, items: action.update(group.items) };
      }
      return {
        ...state,
        flat: { ...state.flat, items: action.update(state.flat.items) },
        grouped: { ...state.grouped, findings },
      };
    }
    case "findingTotalsDecremented":
      return {
        ...state,
        flat: { ...state.flat, total: Math.max(0, state.flat.total - 1) },
        grouped: { ...state.grouped, findingTotal: Math.max(0, state.grouped.findingTotal - 1) },
      };
    case "findingDeleted": {
      const deleted = findingsPageReducer(state, { type: "findingTotalsDecremented" });
      return {
        ...deleted,
        selection: selectionReducer(deleted.selection, {
          type: "selection/set",
          ids: [...deleted.selection].filter((id) => id !== action.findingId),
        }),
        expandedRow:
          deleted.expandedRow.key === action.rowKey ? { ...deleted.expandedRow, key: null } : deleted.expandedRow,
      };
    }
    case "statsLoaded":
      return { ...state, stats: { data: action.stats, loaded: true, failed: false } };
    case "statsRefreshed":
      return { ...state, stats: { ...state.stats, data: action.stats, failed: false } };
    case "statsLoadFailed":
      return { ...state, stats: { ...state.stats, failed: true } };
    // Checks or unchecks the given ids (one row or a whole page). Not `selection/toggled`: that flips a single id,
    // while the table passes the checkbox's target state.
    case "selectionToggled":
      return setSlice(
        state,
        "selection",
        selectionReducer(state.selection, { type: "selection/changed", ids: action.ids, selected: action.checked }),
      );
    // Default the scope to "Selected" if any rows are checked, else "Current filter".
    case "exportOpened":
      return {
        ...state,
        exportDialog: {
          ...state.exportDialog,
          open: true,
          scope: state.selection.size > 0 ? "selected" : "filtered",
        },
      };
    case "exportDialogChanged":
      return setSlice(state, "exportDialog", mergePatch(state.exportDialog, action.patch));
    case "deepenOpened":
      return { ...state, deepen: { ...state.deepen, finding: action.finding, description: "" } };
    case "deepenClosed":
      return { ...state, deepen: { ...state.deepen, finding: null, description: "" } };
    case "deepenDescriptionChanged":
      return { ...state, deepen: { ...state.deepen, description: action.description } };
    case "retestTargetChanged":
      return { ...state, retest: { ...state.retest, finding: action.finding } };
    case "activeRetestsLoaded":
      return { ...state, retest: { ...state.retest, active: action.active } };
    case "retestStarted":
      return {
        ...state,
        retest: { ...state.retest, active: { ...state.retest.active, [action.retest.finding_id]: action.retest } },
      };
    case "rowExpanded":
      return { ...state, expandedRow: { ...state.expandedRow, key: action.key, edit: action.edit } };
    case "rowCollapsed":
      return { ...state, expandedRow: { ...state.expandedRow, key: null, edit: null } };
    case "editChanged": {
      const edit = typeof action.edit === "function" ? action.edit(state.expandedRow.edit) : action.edit;
      if (edit === state.expandedRow.edit) return state;
      return { ...state, expandedRow: { ...state.expandedRow, edit } };
    }
    case "reportLoadStarted":
      return withReport(state, action.key, { status: "loading", text: "" });
    case "reportLoaded":
      return withReport(state, action.key, {
        status: "done",
        text: action.text,
        textZh: action.textZh ?? "",
        zhStatus: action.textZh?.trim() ? undefined : "idle",
        stale: action.stale,
      });
    case "reportLoadFailed":
      return withReport(state, action.key, { status: "error", text: "" });
    case "reportInvalidated": {
      if (!state.reports[action.key]) return state;
      const reports = { ...state.reports };
      delete reports[action.key];
      return { ...state, reports };
    }
    case "reportZhStarted": {
      const report = state.reports[action.key];
      if (report?.status !== "done") return state;
      return withReport(state, action.key, { ...report, zhStatus: "loading", zhError: "" });
    }
    case "reportZhLoaded": {
      const report = state.reports[action.key];
      if (!report) return state;
      return withReport(state, action.key, {
        ...report,
        textZh: action.textZh,
        zhStatus: undefined,
        zhError: "",
      });
    }
    case "reportZhFailed": {
      const report = state.reports[action.key];
      if (!report) return state;
      return withReport(state, action.key, { ...report, zhStatus: "error", zhError: action.error });
    }
  }
}
