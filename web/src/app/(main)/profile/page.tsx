"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

import { KeyRound, LogOut, Monitor, ShieldCheck } from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";
import { useAuth } from "@/providers/auth-provider";

import { sessionRevokeEffect, shouldConfirmSessionRevoke } from "./_state/profile-view";
import { ExportHistory } from "./export-history";

function deviceLabel(ua: string): string {
  if (!ua) return t("Unknown device");
  if (/Edg\//.test(ua)) return "Microsoft Edge";
  if (/Chrome\//.test(ua)) return "Chrome";
  if (/Firefox\//.test(ua)) return "Firefox";
  if (/Safari\//.test(ua)) return "Safari";
  return ua.slice(0, 80);
}

function roleBadgeLabel(role: string) {
  if (role === "admin") return t("Administrator");
  if (role === "viewer") return t("Viewer");
  return t("Operator");
}

export default function ProfilePage() {
  const router = useRouter();
  const { user, mustChangePassword, refreshMe, error: accountError } = useAuth();
  const [required, setRequired] = React.useState(false);
  const [displayName, setDisplayName] = React.useState("");
  const [email, setEmail] = React.useState("");
  const [oldPassword, setOldPassword] = React.useState("");
  const [newPassword, setNewPassword] = React.useState("");
  const [confirmPassword, setConfirmPassword] = React.useState("");
  const [savingProfile, setSavingProfile] = React.useState(false);
  const [savingPassword, setSavingPassword] = React.useState(false);
  const [sessions, setSessions] = React.useState<Awaited<ReturnType<typeof api.sessions>>>([]);
  const [sessionsLoading, setSessionsLoading] = React.useState(true);
  const [sessionsError, setSessionsError] = React.useState<string | null>(null);
  const [revokingSessionID, setRevokingSessionID] = React.useState<string | null>(null);
  const [revokingOthers, setRevokingOthers] = React.useState(false);
  const [revokingAll, setRevokingAll] = React.useState(false);
  const [retryingAccount, setRetryingAccount] = React.useState(false);

  React.useEffect(() => {
    setRequired(new URLSearchParams(window.location.search).get("required") === "1");
  }, []);

  React.useEffect(() => {
    if (!user) return;
    setDisplayName(user.display_name);
    setEmail(user.email ?? "");
  }, [user]);

  const loadSessions = React.useCallback(async () => {
    setSessionsLoading(true);
    try {
      const list = await api.sessions();
      setSessions(list);
      setSessionsError(null);
    } catch (err) {
      setSessionsError(err instanceof Error ? err.message : t("Unable to load sessions"));
    } finally {
      setSessionsLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void loadSessions();
  }, [loadSessions]);

  async function saveProfile(e: React.FormEvent) {
    e.preventDefault();
    setSavingProfile(true);
    try {
      await api.updateMe({ display_name: displayName.trim(), email: email.trim() });
      await refreshMe();
      toast.success(t("Profile updated"));
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setSavingProfile(false);
    }
  }

  async function changePassword(e: React.FormEvent) {
    e.preventDefault();
    if (newPassword !== confirmPassword) {
      toast.error(t("The two new passwords do not match"));
      return;
    }
    setSavingPassword(true);
    try {
      await api.changePassword(oldPassword, newPassword);
      await refreshMe();
      setOldPassword("");
      setNewPassword("");
      setConfirmPassword("");
      toast.success(t("Password changed"));
      if (required) router.replace("/function/tasks");
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setSavingPassword(false);
    }
  }

  async function revoke(sid: string, current: boolean | undefined) {
    if (shouldConfirmSessionRevoke(current) && !window.confirm(t("Revoke this session?"))) return;
    setRevokingSessionID(sid);
    try {
      await api.revokeSession(sid);
      const effect = sessionRevokeEffect(current);
      if (effect.kind === "sign-out") {
        auth.clearToken();
        window.location.href = effect.redirectTo;
        return;
      }
      toast.success(t("Session revoked"));
      await loadSessions();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setRevokingSessionID(null);
    }
  }

  async function revokeOthers() {
    if (revokingOthers) return;
    setRevokingOthers(true);
    try {
      const out = await api.revokeOtherSessions();
      toast.success(t("Signed out {count} other sessions", { count: out.revoked }));
      await loadSessions();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setRevokingOthers(false);
    }
  }

  async function revokeAll() {
    if (revokingAll) return;
    if (!window.confirm(t("Sign out of all devices? You will need to sign in again."))) return;
    setRevokingAll(true);
    try {
      await api.revokeAllSessions();
      auth.clearToken();
      window.location.href = "/login";
    } catch (err) {
      toast.error((err as Error).message);
      setRevokingAll(false);
    }
  }

  if (!user) {
    if (accountError) {
      return (
        <div className="flex w-full flex-col gap-5">
          <Card className="max-w-xl">
            <CardHeader>
              <CardTitle>{t("Unable to load your account")}</CardTitle>
              <CardDescription>{accountError}</CardDescription>
            </CardHeader>
            <CardContent>
              <Button
                type="button"
                disabled={retryingAccount}
                onClick={() => {
                  setRetryingAccount(true);
                  void refreshMe().finally(() => setRetryingAccount(false));
                }}
              >
                {retryingAccount ? t("Loading…") : t("Retry")}
              </Button>
            </CardContent>
          </Card>
        </div>
      );
    }
    return <div className="text-muted-foreground text-sm">{t("Loading…")}</div>;
  }

  return (
    <div className="flex w-full flex-col gap-5">
      <PageHeader
        title={t("Profile and security")}
        description={t("Manage your profile, password and signed-in devices.")}
      />

      {required && mustChangePassword && (
        <div className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm">
          {t("You must change your temporary password before using the rest of Suncrow.")}
        </div>
      )}

      <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_minmax(0,26rem)] 2xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <div className="grid min-w-0 gap-5">
          <Card className="min-w-0">
            <CardHeader>
              <CardTitle>{t("Profile")}</CardTitle>
              <CardDescription>{t("Your username and role are managed by an administrator.")}</CardDescription>
            </CardHeader>
            <CardContent>
              <form onSubmit={saveProfile} className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label>{t("Username")}</Label>
                  <div className="flex h-8 min-w-0 items-center justify-between gap-2 rounded-lg border border-input bg-muted/40 px-2.5 text-sm">
                    <span className="truncate font-mono text-muted-foreground">{user.username}</span>
                    <span className="shrink-0 text-muted-foreground text-xs">{t("Read-only")}</span>
                  </div>
                </div>
                <div className="space-y-1.5">
                  <Label>{t("Role")}</Label>
                  <div className="flex h-9 items-center">
                    <Badge variant="secondary">{roleBadgeLabel(user.role)}</Badge>
                  </div>
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="display-name">{t("Display name")}</Label>
                  <Input
                    id="display-name"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                    maxLength={128}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="email">{t("Email")}</Label>
                  <Input
                    id="email"
                    type="email"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    maxLength={254}
                  />
                </div>
                <div className="sm:col-span-2">
                  <Button type="submit" disabled={savingProfile}>
                    {savingProfile ? t("Saving…") : t("Save profile")}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          <Card className="min-w-0">
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <KeyRound className="size-4" /> {t("Change password")}
              </CardTitle>
              <CardDescription>
                {user.password_changed_at
                  ? t("Last changed {time}", { time: new Date(user.password_changed_at).toLocaleString(intlLocale) })
                  : t("No password change recorded yet")}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form onSubmit={changePassword} className="grid gap-4 sm:grid-cols-3">
                <div className="space-y-1.5">
                  <Label htmlFor="old-password">{t("Current password")}</Label>
                  <Input
                    id="old-password"
                    type="password"
                    value={oldPassword}
                    onChange={(e) => setOldPassword(e.target.value)}
                    autoComplete="current-password"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="new-password">{t("New password")}</Label>
                  <Input
                    id="new-password"
                    type="password"
                    value={newPassword}
                    onChange={(e) => setNewPassword(e.target.value)}
                    autoComplete="new-password"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="confirm-password">{t("Confirm new password")}</Label>
                  <Input
                    id="confirm-password"
                    type="password"
                    value={confirmPassword}
                    onChange={(e) => setConfirmPassword(e.target.value)}
                    autoComplete="new-password"
                  />
                </div>
                <div className="sm:col-span-3">
                  <Button type="submit" disabled={savingPassword || !oldPassword || !newPassword}>
                    {savingPassword ? t("Saving…") : t("Update password")}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>
        </div>

        <Card className="min-w-0">
          <CardHeader className="flex-row flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <CardTitle className="flex items-center gap-2">
                <Monitor className="size-4" /> {t("Signed-in devices")}
              </CardTitle>
              <CardDescription>{t("Sessions that can use your account.")}</CardDescription>
            </div>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                size="sm"
                onClick={() => void revokeOthers()}
                disabled={revokingOthers || sessionsLoading}
              >
                {revokingOthers ? t("Signing out…") : t("Sign out other devices")}
              </Button>
              <Button variant="destructive" size="sm" onClick={() => void revokeAll()} disabled={revokingAll}>
                <LogOut className="size-4" />
                {revokingAll ? t("Signing out…") : t("Sign out everywhere")}
              </Button>
            </div>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {sessionsLoading && sessions.length === 0 && (
              <div className="flex flex-col gap-4 py-1">
                {[0, 1].map((i) => (
                  <div key={i} className="flex items-start justify-between gap-3">
                    <div className="flex-1 space-y-2">
                      <Skeleton className="h-4 w-40" />
                      <Skeleton className="h-3 w-52" />
                      <Skeleton className="h-3 w-44" />
                    </div>
                    <Skeleton className="h-8 w-16 rounded-md" />
                  </div>
                ))}
              </div>
            )}
            {!sessionsLoading && sessionsError && sessions.length === 0 && (
              <div className="flex flex-col items-start gap-2 rounded-lg border border-dashed px-3 py-4">
                <p className="text-muted-foreground text-xs">{sessionsError}</p>
                <Button variant="outline" size="sm" onClick={() => void loadSessions()}>
                  {t("Retry")}
                </Button>
              </div>
            )}
            {!sessionsLoading && !sessionsError && sessions.length === 0 && (
              <p className="text-muted-foreground text-sm">{t("No active sessions")}</p>
            )}
            {sessions.map((session, index) => {
              let actionLabel = session.current ? t("Sign out") : t("Revoke");
              if (revokingSessionID === session.id) actionLabel = t("Revoking…");
              return (
                <React.Fragment key={session.id}>
                  {index > 0 && <Separator />}
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2 font-medium text-sm">
                        <ShieldCheck className="size-4 shrink-0 text-primary" />
                        <span>{deviceLabel(session.user_agent)}</span>
                        {session.current && <Badge variant="secondary">{t("This device")}</Badge>}
                      </div>
                      <p className="mt-1 text-muted-foreground text-xs">
                        {session.client_ip || t("Unknown IP")} ·{" "}
                        {t("Last active {time}", {
                          time: new Date(session.last_seen_at).toLocaleString(intlLocale),
                        })}
                      </p>
                      <p className="mt-0.5 text-muted-foreground text-[11px]">
                        {t("Created {time}", { time: new Date(session.created_at).toLocaleString(intlLocale) })} ·{" "}
                        {t("Expires {time}", { time: new Date(session.expires_at).toLocaleString(intlLocale) })}
                      </p>
                    </div>
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => void revoke(session.id, session.current)}
                      disabled={revokingSessionID === session.id}
                    >
                      {actionLabel}
                    </Button>
                  </div>
                </React.Fragment>
              );
            })}
          </CardContent>
        </Card>
        <div className="min-w-0 xl:col-span-2">
          <ExportHistory />
        </div>
      </div>
    </div>
  );
}
