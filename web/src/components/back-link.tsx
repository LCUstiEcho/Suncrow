"use client";

import Link from "next/link";

import { ArrowLeftIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { cn } from "@/lib/utils";

// safeReturnTo only accepts an internal absolute path. A protocol-relative
// "//host" is rejected too, so a crafted link cannot send the operator off-site.
export function safeReturnTo(raw: string): string | null {
  const value = raw.trim();
  if (!value.startsWith("/") || value.startsWith("//")) return null;
  return value;
}

const backIconMotion = "transition-transform group-hover/button:-translate-x-0.5";

// BackButton is the click-handler counterpart of BackLink for back actions
// that stay on the same route (wizard steps, dialog views).
export function BackButton({ label, onClick, className }: { label?: string; onClick: () => void; className?: string }) {
  return (
    <Button type="button" variant="outline" size="sm" className={className} onClick={onClick}>
      <ArrowLeftIcon className={backIconMotion} data-icon="inline-start" aria-hidden="true" />
      {label ?? t("Back")}
    </Button>
  );
}

// BackLink is the single back affordance for detail pages. It prefers the
// list page that opened the detail (?return_to=...), falling back to the
// page's own parent when the link did not carry one.
export function BackLink({
  fallback,
  label,
  className,
  compact = false,
}: {
  fallback: string;
  label?: string;
  className?: string;
  compact?: boolean;
}) {
  const [returnTo] = useQueryState("return_to", "");
  const href = safeReturnTo(returnTo) ?? fallback;
  const text = label ?? t("Back");
  const link = (
    <Button variant="outline" size={compact ? "icon-sm" : "sm"} asChild className={className}>
      <Link href={href} aria-label={compact ? text : undefined}>
        <ArrowLeftIcon
          className={compact ? cn("size-4", backIconMotion) : backIconMotion}
          data-icon={compact ? undefined : "inline-start"}
          aria-hidden="true"
        />
        {!compact && <span>{text}</span>}
      </Link>
    </Button>
  );
  if (!compact) return link;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{link}</TooltipTrigger>
      <TooltipContent side="bottom">{text}</TooltipContent>
    </Tooltip>
  );
}
