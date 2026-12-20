"use client";

import * as React from "react";

import { t } from "@/i18n";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";
import type { User } from "@/lib/types";

import { type AuthSnapshot, initialAuthSnapshot, refreshAuthSnapshot } from "./_state/auth-state";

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
  const [snapshot, setSnapshot] = React.useState<AuthSnapshot>(() => initialAuthSnapshot(Boolean(auth.getToken())));
  const snapshotRef = React.useRef(snapshot);

  const refreshMe = React.useCallback(async () => {
    const next = await refreshAuthSnapshot(snapshotRef.current, {
      hasToken: () => Boolean(auth.getToken()),
      fetchMe: () => api.me(),
      fallbackError: t("Unable to load your account"),
    });
    snapshotRef.current = next;
    setSnapshot(next);
  }, []);

  React.useEffect(() => {
    void refreshMe();
  }, [refreshMe]);

  const can = React.useCallback(
    (permission: string) => snapshot.permissions.includes(permission),
    [snapshot.permissions],
  );
  const value = React.useMemo<AuthContextValue>(
    () => ({
      user: snapshot.user,
      role: snapshot.user?.role ?? null,
      permissions: snapshot.permissions,
      mustChangePassword: snapshot.mustChangePassword,
      loading: snapshot.loading,
      error: snapshot.error,
      can,
      refreshMe,
    }),
    [snapshot, can, refreshMe],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = React.useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}
