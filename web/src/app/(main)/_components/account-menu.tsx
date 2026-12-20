"use client";

import * as React from "react";

import Link from "next/link";

import { KeyRound, LogOut, UserRound } from "lucide-react";

import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useCurrentUser } from "@/hooks/use-current-user";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";
import { getInitials } from "@/lib/utils";

import { ChangePasswordDialog } from "./sidebar/change-password-dialog";

function roleLabel(role: string) {
  if (role === "admin") return t("Administrator");
  if (role === "viewer") return t("Viewer");
  return t("Operator");
}

export function AccountMenu() {
  const user = useCurrentUser();
  const [pwOpen, setPwOpen] = React.useState(false);

  async function handleLogout() {
    try {
      await api.logout();
    } catch {
      // The server may already consider the session gone; still clear locally.
    }
    auth.clearToken();
    // Hard navigation: let the browser start a fresh request with the cleared cookie,
    // so middleware reads the empty token correctly and lets /login through
    window.location.href = "/login";
  }

  if (!user) {
    return (
      <Button variant="ghost" size="icon" className="rounded-full" disabled aria-label={t("Loading…")}>
        <Avatar className="size-7 rounded-full ring-1 ring-border/50">
          <AvatarFallback className="rounded-full bg-muted text-muted-foreground">
            <UserRound className="size-3.5" />
          </AvatarFallback>
        </Avatar>
      </Button>
    );
  }

  const currentRoleLabel = roleLabel(user.role);
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon"
            className="rounded-full"
            aria-label={`${user.name} · ${currentRoleLabel}`}
            title={`${user.name} · ${currentRoleLabel}`}
          >
            <Avatar className="size-7 rounded-full ring-1 ring-border/50 transition-shadow after:hidden group-hover/button:ring-primary/30">
              <AvatarImage src={user.avatar || undefined} alt={user.name} />
              <AvatarFallback className="rounded-full bg-gradient-to-br from-primary/20 via-primary/10 to-primary/5 font-semibold text-[11px] text-primary">
                {getInitials(user.name)}
              </AvatarFallback>
            </Avatar>
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" sideOffset={8} className="w-64">
          <DropdownMenuLabel className="p-0 font-normal">
            <div className="flex items-center gap-2.5 px-1 py-1.5 text-left text-sm">
              <Avatar className="size-9 rounded-full">
                <AvatarImage src={user.avatar || undefined} alt={user.name} />
                <AvatarFallback className="rounded-full bg-gradient-to-br from-primary/20 via-primary/10 to-primary/5 font-semibold text-primary text-xs">
                  {getInitials(user.name)}
                </AvatarFallback>
              </Avatar>
              <div className="grid min-w-0 flex-1 leading-tight">
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate font-medium">{user.name}</span>
                  <Badge variant="secondary" className="px-1.5 py-0 font-normal text-[10px]">
                    {currentRoleLabel}
                  </Badge>
                </span>
                <span className="truncate text-muted-foreground text-xs">{user.email || user.username}</span>
              </div>
            </div>
          </DropdownMenuLabel>
          <DropdownMenuSeparator />
          <DropdownMenuItem asChild>
            <Link href="/profile">
              <UserRound />
              {t("Account settings")}
            </Link>
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => setPwOpen(true)}>
            <KeyRound />
            {t("Change password")}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={() => void handleLogout()} className="text-destructive focus:text-destructive">
            <LogOut />
            {t("Sign out")}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <ChangePasswordDialog open={pwOpen} onOpenChange={setPwOpen} username={user.username} />
    </>
  );
}
