"use client";

import * as React from "react";

import { SearchIcon } from "lucide-react";
import { toast } from "sonner";

import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Finding, FindingCase } from "@/lib/types";

import { relationKindLabel } from "./issues-view";

const MANUAL_RELATION_KINDS = ["same_root_cause", "composite_escalation", "related_manual"] as const;

type IssueMergeDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  company?: string;
  /** When present the selected findings are added to this existing issue. */
  targetCase?: FindingCase;
  onDone: (c: FindingCase) => void;
};

export function IssueMergeDialog({ open, onOpenChange, company, targetCase, onDone }: IssueMergeDialogProps) {
  const [query, setQuery] = React.useState("");
  const [results, setResults] = React.useState<Finding[]>([]);
  const [searching, setSearching] = React.useState(false);
  const [selected, setSelected] = React.useState<number[]>([]);
  const [relationKind, setRelationKind] = React.useState<(typeof MANUAL_RELATION_KINDS)[number]>("same_root_cause");
  const [rationale, setRationale] = React.useState("");
  const [title, setTitle] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);
  const requestID = React.useRef(0);

  React.useEffect(() => {
    if (!open) return;
    setSelected([]);
    setRationale("");
    setTitle("");
    setRelationKind("same_root_cause");
    setQuery("");
  }, [open]);

  React.useEffect(() => {
    if (!open) return;
    const timer = window.setTimeout(() => {
      const id = ++requestID.current;
      setSearching(true);
      api
        .findingsPage({ page: 1, pageSize: 30, query: query.trim() || undefined, company })
        .then((page) => {
          if (id !== requestID.current) return;
          setResults(page.items ?? []);
        })
        .catch((e) => {
          if (id === requestID.current) toast.error(e instanceof Error ? e.message : String(e));
        })
        .finally(() => {
          if (id === requestID.current) setSearching(false);
        });
    }, 250);
    return () => window.clearTimeout(timer);
  }, [open, query, company]);

  const anchorFindingID = targetCase
    ? (targetCase.primary_finding_id ?? targetCase.members?.[0]?.finding_id)
    : undefined;
  const minSelected = targetCase ? 1 : 2;
  const rationaleRequired = relationKind !== "same_root_cause";
  const canSubmit =
    selected.length >= minSelected && (!rationaleRequired || rationale.trim() !== "") && !submitting;

  const toggle = (id: number) => {
    setSelected((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const submit = async () => {
    if (!canSubmit) return;
    setSubmitting(true);
    try {
      const anchor = anchorFindingID ?? selected[0];
      const others = targetCase ? selected : selected.slice(1);
      const relations = others.map((id) => ({
        finding_a: anchor,
        finding_b: id,
        relation_kind: relationKind,
        direction: "none",
        rationale: rationale.trim(),
      }));
      let result: FindingCase;
      if (targetCase) {
        result = await api.mergeIntoFindingCase(String(targetCase.id), {
          finding_ids: selected,
          relations,
        });
      } else {
        result = await api.createGlobalFindingCase({
          title: title.trim(),
          finding_ids: selected,
          relations,
        });
      }
      onDone(result);
      onOpenChange(false);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{targetCase ? t("Add findings to issue") : t("New issue")}</DialogTitle>
          <DialogDescription>
            {targetCase
              ? t("Pick findings that are related to this issue and describe the relation.")
              : t("Pick at least two findings and describe why they belong to the same issue.")}
          </DialogDescription>
        </DialogHeader>

        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="issue-merge-search">{t("Search findings")}</FieldLabel>
            <InputGroup>
              <InputGroupInput
                id="issue-merge-search"
                type="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t("Search findings")}
              />
              <InputGroupAddon>
                {searching ? <Spinner /> : <SearchIcon aria-hidden="true" />}
              </InputGroupAddon>
            </InputGroup>
          </Field>

          <div className="scrollbar-soft max-h-64 min-h-24 overflow-y-auto rounded-lg border">
            {results.length === 0 ? (
              <div className="flex min-h-24 items-center justify-center text-muted-foreground text-sm">
                {searching ? <Spinner /> : t("No findings match the search.")}
              </div>
            ) : (
              <ul className="divide-y">
                {results.map((f) => {
                  const fid = f.finding_id ? Number(f.finding_id) : NaN;
                  const disabled = !Number.isFinite(fid);
                  const checked = Number.isFinite(fid) && selected.includes(fid);
                  return (
                    <li key={f.finding_id ?? f.id} className="flex items-center gap-3 px-3 py-2">
                      <Checkbox
                        checked={checked}
                        disabled={disabled}
                        onCheckedChange={() => Number.isFinite(fid) && toggle(fid)}
                        aria-label={f.name || f.vulnclass}
                      />
                      <StatusBadge domain="severity" value={f.severity} dot />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-sm">{f.name || f.vulnclass}</div>
                        <div className="truncate text-muted-foreground text-xs">
                          #{f.finding_id ?? "-"} · {f.vulnclass} · {f.status}
                        </div>
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </div>

          <p className="text-muted-foreground text-xs">
            {t("{count} selected", { count: selected.length })}
          </p>

          {!targetCase && (
            <Field>
              <FieldLabel htmlFor="issue-merge-title">{t("Title")}</FieldLabel>
              <InputGroup>
                <InputGroupInput
                  id="issue-merge-title"
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder={t("Optional; derived from the members when empty")}
                />
              </InputGroup>
            </Field>
          )}

          <Field>
            <FieldLabel>{t("Relation type")}</FieldLabel>
            <Select value={relationKind} onValueChange={(v) => setRelationKind(v as typeof relationKind)}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {MANUAL_RELATION_KINDS.map((kind) => (
                  <SelectItem key={kind} value={kind}>
                    {relationKindLabel(kind)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>

          <Field>
            <FieldLabel htmlFor="issue-merge-rationale">
              {rationaleRequired ? t("Rationale (required)") : t("Rationale")}
            </FieldLabel>
            <Textarea
              id="issue-merge-rationale"
              value={rationale}
              onChange={(e) => setRationale(e.target.value)}
              rows={3}
              placeholder={t("Explain the evidence that links these findings")}
            />
          </Field>
        </FieldGroup>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={submitting}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={!canSubmit}>
            {submitting ? <Spinner /> : null}
            {targetCase ? t("Add to issue") : t("Create issue")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
