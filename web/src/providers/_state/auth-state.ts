import type { AuthMe, User } from "@/lib/types";

export interface AuthSnapshot {
  user: User | null;
  permissions: string[];
  mustChangePassword: boolean;
  loading: boolean;
  error: string | null;
}

export interface AuthSnapshotDeps {
  hasToken: () => boolean;
  fetchMe: () => Promise<AuthMe>;
  fallbackError: string;
}

export function initialAuthSnapshot(hasToken: boolean): AuthSnapshot {
  return { user: null, permissions: [], mustChangePassword: false, loading: hasToken, error: null };
}

export function signedOutAuthSnapshot(): AuthSnapshot {
  return { user: null, permissions: [], mustChangePassword: false, loading: false, error: null };
}

// refreshAuthSnapshot loads /api/auth/me. A 401 (apiFetch already cleared the
// token) drops the identity; a transient failure keeps the last known identity
// and exposes a retryable error instead of inventing a role.
export async function refreshAuthSnapshot(current: AuthSnapshot, deps: AuthSnapshotDeps): Promise<AuthSnapshot> {
  if (!deps.hasToken()) return signedOutAuthSnapshot();
  try {
    const me = await deps.fetchMe();
    return {
      user: me.user,
      permissions: me.permissions ?? [],
      mustChangePassword: Boolean(me.must_change_password),
      loading: false,
      error: null,
    };
  } catch (err) {
    if (!deps.hasToken()) return signedOutAuthSnapshot();
    const message = err instanceof Error && err.message ? err.message : deps.fallbackError;
    return { ...current, loading: false, error: message };
  }
}
