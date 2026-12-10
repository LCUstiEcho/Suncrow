"use client";

import * as React from "react";

import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { useCompanyLogo } from "@/lib/company-logo";
import { cn } from "@/lib/utils";

const AVATAR_TONES = [
  "bg-gradient-to-br from-sky-500/25 to-cyan-500/5 text-sky-600 dark:text-sky-300",
  "bg-gradient-to-br from-violet-500/25 to-fuchsia-500/5 text-violet-600 dark:text-violet-300",
  "bg-gradient-to-br from-emerald-500/25 to-teal-500/5 text-emerald-600 dark:text-emerald-300",
  "bg-gradient-to-br from-amber-500/25 to-orange-500/5 text-amber-600 dark:text-amber-300",
  "bg-gradient-to-br from-rose-500/25 to-pink-500/5 text-rose-600 dark:text-rose-300",
  "bg-gradient-to-br from-blue-500/25 to-indigo-500/5 text-blue-600 dark:text-blue-300",
];

export function CompanyAvatar({
  name,
  logo,
  className,
  imageClassName,
  fallbackClassName,
  shape = "circle",
}: {
  name: string;
  logo?: string;
  className?: string;
  imageClassName?: string;
  fallbackClassName?: string;
  shape?: "circle" | "square";
}) {
  const initial = (name.trim()[0] ?? "?").toUpperCase();
  let hash = 0;
  for (const char of name) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  const tone = AVATAR_TONES[hash % AVATAR_TONES.length];
  const { src, loading } = useCompanyLogo(logo);
  const [failedSrc, setFailedSrc] = React.useState<string>();
  const broken = Boolean(src && failedSrc === src);

  const rounded = shape === "square" ? "rounded-lg after:rounded-lg" : undefined;

  return (
    <Avatar className={cn("size-9 shrink-0", rounded, className, loading && "animate-pulse")}>
      {src && !broken ? (
        <AvatarImage
          src={src}
          alt={name}
          loading="lazy"
          onError={() => setFailedSrc(src)}
          className={cn("bg-background object-contain p-1", shape === "square" && "rounded-lg", imageClassName)}
        />
      ) : null}
      <AvatarFallback
        className={cn("font-semibold text-[13px]", tone, shape === "square" && "rounded-lg", fallbackClassName)}
      >
        {initial}
      </AvatarFallback>
    </Avatar>
  );
}
