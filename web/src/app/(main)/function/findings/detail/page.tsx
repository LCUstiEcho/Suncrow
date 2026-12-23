"use client";

import * as React from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { ArrowUpRightIcon, ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";

import { AssetRefBadges } from "@/components/asset-ref-badges";
import { BackLink } from "@/components/back-link";
import { CopyButton } from "@/components/copy-button";
import { FindingRetestPanel } from "@/components/finding-retest-panel";
import { FindingTrafficPanel } from "@/components/finding-traffic-panel";
import { Markdown } from "@/components/markdown";
import { PageHeader } from "@/components/page-header";
import { StatusBadge } from "@/components/status-badge";
import { StatusSelectItem } from "@/components/status-select-item";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useQueryState } from "@/hooks/use-query-state";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { ApiError } from "@/lib/api-fetch";
import { findingReturnHref } from "@/lib/navigation";
import { statusMeta } from "@/lib/status";
import type { Finding, FindingReportState, FindingStatus, Severity } from "@/lib/types";
import { useAuth } from "@/providers/auth-provider";

import { useFindingReportLanguage } from "../_components/finding-report-language";
import { FindingReportLanguageToggle } from "../_components/finding-report-language-toggle";
import {
  FINDING_REPORT_STATES,
  REPORT_STATE_META,
  ReportStateBadge,
  VerificationBadge,
} from "../_components/findings-table";
import { FindingCasePanel } from "./finding-case-panel";
import { FindingLineageView } from "./lineage";

const SEVERITIES: Severity[] = ["critical", "high", "medium", "low"];
const FINDING_STATUSES: FindingStatus[] = [
  "pending",
  "in_progress",
  "confirmed",
  "resolved",
  "fixed",
  "false_positive",
  "ignored",
  "duplicate",
  "risk_accepted",
];

function fmtTime(ts: string) {
  return new Date(ts).toLocaleString(intlLocale);
}

// FieldRow is one label/value line in the right-hand status panel.
function FieldRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-start justify-between gap-3 py-2.5">
      <span className="shrink-0 pt-0.5 text-xs text-muted-foreground">{label}</span>
      <div className="flex min-w-0 flex-col items-end gap-1 text-right text-sm">{children}</div>
    </div>
  );
}

function FindingDetailInner() {
  const searchParams = useSearchParams();
  const { can } = useAuth();
  const canOperate = can("operate");
  const id = searchParams.get("id") ?? "";
  const backHref = findingReturnHref(searchParams.get("from_task") ?? searchParams.get("context_task"));
  const contextTaskId = searchParams.get("context_task") ?? "";
  const [finding, setFinding] = React.useState<Finding | null>(null);
  const [loaded, setLoaded] = React.useState(false);
  const [tab, setTab] = useQueryState("tab", "overview", ["overview", "lineage"]);
  const {
    language: preferredReportLanguage,
    following: reportLanguageFollowsInterface,
    selectLanguage: selectReportLanguage,
    followInterface: followReportLanguageInterface,
  } = useFindingReportLanguage(id);
  const reportKey = `${id}\n${finding?.report ?? ""}`;
  const [translationState, setTranslationState] = React.useState({
    key: "",
    zh: "",
    loading: false,
    error: "",
  });
  const translation =
    translationState.key === reportKey ? translationState : { key: reportKey, zh: "", loading: false, error: "" };
  const findingRequestID = React.useRef(0);
  const activeFindingId = React.useRef(id);
  const translationInflight = React.useRef("");
  const conflictRetryKey = React.useRef("");

  const load = React.useCallback(() => {
    const requestID = ++findingRequestID.current;
    if (!id) {
      setLoaded(true);
      return;
    }
    api
      .getFinding(id, contextTaskId || undefined)
      .then((f) => {
        if (requestID !== findingRequestID.current) return;
        setFinding(f);
        const nextKey = `${id}\n${f.report ?? ""}`;
        setTranslationState((prev) => {
          if (prev.key !== nextKey) {
            return { key: nextKey, zh: f.report_zh ?? "", loading: false, error: "" };
          }
          const zh = f.report_zh?.trim() ? f.report_zh : prev.zh;
          return {
            ...prev,
            zh,
            loading: zh ? false : prev.loading,
            error: zh ? "" : prev.error,
          };
        });
      })
      .catch(() => {
        if (requestID === findingRequestID.current) setFinding(null);
      })
      .finally(() => {
        if (requestID === findingRequestID.current) setLoaded(true);
      });
  }, [contextTaskId, id]);
  React.useEffect(() => {
    activeFindingId.current = id;
    setFinding(null);
    setLoaded(false);
    setTranslationState({ key: "", zh: "", loading: false, error: "" });
    translationInflight.current = "";
    conflictRetryKey.current = "";
    load();
  }, [id, load]);

  const ensureReportZh = React.useCallback(async () => {
    const source = finding?.report ?? "";
    if (!id || !source.trim() || finding?.report_stale) return;
    const requestKey = `${id}\n${source}`;
    if (translationInflight.current === requestKey) return;
    translationInflight.current = requestKey;
    setTranslationState({ key: requestKey, zh: "", loading: true, error: "" });
    try {
      const result = await api.ensureFindingReportZH(id);
      if (activeFindingId.current !== id) return;
      if (conflictRetryKey.current === requestKey) conflictRetryKey.current = "";
      setTranslationState((prev) =>
        prev.key === requestKey ? { key: requestKey, zh: result.report_zh, loading: false, error: "" } : prev,
      );
      setFinding((cur) => (cur && (cur.report ?? "") === source ? { ...cur, report_zh: result.report_zh } : cur));
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && conflictRetryKey.current !== requestKey) {
        conflictRetryKey.current = requestKey;
        try {
          const fresh = await api.getFinding(id, contextTaskId || undefined);
          if (activeFindingId.current !== id) return;
          if ((fresh.report ?? "") === source && !fresh.report_zh?.trim()) {
            setTranslationState((prev) =>
              prev.key === requestKey ? { ...prev, loading: false, error: (e as Error).message } : prev,
            );
          } else {
            const nextKey = `${id}\n${fresh.report ?? ""}`;
            setFinding(fresh);
            setTranslationState({
              key: nextKey,
              zh: fresh.report_zh ?? "",
              loading: false,
              error: "",
            });
          }
        } catch (reloadError) {
          setTranslationState((prev) =>
            prev.key === requestKey ? { ...prev, loading: false, error: (reloadError as Error).message } : prev,
          );
        }
        return;
      }
      if (activeFindingId.current !== id) return;
      setTranslationState((prev) =>
        prev.key === requestKey ? { ...prev, loading: false, error: (e as Error).message } : prev,
      );
    } finally {
      if (translationInflight.current === requestKey) translationInflight.current = "";
    }
  }, [contextTaskId, finding?.report, finding?.report_stale, id]);

  const canTranslateReport = Boolean(finding?.report?.trim()) && !finding?.report_stale;
  const reportLang = preferredReportLanguage === "zh" && canTranslateReport ? "zh" : "en";
  React.useEffect(() => {
    if (!canTranslateReport || reportLang !== "zh" || translation.zh || translation.loading || translation.error) {
      return;
    }
    void ensureReportZh();
  }, [canTranslateReport, ensureReportZh, reportLang, translation.error, translation.loading, translation.zh]);

  const changeSeverity = React.useCallback(
    async (next: Severity) => {
      if (!finding || finding.inherited || next === finding.severity) return;
      const prev = finding.severity;
      setFinding({ ...finding, severity: next });
      try {
        const updated = await api.setFindingSeverity(id, next);
        setFinding(updated);
        toast.success(t('Severity changed to "{label}"', { label: statusMeta("severity", next).label }));
      } catch (e) {
        setFinding((cur) => (cur ? { ...cur, severity: prev } : cur));
        toast.error(t("Update failed: {error}", { error: (e as Error).message }));
      }
    },
    [finding, id],
  );

  const changeStatus = React.useCallback(
    async (next: FindingStatus) => {
      if (!finding || finding.inherited || next === finding.status) return;
      const prev = finding.status;
      setFinding({ ...finding, status: next });
      try {
        const updated = await api.setFindingStatus(id, next);
        setFinding(updated);
        toast.success(t('Status changed to "{label}"', { label: statusMeta("finding", next).label }));
      } catch (e) {
        setFinding((cur) => (cur ? { ...cur, status: prev } : cur));
        toast.error(t("Update failed: {error}", { error: (e as Error).message }));
      }
    },
    [finding, id],
  );

  const changeReportState = React.useCallback(
    async (next: FindingReportState) => {
      if (!finding || finding.inherited || next === (finding.report_state ?? "none")) return;
      const prev = finding.report_state ?? "none";
      setFinding({ ...finding, report_state: next });
      try {
        const updated = await api.setFindingReportState(id, next);
        setFinding(updated);
        toast.success(t('Report stage changed to "{label}"', { label: REPORT_STATE_META[next].label }));
      } catch (e) {
        setFinding((cur) => (cur ? { ...cur, report_state: prev } : cur));
        toast.error(t("Update failed: {error}", { error: (e as Error).message }));
      }
    },
    [finding, id],
  );

  if (!finding) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 p-10 text-center">
        <p className="text-muted-foreground">{loaded ? t("Finding {id} not found", { id }) : t("Loading…")}</p>
        {loaded && <BackLink fallback={backHref} label={t("Back to findings")} />}
      </div>
    );
  }

  const title = finding.name || finding.vulnclass || t("Uncategorized");
  let reportContent: React.ReactNode;
  if (!finding.report) {
    reportContent = <p className="text-muted-foreground text-sm">{t("No detailed report yet.")}</p>;
  } else if (reportLang === "en") {
    reportContent = <Markdown text={finding.report} />;
  } else if (translation.zh) {
    reportContent = <Markdown text={translation.zh} />;
  } else if (translation.loading) {
    reportContent = (
      <div className="flex flex-col gap-3">
        <div role="status" aria-live="polite" className="flex items-center gap-2 py-2 text-muted-foreground text-sm">
          <Spinner className="size-4" />
          {t("Generating Chinese report…")}
        </div>
        <Markdown text={finding.report} />
      </div>
    );
  } else if (translation.error) {
    reportContent = (
      <div className="flex flex-col gap-3">
        <div className="flex flex-col items-start gap-2 py-2">
          <p className="text-destructive text-sm">
            {t("Failed to generate the Chinese report: {error}", { error: translation.error })}
          </p>
          <Button type="button" variant="outline" size="sm" onClick={() => void ensureReportZh()}>
            {t("Retry")}
          </Button>
        </div>
        <Markdown text={finding.report} />
      </div>
    );
  } else {
    reportContent = <Markdown text={finding.report} />;
  }

  return (
    <Tabs value={tab} onValueChange={setTab} className="flex h-full min-h-0 flex-1 flex-col gap-4 overflow-hidden">
      <PageHeader className="shrink-0" title={t("Findings")} description={t("Cross-task vulnerability overview")} />

      {/* Finding-specific context and controls: pinned above the scrolling body */}
      <header className="flex shrink-0 flex-col gap-2 rounded-lg border bg-background/95 p-3 shadow-sm lg:p-4">
        <div className="flex min-w-0 items-center gap-1.5">
          <BackLink compact fallback={backHref} label={t("Back to findings")} />
          <Separator
            orientation="vertical"
            className="mx-1 data-[orientation=vertical]:h-4 data-[orientation=vertical]:self-center"
          />
          <ShieldAlertIcon className="size-4 text-muted-foreground" />
          <h1 className="min-w-0 flex-1 truncate text-sm font-semibold" title={title}>
            {title}
          </h1>
          <code className="hidden shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground md:inline">
            #{finding.id}
          </code>
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <StatusBadge domain="severity" value={finding.severity} dot />
          <StatusBadge domain="finding" value={finding.status} dot />
          <ReportStateBadge state={finding.report_state} />
          <VerificationBadge finding={finding} />
          {finding.finding_case_id && (
            <Link href={`/function/findings/issue?id=${finding.finding_case_id}`}>
              <Badge variant="secondary">{t("Issue #{id}", { id: finding.finding_case_id })}</Badge>
            </Link>
          )}
          {finding.inherited && finding.source_task_id && (
            <Badge variant="outline">{t("Source task #{id} · read-only", { id: finding.source_task_id })}</Badge>
          )}
          <TabsList className="ml-auto">
            <TabsTrigger value="overview">{t("Overview")}</TabsTrigger>
            <TabsTrigger value="lineage">{t("Exploration graph")}</TabsTrigger>
          </TabsList>
        </div>
      </header>

      {/* Tab content: only the body below the header scrolls */}
      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        {/* Overview: left (digest + evidence) / right (status panel) */}
        <TabsContent value="overview" className="mt-0 flex min-h-0 flex-1 flex-col">
          <div className="grid min-h-0 flex-1 gap-4 overflow-y-auto overscroll-contain lg:grid-cols-3 lg:grid-rows-[minmax(0,1fr)] lg:overflow-hidden">
            {/* Left column: the only scrolling column on wide screens */}
            <div className="scrollbar-soft flex flex-col gap-4 lg:col-span-2 lg:min-h-0 lg:overflow-y-auto lg:overscroll-contain lg:pr-1 [&>*]:shrink-0">
              <Card>
                <CardHeader>
                  <CardTitle className="text-sm">{t("Digest")}</CardTitle>
                </CardHeader>
                <CardContent>
                  <p className="text-sm leading-relaxed whitespace-pre-wrap">{finding.summary || t("(no digest)")}</p>
                </CardContent>
              </Card>
              <FindingCasePanel
                finding={finding}
                taskId={contextTaskId || finding.task_id}
                canOperate={canOperate}
                readOnly={finding.inherited}
                onChanged={load}
              />
              <FindingRetestPanel key={id} findingId={id} readOnly={finding.inherited} onCompleted={load} />
              <Card>
                <CardHeader>
                  <CardTitle className="text-sm">{t("Evidence / PoC")}</CardTitle>
                </CardHeader>
                <CardContent>
                  {finding.evidence ? (
                    <pre className="max-h-[46vh] overflow-auto rounded-md bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
                      {finding.evidence}
                    </pre>
                  ) : (
                    <p className="text-sm text-muted-foreground">{t("(no evidence)")}</p>
                  )}
                </CardContent>
              </Card>
              {finding.counterevidence?.trim() && (
                <Card>
                  <CardHeader>
                    <CardTitle className="text-sm">{t("Counterevidence")}</CardTitle>
                  </CardHeader>
                  <CardContent>
                    <p className="text-sm leading-relaxed whitespace-pre-wrap">{finding.counterevidence}</p>
                  </CardContent>
                </Card>
              )}
              {finding.confidence_rationale?.trim() && (
                <Card>
                  <CardHeader>
                    <CardTitle className="text-sm">{t("Confidence rationale")}</CardTitle>
                  </CardHeader>
                  <CardContent>
                    <p className="text-sm leading-relaxed whitespace-pre-wrap">{finding.confidence_rationale}</p>
                  </CardContent>
                </Card>
              )}
              <FindingTrafficPanel
                key={id}
                findingId={id}
                contextTask={contextTaskId || undefined}
                readOnly={finding.inherited}
                onChanged={load}
              />
              {/* Below evidence: detailed report (rendered Markdown) */}
              <Card>
                <CardHeader className="grid-cols-[1fr_auto] items-center gap-2">
                  <CardTitle className="text-sm">{t("Detailed report")}</CardTitle>
                  <div className="flex items-center gap-2">
                    {canTranslateReport && (
                      <>
                        {!reportLanguageFollowsInterface && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-[11px]"
                            onClick={followReportLanguageInterface}
                            title={t("Report language")}
                          >
                            {t("Auto")}
                          </Button>
                        )}
                        <FindingReportLanguageToggle value={reportLang} onValueChange={selectReportLanguage} />
                      </>
                    )}
                    {(finding.report || translation.zh) && (
                      <CopyButton
                        text={reportLang === "zh" && translation.zh ? translation.zh : (finding.report ?? "")}
                        successMessage={t("Detailed report copied")}
                      />
                    )}
                  </div>
                </CardHeader>
                <CardContent>
                  {finding.report_stale ? (
                    <Alert>
                      <AlertDescription>
                        {t("Traffic evidence has changed; the detailed report is pending an update.")}
                      </AlertDescription>
                    </Alert>
                  ) : null}
                  {reportContent}
                </CardContent>
              </Card>
            </div>

            {/* Right column: status panel stays put beside the scrolling digest */}
            <div className="scrollbar-soft lg:min-h-0 lg:overflow-y-auto lg:overscroll-contain">
              <Card className="h-fit">
                <CardHeader>
                  <CardTitle className="text-sm">{t("Status")}</CardTitle>
                </CardHeader>
                <CardContent className="divide-y">
                  {/* Vulnerability ID */}
                  <FieldRow label={t("Vulnerability ID")}>
                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground">
                      #{finding.id}
                    </code>
                  </FieldRow>

                  {/* Severity */}
                  <FieldRow label={t("Severity")}>
                    {finding.inherited ? (
                      <StatusBadge domain="severity" value={finding.severity} dot />
                    ) : (
                      <Select value={finding.severity} onValueChange={(v) => changeSeverity(v as Severity)}>
                        <SelectTrigger
                          size="sm"
                          className="h-7 w-fit justify-center border-none bg-transparent px-1 shadow-none hover:bg-transparent focus-visible:ring-0 dark:bg-transparent dark:hover:bg-transparent"
                        >
                          <StatusBadge domain="severity" value={finding.severity} dot />
                        </SelectTrigger>
                        <SelectContent position="popper" align="end" className="min-w-[8rem]">
                          <SelectGroup>
                            {SEVERITIES.map((sv) => (
                              <StatusSelectItem key={sv} value={sv} tone={statusMeta("severity", sv).tone}>
                                {statusMeta("severity", sv).label}
                              </StatusSelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    )}
                  </FieldRow>

                  {/* Triage status */}
                  <FieldRow label={t("Triage status")}>
                    {finding.inherited ? (
                      <StatusBadge domain="finding" value={finding.status} dot />
                    ) : (
                      <Select value={finding.status} onValueChange={(v) => changeStatus(v as FindingStatus)}>
                        <SelectTrigger
                          size="sm"
                          className="h-7 w-fit justify-center border-none bg-transparent px-1 shadow-none hover:bg-transparent focus-visible:ring-0 dark:bg-transparent dark:hover:bg-transparent"
                        >
                          <StatusBadge domain="finding" value={finding.status} dot />
                        </SelectTrigger>
                        <SelectContent position="popper" align="end" className="min-w-[8rem]">
                          <SelectGroup>
                            {FINDING_STATUSES.map((st) => (
                              <StatusSelectItem key={st} value={st} tone={statusMeta("finding", st).tone}>
                                {statusMeta("finding", st).label}
                              </StatusSelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    )}
                  </FieldRow>

                  <FieldRow label={t("Report stage")}>
                    {finding.inherited ? (
                      <ReportStateBadge state={finding.report_state} />
                    ) : (
                      <Select
                        value={finding.report_state ?? "none"}
                        onValueChange={(v) => changeReportState(v as FindingReportState)}
                      >
                        <SelectTrigger
                          size="sm"
                          className="h-7 w-fit justify-center border-none bg-transparent px-1 shadow-none hover:bg-transparent focus-visible:ring-0 dark:bg-transparent dark:hover:bg-transparent"
                        >
                          <ReportStateBadge state={finding.report_state} />
                        </SelectTrigger>
                        <SelectContent position="popper" align="end" className="min-w-[8rem]">
                          <SelectGroup>
                            {FINDING_REPORT_STATES.map((st) => (
                              <StatusSelectItem key={st} value={st} tone={REPORT_STATE_META[st].tone}>
                                {REPORT_STATE_META[st].label}
                              </StatusSelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    )}
                  </FieldRow>

                  {/* Verification: automated outcome; the note explains any state other than verified */}
                  {finding.verification_status && (
                    <FieldRow label={t("Verification")}>
                      <VerificationBadge finding={finding} />
                      {finding.verification_status !== "verified" && finding.verification_note?.trim() && (
                        <p className="whitespace-pre-wrap break-words text-muted-foreground text-xs">
                          {finding.verification_note}
                        </p>
                      )}
                    </FieldRow>
                  )}

                  {/* Vulnerability type */}
                  <FieldRow label={t("Vulnerability type")}>
                    {finding.vulnclass ? (
                      <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{finding.vulnclass}</code>
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    )}
                  </FieldRow>

                  <FieldRow label={t("Finding case")}>
                    {finding.finding_case_id ? (
                      <Link href={`/function/findings/issue?id=${finding.finding_case_id}`}>
                        <Badge variant="secondary">{t("Issue #{id}", { id: finding.finding_case_id })}</Badge>
                      </Link>
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    )}
                  </FieldRow>

                  {/* Assets */}
                  <FieldRow label={t("Assets")}>
                    {(finding.assets && finding.assets.length > 0) ||
                    finding.asset_refs?.some((ref) => ref.plane !== "external") ? (
                      <div className="flex min-w-0 flex-col items-end gap-1">
                        {finding.assets && finding.assets.length > 0 ? (
                          <div className="flex flex-wrap justify-end gap-1">
                            {finding.assets.map((a) => (
                              <code
                                key={a.id}
                                className={
                                  "max-w-[16rem] truncate rounded bg-muted px-1.5 py-0.5 font-mono text-xs" +
                                  (a.archived_at ? " text-muted-foreground line-through" : "")
                                }
                                title={`${a.type} · ${a.label}${a.archived_at ? ` · ${t("Archived")}` : ""}`}
                              >
                                {a.label}
                              </code>
                            ))}
                          </div>
                        ) : null}
                        <AssetRefBadges refs={finding.asset_refs} max={8} className="justify-end" />
                      </div>
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    )}
                  </FieldRow>

                  {/* Task */}
                  <FieldRow label={t("Task")}>
                    {finding.task_id ? (
                      <Link
                        href={`/function/tasks/detail?id=${finding.task_id}&tab=findings&return_to=${encodeURIComponent(`/function/findings/detail?id=${id}`)}`}
                        className="inline-flex max-w-[16rem] items-center gap-1 text-primary hover:underline"
                        title={finding.task_description}
                      >
                        <span className="truncate">{finding.task_description || `#${finding.task_id}`}</span>
                        <ArrowUpRightIcon className="size-3 shrink-0" />
                      </Link>
                    ) : (
                      <span className="text-muted-foreground">{t("— (task deleted)")}</span>
                    )}
                  </FieldRow>

                  {/* Found at */}
                  <FieldRow label={t("Found at")}>
                    <span className="tabular-nums">{fmtTime(finding.ts)}</span>
                  </FieldRow>
                </CardContent>
              </Card>
            </div>
          </div>
        </TabsContent>

        {/* Exploration graph: the attack chain traced back from the task's initial node to this finding's node */}
        <TabsContent value="lineage" className="mt-0 flex min-h-0 flex-1 flex-col overflow-y-auto">
          <FindingLineageView findingId={finding.id} />
        </TabsContent>
      </div>
    </Tabs>
  );
}

// useSearchParams must sit under a Suspense boundary for static export.
export default function FindingDetailPage() {
  return (
    <React.Suspense fallback={null}>
      <FindingDetailInner />
    </React.Suspense>
  );
}
