"use client";

import * as React from "react";

import { t } from "@/i18n";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";
import type { User } from "@/lib/types";

interface AuthContextValue {
  user: User | null;
  role: string | null;
  permissions: string[];
  mustChangePassword: boolean;
  loading: boolean;
  error: string | null;
  can: (permission: string) => boolean;
  refreshMe: () => Promise<void>;
}

const AuthContext = React.createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { readonly children: React.ReactNode }) {
  const [user, setUser] = React.useState<User | null>(null);
  const [permissions, setPermissions] = React.useState<string[]>([]);
  const [mustChangePassword, setMustChangePassword] = React.useState(false);
  const [loading, setLoading] = React.useState(Boolean(auth.getToken()));
  const [error, setError] = React.useState<string | null>(null);

  const refreshMe = React.useCallback(async () => {
    if (!auth.getToken()) {
      setLoading(false);
      return;
    }
    try {
      const me = await api.me();
      setUser(me.user);
      setPermissions(me.permissions ?? []);
      setMustChangePassword(Boolean(me.must_change_password));
      setError(null);
    } catch (err) {
      if (!auth.getToken()) {
        // apiFetch has already cleared a 401 session and sent the browser to /login.
        return;
      }
      // Keep the last known identity for a transient 503, but surface the
      // failure so pages can offer a retry instead of inventing an identity.
      setError(err instanceof Error ? err.message : t("Unable to load your account"));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void refreshMe();
  }, [refreshMe]);

  const can = React.useCallback((permission: string) => permissions.includes(permission), [permissions]);
  const value = React.useMemo<AuthContextValue>(
    () => ({
      user,
      role: user?.role ?? null,
      permissions,
      mustChangePassword,
      loading,
      error,
      can,
      refreshMe,
    }),
    [user, permissions, mustChangePassword, loading, error, can, refreshMe],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = React.useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}
