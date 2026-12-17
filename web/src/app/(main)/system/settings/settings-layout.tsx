"use client";

import * as React from "react";

import { type LucideIcon, SearchIcon, XIcon } from "lucide-react";

import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/components/ui/input-group";
import { t } from "@/i18n";
import { cn } from "@/lib/utils";

export type SettingsItem = {
  id: string;
  title: string;
  keywords?: string;
  content: React.ReactNode;
};

export type SettingsCategory = {
  id: string;
  title: string;
  description: string;
  icon: LucideIcon;
  items: SettingsItem[];
};

export type SettingsStatus = {
  id: string;
  label: string;
  value: string;
  active: boolean;
  targetId: string;
};

function scrollToElement(id: string) {
  document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" });
}

function focusSearch() {
  document.getElementById("settings-search")?.focus();
}

function categoryButtonClass(active: boolean, unavailable: boolean) {
  if (active) return "bg-primary text-primary-foreground";
  if (unavailable) return "cursor-not-allowed text-muted-foreground/50";
  return "text-muted-foreground hover:bg-muted/80 hover:text-foreground";
}

export function SettingsLayout({
  title,
  description,
  statuses,
  categories,
}: {
  title: string;
  description: string;
  statuses: SettingsStatus[];
  categories: SettingsCategory[];
}) {
  const [query, setQuery] = React.useState("");
  const [activeCategory, setActiveCategory] = React.useState(categories.at(0)?.id ?? "");

  const tokens = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const searching = tokens.length > 0;
  const visibleCategories = categories.map((category) => {
    const categoryText = `${category.title} ${category.description}`.toLowerCase();
    const items = category.items.map((item) => ({
      item,
      visible:
        !searching ||
        tokens.every((token) => {
          const haystack = `${categoryText} ${item.title.toLowerCase()} ${item.keywords?.toLowerCase() ?? ""}`;
          return haystack.includes(token);
        }),
    }));
    return { category, items, count: items.filter((entry) => entry.visible).length };
  });
  const totalMatches = visibleCategories.reduce((total, entry) => total + entry.count, 0);
  const highlightedCategory = searching
    ? (visibleCategories.find((entry) => entry.category.id === activeCategory && entry.count > 0)?.category.id ??
      visibleCategories.find((entry) => entry.count > 0)?.category.id)
    : activeCategory;

  const clearSearch = () => {
    setQuery("");
    focusSearch();
  };

  const selectCategory = (id: string) => {
    setActiveCategory(id);
    scrollToElement(`settings-section-${id}`);
  };

  const jumpToStatus = (targetId: string) => {
    const run = () => scrollToElement(`settings-item-${targetId}`);
    if (query) {
      setQuery("");
      window.requestAnimationFrame(() => window.requestAnimationFrame(run));
    } else {
      run();
    }
  };

  return (
    <div className="mx-auto flex min-h-0 w-full max-w-[112rem] flex-1 flex-col gap-4 md:gap-5">
      <PageHeader
        title={title}
        description={description}
        actions={
          <InputGroup className="w-60 max-w-full sm:w-72">
            <InputGroupAddon>
              <SearchIcon aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              id="settings-search"
              type="text"
              value={query}
              placeholder={t("Search settings")}
              aria-label={t("Search settings")}
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Escape" && query) {
                  event.preventDefault();
                  setQuery("");
                }
              }}
            />
            {query ? (
              <InputGroupAddon align="inline-end">
                <InputGroupButton size="icon-xs" aria-label={t("Clear search")} onClick={clearSearch}>
                  <XIcon aria-hidden="true" />
                </InputGroupButton>
              </InputGroupAddon>
            ) : null}
          </InputGroup>
        }
      />

      {statuses.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          {statuses.map((status) => (
            <button
              key={status.id}
              type="button"
              aria-label={`${status.label}: ${status.value}`}
              className="inline-flex items-center gap-1.5 rounded-full border border-border/70 bg-card/80 px-2.5 py-1 text-xs transition-colors hover:border-primary/40 hover:bg-muted/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              onClick={() => jumpToStatus(status.targetId)}
            >
              <span
                aria-hidden="true"
                className={cn(
                  "size-1.5 shrink-0 rounded-full",
                  status.active ? "bg-primary" : "bg-muted-foreground/40",
                )}
              />
              <span className="text-muted-foreground">{status.label}</span>
              <span className={cn("font-medium tabular-nums", !status.active && "text-muted-foreground")}>
                {status.value}
              </span>
            </button>
          ))}
        </div>
      ) : null}

      <div className="flex min-h-0 flex-1 flex-col gap-4 lg:flex-row lg:items-start lg:gap-6">
        <aside className="min-w-0 shrink-0 lg:sticky lg:top-4 lg:w-60">
          <div className="rounded-xl border bg-card/70 p-2">
            <div className="hidden px-2.5 pt-1 pb-1.5 font-medium text-[11px] text-muted-foreground uppercase tracking-wider lg:block">
              {t("Settings categories")}
            </div>
            <nav
              aria-label={t("Settings categories")}
              className="no-scrollbar flex gap-1 overflow-x-auto pb-0.5 lg:flex-col lg:overflow-visible lg:pb-0"
            >
              {visibleCategories.map(({ category, count }) => {
                const Icon = category.icon;
                const active = highlightedCategory === category.id;
                const unavailable = searching && count === 0;
                return (
                  <button
                    key={category.id}
                    type="button"
                    disabled={unavailable}
                    aria-current={active ? "location" : undefined}
                    className={cn(
                      "group flex shrink-0 items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 lg:w-full lg:min-w-0",
                      categoryButtonClass(active, unavailable),
                    )}
                    onClick={() => selectCategory(category.id)}
                  >
                    <Icon aria-hidden="true" className="size-4 shrink-0" />
                    <span className="min-w-0 flex-1 truncate font-medium">{category.title}</span>
                    <span
                      className={cn(
                        "rounded-full px-1.5 py-0.5 text-[11px] tabular-nums",
                        active ? "bg-primary-foreground/15 text-primary-foreground" : "bg-muted text-muted-foreground",
                      )}
                    >
                      {count}
                    </span>
                  </button>
                );
              })}
            </nav>
          </div>
        </aside>

        <div className="min-w-0 flex-1 space-y-6">
          {totalMatches === 0 ? (
            <div className="flex min-h-48 flex-col items-center justify-center gap-3 rounded-xl border border-dashed bg-muted/20 px-4 py-10 text-center">
              <SearchIcon aria-hidden="true" className="size-7 text-muted-foreground/60" />
              <div>
                <p className="font-medium text-sm">{t("No settings match your search.")}</p>
                <p className="mt-1 text-muted-foreground text-xs">{query.trim()}</p>
              </div>
              <Button variant="outline" size="sm" onClick={clearSearch}>
                {t("Clear search")}
              </Button>
            </div>
          ) : null}

          {visibleCategories.map(({ category, items, count }) => {
            const Icon = category.icon;
            return (
              <section
                key={category.id}
                id={`settings-section-${category.id}`}
                hidden={count === 0}
                className="scroll-mt-4 space-y-3"
              >
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <h2 className="flex items-center gap-2 font-semibold text-sm">
                      <Icon aria-hidden="true" className="size-4 text-muted-foreground" />
                      {category.title}
                    </h2>
                    <p className="mt-0.5 text-muted-foreground text-xs">{category.description}</p>
                  </div>
                  <Badge variant="outline" className="shrink-0 text-muted-foreground tabular-nums">
                    {count}
                  </Badge>
                </div>
                <div className="space-y-4">
                  {items.map(({ item, visible }) => (
                    <div key={item.id} id={`settings-item-${item.id}`} hidden={!visible} className="scroll-mt-4">
                      {item.content}
                    </div>
                  ))}
                </div>
              </section>
            );
          })}
        </div>
      </div>
    </div>
  );
}
