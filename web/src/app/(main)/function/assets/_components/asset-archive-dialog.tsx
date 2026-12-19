"use client";

import { ArchiveIcon, ArchiveRestoreIcon, Loader2Icon } from "lucide-react";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";

export type AssetArchiveDialogTarget = {
  ids: number[];
  archived: boolean;
};

export function AssetArchiveDialog({
  target,
  reason,
  busy,
  onReasonChange,
  onOpenChange,
  onConfirm,
}: {
  target: AssetArchiveDialogTarget | null;
  reason: string;
  busy: boolean;
  onReasonChange: (value: string) => void;
  onOpenChange: (open: boolean) => void;
  onConfirm: () => void;
}) {
  const archived = target?.archived ?? true;
  return (
    <AlertDialog open={target != null} onOpenChange={(open) => !busy && onOpenChange(open)}>
      <AlertDialogContent className="sm:max-w-md">
        <AlertDialogHeader>
          <AlertDialogTitle className="flex flex-wrap items-center gap-2">
            {archived ? <ArchiveIcon className="size-4" /> : <ArchiveRestoreIcon className="size-4" />}
            {archived ? t("Archive assets") : t("Restore assets")}
            {target ? (
              <Badge variant="secondary" className="h-5 px-2 font-normal text-[11px] tabular-nums">
                {t("{count} assets", { count: target.ids.length })}
              </Badge>
            ) : null}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {archived
              ? t("Archived assets are hidden from lists, counts, exports and agent queries by default.")
              : t("Restoring an asset returns it to its current owner scope.")}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <Textarea
          value={reason}
          onChange={(event) => onReasonChange(event.target.value)}
          placeholder={archived ? t("Archive reason (required)") : t("Restore reason (optional)")}
          className="min-h-20 text-sm"
          disabled={busy}
        />
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t("Cancel")}</AlertDialogCancel>
          <AlertDialogAction
            disabled={busy || (archived && !reason.trim())}
            onClick={(event) => {
              event.preventDefault();
              onConfirm();
            }}
          >
            {busy ? <Loader2Icon className="size-3.5 animate-spin" /> : null}
            {archived ? t("Confirm archive") : t("Confirm restore")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
