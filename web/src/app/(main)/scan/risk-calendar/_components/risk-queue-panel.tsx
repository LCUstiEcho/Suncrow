"use client";

import * as React from "react";

import Link from "next/link";

import {
  ArrowUpRightIcon,
  BanIcon,
  BugIcon,
  CheckCircle2Icon,
  Clock3Icon,
  EyeIcon,
  FilePlus2Icon,
  LinkIcon,
  Loader2Icon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  ShieldAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { useQueryState } from "@/hooks/use-query-state";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import type {
  RiskEvidenceLevel,
  RiskExploitabilityState,
  RiskIntelMatchDetail,
  RiskIntelQueueItem,
  RiskIntelQueuePage,
  RiskTriageState,
} from "@/lib/types";
import { cn } from "@/lib/utils";

const TRIAGE_LABEL: Record<RiskTriageState, string> = {
  pending_review: t("Pending review"),
  in_review: t("In review"),
  ignored: t("Ignored"),
  closed: t("Closed"),
};

const EVIDENCE_LABEL: Record<RiskEvidenceLevel, string> = {
  fingerprint_matched: t("Fingerprint matched"),
  confirmed_present: t("Component confirmed"),
  confirmed_exploited: t("Exploited evidence"),
};

const EXPLOIT_LABEL: Record<RiskExploitabilityState, string> = {
  not_tested: t("Not tested"),
  inconclusive: t("Inconclusive"),
  verified: t("Verified exploitable"),
  failed: t("Verification failed"),
};

const STATE_TABS: Array<{ value: RiskTriageState | "all" | "inactive"; label: string }> = [
  { value: "pending_review", label: t("Pending review") },
  { value: "in_review", label: t("In review") },
  { value: "ignored", label: t("Ignored") },
  { value: "closed", label: t("Closed") },
  { value: "inactive", label: t("No longer matched") },
  { value: "all", label: t("All") },
];

function stateTone(state: RiskTriageState): string {
  switch (state) {
    case "pending_review":
      return "border-amber-500/40 bg-amber-500/10 text-amber-500";
    case "in_review":
      return "border-sky-500/40 bg-sky-500/10 text-sky-500";
    case "ignored":
      return "border-border bg-muted/40 text-muted-foreground";
    case "closed":
      return "border-emerald-500/40 bg-emerald-500/10 text-emerald-500";
  }
}

function assetLabel(item: RiskIntelQueueItem): string {
  if (item.asset_name) return item.asset_name;
  if (item.asset_url) return item.asset_url;
  if (item.asset_ip) return item.asset_ip;
  return `#${item.asset_ref_id}`;
}

function actionForState(state: RiskTriageState): { label: string; icon: React.ElementType } {
  switch (state) {
    case "in_review":
      return { label: t("Start review"), icon: EyeIcon };
    case "ignored":
      return { label: t("Ignore"), icon: BanIcon };
    case "closed":
      return { label: t("Close"), icon: CheckCircle2Icon };
    case "pending_review":
      return { label: t("Reopen"), icon: RotateCcwIcon };
  }
}

export function RiskQueuePanel({ companyId }: { companyId?: number | null }) {
  const [state, setState] = useQueryState("state", "pending_review", [
    "pending_review",
    "in_review",
    "ignored",
    "closed",
    "inactive",
    "all",
  ]);
  const [evidence, setEvidence] = React.useState("all");
  const [linked, setLinked] = React.useState("all");
  const [query, setQuery] = React.useState("");
  const [page, setPage] = React.useState<RiskIntelQueuePage | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [reloadTick, setReloadTick] = React.useState(0);
  const [detail, setDetail] = React.useState<RiskIntelMatchDetail | null>(null);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [triageTarget, setTriageTarget] = React.useState<{ item: RiskIntelQueueItem; state: RiskTriageState } | null>(
    null,
  );
  const [reason, setReason] = React.useState("");
  const [saving, setSaving] = React.useState(false);
  const [evidenceLevel, setEvidenceLevel] = React.useState<RiskEvidenceLevel>("confirmed_present");
  const [exploitability, setExploitability] = React.useState<RiskExploitabilityState>("verified");
  const [referenceKind, setReferenceKind] = React.useState("finding");
  const [referenceID, setReferenceID] = React.useState("");
  const [evidenceReason, setEvidenceReason] = React.useState("");
  const [taskID, setTaskID] = React.useState("");
  const [findingID, setFindingID] = React.useState("");
  const [linkNote, setLinkNote] = React.useState("");

  const reload = React.useCallback(() => setReloadTick((value) => value + 1), []);

  const load = React.useCallback(async () => {
    try {
      const next = await api.riskMatches({
        companyId,
        state: state === "all" ? "" : state,
        evidence: evidence === "all" ? "" : evidence,
        linked: linked === "all" ? undefined : linked === "linked",
        query: query.trim(),
        limit: 100,
      });
      setPage(next);
    } catch (error) {
      toast.error(t("Failed to load the risk queue"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setLoading(false);
    }
  }, [companyId, evidence, linked, query, state]);

  React.useEffect(() => {
    void reloadTick;
    setLoading(true);
    void load();
    return setVisibleInterval(load, 30_000);
  }, [load, reloadTick]);

  const openDetail = React.useCallback(async (id: number) => {
    setDetailLoading(true);
    try {
      const next = await api.riskMatch(id);
      setDetail(next);
      setEvidenceLevel(next.match.evidence_level);
      setExploitability(next.match.exploitability_state);
      setReason(next.match.triage_reason);
      setEvidenceReason("");
      setLinkNote("");
    } catch (error) {
      toast.error(t("Failed to load risk match detail"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setDetailLoading(false);
    }
  }, []);

  const submitTriage = async () => {
    if (!triageTarget || saving) return;
    if ((triageTarget.state === "ignored" || triageTarget.state === "closed") && !reason.trim()) {
      toast.error(t("A reason is required"));
      return;
    }
    setSaving(true);
    try {
      await api.riskMatchTriage(triageTarget.item.id, {
        state: triageTarget.state,
        reason: reason.trim(),
        revision: triageTarget.item.revision,
      });
      toast.success(t("Risk disposition updated"));
      setTriageTarget(null);
      setReason("");
      reload();
      if (detail?.match.id === triageTarget.item.id) void openDetail(detail.match.id);
    } catch (error) {
      toast.error(t("Risk disposition update failed"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const submitEvidence = async () => {
    if (!detail || saving) return;
    const refID = Number(referenceID);
    if (!Number.isInteger(refID) || refID <= 0 || !evidenceReason.trim()) {
      toast.error(t("Reference id and reason are required"));
      return;
    }
    setSaving(true);
    try {
      await api.riskMatchEvidence(detail.match.id, {
        evidence_level: evidenceLevel,
        exploitability_state: exploitability,
        reference_kind: referenceKind,
        reference_id: refID,
        reason: evidenceReason.trim(),
        revision: detail.match.revision,
      });
      toast.success(t("Evidence updated"));
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Evidence update failed"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const createFinding = async () => {
    if (!detail || saving) return;
    const task = Number(taskID);
    if (!Number.isInteger(task) || task <= 0) {
      toast.error(t("Task id is required"));
      return;
    }
    setSaving(true);
    try {
      const link = await api.riskMatchCreateFinding(detail.match.id, {
        task_id: task,
        note: linkNote.trim(),
        idempotency_key: `risk-${detail.match.id}-${Date.now()}`,
      });
      toast.success(t("Risk converted to finding #{id}", { id: link.finding_id }));
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to create finding"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const linkFinding = async () => {
    if (!detail || saving) return;
    const finding = Number(findingID);
    if (!Number.isInteger(finding) || finding <= 0) {
      toast.error(t("Finding id is required"));
      return;
    }
    setSaving(true);
    try {
      await api.riskMatchLinkFinding(detail.match.id, {
        finding_id: finding,
        note: linkNote.trim(),
        idempotency_key: `risk-link-${detail.match.id}-${Date.now()}`,
      });
      toast.success(t("Finding linked"));
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to link finding"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const counts = page?.counts ?? {};
  const totalOpen = (counts.pending_review ?? 0) + (counts.in_review ?? 0);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
        {[
          { key: "pending_review", icon: Clock3Icon, tone: "text-amber-500" },
          { key: "in_review", icon: EyeIcon, tone: "text-sky-500" },
          { key: "ignored", icon: BanIcon, tone: "text-muted-foreground" },
          { key: "closed", icon: CheckCircle2Icon, tone: "text-emerald-500" },
        ].map(({ key, icon: Icon, tone }) => (
          <Card key={key} className="flex items-center gap-3 p-3">
            <span className="rounded-lg bg-muted/50 p-2">
              <Icon className={cn("size-4", tone)} />
            </span>
            <div>
              <div className="text-[11px] text-muted-foreground">{TRIAGE_LABEL[key as RiskTriageState]}</div>
              <div className="text-xl font-semibold tabular-nums">{counts[key] ?? 0}</div>
            </div>
          </Card>
        ))}
      </div>

      <Card className="flex min-h-0 flex-1 flex-col overflow-hidden p-0">
        <div className="flex flex-wrap items-center gap-2 border-b p-3">
          <Tabs value={state} onValueChange={(value) => setState(value as RiskTriageState | "all" | "inactive")}>
            <TabsList>
              {STATE_TABS.map((item) => (
                  <TabsTrigger key={item.value} value={item.value}>
                  {item.label}
                    {item.value !== "all" ? (
                      <span className="ml-1 tabular-nums text-muted-foreground">
                        {counts[item.value] ?? (item.value === "inactive" ? page?.total ?? 0 : 0)}
                      </span>
                  ) : null}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
          <div className="relative ml-auto w-56">
            <SearchIcon className="pointer-events-none absolute left-2.5 top-2.5 size-3.5 text-muted-foreground" />
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("Search CVE, vendor or asset")}
              className="h-8 pl-8 text-xs"
            />
          </div>
          <Select value={evidence} onValueChange={setEvidence}>
            <SelectTrigger className="h-8 w-40 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t("All evidence")}</SelectItem>
              <SelectItem value="fingerprint_matched">{t("Fingerprint matched")}</SelectItem>
              <SelectItem value="confirmed_present">{t("Component confirmed")}</SelectItem>
              <SelectItem value="confirmed_exploited">{t("Exploited evidence")}</SelectItem>
            </SelectContent>
          </Select>
          <Select value={linked} onValueChange={setLinked}>
            <SelectTrigger className="h-8 w-36 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t("Any finding link")}</SelectItem>
              <SelectItem value="linked">{t("Linked to finding")}</SelectItem>
              <SelectItem value="unlinked">{t("Not linked")}</SelectItem>
            </SelectContent>
          </Select>
          <Button variant="outline" size="sm" onClick={reload} disabled={loading}>
            <RefreshCwIcon className={cn("size-3.5", loading && "animate-spin")} />
            {t("Refresh")}
          </Button>
        </div>

        <div className="grid grid-cols-[minmax(220px,1.2fr)_minmax(180px,1fr)_140px_130px_90px] gap-2 border-b bg-muted/20 px-3 py-2 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
          <span>{t("CVE / intelligence")}</span>
          <span>{t("Affected asset")}</span>
          <span>{t("Evidence")}</span>
          <span>{t("Disposition")}</span>
          <span className="text-right">{t("Actions")}</span>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto">
          {loading && !page ? (
            <div className="space-y-2 p-3">
              {Array.from({ length: 6 }, (_, i) => (
                <Skeleton key={i} className="h-14 w-full" />
              ))}
            </div>
          ) : page?.items.length ? (
            page.items.map((item) => (
              <div
                key={item.id}
                className="grid grid-cols-[minmax(220px,1.2fr)_minmax(180px,1fr)_140px_130px_90px] items-center gap-2 border-b px-3 py-2.5 text-xs last:border-b-0 hover:bg-muted/25"
              >
                <button type="button" className="min-w-0 text-left" onClick={() => void openDetail(item.id)}>
                  <div className="flex items-center gap-1.5">
                    <span className="font-mono font-semibold">{item.cve_id}</span>
                    {!item.active ? (
                      <Badge variant="outline" className="h-4 px-1 text-[9px] text-muted-foreground">
                        {t("No longer matched")}
                      </Badge>
                    ) : null}
                    {item.kev ? (
                      <Badge variant="outline" className="h-4 border-rose-500/40 px-1 text-[9px] text-rose-500">
                        KEV
                      </Badge>
                    ) : null}
                  </div>
                  <div className="mt-0.5 truncate text-[11px] text-muted-foreground">{item.title}</div>
                </button>
                <Link href={`/function/assets?plane=${item.plane}&ref=${item.asset_ref_id}`} className="group min-w-0">
                  <div className="truncate font-medium group-hover:text-primary">{assetLabel(item)}</div>
                  <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-muted-foreground">
                    <span>{item.plane}</span>
                    {item.archived ? <span className="text-amber-500">{t("Archived")}</span> : null}
                    {item.linked_finding_count ? (
                      <span className="text-emerald-500">
                        {t("{count} findings", { count: item.linked_finding_count })}
                      </span>
                    ) : null}
                  </div>
                </Link>
                <div className="min-w-0">
                  <div className="truncate text-[11px]">{EVIDENCE_LABEL[item.evidence_level]}</div>
                  <div className="mt-0.5 truncate text-[10px] text-muted-foreground">
                    {EXPLOIT_LABEL[item.exploitability_state]}
                  </div>
                </div>
                <Badge variant="outline" className={cn("h-5 w-fit px-1.5 text-[9px]", stateTone(item.triage_state))}>
                  {TRIAGE_LABEL[item.triage_state]}
                </Badge>
                <div className="flex justify-end gap-1">
                  {!item.active ? (
                    <span className="px-1 text-[10px] text-muted-foreground">{t("History only")}</span>
                  ) : item.triage_state === "pending_review" ? (
                    <Button
                      variant="outline"
                      size="sm"
                      className="h-7 px-2"
                      onClick={() => {
                        setReason("");
                        setTriageTarget({ item, state: "in_review" });
                      }}
                    >
                      {t("Review")}
                    </Button>
                  ) : item.triage_state === "in_review" ? (
                    <Button
                      variant="outline"
                      size="sm"
                      className="h-7 px-2"
                      onClick={() => {
                        setReason("");
                        setTriageTarget({ item, state: "closed" });
                      }}
                    >
                      {t("Close")}
                    </Button>
                  ) : (
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-7 px-2"
                      onClick={() => {
                        setReason("");
                        setTriageTarget({ item, state: "pending_review" });
                      }}
                    >
                      {t("Reopen")}
                    </Button>
                  )}
                </div>
              </div>
            ))
          ) : (
            <div className="flex h-full min-h-52 flex-col items-center justify-center gap-2 text-center text-xs text-muted-foreground">
              <ShieldAlertIcon className="size-7 opacity-40" />
              <div>{t("No matches in this queue")}</div>
              {totalOpen > 0 && state !== "pending_review" ? (
                <div>{t("{count} matches still await review", { count: totalOpen })}</div>
              ) : null}
            </div>
          )}
        </div>
        <div className="flex items-center justify-between border-t px-3 py-2 text-[10px] text-muted-foreground">
          <span>{t("{count} matches", { count: page?.total ?? 0 })}</span>
          <span>{t("Human disposition and evidence are independent fields")}</span>
        </div>
      </Card>

      <Dialog
        open={Boolean(triageTarget)}
        onOpenChange={(open) => {
          if (!open) setTriageTarget(null);
        }}
      >
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{triageTarget ? actionForState(triageTarget.state).label : ""}</DialogTitle>
            <DialogDescription>
              {triageTarget?.item.cve_id} · {triageTarget ? assetLabel(triageTarget.item) : ""}
            </DialogDescription>
          </DialogHeader>
          <Textarea
            value={reason}
            onChange={(event) => setReason(event.target.value)}
            placeholder={t("Reason, scope decision, or verification note")}
            maxLength={2000}
          />
          <DialogFooter>
            <Button variant="outline" onClick={() => setTriageTarget(null)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitTriage()} disabled={saving}>
              {saving ? <Loader2Icon className="size-4 animate-spin" /> : null}
              {t("Save disposition")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(detail) || detailLoading} onOpenChange={(open) => !open && setDetail(null)}>
        <DialogContent className="max-h-[88vh] overflow-y-auto sm:max-w-3xl">
          {detailLoading && !detail ? (
            <div className="space-y-3 py-6">
              <Skeleton className="h-6 w-56" />
              <Skeleton className="h-24 w-full" />
              <Skeleton className="h-40 w-full" />
            </div>
          ) : detail ? (
            <>
              <DialogHeader>
                <DialogTitle className="flex flex-wrap items-center gap-2">
                  <span className="font-mono">{detail.match.cve_id}</span>
                  <Badge variant="outline">{TRIAGE_LABEL[detail.match.triage_state]}</Badge>
                  {detail.match.kev ? (
                    <Badge variant="outline" className="border-rose-500/40 text-rose-500">
                      KEV
                    </Badge>
                  ) : null}
                </DialogTitle>
                <DialogDescription>{detail.match.title || detail.match.description}</DialogDescription>
              </DialogHeader>

              <div className="grid gap-3 sm:grid-cols-2">
                <Card className="space-y-1.5 p-3 text-xs">
                  <div className="font-semibold">{t("Matched asset")}</div>
                  <Link
                    href={`/function/assets?plane=${detail.match.plane}&ref=${detail.match.asset_ref_id}`}
                    className="inline-flex items-center gap-1 text-primary hover:underline"
                  >
                    {assetLabel(detail.match)}
                    <ArrowUpRightIcon className="size-3" />
                  </Link>
                  <div className="text-muted-foreground">
                    {detail.match.company_name || t("Unassigned")} · {detail.match.plane} ·{" "}
                    {detail.match.matcher_version || "—"}
                  </div>
                  <div className="text-muted-foreground">
                    {t("Matched {time}", { time: formatShortDateTime(detail.match.last_matched_at) })}
                  </div>
                  <div className="flex flex-wrap gap-1 pt-1">
                    {detail.match.match_reasons.map((value) => (
                      <Badge key={value} variant="secondary" className="text-[9px]">
                        {value}
                      </Badge>
                    ))}
                  </div>
                </Card>
                <Card className="space-y-2 p-3 text-xs">
                  <div className="flex items-center justify-between">
                    <span className="font-semibold">{t("Evidence and disposition")}</span>
                    <span className="text-muted-foreground">rev {detail.match.revision}</span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">{t("Evidence")}</span>
                    <span>{EVIDENCE_LABEL[detail.match.evidence_level]}</span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">{t("Exploitability")}</span>
                    <span>{EXPLOIT_LABEL[detail.match.exploitability_state]}</span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">{t("Disposition")}</span>
                    <span>{TRIAGE_LABEL[detail.match.triage_state]}</span>
                  </div>
                  {detail.match.triage_reason ? (
                    <div className="rounded bg-muted/35 p-2 text-[11px] text-muted-foreground">
                      {detail.match.triage_reason}
                    </div>
                  ) : null}
                </Card>
              </div>

              <Card className="space-y-3 p-3">
                <div className="flex items-center gap-1.5 text-xs font-semibold">
                  <ShieldAlertIcon className="size-3.5 text-amber-500" />
                  {t("Record evidence")}
                </div>
                <div className="grid gap-2 sm:grid-cols-2">
                  <Select value={evidenceLevel} onValueChange={(value) => setEvidenceLevel(value as RiskEvidenceLevel)}>
                    <SelectTrigger className="h-8 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {(Object.keys(EVIDENCE_LABEL) as RiskEvidenceLevel[]).map((value) => (
                        <SelectItem key={value} value={value}>
                          {EVIDENCE_LABEL[value]}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <Select
                    value={exploitability}
                    onValueChange={(value) => setExploitability(value as RiskExploitabilityState)}
                  >
                    <SelectTrigger className="h-8 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {(Object.keys(EXPLOIT_LABEL) as RiskExploitabilityState[]).map((value) => (
                        <SelectItem key={value} value={value}>
                          {EXPLOIT_LABEL[value]}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <Select value={referenceKind} onValueChange={setReferenceKind}>
                    <SelectTrigger className="h-8 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="finding">{t("Finding")}</SelectItem>
                      <SelectItem value="verification">{t("Verification result")}</SelectItem>
                      <SelectItem value="component">{t("Component observation")}</SelectItem>
                    </SelectContent>
                  </Select>
                  <Input
                    value={referenceID}
                    onChange={(event) => setReferenceID(event.target.value)}
                    placeholder={t("Evidence reference id")}
                    inputMode="numeric"
                    className="h-8 text-xs"
                  />
                </div>
                <Input
                  value={evidenceReason}
                  onChange={(event) => setEvidenceReason(event.target.value)}
                  placeholder={t("Why this evidence is valid")}
                  className="h-8 text-xs"
                />
                <Button size="sm" onClick={() => void submitEvidence()} disabled={saving}>
                  {t("Update evidence")}
                </Button>
              </Card>

              <Card className="space-y-3 p-3">
                <div className="flex items-center gap-1.5 text-xs font-semibold">
                  <LinkIcon className="size-3.5 text-emerald-500" />
                  {t("Linked findings")}
                </div>
                {detail.links.length ? (
                  <div className="space-y-1.5">
                    {detail.links.map((link) => (
                      <Link
                        key={link.id}
                        href={`/function/findings/detail?id=${link.finding_id}`}
                        className="flex items-center gap-2 rounded-md border px-2.5 py-2 text-xs hover:bg-muted/35"
                      >
                        <BugIcon className="size-3.5 text-muted-foreground" />
                        <span className="min-w-0 flex-1 truncate">
                          #{link.finding_id} · {link.finding_name}
                        </span>
                        <Badge variant="outline" className="text-[9px]">
                          {link.source}
                        </Badge>
                      </Link>
                    ))}
                  </div>
                ) : (
                  <div className="text-[11px] text-muted-foreground">{t("No explicit finding link yet")}</div>
                )}
                <Input
                  value={linkNote}
                  onChange={(event) => setLinkNote(event.target.value)}
                  placeholder={t("Link or conversion note")}
                  className="h-8 text-xs"
                />
                <div className="grid gap-2 sm:grid-cols-2">
                  <div className="flex gap-1.5">
                    <Input
                      value={findingID}
                      onChange={(event) => setFindingID(event.target.value)}
                      placeholder={t("Existing finding id")}
                      inputMode="numeric"
                      className="h-8 text-xs"
                    />
                    <Button variant="outline" size="sm" onClick={() => void linkFinding()} disabled={saving}>
                      <LinkIcon className="size-3.5" />
                      {t("Link")}
                    </Button>
                  </div>
                  <div className="flex gap-1.5">
                    <Input
                      value={taskID}
                      onChange={(event) => setTaskID(event.target.value)}
                      placeholder={t("Task id for new finding")}
                      inputMode="numeric"
                      className="h-8 text-xs"
                    />
                    <Button size="sm" onClick={() => void createFinding()} disabled={saving}>
                      <FilePlus2Icon className="size-3.5" />
                      {t("Create finding")}
                    </Button>
                  </div>
                </div>
              </Card>

              <div>
                <div className="mb-2 text-xs font-semibold">{t("Audit history")}</div>
                <div className="space-y-1.5">
                  {detail.history.map((event) => (
                    <div key={event.id} className="rounded-md border px-2.5 py-2 text-[11px]">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant="secondary" className="text-[9px]">
                          {event.event_kind}
                        </Badge>
                        <span className="text-muted-foreground">{formatShortDateTime(event.created_at)}</span>
                        {event.to_triage_state ? (
                          <span>
                            {event.from_triage_state ? `${event.from_triage_state} → ` : ""}
                            {event.to_triage_state}
                          </span>
                        ) : null}
                        {event.to_evidence_level ? <span className="font-mono">{event.to_evidence_level}</span> : null}
                      </div>
                      {event.reason ? <div className="mt-1 text-muted-foreground">{event.reason}</div> : null}
                    </div>
                  ))}
                </div>
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}
