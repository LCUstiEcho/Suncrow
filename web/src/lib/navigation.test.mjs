import {
  findingReturnHref,
  NAVIGATION_EVENT,
  ownerScopeURLParams,
  queryValueAccepted,
  readQuery,
  resolveOwnerScopeQuery,
  updateQuery,
} from "./navigation.ts";
import assert from "node:assert/strict";
import test from "node:test";

function browser(href) {
  const entries = [href];
  let index = 0;
  let notifications = 0;
  globalThis.window = {
    location: { href },
    history: {
      pushState(_state, _title, url) {
        entries.splice(++index, entries.length, String(url));
        window.location.href = String(url);
      },
      replaceState(_state, _title, url) {
        entries[index] = window.location.href = String(url);
      },
    },
    dispatchEvent(event) {
      assert.equal(event.type, NAVIGATION_EVENT);
      notifications++;
    },
  };
  return {
    entries,
    go(delta) {
      index += delta;
      window.location.href = entries[index];
    },
    get notifications() {
      return notifications;
    },
    get search() {
      return new URL(window.location.href).search;
    },
  };
}

test("task tabs survive back and forward without erasing id, focus or hash", () => {
  const b = browser("https://suncrow.test/function/tasks/detail?id=7&approval=9#event");
  updateQuery({ tab: "findings" });
  updateQuery({ tab: "report" });
  b.go(-1);
  assert.equal(readQuery(b.search, "tab", "sessions"), "findings");
  b.go(-1);
  assert.equal(readQuery(b.search, "tab", "sessions"), "sessions");
  b.go(1);
  assert.equal(readQuery(b.search, "tab", "sessions"), "findings");
  assert.equal(new URL(window.location.href).searchParams.get("id"), "7");
  assert.equal(new URL(window.location.href).searchParams.get("approval"), "9");
  assert.equal(new URL(window.location.href).hash, "#event");
});

test("repeated selection and reads do not create history entries", () => {
  const b = browser("https://suncrow.test/function/tasks?tab=archived");
  updateQuery({ tab: "archived" });
  readQuery(b.search, "tab", "current");
  assert.equal(b.entries.length, 1);
  assert.equal(b.notifications, 0);
});

test("a new selection after back drops only the forward branch", () => {
  const b = browser("https://suncrow.test/chat?c=1");
  updateQuery({ c: "2" });
  updateQuery({ c: "3" });
  b.go(-1);
  updateQuery({ c: "4" });
  assert.equal(b.entries.length, 3);
  assert.equal(readQuery(b.search, "c", ""), "4");
});

test("chat switches remove focus only from the new entry and preserve draft", () => {
  const b = browser("https://suncrow.test/chat?c=1&approval=99");
  updateQuery({ c: "2", approval: null });
  updateQuery({ c: "", approval: null });
  assert.equal(new URL(window.location.href).searchParams.get("c"), "");
  b.go(-1);
  assert.equal(readQuery(b.search, "c", ""), "2");
  b.go(-1);
  assert.equal(new URL(window.location.href).searchParams.get("approval"), "99");
});

test("restoring a preference replaces only the initial entry", () => {
  const b = browser("https://suncrow.test/function/findings");
  updateQuery({ view: "grouped" }, "replace");
  assert.equal(b.entries.length, 1);
  updateQuery({ view: "asset" });
  b.go(-1);
  assert.equal(readQuery(b.search, "view", "flat"), "grouped");
});

test("missing and invalid tabs fall back without a history write", () => {
  assert.equal(readQuery("?tab=unknown", "tab", "sessions", ["sessions", "findings"]), "sessions");
  assert.equal(readQuery("?id=1", "tab", "sessions"), "sessions");
});

test("an allowed query filter can be cleared back to its empty fallback", () => {
  const allowed = ["true", "false"];
  assert.equal(queryValueAccepted("", "", allowed), true);
  assert.equal(queryValueAccepted("true", "", allowed), true);
  assert.equal(queryValueAccepted("invalid", "", allowed), false);
});

test("finding return destinations are local and preserve the task context", () => {
  assert.equal(findingReturnHref(null), "/function/findings");
  assert.equal(findingReturnHref("7"), "/function/tasks/detail?id=7&tab=findings");
  assert.equal(findingReturnHref("x&tab=report"), "/function/tasks/detail?id=x%26tab%3Dreport&tab=findings");
});

test("owner_scope accepts canonical values and falls back to legacy company filters", () => {
  assert.deepEqual(resolveOwnerScopeQuery({ ownerScope: "all", companyId: "9" }), {
    kind: "all",
    companyId: null,
    value: "all",
    unassigned: false,
    source: "owner_scope",
  });
  assert.deepEqual(resolveOwnerScopeQuery({ ownerScope: "unassigned", storeCompanyId: 9 }), {
    kind: "unassigned",
    companyId: null,
    value: "unassigned",
    unassigned: true,
    source: "owner_scope",
  });
  assert.deepEqual(resolveOwnerScopeQuery({ ownerScope: "company:12", companyId: "9" }), {
    kind: "company",
    companyId: 12,
    value: "company:12",
    unassigned: false,
    source: "owner_scope",
  });
  assert.deepEqual(resolveOwnerScopeQuery({ companyId: "7", storeCompanyId: 9 }), {
    kind: "company",
    companyId: 7,
    value: "company:7",
    unassigned: false,
    source: "legacy",
  });
  assert.deepEqual(resolveOwnerScopeQuery({ unassigned: "1", companyId: "7" }), {
    kind: "unassigned",
    companyId: null,
    value: "unassigned",
    unassigned: true,
    source: "legacy",
  });
  assert.deepEqual(resolveOwnerScopeQuery({ ownerScope: "company:0", storeCompanyId: 9 }), {
    kind: "company",
    companyId: 9,
    value: "company:9",
    unassigned: false,
    source: "store",
  });
});

test("owner_scope writes canonical and legacy query parameters together", () => {
  assert.deepEqual(ownerScopeURLParams({ kind: "company", companyId: 12, value: "company:12" }), {
    owner_scope: "company:12",
    company_id: "12",
    unassigned: null,
  });
  assert.deepEqual(ownerScopeURLParams({ kind: "unassigned", companyId: null, value: "unassigned" }), {
    owner_scope: "unassigned",
    company_id: null,
    unassigned: "1",
  });
  assert.deepEqual(ownerScopeURLParams({ kind: "all", companyId: null, value: "all" }), {
    owner_scope: "all",
    company_id: null,
    unassigned: null,
  });
});
