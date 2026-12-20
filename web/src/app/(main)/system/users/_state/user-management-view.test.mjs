import {
  accountAuditDetailText,
  accountAuditRoleName,
  authMethodLabel,
  createLatestGuard,
  loadUserDetailBundle,
  loginAuditDetailText,
  loginAuditRangeSince,
  roleCapabilities,
  roleChangeDiff,
  summarizeUsers,
} from "./user-management-view.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("summarizeUsers counts administrators, disabled accounts and active sessions", () => {
  const summary = summarizeUsers([
    { role: "admin", disabled_at: null, active_sessions: 2 },
    { role: "operator", disabled_at: "2026-12-01T00:00:00Z", active_sessions: 0 },
    { role: "viewer", disabled_at: null, active_sessions: 1 },
  ]);
  assert.deepEqual(summary, { total: 3, administrators: 1, disabled: 1, activeSessions: 3 });
});

test("loginAuditRangeSince uses a fixed clock and returns an open range for all time", () => {
  const now = Date.parse("2026-12-16T12:00:00.000Z");
  assert.equal(loginAuditRangeSince("24h", now), "2026-12-15T12:00:00.000Z");
  assert.equal(loginAuditRangeSince("7d", now), "2026-12-09T12:00:00.000Z");
  assert.equal(loginAuditRangeSince("all", now), undefined);
});

test("authMethodLabel distinguishes Microsoft OIDC from password login", () => {
  assert.equal(authMethodLabel({ method: "oidc", provider: "microsoft" }), "Microsoft Entra ID");
  assert.equal(authMethodLabel({ method: "password" }), "Password");
  assert.equal(authMethodLabel({ method: "oidc", provider: "other" }), "");
  assert.equal(authMethodLabel(undefined), "");
});

test("loginAuditDetailText prefers failure reason, then method and user agent", () => {
  assert.equal(
    loginAuditDetailText({ action: "auth.login_failed", after: { reason: "invalid_credentials" } }),
    "Incorrect username or password",
  );
  assert.equal(
    loginAuditDetailText({
      action: "auth.login",
      after: { method: "oidc", provider: "microsoft", user_agent: " Edge/1 " },
    }),
    "Microsoft Entra ID · Edge/1",
  );
  assert.equal(loginAuditDetailText({ action: "auth.logout", after: { user_agent: "Firefox/1" } }), "Firefox/1");
  assert.equal(loginAuditDetailText({ action: "auth.logout" }), "No additional details");
});

test("accountAuditDetailText renders lifecycle changes with role names and counts", () => {
  assert.equal(accountAuditRoleName("viewer"), "Viewer");
  assert.equal(accountAuditRoleName("unknown"), "unknown");
  assert.equal(accountAuditRoleName(null), "—");

  assert.equal(
    accountAuditDetailText({ action: "user.create", after: { role: "operator" } }),
    "Created with the Operator role.",
  );
  assert.equal(
    accountAuditDetailText({ action: "user.role_change", before: "operator", after: "viewer" }),
    "Role changed to Viewer.",
  );
  assert.equal(
    accountAuditDetailText({
      action: "user.update",
      before: { display_name: "Alice", email: "a@example.com", role: "operator" },
      after: { display_name: "Alice B", email: "a@example.com", role: "admin" },
    }),
    "Display name · Role: Operator to Administrator",
  );
  assert.equal(
    accountAuditDetailText({ action: "user.sessions_revoke_others", after: { revoked: 2 } }),
    "Revoked 2 sessions.",
  );
  assert.equal(accountAuditDetailText({ action: "user.unknown" }), "Account settings were updated.");
});

test("accountAuditDetailText summarizes Microsoft identity link and unlink events", () => {
  assert.equal(
    accountAuditDetailText({
      action: "user.identity_link",
      after: { provider_id: "ms-entra", subject: "00000000-1111-2222-3333-444444444444" },
    }),
    "Microsoft identity linked: ms-entra · 00000000-1111-2222-3333-444444444444",
  );
  assert.equal(
    accountAuditDetailText({
      action: "user.identity_unlink",
      before: { provider_id: "ms-entra", subject: "00000000-1111-2222-3333-444444444444" },
    }),
    "Microsoft identity unlinked: ms-entra · 00000000-1111-2222-3333-444444444444",
  );
  assert.equal(accountAuditDetailText({ action: "user.identity_link" }), "Microsoft identity linked.");
  assert.equal(accountAuditDetailText({ action: "user.identity_unlink" }), "Microsoft identity unlinked.");
});

test("roleCapabilities and roleChangeDiff mirror the server permission sets", () => {
  assert.deepEqual(roleCapabilities("viewer"), ["self", "view"]);
  assert.deepEqual(roleCapabilities("operator"), ["self", "view", "operate", "approve_task", "workspace"]);
  assert.equal(roleCapabilities("admin").includes("c2_operate"), true);
  assert.deepEqual(roleChangeDiff("viewer", "operator"), {
    gained: ["operate", "approve_task", "workspace"],
    lost: [],
  });
  assert.deepEqual(roleChangeDiff("admin", "operator"), {
    gained: [],
    lost: ["approve_policy", "system_admin", "user_admin", "c2_operate"],
  });
  assert.deepEqual(roleChangeDiff("operator", "viewer"), {
    gained: [],
    lost: ["operate", "approve_task", "workspace"],
  });
  assert.deepEqual(roleChangeDiff("operator", "operator"), { gained: [], lost: [] });
  assert.deepEqual(roleChangeDiff("unknown", "viewer"), { gained: ["self", "view"], lost: [] });
});

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

test("loadUserDetailBundle drops a slow response after the admin opened another user", async () => {
  const guard = createLatestGuard();
  const first = { user: deferred(), sessions: deferred(), audit: deferred() };
  const second = { user: deferred(), sessions: deferred(), audit: deferred() };
  const deps = (id, d) => ({
    guard,
    id,
    loadUser: () => d.user.promise,
    loadSessions: () => d.sessions.promise,
    loadAudit: () => d.audit.promise,
  });

  const firstResult = loadUserDetailBundle(deps(1, first));
  const secondResult = loadUserDetailBundle(deps(2, second));

  second.user.resolve({ user: { id: 2, username: "bob" }, identities: [] });
  second.sessions.resolve([{ id: "s-2" }]);
  second.audit.resolve([{ id: 20, action: "auth.login" }]);
  const current = await secondResult;
  assert.equal(current.status, "ok");
  assert.equal(current.detail.user.username, "bob");
  assert.deepEqual(current.audit, [{ id: 20, action: "auth.login" }]);

  first.user.resolve({ user: { id: 1, username: "alice" }, identities: [] });
  first.sessions.resolve([{ id: "s-1" }]);
  first.audit.resolve([{ id: 10, action: "auth.login" }]);
  assert.deepEqual(await firstResult, { status: "stale" });
});

test("loadUserDetailBundle reports errors only while the request is still current", async () => {
  const guard = createLatestGuard();
  const failed = await loadUserDetailBundle({
    guard,
    id: 3,
    loadUser: async () => {
      throw new Error("user not found");
    },
    loadSessions: async () => [],
    loadAudit: async () => [],
  });
  assert.deepEqual(failed, { status: "error", message: "user not found" });

  const raceGuard = createLatestGuard();
  const slowUser = deferred();
  const stale = loadUserDetailBundle({
    guard: raceGuard,
    id: 1,
    loadUser: () => slowUser.promise,
    loadSessions: async () => [],
    loadAudit: async () => [],
  });
  const current = loadUserDetailBundle({
    guard: raceGuard,
    id: 2,
    loadUser: async () => ({ user: { id: 2, username: "bob" }, identities: [] }),
    loadSessions: async () => [],
    loadAudit: async () => [],
  });
  assert.equal((await current).status, "ok");
  slowUser.reject(new Error("boom"));
  assert.deepEqual(await stale, { status: "stale" });
});
