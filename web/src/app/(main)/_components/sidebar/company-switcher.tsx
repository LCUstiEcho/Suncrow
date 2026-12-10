"use client";

import * as React from "react";

import Link from "next/link";

import { CheckIcon, ChevronsUpDown, LayersIcon, Settings2Icon } from "lucide-react";

import { CompanyAvatar } from "@/components/company-avatar";
import { Button } from "@/components/ui/button";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
} from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Company } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useCompanyStore } from "@/stores/company/company-store";

// The active company narrows every page that reads assets. "All companies" is
// the default and the way back out; it is never persisted as a sentinel, the
// store holds null for it.
export function CompanySwitcher() {
  const { isMobile, setOpenMobile } = useSidebar();
  const companyId = useCompanyStore((s) => s.companyId);
  const companyName = useCompanyStore((s) => s.companyName);
  const setCompany = useCompanyStore((s) => s.setCompany);

  const [open, setOpen] = React.useState(false);
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [error, setError] = React.useState<string | null>(null);

  // Loaded on mount for the trigger label, and again on open and after a switch
  // so a company created on the assets page shows up without a reload. open and
  // companyId are triggers here, hence the voids.
  React.useEffect(() => {
    void open;
    void companyId;
    let disposed = false;
    api
      .companies()
      .then((rows) => {
        if (disposed) return;
        setCompanies(rows);
        setError(null);
      })
      .catch((e) => {
        if (disposed) return;
        setError(String((e as Error)?.message ?? e));
      });
    return () => {
      disposed = true;
    };
  }, [open, companyId]);

  const active = companyId === null ? null : (companies.find((c) => c.id === companyId) ?? null);
  let subtitle = t("Every target in view");
  if (companyId !== null) {
    subtitle = active ? t("{count} assets", { count: active.asset_count }) : t("Company");
  }

  const select = (id: number | null, name = "") => {
    setCompany(id, name);
    setOpen(false);
    if (isMobile) setOpenMobile(false);
  };

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <Popover open={open} onOpenChange={setOpen}>
          <PopoverTrigger asChild>
            <SidebarMenuButton
              size="lg"
              aria-label={t("Switch company")}
              className="group/company h-12 gap-2.5 rounded-xl border border-sidebar-border/60 bg-sidebar-accent/25 px-2 py-1.5 shadow-none transition-colors hover:border-sidebar-border hover:bg-sidebar-accent/60 data-[state=open]:border-sidebar-border data-[state=open]:bg-sidebar-accent data-[state=open]:text-sidebar-accent-foreground group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:gap-0 group-data-[collapsible=icon]:border-transparent group-data-[collapsible=icon]:bg-transparent group-data-[collapsible=icon]:p-0"
            >
              {active ? (
                <CompanyAvatar
                  name={active.name}
                  logo={active.logo_url ?? active.logo}
                  shape="square"
                  className="size-8 ring-1 ring-sidebar-border/60"
                  fallbackClassName="text-xs"
                />
              ) : (
                <div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-gradient-to-br from-primary/15 to-primary/5 text-primary ring-1 ring-sidebar-border/60">
                  <LayersIcon className="size-4" />
                </div>
              )}
              <div className="grid min-w-0 flex-1 gap-0.5 text-left group-data-[collapsible=icon]:hidden">
                <span className="truncate font-medium text-[13px] leading-tight">
                  {companyName || active?.name || t("All companies")}
                </span>
                <span className="truncate text-[10.5px] text-sidebar-foreground/55 leading-tight">{subtitle}</span>
              </div>
              <ChevronsUpDown className="ml-auto size-3.5 shrink-0 text-sidebar-foreground/45 transition-transform group-data-[collapsible=icon]:hidden group-data-[state=open]/company:rotate-180" />
            </SidebarMenuButton>
          </PopoverTrigger>
          <PopoverContent className="w-72 overflow-hidden p-0 shadow-xl" align="start" sideOffset={6}>
            <Command>
              <CommandInput placeholder={t("Search company…")} />
              <CommandList className="max-h-80">
                <CommandEmpty>{error ? t("Failed to load companies") : t("No company found")}</CommandEmpty>
                <CommandGroup>
                  <CommandItem
                    value="__all__ all companies"
                    onSelect={() => select(null)}
                    className="gap-2.5 rounded-lg px-2 py-2"
                  >
                    <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
                      <LayersIcon className="size-3.5" />
                    </span>
                    <span className="min-w-0 flex-1 truncate">{t("All companies")}</span>
                    <CheckIcon className={cn("size-4", companyId === null ? "opacity-100" : "opacity-0")} />
                  </CommandItem>
                </CommandGroup>
                {companies.length > 0 ? (
                  <>
                    <CommandSeparator />
                    <CommandGroup heading={t("Companies")}>
                      {companies.map((company) => (
                        <CommandItem
                          key={company.id}
                          value={`${company.name} ${company.id}`}
                          onSelect={() => select(company.id, company.name)}
                          className="gap-2.5 rounded-lg px-2 py-2"
                        >
                          <CompanyAvatar
                            name={company.name}
                            logo={company.logo_url ?? company.logo}
                            shape="square"
                            className="size-6"
                            fallbackClassName="text-[10px]"
                            imageClassName="p-0.5"
                          />
                          <span className="min-w-0 flex-1 truncate">{company.name}</span>
                          <span className="rounded-full bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground tabular-nums">
                            {company.asset_count}
                          </span>
                          <CheckIcon className={cn("size-4", companyId === company.id ? "opacity-100" : "opacity-0")} />
                        </CommandItem>
                      ))}
                    </CommandGroup>
                  </>
                ) : null}
              </CommandList>
            </Command>
            <div className="border-t p-2">
              <Button variant="ghost" size="sm" className="w-full justify-start" asChild>
                <Link prefetch={false} href="/function/companies">
                  <Settings2Icon className="size-3.5" />
                  {t("Manage companies")}
                </Link>
              </Button>
            </div>
          </PopoverContent>
        </Popover>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
