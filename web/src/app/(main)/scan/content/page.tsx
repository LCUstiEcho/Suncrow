"use client";

import * as React from "react";

import { FileCode2Icon, FileTextIcon, LibraryBigIcon, Trash2Icon, UploadIcon } from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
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
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import type { ScanContent, ScanContentKind } from "@/lib/types";

import { ScanResourcesTabs } from "../_components/scan-resources-tabs";
import { ScanTime } from "../_components/scan-shared";

const KIND_ICON = {
  wordlist: FileTextIcon,
  nuclei_template: FileCode2Icon,
} satisfies Record<ScanContentKind, typeof FileTextIcon>;

export default function ScanContentPage() {
  const [items, setItems] = React.useState<ScanContent[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [tab, setTab] = React.useState<"all" | ScanContentKind>("all");
  const [open, setOpen] = React.useState(false);
  const [kind, setKind] = React.useState<ScanContentKind>("wordlist");
  const [name, setName] = React.useState("");
  const [file, setFile] = React.useState<File | null>(null);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<ScanContent | null>(null);
  const fileInput = React.useRef<HTMLInputElement>(null);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const result = await api.scanContent();
      setItems(result.content ?? []);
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
    () => (tab === "all" ? items : items.filter((item) => item.kind === tab)),
    [items, tab],
  );
  const wordlists = items.filter((item) => item.kind === "wordlist").length;
  const templates = items.filter((item) => item.kind === "nuclei_template").length;

  const openCreate = () => {
    setKind("wordlist");
    setName("");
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
      await api.scanUploadContent(kind, name.trim(), file);
      toast.success(t("Content uploaded"));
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
    <div className="flex h-full min-h-0 flex-col gap-4">
      <PageHeader
        title={t("Content library")}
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

      <Card className="min-h-0 flex-1 overflow-hidden">
        <CardContent className="flex h-full min-h-0 flex-col gap-3 p-4">
          <Tabs
            value={tab}
            onValueChange={(value) => setTab(value as typeof tab)}
            className="flex min-h-0 flex-1 flex-col"
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <TabsList>
                <TabsTrigger value="all">
                  {t("All")}
                  <Badge variant="secondary" className="ml-1.5 h-5 px-1.5 text-[10px] tabular-nums">
                    {items.length}
                  </Badge>
                </TabsTrigger>
                <TabsTrigger value="wordlist">
                  {t("Wordlists")}
                  <Badge variant="secondary" className="ml-1.5 h-5 px-1.5 text-[10px] tabular-nums">
                    {wordlists}
                  </Badge>
                </TabsTrigger>
                <TabsTrigger value="nuclei_template">
                  {t("Nuclei templates")}
                  <Badge variant="secondary" className="ml-1.5 h-5 px-1.5 text-[10px] tabular-nums">
                    {templates}
                  </Badge>
                </TabsTrigger>
              </TabsList>
              <p className="text-[11px] text-muted-foreground">
                {t("Uploaded files are immutable. Upload a new name to change content.")}
              </p>
            </div>

            <TabsContent value={tab} className="mt-3 min-h-0 flex-1">
              <div className="h-full min-h-0 overflow-auto rounded-lg border">
                <Table>
                  <TableHeader className="sticky top-0 z-10 bg-background">
                    <TableRow>
                      <TableHead>{t("Name")}</TableHead>
                      <TableHead className="w-36">{t("Kind")}</TableHead>
                      <TableHead>{t("File")}</TableHead>
                      <TableHead className="w-24 text-right">{t("Size")}</TableHead>
                      <TableHead className="w-40">{t("SHA-256")}</TableHead>
                      <TableHead className="w-36">{t("Uploaded by")}</TableHead>
                      <TableHead className="w-36">{t("Created")}</TableHead>
                      <TableHead className="w-20 text-right">{t("Actions")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((item) => {
                      const Icon = KIND_ICON[item.kind];
                      return (
                        <TableRow key={item.id}>
                          <TableCell>
                            <span className="flex items-center gap-2 font-medium">
                              <Icon className="size-4 text-primary" />
                              {item.name}
                            </span>
                          </TableCell>
                          <TableCell>
                            <Badge variant={item.kind === "wordlist" ? "secondary" : "outline"} className="font-normal">
                              {item.kind === "wordlist" ? t("Wordlist") : t("Nuclei template")}
                            </Badge>
                          </TableCell>
                          <TableCell className="max-w-[260px] truncate font-mono text-xs" title={item.filename}>
                            {item.filename}
                          </TableCell>
                          <TableCell className="text-right text-xs tabular-nums">
                            {formatBytes(item.size_bytes)}
                          </TableCell>
                          <TableCell className="font-mono text-[11px] text-muted-foreground" title={item.sha256}>
                            {item.sha256.slice(0, 16)}…
                          </TableCell>
                          <TableCell className="truncate text-xs">{item.created_by || "—"}</TableCell>
                          <TableCell className="text-xs">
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
                            {t("Wordlists use .txt/.lst; nuclei templates use one .yaml/.yml file.")}
                          </p>
                        </TableCell>
                      </TableRow>
                    ) : null}
                  </TableBody>
                </Table>
              </div>
            </TabsContent>
          </Tabs>
        </CardContent>
      </Card>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{t("Upload scan content")}</DialogTitle>
            <DialogDescription>
              {t(
                "Files are stored in the panel database (2 MiB max) and downloaded by the node that claims a work item.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-3">
            <div className="grid gap-2">
              <Label>{t("Kind")}</Label>
              <NativeSelect
                className="w-full"
                value={kind}
                onChange={(event) => setKind(event.target.value as ScanContentKind)}
              >
                <NativeSelectOption value="wordlist">{t("Wordlist")} (.txt / .lst)</NativeSelectOption>
                <NativeSelectOption value="nuclei_template">{t("Nuclei template")} (.yaml / .yml)</NativeSelectOption>
              </NativeSelect>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="scan-content-name">{t("Name")}</Label>
              <Input
                id="scan-content-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                placeholder={t("Production API paths")}
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="scan-content-file">{t("File")}</Label>
              <Input
                id="scan-content-file"
                ref={fileInput}
                type="file"
                accept={kind === "wordlist" ? ".txt,.lst,.wordlist" : ".yaml,.yml"}
                onChange={(event) => chooseFile(event.target.files?.[0] ?? null)}
                className="cursor-pointer file:mr-3 file:rounded-md file:border-0 file:bg-muted file:px-2 file:py-1 file:text-xs"
              />
              <p className="text-[11px] text-muted-foreground">
                {kind === "wordlist"
                  ? t("UTF-8 text, one entry per line. Blank lines are ignored.")
                  : t("A single nuclei template containing id: and info: blocks.")}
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
