"use client";

import * as React from "react";

import Link from "next/link";

import { CheckIcon, ChevronsUpDown, Settings2Icon } from "lucide-react";

import { CompanyAvatar } from "@/components/company-avatar";
import {
  COMPANY_OPTION_ACTIVE_CLASS,
  COMPANY_OPTION_CLASS,
  COMPANY_OPTION_HOVER_CLASS,
  CompanyCountBadge,
  CompanyOptionAvatar,
  CompanyScopeTile,
} from "@/components/company-picker";
import { Button } from "@/components/ui/button";
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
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
                <CompanyScopeTile kind="all" size="lg" className="ring-sidebar-border/60" />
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
          <PopoverContent
            className="w-72 overflow-hidden rounded-xl border border-border/60 p-0 shadow-xl sm:w-80"
            align="start"
            sideOffset={6}
          >
            <Command>
              <CommandInput placeholder={t("Search company…")} />
              <CommandList className="max-h-80">
                <CommandEmpty>{error ? t("Failed to load companies") : t("No company found")}</CommandEmpty>
                <CommandGroup>
                  <CommandItem
                    value="__all__ all companies"
                    onSelect={() => select(null)}
                    className={cn(
                      COMPANY_OPTION_CLASS,
                      COMPANY_OPTION_HOVER_CLASS,
                      companyId === null && COMPANY_OPTION_ACTIVE_CLASS,
                    )}
                  >
                    <CompanyScopeTile kind="all" />
                    <span className="min-w-0 flex-1 truncate">{t("All companies")}</span>
                    <CheckIcon className={cn("size-4 shrink-0", companyId === null ? "opacity-100" : "opacity-0")} />
                  </CommandItem>
                </CommandGroup>
                {companies.length > 0 ? (
                  <CommandGroup
                    className="mt-1 border-border/60 border-t pt-1 **:[[cmdk-group-heading]]:flex **:[[cmdk-group-heading]]:items-center **:[[cmdk-group-heading]]:justify-between **:[[cmdk-group-heading]]:pt-2 **:[[cmdk-group-heading]]:pb-1 **:[[cmdk-group-heading]]:font-medium **:[[cmdk-group-heading]]:text-[11px] **:[[cmdk-group-heading]]:text-muted-foreground/80 **:[[cmdk-group-heading]]:tracking-wide"
                    heading={
                      <span className="flex w-full items-center justify-between">
                        <span>{t("Companies")}</span>
                        <span className="font-normal text-muted-foreground/60 tabular-nums">{companies.length}</span>
                      </span>
                    }
                  >
                    {companies.map((company) => (
                      <CommandItem
                        key={company.id}
                        value={`${company.name} ${company.id}`}
                        onSelect={() => select(company.id, company.name)}
                        className={cn(
                          COMPANY_OPTION_CLASS,
                          COMPANY_OPTION_HOVER_CLASS,
                          companyId === company.id && COMPANY_OPTION_ACTIVE_CLASS,
                        )}
                      >
                        <CompanyOptionAvatar company={company} />
                        <span className="min-w-0 flex-1 truncate">{company.name}</span>
                        <CompanyCountBadge count={company.asset_count} />
                        <CheckIcon
                          className={cn("size-4 shrink-0", companyId === company.id ? "opacity-100" : "opacity-0")}
                        />
                      </CommandItem>
                    ))}
                  </CommandGroup>
                ) : null}
              </CommandList>
            </Command>
            <div className="border-border/60 border-t p-1.5">
              <Button variant="ghost" size="sm" className="w-full justify-start gap-2 font-normal text-[13px]" asChild>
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
