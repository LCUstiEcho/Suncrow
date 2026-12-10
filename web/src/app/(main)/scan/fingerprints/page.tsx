"use client";

import * as React from "react";

import { FingerprintIcon, PencilIcon, PlusIcon, Trash2Icon } from "lucide-react";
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
import type { WebFingerprintRule } from "@/lib/types";

import { ScanResourcesTabs } from "../_components/scan-resources-tabs";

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
  const [rules, setRules] = React.useState<WebFingerprintRule[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [open, setOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<WebFingerprintRule | null>(null);
  const [draft, setDraft] = React.useState<RuleDraft>(emptyDraft);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<WebFingerprintRule | null>(null);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const r = await api.scanFingerprints();
      setRules(r.rules ?? []);
    } catch (err) {
      toast.error(t("Failed to load fingerprint rules: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  const openCreate = () => {
    setEditing(null);
    setDraft(emptyDraft);
    setOpen(true);
  };

  const openEdit = (rule: WebFingerprintRule) => {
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
            <Button size="sm" onClick={openCreate}>
              <PlusIcon className="size-4" />
              {t("New rule")}
            </Button>
          </div>
        }
      />

      <Card className="min-h-0 flex-1 overflow-hidden">
        <CardContent className="flex h-full min-h-0 flex-col gap-3 p-4">
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            <Badge variant="secondary" className="h-6 px-2 tabular-nums">
              {rules.length} {t("rules")}
            </Badge>
            <span>{t("Fields: title, web server, technology, URL, favicon mmh3.")}</span>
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
                  <TableHead className="w-20 text-right">{t("Priority")}</TableHead>
                  <TableHead className="w-24 text-right">{t("Actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rules.map((rule) => (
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
                  onChange={(e) =>
                    setDraft({ ...draft, match_type: e.target.value as RuleDraft["match_type"] })
                  }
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
    </div>
  );
}
