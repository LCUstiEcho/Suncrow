"use client";

import * as React from "react";

import { api } from "@/lib/api";
import { auth } from "@/lib/auth";
import type { User } from "@/lib/types";

interface AuthContextValue {
  user: User | null;
  role: string;
  permissions: string[];
  mustChangePassword: boolean;
  loading: boolean;
  can: (permission: string) => boolean;
  refreshMe: () => Promise<void>;
}

const AuthContext = React.createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { readonly children: React.ReactNode }) {
  const [user, setUser] = React.useState<User | null>(null);
  const [permissions, setPermissions] = React.useState<string[]>([]);
  const [mustChangePassword, setMustChangePassword] = React.useState(false);
  const [loading, setLoading] = React.useState(Boolean(auth.getToken()));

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
    } catch {
      // apiFetch has already cleared a 401 session and sent the browser to
      // /login. Keep the last identity for a transient 503.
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
      role: user?.role ?? "operator",
      permissions,
      mustChangePassword,
      loading,
      can,
      refreshMe,
    }),
    [user, permissions, mustChangePassword, loading, can, refreshMe],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = React.useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}
