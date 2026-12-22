"use client";

import * as React from "react";

import {
  KeyRoundIcon,
  PackageIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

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
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useClientPagination } from "@/hooks/use-client-pagination";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import type { ScanContentSource, ScanContentSourceEntry } from "@/lib/types";

import { ScanTime } from "../../_components/scan-shared";

type SourceForm = {
  name: string;
  index_url: string;
  public_key: string;
  allow_http: boolean;
  enabled: boolean;
};

const EMPTY_FORM: SourceForm = {
  name: "",
  index_url: "",
  public_key: "",
  allow_http: false,
  enabled: true,
};

export function ContentSourcesPanel({ onImported }: { onImported: () => void | Promise<void> }) {
  const [sources, setSources] = React.useState<ScanContentSource[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<ScanContentSource | null>(null);
  const [form, setForm] = React.useState<SourceForm>(EMPTY_FORM);
  const [saving, setSaving] = React.useState(false);
  const [syncingID, setSyncingID] = React.useState<number | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<ScanContentSource | null>(null);
  const [entriesTarget, setEntriesTarget] = React.useState<ScanContentSource | null>(null);
  const [entries, setEntries] = React.useState<ScanContentSourceEntry[]>([]);
  const [entriesLoading, setEntriesLoading] = React.useState(false);
  const entriesPagination = useClientPagination(entries, entriesTarget ? String(entriesTarget.id) : "");

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const result = await api.scanContentSources();
      setSources(result.sources ?? []);
    } catch (err) {
      toast.error(t("Failed to load content sources: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  const openCreate = () => {
    setEditing(null);
    setForm(EMPTY_FORM);
    setDialogOpen(true);
  };

  const openEdit = (source: ScanContentSource) => {
    setEditing(source);
    setForm({
      name: source.name,
      index_url: source.index_url,
      public_key: source.public_key,
      allow_http: source.allow_http,
      enabled: source.enabled,
    });
    setDialogOpen(true);
  };

  const save = async () => {
    if (!form.name.trim() || !form.index_url.trim() || !form.public_key.trim()) {
      toast.error(t("Name, index URL and public key are required."));
      return;
    }
    setSaving(true);
    try {
      if (editing) {
        await api.scanUpdateContentSource(editing.id, form);
        toast.success(t("Content source updated."));
      } else {
        await api.scanCreateContentSource(form);
        toast.success(t("Content source added."));
      }
      setDialogOpen(false);
      await load();
    } catch (err) {
      toast.error(t("Failed to save content source: {error}", { error: (err as Error).message }));
    } finally {
      setSaving(false);
    }
  };

  const sync = async (source: ScanContentSource) => {
    setSyncingID(source.id);
    try {
      const result = await api.scanSyncContentSource(source.id);
      const summary = t("Source synced: {imported} imported, {skipped} skipped, {failed} failed.", {
        imported: result.summary.imported,
        skipped: result.summary.skipped,
        failed: result.summary.failed,
      });
      if (result.summary.failed > 0) {
        toast.error(summary);
        if (result.errors?.length) toast.error(result.errors.slice(0, 3).join("\n"));
      } else {
        toast.success(summary);
      }
      await Promise.all([load(), onImported()]);
    } catch (err) {
      toast.error(t("Failed to sync content source: {error}", { error: (err as Error).message }));
      await load();
    } finally {
      setSyncingID(null);
    }
  };

  const remove = async () => {
    if (!deleteTarget) return;
    try {
      await api.scanDeleteContentSource(deleteTarget.id);
      toast.success(t("Content source deleted. Imported content remains available."));
      setDeleteTarget(null);
      await load();
    } catch (err) {
      toast.error(t("Failed to delete content source: {error}", { error: (err as Error).message }));
    }
  };

  const openEntries = async (source: ScanContentSource) => {
    setEntriesTarget(source);
    setEntries([]);
    setEntriesLoading(true);
    try {
      const result = await api.scanContentSourceEntries(source.id);
      setEntries(result.entries ?? []);
    } catch (err) {
      toast.error(t("Failed to load source packages: {error}", { error: (err as Error).message }));
    } finally {
      setEntriesLoading(false);
    }
  };

  const statusLabel = (entry: ScanContentSourceEntry) => {
    switch (entry.status) {
      case "imported":
        return t("Imported");
      case "skipped":
        return t("Skipped");
      default:
        return t("Failed");
    }
  };

  const statusVariant = (entry: ScanContentSourceEntry): "secondary" | "destructive" | "outline" => {
    switch (entry.status) {
      case "imported":
        return "secondary";
      case "failed":
        return "destructive";
      default:
        return "outline";
    }
  };

  let entriesBody: React.ReactNode;
  if (entriesLoading) {
    entriesBody = <p className="px-4 py-8 text-center text-muted-foreground text-xs">{t("Loading…")}</p>;
  } else if (entries.length === 0) {
    entriesBody = (
      <p className="px-4 py-8 text-center text-muted-foreground text-xs">
        {t("No packages recorded yet. Sync this source to populate the list.")}
      </p>
    );
  } else {
    entriesBody = (
      <table className="w-full text-left text-xs">
        <thead className="sticky top-0 z-10 bg-card">
          <tr className="text-[10px] text-muted-foreground uppercase tracking-wide">
            <th className="px-3 py-2 font-medium">{t("Name")}</th>
            <th className="px-3 py-2 font-medium">{t("Status")}</th>
            <th className="px-3 py-2 font-medium">{t("Size")}</th>
            <th className="px-3 py-2 font-medium">{t("License")}</th>
            <th className="px-3 py-2 font-medium">SHA-256</th>
          </tr>
        </thead>
        <tbody>
          {entriesPagination.pageItems.map((entry) => (
            <tr key={entry.id} className="border-t align-top">
              <td className="px-3 py-2">
                <div className="flex items-center gap-1.5">
                  <span className="font-medium">{entry.name || entry.slug}</span>
                  <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                    {entry.kind === "wordlist" ? t("Wordlist") : t("Nuclei template")}
                  </Badge>
                </div>
                <p className="mt-0.5 font-mono text-[10px] text-muted-foreground">
                  {entry.slug}@{entry.version}
                </p>
                {entry.error ? (
                  <p className="mt-1 line-clamp-2 text-[10px] text-destructive" title={entry.error}>
                    {entry.error}
                  </p>
                ) : null}
              </td>
              <td className="px-3 py-2">
                <Badge variant={statusVariant(entry)} className="h-5 px-1.5 text-[10px]">
                  {statusLabel(entry)}
                </Badge>
              </td>
              <td className="px-3 py-2 text-muted-foreground">{formatBytes(entry.size_bytes)}</td>
              <td className="px-3 py-2 text-muted-foreground">{entry.license || "—"}</td>
              <td className="px-3 py-2">
                <span
                  className="block max-w-32 truncate font-mono text-[10px] text-muted-foreground"
                  title={entry.package_sha256}
                >
                  {entry.package_sha256}
                </span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    );
  }

  return (
    <>
      <Card className="border-border/70">
        <CardContent className="p-3.5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="flex min-w-0 items-start gap-2.5">
              <span className="mt-0.5 rounded-md bg-primary/10 p-1.5 text-primary">
                <ShieldCheckIcon className="size-4" />
              </span>
              <div>
                <p className="font-medium text-sm">{t("Trusted content sources")}</p>
                <p className="mt-0.5 text-[11px] text-muted-foreground">
                  {t("Import wordlists and nuclei templates from Ed25519-signed indexes.")}
                </p>
              </div>
            </div>
            <Button size="sm" variant="outline" className="h-8" onClick={openCreate}>
              <PlusIcon />
              {t("Add source")}
            </Button>
          </div>

          {sources.length > 0 ? (
            <div className="mt-3 grid gap-2 xl:grid-cols-2">
              {sources.map((source) => (
                <div key={source.id} className="rounded-lg border bg-muted/15 p-3">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="truncate font-medium text-xs">{source.name}</span>
                        <Badge variant={source.enabled ? "secondary" : "outline"} className="h-5 px-1.5 text-[10px]">
                          {source.enabled ? t("Enabled") : t("Disabled")}
                        </Badge>
                        {source.allow_http ? (
                          <Badge variant="destructive" className="h-5 px-1.5 text-[10px]">
                            HTTP
                          </Badge>
                        ) : null}
                      </div>
                      <p className="mt-1 truncate font-mono text-[10px] text-muted-foreground" title={source.index_url}>
                        {source.index_url}
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-0.5">
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        title={t("View packages")}
                        onClick={() => void openEntries(source)}
                      >
                        <PackageIcon />
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        title={t("Sync source")}
                        disabled={syncingID === source.id || !source.enabled}
                        onClick={() => void sync(source)}
                      >
                        <RefreshCwIcon className={syncingID === source.id ? "animate-spin" : ""} />
                      </Button>
                      <Button size="icon-sm" variant="ghost" title={t("Edit")} onClick={() => openEdit(source)}>
                        <PencilIcon />
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        title={t("Delete")}
                        className="text-destructive"
                        onClick={() => setDeleteTarget(source)}
                      >
                        <Trash2Icon />
                      </Button>
                    </div>
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-muted-foreground">
                    <span>
                      {source.imported_count}/{source.entry_count} {t("packages imported")}
                    </span>
                    {source.failed_count > 0 ? (
                      <span className="text-destructive">
                        {source.failed_count} {t("failed")}
                      </span>
                    ) : null}
                    <span className="inline-flex items-center gap-1">
                      <KeyRoundIcon className="size-3" />
                      Ed25519
                    </span>
                    <span>
                      {t("Last sync")}:{" "}
                      {source.last_synced_at ? <ScanTime value={source.last_synced_at} /> : t("Never")}
                    </span>
                  </div>
                  {source.last_error ? (
                    <p className="mt-2 line-clamp-2 text-[10px] text-destructive" title={source.last_error}>
                      {source.last_error}
                    </p>
                  ) : null}
                </div>
              ))}
            </div>
          ) : null}

          {!loading && sources.length === 0 ? (
            <div className="mt-2 flex items-center gap-2 rounded-lg border border-dashed px-3 py-2 text-muted-foreground">
              <ShieldCheckIcon className="size-3.5 shrink-0 opacity-60" />
              <p className="min-w-0 truncate text-[11px]">
                <span className="font-medium text-foreground">{t("No trusted content sources configured.")}</span>
                <span className="ml-1">{t("Only HTTPS indexes signed by an Ed25519 key you trust are accepted.")}</span>
              </p>
            </div>
          ) : null}
        </CardContent>
      </Card>

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{editing ? t("Edit content source") : t("Add content source")}</DialogTitle>
            <DialogDescription>
              {t(
                "The index and every package digest are verified before importing. Sources can only carry wordlists and nuclei templates.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-4">
            <div className="grid gap-2">
              <Label htmlFor="content-source-name">{t("Name")}</Label>
              <Input
                id="content-source-name"
                value={form.name}
                onChange={(event) => setForm((current) => ({ ...current, name: event.target.value }))}
                placeholder={t("Internal content registry")}
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="content-source-index">{t("Index URL")}</Label>
              <Input
                id="content-source-index"
                value={form.index_url}
                onChange={(event) => setForm((current) => ({ ...current, index_url: event.target.value }))}
                placeholder="https://content.example.com/index.json"
                className="font-mono text-xs"
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="content-source-key">{t("Ed25519 public key (base64)")}</Label>
              <Textarea
                id="content-source-key"
                value={form.public_key}
                onChange={(event) => setForm((current) => ({ ...current, public_key: event.target.value }))}
                placeholder="11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo="
                className="min-h-20 font-mono text-xs"
              />
              <p className="text-[11px] text-muted-foreground">
                {t("The publisher public key is the trust anchor. Rotate it here when the signing key changes.")}
              </p>
            </div>
            <div className="grid gap-2 rounded-lg border p-3">
              <label htmlFor="content-source-allow-http" className="flex items-center justify-between gap-3 text-xs">
                <span>
                  <span className="font-medium">{t("Allow HTTP")}</span>
                  <span className="mt-0.5 block text-[10px] text-muted-foreground">
                    {t("Only enable this for an isolated internal registry.")}
                  </span>
                </span>
                <Switch
                  id="content-source-allow-http"
                  checked={form.allow_http}
                  onCheckedChange={(checked) => setForm((current) => ({ ...current, allow_http: checked }))}
                />
              </label>
              <label
                htmlFor="content-source-enabled"
                className="flex items-center justify-between gap-3 border-t pt-3 text-xs"
              >
                <span>
                  <span className="font-medium">{t("Enabled")}</span>
                  <span className="mt-0.5 block text-[10px] text-muted-foreground">
                    {t("Disabled sources keep their imported content but cannot be synced.")}
                  </span>
                </span>
                <Switch
                  id="content-source-enabled"
                  checked={form.enabled}
                  onCheckedChange={(checked) => setForm((current) => ({ ...current, enabled: checked }))}
                />
              </label>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDialogOpen(false)} disabled={saving}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void save()} disabled={saving}>
              {saving ? t("Saving…") : t("Save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!entriesTarget} onOpenChange={(open) => !open && setEntriesTarget(null)}>
        <DialogContent className="sm:max-w-4xl">
          <DialogHeader>
            <DialogTitle>{t("Packages")}</DialogTitle>
            <DialogDescription>
              {entriesTarget
                ? t("{name} · {count} packages, signed by the configured publisher key.", {
                    name: entriesTarget.name,
                    count: entriesTarget.entry_count,
                  })
                : null}
            </DialogDescription>
          </DialogHeader>
          <div className="scrollbar-soft max-h-[60vh] overflow-y-auto rounded-lg border">{entriesBody}</div>
          {entries.length > 0 && (
            <TablePagination
              page={entriesPagination.page}
              pageSize={entriesPagination.pageSize}
              total={entriesPagination.total}
              pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
              onPageChange={entriesPagination.setPage}
              onPageSizeChange={entriesPagination.onPageSizeChange}
            />
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setEntriesTarget(null)}>
              {t("Close")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!deleteTarget} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("Delete content source?")}</DialogTitle>
            <DialogDescription>
              {t('"{name}" will stop syncing. Content already imported remains in the custom library.', {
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
    </>
  );
}
