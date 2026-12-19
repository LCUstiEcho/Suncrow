"use client";

import * as React from "react";

import { RotateCcwIcon, TablePropertiesIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

import { planeText } from "./asset-plane-i18n";

export interface AssetColumnOption {
  key: string;
  label: string;
}

export function resolveVisibleColumnKeys(options: AssetColumnOption[], saved?: readonly string[]): string[] {
  const allowed = new Set(options.map((option) => option.key));
  const selected = (saved ?? []).filter((key, index, list) => allowed.has(key) && list.indexOf(key) === index);
  return selected.length > 0 ? selected : options.map((option) => option.key);
}

export function AssetColumnConfigMenu({
  options,
  visibleKeys,
  onChange,
}: {
  options: AssetColumnOption[];
  visibleKeys: readonly string[];
  onChange: (keys: string[]) => void;
}) {
  const visible = React.useMemo(() => new Set(visibleKeys), [visibleKeys]);
  const toggle = (key: string, checked: boolean) => {
    if (!checked && visible.size <= 1 && visible.has(key)) return;
    const next = new Set(visible);
    if (checked) next.add(key);
    else next.delete(key);
    onChange(options.map((option) => option.key).filter((candidate) => next.has(candidate)));
  };

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" className="h-8 gap-1.5">
          <TablePropertiesIcon className="size-3.5" />
          {planeText("列", "Columns")}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuLabel>{planeText("显示的列", "Visible columns")}</DropdownMenuLabel>
        {options.map((option) => {
          const checked = visible.has(option.key);
          return (
            <DropdownMenuCheckboxItem
              key={option.key}
              checked={checked}
              disabled={checked && visible.size <= 1}
              onCheckedChange={(next) => toggle(option.key, next === true)}
              onSelect={(event) => event.preventDefault()}
            >
              {option.label}
            </DropdownMenuCheckboxItem>
          );
        })}
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onSelect={() => onChange(options.map((option) => option.key))}
          disabled={visibleKeys.length === options.length}
        >
          <RotateCcwIcon className="size-3.5" />
          {planeText("恢复全部列", "Show all columns")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
