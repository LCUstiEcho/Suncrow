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
          <div className="flex flex-col gap-1 md:flex-row md:flex-wrap md:items-center md:gap-x-3">
            <h1 className="font-semibold text-xl tracking-tight">{title}</h1>
            {description != null ? (
              <>
                <span aria-hidden="true" className="hidden h-4 w-px shrink-0 bg-border md:block" />
                <p className={cn("max-w-3xl text-muted-foreground", compact ? "text-xs" : "text-sm")}>{description}</p>
              </>
            ) : null}
          </div>
        </div>
        {actions != null ? (
          <div className={cn("ml-auto flex flex-wrap items-center", compact ? "gap-1.5" : "gap-2")}>{actions}</div>
        ) : null}
      </div>
      {tabs != null ? <div className="min-w-0">{tabs}</div> : null}
    </header>
  );
}
