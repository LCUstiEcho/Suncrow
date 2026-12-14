"use client";

import Link from "next/link";

import { ArrowLeftIcon } from "lucide-react";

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

// BackLink is the single back affordance for detail pages. It prefers the
// list page that opened the detail (?return_to=...), falling back to the
// page's own parent when the link did not carry one.
export function BackLink({
  fallback,
  label,
  className,
}: {
  fallback: string;
  label?: string;
  className?: string;
}) {
  const [returnTo] = useQueryState("return_to", "");
  const href = safeReturnTo(returnTo) ?? fallback;
  return (
    <Link
      href={href}
      className={cn(
        "inline-flex shrink-0 items-center gap-1.5 rounded-md text-muted-foreground text-xs transition-colors hover:text-foreground",
        className,
      )}
    >
      <ArrowLeftIcon className="size-3.5" aria-hidden="true" />
      <span>{label ?? t("Back")}</span>
    </Link>
  );
}
