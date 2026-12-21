"use client";

import type * as React from "react";

import { ToneDot } from "@/components/status-badge";
import { SelectItem } from "@/components/ui/select";
import { type Tone, toneText } from "@/lib/status";
import { cn } from "@/lib/utils";

type StatusSelectItemProps = React.ComponentProps<typeof SelectItem> & {
  tone: Tone;
};

export function StatusSelectItem({ tone, className, children, ...props }: StatusSelectItemProps) {
  return (
    <SelectItem className={cn("justify-center pl-8 text-center", className)} {...props}>
      <span className={cn("inline-flex items-center gap-1.5", toneText[tone])}>
        <ToneDot tone={tone} />
        {children}
      </span>
    </SelectItem>
  );
}
