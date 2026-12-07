"use client";

import * as React from "react";

import { KeyRound, Plus, Search, ShieldCheck, UserRoundX } from "lucide-react";
import { toast } from "sonner";

import { RequirePermission } from "@/components/require-permission";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import type { AdminUserSummary, User, UserAuditEvent, UserRole, UserSession } from "@/lib/types";

function roleLabel(role: string) {
  return role === "admin" ? t("Administrator") : t("Operator");
}

function time(value?: string | null) {
  return value ? new Date(value).toLocaleString(intlLocale) : t("Never");
}

export default function UsersPage() {
  const [users, setUsers] = React.useState<AdminUserSummary[]>([]);
  const [query, setQuery] = React.useState("");
  const [role, setRole] = React.useState("all");
  const [status, setStatus] = React.useState("all");
  const [loading, setLoading] = React.useState(true);

  const [createOpen, setCreateOpen] = React.useState(false);
  const [newUsername, setNewUsername] = React.useState("");
  const [newDisplayName, setNewDisplayName] = React.useState("");
  const [newEmail, setNewEmail] = React.useState("");
  const [newRole, setNewRole] = React.useState<UserRole>("operator");
  const [creating, setCreating] = React.useState(false);
  const [tempPassword, setTempPassword] = React.useState("");

  const [selected, setSelected] = React.useState<User | null>(null);
  const [detailOpen, setDetailOpen] = React.useState(false);
  const [detailName, setDetailName] = React.useState("");
  const [detailEmail, setDetailEmail] = React.useState("");
  const [detailRole, setDetailRole] = React.useState<UserRole>("operator");
  const [sessions, setSessions] = React.useState<UserSession[]>([]);
  const [audit, setAudit] = React.useState<UserAuditEvent[]>([]);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const out = await api.adminUsers({
        query: query.trim(),
        role: role === "all" ? "" : role,
        status: status === "all" ? "" : status,
      });
      setUsers(out.users);
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [query, role, status]);

  React.useEffect(() => {
    const timer = window.setTimeout(() => void load(), 200);
    return () => window.clearTimeout(timer);
  }, [load]);

  async function openUser(id: number) {
    try {
      const [detail, list] = await Promise.all([api.adminUser(id), api.adminUserSessions(id)]);
      setSelected(detail.user);
      setDetailName(detail.user.display_name);
      setDetailEmail(detail.user.email ?? "");
      setDetailRole(detail.user.role);
      setSessions(list);
      setDetailOpen(true);
      setAudit(await api.adminAudit({ target: detail.user.username, limit: 20 }));
    } catch (err) {
      toast.error((err as Error).message);
    }
  }

  async function createUser(e: React.FormEvent) {
    e.preventDefault();
    setCreating(true);
    try {
      const out = await api.adminCreateUser({
        username: newUsername.trim(),
        display_name: newDisplayName.trim(),
        email: newEmail.trim() || undefined,
        role: newRole,
      });
      setCreateOpen(false);
      setNewUsername("");
      setNewDisplayName("");
      setNewEmail("");
      setNewRole("operator");
      setTempPassword(out.temporary_password);
      void load();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setCreating(false);
    }
  }

  async function saveDetail() {
    if (!selected) return;
    try {
      const out = await api.adminUpdateUser(selected.id, {
        display_name: detailName.trim(),
        email: detailEmail.trim(),
        role: detailRole,
      });
      setSelected(out.user);
      toast.success(t("User updated"));
      void load();
    } catch (err) {
      toast.error((err as Error).message);
    }
  }

  async function resetPassword() {
    if (!selected) return;
    try {
      const out = await api.adminResetUserPassword(selected.id);
      setTempPassword(out.temporary_password);
      setSessions([]);
      void load();
    } catch (err) {
      toast.error((err as Error).message);
    }
  }

  async function toggleDisabled() {
    if (!selected) return;
    const disable = !selected.disabled_at;
    if (!window.confirm(disable ? t("Disable this user and sign out all sessions?") : t("Enable this user?"))) return;
    try {
      if (disable) await api.adminDisableUser(selected.id);
      else await api.adminEnableUser(selected.id);
      const detail = await api.adminUser(selected.id);
      setSelected(detail.user);
      setSessions(disable ? [] : await api.adminUserSessions(selected.id));
      toast.success(disable ? t("User disabled") : t("User enabled"));
      void load();
    } catch (err) {
      toast.error((err as Error).message);
    }
  }

  async function revokeSession(sid: string) {
    if (!selected) return;
    try {
      await api.adminRevokeUserSession(selected.id, sid);
      setSessions((prev) => prev.filter((s) => s.id !== sid));
    } catch (err) {
      toast.error((err as Error).message);
    }
  }

  return (
    <RequirePermission permission="user_admin">
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-5 p-6">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="font-semibold text-2xl tracking-tight">{t("Users")}</h1>
            <p className="mt-1 text-muted-foreground text-sm">
              {t("Accounts, roles, sessions and authentication audit.")}
            </p>
          </div>
          <Button onClick={() => setCreateOpen(true)}>
            <Plus className="size-4" /> {t("New user")}
          </Button>
        </div>

        <Card>
          <CardHeader className="flex-row flex-wrap items-center gap-2">
            <div className="relative min-w-56 flex-1">
              <Search className="absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t("Search username, display name or email")}
                className="pl-8"
              />
            </div>
            <Select value={role} onValueChange={setRole}>
              <SelectTrigger className="w-36">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("All roles")}</SelectItem>
                <SelectItem value="operator">{t("Operator")}</SelectItem>
                <SelectItem value="admin">{t("Administrator")}</SelectItem>
              </SelectContent>
            </Select>
            <Select value={status} onValueChange={setStatus}>
              <SelectTrigger className="w-36">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("All statuses")}</SelectItem>
                <SelectItem value="active">{t("Enabled")}</SelectItem>
                <SelectItem value="disabled">{t("Disabled")}</SelectItem>
              </SelectContent>
            </Select>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("User")}</TableHead>
                  <TableHead>{t("Role")}</TableHead>
                  <TableHead>{t("Status")}</TableHead>
                  <TableHead>{t("Sessions")}</TableHead>
                  <TableHead>{t("Last login")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {users.map((u) => (
                  <TableRow key={u.id} className="cursor-pointer" onClick={() => void openUser(u.id)}>
                    <TableCell>
                      <div className="flex items-center gap-2 font-medium">
                        {u.display_name || u.username}
                        {u.is_break_glass && <Badge variant="outline">{t("Break-glass")}</Badge>}
                      </div>
                      <div className="text-muted-foreground text-xs">
                        {u.username}
                        {u.email ? ` · ${u.email}` : ""}
                      </div>
                    </TableCell>
                    <TableCell>
                      <Badge variant={u.role === "admin" ? "default" : "secondary"}>{roleLabel(u.role)}</Badge>
                    </TableCell>
                    <TableCell>
                      {u.disabled_at ? (
                        <Badge variant="destructive">{t("Disabled")}</Badge>
                      ) : (
                        <Badge variant="secondary">{t("Enabled")}</Badge>
                      )}
                    </TableCell>
                    <TableCell>{u.active_sessions}</TableCell>
                    <TableCell className="text-muted-foreground text-sm">{time(u.last_login_at)}</TableCell>
                  </TableRow>
                ))}
                {!loading && users.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                      {t("No users match the filters")}
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      </div>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent>
          <form onSubmit={createUser}>
            <DialogHeader>
              <DialogTitle>{t("New user")}</DialogTitle>
              <DialogDescription>
                {t("A one-time temporary password is generated. The user must change it at first sign-in.")}
              </DialogDescription>
            </DialogHeader>
            <div className="grid gap-3 py-4">
              <div className="space-y-1.5">
                <Label htmlFor="new-username">{t("Username")}</Label>
                <Input
                  id="new-username"
                  value={newUsername}
                  onChange={(e) => setNewUsername(e.target.value)}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="new-display">{t("Display name")}</Label>
                <Input id="new-display" value={newDisplayName} onChange={(e) => setNewDisplayName(e.target.value)} />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="new-email">{t("Email")}</Label>
                <Input id="new-email" type="email" value={newEmail} onChange={(e) => setNewEmail(e.target.value)} />
              </div>
              <div className="space-y-1.5">
                <Label>{t("Role")}</Label>
                <Select value={newRole} onValueChange={(v) => setNewRole(v as UserRole)}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="operator">{t("Operator")}</SelectItem>
                    <SelectItem value="admin">{t("Administrator")}</SelectItem>
                  </SelectContent>
                </Select>
              </div>
            </div>
            <DialogFooter>
              <Button type="submit" disabled={creating || !newUsername.trim()}>
                {creating ? t("Creating…") : t("Create user")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Sheet open={detailOpen} onOpenChange={setDetailOpen}>
        <SheetContent className="w-full overflow-y-auto sm:max-w-xl">
          <SheetHeader>
            <SheetTitle>{selected?.display_name || selected?.username}</SheetTitle>
            <SheetDescription>
              {selected?.username} · {selected ? roleLabel(selected.role) : ""}
            </SheetDescription>
          </SheetHeader>
          {selected && (
            <div className="flex flex-col gap-6 px-4 pb-6">
              <div className="grid gap-3">
                <div className="space-y-1.5">
                  <Label>{t("Display name")}</Label>
                  <Input value={detailName} onChange={(e) => setDetailName(e.target.value)} />
                </div>
                <div className="space-y-1.5">
                  <Label>{t("Email")}</Label>
                  <Input value={detailEmail} onChange={(e) => setDetailEmail(e.target.value)} />
                </div>
                <div className="space-y-1.5">
                  <Label>{t("Role")}</Label>
                  <Select value={detailRole} onValueChange={(v) => setDetailRole(v as UserRole)}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="operator">{t("Operator")}</SelectItem>
                      <SelectItem value="admin">{t("Administrator")}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <Button onClick={saveDetail}>{t("Save changes")}</Button>
              </div>

              <div className="rounded-lg border p-3">
                <h3 className="font-medium text-sm">{t("Account actions")}</h3>
                <p className="mt-1 text-muted-foreground text-xs">
                  {t("Created {created}. Last login {login}.", {
                    created: time(selected.created_at),
                    login: time(selected.last_login_at),
                  })}
                </p>
                <div className="mt-3 flex flex-wrap gap-2">
                  <Button size="sm" variant="outline" onClick={resetPassword}>
                    <KeyRound className="size-4" /> {t("Reset password")}
                  </Button>
                  <Button size="sm" variant={selected.disabled_at ? "secondary" : "destructive"} onClick={toggleDisabled}>
                    <UserRoundX className="size-4" /> {selected.disabled_at ? t("Enable") : t("Disable")}
                  </Button>
                </div>
              </div>

              <div>
                <h3 className="mb-2 flex items-center gap-2 font-medium text-sm">
                  <ShieldCheck className="size-4" /> {t("Active sessions")}
                </h3>
                {sessions.length === 0 && <p className="text-muted-foreground text-sm">{t("No active sessions")}</p>}
                {sessions.map((session) => (
                  <div key={session.id} className="flex items-center justify-between gap-2 border-b py-2 last:border-0">
                    <div className="min-w-0 text-sm">
                      <div className="truncate">{session.user_agent || t("Unknown device")}</div>
                      <div className="text-muted-foreground text-xs">
                        {session.client_ip || t("Unknown IP")} · {time(session.last_seen_at)}
                      </div>
                    </div>
                    <Button size="sm" variant="ghost" onClick={() => revokeSession(session.id)}>
                      {t("Revoke")}
                    </Button>
                  </div>
                ))}
              </div>

              <div>
                <h3 className="mb-2 font-medium text-sm">{t("Recent activity")}</h3>
                {audit.length === 0 && <p className="text-muted-foreground text-sm">{t("No activity recorded")}</p>}
                {audit.map((event) => (
                  <div key={event.id} className="flex items-center justify-between gap-2 border-b py-1.5 text-sm last:border-0">
                    <span>{event.action}</span>
                    <span className="text-muted-foreground text-xs">{time(event.occurred_at)}</span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </SheetContent>
      </Sheet>

      <Dialog open={Boolean(tempPassword)} onOpenChange={(open) => !open && setTempPassword("")}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("Temporary password")}</DialogTitle>
            <DialogDescription>
              {t("This password is shown once. Share it securely; the user must change it at next sign-in.")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex items-center gap-2 py-4">
            <Input readOnly value={tempPassword} className="font-mono" />
            <Button
              variant="outline"
              onClick={() => {
                void navigator.clipboard.writeText(tempPassword);
                toast.success(t("Copied"));
              }}
            >
              {t("Copy")}
            </Button>
          </div>
          <DialogFooter>
            <Button onClick={() => setTempPassword("")}>{t("Done")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </RequirePermission>
  );
}
