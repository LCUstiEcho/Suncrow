"use client";

import type { CurrentUser } from "@/lib/auth";
import { useAuth } from "@/providers/auth-provider";

// Returns null until /api/auth/me has resolved. Callers render a neutral
// placeholder instead of inventing an identity: a failed /me must never look
// like a signed-in operator.
export function useCurrentUser(): CurrentUser | null {
  const { user } = useAuth();
  if (!user) return null;
  return {
    id: String(user.id),
    name: user.display_name || user.username,
    username: user.username,
    email: user.email ?? "",
    avatar: "",
    role: user.role,
  };
}
