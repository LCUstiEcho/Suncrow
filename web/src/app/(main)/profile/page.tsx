"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

import { KeyRound, LogOut, Monitor, ShieldCheck } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";
import { useAuth } from "@/providers/auth-provider";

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
  const { user, mustChangePassword, refreshMe } = useAuth();
  const [required, setRequired] = React.useState(false);
  const [displayName, setDisplayName] = React.useState("");
  const [email, setEmail] = React.useState("");
  const [oldPassword, setOldPassword] = React.useState("");
  const [newPassword, setNewPassword] = React.useState("");
  const [confirmPassword, setConfirmPassword] = React.useState("");
  const [savingProfile, setSavingProfile] = React.useState(false);
  const [savingPassword, setSavingPassword] = React.useState(false);
  const [sessions, setSessions] = React.useState<Awaited<ReturnType<typeof api.sessions>>>([]);

  React.useEffect(() => {
    setRequired(new URLSearchParams(window.location.search).get("required") === "1");
  }, []);

  React.useEffect(() => {
    if (!user) return;
    setDisplayName(user.display_name);
    setEmail(user.email ?? "");
  }, [user]);

  const loadSessions = React.useCallback(() => {
    api
      .sessions()
      .then(setSessions)
      .catch(() => toast.error(t("Unable to load sessions")));
  }, []);

  React.useEffect(() => {
    loadSessions();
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
    await api.revokeSession(sid);
    if (current) {
      auth.clearToken();
      window.location.href = "/login";
      return;
    }
    loadSessions();
  }

  async function revokeOthers() {
    const out = await api.revokeOtherSessions();
    toast.success(t("Signed out {count} other sessions", { count: out.revoked }));
    loadSessions();
  }

  async function revokeAll() {
    await api.revokeAllSessions();
    auth.clearToken();
    window.location.href = "/login";
  }

  if (!user) {
    return <div className="text-muted-foreground text-sm">{t("Loading…")}</div>;
  }

  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-5">
      <div>
        <h1 className="font-semibold text-2xl tracking-tight">{t("Profile and security")}</h1>
        <p className="mt-1 text-muted-foreground text-sm">
          {t("Manage your profile, password and signed-in devices.")}
        </p>
      </div>

      {required && mustChangePassword && (
        <div className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm">
          {t("You must change your temporary password before using the rest of Suncrow.")}
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle>{t("Profile")}</CardTitle>
          <CardDescription>{t("Your username and role are managed by an administrator.")}</CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={saveProfile} className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label>{t("Username")}</Label>
              <Input value={user.username} readOnly />
            </div>
            <div className="space-y-1.5">
              <Label>{t("Role")}</Label>
              <div className="flex h-9 items-center">
                <Badge variant="secondary">{roleBadgeLabel(user.role)}</Badge>
              </div>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="display-name">{t("Display name")}</Label>
              <Input id="display-name" value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="email">{t("Email")}</Label>
              <Input id="email" type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
            </div>
            <div className="sm:col-span-2">
              <Button type="submit" disabled={savingProfile}>
                {savingProfile ? t("Saving…") : t("Save profile")}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>

      <Card>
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

      <Card>
        <CardHeader className="flex-row items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2">
              <Monitor className="size-4" /> {t("Signed-in devices")}
            </CardTitle>
            <CardDescription>{t("Sessions that can use your account.")}</CardDescription>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={revokeOthers}>
              {t("Sign out other devices")}
            </Button>
            <Button variant="destructive" size="sm" onClick={revokeAll}>
              <LogOut className="size-4" /> {t("Sign out everywhere")}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {sessions.length === 0 && <p className="text-muted-foreground text-sm">{t("No active sessions")}</p>}
          {sessions.map((session, index) => (
            <React.Fragment key={session.id}>
              {index > 0 && <Separator />}
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex items-center gap-2 font-medium text-sm">
                    <ShieldCheck className="size-4 text-primary" />
                    {deviceLabel(session.user_agent)}
                    {session.current && <Badge variant="secondary">{t("This device")}</Badge>}
                  </div>
                  <p className="mt-1 text-muted-foreground text-xs">
                    {session.client_ip || t("Unknown IP")} ·{" "}
                    {t("Last active {time}", {
                      time: new Date(session.last_seen_at).toLocaleString(intlLocale),
                    })}
                  </p>
                </div>
                <Button variant="ghost" size="sm" onClick={() => revoke(session.id, session.current)}>
                  {session.current ? t("Sign out") : t("Revoke")}
                </Button>
              </div>
            </React.Fragment>
          ))}
        </CardContent>
      </Card>
    </div>
  );
}
