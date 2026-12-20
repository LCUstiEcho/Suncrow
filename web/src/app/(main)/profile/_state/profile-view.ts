export function shouldConfirmSessionRevoke(current: boolean | undefined): boolean {
  return !current;
}

export type SessionRevokeEffect =
  | { kind: "sign-out"; redirectTo: "/login" }
  | { kind: "revoke"; toast: "revoked"; refreshSessions: true };

// sessionRevokeEffect decides what the profile page does after the API revokes
// a session: the current device is signed out locally, any other device just
// gets a toast and a refreshed list.
export function sessionRevokeEffect(current: boolean | undefined): SessionRevokeEffect {
  if (current) return { kind: "sign-out", redirectTo: "/login" };
  return { kind: "revoke", toast: "revoked", refreshSessions: true };
}
