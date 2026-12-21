"use client";

import * as React from "react";

import { RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Company, CompanyAuthorization } from "@/lib/types";

export function localInputValue(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function splitScopeLines(raw: string): string[] {
  return raw
    .split(/[\n,]+/)
    .map((value) => value.trim())
    .filter(Boolean);
}

function AuthorizationStatusBadge({ status }: { status: CompanyAuthorization["status"] }) {
  const map = {
    active: { label: t("Active"), cls: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700" },
    scheduled: { label: t("Scheduled"), cls: "border-sky-500/30 bg-sky-500/10 text-sky-700" },
    expired: { label: t("Expired"), cls: "border-amber-500/30 bg-amber-500/10 text-amber-700" },
    revoked: { label: t("Revoked"), cls: "border-destructive/30 bg-destructive/10 text-destructive" },
  }[status];
  return (
    <Badge variant="outline" className={map.cls}>
      {map.label}
    </Badge>
  );
}

export function CompanyAuthorizationDialog({
  open,
  onOpenChange,
  companies,
  defaultCompany,
  startCreating = false,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  companies?: Company[];
  defaultCompany?: number;
  startCreating?: boolean;
  onDone: () => void;
}) {
  const [loadedCompanies, setLoadedCompanies] = React.useState<Company[]>([]);
  const [company, setCompany] = React.useState("");
  const [items, setItems] = React.useState<CompanyAuthorization[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [creating, setCreating] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [authorizedBy, setAuthorizedBy] = React.useState("");
  const [reference, setReference] = React.useState("");
  const [startsAt, setStartsAt] = React.useState(() => localInputValue(new Date()));
  const [endsAt, setEndsAt] = React.useState(() => localInputValue(new Date(Date.now() + 30 * 86400 * 1000)));
  const [documentURL, setDocumentURL] = React.useState("");
  const [domains, setDomains] = React.useState("");
  const [cidrs, setCIDRs] = React.useState("");

  const options = companies && companies.length > 0 ? companies : loadedCompanies;
  const firstCompanyID = options[0]?.id ?? 0;

  const load = React.useCallback(async (companyID: number) => {
    setLoading(true);
    try {
      const resp = await api.companyAuthorizations(companyID);
      setItems(resp.items ?? []);
    } catch (err) {
      toast.error(t("Failed to load authorizations: {error}", { error: (err as Error).message }));
      setItems([]);
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    if (!open) return;
    if (companies && companies.length > 0) return;
    let cancelled = false;
    void api
      .companies()
      .then((list) => {
        if (!cancelled) setLoadedCompanies(list ?? []);
      })
      .catch(() => {
        if (!cancelled) setLoadedCompanies([]);
      });
    return () => {
      cancelled = true;
    };
  }, [open, companies]);

  React.useEffect(() => {
    if (!open) return;
    const selected = defaultCompany ? String(defaultCompany) : firstCompanyID ? String(firstCompanyID) : "";
    setCompany(selected);
    setCreating(startCreating);
    if (selected) void load(Number(selected));
  }, [open, defaultCompany, firstCompanyID, startCreating, load]);

  function selectCompany(value: string) {
    setCompany(value);
    setCreating(false);
    if (value) void load(Number(value));
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const companyID = Number(company);
    if (!companyID || !authorizedBy.trim() || !reference.trim() || !startsAt || !endsAt) {
      toast.error(t("Company, authorizer, reference and both times are required"));
      return;
    }
    const start = new Date(startsAt);
    const end = new Date(endsAt);
    if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime()) || end <= start) {
      toast.error(t("The authorization end must be after its start"));
      return;
    }
    setBusy(true);
    try {
      await api.companyCreateAuthorization(companyID, {
        authorized_by: authorizedBy.trim(),
        authorization_ref: reference.trim(),
        starts_at: start.toISOString(),
        ends_at: end.toISOString(),
        document_url: documentURL.trim(),
        scope: { domains: splitScopeLines(domains), cidrs: splitScopeLines(cidrs) },
      });
      toast.success(t("Authorization recorded"));
      setCreating(false);
      setReference("");
      setDocumentURL("");
      setDomains("");
      setCIDRs("");
      await load(companyID);
      onDone();
    } catch (err) {
      toast.error(t("Failed to create authorization: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  async function revoke(item: CompanyAuthorization) {
    if (
      !window.confirm(
        t("Revoke authorization {ref}? Running tasks lose egress immediately.", { ref: item.authorization_ref }),
      )
    ) {
      return;
    }
    setBusy(true);
    try {
      await api.companyRevokeAuthorization(item.company_id, item.id, "revoked by operator");
      toast.success(t("Authorization revoked"));
      await load(item.company_id);
      onDone();
    } catch (err) {
      toast.error(t("Failed to revoke authorization: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("Company authorizations")}</DialogTitle>
          <DialogDescription>
            {t(
              "An active authorization window is required before any active testing (read-only verification, POC validation or scan tasks) can run. An optional scope snapshot can only narrow the approved company scope.",
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-wrap items-center gap-2">
          <Select value={company} onValueChange={selectCompany}>
            <SelectTrigger className="w-56">
              <SelectValue placeholder={t("Select a company")} />
            </SelectTrigger>
            <SelectContent>
              {options.map((item) => (
                <SelectItem key={item.id} value={String(item.id)}>
                  {item.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button
            type="button"
            size="sm"
            variant={creating ? "outline" : "default"}
            onClick={() => setCreating((v) => !v)}
          >
            {creating ? t("Cancel") : t("New authorization")}
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => company && void load(Number(company))}
            disabled={loading}
          >
            <RefreshCwIcon className="size-4" /> {t("Refresh")}
          </Button>
        </div>

        {creating && (
          <form onSubmit={submit} className="space-y-3 rounded-md border p-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <Label htmlFor="auth-by">{t("Authorized by")}</Label>
                <Input
                  id="auth-by"
                  value={authorizedBy}
                  onChange={(e) => setAuthorizedBy(e.target.value)}
                  placeholder="Security lead"
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-ref">{t("Authorization reference")}</Label>
                <Input
                  id="auth-ref"
                  value={reference}
                  onChange={(e) => setReference(e.target.value)}
                  placeholder="SOW-2026-014"
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-start">{t("Starts at")}</Label>
                <Input
                  id="auth-start"
                  type="datetime-local"
                  value={startsAt}
                  onChange={(e) => setStartsAt(e.target.value)}
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-end">{t("Ends at")}</Label>
                <Input id="auth-end" type="datetime-local" value={endsAt} onChange={(e) => setEndsAt(e.target.value)} />
              </div>
            </div>
            <div className="space-y-1">
              <Label htmlFor="auth-url">{t("Document URL (optional)")}</Label>
              <Input
                id="auth-url"
                value={documentURL}
                onChange={(e) => setDocumentURL(e.target.value)}
                placeholder="https://…"
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <Label htmlFor="auth-domains">{t("Scope domains (optional)")}</Label>
                <Textarea
                  id="auth-domains"
                  rows={4}
                  value={domains}
                  onChange={(e) => setDomains(e.target.value)}
                  placeholder={"corp.example\nlab.example"}
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="auth-cidrs">{t("Scope CIDRs (optional)")}</Label>
                <Textarea
                  id="auth-cidrs"
                  rows={4}
                  value={cidrs}
                  onChange={(e) => setCIDRs(e.target.value)}
                  placeholder={"10.10.0.0/16\n192.168.20.0/24"}
                />
              </div>
            </div>
            <p className="text-muted-foreground text-xs">
              {t("Leave both scope fields empty to use the whole approved company scope.")}
            </p>
            <DialogFooter>
              <Button type="submit" disabled={busy}>
                {busy ? t("Saving…") : t("Record authorization")}
              </Button>
            </DialogFooter>
          </form>
        )}

        <div className="overflow-hidden rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Reference")}</TableHead>
                <TableHead>{t("Window")}</TableHead>
                <TableHead>{t("Scope")}</TableHead>
                <TableHead>{t("Status")}</TableHead>
                <TableHead className="text-right">{t("Action")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {loading ? (
                <TableRow>
                  <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                    {t("Loading…")}
                  </TableCell>
                </TableRow>
              ) : items.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                    {t("No authorizations yet. Create one before binding a task.")}
                  </TableCell>
                </TableRow>
              ) : (
                items.map((item) => (
                  <TableRow key={item.id}>
                    <TableCell>
                      <div className="font-medium">{item.authorization_ref}</div>
                      <div className="text-muted-foreground text-xs">{item.authorized_by}</div>
                    </TableCell>
                    <TableCell className="text-xs">
                      <div>{new Date(item.starts_at).toLocaleString()}</div>
                      <div className="text-muted-foreground">{new Date(item.ends_at).toLocaleString()}</div>
                    </TableCell>
                    <TableCell className="text-xs">
                      {item.scope_entries > 0
                        ? t("{count} snapshot entries", { count: item.scope_entries })
                        : t("Whole company scope")}
                    </TableCell>
                    <TableCell>
                      <AuthorizationStatusBadge status={item.status} />
                    </TableCell>
                    <TableCell className="text-right">
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        disabled={busy || !item.active}
                        onClick={() => void revoke(item)}
                      >
                        {t("Revoke")}
                      </Button>
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>
      </DialogContent>
    </Dialog>
  );
}
