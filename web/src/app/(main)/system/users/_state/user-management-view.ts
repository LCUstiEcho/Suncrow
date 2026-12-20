import { t } from "@/i18n";
import type { AdminUserSummary, User, UserAuditEvent, UserIdentity, UserSession } from "@/lib/types";

export type LoginAuditRange = "24h" | "7d" | "all";

export function loginAuditRangeSince(range: LoginAuditRange, now = Date.now()): string | undefined {
  if (range === "24h") return new Date(now - 24 * 3600 * 1000).toISOString();
  if (range === "7d") return new Date(now - 7 * 24 * 3600 * 1000).toISOString();
  return undefined;
}

export function summarizeUsers(users: Pick<AdminUserSummary, "role" | "disabled_at" | "active_sessions">[]) {
  return {
    total: users.length,
    administrators: users.filter((user) => user.role === "admin").length,
    disabled: users.filter((user) => user.disabled_at).length,
    activeSessions: users.reduce((sum, user) => sum + user.active_sessions, 0),
  };
}

type FixedRole = "viewer" | "operator" | "admin";

// Mirrors server/perm/perm.go: ForRole. Keep in sync when a capability or role
// changes; the role change preview in the user dialog reads from this table.
const ROLE_CAPABILITIES: Record<FixedRole, readonly string[]> = {
  viewer: ["self", "view"],
  operator: ["self", "view", "operate", "approve_task", "workspace"],
  admin: [
    "self",
    "view",
    "operate",
    "approve_task",
    "workspace",
    "approve_policy",
    "system_admin",
    "user_admin",
    "c2_operate",
  ],
};

export function roleCapabilities(role: string): string[] {
  return [...(ROLE_CAPABILITIES[role as FixedRole] ?? [])];
}

export function capabilityLabel(capability: string) {
  switch (capability) {
    case "self":
      return t("Self");
    case "view":
      return t("View");
    case "operate":
      return t("Operate");
    case "approve_task":
      return t("Approve task");
    case "approve_policy":
      return t("Approve policy");
    case "workspace":
      return t("Workspace");
    case "system_admin":
      return t("System admin");
    case "user_admin":
      return t("User admin");
    case "c2_operate":
      return t("C2 operate");
    default:
      return capability;
  }
}

export interface RoleChangeDiff {
  gained: string[];
  lost: string[];
}

export function roleChangeDiff(fromRole: string, toRole: string): RoleChangeDiff {
  const before = new Set(roleCapabilities(fromRole));
  const after = new Set(roleCapabilities(toRole));
  return {
    gained: [...after].filter((capability) => !before.has(capability)),
    lost: [...before].filter((capability) => !after.has(capability)),
  };
}

export interface LatestGuard {
  begin(): () => boolean;
}

// createLatestGuard tracks overlapping async requests: the token returned by
// begin() only reports true while no newer request has started.
export function createLatestGuard(): LatestGuard {
  let current = 0;
  return {
    begin() {
      const mine = ++current;
      return () => mine === current;
    },
  };
}

export interface UserDetailData {
  user: User;
  identities: UserIdentity[];
  microsoft_provider_id?: string;
}

export interface UserDetailDeps {
  guard: LatestGuard;
  id: number;
  loadUser: (id: number) => Promise<UserDetailData>;
  loadSessions: (id: number) => Promise<UserSession[]>;
  loadAudit: (username: string) => Promise<UserAuditEvent[]>;
}

export type UserDetailResult =
  | { status: "ok"; detail: UserDetailData; sessions: UserSession[]; audit: UserAuditEvent[] }
  | { status: "stale" }
  | { status: "error"; message: string };

// loadUserDetailBundle fetches a user's detail, sessions and recent audit in
// parallel and only reports a result if no newer openUser() call has started.
export async function loadUserDetailBundle(deps: UserDetailDeps): Promise<UserDetailResult> {
  const isCurrent = deps.guard.begin();
  try {
    const [detail, sessions] = await Promise.all([deps.loadUser(deps.id), deps.loadSessions(deps.id)]);
    const audit = await deps.loadAudit(detail.user.username);
    if (!isCurrent()) return { status: "stale" };
    return { status: "ok", detail, sessions, audit };
  } catch (err) {
    if (!isCurrent()) return { status: "stale" };
    return { status: "error", message: err instanceof Error ? err.message : String(err) };
  }
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : undefined;
}

function loginReasonText(reason: string) {
  switch (reason) {
    case "invalid_credentials":
      return t("Incorrect username or password");
    case "account_disabled":
      return t("Account disabled");
    case "password_not_set":
      return t("Password not initialized");
    default:
      return reason;
  }
}

export function authMethodLabel(after?: Record<string, unknown>) {
  if (after?.method === "oidc" && after?.provider === "microsoft") return t("Microsoft Entra ID");
  if (after?.method === "password") return t("Password");
  return "";
}

export function loginAuditDetailText(event: UserAuditEvent) {
  const after = asRecord(event.after);
  if (after && typeof after.reason === "string" && after.reason) return loginReasonText(after.reason);
  const method = authMethodLabel(after);
  const userAgent = after && typeof after.user_agent === "string" ? after.user_agent.trim() : "";
  if (method && userAgent) return `${method} · ${userAgent}`;
  if (method) return method;
  if (userAgent) return userAgent;
  return t("No additional details");
}

export function accountAuditRoleName(value: unknown) {
  if (value === "admin") return t("Administrator");
  if (value === "viewer") return t("Viewer");
  if (value === "operator") return t("Operator");
  return typeof value === "string" ? value : "—";
}

export function accountAuditDetailText(event: UserAuditEvent) {
  const before = asRecord(event.before);
  const after = asRecord(event.after);

  switch (event.action) {
    case "user.create":
      return typeof after?.role === "string"
        ? t("Created with the {role} role.", { role: accountAuditRoleName(after.role) })
        : t("Account created.");
    case "user.role_change":
      return t("Role changed to {role}.", { role: accountAuditRoleName(event.after) });
    case "user.update":
    case "user.profile_update": {
      if (!before || !after) return t("Profile or role settings were updated.");
      const changed: string[] = [];
      if (before.display_name !== after.display_name) changed.push(t("Display name"));
      if (before.email !== after.email) changed.push(t("Email"));
      if (before.role !== after.role) {
        changed.push(
          t("Role: {before} to {after}", {
            before: accountAuditRoleName(before.role),
            after: accountAuditRoleName(after.role),
          }),
        );
      }
      return changed.length > 0 ? changed.join(" · ") : t("Profile or role settings were updated.");
    }
    case "user.disable":
      return t("All active sessions were revoked.");
    case "user.reset_password":
      return t("The user must set a new password at the next sign-in.");
    case "user.session_revoke":
      return t("A sign-in session was revoked.");
    case "user.sessions_revoke_all":
    case "user.sessions_revoke_others":
      if (typeof after?.revoked === "number") {
        return t("Revoked {count} sessions.", { count: after.revoked });
      }
      return t("Sessions were revoked.");
    case "user.identity_link":
    case "user.identity_unlink": {
      const linked = event.action === "user.identity_link";
      const payload = linked ? after : (after ?? before);
      if (payload && (typeof payload.provider_id === "string" || typeof payload.subject === "string")) {
        const values = {
          provider: typeof payload.provider_id === "string" ? payload.provider_id : "—",
          subject: typeof payload.subject === "string" ? payload.subject : "—",
        };
        return linked
          ? t("Microsoft identity linked: {provider} · {subject}", values)
          : t("Microsoft identity unlinked: {provider} · {subject}", values);
      }
      return linked ? t("Microsoft identity linked.") : t("Microsoft identity unlinked.");
    }
    default:
      return t("Account settings were updated.");
  }
}
