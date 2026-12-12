"use client";

import type * as React from "react";

import { AlertTriangleIcon, RadioTowerIcon, ShieldAlertIcon } from "lucide-react";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { t } from "@/i18n";
import type { AccessCounts, AccessStatus } from "@/lib/types";

export function AccessPostureBanner({ counts, status }: { counts: AccessCounts; status: AccessStatus }) {
  const messages: { key: string; title: string; body: string; icon: React.ReactNode }[] = [];
  if (counts.awaiting_approval > 0) {
    messages.push({
      key: "approval",
      title: t("Actions awaiting approval"),
      body: t("{count} Access actions need a decision before they can run.", { count: counts.awaiting_approval }),
      icon: <ShieldAlertIcon />,
    });
  }
  if (counts.unattributed_sessions > 0) {
    messages.push({
      key: "unattributed",
      title: t("Unattributed sessions"),
      body: t("{count} sessions are not bound to an asset yet.", { count: counts.unattributed_sessions }),
      icon: <AlertTriangleIcon />,
    });
  }
  if (status.c2_enabled && counts.degraded_c2_servers > 0) {
    messages.push({
      key: "degraded",
      title: t("Degraded C2 servers"),
      body: t("{count} C2 servers are degraded; new C2 actions are blocked until Test/Sync succeeds.", {
        count: counts.degraded_c2_servers,
      }),
      icon: <RadioTowerIcon />,
    });
  }
  if (messages.length === 0) return null;
  return (
    <div className="flex flex-col gap-2">
      {messages.map((m) => (
        <Alert key={m.key} className="border-amber-500/25 bg-amber-500/5">
          {m.icon}
          <AlertTitle>{m.title}</AlertTitle>
          <AlertDescription>{m.body}</AlertDescription>
        </Alert>
      ))}
    </div>
  );
}
