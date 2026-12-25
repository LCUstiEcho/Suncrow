"use client";

import * as React from "react";

import Link from "next/link";

import {
  ChevronRightIcon,
  FileCode2Icon,
  FileTextIcon,
  FingerprintIcon,
  FolderSearchIcon,
  Globe2Icon,
  LibraryBigIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import { TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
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
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import type { BuiltinScanContent, ScanContent, ScanContentKind } from "@/lib/types";

import { ScanResourcesTabs } from "../_components/scan-resources-tabs";
import { ScanTime } from "../_components/scan-shared";
import { WebFingerprintsView } from "../fingerprints/page";
import { ContentSourcesPanel } from "./_components/content-sources-panel";

const KIND_ICON = {
  wordlist: FileTextIcon,
  nuclei_template: FileCode2Icon,
} satisfies Record<ScanContentKind, typeof FileTextIcon>;

function builtinProfileLabel(item: BuiltinScanContent) {
  if (item.profile === "balanced") return t("Balanced");
  if (item.profile === "small") return t("Fast");
  return item.version;
}

type BuiltinGroup = {
  title: string;
  icon: React.ComponentType<{ className?: string }>;
  items: BuiltinScanContent[];
  href?: string;
};

function BuiltinGroupTile({ title, icon: Icon, items, href }: BuiltinGroup) {
  const total = items.reduce((sum, item) => sum + item.entries, 0);
  const summary = items.map((item) => `${builtinProfileLabel(item)} ${item.entries.toLocaleString()}`).join(" · ");
  const details = items
    .map(
      (item) =>
        `${item.name}: ${builtinProfileLabel(item)} · ${item.entries.toLocaleString()} · ${item.source} · ${item.license}`,
    )
    .join("\n");

  return (
    <div className="group flex min-w-0 items-center gap-2.5 rounded-lg border bg-muted/15 px-3 py-2.5" title={details}>
      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
        <Icon className="size-4" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <p className="truncate font-medium text-xs">{title}</p>
          <span className="ml-auto shrink-0 text-[11px] text-muted-foreground tabular-nums">
            {total.toLocaleString()}
          </span>
          {href ? (
            <Link
              href={href}
              className="shrink-0 text-muted-foreground transition-colors hover:text-primary"
              aria-label={t("Manage fingerprints")}
            >
              <ChevronRightIcon className="size-3.5" />
            </Link>
          ) : null}
        </div>
        <p className="mt-0.5 truncate text-[10px] text-muted-foreground">{summary}</p>
      </div>
    </div>
  );
}

function BuiltinCatalog({ groups }: { groups: BuiltinGroup[] }) {
  return (
    <Card className="border-border/70">
      <CardContent className="grid gap-2 p-2.5 sm:grid-cols-2 xl:grid-cols-4">
        {groups.map((group) => (
          <BuiltinGroupTile key={group.title} {...group} />
        ))}
      </CardContent>
    </Card>
  );
}

export default function ScanContentPage() {
  const [items, setItems] = React.useState<ScanContent[]>([]);
  const [builtin, setBuiltin] = React.useState<BuiltinScanContent[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [kindFilter, setKindFilter] = React.useState<"all" | ScanContentKind>("all");
  const [open, setOpen] = React.useState(false);
  const [kind, setKind] = React.useState<ScanContentKind>("wordlist");
  const [name, setName] = React.useState("");
  const [packageVersion, setPackageVersion] = React.useState("");
  const [file, setFile] = React.useState<File | null>(null);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<ScanContent | null>(null);
  const fileInput = React.useRef<HTMLInputElement>(null);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const [result, catalog] = await Promise.all([api.scanContent(), api.scanContentCatalog()]);
      setItems(result.content ?? []);
      setBuiltin(catalog.items ?? []);
    } catch (err) {
      toast.error(t("Failed to load scan content: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  const filtered = React.useMemo(
    () => (kindFilter === "all" ? items : items.filter((item) => item.kind === kindFilter)),
    [items, kindFilter],
  );
  const pagination = useClientPagination(filtered, kindFilter);
  const wordlists = items.filter((item) => item.kind === "wordlist").length;
  const templates = items.filter((item) => item.kind === "nuclei_template").length;
  const builtinDNS = builtin.filter((item) => item.kind === "wordlist" && item.engines?.includes("dnsx"));
  const builtinDirs = builtin.filter((item) => item.kind === "wordlist" && item.engines?.includes("ffuf"));
  const builtinTemplates = builtin.filter((item) => item.kind === "nuclei_template");
  const builtinFingerprints = builtin.filter((item) => item.kind === "web_fingerprint");

  const openCreate = () => {
    setKind("wordlist");
    setName("");
    setPackageVersion("");
    setFile(null);
    if (fileInput.current) fileInput.current.value = "";
    setOpen(true);
  };

  const chooseFile = (chosen: File | null) => {
    setFile(chosen);
    if (chosen && !name.trim()) {
      setName(chosen.name.replace(/\.[^.]+$/, ""));
    }
  };

  const upload = async () => {
    if (!name.trim()) {
      toast.error(t("Name is required"));
      return;
    }
    if (!file) {
      toast.error(t("Choose a file to upload"));
      return;
    }
    setSaving(true);
    try {
      const result = await api.scanUploadContent(kind, name.trim(), file, packageVersion);
      if (result.package) {
        const summary = t("Package imported: {created} created, {skipped} skipped, {failed} failed.", {
          created: result.package.created,
          skipped: result.package.skipped,
          failed: result.package.failed,
        });
        if (result.package.failed > 0) {
          toast.error(summary);
          if (result.package.errors?.length) toast.error(result.package.errors.slice(0, 3).join("\n"));
        } else {
          toast.success(summary);
        }
      } else {
        toast.success(t("Content uploaded"));
      }
      setOpen(false);
      await load();
    } catch (err) {
      toast.error(t("Failed to upload scan content: {error}", { error: (err as Error).message }));
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    if (!deleteTarget) return;
    try {
      await api.scanDeleteContent(deleteTarget.id);
      toast.success(t("Content deleted"));
      setDeleteTarget(null);
      await load();
    } catch (err) {
      toast.error(t("Failed to delete scan content: {error}", { error: (err as Error).message }));
    }
  };

  return (
    <div className="flex h-full min-h-0 flex-col gap-3 pb-1">
      <PageHeader
        className="shrink-0"
        title={t("Collection center")}
        description={t(
          "Upload wordlists and single-file nuclei templates once. Scan nodes download them on demand, so no image rebuild or shared volume is needed.",
        )}
        tabs={<ScanResourcesTabs active="content" />}
        actions={
          <div className="flex items-center gap-2">
            <RefreshButton onClick={() => void load()} />
            <Button size="sm" onClick={openCreate}>
              <UploadIcon className="size-4" />
              {t("Upload content")}
            </Button>
          </div>
        }
      />

      <div className="flex min-h-0 flex-1 flex-col gap-3">
        <BuiltinCatalog
          groups={[
            {
              title: t("Subdomain wordlists"),
              icon: Globe2Icon,
              items: builtinDNS,
            },
            {
              title: t("Directory wordlists"),
              icon: FolderSearchIcon,
              items: builtinDirs,
            },
            {
              title: t("Nuclei templates"),
              icon: FileCode2Icon,
              items: builtinTemplates,
            },
            {
              title: t("Web fingerprints"),
              icon: FingerprintIcon,
              items: builtinFingerprints,
              href: "#fingerprints",
            },
          ]}
        />

        <div className="grid min-h-0 flex-1 items-stretch gap-3 xl:grid-cols-[minmax(0,0.95fr)_minmax(0,1.2fr)]">
          <div className="flex min-h-0 min-w-0 flex-col gap-3">
            <ContentSourcesPanel onImported={load} />

            <Card className="@container/content flex min-h-0 flex-1 flex-col overflow-hidden">
              <CardContent className="flex min-h-0 flex-1 flex-col gap-3 p-3.5">
                <div className="flex flex-wrap items-end justify-between gap-2">
                  <div>
                    <p className="font-medium text-sm">{t("Custom content")}</p>
                    <p className="text-[11px] text-muted-foreground">
                      {t("Only files uploaded through this page appear in the custom library.")}
                    </p>
                  </div>
                  <Badge variant="outline">{t("Immutable versions")}</Badge>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex items-center gap-2">
                    <Select
                      value={kindFilter}
                      onValueChange={(value) => setKindFilter(value as "all" | ScanContentKind)}
                    >
                      <SelectTrigger size="sm" className="w-44" aria-label={t("Kind")}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent position="popper" align="start">
                        <SelectGroup>
                          <SelectItem value="all">
                            {t("All kinds")} ({items.length})
                          </SelectItem>
                          <SelectItem value="wordlist">
                            {t("Wordlists")} ({wordlists})
                          </SelectItem>
                          <SelectItem value="nuclei_template">
                            {t("Nuclei templates")} ({templates})
                          </SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <Badge variant="secondary" className="tabular-nums">
                      {filtered.length}
                    </Badge>
                  </div>
                  <p className="text-[11px] text-muted-foreground">
                    {t("Uploaded files are immutable. Upload a new name to change content.")}
                  </p>
                </div>

                <div className="min-h-0 flex-1 overflow-hidden rounded-lg border">
                  <Table containerClassName="scrollbar-soft h-full overflow-auto overscroll-contain">
                    <TableHeader className="sticky top-0 z-10 bg-card">
                      <TableRow>
                        <TableHead>{t("Name")}</TableHead>
                        <TableHead className="hidden w-36 @min-[520px]/content:table-cell">{t("Kind")}</TableHead>
                        <TableHead>{t("File")}</TableHead>
                        <TableHead className="w-24 text-right">{t("Size")}</TableHead>
                        <TableHead className="hidden w-40 @min-[640px]/content:table-cell">{t("SHA-256")}</TableHead>
                        <TableHead className="hidden w-36 @min-[760px]/content:table-cell">
                          {t("Uploaded by")}
                        </TableHead>
                        <TableHead className="hidden w-36 @min-[820px]/content:table-cell">{t("Created")}</TableHead>
                        <TableHead className="w-20 text-right">{t("Actions")}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {pagination.pageItems.map((item) => {
                        const Icon = KIND_ICON[item.kind];
                        return (
                          <TableRow key={item.id}>
                            <TableCell>
                              <span className="flex items-center gap-2 font-medium">
                                <Icon className="size-4 text-primary" />
                                {item.name}
                              </span>
                            </TableCell>
                            <TableCell className="hidden @min-[520px]/content:table-cell">
                              <Badge
                                variant={item.kind === "wordlist" ? "secondary" : "outline"}
                                className="font-normal"
                              >
                                {item.kind === "wordlist" ? t("Wordlist") : t("Nuclei template")}
                              </Badge>
                            </TableCell>
                            <TableCell className="max-w-[260px] truncate font-mono text-xs" title={item.filename}>
                              {item.filename}
                            </TableCell>
                            <TableCell className="text-right text-xs tabular-nums">
                              {formatBytes(item.size_bytes)}
                            </TableCell>
                            <TableCell
                              className="hidden font-mono text-[11px] text-muted-foreground @min-[640px]/content:table-cell"
                              title={item.sha256}
                            >
                              {item.sha256.slice(0, 16)}…
                            </TableCell>
                            <TableCell className="hidden truncate text-xs @min-[760px]/content:table-cell">
                              {item.created_by || "—"}
                            </TableCell>
                            <TableCell className="hidden text-xs @min-[820px]/content:table-cell">
                              <ScanTime value={item.created_at} />
                            </TableCell>
                            <TableCell className="text-right">
                              <Button
                                variant="ghost"
                                size="icon"
                                className="size-7 text-destructive"
                                onClick={() => setDeleteTarget(item)}
                              >
                                <Trash2Icon className="size-3.5" />
                              </Button>
                            </TableCell>
                          </TableRow>
                        );
                      })}
                      {!loading && filtered.length === 0 ? (
                        <TableRow>
                          <TableCell colSpan={8} className="h-44 text-center text-muted-foreground">
                            <LibraryBigIcon className="mx-auto mb-2 size-7 opacity-40" />
                            <p className="text-sm">{t("No content uploaded yet.")}</p>
                            <p className="mt-1 text-[11px]">
                              {t("Upload single files or ZIP packages. Built-in content is listed above.")}
                            </p>
                          </TableCell>
                        </TableRow>
                      ) : null}
                    </TableBody>
                  </Table>
                </div>
                <TablePagination
                  page={pagination.page}
                  pageSize={pagination.pageSize}
                  total={pagination.total}
                  pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
                  onPageChange={pagination.setPage}
                  onPageSizeChange={pagination.onPageSizeChange}
                />
              </CardContent>
            </Card>
          </div>

          <section
            id="fingerprints"
            className="flex min-h-0 scroll-mt-6 flex-col gap-3 overflow-hidden rounded-xl border bg-card/30 p-3.5"
          >
            <div className="flex items-start gap-3">
              <span className="mt-0.5 rounded-md bg-primary/10 p-2 text-primary">
                <FingerprintIcon className="size-4" />
              </span>
              <div>
                <p className="font-medium text-sm">{t("Web fingerprints")}</p>
                <p className="mt-0.5 text-muted-foreground text-xs">
                  {t("Read-only native and imported expression rules.")}
                </p>
              </div>
            </div>
            <WebFingerprintsView embedded />
          </section>
        </div>
      </div>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{t("Upload scan content")}</DialogTitle>
            <DialogDescription>
              {t(
                "Single files are limited to 2 MiB. ZIP packages allow up to 500 entries and are imported as immutable versions.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-3">
            <div className="grid gap-2">
              <Label>{t("Kind")}</Label>
              <Select value={kind} onValueChange={(value) => setKind(value as ScanContentKind)}>
                <SelectTrigger className="w-full" aria-label={t("Kind")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent position="popper" align="start">
                  <SelectGroup>
                    <SelectItem value="wordlist">{t("Wordlist")} (.txt / .lst)</SelectItem>
                    <SelectItem value="nuclei_template">{t("Nuclei template")} (.yaml / .yml)</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="scan-content-name">{t("Name")}</Label>
              <Input
                id="scan-content-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                placeholder={file?.name.toLowerCase().endsWith(".zip") ? t("Package name") : t("Production API paths")}
              />
            </div>
            {file?.name.toLowerCase().endsWith(".zip") ? (
              <div className="grid gap-2">
                <Label htmlFor="scan-content-package-version">{t("Package version")}</Label>
                <Input
                  id="scan-content-package-version"
                  value={packageVersion}
                  onChange={(event) => setPackageVersion(event.target.value)}
                  placeholder="2026.12"
                />
              </div>
            ) : null}
            <div className="grid gap-2">
              <Label htmlFor="scan-content-file">{t("File")}</Label>
              <Input
                id="scan-content-file"
                ref={fileInput}
                type="file"
                accept={
                  kind === "wordlist" ? ".txt,.lst,.wordlist,.zip,application/zip" : ".yaml,.yml,.zip,application/zip"
                }
                onChange={(event) => chooseFile(event.target.files?.[0] ?? null)}
                className="cursor-pointer file:mr-3 file:rounded-md file:border-0 file:bg-muted file:px-2 file:py-1 file:text-xs"
              />
              <p className="text-[11px] text-muted-foreground">
                {kind === "wordlist"
                  ? t("UTF-8 text, one entry per line. Blank lines and comments are removed before scanning.")
                  : t("Upload one YAML template or a ZIP containing multiple .yaml/.yml files.")}
              </p>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOpen(false)} disabled={saving}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void upload()} disabled={saving}>
              {saving ? t("Uploading…") : t("Upload")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!deleteTarget} onOpenChange={(value) => !value && setDeleteTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Delete scan content?")}</DialogTitle>
            <DialogDescription>
              {t('"{name}" will be removed permanently. Workflows that reference it must be updated first.', {
                name: deleteTarget?.name ?? "",
              })}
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
    </div>
  );
}
