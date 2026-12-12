"use client";

import * as React from "react";

import { AlertTriangleIcon, PlayIcon, ShieldAlertIcon } from "lucide-react";

import { AccessRiskBadge, riskNeedsApproval } from "@/components/access/access-badges";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { type ApiError, api } from "@/lib/api";
import type { AccessActionAccepted, AccessActionPreview, PostexSession, Task } from "@/lib/types";

function newIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

type GateDetails = {
  status?: string;
  target_approval_id?: number;
  risk_tier?: string;
  risk_reason?: string;
  code?: string;
};

export function AccessActionComposer({
  session,
  tasks,
  onSubmitted,
}: {
  session: PostexSession;
  tasks: Task[];
  onSubmitted: (accepted: AccessActionAccepted) => void;
}) {
  const [taskId, setTaskId] = React.useState("");
  const [command, setCommand] = React.useState("");
  const [reason, setReason] = React.useState("");
  const [preview, setPreview] = React.useState<AccessActionPreview | null>(null);
  const [previewing, setPreviewing] = React.useState(false);
  const [submitting, setSubmitting] = React.useState(false);
  const [error, setError] = React.useState("");
  const [pendingApprovalID, setPendingApprovalID] = React.useState<number | null>(null);

  React.useEffect(() => {
    setPreview(null);
    setError("");
    setPendingApprovalID(null);
  }, []);

  const parsedTaskID = Number(taskId);
  const canSubmit =
    Number.isSafeInteger(parsedTaskID) &&
    parsedTaskID > 0 &&
    command.trim() !== "" &&
    !submitting &&
    !previewing &&
    pendingApprovalID === null;

  const runPreview = async () => {
    if (parsedTaskID <= 0 || command.trim() === "") return;
    setPreviewing(true);
    setError("");
    setPendingApprovalID(null);
    try {
      const next = await api.previewAccessAction({
        session_id: session.id,
        action: "exec",
        task_id: parsedTaskID,
        command: command.trim(),
      });
      setPreview(next);
    } catch (err) {
      const detail = (err as ApiError).details as GateDetails | undefined;
      if (detail?.status === "target_approval_pending") {
        setPendingApprovalID(detail.target_approval_id ?? null);
      } else if (detail?.code === "risk_requires_approval") {
        setPreview({
          risk_tier: detail.risk_tier ?? "L3",
          risk_reason: detail.risk_reason ?? "",
          requires_approval: true,
          target_status: "unknown",
          network_path: "direct",
        });
      } else {
        setError((err as Error).message);
      }
    } finally {
      setPreviewing(false);
    }
  };

  const submit = async () => {
    if (!canSubmit) return;
    setSubmitting(true);
    setError("");
    setPendingApprovalID(null);
    try {
      const accepted = await api.executeAccessAction(
        session.id,
        { action: "exec", task_id: parsedTaskID, command: command.trim(), reason: reason.trim() },
        newIdempotencyKey(),
      );
      onSubmitted(accepted);
      setCommand("");
      setPreview(null);
    } catch (err) {
      const detail = (err as ApiError).details as GateDetails | undefined;
      if (detail?.status === "target_approval_pending") {
        setPendingApprovalID(detail.target_approval_id ?? null);
      } else if (detail?.code === "risk_requires_approval") {
        setPreview({
          risk_tier: detail.risk_tier ?? "L3",
          risk_reason: detail.risk_reason ?? "",
          requires_approval: true,
          target_status: "unknown",
          network_path: "direct",
        });
      } else {
        setError((err as Error).message);
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="grid gap-2">
        <Label htmlFor="access-task">{t("Task")}</Label>
        <Select value={taskId} onValueChange={setTaskId}>
          <SelectTrigger id="access-task" className="w-full">
            <SelectValue placeholder={tasks.length ? t("Select a task") : t("No tasks")} />
          </SelectTrigger>
          <SelectContent>
            {tasks.map((task) => (
              <SelectItem key={task.id} value={task.id}>
                {task.name || task.description || `#${task.id}`}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <p className="text-muted-foreground text-xs">
          {t("Every Access action must be scoped to a task that covers the connection asset.")}
        </p>
      </div>

      <div className="grid gap-2">
        <Label htmlFor="access-command">{t("Command")}</Label>
        <Textarea
          id="access-command"
          value={command}
          onChange={(e) => setCommand(e.target.value)}
          rows={3}
          className="font-mono text-xs"
          placeholder="whoami"
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
              e.preventDefault();
              if (canSubmit) void submit();
            }
          }}
        />
      </div>

      {preview && (
        <div className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/30 p-2 text-xs">
          <AccessRiskBadge tier={preview.risk_tier} />
          <span className="text-muted-foreground">{preview.risk_reason || "—"}</span>
          {riskNeedsApproval(preview.risk_tier) && (
            <span className="ml-auto inline-flex items-center gap-1 font-medium text-amber-600 dark:text-amber-400">
              <ShieldAlertIcon className="size-3.5" />
              {t("Requires approval")}
            </span>
          )}
        </div>
      )}

      {pendingApprovalID !== null && (
        <Alert className="border-amber-500/30 bg-amber-500/5">
          <AlertTriangleIcon />
          <AlertTitle>{t("Target approval required")}</AlertTitle>
          <AlertDescription>
            {t("Finish target approval #{id} first, then retry with a new action.", { id: pendingApprovalID })}
          </AlertDescription>
        </Alert>
      )}

      {preview && riskNeedsApproval(preview.risk_tier) && (
        <>
          <Alert className="border-amber-500/30 bg-amber-500/5">
            <ShieldAlertIcon />
            <AlertTitle>{t("This action will enter approval")}</AlertTitle>
            <AlertDescription>
              {t("The action is recorded immediately and does not run until an approver allows it.")}
            </AlertDescription>
          </Alert>
          <div className="grid gap-2">
            <Label htmlFor="access-reason">{t("Reason")}</Label>
            <Textarea
              id="access-reason"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              rows={2}
              placeholder={t("Why is this action needed?")}
            />
          </div>
        </>
      )}

      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => void runPreview()}
          disabled={parsedTaskID <= 0 || command.trim() === "" || previewing || submitting}
        >
          {previewing ? t("Checking…") : t("Preview risk")}
        </Button>
        <Button type="button" size="sm" onClick={() => void submit()} disabled={!canSubmit}>
          <PlayIcon className="size-4" />
          {preview && riskNeedsApproval(preview.risk_tier) ? t("Submit for approval") : t("Run command")}
        </Button>
        <span className="ml-auto text-[11px] text-muted-foreground">Ctrl/⌘ + Enter</span>
      </div>
    </div>
  );
}
