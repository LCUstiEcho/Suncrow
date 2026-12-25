import {
  createInitialFindingsPageState,
  EMPTY_FLAT_STATE,
  FINDING_VIEWS,
  findingsPageReducer,
} from "./findings-page.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const reduce = (actions, state = createInitialFindingsPageState()) => actions.reduce(findingsPageReducer, state);

test("issues view is registered alongside the legacy views", () => {
  assert.deepEqual(FINDING_VIEWS, ["flat", "issues", "grouped", "asset"]);
  const s = reduce([{ type: "viewChanged", view: "issues" }]);
  assert.equal(s.view, "issues");
});

test("preferences restore filters and view and mark hydration", () => {
  const s = reduce([{ type: "preferencesRestored", view: "grouped", filters: { severity: "high", sort: "time" } }]);
  assert.equal(s.view, "grouped");
  assert.equal(s.filters.severity, "high");
  assert.equal(s.filters.sort, "time");
  assert.equal(s.filters.status, "all");
  assert.equal(s.preferencesHydrated, true);
  const empty = reduce([{ type: "preferencesRestored", filters: {} }]);
  assert.equal(empty.view, "flat");
  assert.equal(empty.preferencesHydrated, true);
});

test("filter fingerprint change resets pagination, expansion, selection, reports and stats but keeps the edit buffer", () => {
  const edit = { name: "x", vulnclass: "xss", severity: "high" };
  const s = reduce([
    { type: "viewChanged", view: "asset" },
    { type: "groupPagination", action: { type: "pagination/pageChanged", page: 3 } },
    { type: "pagination/pageChanged", page: 4 },
    { type: "list/loaded", items: [{ id: 1 }], total: 1 },
    { type: "list/loadFinished" },
    { type: "groupsLoaded", groups: [{ task_id: 7 }], groupTotal: 2, findingTotal: 9 },
    { type: "groupToggled", key: "7", open: true },
    { type: "groupLoadStarted", key: "7", page: 1, pageSize: 10 },
    { type: "statsLoaded", stats: { total: 9 } },
    { type: "selectionToggled", ids: ["f1", "f2"], checked: true },
    { type: "reportLoaded", key: "finding:1", text: "old report" },
    { type: "assetScopeSelected", scope: "host:a" },
    { type: "assetTreeLoaded", nodes: [{ key: "host:a" }], findingTotal: 1, truncated: false, droppedKinds: [] },
    { type: "rowExpanded", key: "finding:1", edit },
    { type: "filterFingerprintChanged" },
  ]);
  assert.equal(s.groupPagination.page, 1);
  assert.equal(s.grouped.expanded.size, 0);
  assert.deepEqual(s.grouped.findings, {});
  assert.deepEqual(s.grouped.groups, []);
  assert.equal(s.grouped.groupTotal, 0);
  assert.equal(s.grouped.findingTotal, 0);
  assert.equal(s.pagination.page, 1);
  assert.equal(s.flat, EMPTY_FLAT_STATE);
  assert.equal(s.selection.size, 0);
  assert.deepEqual(s.reports, {});
  assert.equal(s.stats.loaded, false);
  assert.equal(s.stats.data.total, 0);
  // The asset node stays selected while the tree reloads; assetTreeLoaded decides whether it still exists.
  assert.equal(s.asset.scope, "host:a");
  assert.equal(s.asset.tree.nodes.length, 1);
  assert.equal(s.expandedRow.key, null);
  assert.equal(s.expandedRow.edit, edit);
});

test("asset tree reload keeps a still-valid scope and falls back to all assets when it disappears", () => {
  const withScope = reduce([
    { type: "assetScopeSelected", scope: "host:a" },
    { type: "selectionToggled", ids: ["f1"], checked: true },
  ]);
  const stillThere = findingsPageReducer(withScope, {
    type: "assetTreeLoaded",
    nodes: [{ key: "root:r" }, { key: "host:a" }],
    findingTotal: 3,
    truncated: false,
    droppedKinds: [],
  });
  assert.equal(stillThere.asset.scope, "host:a");
  const gone = findingsPageReducer(withScope, {
    type: "assetTreeLoaded",
    nodes: [{ key: "host:b" }],
    findingTotal: 3,
    truncated: false,
    droppedKinds: [],
  });
  assert.equal(gone.asset.scope, null);
  const truncated = findingsPageReducer(withScope, {
    type: "assetTreeLoaded",
    nodes: [{ key: "host:b" }],
    findingTotal: 3,
    truncated: true,
    droppedKinds: [],
  });
  assert.equal(truncated.asset.scope, "host:a");
});

test("sortChanged resets list pagination/snapshots but keeps asset scope, tree, stats, selection and open row", () => {
  const edit = { name: "x", vulnclass: "xss", severity: "high" };
  const s = reduce([
    { type: "pagination/pageChanged", page: 4 },
    { type: "list/loaded", items: [{ id: 1 }], total: 40 },
    { type: "list/loadFinished" },
    { type: "groupPagination", action: { type: "pagination/pageChanged", page: 3 } },
    { type: "groupToggled", key: "7", open: true },
    { type: "groupLoaded", key: "7", items: [{ id: 2 }], total: 21, page: 2, pageSize: 10 },
    { type: "statsLoaded", stats: { total: 40 } },
    { type: "assetScopeSelected", scope: "host:a" },
    { type: "assetTreeLoaded", nodes: [{ key: "host:a" }], findingTotal: 1, truncated: false, droppedKinds: [] },
    { type: "selectionToggled", ids: ["f1"], checked: true },
    { type: "rowExpanded", key: "finding:1", edit },
    { type: "sortChanged" },
  ]);
  assert.equal(s.pagination.page, 1);
  assert.equal(s.flat, EMPTY_FLAT_STATE);
  assert.equal(s.groupPagination.page, 1);
  assert.equal(s.grouped.expanded.has("7"), true);
  assert.equal(s.grouped.findings["7"].page, 1);
  assert.equal(s.grouped.findings["7"].loaded, false);
  assert.equal(s.grouped.findings["7"].total, 21);
  assert.equal(s.asset.scope, "host:a");
  assert.equal(s.asset.tree.nodes.length, 1);
  assert.equal(s.stats.loaded, true);
  assert.deepEqual([...s.selection], ["f1"]);
  assert.equal(s.expandedRow.key, "finding:1");
  assert.equal(s.expandedRow.edit, edit);
});

test("asset scope change clears the selection of the previous subtree", () => {
  const s = reduce([
    { type: "selectionToggled", ids: ["f1", "f2"], checked: true },
    { type: "assetScopeSelected", scope: null },
  ]);
  assert.equal(s.selection.size, 2);
  const moved = findingsPageReducer(s, { type: "assetScopeSelected", scope: "host:a" });
  assert.equal(moved.selection.size, 0);
});

test("flat list error state distinguishes a failed first load from an empty result and clears on retry", () => {
  const failed = reduce([{ type: "list/loadStarted" }, { type: "list/loadFailed" }]);
  assert.equal(failed.flat.loaded, false);
  assert.equal(failed.flat.loading, false);
  assert.equal(failed.flatError, true);
  const retrying = findingsPageReducer(failed, { type: "list/loadStarted" });
  assert.equal(retrying.flatError, false);
  const loaded = findingsPageReducer(retrying, { type: "list/loaded", items: [], total: 0 });
  assert.equal(loaded.flatError, false);
  // A background refresh failure flags the stale snapshot instead of pretending it is fresh.
  const refreshed = findingsPageReducer(findingsPageReducer(loaded, { type: "list/loadFinished" }), {
    type: "list/loadStarted",
  });
  const failedRefresh = findingsPageReducer(refreshed, { type: "list/loadFailed" });
  assert.equal(failedRefresh.flatError, true);
  assert.equal(failedRefresh.flat.loaded, true);
});

test("stats failure keeps the last snapshot and can be retried", () => {
  const loaded = reduce([{ type: "statsLoaded", stats: { total: 4 } }]);
  const failed = findingsPageReducer(loaded, { type: "statsLoadFailed" });
  assert.equal(failed.stats.failed, true);
  assert.equal(failed.stats.loaded, true);
  assert.equal(failed.stats.data.total, 4);
  const retried = findingsPageReducer(failed, { type: "statsLoaded", stats: { total: 5 } });
  assert.equal(retried.stats.failed, false);
  assert.equal(retried.stats.data.total, 5);
});

test("group header loading failure keeps the previous groups and reports the failure", () => {
  const loaded = reduce([
    { type: "groupsLoadStarted" },
    { type: "groupsLoaded", groups: [{ task_id: 7 }], groupTotal: 1, findingTotal: 3 },
  ]);
  assert.equal(loaded.grouped.loaded, true);
  const failed = findingsPageReducer(loaded, { type: "groupsLoadFailed" });
  assert.equal(failed.grouped.failed, true);
  assert.equal(failed.grouped.loaded, true);
  assert.equal(failed.grouped.groups.length, 1);
  const reloaded = findingsPageReducer(failed, { type: "groupsLoadStarted" });
  assert.equal(reloaded.grouped.loading, true);
});

const _groupPagination = (action) => ({ type: "groupPagination", action });

test("group load lifecycle keeps the previous snapshot while loading and on failure", () => {
  const item = { id: 1 };
  const loaded = reduce([
    { type: "groupLoaded", key: "7", items: [item], total: 11, page: 2, pageSize: 10 },
    { type: "groupLoadStarted", key: "7", page: 1, pageSize: 10 },
  ]);
  assert.deepEqual(loaded.grouped.findings["7"], {
    items: [item],
    total: 11,
    page: 1,
    pageSize: 10,
    loaded: true,
    loading: true,
  });
  const failed = findingsPageReducer(loaded, { type: "groupLoadFailed", key: "7", page: 1, pageSize: 10 });
  assert.equal(failed.grouped.findings["7"].loading, false);
  assert.deepEqual(failed.grouped.findings["7"].items, [item]);
  const fresh = reduce([{ type: "groupLoadFailed", key: "9", page: 2, pageSize: 20 }]);
  assert.deepEqual(fresh.grouped.findings["9"], {
    items: [],
    total: 0,
    page: 2,
    pageSize: 20,
    loaded: false,
    loading: false,
  });
});

test("findingsUpdated rewrites the flat list and every group cache", () => {
  const s = reduce([
    { type: "list/loaded", items: [{ id: 1 }, { id: 2 }], total: 2 },
    { type: "groupLoaded", key: "a", items: [{ id: 2 }], total: 1, page: 1, pageSize: 10 },
    { type: "findingsUpdated", update: (items) => items.filter((f) => f.id !== 2) },
  ]);
  assert.deepEqual(s.flat.items, [{ id: 1 }]);
  assert.deepEqual(s.grouped.findings.a.items, []);
});

test("finding deletion drops it from the selection, decrements totals and collapses its row", () => {
  const s = reduce([
    { type: "list/loaded", items: [], total: 1 },
    { type: "groupsLoaded", groups: [], groupTotal: 1, findingTotal: 0 },
    { type: "selectionToggled", ids: ["f1", "f2"], checked: true },
    { type: "rowExpanded", key: "finding:f1", edit: { name: "", vulnclass: "", severity: "low" } },
    { type: "findingDeleted", findingId: "f1", rowKey: "finding:f1" },
  ]);
  assert.deepEqual([...s.selection], ["f2"]);
  assert.equal(s.flat.total, 0);
  assert.equal(s.grouped.findingTotal, 0);
  assert.equal(s.expandedRow.key, null);
  const other = reduce([
    { type: "rowExpanded", key: "finding:f2", edit: { name: "", vulnclass: "", severity: "low" } },
    { type: "findingDeleted", findingId: "f1", rowKey: "finding:f1" },
  ]);
  assert.equal(other.expandedRow.key, "finding:f2");
});

test("export dialog defaults its scope to the selection", () => {
  assert.equal(reduce([{ type: "exportOpened" }]).exportDialog.scope, "filtered");
  const s = reduce([
    { type: "exportDialogChanged", patch: { scope: "all" } },
    { type: "selectionToggled", ids: ["a"], checked: true },
    { type: "exportOpened" },
  ]);
  assert.equal(s.exportDialog.open, true);
  assert.equal(s.exportDialog.scope, "selected");
});

test("editChanged accepts values and functional updates", () => {
  const s = reduce([
    { type: "rowExpanded", key: "k", edit: { name: "a", vulnclass: "xss", severity: "low" } },
    { type: "editChanged", edit: (e) => (e ? { ...e, name: "b" } : e) },
  ]);
  assert.equal(s.expandedRow.edit.name, "b");
  const collapsed = reduce([{ type: "rowCollapsed" }], s);
  assert.equal(collapsed.expandedRow.key, null);
  assert.equal(collapsed.expandedRow.edit, null);
  assert.equal(findingsPageReducer(collapsed, { type: "editChanged", edit: (e) => e }), collapsed);
});

test("report translation lifecycle is scoped to the cached report", () => {
  const loaded = reduce([
    { type: "reportLoadStarted", key: "finding:1" },
    { type: "reportLoaded", key: "finding:1", text: "English report", textZh: "", stale: false },
  ]);
  assert.deepEqual(loaded.reports["finding:1"], {
    status: "done",
    text: "English report",
    textZh: "",
    zhStatus: "idle",
    stale: false,
  });

  const generating = findingsPageReducer(loaded, { type: "reportZhStarted", key: "finding:1" });
  assert.equal(generating.reports["finding:1"].zhStatus, "loading");
  const failed = findingsPageReducer(generating, {
    type: "reportZhFailed",
    key: "finding:1",
    error: "provider unavailable",
  });
  assert.equal(failed.reports["finding:1"].zhStatus, "error");
  assert.equal(failed.reports["finding:1"].zhError, "provider unavailable");

  const translated = findingsPageReducer(failed, {
    type: "reportZhLoaded",
    key: "finding:1",
    textZh: "中文报告",
  });
  assert.equal(translated.reports["finding:1"].textZh, "中文报告");
  assert.equal(translated.reports["finding:1"].zhStatus, undefined);
  assert.equal(translated.reports["finding:1"].zhError, "");
});

test("reportInvalidated drops only the affected cached report", () => {
  const s = reduce([
    { type: "reportLoaded", key: "finding:1", text: "one" },
    { type: "reportLoaded", key: "finding:2", text: "two" },
    { type: "reportInvalidated", key: "finding:1" },
  ]);
  assert.equal(s.reports["finding:1"], undefined);
  assert.equal(s.reports["finding:2"].text, "two");
  assert.equal(findingsPageReducer(s, { type: "reportInvalidated", key: "finding:3" }), s);
});
