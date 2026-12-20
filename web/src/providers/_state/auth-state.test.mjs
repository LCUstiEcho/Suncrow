import { initialAuthSnapshot, refreshAuthSnapshot, signedOutAuthSnapshot } from "./auth-state.ts";
import assert from "node:assert/strict";
import test from "node:test";

const alice = { id: 7, username: "alice", display_name: "Alice", role: "operator" };
const loaded = {
  user: alice,
  permissions: ["self"],
  mustChangePassword: true,
  loading: false,
  error: null,
};

test("initialAuthSnapshot only starts loading when a token exists", () => {
  assert.deepEqual(initialAuthSnapshot(true), {
    user: null,
    permissions: [],
    mustChangePassword: false,
    loading: true,
    error: null,
  });
  assert.equal(initialAuthSnapshot(false).loading, false);
});

test("refreshAuthSnapshot stores the identity returned by /api/auth/me", async () => {
  const next = await refreshAuthSnapshot(loaded, {
    hasToken: () => true,
    fetchMe: async () => ({
      user: alice,
      permissions: ["self", "view"],
      session: {},
      must_change_password: false,
    }),
    fallbackError: "Unable to load your account",
  });
  assert.equal(next.user.username, "alice");
  assert.deepEqual(next.permissions, ["self", "view"]);
  assert.equal(next.mustChangePassword, false);
  assert.equal(next.loading, false);
  assert.equal(next.error, null);
});

test("refreshAuthSnapshot drops the identity after a 401 cleared the token", async () => {
  let token = true;
  const next = await refreshAuthSnapshot(loaded, {
    hasToken: () => token,
    fetchMe: async () => {
      // apiFetch clears the stored token and redirects to /login before throwing.
      token = false;
      throw new Error("Unauthorized");
    },
    fallbackError: "Unable to load your account",
  });
  assert.deepEqual(next, signedOutAuthSnapshot());
  assert.equal(next.user, null);
  assert.equal(next.error, null);
});

test("refreshAuthSnapshot keeps the last identity and exposes a retryable 503 error", async () => {
  const next = await refreshAuthSnapshot(loaded, {
    hasToken: () => true,
    fetchMe: async () => {
      throw new Error("Service Unavailable");
    },
    fallbackError: "Unable to load your account",
  });
  assert.equal(next.user?.username, "alice");
  assert.deepEqual(next.permissions, ["self"]);
  assert.equal(next.mustChangePassword, true);
  assert.equal(next.loading, false);
  assert.equal(next.error, "Service Unavailable");
});

test("refreshAuthSnapshot falls back to the localized message for non-Error failures", async () => {
  const next = await refreshAuthSnapshot(loaded, {
    hasToken: () => true,
    fetchMe: async () => {
      throw {};
    },
    fallbackError: "Unable to load your account",
  });
  assert.equal(next.error, "Unable to load your account");
  assert.equal(next.user?.username, "alice");
});

test("refreshAuthSnapshot skips /api/auth/me when there is no token", async () => {
  let called = false;
  const next = await refreshAuthSnapshot(loaded, {
    hasToken: () => false,
    fetchMe: async () => {
      called = true;
      throw new Error("should not be called");
    },
    fallbackError: "Unable to load your account",
  });
  assert.equal(called, false);
  assert.deepEqual(next, signedOutAuthSnapshot());
});
