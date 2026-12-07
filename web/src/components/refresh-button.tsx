"use client";

import { RefreshCwIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { t } from "@/i18n";
import { cn } from "@/lib/utils";

export function RefreshButton({
  onClick,
  busy = false,
  disabled,
  label,
  className,
}: {
  onClick?: () => void;
  busy?: boolean;
  disabled?: boolean;
  label?: string;
  className?: string;
}) {
  const text = label ?? t("Refresh");

  return (
    <Button
      type="button"
      variant="outline"
      size="icon-sm"
      className={className}
      onClick={onClick}
      disabled={disabled ?? busy}
      aria-label={text}
      title={text}
    >
      <RefreshCwIcon className={cn("size-4", busy && "animate-spin")} />
    </Button>
  );
}
