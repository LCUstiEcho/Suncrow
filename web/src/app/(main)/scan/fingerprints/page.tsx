"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

import {
  DatabaseIcon,
  FingerprintIcon,
  ListTreeIcon,
  PencilIcon,
  PlusIcon,
  SearchIcon,
  ShieldCheckIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { RefreshButton } from "@/components/refresh-button";
import { DEFAULT_TABLE_PAGE_SIZE, TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { apiFetch } from "@/lib/api-fetch";
import type { WebFingerprintExpressionPackage, WebFingerprintExpressionRule, WebFingerprintRule } from "@/lib/types";

type RuleWithProvenance = WebFingerprintRule & {
  source?: string;
  source_url?: string;
  license?: string;
  package?: string;
  package_version?: string;
};

type RuleDraft = {
  name: string;
  field: WebFingerprintRule["field"];
  match_type: WebFingerprintRule["match_type"];
  pattern: string;
  technology: string;
  enabled: boolean;
  priority: string;
};

type ExpressionFacets = {
  categories: Array<{ value: string; count: number }>;
  companies: Array<{ value: string; count: number }>;
};

const emptyDraft: RuleDraft = {
  name: "",
  field: "title",
  match_type: "contains",
  pattern: "",
  technology: "",
  enabled: true,
  priority: "100",
};

const emptyFacets: ExpressionFacets = { categories: [], companies: [] };

export function WebFingerprintsView({ embedded = false }: { embedded?: boolean }) {
  const [rules, setRules] = React.useState<RuleWithProvenance[]>([]);
  const [packages, setPackages] = React.useState<WebFingerprintExpressionPackage[]>([]);
  const [view, setView] = React.useState<"custom" | "bundled">("custom");
  const [packQuery, setPackQuery] = React.useState("");
  const [packPage, setPackPage] = React.useState(1);
  const [packPageSize, setPackPageSize] = React.useState(DEFAULT_TABLE_PAGE_SIZE);
  const [packCategory, setPackCategory] = React.useState("");
  const [packCompany, setPackCompany] = React.useState("");
  const [packFacets, setPackFacets] = React.useState<ExpressionFacets>(emptyFacets);
  const [packRules, setPackRules] = React.useState<WebFingerprintExpressionRule[]>([]);
  const [packTotal, setPackTotal] = React.useState(0);
  const [packLoading, setPackLoading] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [query, setQuery] = React.useState("");
  const [sourceFilter, setSourceFilter] = React.useState("");
  const [open, setOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<RuleWithProvenance | null>(null);
  const [draft, setDraft] = React.useState<RuleDraft>(emptyDraft);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<RuleWithProvenance | null>(null);
  const [importOpen, setImportOpen] = React.useState(false);
  const [importing, setImporting] = React.useState(false);
  const [importFile, setImportFile] = React.useState<File | null>(null);
  const [importName, setImportName] = React.useState("");
  const [importVersion, setImportVersion] = React.useState("");
  const bundledPack = packages.find((pack) => pack.source === "scopesentry-bundled") ?? packages[0] ?? null;
  const importedPacks = bundledPack ? packages.filter((pack) => pack !== bundledPack) : packages;

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const r = await api.scanFingerprints();
      setRules(r.rules ?? []);
      setPackages(r.packages ?? []);
    } catch (err) {
      toast.error(t("Failed to load fingerprint rules: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  React.useEffect(() => {
    if (view !== "bundled") return;
    let cancelled = false;
    const timer = window.setTimeout(() => {
      setPackLoading(true);
      const params = new URLSearchParams({
        q: packQuery.trim(),
        page: String(packPage),
        page_size: String(packPageSize),
      });
      if (packCategory) params.set("category", packCategory);
      if (packCompany) params.set("company", packCompany);
      void apiFetch(`/scan/fingerprints/expressions?${params.toString()}`)
        .then(async (response) => {
          if (!response.ok) {
            const payload = (await response.json().catch(() => ({}))) as { error?: unknown };
            throw new Error(
              typeof payload.error === "string" ? payload.error : `${response.status} ${response.statusText}`,
            );
          }
          return (await response.json()) as {
            rules?: WebFingerprintExpressionRule[];
            total?: number;
            facets?: ExpressionFacets;
          };
        })
        .then((payload) => {
          if (cancelled) return;
          setPackRules(payload.rules ?? []);
          setPackTotal(payload.total ?? 0);
          setPackFacets(payload.facets ?? emptyFacets);
        })
        .catch((err) => {
          if (!cancelled) {
            toast.error(t("Failed to load bundled fingerprint rules: {error}", { error: (err as Error).message }));
          }
        })
        .finally(() => {
          if (!cancelled) setPackLoading(false);
        });
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [view, packCategory, packCompany, packPage, packPageSize, packQuery]);

  const openPack = (query = "") => {
    setPackQuery(query);
    setPackPage(1);
    setView("bundled");
    window.requestAnimationFrame(() => {
      document.getElementById("fingerprint-rule-browser")?.scrollIntoView({ behavior: "smooth", block: "start" });
    });
  };
  const hasPackFilters = Boolean(packQuery.trim() || packCategory || packCompany);
  const clearPackFilters = () => {
    setPackQuery("");
    setPackCategory("");
    setPackCompany("");
    setPackPage(1);
  };

  const openCreate = () => {
    setEditing(null);
    setDraft(emptyDraft);
    setOpen(true);
  };

  const openEdit = (rule: RuleWithProvenance) => {
    setEditing(rule);
    setDraft({
      name: rule.name,
      field: rule.field,
      match_type: rule.match_type,
      pattern: rule.pattern,
      technology: rule.technology,
      enabled: rule.enabled,
      priority: String(rule.priority),
    });
    setOpen(true);
  };

  const sources = React.useMemo(
    () => Array.from(new Set(rules.map((rule) => rule.source).filter((value): value is string => Boolean(value)))),
    [rules],
  );
  const filteredRules = React.useMemo(() => {
    const needle = query.trim().toLowerCase();
    return rules.filter((rule) => {
      if (sourceFilter && rule.source !== sourceFilter) return false;
      if (!needle) return true;
      return [rule.name, rule.pattern, rule.technology, rule.source, rule.package]
        .filter(Boolean)
        .some((value) => String(value).toLowerCase().includes(needle));
    });
  }, [rules, query, sourceFilter]);
  const customPagination = useClientPagination(filteredRules, `${query}\u0000${sourceFilter}`);

  const localizeSummary = React.useCallback(
    (summary: string) =>
      summary
        .replaceAll("header contains", t("header contains"))
        .replaceAll("title contains", t("title contains"))
        .replaceAll("body contains", t("body contains"))
        .replaceAll("header not_contains", t("header not_contains"))
        .replaceAll("title not_contains", t("title not_contains"))
        .replaceAll("body not_contains", t("body not_contains"))
        .replaceAll("OR alternatives", t("OR alternatives")),
    [],
  );

  const save = async () => {
    if (!draft.name.trim() || !draft.pattern.trim() || !draft.technology.trim()) {
      toast.error(t("Name, pattern and technology are required"));
      return;
    }
    setSaving(true);
    try {
      const body = {
        name: draft.name.trim(),
        field: draft.field,
        match_type: draft.match_type,
        pattern: draft.pattern.trim(),
        technology: draft.technology.trim(),
        enabled: draft.enabled,
        priority: Number(draft.priority) || 100,
      };
      if (editing) {
        await api.scanUpdateFingerprint(editing.id, body);
        toast.success(t("Fingerprint rule updated"));
      } else {
        await api.scanCreateFingerprint(body);
        toast.success(t("Fingerprint rule created"));
      }
      setOpen(false);
      await load();
    } catch (err) {
      toast.error(t("Failed to save fingerprint rule: {error}", { error: (err as Error).message }));
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    if (!deleteTarget) return;
    try {
      await api.scanDeleteFingerprint(deleteTarget.id);
      toast.success(t("Fingerprint rule deleted"));
      setDeleteTarget(null);
      await load();
    } catch (err) {
      toast.error(t("Failed to delete fingerprint rule: {error}", { error: (err as Error).message }));
    }
  };

  const submitImport = async () => {
    if (!importFile) {
      toast.error(`${t("File")} · ${t("Required")}`);
      return;
    }
    setImporting(true);
    try {
      const form = new FormData();
      form.append("kind", "web_fingerprint");
      form.append("file", importFile);
      if (importName.trim()) form.append("package_name", importName.trim());
      if (importVersion.trim()) form.append("package_version", importVersion.trim());
      const res = await apiFetch("/scan/content", { method: "POST", body: form });
      if (!res.ok) {
        const payload = (await res.json().catch(() => ({}))) as { error?: unknown };
        throw new Error(typeof payload.error === "string" ? payload.error : `${res.status} ${res.statusText}`);
      }
      const payload = (await res.json()) as {
        package?: { created?: number; skipped?: number; failed?: number };
      };
      const summary = payload.package ?? {};
      toast.success(
        `${t("Imported")} ${summary.created ?? 0} · ${t("Skipped")} ${summary.skipped ?? 0} · ${t("Failed")} ${summary.failed ?? 0}`,
      );
      setImportOpen(false);
      setImportFile(null);
      setImportName("");
      setImportVersion("");
      await load();
    } catch (err) {
      toast.error(`${t("Failed")}: ${(err as Error).message}`);
    } finally {
      setImporting(false);
    }
  };

  const actions = (
    <div className="flex items-center gap-2">
      <RefreshButton onClick={() => void load()} />
      <Button size="sm" variant="outline" onClick={() => setImportOpen(true)}>
        <UploadIcon className="size-4" />
        {t("Import")}
      </Button>
      <Button size="sm" onClick={openCreate}>
        <PlusIcon className="size-4" />
        {t("New rule")}
      </Button>
    </div>
  );

  return (
    <div
      className={`@container/fp ${embedded ? "flex min-h-0 flex-1 flex-col gap-3" : "flex h-full min-h-0 flex-col gap-3"}`}
    >
      <div
        className={
          embedded
            ? "flex flex-wrap items-center justify-end gap-2"
            : "flex flex-wrap items-center justify-between gap-2"
        }
      >
        {!embedded ? (
          <p className="text-muted-foreground text-xs">
            {t("Rules enrich HTTP assets with product/technology labels during scan ingestion.")}
          </p>
        ) : null}
        {actions}
      </div>

      {!embedded && bundledPack ? (
        <Card className="relative overflow-hidden border-primary/25 bg-primary/[0.045]">
          <div className="pointer-events-none absolute inset-y-0 right-0 w-1/2 bg-gradient-to-l from-primary/10 via-primary/[0.03] to-transparent" />
          <CardContent className="relative flex flex-col gap-4 p-4 lg:flex-row lg:items-center">
            <div className="flex min-w-0 flex-1 items-start gap-3">
              <div className="flex size-12 shrink-0 items-center justify-center rounded-2xl border border-primary/20 bg-primary/10 text-primary shadow-sm">
                <FingerprintIcon className="size-6" />
              </div>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-semibold text-sm">{t("Bundled fingerprint pack")}</span>
                  <span className="flex items-center gap-1.5 text-[11px] text-emerald-600 dark:text-emerald-400">
                    <span className="size-1.5 rounded-full bg-emerald-500" />
                    {t("Automatic")}
                  </span>
                  <Badge variant="outline" className="gap-1 text-[10px]">
                    <ShieldCheckIcon className="size-3" />
                    {bundledPack.license}
                  </Badge>
                  <Badge
                    variant="secondary"
                    className="max-w-[300px] truncate font-mono text-[10px]"
                    title={`${bundledPack.package}@${bundledPack.package_version}`}
                  >
                    {bundledPack.package}@{bundledPack.package_version}
                  </Badge>
                </div>
                <p className="mt-1.5 max-w-4xl text-muted-foreground text-xs">
                  {t(
                    "Loaded automatically during scan ingestion and matched against title, headers and a bounded body preview.",
                  )}{" "}
                  {bundledPack.source_url ? (
                    <a
                      href={bundledPack.source_url}
                      target="_blank"
                      rel="noreferrer"
                      className="underline underline-offset-2 hover:text-foreground"
                    >
                      {t("Source")}
                    </a>
                  ) : null}
                </p>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-4 lg:border-l lg:pl-5">
              <div>
                <div className="font-semibold text-2xl tabular-nums leading-none">
                  {bundledPack.count.toLocaleString()}
                </div>
                <div className="mt-1 text-[11px] text-muted-foreground">
                  {t("rules")} · {t("Read-only")}
                </div>
              </div>
              <Button size="sm" onClick={() => openPack()}>
                <ListTreeIcon className="size-4" />
                {t("View rules")}
              </Button>
            </div>
          </CardContent>
        </Card>
      ) : null}

      {!embedded && importedPacks.length > 0 ? (
        <div className="grid gap-2 md:grid-cols-2 xl:grid-cols-3">
          {importedPacks.map((pack) => (
            <Card key={`${pack.source}:${pack.package_version}`} className="border-border/70">
              <CardContent className="flex items-center gap-3 p-3">
                <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                  <DatabaseIcon className="size-4" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-medium text-sm">{pack.package}</span>
                    <Badge variant="secondary" className="font-mono text-[10px]">
                      {pack.package_version}
                    </Badge>
                  </div>
                  <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-muted-foreground text-xs">
                    <span className="font-medium text-foreground tabular-nums">
                      {pack.count.toLocaleString()} {t("rules")}
                    </span>
                    <span>{pack.license}</span>
                    {pack.source_url ? (
                      <a
                        href={pack.source_url}
                        target="_blank"
                        rel="noreferrer"
                        className="underline-offset-2 hover:text-foreground hover:underline"
                      >
                        {t("Source")}
                      </a>
                    ) : null}
                  </div>
                </div>
              </CardContent>
            </Card>
          ))}
        </div>
      ) : null}

      <Card id="fingerprint-rule-browser" className="min-h-0 flex-1 scroll-mt-4 overflow-hidden">
        <CardContent
          className={embedded ? "flex h-full min-h-0 flex-col gap-3 p-3" : "flex h-full min-h-0 flex-col gap-3 p-4"}
        >
          <div className="flex flex-wrap items-center gap-3">
            <Tabs value={view} onValueChange={(value) => setView(value as "custom" | "bundled")}>
              <TabsList className="h-9">
                <TabsTrigger value="custom" className="gap-2 px-3">
                  <PencilIcon className="size-3.5" />
                  {t("Custom rules")}
                  <Badge variant="secondary" className="h-5 px-1.5 text-[10px] tabular-nums">
                    {rules.length}
                  </Badge>
                </TabsTrigger>
                <TabsTrigger value="bundled" className="gap-2 px-3">
                  <DatabaseIcon className="size-3.5" />
                  {t("Bundled pack")}
                  <Badge variant="secondary" className="h-5 px-1.5 text-[10px] tabular-nums">
                    {(bundledPack?.count ?? packTotal).toLocaleString()}
                  </Badge>
                </TabsTrigger>
              </TabsList>
            </Tabs>
            <span className="text-muted-foreground text-xs">
              {view === "custom"
                ? t("Fields: title, web server, technology, URL, favicon mmh3.")
                : t("Read-only pack matched on title, headers and a bounded body preview.")}
            </span>
          </div>

          {view === "custom" ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <div className="flex items-center gap-2 text-muted-foreground text-xs">
                  <Badge variant="secondary" className="h-6 px-2 tabular-nums">
                    {filteredRules.length} / {rules.length} {t("rules")}
                  </Badge>
                  {query || sourceFilter ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      className="h-7 px-2 text-xs"
                      onClick={() => {
                        setQuery("");
                        setSourceFilter("");
                      }}
                    >
                      {t("Clear filters")}
                    </Button>
                  ) : null}
                </div>
                <div className="ml-auto flex flex-wrap items-center gap-2">
                  <div className="relative">
                    <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                    <Input
                      value={query}
                      onChange={(event) => setQuery(event.target.value)}
                      placeholder={t("Search")}
                      className="h-8 w-60 pl-8"
                    />
                  </div>
                  <Select
                    value={sourceFilter || "all"}
                    onValueChange={(value) => setSourceFilter(value === "all" ? "" : value)}
                  >
                    <SelectTrigger className="h-8 w-40 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent position="popper">
                      <SelectGroup>
                        <SelectItem value="all">
                          {t("Source")}: {t("All")}
                        </SelectItem>
                        {sources.map((source) => (
                          <SelectItem key={source} value={source}>
                            {source}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
              </div>
              <div className="scrollbar-soft min-h-0 flex-1 overflow-auto rounded-lg border">
                <Table containerClassName="overflow-visible">
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead className="w-16">{t("Enabled")}</TableHead>
                      <TableHead>{t("Name")}</TableHead>
                      <TableHead className="hidden w-32 @min-[620px]/fp:table-cell">{t("Field")}</TableHead>
                      <TableHead className="hidden w-28 @min-[620px]/fp:table-cell">{t("Match")}</TableHead>
                      <TableHead>{t("Pattern")}</TableHead>
                      <TableHead className="hidden @min-[900px]/fp:table-cell">{t("Technology")}</TableHead>
                      <TableHead className="hidden w-40 @min-[900px]/fp:table-cell">{t("Source")}</TableHead>
                      <TableHead className="hidden w-20 text-right @min-[900px]/fp:table-cell">
                        {t("Priority")}
                      </TableHead>
                      <TableHead className="w-24 text-right">{t("Actions")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {customPagination.pageItems.map((rule) => (
                      <TableRow key={rule.id} className="hover:bg-muted/30">
                        <TableCell>
                          <Badge variant={rule.enabled ? "default" : "secondary"} className="text-[10px]">
                            {rule.enabled ? t("on") : t("off")}
                          </Badge>
                        </TableCell>
                        <TableCell className="font-medium">{rule.name}</TableCell>
                        <TableCell className="hidden font-mono text-xs @min-[620px]/fp:table-cell">
                          {rule.field}
                        </TableCell>
                        <TableCell className="hidden text-xs @min-[620px]/fp:table-cell">{rule.match_type}</TableCell>
                        <TableCell className="max-w-[260px] truncate font-mono text-xs" title={rule.pattern}>
                          {rule.pattern}
                        </TableCell>
                        <TableCell className="hidden @min-[900px]/fp:table-cell">
                          <Badge variant="outline" className="font-normal">
                            {rule.technology}
                          </Badge>
                        </TableCell>
                        <TableCell className="hidden @min-[900px]/fp:table-cell">
                          <div className="flex flex-col gap-0.5">
                            <Badge
                              variant={rule.source === "suncrow-builtin" ? "secondary" : "outline"}
                              className="w-fit max-w-[150px] truncate font-normal text-[10px]"
                              title={[rule.source_url, rule.license].filter(Boolean).join(" · ")}
                            >
                              {rule.package ? `${rule.package}@${rule.package_version ?? ""}` : rule.source || "manual"}
                            </Badge>
                            {rule.license ? (
                              <span className="text-[10px] text-muted-foreground">{rule.license}</span>
                            ) : null}
                          </div>
                        </TableCell>
                        <TableCell className="hidden text-right tabular-nums @min-[900px]/fp:table-cell">
                          {rule.priority}
                        </TableCell>
                        <TableCell className="text-right">
                          <div className="flex justify-end gap-1">
                            <Button variant="ghost" size="icon" className="size-7" onClick={() => openEdit(rule)}>
                              <PencilIcon className="size-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="size-7 text-destructive"
                              onClick={() => setDeleteTarget(rule)}
                            >
                              <Trash2Icon className="size-3.5" />
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    ))}
                    {!loading && filteredRules.length === 0 ? (
                      <TableRow>
                        <TableCell colSpan={9} className="h-40 text-center text-muted-foreground">
                          <FingerprintIcon className="mx-auto mb-2 size-6 opacity-50" />
                          {rules.length === 0
                            ? t("No fingerprint rules yet.")
                            : t("No rules match the current filters")}
                        </TableCell>
                      </TableRow>
                    ) : null}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={customPagination.page}
                pageSize={customPagination.pageSize}
                total={customPagination.total}
                pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                onPageChange={customPagination.setPage}
                onPageSizeChange={customPagination.onPageSizeChange}
              />
            </>
          ) : (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant="secondary" className="h-6 px-2 tabular-nums">
                  {packTotal.toLocaleString()} {t("rules")}
                </Badge>
                <Badge variant="outline" className="h-6 gap-1 px-2 text-[10px]">
                  <ShieldCheckIcon className="size-3" />
                  {t("Read-only")}
                </Badge>
                {packLoading ? <span className="text-muted-foreground text-xs">{t("Loading…")}</span> : null}
                <div className="ml-auto flex flex-wrap items-center gap-2">
                  <div className="relative">
                    <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                    <Input
                      value={packQuery}
                      onChange={(event) => {
                        setPackQuery(event.target.value);
                        setPackPage(1);
                      }}
                      placeholder={t("Search name, technology, category or company")}
                      className="h-8 w-72 pl-8"
                    />
                  </div>
                  <Select
                    value={packCategory || "all"}
                    onValueChange={(value) => {
                      setPackCategory(value === "all" ? "" : value);
                      setPackPage(1);
                    }}
                  >
                    <SelectTrigger className="h-8 w-44 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent position="popper">
                      <SelectGroup>
                        <SelectItem value="all">{t("All categories")}</SelectItem>
                        {packFacets.categories.map((facet) => (
                          <SelectItem key={facet.value} value={facet.value}>
                            {facet.value} ({facet.count.toLocaleString()})
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  <Select
                    value={packCompany || "all"}
                    onValueChange={(value) => {
                      setPackCompany(value === "all" ? "" : value);
                      setPackPage(1);
                    }}
                  >
                    <SelectTrigger className="h-8 w-48 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent position="popper">
                      <SelectGroup>
                        <SelectItem value="all">{t("All companies")}</SelectItem>
                        {packFacets.companies.map((facet) => (
                          <SelectItem key={facet.value} value={facet.value}>
                            {facet.value} ({facet.count.toLocaleString()})
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  {hasPackFilters ? (
                    <Button size="sm" variant="ghost" className="h-8 px-2 text-xs" onClick={clearPackFilters}>
                      {t("Clear filters")}
                    </Button>
                  ) : null}
                </div>
              </div>
              <div className="scrollbar-soft min-h-0 flex-1 overflow-auto rounded-lg border">
                <Table className="table-fixed" containerClassName="overflow-visible">
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead className="w-12">#</TableHead>
                      <TableHead>{t("Name")}</TableHead>
                      <TableHead className="w-44">{t("Technology")}</TableHead>
                      <TableHead className="w-40">{t("Category")}</TableHead>
                      <TableHead className="hidden w-52 @min-[780px]/fp:table-cell">{t("Company")}</TableHead>
                      <TableHead className="hidden w-64 @min-[1100px]/fp:table-cell">{t("Conditions")}</TableHead>
                      <TableHead className="hidden w-48 @min-[1200px]/fp:table-cell">{t("Source")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {packRules.map((rule) => (
                      <TableRow key={rule.id} className="hover:bg-muted/30">
                        <TableCell className="text-muted-foreground text-xs tabular-nums">{rule.id}</TableCell>
                        <TableCell className="overflow-hidden">
                          <div className="truncate font-medium text-sm" title={rule.name}>
                            {rule.name}
                          </div>
                          <div
                            className="truncate font-mono text-[10px] text-muted-foreground"
                            title={rule.fingerprint_id}
                          >
                            {rule.fingerprint_id}
                          </div>
                        </TableCell>
                        <TableCell className="truncate text-xs" title={rule.technology}>
                          {rule.technology}
                        </TableCell>
                        <TableCell className="truncate">
                          <Badge variant="outline" className="max-w-[160px] truncate font-normal text-[10px]">
                            {rule.category || rule.parent_category || "—"}
                          </Badge>
                        </TableCell>
                        <TableCell className="hidden truncate text-xs @min-[780px]/fp:table-cell" title={rule.company}>
                          {rule.company || "—"}
                        </TableCell>
                        <TableCell
                          className="hidden truncate text-muted-foreground text-xs @min-[1100px]/fp:table-cell"
                          title={rule.summary ? localizeSummary(rule.summary) : undefined}
                        >
                          {rule.summary ? localizeSummary(rule.summary) : "—"}
                        </TableCell>
                        <TableCell className="hidden @min-[1200px]/fp:table-cell">
                          <div className="flex flex-col gap-0.5" title={`${rule.source} · ${rule.license}`}>
                            <span className="font-medium text-xs">{rule.source}</span>
                            <span className="font-mono text-[10px] text-muted-foreground">{rule.package_version}</span>
                          </div>
                        </TableCell>
                      </TableRow>
                    ))}
                    {!packLoading && packRules.length === 0 ? (
                      <TableRow>
                        <TableCell colSpan={7} className="h-40 text-center text-muted-foreground">
                          <FingerprintIcon className="mx-auto mb-2 size-6 opacity-50" />
                          {t("No bundled fingerprint rules match this search.")}
                        </TableCell>
                      </TableRow>
                    ) : null}
                  </TableBody>
                </Table>
              </div>
              <TablePagination
                page={packPage}
                pageSize={packPageSize}
                total={packTotal}
                pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                onPageChange={setPackPage}
                onPageSizeChange={(nextSize) => {
                  setPackPageSize(nextSize);
                  setPackPage(1);
                }}
              />
            </>
          )}
        </CardContent>
      </Card>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{editing ? t("Edit fingerprint rule") : t("New fingerprint rule")}</DialogTitle>
            <DialogDescription>
              {t("Rules are evaluated case-insensitively. Regex rules use Go/RE2 syntax.")}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-3">
            <div className="grid gap-2">
              <Label htmlFor="fp-name">{t("Name")}</Label>
              <Input
                id="fp-name"
                value={draft.name}
                onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                placeholder={t("Grafana login page")}
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-2">
                <Label>{t("Field")}</Label>
                <Select
                  value={draft.field}
                  onValueChange={(value) => setDraft({ ...draft, field: value as RuleDraft["field"] })}
                >
                  <SelectTrigger className="h-8 w-full text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper">
                    <SelectGroup>
                      <SelectItem value="title">title</SelectItem>
                      <SelectItem value="webserver">webserver</SelectItem>
                      <SelectItem value="technology">technology</SelectItem>
                      <SelectItem value="url">url</SelectItem>
                      <SelectItem value="favicon">favicon (mmh3)</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
              <div className="grid gap-2">
                <Label>{t("Match")}</Label>
                <Select
                  value={draft.match_type}
                  onValueChange={(value) => setDraft({ ...draft, match_type: value as RuleDraft["match_type"] })}
                >
                  <SelectTrigger className="h-8 w-full text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper">
                    <SelectGroup>
                      <SelectItem value="contains">contains</SelectItem>
                      <SelectItem value="equals">equals</SelectItem>
                      <SelectItem value="prefix">prefix</SelectItem>
                      <SelectItem value="regex">regex</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="fp-pattern">{t("Pattern")}</Label>
              <Input
                id="fp-pattern"
                value={draft.pattern}
                onChange={(e) => setDraft({ ...draft, pattern: e.target.value })}
                className="font-mono text-xs"
                placeholder="grafana"
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-2">
                <Label htmlFor="fp-tech">{t("Technology")}</Label>
                <Input
                  id="fp-tech"
                  value={draft.technology}
                  onChange={(e) => setDraft({ ...draft, technology: e.target.value })}
                  placeholder="Grafana"
                />
              </div>
              <div className="grid gap-2">
                <Label htmlFor="fp-priority">{t("Priority")}</Label>
                <Input
                  id="fp-priority"
                  type="number"
                  value={draft.priority}
                  onChange={(e) => setDraft({ ...draft, priority: e.target.value })}
                />
              </div>
            </div>
            <label htmlFor="fp-enabled" className="flex items-center gap-2 text-sm">
              <Checkbox
                id="fp-enabled"
                checked={draft.enabled}
                onCheckedChange={(v) => setDraft({ ...draft, enabled: v === true })}
              />
              {t("Enabled")}
            </label>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOpen(false)} disabled={saving}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void save()} disabled={saving}>
              {saving ? t("Saving…") : t("Save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!deleteTarget} onOpenChange={(v) => !v && setDeleteTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Delete fingerprint rule?")}</DialogTitle>
            <DialogDescription>
              {t('"{name}" will stop enriching future scan results.', { name: deleteTarget?.name ?? "" })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteTarget(null)}>
              {t("Cancel")}
            </Button>
            <Button variant="destructive" onClick={() => void remove()}>
              {t("Delete")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={importOpen} onOpenChange={setImportOpen}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{t("Import")}</DialogTitle>
            <DialogDescription>{t("Upload")} JSON / ZIP</DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-2">
            <div className="space-y-2">
              <Label htmlFor="fingerprint-package-file">{t("File")}</Label>
              <Input
                id="fingerprint-package-file"
                type="file"
                accept=".json,.zip,application/json,application/zip"
                onChange={(event) => setImportFile(event.target.files?.[0] ?? null)}
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-2">
                <Label htmlFor="fingerprint-package-name">{t("Name")}</Label>
                <Input
                  id="fingerprint-package-name"
                  value={importName}
                  onChange={(event) => setImportName(event.target.value)}
                  placeholder="fingerprint-hub"
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="fingerprint-package-version">{t("Version")}</Label>
                <Input
                  id="fingerprint-package-version"
                  value={importVersion}
                  onChange={(event) => setImportVersion(event.target.value)}
                  placeholder="2024.1"
                />
              </div>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setImportOpen(false)} disabled={importing}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitImport()} disabled={importing || !importFile}>
              {importing ? `${t("Import")}…` : t("Import")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export default function WebFingerprintsPage() {
  const router = useRouter();
  React.useEffect(() => {
    router.replace("/scan/content#fingerprints");
  }, [router]);
  return null;
}
