"use client";

import * as React from "react";

import {
  ChevronLeftIcon,
  ChevronRightIcon,
  FingerprintIcon,
  ListTreeIcon,
  PencilIcon,
  PlusIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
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
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { apiFetch } from "@/lib/api-fetch";
import type { WebFingerprintExpressionPackage, WebFingerprintExpressionRule, WebFingerprintRule } from "@/lib/types";

import { ScanResourcesTabs } from "../_components/scan-resources-tabs";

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

const emptyDraft: RuleDraft = {
  name: "",
  field: "title",
  match_type: "contains",
  pattern: "",
  technology: "",
  enabled: true,
  priority: "100",
};

export default function WebFingerprintsPage() {
  const [rules, setRules] = React.useState<RuleWithProvenance[]>([]);
  const [packages, setPackages] = React.useState<WebFingerprintExpressionPackage[]>([]);
  const [packOpen, setPackOpen] = React.useState(false);
  const [packQuery, setPackQuery] = React.useState("");
  const [packPage, setPackPage] = React.useState(1);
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
  const packPageSize = 50;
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
    if (!packOpen) return;
    let cancelled = false;
    const timer = window.setTimeout(() => {
      setPackLoading(true);
      void api
        .scanFingerprintExpressions(packQuery.trim(), packPage, packPageSize)
        .then((payload) => {
          if (cancelled) return;
          setPackRules(payload.rules ?? []);
          setPackTotal(payload.total ?? 0);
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
  }, [packOpen, packPage, packQuery]);

  const openPack = (query = "") => {
    setPackQuery(query);
    setPackPage(1);
    setPackOpen(true);
  };
  const packPages = Math.max(1, Math.ceil(packTotal / packPageSize));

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

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <PageHeader
        title={t("Web fingerprints")}
        description={t(
          "Rules enrich HTTP assets with product/technology labels during scan ingestion. They run on already-collected fields and need no image rebuild.",
        )}
        tabs={<ScanResourcesTabs active="fingerprints" />}
        actions={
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
        }
      />

      {bundledPack ? (
        <Card className="border-primary/30 bg-primary/[0.05]">
          <CardContent className="flex flex-wrap items-center gap-4 p-4">
            <div className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary">
              <FingerprintIcon className="size-6" />
            </div>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-semibold text-sm">{t("Bundled fingerprint pack")}</span>
                <Badge variant="secondary" className="font-mono text-[10px]">
                  {bundledPack.package}@{bundledPack.package_version}
                </Badge>
                <Badge className="tabular-nums">
                  {bundledPack.count.toLocaleString()} {t("rules")}
                </Badge>
                <Badge variant="outline" className="text-[10px]">
                  {bundledPack.license}
                </Badge>
              </div>
              <p className="mt-1 text-muted-foreground text-xs">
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
            <Button size="sm" onClick={() => openPack()}>
              <ListTreeIcon className="size-4" />
              {t("View rules")}
            </Button>
          </CardContent>
        </Card>
      ) : null}

      {importedPacks.length > 0 ? (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {importedPacks.map((pack) => (
            <Card key={`${pack.source}:${pack.package_version}`} className="border-primary/20 bg-primary/[0.03]">
              <CardContent className="flex items-center gap-3 p-3">
                <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                  <FingerprintIcon className="size-5" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-medium text-sm">{t("Bundled fingerprint pack")}</span>
                    <Badge variant="secondary" className="font-mono text-[10px]">
                      {pack.package}@{pack.package_version}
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
                <Button size="sm" variant="outline" onClick={() => openPack()}>
                  <ListTreeIcon className="size-4" />
                  {t("View rules")}
                </Button>
              </CardContent>
            </Card>
          ))}
        </div>
      ) : null}

      <Card className="min-h-0 flex-1 overflow-hidden">
        <CardContent className="flex h-full min-h-0 flex-col gap-3 p-4">
          <div className="flex flex-wrap items-center gap-2 text-muted-foreground text-xs">
            <Badge variant="secondary" className="h-6 px-2 tabular-nums">
              {filteredRules.length} / {rules.length} {t("rules")}
            </Badge>
            <span>{t("Fields: title, web server, technology, URL, favicon mmh3.")}</span>
            <div className="ml-auto flex items-center gap-2">
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder={t("Search")}
                className="h-8 w-56"
              />
              <NativeSelect
                value={sourceFilter}
                onChange={(event) => setSourceFilter(event.target.value)}
                className="h-8 w-44"
              >
                <NativeSelectOption value="">
                  {t("Source")}: {t("All")}
                </NativeSelectOption>
                {sources.map((source) => (
                  <NativeSelectOption key={source} value={source}>
                    {source}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
          </div>
          <div className="min-h-0 flex-1 overflow-auto rounded-lg border">
            <Table>
              <TableHeader className="sticky top-0 z-10 bg-background">
                <TableRow>
                  <TableHead className="w-16">{t("Enabled")}</TableHead>
                  <TableHead>{t("Name")}</TableHead>
                  <TableHead className="w-32">{t("Field")}</TableHead>
                  <TableHead className="w-28">{t("Match")}</TableHead>
                  <TableHead>{t("Pattern")}</TableHead>
                  <TableHead>{t("Technology")}</TableHead>
                  <TableHead className="w-40">{t("Source")}</TableHead>
                  <TableHead className="w-20 text-right">{t("Priority")}</TableHead>
                  <TableHead className="w-24 text-right">{t("Actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filteredRules.map((rule) => (
                  <TableRow key={rule.id}>
                    <TableCell>
                      <Badge variant={rule.enabled ? "default" : "secondary"} className="text-[10px]">
                        {rule.enabled ? t("on") : t("off")}
                      </Badge>
                    </TableCell>
                    <TableCell className="font-medium">{rule.name}</TableCell>
                    <TableCell className="font-mono text-xs">{rule.field}</TableCell>
                    <TableCell className="text-xs">{rule.match_type}</TableCell>
                    <TableCell className="max-w-[260px] truncate font-mono text-xs" title={rule.pattern}>
                      {rule.pattern}
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline" className="font-normal">
                        {rule.technology}
                      </Badge>
                    </TableCell>
                    <TableCell>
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
                    <TableCell className="text-right tabular-nums">{rule.priority}</TableCell>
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
                {!loading && rules.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={8} className="h-40 text-center text-muted-foreground">
                      <FingerprintIcon className="mx-auto mb-2 size-6 opacity-50" />
                      {t("No fingerprint rules yet.")}
                    </TableCell>
                  </TableRow>
                ) : null}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>

      <Dialog open={packOpen} onOpenChange={setPackOpen}>
        <DialogContent className="flex max-h-[85vh] flex-col sm:max-w-[min(1400px,95vw)]">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <FingerprintIcon className="size-5" />
              {t("Bundled fingerprint rules")}
            </DialogTitle>
            <DialogDescription>
              {t(
                "Read-only rules matched on title, response headers and an 8 KB body preview. Use search to inspect the pack.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={packQuery}
              onChange={(event) => {
                setPackQuery(event.target.value);
                setPackPage(1);
              }}
              placeholder={t("Search name, technology, category or company")}
              className="h-8 w-80"
            />
            <Badge variant="secondary" className="h-6 px-2 tabular-nums">
              {packTotal.toLocaleString()} {t("rules")}
            </Badge>
            {packLoading ? <span className="text-muted-foreground text-xs">{t("Loading…")}</span> : null}
          </div>
          <div className="min-h-0 flex-1 overflow-auto rounded-lg border">
            <Table className="table-fixed">
              <TableHeader className="sticky top-0 z-10 bg-background">
                <TableRow>
                  <TableHead className="w-12">#</TableHead>
                  <TableHead>{t("Name")}</TableHead>
                  <TableHead className="w-44">{t("Technology")}</TableHead>
                  <TableHead className="w-40">{t("Category")}</TableHead>
                  <TableHead className="w-52">{t("Company")}</TableHead>
                  <TableHead className="w-64">{t("Conditions")}</TableHead>
                  <TableHead className="w-48">{t("Source")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {packRules.map((rule) => (
                  <TableRow key={rule.id}>
                    <TableCell className="text-muted-foreground text-xs tabular-nums">{rule.id}</TableCell>
                    <TableCell className="overflow-hidden">
                      <div className="truncate font-medium text-sm" title={rule.name}>
                        {rule.name}
                      </div>
                      <div className="truncate font-mono text-[10px] text-muted-foreground" title={rule.fingerprint_id}>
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
                    <TableCell className="truncate text-xs" title={rule.company}>
                      {rule.company || "—"}
                    </TableCell>
                    <TableCell
                      className="truncate text-muted-foreground text-xs"
                      title={rule.summary?.replace("OR alternatives", t("OR alternatives"))}
                    >
                      {rule.summary ? rule.summary.replace("OR alternatives", t("OR alternatives")) : "—"}
                    </TableCell>
                    <TableCell>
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
          <DialogFooter className="flex-row items-center justify-between gap-2 sm:justify-between">
            <span className="text-muted-foreground text-xs">
              {t("Page {page} of {pages}", { page: packPage, pages: packPages })}
            </span>
            <div className="flex items-center gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={packLoading || packPage <= 1}
                onClick={() => setPackPage((value) => Math.max(1, value - 1))}
              >
                <ChevronLeftIcon className="size-4" />
                {t("Previous")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={packLoading || packPage >= packPages}
                onClick={() => setPackPage((value) => Math.min(packPages, value + 1))}
              >
                {t("Next")}
                <ChevronRightIcon className="size-4" />
              </Button>
            </div>
          </DialogFooter>
        </DialogContent>
      </Dialog>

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
                <NativeSelect
                  className="w-full"
                  value={draft.field}
                  onChange={(e) => setDraft({ ...draft, field: e.target.value as RuleDraft["field"] })}
                >
                  <NativeSelectOption value="title">title</NativeSelectOption>
                  <NativeSelectOption value="webserver">webserver</NativeSelectOption>
                  <NativeSelectOption value="technology">technology</NativeSelectOption>
                  <NativeSelectOption value="url">url</NativeSelectOption>
                  <NativeSelectOption value="favicon">favicon (mmh3)</NativeSelectOption>
                </NativeSelect>
              </div>
              <div className="grid gap-2">
                <Label>{t("Match")}</Label>
                <NativeSelect
                  className="w-full"
                  value={draft.match_type}
                  onChange={(e) => setDraft({ ...draft, match_type: e.target.value as RuleDraft["match_type"] })}
                >
                  <NativeSelectOption value="contains">contains</NativeSelectOption>
                  <NativeSelectOption value="equals">equals</NativeSelectOption>
                  <NativeSelectOption value="prefix">prefix</NativeSelectOption>
                  <NativeSelectOption value="regex">regex</NativeSelectOption>
                </NativeSelect>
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
