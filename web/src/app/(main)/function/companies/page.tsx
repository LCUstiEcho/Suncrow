"use client";

import * as React from "react";

import Link from "next/link";

import {
  BuildingIcon,
  DownloadIcon,
  FileArchiveIcon,
  FileJsonIcon,
  ImageIcon,
  LinkIcon,
  LoaderCircleIcon,
  MoreHorizontalIcon,
  NetworkIcon,
  PencilIcon,
  PlusIcon,
  RotateCcwIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  TablePropertiesIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { CompanyAuthorizationDialog } from "@/components/company-authorization-dialog";
import { CompanyAvatar } from "@/components/company-avatar";
import { PageHeader } from "@/components/page-header";
import { RefreshButton } from "@/components/refresh-button";
import { ScopeTextEditor } from "@/components/scope-text-editor";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { useCompanyLogo } from "@/lib/company-logo";
import { parseCompanyScopeText } from "@/lib/company-scope";
import type { Company, CompanyScopeRule } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useAuth } from "@/providers/auth-provider";
import { notifyExportJobsChanged } from "@/providers/export-jobs-provider";

const SCOPE_KIND_LABEL: Record<string, string> = {
  domain: t("Domain"),
  ip: "IP",
  cidr: "CIDR",
  icp: t("ICP filing"),
  keyword: t("Keyword"),
};

export default function CompaniesPage() {
  const [companies, setCompanies] = React.useState<Company[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [query, setQuery] = React.useState("");
  const [deleteTarget, setDeleteTarget] = React.useState<Company | null>(null);
  const [deleteAssets, setDeleteAssets] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      setCompanies(await api.companies());
    } catch (e) {
      toast.error(t("Failed to load companies: {error}", { error: String((e as Error)?.message ?? e) }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return companies;
    return companies.filter((company) => {
      if (company.name.toLowerCase().includes(q)) return true;
      return (company.scope ?? []).some((scope) => scope.raw.toLowerCase().includes(q));
    });
  }, [companies, query]);

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const res = await api.deleteCompany(deleteTarget.id, deleteAssets);
      toast.success(
        deleteAssets && res.assets_deleted > 0
          ? t("Company deleted, along with {count} assets", { count: res.assets_deleted })
          : t("Company deleted"),
      );
      setDeleteTarget(null);
      setDeleteAssets(false);
      await load();
    } catch (e) {
      toast.error(t("Delete failed: {error}", { error: String((e as Error)?.message ?? e) }));
    } finally {
      setDeleting(false);
    }
  };

  return (
    <div className="flex min-h-[calc(100vh-6rem)] flex-col gap-4">
      <PageHeader
        title={t("Companies")}
        description={t("Manage companies and their asset attribution scope.")}
        actions={
          <>
            <RefreshButton onClick={() => void load()} busy={loading} />
            <CompanyDialog onSaved={() => void load()} />
          </>
        }
      />

      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="relative w-full max-w-sm">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("Search company name or asset scope")}
            className="h-8 pl-8 text-sm"
          />
        </div>
        <p className="text-muted-foreground text-xs tabular-nums">
          {filtered.length} / {companies.length}
        </p>
      </div>

      {filtered.length === 0 ? (
        <Card className="flex min-h-64 flex-col items-center justify-center gap-3 py-12 text-center">
          <span className="flex size-11 items-center justify-center rounded-full bg-muted text-muted-foreground">
            <BuildingIcon className="size-5" />
          </span>
          <div>
            <p className="font-medium text-sm">{companies.length === 0 ? t("No companies yet") : t("No matches")}</p>
            <p className="mt-1 max-w-md text-muted-foreground text-xs">
              {companies.length === 0
                ? t(
                    'No companies yet. Click "Add company" in the top-right corner and fill in the asset scope; the system will automatically claim matching assets.',
                  )
                : t("Try a different company name or scope value.")}
            </p>
          </div>
          {companies.length === 0 && <CompanyDialog onSaved={() => void load()} />}
        </Card>
      ) : (
        <div className="grid gap-3 lg:grid-cols-2 2xl:grid-cols-3">
          {filtered.map((company) => (
            <CompanyCard
              key={company.id}
              company={company}
              onSaved={() => void load()}
              onDelete={() => {
                setDeleteTarget(company);
                setDeleteAssets(false);
              }}
            />
          ))}
        </div>
      )}

      <AlertDialog
        open={!!deleteTarget}
        onOpenChange={(open) => {
          if (!open) {
            setDeleteTarget(null);
            setDeleteAssets(false);
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Delete company · {name}", { name: deleteTarget?.name ?? "" })}</AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="space-y-3">
                <p>
                  {t(
                    "This will permanently delete the company and its asset scope configuration. This action cannot be undone.",
                  )}
                </p>
                <label
                  htmlFor="delete-company-assets"
                  className="flex cursor-pointer items-center gap-2.5 rounded-md border p-3 hover:bg-muted/50"
                >
                  <Checkbox
                    id="delete-company-assets"
                    checked={deleteAssets}
                    onCheckedChange={(value) => setDeleteAssets(!!value)}
                  />
                  <span className="text-sm leading-snug">
                    {t("Also delete all assets under this company")}
                    <span className="block text-muted-foreground text-xs">
                      {t("Leave unchecked to keep the assets and only remove the ownership")}
                    </span>
                  </span>
                </label>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={(event) => {
                event.preventDefault();
                void confirmDelete();
              }}
              disabled={deleting}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              {deleting ? t("Deleting…") : t("Confirm delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

function CompanyCard({ company, onSaved, onDelete }: { company: Company; onSaved: () => void; onDelete: () => void }) {
  const scopes = company.scope ?? [];
  const shown = scopes.slice(0, 7);
  const [authorizationOpen, setAuthorizationOpen] = React.useState(false);
  const [editOpen, setEditOpen] = React.useState(false);
  const [appendOpen, setAppendOpen] = React.useState(false);
  return (
    <Card className="flex flex-col gap-4 p-4">
      <div className="flex items-start gap-3">
        <CompanyLogoDialog company={company} onSaved={onSaved} />
        <div className="min-w-0 flex-1">
          <h2 className="truncate font-semibold text-sm">
            <Link href={`/function/companies/detail?id=${company.id}`} className="hover:underline">
              {company.name}
            </Link>
          </h2>
          <div className="mt-1 flex items-center gap-3 text-muted-foreground text-xs">
            <span className="inline-flex items-center gap-1">
              <NetworkIcon className="size-3.5" />
              {t("{count} assets", { count: company.asset_count })}
            </span>
            <span>#{company.id}</span>
          </div>
        </div>
        <Badge variant={company.asset_count > 0 ? "secondary" : "outline"} className="tabular-nums">
          {company.asset_count}
        </Badge>
      </div>

      <div className="min-h-16 rounded-lg border bg-muted/20 p-3">
        <p className="mb-2 font-medium text-muted-foreground text-xs">{t("Asset scope")}</p>
        {scopes.length === 0 ? (
          <span className="text-muted-foreground text-xs">{t("No scope set")}</span>
        ) : (
          <div className="flex flex-wrap gap-1.5">
            {shown.map((scope, index) => (
              <Badge
                key={`${scope.kind}-${scope.raw}-${index}`}
                variant="outline"
                className="max-w-full gap-1 font-mono text-[10px]"
              >
                <span className="text-muted-foreground">{SCOPE_KIND_LABEL[scope.kind] ?? scope.kind}</span>
                <span className="truncate">{scope.raw}</span>
              </Badge>
            ))}
            {scopes.length > shown.length && (
              <Badge variant="secondary" className="text-[10px]">
                +{scopes.length - shown.length}
              </Badge>
            )}
          </div>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-1.5">
        <Button variant="outline" size="sm" className="h-7" asChild>
          <Link href={`/function/assets?company_id=${company.id}`}>
            <NetworkIcon className="size-3.5" />
            {t("View assets")}
          </Link>
        </Button>
        <CompanyExportDialog company={company} />
        <Button variant="outline" size="sm" className="ml-auto h-7" onClick={() => setAuthorizationOpen(true)}>
          <ShieldCheckIcon className="size-3.5" />
          {t("Authorization management")}
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="outline" size="icon" className="size-7 text-muted-foreground" aria-label={t("More")}>
              <MoreHorizontalIcon className="size-3.5" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuGroup>
              <DropdownMenuItem onSelect={() => setEditOpen(true)}>
                <PencilIcon />
                {t("Edit")}
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => setAppendOpen(true)}>
                <PlusIcon />
                {t("Append")}
              </DropdownMenuItem>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem variant="destructive" onSelect={onDelete}>
                <Trash2Icon />
                {t("Delete")}
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <CompanyAuthorizationDialog
        open={authorizationOpen}
        onOpenChange={setAuthorizationOpen}
        companies={[company]}
        defaultCompany={company.id}
        context="risk"
        onDone={onSaved}
      />
      <EditScopeDialog company={company} open={editOpen} onOpenChange={setEditOpen} onSaved={onSaved} />
      <AppendScopeDialog company={company} open={appendOpen} onOpenChange={setAppendOpen} onSaved={onSaved} />
    </Card>
  );
}

const COMPANY_EXPORT_FORMATS = [
  {
    value: "xlsx",
    label: t("Export XLSX"),
    icon: TablePropertiesIcon,
    tone: "text-blue-600",
    description: t("Workbook with external, intranet and cloud sheets"),
  },
  {
    value: "csv",
    label: t("Export CSV (ZIP)"),
    icon: FileArchiveIcon,
    tone: "text-emerald-600",
    description: t("One CSV per plane, packed into a ZIP archive"),
  },
  {
    value: "json",
    label: t("Export JSON"),
    icon: FileJsonIcon,
    tone: "text-sky-600",
    description: t("Single JSON file grouped by external, intranet and cloud planes"),
  },
] as const;

// CompanyExportDialog exports every asset the company owns across the external,
// intranet and cloud planes: one workbook, CSV per plane in a ZIP, or grouped JSON.
function CompanyExportDialog({ company }: { company: Company }) {
  const [open, setOpen] = React.useState(false);
  const [format, setFormat] = React.useState<"xlsx" | "csv" | "json">("xlsx");
  const [exporting, setExporting] = React.useState(false);
  const limit = format === "xlsx" ? 100000 : 200000;
  const truncated = company.asset_count > limit;

  const download = async () => {
    if (exporting) return;
    setExporting(true);
    try {
      await api.startCompanyAssetExport({ companyId: company.id, format });
      notifyExportJobsChanged();
      setOpen(false);
      toast.success(t("Export queued in background"), {
        description: t("You can keep working while the export runs. Progress is available in Export history."),
        action: {
          label: t("View progress"),
          onClick: () => {
            window.location.href = "/profile#exports";
          },
        },
      });
    } catch (err) {
      toast.error(t("Failed to export assets: {error}", { error: (err as Error).message }));
    } finally {
      setExporting(false);
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!exporting) setOpen(next);
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline" size="sm" className="h-7" title={t("Export assets")}>
          <DownloadIcon className="size-3.5" />
          {t("Export")}
        </Button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
              <DownloadIcon className="size-4" />
            </span>
            {t("Export assets")}
          </DialogTitle>
          <DialogDescription>
            {t("Exports every asset this company owns across the external, intranet and cloud planes.")}
          </DialogDescription>
        </DialogHeader>

        <div className="grid gap-5 py-1">
          <div className="grid gap-2">
            <span className="text-muted-foreground text-xs">{t("Export format")}</span>
            <RadioGroup
              value={format}
              onValueChange={(value) => setFormat(value as "xlsx" | "csv" | "json")}
              className="grid grid-cols-1 gap-2 sm:grid-cols-3"
            >
              {COMPANY_EXPORT_FORMATS.map((item) => (
                <label
                  key={item.value}
                  htmlFor={`company-export-format-${company.id}-${item.value}`}
                  className={cn(
                    "flex cursor-pointer flex-col gap-2 rounded-xl border p-3 transition-colors",
                    format === item.value
                      ? "border-primary/45 bg-primary/[0.06] shadow-sm"
                      : "border-border/70 bg-background/40 hover:border-border hover:bg-muted/30",
                  )}
                >
                  <span className="flex items-center justify-between gap-2">
                    <span className="flex min-w-0 items-center gap-1.5 font-medium text-sm">
                      <item.icon className={cn("size-4 shrink-0", item.tone)} />
                      <span className="truncate">{item.label}</span>
                    </span>
                    <RadioGroupItem id={`company-export-format-${company.id}-${item.value}`} value={item.value} />
                  </span>
                  <span className="text-[11px] text-muted-foreground leading-relaxed">{item.description}</span>
                </label>
              ))}
            </RadioGroup>
          </div>

          <div className="grid gap-2">
            <span className="text-muted-foreground text-xs">{t("Export scope")}</span>
            <div className="rounded-xl border border-border/70 bg-background/40 p-3">
              <span className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-1.5 font-medium text-sm">
                  <BuildingIcon className="size-4 shrink-0 text-emerald-600" />
                  <span className="truncate">{t("Entire company")}</span>
                </span>
                <span className="shrink-0 text-muted-foreground text-xs tabular-nums">
                  {t("{count} assets", { count: company.asset_count })}
                </span>
              </span>
              <span className="mt-1.5 block text-[11px] text-muted-foreground leading-relaxed">
                {t("All asset types")}
              </span>
            </div>
          </div>

          <p className="text-muted-foreground text-xs">
            {t("Pagination does not limit the export; every matching row is included, not just the current page.")}
          </p>

          {truncated ? (
            <div className="flex items-start gap-2.5 rounded-lg border border-amber-500/25 bg-amber-500/[0.06] px-3 py-2.5 text-amber-800 text-xs dark:text-amber-300">
              <ShieldAlertIcon className="mt-0.5 size-4 shrink-0" />
              <p className="leading-relaxed">
                {t(
                  "This result set exceeds the export limit; only the first {count} matching assets will be downloaded.",
                  { count: limit },
                )}
              </p>
            </div>
          ) : (
            <p className="text-[11px] text-muted-foreground">
              {t("Up to {count} assets per export.", { count: limit })}
            </p>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)} disabled={exporting}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void download()} disabled={exporting || company.asset_count === 0}>
            {exporting ? <LoaderCircleIcon className="size-4 animate-spin" /> : <DownloadIcon className="size-4" />}
            {exporting ? t("Exporting…") : t("Export")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

const COMPANY_LOGO_MAX_BYTES = 512 << 10;
const COMPANY_LOGO_TYPES = ["image/png", "image/jpeg", "image/webp"];

function CompanyLogoDialog({ company, onSaved }: { company: Company; onSaved: () => void }) {
  const [open, setOpen] = React.useState(false);
  const [url, setUrl] = React.useState("");
  const [file, setFile] = React.useState<File | null>(null);
  const [filePreview, setFilePreview] = React.useState<string | undefined>();
  const [busy, setBusy] = React.useState(false);
  const fileInput = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    if (!open) return;
    setUrl(company.logo ?? "");
    setFile(null);
  }, [open, company.logo]);

  React.useEffect(() => {
    if (!file) {
      setFilePreview(undefined);
      return;
    }
    const preview = URL.createObjectURL(file);
    setFilePreview(preview);
    return () => URL.revokeObjectURL(preview);
  }, [file]);

  const source = file ? "custom" : url.trim() ? "custom" : (company.logo_source ?? "default");
  const previewLogo = filePreview ?? (url.trim() || (file ? undefined : company.logo_url));
  const { loading: previewLoading } = useCompanyLogo(previewLogo);
  const dirty = Boolean(file) || url.trim() !== (company.logo ?? "");

  const chooseFile = (picked: File | null) => {
    if (!picked) return;
    if (!COMPANY_LOGO_TYPES.includes(picked.type)) {
      toast.error(t("Choose a PNG, JPEG or WebP image"));
      return;
    }
    if (picked.size > COMPANY_LOGO_MAX_BYTES) {
      toast.error(t("Logo file is too large (max 512 KB)"));
      return;
    }
    setFile(picked);
    setUrl("");
  };

  const save = async () => {
    if (!dirty) {
      setOpen(false);
      return;
    }
    setBusy(true);
    try {
      if (file) {
        await api.uploadCompanyLogo(company.id, file);
      } else {
        const value = url.trim();
        if (!/^https?:\/\//i.test(value)) {
          toast.error(t("Enter a valid HTTP(S) image URL"));
          return;
        }
        await api.setCompanyLogo(company.id, value);
      }
      toast.success(t("Company logo updated"));
      setOpen(false);
      onSaved();
    } catch (error) {
      toast.error(t("Logo upload failed: {error}", { error: String((error as Error)?.message ?? error) }));
    } finally {
      setBusy(false);
    }
  };

  const restoreDefault = async () => {
    setBusy(true);
    try {
      await api.resetCompanyLogo(company.id);
      toast.success(t("Company logo restored to default"));
      setOpen(false);
      onSaved();
    } catch (error) {
      toast.error(t("Logo reset failed: {error}", { error: String((error as Error)?.message ?? error) }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && setOpen(next)}>
      <DialogTrigger asChild>
        <button
          type="button"
          className="group/logo relative rounded-full outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
          aria-label={t("Change company logo")}
          title={t("Change company logo")}
        >
          <CompanyAvatar name={company.name} logo={company.logo_url} />
          <span className="absolute inset-0 grid place-items-center rounded-full bg-background/75 opacity-0 transition-opacity group-hover/logo:opacity-100 group-focus-visible/logo:opacity-100">
            <ImageIcon className="size-3.5 text-foreground" />
          </span>
        </button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ImageIcon className="size-4 text-primary" />
            {t("Company logo")}
          </DialogTitle>
          <DialogDescription>
            {t("Use an automatically discovered favicon, upload an image, or paste an image URL.")}
          </DialogDescription>
        </DialogHeader>

        <div className="grid gap-4">
          <div className="flex items-center gap-4 rounded-xl border bg-muted/20 p-4">
            <div className="relative">
              <CompanyAvatar name={company.name} logo={previewLogo} className="size-16 text-lg" />
              {previewLoading ? (
                <span className="absolute -right-1 -bottom-1 grid size-5 place-items-center rounded-full border bg-background">
                  <LoaderCircleIcon className="size-3 animate-spin text-muted-foreground" />
                </span>
              ) : null}
            </div>
            <div className="min-w-0">
              <p className="truncate font-medium text-sm">{company.name}</p>
              <Badge variant="outline" className="mt-1.5 text-[10px]">
                {source === "custom" ? t("Custom") : source === "auto" ? t("Automatic") : t("Default")}
              </Badge>
              <p className="mt-2 text-[11px] leading-relaxed text-muted-foreground">
                {t("Automatic logos come from this company's assets or primary scope domain.")}
              </p>
            </div>
          </div>

          <div className="grid gap-2">
            <Label htmlFor={`company-logo-url-${company.id}`}>{t("Image URL")}</Label>
            <div className="relative">
              <LinkIcon className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                id={`company-logo-url-${company.id}`}
                value={url}
                onChange={(event) => {
                  setFile(null);
                  setUrl(event.target.value);
                }}
                className="h-9 pl-9"
                placeholder="https://example.com/logo.png"
                inputMode="url"
              />
            </div>
            <p className="text-[11px] text-muted-foreground">
              {t("PNG, JPEG or WebP up to 512 KB. The image is fetched through the console proxy.")}
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <input
              ref={fileInput}
              type="file"
              accept="image/png,image/jpeg,image/webp"
              className="sr-only"
              onChange={(event) => {
                chooseFile(event.target.files?.[0] ?? null);
                event.target.value = "";
              }}
            />
            <Button type="button" variant="outline" size="sm" onClick={() => fileInput.current?.click()}>
              <UploadIcon className="size-3.5" />
              {t("Upload image")}
            </Button>
            {file ? <span className="truncate text-xs text-muted-foreground">{file.name}</span> : null}
          </div>
        </div>

        <DialogFooter className="gap-2 sm:justify-between">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="mr-auto text-muted-foreground"
            onClick={() => void restoreDefault()}
            disabled={busy || company.logo_source === "default"}
          >
            <RotateCcwIcon className="size-3.5" />
            {t("Restore default")}
          </Button>
          <Button type="button" variant="outline" onClick={() => setOpen(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button type="button" onClick={() => void save()} disabled={busy || !dirty || (!file && !url.trim())}>
            {busy ? t("Saving…") : t("Save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function showScopeWarnings(warnings?: string[]) {
  for (const warning of warnings ?? []) {
    toast.warning(warning, { duration: 15000 });
  }
}

function savedScopeRules(company: Company): CompanyScopeRule[] {
  return (company.scope ?? [])
    .map((scope) => ({ kind: scope.kind, value: scope.raw.trim() }))
    .filter((scope) => scope.value);
}

function savedScopeText(company: Company): string {
  return savedScopeRules(company)
    .map((scope) => scope.value)
    .join("\n");
}

function CompanyDialog({ onSaved }: { onSaved: () => void }) {
  const { user } = useAuth();
  // Default the authorizer to the signed-in operator; the field stays editable
  // for recording a delegation.
  const operatorName = (user?.display_name || user?.username || "").trim();
  const [open, setOpen] = React.useState(false);
  const [name, setName] = React.useState("");
  const [scopeText, setScopeText] = React.useState("");
  const [authEnabled, setAuthEnabled] = React.useState(true);
  const [authorizedBy, setAuthorizedBy] = React.useState<string | null>(null);
  const [durationDays, setDurationDays] = React.useState("30");
  const [authConfirmed, setAuthConfirmed] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const parsedScope = React.useMemo(() => parseCompanyScopeText(scopeText), [scopeText]);

  React.useEffect(() => {
    if (!open) return;
    setName("");
    setScopeText("");
    setAuthEnabled(true);
    setAuthorizedBy(null);
    setDurationDays("30");
    setAuthConfirmed(false);
  }, [open]);

  const submit = async () => {
    if (!name.trim()) {
      toast.error(t("Please enter a company name"));
      return;
    }
    if (parsedScope.errors.length > 0) {
      toast.error(t("Please fix the invalid asset scope"));
      return;
    }
    const days = Number(durationDays);
    const authorizer = (authorizedBy ?? operatorName).trim();
    if (authEnabled) {
      if (!Number.isInteger(days) || days < 1 || days > 365) {
        toast.error(t("Authorization duration must be between 1 and 365 days"));
        return;
      }
      if (!authorizer) {
        toast.error(t("Authorizer is required"));
        return;
      }
      if (!authConfirmed) {
        toast.error(t("Please confirm you are authorized to test this company"));
        return;
      }
    }
    setBusy(true);
    try {
      const res = await api.createCompany(
        name.trim(),
        parsedScope.rules,
        authEnabled
          ? {
              confirmed: true,
              authorized_by: authorizer,
              duration_days: days,
            }
          : undefined,
      );
      const added = res.scope_added ?? 0;
      const invalid = res.scope_invalid ?? 0;
      if (invalid > 0) {
        toast.warning(t("Company created, {added} scopes added; {invalid} invalid lines", { added, invalid }));
      } else if (res.authorization_id) {
        toast.success(t("Company created, {added} scopes added, authorization valid for {days} days", { added, days }));
      } else {
        toast.success(t("Company created, {added} scopes added", { added }));
      }
      setOpen(false);
      onSaved();
    } catch (e) {
      const msg = String((e as Error)?.message ?? e);
      if (/:\s*409$/.test(msg)) toast.error(t("Company already exists; try a different name"));
      else toast.error(t("Save failed: {error}", { error: msg }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm">
          <BuildingIcon data-icon="inline-start" /> {t("Add company")}
        </Button>
      </DialogTrigger>
      <DialogContent className="flex max-h-[88dvh] flex-col gap-0 overflow-hidden p-0 sm:max-w-[640px]">
        <DialogHeader className="border-b px-5 py-4">
          <DialogTitle className="flex items-center gap-2">
            <BuildingIcon className="size-4 text-primary" />
            {t("Add company")}
          </DialogTitle>
          <DialogDescription>
            {t(
              "Configure the company and its asset scope. Keywords only serve as agent hints and do not automatically assign assets.",
            )}
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex min-h-0 flex-1 flex-col"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="company-name">{t("Company name")}</FieldLabel>
                <Input
                  id="company-name"
                  autoFocus
                  placeholder={t("e.g. Acme Corp (name must be unique)")}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </Field>
              <ScopeTextEditor id="company-scope" value={scopeText} onValueChange={setScopeText} parsed={parsedScope} />
              <div className="space-y-3 rounded-lg border bg-muted/20 p-3">
                <label className="flex items-start gap-2 text-sm">
                  <Checkbox
                    checked={authEnabled}
                    onCheckedChange={(checked) => setAuthEnabled(checked === true)}
                    className="mt-0.5"
                  />
                  <span>
                    <span className="font-medium">{t("Register test authorization (default 30 days)")}</span>
                    <span className="block text-muted-foreground text-xs">
                      {t(
                        "Risks stay visible without authorization, but read-only and POC verification need an active window.",
                      )}
                    </span>
                  </span>
                </label>
                {authEnabled ? (
                  <>
                    <div className="grid gap-3 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor="company-auth-by">{t("Authorized by")}</FieldLabel>
                        <Input
                          id="company-auth-by"
                          value={authorizedBy ?? operatorName}
                          onChange={(event) => setAuthorizedBy(event.target.value)}
                          placeholder="Security lead"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="company-auth-days">{t("Duration (days)")}</FieldLabel>
                        <Input
                          id="company-auth-days"
                          type="number"
                          min={1}
                          max={365}
                          value={durationDays}
                          onChange={(event) => setDurationDays(event.target.value)}
                        />
                      </Field>
                    </div>
                    <label className="flex items-start gap-2 text-xs">
                      <Checkbox
                        checked={authConfirmed}
                        onCheckedChange={(checked) => setAuthConfirmed(checked === true)}
                        className="mt-0.5"
                      />
                      <span>{t("I confirm we are legally authorized to test this company.")}</span>
                    </label>
                  </>
                ) : null}
              </div>
            </FieldGroup>
          </div>
          <DialogFooter className="mx-0 mb-0 rounded-none px-5 py-3">
            <Button type="button" variant="outline" onClick={() => setOpen(false)} disabled={busy}>
              {t("Cancel")}
            </Button>
            <Button type="submit" disabled={busy || !name.trim() || parsedScope.errors.length > 0}>
              {busy ? t("Saving…") : t("Save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function EditScopeDialog({
  company,
  open,
  onOpenChange,
  onSaved,
}: {
  company: Company;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void;
}) {
  const [scopeText, setScopeText] = React.useState("");
  const [reason, setReason] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const preservedScopeRules = React.useMemo(() => savedScopeRules(company), [company]);
  const parsedScope = React.useMemo(
    () => parseCompanyScopeText(scopeText, { preservedRules: preservedScopeRules }),
    [preservedScopeRules, scopeText],
  );

  React.useEffect(() => {
    if (!open) return;
    setScopeText(savedScopeText(company));
    setReason("");
  }, [open, company]);

  const submit = async () => {
    if (parsedScope.errors.length > 0) {
      toast.error(t("Please fix the invalid asset scope"));
      return;
    }
    setBusy(true);
    try {
      const res = await api.updateCompanyScope(company.id, parsedScope.rules, reason);
      const errCount = res.invalid ?? 0;
      if (errCount > 0) toast.warning(t("Saved; {count} invalid lines", { count: errCount }));
      else toast.success(t("Scope updated, {count} entries in total", { count: res.added }));
      showScopeWarnings(res.warnings);
      onOpenChange(false);
      onSaved();
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: String((e as Error)?.message ?? e) }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("Edit asset scope · {name}", { name: company.name })}</DialogTitle>
          <DialogDescription>
            {t(
              "Saving replaces all existing scopes. ICP matches assets exactly; company keywords only serve as agent hints.",
            )}
          </DialogDescription>
        </DialogHeader>
        <FieldGroup className="py-2">
          <ScopeTextEditor
            id={`edit-company-scope-${company.id}`}
            value={scopeText}
            onValueChange={setScopeText}
            parsed={parsedScope}
          />
          <Field>
            <FieldLabel htmlFor={`edit-company-reason-${company.id}`}>{t("Attribution basis (optional)")}</FieldLabel>
            <Input
              id={`edit-company-reason-${company.id}`}
              placeholder={t("e.g. certificate / whois / ASN evidence")}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </Field>
        </FieldGroup>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button onClick={submit} disabled={busy || parsedScope.errors.length > 0}>
            {busy ? t("Saving…") : t("Overwrite save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function AppendScopeDialog({
  company,
  open,
  onOpenChange,
  onSaved,
}: {
  company: Company;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void;
}) {
  const [scopeText, setScopeText] = React.useState("");
  const [reason, setReason] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const parsedScope = React.useMemo(() => parseCompanyScopeText(scopeText), [scopeText]);

  React.useEffect(() => {
    if (!open) return;
    setScopeText("");
    setReason("");
  }, [open]);

  const submit = async () => {
    if (parsedScope.rules.length === 0) {
      toast.error(t("Please enter the scopes to append"));
      return;
    }
    if (parsedScope.errors.length > 0) {
      toast.error(t("Please fix the invalid asset scope"));
      return;
    }
    setBusy(true);
    try {
      const res = await api.addCompanyScope(company.id, parsedScope.rules, reason);
      const errCount = res.invalid ?? 0;
      if (errCount > 0) toast.warning(t("Saved; {count} invalid lines", { count: errCount }));
      else toast.success(t("Appended {count} scopes", { count: res.added }));
      showScopeWarnings(res.warnings);
      onOpenChange(false);
      onSaved();
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: String((e as Error)?.message ?? e) }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("Append asset scope · {name}", { name: company.name })}</DialogTitle>
          <DialogDescription>
            {t(
              "New scopes are appended to the existing ones. ICP matches assets exactly; company keywords only serve as agent hints.",
            )}
          </DialogDescription>
        </DialogHeader>
        <FieldGroup className="py-2">
          <ScopeTextEditor
            id={`append-company-scope-${company.id}`}
            value={scopeText}
            onValueChange={setScopeText}
            parsed={parsedScope}
          />
          <Field>
            <FieldLabel htmlFor={`append-company-reason-${company.id}`}>{t("Attribution basis (optional)")}</FieldLabel>
            <Input
              id={`append-company-reason-${company.id}`}
              placeholder={t("e.g. certificate / whois / ASN evidence")}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </Field>
        </FieldGroup>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button onClick={submit} disabled={busy || parsedScope.rules.length === 0 || parsedScope.errors.length > 0}>
            {busy ? t("Saving…") : t("Append")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
