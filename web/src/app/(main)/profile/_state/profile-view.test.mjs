import { sessionRevokeEffect, shouldConfirmSessionRevoke } from "./profile-view.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("revoking the current session signs out locally without a confirm dialog", () => {
  assert.equal(shouldConfirmSessionRevoke(true), false);
  assert.deepEqual(sessionRevokeEffect(true), { kind: "sign-out", redirectTo: "/login" });
});

test("revoking another session asks for confirmation and refreshes the list", () => {
  assert.equal(shouldConfirmSessionRevoke(false), true);
  assert.equal(shouldConfirmSessionRevoke(undefined), true);
  assert.deepEqual(sessionRevokeEffect(false), { kind: "revoke", toast: "revoked", refreshSessions: true });
  assert.deepEqual(sessionRevokeEffect(undefined), { kind: "revoke", toast: "revoked", refreshSessions: true });
});
