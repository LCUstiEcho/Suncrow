"use client";

import * as React from "react";

import { ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type { TargetPin } from "@/lib/types";

function pinLabel(pin: TargetPin): string {
  return pin.port > 0 ? `${pin.host}:${pin.port}` : `${pin.host}:*`;
}

export function TargetPinsCard({ taskId }: { taskId: string }) {
  const [pins, setPins] = React.useState<TargetPin[] | null>(null);
  const [revoking, setRevoking] = React.useState<number | null>(null);
  const taskRef = React.useRef(taskId);
  taskRef.current = taskId;

  const load = React.useCallback(async () => {
    try {
      const next = await api.taskTargetPins(taskId);
      if (taskRef.current === taskId) setPins(next.pins);
    } catch {
      if (taskRef.current === taskId) setPins([]);
    }
  }, [taskId]);

  React.useEffect(() => {
    setPins(null);
    void load();
  }, [load]);

  const active = pins?.filter((pin) => pin.status === "active") ?? [];
  const revoked = pins?.filter((pin) => pin.status === "revoked") ?? [];

  async function revoke(pin: TargetPin) {
    if (
      !window.confirm(
        t("Revoke the approval for {target}? The next call to this target will ask again.", {
          target: pinLabel(pin),
        }),
      )
    )
      return;
    setRevoking(pin.id);
    try {
      await api.revokeTaskTargetPin(taskId, pin.id);
      toast.success(t("Target approval revoked"));
      await load();
    } catch (e) {
      toast.error(t("Revoke failed: {error}", { error: (e as Error).message }));
    } finally {
      setRevoking(null);
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <ShieldCheckIcon className="size-4 text-sky-500" /> {t("Authorized targets")}
          <span className="text-muted-foreground text-xs font-normal">
            {t("({active} active / {revoked} revoked)", { active: active.length, revoked: revoked.length })}
          </span>
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-2">
        <p className="text-muted-foreground text-xs">
          {t(
            "Approving one target call pins that host:port and its resolved addresses for this task. Revoking makes the next call ask again.",
          )}
        </p>
        {pins === null ? <p className="text-muted-foreground text-sm">{t("Loading target approvals…")}</p> : null}
        {pins !== null && active.length === 0 ? (
          <p className="text-muted-foreground text-sm">{t("No active target approvals for this task.")}</p>
        ) : null}
        {active.length > 0 ? (
          <div className="flex flex-col gap-1.5">
            {active.map((pin) => (
              <div key={pin.id} className="flex flex-wrap items-center gap-2 rounded-md border px-2.5 py-1.5 text-sm">
                <code className="min-w-0 flex-1 break-all font-mono text-xs">{pinLabel(pin)}</code>
                <span className="text-muted-foreground min-w-0 flex-1 break-all font-mono text-xs">
                  {pin.pinned_ips?.length ? pin.pinned_ips.join(", ") : t("Not resolved")}
                </span>
                {pin.name_only_effective ? <Badge variant="secondary">{t("Name-only approval")}</Badge> : null}
                <span className="text-muted-foreground shrink-0 text-xs">
                  {pin.decided_by || "—"} · {formatShortDateTime(pin.created_at, { empty: "—" })}
                </span>
                <Button
                  size="sm"
                  variant="ghost"
                  className="h-6 shrink-0 px-1.5 text-red-500 hover:text-red-600"
                  disabled={revoking === pin.id}
                  onClick={() => void revoke(pin)}
                >
                  {t("Revoke")}
                </Button>
              </div>
            ))}
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}
