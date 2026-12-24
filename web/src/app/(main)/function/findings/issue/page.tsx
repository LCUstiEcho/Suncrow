"use client";

import * as React from "react";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";

import { HistoryIcon, PencilIcon, RefreshCwIcon, Trash2Icon, WandSparklesIcon } from "lucide-react";
import { toast } from "sonner";

import { BackLink } from "@/components/back-link";
import { CopyButton } from "@/components/copy-button";
import { Markdown } from "@/components/markdown";
import { StatusBadge } from "@/components/status-badge";
import { StatusSelectItem } from "@/components/status-select-item";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import { InputGroup, InputGroupInput } from "@/components/ui/input-group";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useQueryState } from "@/hooks/use-query-state";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import {
  applyReportTemplate,
  diffReportLines,
  hasReportDiff,
  REPORT_TEMPLATE_KEYS,
  type ReportDiffLine,
  type ReportTemplateKey,
} from "@/lib/report-tools";
import { statusMeta } from "@/lib/status";
import type { FindingAssetNode, FindingAssetTree, FindingCase, FindingCaseReportVersion, Severity } from "@/lib/types";
import { cn } from "@/lib/utils";

import { groupKindLabel, relationKindLabel, reportStatusLabel } from "../_components/issue-labels";
import { IssueMergeDialog } from "../_components/issue-merge-dialog";
import { RelationGraph } from "./_components/relation-graph";

const SEVERITIES: Severity[] = ["critical", "high", "medium", "low"];
const MANUAL_RELATION_KINDS = ["same_root_cause", "composite_escalation", "related_manual"] as const;

function errText(e: unknown) {
  return e instanceof Error ? e.message : String(e);
}

function fmtTime(ts: string | undefined | null) {
  if (!ts) return "-";
  return new Date(ts).toLocaleString(intlLocale);
}

type FlatAssetNode = { node: FindingAssetNode; depth: number };

function flattenAssetTree(nodes: FindingAssetNode[]): FlatAssetNode[] {
  const children = new Map<string, FindingAssetNode[]>();
  for (const node of nodes) {
    const parent = node.parent ?? "";
    const list = children.get(parent) ?? [];
    list.push(node);
    children.set(parent, list);
  }
  const out: FlatAssetNode[] = [];
  const seen = new Set<string>();
  const walk = (parent: string, depth: number) => {
    for (const node of children.get(parent) ?? []) {
      if (seen.has(node.key)) continue;
      seen.add(node.key);
      out.push({ node, depth });
      walk(node.key, depth + 1);
    }
  };
  walk("", 0);
  for (const node of nodes) {
    if (!seen.has(node.key)) out.push({ node, depth: 0 });
  }
  return out;
}

function templateLabel(key: ReportTemplateKey): string {
  switch (key) {
    case "executive":
      return t("Executive summary");
    case "remediation":
      return t("Remediation plan");
    default:
      return t("Standard report");
  }
}

function diffRowClass(kind: ReportDiffLine["kind"]): string {
  if (kind === "add") return "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300";
  if (kind === "del") return "bg-rose-500/10 text-rose-700 dark:text-rose-300";
  return "text-muted-foreground";
}

function diffRowPrefix(kind: ReportDiffLine["kind"]): string {
  if (kind === "add") return "+";
  if (kind === "del") return "-";
  return " ";
}

function IssueDetailInner() {
  const searchParams = useSearchParams();
  const router = useRouter();
  const caseId = searchParams.get("id") ?? "";
  const [tab, setTab] = useQueryState("tab", "report", ["report", "overview", "members", "relations", "events"]);
  const [data, setData] = React.useState<FindingCase | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState("");
  const [translateZh, setTranslateZh] = React.useState(false);
  const [translated, setTranslated] = React.useState<{ version: number; text: string } | null>(null);
  const [translating, setTranslating] = React.useState(false);
  const [editingReport, setEditingReport] = React.useState(false);
  const [reportDraft, setReportDraft] = React.useState("");
  const [metaDraft, setMetaDraft] = React.useState({ title: "", summary: "", root_cause: "" });
  const [savingMeta, setSavingMeta] = React.useState(false);
  const [versionsOpen, setVersionsOpen] = React.useState(false);
  const [versions, setVersions] = React.useState<FindingCaseReportVersion[]>([]);
  const [versionPreview, setVersionPreview] = React.useState<FindingCaseReportVersion | null>(null);
  const [mergeOpen, setMergeOpen] = React.useState(false);
  const [detachTarget, setDetachTarget] = React.useState<{ id: number; name: string } | null>(null);
  const [detachReason, setDetachReason] = React.useState("");
  const [dissolveOpen, setDissolveOpen] = React.useState(false);
  const [dissolveReason, setDissolveReason] = React.useState("");
  const [severity, setSeverity] = React.useState<Severity>("high");
  const [severityRationale, setSeverityRationale] = React.useState("");
  const [relationDraft, setRelationDraft] = React.useState({
    finding_a: "",
    finding_b: "",
    relation_kind: "same_root_cause",
    rationale: "",
  });
  const [selectedMembers, setSelectedMembers] = React.useState<number[]>([]);
  const [splitOpen, setSplitOpen] = React.useState(false);
  const [splitKind, setSplitKind] = React.useState<(typeof MANUAL_RELATION_KINDS)[number]>("same_root_cause");
  const [splitRationale, setSplitRationale] = React.useState("");
  const [assetTree, setAssetTree] = React.useState<FindingAssetTree | null>(null);
  const [assetTreeLoading, setAssetTreeLoading] = React.useState(false);
  const [versionDiff, setVersionDiff] = React.useState<{ version: number; lines: ReportDiffLine[] } | null>(null);
  const [templateKey, setTemplateKey] = React.useState<ReportTemplateKey>("standard");
  const [summaryExpandedId, setSummaryExpandedId] = React.useState<number | null>(null);
  const diffRows = React.useMemo(
    () =>
      (versionDiff?.lines ?? []).map((line, index) => ({
        ...line,
        rowKey: `${index}:${line.kind}:${line.text}`,
      })),
    [versionDiff],
  );

  const load = React.useCallback(
    async (silent = false) => {
      if (!caseId) {
        setLoading(false);
        return;
      }
      if (!silent) setLoading(true);
      try {
        const c = await api.getFindingCase(caseId);
        setData(c);
        setMetaDraft({ title: c.title ?? "", summary: c.summary ?? "", root_cause: c.root_cause ?? "" });
        if (c.severity) setSeverity((c.severity as Severity) || "high");
      } catch (e) {
        if (!silent) toast.error(errText(e));
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [caseId],
  );

  React.useEffect(() => {
    void load();
  }, [load]);

  React.useEffect(() => {
    if (!data) return;
    if (data.report_status !== "queued" && data.report_status !== "generating") return;
    const timer = window.setInterval(() => void load(true), 2500);
    return () => window.clearInterval(timer);
  }, [data, load]);

  React.useEffect(() => {
    if (!caseId || tab !== "overview" || !data) return;
    let cancelled = false;
    setAssetTreeLoading(true);
    api
      .findingCaseAssetTree(caseId)
      .then((tree) => {
        if (!cancelled) setAssetTree(tree);
      })
      .catch(() => {
        if (!cancelled) setAssetTree(null);
      })
      .finally(() => {
        if (!cancelled) setAssetTreeLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [caseId, tab, data]);

  const refreshReportTranslation = async (version: number) => {
    setTranslating(true);
    try {
      const v = await api.getFindingCaseReportVersion(caseId, version, "zh");
      setTranslated({ version, text: v.report_zh || v.report || "" });
    } catch (e) {
      toast.error(errText(e));
    } finally {
      setTranslating(false);
    }
  };

  if (!caseId) {
    return (
      <div className="flex h-full flex-col gap-4">
        <BackLink fallback="/function/findings?view=issues" label={t("Back to issues")} />
        <p className="text-muted-foreground text-sm">{t("Missing issue id")}</p>
      </div>
    );
  }

  if (loading && !data) {
    return (
      <div className="flex h-full items-center justify-center">
        <Spinner />
      </div>
    );
  }

  if (!data) {
    return (
      <div className="flex h-full flex-col gap-4">
        <BackLink fallback="/function/findings?view=issues" label={t("Back to issues")} />
        <p className="text-muted-foreground text-sm">{t("Issue not found")}</p>
      </div>
    );
  }

  const members = data.members ?? [];
  const relations = data.relations ?? [];
  const titleText = data.title || t("Issue #{id}", { id: data.id });
  const summaryText = data.summary || data.relation_summary || "";
  const summaryLong = summaryText.length > 180 || summaryText.split("\n").length > 3;
  const summaryExpanded = summaryExpandedId === data.id;
  const reportText =
    translateZh && data.report_version > 0
      ? translated && translated.version === data.report_version
        ? translated.text
        : ""
      : data.report || "";

  const toggleZh = () => {
    const next = !translateZh;
    setTranslateZh(next);
    if (next && data.report_version > 0 && !(translated && translated.version === data.report_version)) {
      void refreshReportTranslation(data.report_version);
    }
  };

  const run = async (key: string, fn: () => Promise<unknown>, okMessage?: string) => {
    setBusy(key);
    try {
      await fn();
      if (okMessage) toast.success(okMessage);
      await load(true);
    } catch (e) {
      toast.error(errText(e));
    } finally {
      setBusy("");
    }
  };

  const saveReport = async () => {
    await run(
      "save-report",
      async () => {
        const updated = await api.updateFindingCaseReport(caseId, {
          expected_version: data.report_version ?? 0,
          report: reportDraft,
        });
        setData(updated);
        setEditingReport(false);
        setTranslated(null);
      },
      t("Report saved"),
    );
  };

  const saveMeta = async () => {
    setSavingMeta(true);
    try {
      const updated = await api.patchFindingCaseMeta(caseId, {
        expected_version: data.version ?? 0,
        title: metaDraft.title,
        summary: metaDraft.summary,
        root_cause: metaDraft.root_cause,
      });
      setData(updated);
      toast.success(t("Saved"));
    } catch (e) {
      toast.error(errText(e));
    } finally {
      setSavingMeta(false);
    }
  };

  const openVersions = async () => {
    setVersionsOpen(true);
    setVersionPreview(null);
    setVersionDiff(null);
    try {
      const res = await api.listFindingCaseReportVersions(caseId);
      const list = Array.isArray(res) ? res : (res.items ?? []);
      setVersions(list);
    } catch (e) {
      toast.error(errText(e));
    }
  };

  const previewVersion = async (version: number) => {
    try {
      const v = await api.getFindingCaseReportVersion(caseId, version);
      setVersionPreview(v);
      setVersionDiff(null);
    } catch (e) {
      toast.error(errText(e));
    }
  };

  const compareVersionWithCurrent = async (version: number) => {
    try {
      const v = await api.getFindingCaseReportVersion(caseId, version);
      setVersionDiff({ version, lines: diffReportLines(v.report || "", data?.report || "") });
    } catch (e) {
      toast.error(errText(e));
    }
  };

  const submitDetach = async () => {
    if (!detachTarget) return;
    const reason = detachReason.trim();
    if (!reason) {
      toast.error(t("A reason is required"));
      return;
    }
    await run(
      "detach",
      async () => {
        await api.detachFindingCaseMember(caseId, detachTarget.id, reason);
        setDetachTarget(null);
        setDetachReason("");
      },
      t("Finding removed from issue"),
    );
  };

  const submitDissolve = async () => {
    const reason = dissolveReason.trim();
    if (!reason) {
      toast.error(t("A reason is required"));
      return;
    }
    await run(
      "dissolve",
      async () => {
        await api.dissolveFindingCase(caseId, reason);
        setDissolveOpen(false);
        setDissolveReason("");
      },
      t("Issue dissolved"),
    );
  };

  const submitRelation = async () => {
    const a = Number(relationDraft.finding_a);
    const b = Number(relationDraft.finding_b);
    if (!a || !b || a === b) {
      toast.error(t("Pick two different members"));
      return;
    }
    if (relationDraft.relation_kind !== "same_root_cause" && !relationDraft.rationale.trim()) {
      toast.error(t("A reason is required"));
      return;
    }
    await run(
      "add-relation",
      async () => {
        await api.addFindingCaseRelation(caseId, {
          finding_a: a,
          finding_b: b,
          relation_kind: relationDraft.relation_kind,
          direction: "none",
          rationale: relationDraft.rationale.trim(),
        });
        setRelationDraft({ finding_a: "", finding_b: "", relation_kind: "same_root_cause", rationale: "" });
      },
      t("Relation added"),
    );
  };

  const submitSplit = async () => {
    if (selectedMembers.length < 2) {
      toast.error(t("Select at least two members"));
      return;
    }
    if (selectedMembers.length >= members.length) {
      toast.error(t("Leave at least one member in the issue"));
      return;
    }
    if (splitKind !== "same_root_cause" && !splitRationale.trim()) {
      toast.error(t("A reason is required"));
      return;
    }
    setBusy("split");
    try {
      const anchor = selectedMembers[0];
      const existing = new Set(
        relations
          .filter((r) => r.relation_kind === splitKind)
          .map((r) => `${Math.min(r.finding_a, r.finding_b)}-${Math.max(r.finding_a, r.finding_b)}`),
      );
      const relationsInput = selectedMembers
        .slice(1)
        .filter((id) => !existing.has(`${Math.min(anchor, id)}-${Math.max(anchor, id)}`))
        .map((id) => ({
          finding_a: anchor,
          finding_b: id,
          relation_kind: splitKind,
          direction: "none",
          rationale: splitRationale.trim(),
        }));
      const created = await api.splitFindingCase(caseId, {
        finding_ids: selectedMembers,
        relations: relationsInput,
      });
      toast.success(t("Split into issue #{id}", { id: created.id }));
      setSplitOpen(false);
      setSelectedMembers([]);
      router.push(`/function/findings/issue?id=${created.id}`);
    } catch (e) {
      toast.error(errText(e));
    } finally {
      setBusy("");
    }
  };

  return (
    <div className="flex h-full min-h-0 flex-col">
      <Tabs value={tab} onValueChange={(v) => setTab(v)} className="flex min-h-0 flex-1 flex-col gap-4">
        <header className="flex flex-col gap-3 rounded-lg border bg-card p-3 shadow-sm lg:p-4">
          <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1.5">
              <BackLink compact fallback="/function/findings?view=issues" label={t("Back to issues")} />
              <Separator
                orientation="vertical"
                className="mx-0.5 data-[orientation=vertical]:h-4 data-[orientation=vertical]:self-center"
              />
              <h1
                className="min-w-0 max-w-[42rem] truncate font-semibold text-base tracking-tight lg:text-lg"
                title={titleText}
              >
                {titleText}
              </h1>
              {data.severity ? <StatusBadge domain="severity" value={data.severity} dot /> : null}
              <Badge variant="secondary">{groupKindLabel(data.group_kind)}</Badge>
              <Badge variant="outline" className="font-mono text-muted-foreground text-xs tabular-nums">
                #{data.id}
              </Badge>
              {data.state === "dissolved" && <Badge variant="outline">{t("Dissolved")}</Badge>}
            </div>
            {data.state === "active" && (
              <div className="ml-auto flex flex-wrap items-center gap-2">
                <Button size="sm" variant="outline" onClick={() => setMergeOpen(true)} disabled={busy !== ""}>
                  {t("Add findings")}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => void run("recompute", () => api.recomputeFindingCase(caseId), t("Recomputed"))}
                  disabled={busy !== ""}
                >
                  <RefreshCwIcon className={busy === "recompute" ? "animate-spin" : undefined} />
                  {t("Recompute")}
                </Button>
                <Button size="sm" variant="outline" onClick={() => setDissolveOpen(true)} disabled={busy !== ""}>
                  <Trash2Icon /> {t("Dissolve issue")}
                </Button>
              </div>
            )}
          </div>

          {summaryText ? (
            <div className="flex flex-col gap-1">
              <p
                className={cn(
                  "whitespace-pre-wrap break-words text-muted-foreground text-sm leading-relaxed",
                  summaryLong && !summaryExpanded && "line-clamp-3",
                )}
              >
                {summaryText}
              </p>
              {summaryLong && (
                <button
                  type="button"
                  className="self-start font-medium text-primary text-xs hover:underline"
                  onClick={() => setSummaryExpandedId((cur) => (cur === data.id ? null : data.id))}
                >
                  {summaryExpanded ? t("Show less") : t("Show more")}
                </button>
              )}
            </div>
          ) : null}

          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-muted-foreground text-xs">
            <span className="inline-flex items-center gap-1">
              {t("Members")}
              <span className="font-medium text-foreground tabular-nums">{data.member_count ?? members.length}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              {t("Effective members")}
              <span className="font-medium text-foreground tabular-nums">
                {data.effective_member_count ?? members.length}
              </span>
            </span>
            <span className="inline-flex items-center gap-1">
              {t("Assets")}
              <span className="font-medium text-foreground tabular-nums">{data.asset_count ?? 0}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              {t("Tasks")}
              <span className="font-medium text-foreground tabular-nums">{data.task_count ?? 0}</span>
            </span>
            {data.last_seen_at ? (
              <span className="inline-flex items-center gap-1">
                {t("Last seen")}
                <span className="font-medium text-foreground tabular-nums">{fmtTime(data.last_seen_at)}</span>
              </span>
            ) : null}
          </div>

          <div className="no-scrollbar min-w-0 overflow-x-auto border-t pt-2">
            <TabsList>
              <TabsTrigger value="report">{t("Summary report")}</TabsTrigger>
              <TabsTrigger value="overview">{t("Overview")}</TabsTrigger>
              <TabsTrigger value="members">
                {t("Members")} ({members.length})
              </TabsTrigger>
              <TabsTrigger value="relations">
                {t("Relations")} ({relations.length})
              </TabsTrigger>
              <TabsTrigger value="events">{t("Events")}</TabsTrigger>
            </TabsList>
          </div>
        </header>

        <TabsContent value="report" className="mt-0 flex min-h-0 flex-1 flex-col gap-3">
          <Card className="gap-0">
            <CardHeader className="flex flex-wrap items-center gap-2 px-4 py-3">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge
                  variant={data.report_dirty ? "destructive" : data.report_status === "ready" ? "secondary" : "outline"}
                >
                  {data.report_dirty ? t("Outdated") : reportStatusLabel(data.report_status)}
                </Badge>
                <Badge variant="outline">{data.report_mode === "manual" ? t("Manual") : t("Auto")}</Badge>
                <Badge variant="outline">{t("Version {version}", { version: data.report_version ?? 0 })}</Badge>
              </div>
              <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
                {data.report_version > 0 && (
                  <>
                    <Button size="sm" variant="outline" onClick={toggleZh} disabled={translating}>
                      {translating ? <Spinner /> : null}
                      {translateZh ? t("View original") : t("View Chinese")}
                    </Button>
                    <Button size="sm" variant="outline" onClick={() => void openVersions()}>
                      <HistoryIcon /> {t("History")}
                    </Button>
                    <CopyButton text={reportText} variant="outline" size="sm" />
                  </>
                )}
                {data.state === "active" && (
                  <>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        setReportDraft(data.report ?? "");
                        setEditingReport(true);
                      }}
                      disabled={busy !== ""}
                    >
                      <PencilIcon /> {t("Edit")}
                    </Button>
                    <Button
                      size="sm"
                      onClick={() =>
                        void run("generate", () => api.generateFindingCaseReport(caseId), t("Report generation queued"))
                      }
                      disabled={busy !== "" || data.report_status === "queued" || data.report_status === "generating"}
                    >
                      <WandSparklesIcon /> {t("Generate report")}
                    </Button>
                    {data.report_mode === "manual" && (
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          void run(
                            "restore-auto",
                            () => api.restoreAutoFindingCaseReport(caseId),
                            t("Automatic updates restored"),
                          )
                        }
                        disabled={busy !== ""}
                      >
                        {t("Restore auto update")}
                      </Button>
                    )}
                  </>
                )}
              </div>
            </CardHeader>
            <CardContent className="flex flex-col gap-3 px-4 pb-4">
              {data.report_dirty && (
                <Alert>
                  <AlertDescription>
                    {t("Members or their reports changed since this report was generated.")}
                  </AlertDescription>
                </Alert>
              )}
              {data.report_last_error && (
                <Alert variant="destructive">
                  <AlertDescription>{data.report_last_error}</AlertDescription>
                </Alert>
              )}
              {data.report_mode === "manual" && (
                <p className="text-muted-foreground text-xs">
                  {t("Manual report is locked and will not be overwritten automatically.")}
                </p>
              )}
              {editingReport ? (
                <div className="flex flex-col gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-muted-foreground text-xs">{t("Report template")}</span>
                    <Select value={templateKey} onValueChange={(v) => setTemplateKey(v as ReportTemplateKey)}>
                      <SelectTrigger size="sm" className="w-44" aria-label={t("Report template")}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {REPORT_TEMPLATE_KEYS.map((key) => (
                          <SelectItem key={key} value={key}>
                            {templateLabel(key)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => setReportDraft((draft) => applyReportTemplate(draft, templateKey))}
                    >
                      {t("Insert template")}
                    </Button>
                  </div>
                  <Textarea
                    value={reportDraft}
                    onChange={(e) => setReportDraft(e.target.value)}
                    rows={18}
                    className="font-mono text-xs"
                  />
                  <div className="flex justify-end gap-2">
                    <Button size="sm" variant="outline" onClick={() => setEditingReport(false)}>
                      {t("Cancel")}
                    </Button>
                    <Button size="sm" onClick={() => void saveReport()} disabled={busy === "save-report"}>
                      {t("Save")}
                    </Button>
                  </div>
                </div>
              ) : reportText ? (
                <div className="scrollbar-soft max-h-[60vh] overflow-y-auto rounded-lg border p-4">
                  {translateZh && translating && !reportText ? (
                    <div className="flex min-h-24 items-center justify-center">
                      <Spinner />
                    </div>
                  ) : (
                    <Markdown text={reportText} />
                  )}
                </div>
              ) : (
                <p className="py-8 text-center text-muted-foreground text-sm">
                  {data.report_status === "queued" || data.report_status === "generating"
                    ? t("Generating the summary report…")
                    : t("No summary report yet. Generate one from the current members.")}
                </p>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="overview" className="mt-0 flex flex-col gap-3">
          <div className="grid gap-3 lg:grid-cols-3">
            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Metrics")}</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-2 px-4 pb-4 text-sm">
                <div className="flex justify-between">
                  <span className="text-muted-foreground">{t("Members")}</span>
                  <span className="tabular-nums">{data.member_count ?? members.length}</span>
                </div>
                <div className="flex justify-between">
                  <span className="text-muted-foreground">{t("Effective members")}</span>
                  <span className="tabular-nums">{data.effective_member_count ?? "-"}</span>
                </div>
                <div className="flex justify-between">
                  <span className="text-muted-foreground">{t("Assets")}</span>
                  <span className="tabular-nums">{data.asset_count ?? "-"}</span>
                </div>
                <div className="flex justify-between">
                  <span className="text-muted-foreground">{t("Tasks")}</span>
                  <span className="tabular-nums">{data.task_count ?? "-"}</span>
                </div>
                <div className="flex justify-between">
                  <span className="text-muted-foreground">{t("First seen")}</span>
                  <span className="tabular-nums">{fmtTime(data.first_seen_at)}</span>
                </div>
                <div className="flex justify-between">
                  <span className="text-muted-foreground">{t("Last seen")}</span>
                  <span className="tabular-nums">{fmtTime(data.last_seen_at)}</span>
                </div>
              </CardContent>
            </Card>

            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Severity")}</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-2 px-4 pb-4 text-sm">
                <div className="flex items-center gap-2">
                  {data.severity ? <StatusBadge domain="severity" value={data.severity} dot /> : null}
                  <Badge variant="outline">
                    {data.severity_mode === "combined_confirmed" ? t("Combined confirmed") : t("Derived max")}
                  </Badge>
                </div>
                {data.severity_rationale && <p className="text-muted-foreground text-xs">{data.severity_rationale}</p>}
                {data.severity_confirmed_by && (
                  <p className="text-muted-foreground text-xs">
                    {t("Confirmed by {name}", { name: data.severity_confirmed_by })}
                  </p>
                )}
                {data.state === "active" && (
                  <div className="mt-2 flex flex-col gap-2 border-t pt-2">
                    <div className="flex items-center gap-2">
                      <Select value={severity} onValueChange={(v) => setSeverity(v as Severity)}>
                        <SelectTrigger size="sm" className="w-28">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent position="popper" className="min-w-[8rem]">
                          <SelectGroup>
                            {SEVERITIES.map((s) => (
                              <StatusSelectItem key={s} value={s} tone={statusMeta("severity", s).tone}>
                                {statusMeta("severity", s).label}
                              </StatusSelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={busy !== "" || !severityRationale.trim()}
                        onClick={() =>
                          void run(
                            "severity-confirm",
                            () =>
                              api.confirmFindingCaseSeverity(caseId, {
                                severity,
                                rationale: severityRationale.trim(),
                              }),
                            t("Severity confirmed"),
                          )
                        }
                      >
                        {t("Confirm combined severity")}
                      </Button>
                    </div>
                    <Textarea
                      value={severityRationale}
                      onChange={(e) => setSeverityRationale(e.target.value)}
                      rows={2}
                      placeholder={t("Explain why the combined severity is higher than any single finding")}
                    />
                    {data.severity_mode === "combined_confirmed" && (
                      <Button
                        size="sm"
                        variant="ghost"
                        className="self-start"
                        disabled={busy !== ""}
                        onClick={() =>
                          void run(
                            "severity-reset",
                            () => api.resetFindingCaseSeverity(caseId),
                            t("Severity confirmation revoked"),
                          )
                        }
                      >
                        {t("Revoke confirmation")}
                      </Button>
                    )}
                  </div>
                )}
              </CardContent>
            </Card>

            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Details")}</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-2 px-4 pb-4 text-sm">
                <div className="flex justify-between gap-2">
                  <span className="text-muted-foreground">{t("Issue")}</span>
                  <span className="tabular-nums">#{data.id}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-muted-foreground">{t("Group kind")}</span>
                  <span>{groupKindLabel(data.group_kind)}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-muted-foreground">{t("Created")}</span>
                  <span className="tabular-nums">{fmtTime(data.created_at)}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-muted-foreground">{t("Updated")}</span>
                  <span className="tabular-nums">{fmtTime(data.updated_at)}</span>
                </div>
                {data.relation_summary && <p className="text-muted-foreground text-xs">{data.relation_summary}</p>}
              </CardContent>
            </Card>
          </div>

          <div className="grid gap-3 lg:grid-cols-2">
            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Affected assets")}</CardTitle>
              </CardHeader>
              <CardContent className="px-4 pb-4">
                {assetTreeLoading ? (
                  <div className="flex min-h-16 items-center justify-center">
                    <Spinner />
                  </div>
                ) : !assetTree || assetTree.nodes.length === 0 ? (
                  <p className="py-4 text-center text-muted-foreground text-sm">{t("No asset links yet")}</p>
                ) : (
                  <div className="scrollbar-soft flex max-h-64 flex-col gap-0.5 overflow-y-auto pr-1">
                    {flattenAssetTree(assetTree.nodes).map(({ node, depth }) => (
                      <div
                        key={node.key}
                        className="flex items-center gap-2 rounded px-1 py-1 text-xs hover:bg-muted/40"
                        style={{ paddingLeft: 4 + depth * 14 }}
                        title={node.label}
                      >
                        <Badge variant="outline" className="shrink-0">
                          {node.kind}
                        </Badge>
                        <span className="min-w-0 flex-1 truncate">{node.label}</span>
                        <span className="text-muted-foreground tabular-nums">{node.total}</span>
                      </div>
                    ))}
                    {assetTree.truncated && (
                      <p className="pt-1 text-[11px] text-muted-foreground">
                        {t("Truncated to the most relevant levels")}
                      </p>
                    )}
                  </div>
                )}
              </CardContent>
            </Card>

            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Timeline")}</CardTitle>
              </CardHeader>
              <CardContent className="px-4 pb-4">
                {(data.events ?? []).length === 0 ? (
                  <p className="py-4 text-center text-muted-foreground text-sm">{t("No events recorded")}</p>
                ) : (
                  <ol className="scrollbar-soft ml-1 flex max-h-64 flex-col gap-0 overflow-y-auto border-l pl-4">
                    {[...(data.events ?? [])]
                      .sort((a, b) => a.created_at.localeCompare(b.created_at))
                      .map((ev) => (
                        <li key={ev.id} className="relative pb-3 last:pb-0">
                          <span className="absolute top-1 -left-[21px] size-2.5 rounded-full bg-primary ring-2 ring-background" />
                          <div className="flex flex-wrap items-center gap-2 text-xs">
                            <Badge variant="outline">{ev.event_type}</Badge>
                            <span className="text-muted-foreground">{ev.actor || "-"}</span>
                            <span className="ml-auto text-muted-foreground tabular-nums">{fmtTime(ev.created_at)}</span>
                          </div>
                          {ev.detail && Object.keys(ev.detail).length > 0 && (
                            <p className="mt-1 truncate text-[11px] text-muted-foreground">
                              {JSON.stringify(ev.detail)}
                            </p>
                          )}
                        </li>
                      ))}
                  </ol>
                )}
              </CardContent>
            </Card>
          </div>

          {data.state === "active" && (
            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Basic information")}</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3 px-4 pb-4">
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="issue-title">{t("Title")}</FieldLabel>
                    <InputGroup>
                      <InputGroupInput
                        id="issue-title"
                        value={metaDraft.title}
                        onChange={(e) => setMetaDraft((d) => ({ ...d, title: e.target.value }))}
                      />
                    </InputGroup>
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="issue-summary">{t("Summary")}</FieldLabel>
                    <Textarea
                      id="issue-summary"
                      value={metaDraft.summary}
                      onChange={(e) => setMetaDraft((d) => ({ ...d, summary: e.target.value }))}
                      rows={2}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="issue-root-cause">{t("Root cause")}</FieldLabel>
                    <Textarea
                      id="issue-root-cause"
                      value={metaDraft.root_cause}
                      onChange={(e) => setMetaDraft((d) => ({ ...d, root_cause: e.target.value }))}
                      rows={2}
                    />
                  </Field>
                </FieldGroup>
                <div className="flex justify-end">
                  <Button size="sm" onClick={() => void saveMeta()} disabled={savingMeta}>
                    {savingMeta ? <Spinner /> : null}
                    {t("Save")}
                  </Button>
                </div>
              </CardContent>
            </Card>
          )}
        </TabsContent>

        <TabsContent value="members" className="mt-0">
          {data.state === "active" && members.length > 2 && (
            <div className="mb-2 flex items-center gap-2">
              <span className="text-muted-foreground text-xs">
                {t("{count} selected", { count: selectedMembers.length })}
              </span>
              <Button
                size="sm"
                variant="outline"
                className="ml-auto"
                disabled={selectedMembers.length < 2 || busy !== ""}
                onClick={() => {
                  setSplitKind("same_root_cause");
                  setSplitRationale("");
                  setSplitOpen(true);
                }}
              >
                {t("Split selected")}
              </Button>
            </div>
          )}
          <Card className="gap-0 overflow-hidden py-0">
            <div className="scrollbar-soft overflow-x-auto">
              <table className="w-full text-sm">
                <thead className="bg-muted/50 text-muted-foreground text-xs">
                  <tr>
                    {data.state === "active" && members.length > 2 && <th className="w-8 px-3 py-2" />}
                    <th className="px-3 py-2 text-left font-medium">ID</th>
                    <th className="px-3 py-2 text-left font-medium">{t("Name")}</th>
                    <th className="px-3 py-2 text-left font-medium">{t("Severity")}</th>
                    <th className="px-3 py-2 text-left font-medium">{t("Status")}</th>
                    <th className="px-3 py-2 text-left font-medium">{t("Verification")}</th>
                    <th className="px-3 py-2 text-right font-medium">{t("Actions")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {members.map((m) => (
                    <tr key={m.finding_id}>
                      {data.state === "active" && members.length > 2 && (
                        <td className="px-3 py-2">
                          <Checkbox
                            checked={selectedMembers.includes(m.finding_id)}
                            onCheckedChange={(checked) =>
                              setSelectedMembers((prev) =>
                                checked ? [...prev, m.finding_id] : prev.filter((x) => x !== m.finding_id),
                              )
                            }
                            aria-label={`#${m.finding_id}`}
                          />
                        </td>
                      )}
                      <td className="px-3 py-2 tabular-nums">
                        <Link
                          href={`/function/findings/detail?id=${m.finding_id}`}
                          className="text-primary hover:underline"
                        >
                          #{m.finding_id}
                        </Link>
                      </td>
                      <td className="px-3 py-2">
                        <div className="max-w-md truncate" title={m.name || m.vulnclass}>
                          {m.name || m.vulnclass || "-"}
                        </div>
                        <div className="text-muted-foreground text-xs">{m.vulnclass}</div>
                      </td>
                      <td className="px-3 py-2">
                        <StatusBadge domain="severity" value={m.severity} dot />
                      </td>
                      <td className="px-3 py-2">{m.status}</td>
                      <td className="px-3 py-2">{m.verification_status || "-"}</td>
                      <td className="px-3 py-2 text-right">
                        {data.state === "active" && members.length > 2 && (
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => {
                              setDetachTarget({ id: m.finding_id, name: m.name || m.vulnclass });
                              setDetachReason("");
                            }}
                          >
                            {t("Remove")}
                          </Button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        </TabsContent>

        <TabsContent value="relations" className="mt-0 flex flex-col gap-3">
          {members.length > 0 && (relations.length > 0 || members.length >= 2) && (
            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Relation graph")}</CardTitle>
              </CardHeader>
              <CardContent className="px-4 pb-4">
                <RelationGraph members={members} relations={relations} />
              </CardContent>
            </Card>
          )}
          <Card className="gap-0 overflow-hidden py-0">
            <div className="scrollbar-soft overflow-x-auto">
              <table className="w-full text-sm">
                <thead className="bg-muted/50 text-muted-foreground text-xs">
                  <tr>
                    <th className="px-3 py-2 text-left font-medium">{t("Relation type")}</th>
                    <th className="px-3 py-2 text-left font-medium">{t("Findings")}</th>
                    <th className="px-3 py-2 text-left font-medium">{t("Rationale")}</th>
                    <th className="px-3 py-2 text-left font-medium">{t("Source")}</th>
                    <th className="px-3 py-2 text-right font-medium">{t("Actions")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {relations.map((r) => (
                    <tr key={r.id}>
                      <td className="px-3 py-2">
                        <Badge variant="outline">{relationKindLabel(r.relation_kind)}</Badge>
                      </td>
                      <td className="px-3 py-2 tabular-nums">
                        #{r.finding_a} → #{r.finding_b}
                      </td>
                      <td className="px-3 py-2">
                        <div className="max-w-md whitespace-pre-wrap break-words text-muted-foreground text-xs">
                          {r.rationale || "-"}
                        </div>
                      </td>
                      <td className="px-3 py-2 text-xs">{r.source}</td>
                      <td className="px-3 py-2 text-right">
                        {data.state === "active" && r.relation_kind !== "fingerprint_duplicate" && (
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={busy !== ""}
                            onClick={() =>
                              void run(
                                `rel-del-${r.id}`,
                                () => api.removeFindingCaseRelation(caseId, r.id),
                                t("Relation removed"),
                              )
                            }
                          >
                            {t("Delete")}
                          </Button>
                        )}
                      </td>
                    </tr>
                  ))}
                  {relations.length === 0 && (
                    <tr>
                      <td colSpan={5} className="px-3 py-6 text-center text-muted-foreground text-sm">
                        {t("No relations recorded")}
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </Card>

          {data.state === "active" && members.length >= 2 && (
            <Card className="gap-0">
              <CardHeader className="px-4 py-3">
                <CardTitle className="text-sm">{t("Add relation")}</CardTitle>
              </CardHeader>
              <CardContent className="grid gap-3 px-4 pb-4 sm:grid-cols-2 lg:grid-cols-4">
                <Select
                  value={relationDraft.finding_a}
                  onValueChange={(v) => setRelationDraft((d) => ({ ...d, finding_a: v }))}
                >
                  <SelectTrigger>
                    <SelectValue placeholder={t("First finding")} />
                  </SelectTrigger>
                  <SelectContent>
                    {members.map((m) => (
                      <SelectItem key={m.finding_id} value={String(m.finding_id)}>
                        #{m.finding_id} {m.name || m.vulnclass}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Select
                  value={relationDraft.finding_b}
                  onValueChange={(v) => setRelationDraft((d) => ({ ...d, finding_b: v }))}
                >
                  <SelectTrigger>
                    <SelectValue placeholder={t("Second finding")} />
                  </SelectTrigger>
                  <SelectContent>
                    {members.map((m) => (
                      <SelectItem key={m.finding_id} value={String(m.finding_id)}>
                        #{m.finding_id} {m.name || m.vulnclass}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Select
                  value={relationDraft.relation_kind}
                  onValueChange={(v) => setRelationDraft((d) => ({ ...d, relation_kind: v }))}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {MANUAL_RELATION_KINDS.map((k) => (
                      <SelectItem key={k} value={k}>
                        {relationKindLabel(k)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Textarea
                  value={relationDraft.rationale}
                  onChange={(e) => setRelationDraft((d) => ({ ...d, rationale: e.target.value }))}
                  rows={1}
                  placeholder={t("Rationale")}
                />
                <div className="sm:col-span-2 lg:col-span-4 lg:flex lg:justify-end">
                  <Button size="sm" onClick={() => void submitRelation()} disabled={busy !== ""}>
                    {t("Add relation")}
                  </Button>
                </div>
              </CardContent>
            </Card>
          )}
        </TabsContent>

        <TabsContent value="events" className="mt-0">
          <Card className="gap-0">
            <CardContent className="flex flex-col gap-2 px-4 py-3">
              {(data.events ?? []).length === 0 ? (
                <p className="py-4 text-center text-muted-foreground text-sm">{t("No events recorded")}</p>
              ) : (
                (data.events ?? []).map((ev) => (
                  <div
                    key={ev.id}
                    className="flex flex-wrap items-center gap-2 border-b py-1.5 text-sm last:border-b-0"
                  >
                    <Badge variant="outline">{ev.event_type}</Badge>
                    <span className="text-muted-foreground text-xs">{ev.actor || "-"}</span>
                    <span className="ml-auto text-muted-foreground text-xs tabular-nums">{fmtTime(ev.created_at)}</span>
                  </div>
                ))
              )}
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      <IssueMergeDialog
        open={mergeOpen}
        onOpenChange={setMergeOpen}
        targetCase={data}
        onDone={(c) => {
          setData(c);
          toast.success(t("Findings added to issue"));
        }}
      />

      <Dialog
        open={versionsOpen}
        onOpenChange={(open) => {
          setVersionsOpen(open);
          if (!open) setVersionPreview(null);
        }}
      >
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{t("Report history")}</DialogTitle>
            <DialogDescription>{t("Each save and generation creates an immutable version.")}</DialogDescription>
          </DialogHeader>
          <div className="grid max-h-[60vh] gap-3 overflow-y-auto sm:grid-cols-[16rem_minmax(0,1fr)]">
            <div className="flex flex-col divide-y rounded-lg border">
              {versions.length === 0 ? (
                <p className="px-3 py-4 text-center text-muted-foreground text-xs">{t("No versions yet")}</p>
              ) : (
                versions.map((v) => (
                  <button
                    key={`${v.id}-${v.version}`}
                    type="button"
                    className="flex flex-col gap-0.5 px-3 py-2 text-left text-xs hover:bg-muted/50"
                    onClick={() => void previewVersion(v.version)}
                  >
                    <span className="font-medium">
                      {t("Version {version}", { version: v.version })} · {v.generator || v.created_by || "-"}
                    </span>
                    <span className="text-muted-foreground tabular-nums">{fmtTime(v.created_at)}</span>
                  </button>
                ))
              )}
            </div>
            <div className="scrollbar-soft max-h-[50vh] overflow-y-auto rounded-lg border p-3">
              {versionPreview ? (
                <div className="flex flex-col gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="outline">{t("Version {version}", { version: versionPreview.version })}</Badge>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy !== "" || data.state !== "active"}
                      onClick={() =>
                        void run(
                          "restore-version",
                          async () => {
                            await api.restoreFindingCaseReportVersion(caseId, versionPreview.version);
                            setVersionsOpen(false);
                          },
                          t("Version restored"),
                        )
                      }
                    >
                      {t("Restore this version")}
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy !== ""}
                      onClick={() => void compareVersionWithCurrent(versionPreview.version)}
                    >
                      {t("Compare with current")}
                    </Button>
                  </div>
                  {versionDiff && versionDiff.version === versionPreview.version ? (
                    <div className="flex flex-col gap-1">
                      {!hasReportDiff(versionDiff.lines) && (
                        <p className="text-muted-foreground text-xs">{t("No diff")}</p>
                      )}
                      <div className="scrollbar-soft max-h-[50vh] overflow-auto rounded border font-mono text-[11px] leading-5">
                        {diffRows.map((line) => (
                          <div key={line.rowKey} className={diffRowClass(line.kind)}>
                            <span className="inline-block w-5 shrink-0 select-none text-center">
                              {diffRowPrefix(line.kind)}
                            </span>
                            <span className="whitespace-pre-wrap break-words">{line.text || " "}</span>
                          </div>
                        ))}
                      </div>
                    </div>
                  ) : (
                    <Markdown text={(translateZh ? versionPreview.report_zh : "") || versionPreview.report || ""} />
                  )}
                </div>
              ) : (
                <p className="py-8 text-center text-muted-foreground text-xs">{t("Pick a version to preview")}</p>
              )}
            </div>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={detachTarget !== null} onOpenChange={(open) => !open && setDetachTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("Remove finding from issue")}</DialogTitle>
            <DialogDescription>
              {t(
                "The finding itself is kept; removing it records a permanent block between the removed finding and the remaining members.",
              )}
            </DialogDescription>
          </DialogHeader>
          <p className="text-sm">
            #{detachTarget?.id} {detachTarget?.name}
          </p>
          <Textarea
            value={detachReason}
            onChange={(e) => setDetachReason(e.target.value)}
            rows={3}
            placeholder={t("Reason (required)")}
          />
          <DialogFooter>
            <Button variant="outline" onClick={() => setDetachTarget(null)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitDetach()} disabled={busy !== "" || !detachReason.trim()}>
              {t("Remove")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={splitOpen} onOpenChange={setSplitOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("Split issue")}</DialogTitle>
            <DialogDescription>
              {t("Selected members move into a new issue. Relations inside the selection are kept.")}
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel>{t("Relation type")}</FieldLabel>
              <Select value={splitKind} onValueChange={(v) => setSplitKind(v as typeof splitKind)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {MANUAL_RELATION_KINDS.map((k) => (
                    <SelectItem key={k} value={k}>
                      {relationKindLabel(k)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="issue-split-rationale">
                {splitKind === "same_root_cause" ? t("Rationale") : t("Rationale (required)")}
              </FieldLabel>
              <Textarea
                id="issue-split-rationale"
                value={splitRationale}
                onChange={(e) => setSplitRationale(e.target.value)}
                rows={3}
                placeholder={t("Explain the evidence that links these findings")}
              />
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => setSplitOpen(false)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitSplit()} disabled={busy === "split" || selectedMembers.length < 2}>
              {t("Split selected")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={dissolveOpen} onOpenChange={setDissolveOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("Dissolve issue")}</DialogTitle>
            <DialogDescription>
              {t("Members and relations are released; findings are kept. This cannot be undone.")}
            </DialogDescription>
          </DialogHeader>
          <Textarea
            value={dissolveReason}
            onChange={(e) => setDissolveReason(e.target.value)}
            rows={3}
            placeholder={t("Reason (required)")}
          />
          <DialogFooter>
            <Button variant="outline" onClick={() => setDissolveOpen(false)}>
              {t("Cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => void submitDissolve()}
              disabled={busy !== "" || !dissolveReason.trim()}
            >
              {t("Dissolve issue")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

// useSearchParams must sit under a Suspense boundary for static export.
export default function FindingIssuePage() {
  return (
    <React.Suspense fallback={null}>
      <IssueDetailInner />
    </React.Suspense>
  );
}
