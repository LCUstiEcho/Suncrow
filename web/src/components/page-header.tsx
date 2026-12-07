"use client";

import type { ReactNode } from "react";

import { cn } from "@/lib/utils";

type PageHeaderProps = {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  tabs?: ReactNode;
  density?: "default" | "compact";
  className?: string;
};

export function PageHeader({ title, description, actions, tabs, density = "default", className }: PageHeaderProps) {
  const compact = density === "compact";

  return (
    <header className={cn("flex flex-col", compact ? "gap-2.5" : "gap-3", className)}>
      <div className={cn("flex flex-wrap justify-between gap-3", compact ? "items-center" : "items-start")}>
        <div className="min-w-0">
          <h1 className={cn("font-semibold tracking-tight", compact ? "text-lg leading-tight" : "text-xl")}>{title}</h1>
          {description != null ? (
            <p className={cn("mt-1 max-w-3xl text-muted-foreground", compact ? "text-xs" : "text-sm")}>{description}</p>
          ) : null}
        </div>
        {actions != null ? (
          <div className={cn("ml-auto flex flex-wrap items-center", compact ? "gap-1.5" : "gap-2")}>{actions}</div>
        ) : null}
      </div>
      {tabs != null ? <div className="min-w-0">{tabs}</div> : null}
    </header>
  );
}
