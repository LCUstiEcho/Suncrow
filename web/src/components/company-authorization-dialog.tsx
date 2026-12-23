"use client";

import * as React from "react";

import { ChevronDownIcon } from "lucide-react";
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
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Company, CompanyAuthorization } from "@/lib/types";
import { useAuth } from "@/providers/auth-provider";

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

type DurationPreset = "7" | "30" | "90" | "custom";

const DURATION_PRESETS: DurationPreset[] = ["7", "30", "90", "custom"];

export function CompanyAuthorizationDialog({
  open,
  onOpenChange,
  companies,
  defaultCompany,
  startCreating = false,
  context = "proxy",
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  companies?: Company[];
  defaultCompany?: number;
  startCreating?: boolean;
  context?: "risk" | "proxy";
  onDone: () => void;
}) {
  const isRisk = context === "risk";
  const { user } = useAuth();
  // Default the authorizer to the signed-in operator; the field stays editable
  // for recording a delegation.
  const operatorName = (user?.display_name || user?.username || "").trim();
  const durationLabels: Record<DurationPreset, string> = {
    "7": t("7 days"),
    "30": t("30 days"),
    "90": t("90 days"),
    custom: t("Custom"),
  };
  const [loadedCompanies, setLoadedCompanies] = React.useState<Company[]>([]);
  const [company, setCompany] = React.useState("");
  const [items, setItems] = React.useState<CompanyAuthorization[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [creating, setCreating] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [authorizedBy, setAuthorizedBy] = React.useState<string | null>(null);
  const [reference, setReference] = React.useState("");
  const [startsAt, setStartsAt] = React.useState(() => localInputValue(new Date()));
  const [endsAt, setEndsAt] = React.useState(() => localInputValue(new Date(Date.now() + 30 * 86400 * 1000)));
  const [duration, setDuration] = React.useState<DurationPreset>("30");
  const [advancedOpen, setAdvancedOpen] = React.useState(false);
  const [documentURL, setDocumentURL] = React.useState("");
  const [domains, setDomains] = React.useState("");
  const [cidrs, setCIDRs] = React.useState("");

  const options = companies && companies.length > 0 ? companies : loadedCompanies;
  const firstCompanyID = options[0]?.id ?? 0;
  const selectedCompany = options.find((item) => String(item.id) === company);
  const lockCompany = isRisk && Boolean(defaultCompany);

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
    setAuthorizedBy(null);
    setReference("");
    setDocumentURL("");
    setDomains("");
    setCIDRs("");
    setDuration("30");
    setAdvancedOpen(false);
    const now = new Date();
    setStartsAt(localInputValue(now));
    setEndsAt(localInputValue(new Date(now.getTime() + 30 * 86400 * 1000)));
    if (selected) void load(Number(selected));
  }, [open, defaultCompany, firstCompanyID, startCreating, load]);

  function selectCompany(value: string) {
    setCompany(value);
    setCreating(false);
    if (value) void load(Number(value));
  }

  function applyDuration(value: DurationPreset) {
    setDuration(value);
    if (value === "custom") return;
    const now = new Date();
    const days = Number(value);
    setStartsAt(localInputValue(now));
    setEndsAt(localInputValue(new Date(now.getTime() + days * 86400 * 1000)));
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const companyID = Number(company);
    const authorizer = (authorizedBy ?? operatorName).trim();
    if (!companyID || !authorizer || !startsAt || !endsAt) {
      toast.error(t("Company, authorizer and both times are required"));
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
        authorized_by: authorizer,
        authorization_ref: reference.trim(),
        starts_at: start.toISOString(),
        ends_at: end.toISOString(),
        document_url: documentURL.trim(),
        scope: { domains: splitScopeLines(domains), cidrs: splitScopeLines(cidrs) },
      });
      toast.success(t("Authorization recorded"));
      setReference("");
      setDocumentURL("");
      setDomains("");
      setCIDRs("");
      onDone();
      if (isRisk) {
        onOpenChange(false);
        return;
      }
      setCreating(false);
      await load(companyID);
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
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{isRisk ? t("Risk verification authorization") : t("Company authorizations")}</DialogTitle>
          <DialogDescription>
            {isRisk
              ? t(
                  "Risk review does not need authorization. Only read-only and POC verification require an active company authorization window.",
                )
              : t(
                  "An active authorization window is required before any active testing (read-only verification, POC validation or scan tasks) can run. An optional scope snapshot can only narrow the approved company scope.",
                )}
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-wrap items-center justify-between gap-2">
          {lockCompany ? (
            <div className="flex min-w-0 items-center gap-2 text-sm">
              <span className="text-muted-foreground shrink-0">{t("Company")}</span>
              <span className="truncate font-medium">{selectedCompany?.name ?? `#${company}`}</span>
            </div>
          ) : (
            <Select value={company} onValueChange={selectCompany}>
              <SelectTrigger className="w-64">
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
          )}
          {!creating && (
            <Button type="button" size="sm" onClick={() => setCreating(true)}>
              {t("New authorization")}
            </Button>
          )}
        </div>

        {creating && (
          <form onSubmit={submit} className="space-y-4 rounded-lg border p-3">
            <div className="grid gap-3">
              <div className="space-y-1">
                <Label htmlFor="auth-by">{t("Authorized by")}</Label>
                <Input
                  id="auth-by"
                  value={authorizedBy ?? operatorName}
                  onChange={(e) => setAuthorizedBy(e.target.value)}
                  placeholder="Security lead"
                />
              </div>
            </div>

            <div className="space-y-2">
              <Label>{t("Valid for")}</Label>
              <div className="flex flex-wrap gap-1.5">
                {DURATION_PRESETS.map((preset) => (
                  <Button
                    key={preset}
                    type="button"
                    size="sm"
                    variant={duration === preset ? "default" : "outline"}
                    onClick={() => applyDuration(preset)}
                  >
                    {durationLabels[preset]}
                  </Button>
                ))}
              </div>
              {duration === "custom" ? (
                <div className="grid gap-3 pt-1 sm:grid-cols-2">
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
                    <Input
                      id="auth-end"
                      type="datetime-local"
                      value={endsAt}
                      onChange={(e) => setEndsAt(e.target.value)}
                    />
                  </div>
                </div>
              ) : (
                <p className="text-muted-foreground text-xs">
                  {t("Takes effect immediately and expires at {time}", {
                    time: new Date(endsAt).toLocaleString(),
                  })}
                </p>
              )}
            </div>

            <div>
              <button
                type="button"
                className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1 text-xs"
                onClick={() => setAdvancedOpen((v) => !v)}
              >
                <ChevronDownIcon
                  className={
                    advancedOpen ? "size-3.5 rotate-180 transition-transform" : "size-3.5 transition-transform"
                  }
                />
                {t("Advanced options")}
              </button>
              {advancedOpen && (
                <div className="mt-3 space-y-3">
                  <div className="space-y-1">
                    <Label htmlFor="auth-ref">{t("Authorization reference (optional)")}</Label>
                    <Input
                      id="auth-ref"
                      value={reference}
                      onChange={(e) => setReference(e.target.value)}
                      placeholder="SOW-2026-014"
                    />
                    <p className="text-muted-foreground text-[11px]">
                      {t("Leave blank to auto-generate. e.g. contract, SOW, authorization letter or ticket number")}
                    </p>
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
                        rows={3}
                        value={domains}
                        onChange={(e) => setDomains(e.target.value)}
                        placeholder={"corp.example\nlab.example"}
                      />
                    </div>
                    <div className="space-y-1">
                      <Label htmlFor="auth-cidrs">{t("Scope CIDRs (optional)")}</Label>
                      <Textarea
                        id="auth-cidrs"
                        rows={3}
                        value={cidrs}
                        onChange={(e) => setCIDRs(e.target.value)}
                        placeholder={"10.10.0.0/16\n192.168.20.0/24"}
                      />
                    </div>
                  </div>
                  <p className="text-muted-foreground text-xs">
                    {t("Leave both scope fields empty to use the whole approved company scope.")}
                  </p>
                </div>
              )}
            </div>

            <DialogFooter>
              {items.length > 0 && (
                <Button type="button" variant="outline" onClick={() => setCreating(false)} disabled={busy}>
                  {t("Cancel")}
                </Button>
              )}
              <Button type="submit" disabled={busy}>
                {busy ? t("Saving…") : t("Confirm authorization")}
              </Button>
            </DialogFooter>
          </form>
        )}

        {items.length > 0 && (
          <div className="space-y-1.5">
            <div className="text-muted-foreground text-xs font-medium">{t("Authorization history")}</div>
            <div className="divide-y rounded-lg border">
              {items.map((item) => (
                <div key={item.id} className="flex items-center justify-between gap-3 px-3 py-2">
                  <div className="min-w-0 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-sm font-medium">{item.authorization_ref}</span>
                      <AuthorizationStatusBadge status={item.status} />
                    </div>
                    <div className="text-muted-foreground truncate text-xs">
                      {item.authorized_by} · {new Date(item.starts_at).toLocaleDateString()} –{" "}
                      {new Date(item.ends_at).toLocaleDateString()} ·{" "}
                      {item.scope_entries > 0
                        ? t("{count} snapshot entries", { count: item.scope_entries })
                        : t("Whole company scope")}
                    </div>
                  </div>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={busy || !item.active}
                    onClick={() => void revoke(item)}
                  >
                    {t("Revoke")}
                  </Button>
                </div>
              ))}
            </div>
          </div>
        )}
        {loading && items.length === 0 && (
          <p className="text-muted-foreground py-2 text-center text-xs">{t("Loading…")}</p>
        )}
      </DialogContent>
    </Dialog>
  );
}
