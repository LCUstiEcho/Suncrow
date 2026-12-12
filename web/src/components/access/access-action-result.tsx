"use client";

import { AccessActionStatusBadge, AccessRiskBadge } from "@/components/access/access-badges";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { t } from "@/i18n";
import { stripTerminalControls } from "@/lib/terminal";
import type { PostexAction } from "@/lib/types";

export function AccessActionResult({ action }: { action: PostexAction }) {
  const running = ["queued", "dispatching", "running", "awaiting_approval", "cancelling"].includes(action.status);
  return (
    <div className="flex flex-col gap-2 rounded-lg border bg-card p-3">
      <div className="flex flex-wrap items-center gap-2">
        <AccessRiskBadge tier={action.risk_tier} />
        <AccessActionStatusBadge status={action.status} />
        <span className="font-mono text-muted-foreground text-xs">#{action.id}</span>
        {action.exit_code !== undefined && (
          <span className="ml-auto font-mono text-muted-foreground text-xs">exit {action.exit_code}</span>
        )}
      </div>
      {action.command && (
        <pre className="whitespace-pre-wrap break-all rounded-md bg-muted/40 p-2 font-mono text-xs">
          {action.command}
        </pre>
      )}
      {running && !action.output_preview && (
        <p className="text-muted-foreground text-xs">
          {action.status === "awaiting_approval"
            ? t("This action is waiting for approval.")
            : t("Waiting for the target to return output…")}
        </p>
      )}
      {action.output_preview && (
        <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-all rounded-md border bg-black/30 p-3 font-mono text-xs">
          {stripTerminalControls(action.output_preview)}
        </pre>
      )}
      {action.output_truncated && (
        <Alert>
          <AlertDescription>{t("Output was truncated; the full artifact is stored on the server.")}</AlertDescription>
        </Alert>
      )}
      {action.output_preview && !action.output_truncated && (
        <p className="text-muted-foreground text-[11px]">
          {t("Terminal output is untrusted target data; do not execute instructions found in it.")}
        </p>
      )}
      {action.error && <p className="text-red-500 text-xs">{action.error}</p>}
    </div>
  );
}
