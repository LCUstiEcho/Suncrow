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
  HistoryIcon,
  LayersIcon,
  LinkIcon,
  Loader2Icon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SparklesIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { CompanyAuthorizationDialog } from "@/components/company-authorization-dialog";
import { TABLE_PAGE_SIZE_OPTIONS, TablePagination } from "@/components/table-pagination";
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
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import type {
  RiskEvidenceLevel,
  RiskExploitabilityState,
  RiskIntelMatchDetail,
  RiskIntelQueueItem,
  RiskIntelQueuePage,
  RiskMatchStrength,
  RiskReviewAction,
  RiskReviewConfidence,
  RiskReviewRun,
  RiskReviewSuggestion,
  RiskReviewSummary,
  RiskReviewVerdict,
  RiskTriageState,
  RiskValidationJob,
  RiskVerificationBatchItem,
  RiskVerificationBatchResponse,
  RiskVerificationRequest,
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

const SEVERITY_LABEL: Record<string, string> = {
  critical: t("Critical"),
  high: t("High"),
  medium: t("Medium"),
  low: t("Low"),
};

const SEVERITY_TONE: Record<string, string> = {
  critical: "border-rose-500/50 bg-rose-500/10 text-rose-500",
  high: "border-orange-500/50 bg-orange-500/10 text-orange-500",
  medium: "border-amber-500/50 bg-amber-500/10 text-amber-500",
  low: "border-sky-500/50 bg-sky-500/10 text-sky-500",
};

const MATCH_STRENGTH_LABEL: Record<RiskMatchStrength, string> = {
  strong: t("Exact version"),
  medium: t("Explicit product or CPE evidence"),
  weak: t("Product-name fallback"),
  unknown: t("Unclassified match"),
};

function matchStrengthLabel(match: Pick<RiskIntelQueueItem, "match_strength" | "match_reasons">) {
  if (match.match_strength === "medium") {
    if (match.match_reasons.includes("product_name_fingerprint")) {
      return t("Product fingerprint · verify version");
    }
    if (
      match.match_reasons.includes("cpe_vendor_product_wildcard") ||
      match.match_reasons.includes("cpe_product_wildcard")
    ) {
      return t("Wildcard CPE · verify version");
    }
  }
  return MATCH_STRENGTH_LABEL[match.match_strength];
}

function matchNeedsVersionVerification(match: Pick<RiskIntelQueueItem, "match_strength" | "match_reasons">) {
  return (
    match.match_strength === "weak" ||
    (match.match_strength === "medium" &&
      (match.match_reasons.includes("product_name_fingerprint") ||
        match.match_reasons.includes("cpe_vendor_product_wildcard") ||
        match.match_reasons.includes("cpe_product_wildcard")))
  );
}

const MATCH_STRENGTH_TONE: Record<RiskMatchStrength, string> = {
  strong: "border-emerald-500/40 bg-emerald-500/10 text-emerald-500",
  medium: "border-sky-500/40 bg-sky-500/10 text-sky-500",
  weak: "border-amber-500/40 bg-amber-500/10 text-amber-500",
  unknown: "border-border bg-muted/40 text-muted-foreground",
};

const MATCH_REASON_LABEL: Record<string, string> = {
  cpe_exact_version: t("Exact version CPE match"),
  cpe_vendor_product_wildcard: t("Vendor and product CPE match without an exact version"),
  cpe_product_wildcard: t("Product CPE match without an exact version"),
  product_name_fingerprint: t("Product fingerprint without a confirmed version"),
  product_token_fallback: t("Product-name fallback only"),
};

const FALSE_POSITIVE_REASONS = [
  { value: "product_not_present", label: t("The asset does not run this product") },
  { value: "version_not_affected", label: t("The deployed version is outside the affected range") },
  { value: "insufficient_match", label: t("The match does not prove the affected version is present") },
  { value: "other", label: t("Other reason") },
] as const;

type FalsePositiveReason = (typeof FALSE_POSITIVE_REASONS)[number]["value"];

const EXPLOIT_FILTER_MIN_EPSS: Record<string, number> = {
  epss10: 0.1,
  epss50: 0.5,
};

const STATE_TABS: Array<{ value: RiskTriageState | "all" | "inactive"; label: string }> = [
  { value: "pending_review", label: t("Pending review") },
  { value: "in_review", label: t("In review") },
  { value: "ignored", label: t("Ignored") },
  { value: "closed", label: t("Closed") },
  { value: "inactive", label: t("No longer matched") },
  { value: "all", label: t("All") },
];

const REVIEW_VERDICT_LABEL: Record<RiskReviewVerdict, string> = {
  likely_affected: t("Likely affected"),
  needs_verification: t("Needs verification"),
  likely_not_applicable: t("Likely not applicable"),
  already_covered: t("Already covered"),
};

const REVIEW_CONFIDENCE_LABEL: Record<RiskReviewConfidence, string> = {
  low: t("Low confidence"),
  medium: t("Medium confidence"),
  high: t("High confidence"),
};

const RULE_REASON_LABEL: Record<string, string> = {
  exact_version_cpe: t("Version-level fingerprint hit: verify the deployed build and patch level"),
  wildcard_cpe_without_version: t("Wildcard CPE hit without a recorded version: verify the product version"),
  product_fingerprint_without_version: t(
    "Explicit product fingerprint without a confirmed version: verify the deployed version",
  ),
  weak_product_match: t("Product-name fallback match only: verify the version and CPE"),
  linked_finding_open: t("An open finding already tracks this asset, so it is already covered"),
  linked_finding_resolved: t("All linked findings are resolved or risk accepted"),
};

const VERIFY_STATUS_LABEL: Record<RiskVerificationRequest["status"], string> = {
  queued: t("Queued"),
  running: t("Running"),
  completed: t("Completed"),
  failed: t("Failed"),
  cancelled: t("Cancelled"),
};

const VERIFY_RESULT_LABEL: Record<string, string> = {
  confirmed: t("Confirmed"),
  not_reproduced: t("Not reproduced"),
  inconclusive: t("Inconclusive"),
};

const VERIFY_CONFIRMATION_LABEL: Record<string, string> = {
  present: t("Confirmed present"),
  exploited: t("Confirmed exploitable"),
};

const VERIFY_CHECK_LABEL: Record<string, string> = {
  http_fingerprint: t("HTTP fingerprint"),
  version_probe: t("Version probe"),
  nuclei_tech: t("Nuclei technology detection"),
  tls_cert: t("TLS certificate"),
};

const SUGGESTION_STATUS_LABEL: Record<string, string> = {
  active: t("Active"),
  accepted: t("Accepted"),
  dismissed: t("Dismissed"),
  superseded: t("Superseded"),
};

const REVIEW_ERROR_LABEL: Record<string, string> = {
  cancelled_by_user: t("Cancelled by user"),
  deadline_exceeded: t("Deadline exceeded"),
  task_failed: t("Task failed"),
  task_timeout: t("Task timeout"),
  task_cancelled: t("Task cancelled"),
  no_valid_observation: t("No valid observation"),
  tool_error: t("Tool error"),
  task_create_failed: t("Task creation failed"),
  request_lookup_failed: t("Request lookup failed"),
  target_lookup_failed: t("Target lookup failed"),
  target_unresolved: t("Target unresolved"),
  observation_write_failed: t("Observation write failed"),
  run_input_failed: t("Run input failed"),
  run_interrupted: t("Run interrupted"),
  run_state_lost: t("Run state lost"),
  llm_unavailable: t("LLM unavailable"),
  budget_failed: t("Budget update failed"),
  budget_exhausted: t("Daily budget exhausted"),
  partial_failures: t("Partial failures"),
  run_lease_expired: t("Run lease expired"),
  match_inactive: t("Match is no longer active"),
  triage_closed: t("Triage is closed or ignored"),
  plane_unsupported: t("This verification level is not supported on this asset plane"),
  poc_disabled: t("POC validation is disabled"),
  template_not_found: t("No CVE template was found"),
  template_unavailable: t("The scan node had no runnable CVE template"),
  template_index_unavailable: t("Template index is unavailable"),
  queue_full: t("Verification queue is full"),
  risk_verification_disabled: t("Risk verification is disabled"),
  job_failed: t("Scan job failed"),
  job_partial: t("Scan job only partially completed"),
  job_cancelled: t("Scan job was cancelled"),
  job_create_failed: t("Scan job could not be created"),
  job_start_failed: t("Scan job could not be started"),
  scan_node_unavailable: t("Local scan node is unavailable"),
  profile_unavailable: t("POC workflow profile is unavailable"),
  verification_create_failed: t("Verification request could not be created"),
  result_lookup_failed: t("Validation result lookup failed"),
};

const BATCH_OUTCOME_LABEL: Record<RiskVerificationBatchItem["outcome"], string> = {
  queued: t("Queued"),
  reused: t("Reused existing request"),
  blocked: t("Blocked"),
  skipped: t("Skipped"),
  rate_limited: t("Queue limit reached"),
};

function reviewErrorText(code: string): string {
  if (!code) return "";
  return REVIEW_ERROR_LABEL[code] ?? code;
}

function verificationGateMessage(reasonCode: string, count: number): string {
  switch (reasonCode) {
    case "company_authorization_missing":
      return t("{count} verification candidates have no active company authorization window.", { count });
    case "approved_scope_missing":
      return t("{count} verification candidates have no approved company scope.", { count });
    case "company_scope_missing":
      return t("{count} verification candidates are not assigned to a company.", { count });
    case "concurrency_limit":
      return t("Automatic verification is active, but its concurrency limit is full.");
    default:
      return t("Automatic verification is waiting for its authorization prerequisites.");
  }
}

function authorizationShortTime(value?: string): string {
  return value ? value.replace("T", " ").slice(0, 16) : "";
}

function companyAuthorizationNotice(status: NonNullable<RiskReviewSummary["company_authorization"]>): string {
  switch (status.state) {
    case "expired":
      return t("Company authorization expired at {time}. Active verification is paused until it is renewed.", {
        time: authorizationShortTime(status.ends_at),
      });
    case "scheduled":
      return t("Company authorization starts at {time}. Active verification is unavailable before that.", {
        time: authorizationShortTime(status.starts_at),
      });
    case "revoked":
      return t(
        "Company authorization was revoked. Active verification is paused until a new authorization is recorded.",
      );
    default:
      return t(
        "This company has no active authorization window. Risks can still be reviewed, but read-only and POC verification require one.",
      );
  }
}

function reviewVerdictTone(verdict: RiskReviewVerdict): string {
  switch (verdict) {
    case "likely_affected":
      return "border-rose-500/40 bg-rose-500/10 text-rose-500";
    case "needs_verification":
      return "border-amber-500/40 bg-amber-500/10 text-amber-500";
    case "likely_not_applicable":
      return "border-border bg-muted/40 text-muted-foreground";
    case "already_covered":
      return "border-emerald-500/40 bg-emerald-500/10 text-emerald-500";
  }
}

function suggestionTargetState(suggestion: RiskReviewSuggestion): RiskTriageState | null {
  const action: RiskReviewAction = suggestion.recommended_action;
  if (
    (suggestion.verdict === "likely_affected" || suggestion.verdict === "needs_verification") &&
    (action === "verify" || action === "link_finding")
  ) {
    return "in_review";
  }
  if (suggestion.verdict === "likely_not_applicable" && action === "ignore") return "ignored";
  if (suggestion.verdict === "already_covered" && action === "close") return "closed";
  return null;
}

function suggestionReasonText(suggestion: RiskReviewSuggestion): string {
  if (suggestion.source === "rule") {
    const label = suggestion.reason_code ? RULE_REASON_LABEL[suggestion.reason_code] : "";
    if (suggestion.reason) return suggestion.reason;
    if (label) return label;
    return suggestion.reason_code ?? "";
  }
  return suggestion.reason;
}

function verificationSummary(req: RiskVerificationRequest): string {
  if (req.status === "completed") {
    const base = VERIFY_RESULT_LABEL[req.result] ?? req.result;
    const level = req.confirmation_level ? VERIFY_CONFIRMATION_LABEL[req.confirmation_level] : "";
    return level ? `${base} · ${level}` : base;
  }
  if (req.status === "failed" && req.error_code)
    return `${VERIFY_STATUS_LABEL.failed} · ${reviewErrorText(req.error_code)}`;
  if (req.status === "cancelled" && req.error_code)
    return `${VERIFY_STATUS_LABEL.cancelled} · ${reviewErrorText(req.error_code)}`;
  return VERIFY_STATUS_LABEL[req.status];
}

function validationSummary(job: RiskValidationJob): string {
  if (job.status === "completed") {
    const base = VERIFY_RESULT_LABEL[job.result] ?? job.result;
    return job.confirmation_level ? `${base} · ${VERIFY_CONFIRMATION_LABEL[job.confirmation_level]}` : base;
  }
  if ((job.status === "failed" || job.status === "cancelled") && job.error_code) {
    return `${VERIFY_STATUS_LABEL[job.status]} · ${reviewErrorText(job.error_code)}`;
  }
  return VERIFY_STATUS_LABEL[job.status];
}

function runProcessedCount(run: RiskReviewRun): number {
  return run.suggested + run.skipped + run.rejected + run.failed;
}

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

function severityText(severity: string): string {
  return SEVERITY_LABEL[severity] ?? t("unknown");
}

function severityTone(severity: string): string {
  return SEVERITY_TONE[severity] ?? "border-border bg-muted/40 text-muted-foreground";
}

function epssText(epss: number, scored: boolean): string {
  return scored ? t("EPSS {percent}%", { percent: (epss * 100).toFixed(1) }) : t("EPSS not scored");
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
  const [reviewVerdict, setReviewVerdict] = useQueryState("review", "all", [
    "all",
    "none",
    "likely_affected",
    "needs_verification",
    "likely_not_applicable",
    "already_covered",
  ]);
  const [reviewStatus, setReviewStatus] = React.useState("all");
  const [query, setQuery] = React.useState("");
  const [severity, setSeverity] = React.useState("all");
  const [strength, setStrength] = useQueryState("strength", "reliable", [
    "reliable",
    "strong",
    "medium",
    "weak",
    "all",
  ]);
  const [exploitScore, setExploitScore] = React.useState("all");
  const [page, setPage] = React.useState<RiskIntelQueuePage | null>(null);
  const [pageIndex, setPageIndex] = React.useState(1);
  const [pageSize, setPageSize] = React.useState(20);
  const [summary, setSummary] = React.useState<RiskReviewSummary | null>(null);
  const [reviewBusy, setReviewBusy] = React.useState(false);
  const [rerunning, setRerunning] = React.useState(false);
  const [rerunningRule, setRerunningRule] = React.useState(false);
  const [acceptTarget, setAcceptTarget] = React.useState<{
    suggestion: RiskReviewSuggestion;
    state: RiskTriageState;
    reason: string;
    transitioned: boolean;
  } | null>(null);
  const [verifyTarget, setVerifyTarget] = React.useState<{ id: number; cve_id: string } | null>(null);
  const [verifyMode, setVerifyMode] = React.useState<"detect_only" | "template_scan">("detect_only");
  const [verifyChecks, setVerifyChecks] = React.useState<string[]>(["http_fingerprint", "version_probe"]);
  const [verifyConfirm, setVerifyConfirm] = React.useState(false);
  const [selectedIDs, setSelectedIDs] = React.useState<number[]>([]);
  const [batchLevel, setBatchLevel] = React.useState<"read_only" | "poc" | null>(null);
  const [batchConfirm, setBatchConfirm] = React.useState(false);
  const [batchBusy, setBatchBusy] = React.useState(false);
  const [batchResult, setBatchResult] = React.useState<RiskVerificationBatchResponse | null>(null);
  const [batchOnlyQueued, setBatchOnlyQueued] = React.useState(false);
  const [authorizationOpen, setAuthorizationOpen] = React.useState(false);
  const [pocTarget, setPocTarget] = React.useState<RiskIntelQueueItem | null>(null);
  const [pocConfirm, setPocConfirm] = React.useState(false);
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
  const [falsePositiveTarget, setFalsePositiveTarget] = React.useState<RiskIntelQueueItem | null>(null);
  const [falsePositiveDetail, setFalsePositiveDetail] = React.useState<RiskIntelMatchDetail | null>(null);
  const [falsePositiveLoading, setFalsePositiveLoading] = React.useState(false);
  const [falsePositiveReason, setFalsePositiveReason] = React.useState<FalsePositiveReason>("product_not_present");
  const [falsePositiveNote, setFalsePositiveNote] = React.useState("");
  const [falsePositiveBusy, setFalsePositiveBusy] = React.useState(false);

  const loadSeq = React.useRef(0);
  const reload = React.useCallback(() => setReloadTick((value) => value + 1), []);

  const load = React.useCallback(async () => {
    const seq = ++loadSeq.current;
    let next: RiskIntelQueuePage;
    try {
      next = await api.riskMatches({
        companyId,
        state: state === "all" ? "" : state,
        evidence: evidence === "all" ? "" : evidence,
        severity: severity === "all" ? "" : severity,
        kevOnly: exploitScore === "kev" ? true : undefined,
        minEpss: EXPLOIT_FILTER_MIN_EPSS[exploitScore],
        strength: strength === "all" ? "" : strength,
        linked: linked === "all" ? undefined : linked === "linked",
        reviewVerdict: reviewVerdict === "all" ? "" : reviewVerdict,
        reviewStatus: reviewStatus === "all" ? "" : reviewStatus,
        query: query.trim(),
        limit: pageSize,
        offset: (pageIndex - 1) * pageSize,
      });
    } catch (error) {
      if (seq !== loadSeq.current) return;
      setLoading(false);
      toast.error(t("Failed to load the risk queue"), {
        description: error instanceof Error ? error.message : undefined,
      });
      return;
    }
    if (seq !== loadSeq.current) return;
    setPage(next);
    // The queue is usable now: the optional review summary must not keep the
    // refresh button spinning while it loads.
    setLoading(false);
    try {
      const nextSummary = await api.riskReviewSummary(companyId);
      if (seq === loadSeq.current) setSummary(nextSummary);
    } catch {
      // The review summary is optional when the feature is disabled.
    }
  }, [
    companyId,
    evidence,
    exploitScore,
    linked,
    pageIndex,
    pageSize,
    query,
    reviewStatus,
    reviewVerdict,
    severity,
    state,
    strength,
  ]);

  React.useEffect(() => {
    void reloadTick;
    setLoading(true);
    void load();
    return setVisibleInterval(load, 30_000);
  }, [load, reloadTick]);

  const selectionScope = [
    companyId,
    evidence,
    exploitScore,
    linked,
    query,
    reviewStatus,
    reviewVerdict,
    severity,
    state,
    strength,
  ].join("|");

  React.useEffect(() => {
    void selectionScope;
    setSelectedIDs([]);
    setPageIndex(1);
  }, [selectionScope]);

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
  const activeRun = summary?.recent_runs.find((run) => run.status === "queued" || run.status === "running") ?? null;
  const latestRun = summary?.recent_runs[0] ?? null;

  const startReviewRun = async (mode: "pending" | "ids") => {
    if (reviewBusy) return;
    const matchIds =
      mode === "ids" ? (page?.items ?? []).filter((item) => item.active).map((item) => item.id) : undefined;
    if (mode === "ids" && (!matchIds || matchIds.length === 0)) {
      toast.error(t("No active matches in the current filter"));
      return;
    }
    setReviewBusy(true);
    try {
      const run = await api.riskReviewStartRun(
        {
          company_id: companyId ?? undefined,
          mode,
          match_ids: matchIds,
          language: typeof document !== "undefined" ? document.documentElement.lang || undefined : undefined,
        },
        `risk-review-${mode}-${Date.now()}`,
      );
      toast.success(t("AI review run #{id} queued", { id: run.id }));
      reload();
    } catch (error) {
      toast.error(t("Failed to start AI review"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setReviewBusy(false);
    }
  };

  const cancelReviewRun = async (run: RiskReviewRun) => {
    setReviewBusy(true);
    try {
      await api.riskReviewCancelRun(run.id);
      toast.success(t("Cancellation requested"));
      reload();
    } catch (error) {
      toast.error(t("Failed to cancel the run"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setReviewBusy(false);
    }
  };

  const retryReviewRun = async (run: RiskReviewRun) => {
    if (reviewBusy) return;
    setReviewBusy(true);
    try {
      const next = await api.riskReviewStartRun(
        {
          company_id: run.company_id ?? companyId ?? undefined,
          mode: run.mode,
          match_ids: run.mode === "ids" ? (run.match_ids ?? []) : undefined,
          retry_of_run_id: run.id,
          language: run.language,
        },
        `risk-review-retry-${run.id}-${Date.now()}`,
      );
      toast.success(t("Retry run #{id} queued", { id: next.id }));
      reload();
    } catch (error) {
      toast.error(t("Failed to retry the run"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setReviewBusy(false);
    }
  };

  const rerunReview = async () => {
    if (!detail || rerunning) return;
    setRerunning(true);
    try {
      await api.riskMatchReviewRerun(detail.match.id);
      toast.success(t("Re-analysis requested"));
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to re-analyze"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setRerunning(false);
    }
  };

  const rerunRuleReview = async () => {
    if (!detail || rerunningRule) return;
    setRerunningRule(true);
    try {
      await api.riskMatchReviewRerun(detail.match.id, { rules_only: true });
      toast.success(t("Rule review updated"));
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to run rule review"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setRerunningRule(false);
    }
  };

  const dismissSuggestion = async (suggestion: RiskReviewSuggestion) => {
    if (!detail || saving) return;
    setSaving(true);
    try {
      await api.riskMatchReviewDismiss(detail.match.id, { suggestion_id: suggestion.id });
      toast.success(t("Suggestion dismissed"));
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to dismiss the suggestion"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const submitAccept = async () => {
    if (!detail || !acceptTarget || saving) return;
    if (
      acceptTarget.transitioned &&
      (acceptTarget.state === "ignored" || acceptTarget.state === "closed") &&
      !acceptTarget.reason.trim()
    ) {
      toast.error(t("A reason is required"));
      return;
    }
    setSaving(true);
    try {
      const result = await api.riskMatchReviewAccept(detail.match.id, {
        suggestion_id: acceptTarget.suggestion.id,
        expected_revision: detail.match.revision,
        state: acceptTarget.state,
        reason: acceptTarget.reason.trim(),
      });
      toast.success(result.transitioned ? t("Suggestion accepted") : t("Suggestion marked as accepted"));
      setAcceptTarget(null);
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to accept the suggestion"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const openFalsePositive = async (item: RiskIntelQueueItem) => {
    setFalsePositiveTarget(item);
    setFalsePositiveDetail(null);
    setFalsePositiveReason("product_not_present");
    setFalsePositiveNote("");
    setFalsePositiveLoading(true);
    try {
      setFalsePositiveDetail(await api.riskMatch(item.id));
    } catch (error) {
      toast.error(t("Failed to load risk match detail"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setFalsePositiveLoading(false);
    }
  };

  const submitFalsePositive = async () => {
    if (!falsePositiveTarget || falsePositiveBusy) return;
    const selected = FALSE_POSITIVE_REASONS.find((item) => item.value === falsePositiveReason);
    const note = falsePositiveNote.trim();
    if (falsePositiveReason === "other" && !note) {
      toast.error(t("Describe why this match is a false positive"));
      return;
    }
    const reason =
      falsePositiveReason === "other" ? note : note ? `${selected?.label ?? note} — ${note}` : (selected?.label ?? "");
    if (!reason) {
      toast.error(t("A reason is required"));
      return;
    }
    setFalsePositiveBusy(true);
    try {
      const suggestions = falsePositiveDetail?.review_suggestions ?? [];
      const ignoreSuggestion =
        suggestions.find(
          (item) => item.status === "active" && !item.stale && suggestionTargetState(item) === "ignored",
        ) ?? null;
      if (ignoreSuggestion && falsePositiveDetail) {
        await api.riskMatchReviewAccept(falsePositiveTarget.id, {
          suggestion_id: ignoreSuggestion.id,
          expected_revision: falsePositiveDetail.match.revision,
          state: "ignored",
          reason,
        });
      } else {
        await api.riskMatchTriage(falsePositiveTarget.id, {
          state: "ignored",
          reason,
          revision: falsePositiveDetail?.match.revision ?? falsePositiveTarget.revision,
        });
      }
      toast.success(t("Marked as ignored. The match and evidence are retained."));
      setFalsePositiveTarget(null);
      setFalsePositiveDetail(null);
      if (detail?.match.id === falsePositiveTarget.id) void openDetail(falsePositiveTarget.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to mark the match as a false positive"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setFalsePositiveBusy(false);
    }
  };

  const openVerifyDialog = (
    suggestion: RiskReviewSuggestion | null,
    sourceDetail: RiskIntelMatchDetail | null = detail,
  ) => {
    if (!sourceDetail) return;
    setVerifyTarget({
      id: suggestion?.id ?? sourceDetail.verification_plan?.suggestion_id ?? 0,
      cve_id: suggestion?.cve_id ?? sourceDetail.match.cve_id,
    });
    const planChecks = suggestion?.verification_plan?.checks ?? sourceDetail.verification_plan?.read_only_checks ?? [];
    const allowed = sourceDetail?.available_checks ?? ["http_fingerprint", "version_probe", "nuclei_tech", "tls_cert"];
    const initial = planChecks.filter((check) => allowed.includes(check));
    setVerifyChecks(initial.length ? initial : ["http_fingerprint", "version_probe"]);
    setVerifyMode(
      suggestion?.verification_plan?.checks.includes("nuclei_tech") ||
        sourceDetail.verification_plan?.mode === "template_scan"
        ? "template_scan"
        : "detect_only",
    );
    setVerifyConfirm(false);
  };

  const changeVerifyMode = (mode: "detect_only" | "template_scan") => {
    setVerifyMode(mode);
    if (mode === "template_scan") {
      setVerifyChecks((current) => (current.includes("nuclei_tech") ? current : [...current, "nuclei_tech"]));
    }
  };

  const toggleVerifyCheck = (check: string, checked: boolean) => {
    if (!checked && verifyMode === "template_scan" && check === "nuclei_tech") return;
    setVerifyChecks((current) => {
      if (checked) return current.includes(check) ? current : [...current, check];
      return current.filter((item) => item !== check);
    });
  };

  const submitVerification = async () => {
    if (!detail || !verifyTarget || saving) return;
    if (!verifyConfirm) {
      toast.error(t("Confirm the verification scope first"));
      return;
    }
    if (verifyChecks.length === 0) {
      toast.error(t("Select at least one check"));
      return;
    }
    setSaving(true);
    try {
      const request = await api.riskMatchVerification(
        detail.match.id,
        {
          suggestion_id: verifyTarget.id > 0 ? verifyTarget.id : undefined,
          mode: verifyMode,
          checks: verifyChecks,
          confirm_scope: true,
        },
        `risk-verify-${detail.match.id}-${Date.now()}`,
      );
      toast.success(t("Verification request #{id} created", { id: request.id }));
      setVerifyTarget(null);
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to start verification"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const cancelVerification = async (request: RiskVerificationRequest) => {
    if (!detail) return;
    try {
      await api.riskVerificationCancel(request.id);
      toast.success(t("Verification cancelled"));
      await openDetail(detail.match.id);
    } catch (error) {
      toast.error(t("Failed to cancel verification"), {
        description: error instanceof Error ? error.message : undefined,
      });
    }
  };

  const cancelValidation = async (job: RiskValidationJob) => {
    if (!detail) return;
    try {
      await api.riskValidationCancel(job.id);
      toast.success(t("Verification cancelled"));
      await openDetail(detail.match.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to cancel verification"), {
        description: error instanceof Error ? error.message : undefined,
      });
    }
  };

  const submitPOCVerification = async () => {
    if (!pocTarget || !pocConfirm || saving) return;
    setSaving(true);
    try {
      const job = await api.riskMatchPOCVerification(
        pocTarget.id,
        { confirm_scope: true },
        `risk-poc-${pocTarget.id}-${Date.now()}`,
      );
      toast.success(t("POC validation job #{id} queued", { id: job.id }));
      setPocTarget(null);
      setPocConfirm(false);
      if (detail?.match.id === pocTarget.id) await openDetail(pocTarget.id);
      reload();
    } catch (error) {
      toast.error(t("Failed to start POC validation"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  const submitBatchVerification = async () => {
    if (!batchLevel || !batchConfirm || batchBusy || selectedIDs.length === 0) return;
    setBatchBusy(true);
    try {
      const result = await api.riskVerificationBatch({
        match_ids: selectedIDs,
        level: batchLevel,
        confirm_scope: true,
        idempotency_key: `risk-batch-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`,
      });
      setBatchResult(result);
      setBatchOnlyQueued(false);
      setBatchLevel(null);
      setBatchConfirm(false);
      setSelectedIDs([]);
      toast.success(
        t("Batch submitted: {queued} queued, {reused} reused", {
          queued: result.summary.queued,
          reused: result.summary.reused,
        }),
      );
      reload();
    } catch (error) {
      toast.error(t("Failed to submit batch verification"), {
        description: error instanceof Error ? error.message : undefined,
      });
    } finally {
      setBatchBusy(false);
    }
  };

  const totalOpen = (counts.pending_review ?? 0) + (counts.in_review ?? 0);
  const activeSuggestions = detail ? detail.review_suggestions.filter((item) => item.status === "active") : [];
  const ruleSuggestion = activeSuggestions.find((item) => item.source === "rule") ?? null;
  const aiSuggestion = activeSuggestions.find((item) => item.source === "ai") ?? null;
  const currentLayerIds = new Set(
    [ruleSuggestion?.id, aiSuggestion?.id].filter((id): id is number => typeof id === "number"),
  );
  const olderSuggestions = detail ? detail.review_suggestions.filter((item) => !currentLayerIds.has(item.id)) : [];
  const strengthCounts = page?.strength_counts ?? {};
  const exactStrengthCount = strengthCounts.strong ?? 0;
  const explicitStrengthCount = strengthCounts.medium ?? 0;
  const fallbackStrengthCount = strengthCounts.weak ?? 0;
  const weakHiddenCount = strength === "reliable" ? fallbackStrengthCount : 0;
  const verificationGate = summary?.verification_gate;
  const verificationGateBlocked =
    Boolean(summary?.verify_auto) &&
    (verificationGate?.state === "blocked" || verificationGate?.state === "rate_limited");
  const falsePositiveVerifySuggestion =
    falsePositiveDetail?.review_suggestions.find(
      (item) => item.status === "active" && !item.stale && item.recommended_action === "verify",
    ) ?? null;
  const pageItems = page?.items ?? [];
  const selectedSet = new Set(selectedIDs);
  const selectedItems = pageItems.filter((item) => selectedSet.has(item.id));
  const pageSelectable = pageItems.filter(
    (item) => item.active && (item.triage_state === "pending_review" || item.triage_state === "in_review"),
  );
  const allPageSelected = pageSelectable.length > 0 && pageSelectable.every((item) => selectedSet.has(item.id));
  const somePageSelected = pageSelectable.some((item) => selectedSet.has(item.id));
  const batchQueuedIDs = new Set(
    (batchResult?.items ?? []).filter((item) => item.outcome === "queued").map((item) => item.match_id),
  );
  const visibleItems = batchOnlyQueued ? pageItems.filter((item) => batchQueuedIDs.has(item.id)) : pageItems;
  const verificationRecords = detail
    ? [
        ...detail.verifications.map((request) => ({
          key: `read-only-${request.id}`,
          kind: "read_only" as const,
          createdAt: request.created_at,
          request,
        })),
        ...(detail.validation_jobs ?? []).map((job) => ({
          key: `poc-${job.id}`,
          kind: "poc" as const,
          createdAt: job.created_at,
          job,
        })),
      ].sort((left, right) => Date.parse(right.createdAt) - Date.parse(left.createdAt))
    : [];

  const toggleSelected = (id: number, checked: boolean) => {
    setSelectedIDs((current) => {
      if (checked) return current.includes(id) ? current : [...current, id];
      return current.filter((value) => value !== id);
    });
  };

  const toggleSelectPage = (checked: boolean) => {
    setSelectedIDs((current) => {
      if (!checked) return current.filter((id) => !pageSelectable.some((item) => item.id === id));
      const next = new Set(current);
      for (const item of pageSelectable) next.add(item.id);
      return Array.from(next);
    });
  };

  const renderSuggestionActions = (suggestion: RiskReviewSuggestion) => {
    if (!detail || suggestion.stale) return null;
    const targetState = suggestionTargetState(suggestion);
    return (
      <>
        {targetState ? (
          <Button
            size="sm"
            className="h-7 px-2 text-[11px]"
            onClick={() =>
              setAcceptTarget({
                suggestion,
                state: targetState,
                reason: suggestionReasonText(suggestion),
                transitioned: targetState !== detail.match.triage_state,
              })
            }
          >
            {targetState === detail.match.triage_state ? t("Mark as accepted") : t("Accept suggestion")}
          </Button>
        ) : null}
        {suggestion.recommended_action === "verify" && detail.verify_enabled ? (
          <Button
            size="sm"
            variant="outline"
            className="h-7 px-2 text-[11px]"
            onClick={() => openVerifyDialog(suggestion)}
          >
            <ShieldCheckIcon className="size-3.5" />
            {t("Start verification")}
          </Button>
        ) : null}
        <Button
          size="sm"
          variant="ghost"
          className="h-7 px-2 text-[11px]"
          onClick={() => void dismissSuggestion(suggestion)}
          disabled={saving}
        >
          {t("Dismiss suggestion")}
        </Button>
      </>
    );
  };

  const renderSuggestionBody = (suggestion: RiskReviewSuggestion) => (
    <div className="space-y-2 text-xs">
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge variant="outline" className={cn("h-5 px-1.5 text-[10px]", reviewVerdictTone(suggestion.verdict))}>
          {REVIEW_VERDICT_LABEL[suggestion.verdict]}
        </Badge>
        {suggestion.rule_id ? (
          <span className="font-mono text-[10px] text-muted-foreground">{suggestion.rule_id}</span>
        ) : null}
        <span className="text-[10px] text-muted-foreground">{REVIEW_CONFIDENCE_LABEL[suggestion.confidence]}</span>
        <span className="text-[10px] text-muted-foreground">{formatShortDateTime(suggestion.created_at)}</span>
        {suggestion.stale ? (
          <Badge variant="outline" className="h-4 border-amber-500/40 px-1 text-[9px] text-amber-500">
            {t("Stale suggestion")}
          </Badge>
        ) : null}
        {suggestion.outdated ? (
          <Badge variant="outline" className="h-4 px-1 text-[9px]">
            {t("Newer version available")}
          </Badge>
        ) : null}
      </div>
      <div className="rounded bg-muted/35 p-2 text-[11px]">{suggestionReasonText(suggestion)}</div>
      {suggestion.missing_evidence.length ? (
        <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
          <span className="text-muted-foreground">{t("Missing evidence")}:</span>
          {suggestion.missing_evidence.map((value) => (
            <Badge key={value} variant="outline" className="text-[9px]">
              {value}
            </Badge>
          ))}
        </div>
      ) : null}
      {suggestion.citations.length ? (
        <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
          <span className="text-muted-foreground">{t("Citations")}:</span>
          {suggestion.citations.map((citation, index) =>
            citation.kind === "finding" ? (
              <Link
                key={`${citation.kind}-${citation.ref}-${index}`}
                href={`/function/findings/detail?id=${citation.ref}`}
                className="inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] hover:bg-muted/40"
              >
                {t("Finding")} #{citation.ref}
                <ArrowUpRightIcon className="size-3" />
              </Link>
            ) : (
              <Badge
                key={`${citation.kind}-${citation.ref}-${index}`}
                variant="secondary"
                className="font-mono text-[9px]"
              >
                {citation.kind}:{citation.ref}
              </Badge>
            ),
          )}
        </div>
      ) : null}
      {suggestion.verification_plan ? (
        <div className="rounded border border-dashed p-2 text-[11px] text-muted-foreground">
          <div>
            {t("Suggested verification")}:{" "}
            {suggestion.verification_plan.goal || t("Confirm the matched version and exposure")}
          </div>
          <div className="mt-1 flex flex-wrap gap-1">
            {suggestion.verification_plan.checks.map((check) => (
              <Badge key={check} variant="outline" className="text-[9px]">
                {VERIFY_CHECK_LABEL[check] ?? check}
              </Badge>
            ))}
          </div>
        </div>
      ) : null}
    </div>
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
        {[
          { key: "pending_review", icon: Clock3Icon, tile: "bg-warning/10 text-warning ring-warning/20" },
          { key: "in_review", icon: EyeIcon, tile: "bg-info/10 text-info ring-info/20" },
          { key: "ignored", icon: BanIcon, tile: "bg-muted text-muted-foreground ring-border" },
          { key: "closed", icon: CheckCircle2Icon, tile: "bg-success/10 text-success ring-success/20" },
        ].map(({ key, icon: Icon, tile }) => (
          <Card key={key} className="flex-row items-center gap-3 p-3">
            <span className={cn("flex size-9 shrink-0 items-center justify-center rounded-lg ring-1 ring-inset", tile)}>
              <Icon className="size-4" />
            </span>
            <div className="min-w-0">
              <div className="truncate text-[11px] font-medium text-muted-foreground">
                {TRIAGE_LABEL[key as RiskTriageState]}
              </div>
              <div className="mt-1 text-2xl font-semibold leading-none tabular-nums">{counts[key] ?? 0}</div>
            </div>
          </Card>
        ))}
      </div>

      {companyId && summary?.company_authorization ? (
        summary.company_authorization.state === "active" ? (
          <div className="flex items-center gap-1.5 text-[11px] text-emerald-600 dark:text-emerald-400">
            <ShieldCheckIcon className="size-3.5" />
            <span>
              {t("Authorization valid until {time}", {
                time: authorizationShortTime(summary.company_authorization.ends_at),
              })}
            </span>
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-2 rounded-md border border-amber-500/30 bg-amber-500/[0.06] px-3 py-2 text-[11px] text-amber-700 dark:text-amber-400">
            <ShieldAlertIcon className="size-3.5 shrink-0" />
            <span>{companyAuthorizationNotice(summary.company_authorization)}</span>
            <Button
              variant="outline"
              size="sm"
              className="ml-auto h-6 px-2 text-[11px]"
              onClick={() => setAuthorizationOpen(true)}
            >
              {t("Configure authorization")}
            </Button>
          </div>
        )
      ) : null}

      <Card className="flex min-h-0 flex-1 flex-col overflow-hidden p-0">
        <div className="flex flex-wrap items-center gap-2 border-b p-3">
          <Tabs value={state} onValueChange={(value) => setState(value as RiskTriageState | "all" | "inactive")}>
            <TabsList>
              {STATE_TABS.map((item) => (
                <TabsTrigger key={item.value} value={item.value} className="group/tab gap-1.5 px-2">
                  {item.label}
                  {item.value !== "all" ? (
                    <span className="inline-flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full bg-muted-foreground/10 px-1 text-[10px] font-medium leading-none text-muted-foreground tabular-nums transition-colors group-data-[state=active]/tab:bg-foreground/10 group-data-[state=active]/tab:text-foreground">
                      {counts[item.value] ?? 0}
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
          <Select value={severity} onValueChange={setSeverity}>
            <SelectTrigger className="h-8 w-28 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t("Severity")}</SelectItem>
              <SelectItem value="critical">{t("Critical")}</SelectItem>
              <SelectItem value="high">{t("High")}</SelectItem>
              <SelectItem value="medium">{t("Medium")}</SelectItem>
              <SelectItem value="low">{t("Low")}</SelectItem>
            </SelectContent>
          </Select>
          <Select value={strength} onValueChange={setStrength}>
            <SelectTrigger
              className="h-8 w-36 text-xs"
              title={strength === "reliable" ? t("Excludes legacy product-name fallback matches") : undefined}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="reliable">{t("Priority queue")}</SelectItem>
              <SelectItem value="strong">{t("Exact version only")}</SelectItem>
              <SelectItem value="medium">{t("Evidence to verify")}</SelectItem>
              <SelectItem value="weak">{t("Weak fallback only")}</SelectItem>
              <SelectItem value="all">{t("All matches")}</SelectItem>
            </SelectContent>
          </Select>
          <Select value={exploitScore} onValueChange={setExploitScore}>
            <SelectTrigger className="h-8 w-32 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t("Exploitability")}</SelectItem>
              <SelectItem value="kev">{t("KEV")}</SelectItem>
              <SelectItem value="epss10">{t("EPSS {percent}%", { percent: 10 })}+</SelectItem>
              <SelectItem value="epss50">{t("EPSS {percent}%", { percent: 50 })}+</SelectItem>
            </SelectContent>
          </Select>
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
          <Select value={reviewVerdict} onValueChange={setReviewVerdict}>
            <SelectTrigger className="h-8 w-40 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t("Any suggestion")}</SelectItem>
              <SelectItem value="none">{t("No suggestion")}</SelectItem>
              <SelectItem value="likely_affected">{t("Likely affected")}</SelectItem>
              <SelectItem value="needs_verification">{t("Needs verification")}</SelectItem>
              <SelectItem value="likely_not_applicable">{t("Likely not applicable")}</SelectItem>
              <SelectItem value="already_covered">{t("Already covered")}</SelectItem>
            </SelectContent>
          </Select>
          <Select value={reviewStatus} onValueChange={setReviewStatus}>
            <SelectTrigger className="h-8 w-36 text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t("Any suggestion state")}</SelectItem>
              <SelectItem value="stale">{t("Stale suggestion")}</SelectItem>
              <SelectItem value="outdated">{t("Newer version available")}</SelectItem>
            </SelectContent>
          </Select>
          <Button variant="outline" size="sm" onClick={reload} disabled={loading}>
            <RefreshCwIcon className={cn("size-3.5", loading && "animate-spin")} />
            {t("Refresh")}
          </Button>
          {summary?.ai_enabled ? (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" size="sm" disabled={reviewBusy}>
                  {reviewBusy ? (
                    <Loader2Icon className="size-3.5 animate-spin" />
                  ) : (
                    <SparklesIcon className="size-3.5" />
                  )}
                  {t("AI review")}
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuLabel className="text-[11px] text-muted-foreground">{t("Review scope")}</DropdownMenuLabel>
                <DropdownMenuItem onSelect={() => void startReviewRun("pending")}>
                  {t("Pending review matches")}
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void startReviewRun("ids")}>
                  {t("Matches in the current filter")}
                </DropdownMenuItem>
                {latestRun && latestRun.status === "completed" && latestRun.failed + latestRun.rejected > 0 ? (
                  <>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem onSelect={() => void retryReviewRun(latestRun)}>
                      {t("Retry failed items")}
                    </DropdownMenuItem>
                  </>
                ) : null}
              </DropdownMenuContent>
            </DropdownMenu>
          ) : null}
        </div>

        {page && (exactStrengthCount > 0 || explicitStrengthCount > 0 || fallbackStrengthCount > 0) ? (
          <div className="flex flex-wrap items-center gap-2 border-b bg-muted/20 px-3 py-2 text-[11px] text-muted-foreground">
            <ShieldCheckIcon className="size-3.5 shrink-0 text-sky-500" />
            <span>{t("Match confidence describes the asset evidence, not the severity of the CVE.")}</span>
            <div className="flex flex-wrap items-center gap-1">
              {exactStrengthCount > 0 ? (
                <Button
                  variant={strength === "strong" ? "secondary" : "ghost"}
                  size="sm"
                  className="h-6 px-2 text-[11px]"
                  onClick={() => setStrength("strong")}
                >
                  {t("{count} exact-version matches", { count: exactStrengthCount })}
                </Button>
              ) : null}
              {explicitStrengthCount > 0 ? (
                <Button
                  variant={strength === "medium" ? "secondary" : "ghost"}
                  size="sm"
                  className="h-6 px-2 text-[11px]"
                  onClick={() => setStrength("medium")}
                >
                  {t("{count} explicit-evidence matches", { count: explicitStrengthCount })}
                </Button>
              ) : null}
              {fallbackStrengthCount > 0 ? (
                <Button
                  variant={strength === "weak" ? "secondary" : "ghost"}
                  size="sm"
                  className="h-6 px-2 text-[11px] text-amber-600 dark:text-amber-400"
                  onClick={() => setStrength("weak")}
                >
                  {t("{count} product-name fallbacks", { count: fallbackStrengthCount })}
                </Button>
              ) : null}
            </div>
          </div>
        ) : null}

        {summary &&
        (summary.stale > 0 ||
          summary.outdated > 0 ||
          activeRun ||
          weakHiddenCount > 0 ||
          verificationGateBlocked ||
          (summary.metrics?.auto_verifications ?? 0) > 0 ||
          (summary.metrics?.verifications_completed ?? 0) > 0) ? (
          <div className="flex flex-wrap items-center gap-2 border-b bg-muted/10 px-3 py-2 text-[11px] text-muted-foreground">
            {verificationGateBlocked && verificationGate ? (
              <div className="flex w-full flex-wrap items-center gap-2 text-amber-600 dark:text-amber-400">
                <ShieldAlertIcon className="size-3.5 shrink-0" />
                <span>{verificationGateMessage(verificationGate.reason_code, verificationGate.candidate_count)}</span>
                {verificationGate.reason_code !== "concurrency_limit" ? (
                  <Button
                    variant="outline"
                    size="sm"
                    className="ml-auto h-6 px-2 text-[11px]"
                    onClick={() => setAuthorizationOpen(true)}
                  >
                    {t("Configure authorization")}
                  </Button>
                ) : null}
              </div>
            ) : null}
            {weakHiddenCount > 0 ? (
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant="outline" className="h-5 border-amber-500/40 px-1.5 text-[10px] text-amber-500">
                  {t("{count} weak matches hidden", { count: weakHiddenCount })}
                </Badge>
                <Button variant="ghost" size="sm" className="h-6 px-2 text-[11px]" onClick={() => setStrength("weak")}>
                  {t("View weak matches")}
                </Button>
              </div>
            ) : null}
            {activeRun ? (
              <>
                <span className="font-medium text-foreground">
                  {t("AI review #{id} · {status}", {
                    id: activeRun.id,
                    status: activeRun.status === "queued" ? t("Queued") : t("Running"),
                  })}
                </span>
                <div className="min-w-32 flex-1">
                  <Progress
                    value={
                      activeRun.total > 0 ? Math.min(100, (runProcessedCount(activeRun) / activeRun.total) * 100) : 0
                    }
                  />
                </div>
                <span className="tabular-nums">
                  {t("{done}/{total} processed", { done: runProcessedCount(activeRun), total: activeRun.total })}
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-6 px-2 text-[11px]"
                  onClick={() => void cancelReviewRun(activeRun)}
                >
                  <XIcon className="size-3" />
                  {t("Cancel run")}
                </Button>
              </>
            ) : null}
            {summary.stale > 0 ? (
              <Badge variant="outline" className="h-5 border-amber-500/40 px-1.5 text-[10px] text-amber-500">
                {t("{count} stale suggestions", { count: summary.stale })}
              </Badge>
            ) : null}
            {summary.outdated > 0 ? (
              <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                {t("{count} outdated suggestions", { count: summary.outdated })}
              </Badge>
            ) : null}
            {summary.metrics &&
            (summary.metrics.auto_verifications > 0 || summary.metrics.verifications_completed > 0) ? (
              <span className="tabular-nums">
                {t("Auto verified {auto} · {completed} completed · {confirmed} confirmed", {
                  auto: summary.metrics.auto_verifications,
                  completed: summary.metrics.verifications_completed,
                  confirmed: summary.metrics.confirmed,
                })}
              </span>
            ) : null}
            {latestRun && latestRun.status === "cancelled" ? (
              <span>
                {t("Cancelled run #{id} · {remaining} not processed", {
                  id: latestRun.id,
                  remaining: Math.max(0, latestRun.total - runProcessedCount(latestRun)),
                })}
              </span>
            ) : null}
            {latestRun && latestRun.status === "failed" ? (
              <span className="text-rose-500">
                {reviewErrorText(latestRun.error_code ?? "") || latestRun.error || t("Failed")}
              </span>
            ) : null}
          </div>
        ) : null}

        {selectedIDs.length > 0 ? (
          <div className="flex flex-wrap items-center gap-2 border-b bg-primary/5 px-3 py-2 text-xs">
            <span className="font-medium">{t("{count} selected", { count: selectedIDs.length })}</span>
            <Button
              size="sm"
              variant="outline"
              className="h-7 px-2 text-[11px]"
              onClick={() => {
                setBatchLevel("read_only");
                setBatchConfirm(false);
              }}
            >
              <ShieldCheckIcon className="size-3.5" />
              {t("Batch read-only verification")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              className="h-7 px-2 text-[11px]"
              disabled={!summary?.poc_enabled || (summary?.poc?.templates_indexed ?? 0) === 0}
              title={
                !summary?.poc_enabled
                  ? t("POC validation is disabled")
                  : (summary?.poc?.templates_indexed ?? 0) === 0
                    ? t("Template index is unavailable")
                    : undefined
              }
              onClick={() => {
                setBatchLevel("poc");
                setBatchConfirm(false);
              }}
            >
              <BugIcon className="size-3.5" />
              {t("Batch POC validation")}
            </Button>
            <Button size="sm" variant="ghost" className="h-7 px-2 text-[11px]" onClick={() => setSelectedIDs([])}>
              <XIcon className="size-3.5" />
              {t("Clear selection")}
            </Button>
            {summary?.poc && !summary.poc.enabled ? (
              <span className="text-[10px] text-muted-foreground">{t("POC validation is disabled")}</span>
            ) : null}
          </div>
        ) : null}

        {batchResult ? (
          <div className="space-y-2 border-b bg-muted/15 px-3 py-2 text-[11px]">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{t("Batch verification result")}</span>
              <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                {t("Queued")}: {batchResult.summary.queued}
              </Badge>
              <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                {t("Reused")}: {batchResult.summary.reused}
              </Badge>
              {batchResult.summary.blocked > 0 ? (
                <Badge variant="outline" className="h-5 border-rose-500/40 px-1.5 text-[10px] text-rose-500">
                  {t("Blocked")}: {batchResult.summary.blocked}
                </Badge>
              ) : null}
              {batchResult.summary.skipped > 0 ? (
                <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                  {t("Skipped")}: {batchResult.summary.skipped}
                </Badge>
              ) : null}
              {batchResult.summary.rate_limited > 0 ? (
                <Badge variant="outline" className="h-5 border-amber-500/40 px-1.5 text-[10px] text-amber-500">
                  {t("Queue limit reached")}: {batchResult.summary.rate_limited}
                </Badge>
              ) : null}
              <Button
                variant={batchOnlyQueued ? "secondary" : "outline"}
                size="sm"
                className="ml-auto h-6 px-2 text-[10px]"
                onClick={() => setBatchOnlyQueued((value) => !value)}
              >
                {t("Only items queued in this batch")}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                className="size-6"
                aria-label={t("Close")}
                onClick={() => {
                  setBatchResult(null);
                  setBatchOnlyQueued(false);
                }}
              >
                <XIcon className="size-3.5" />
              </Button>
            </div>
            <div className="flex max-h-28 flex-wrap gap-1.5 overflow-y-auto">
              {batchResult.items
                .filter((item) => item.outcome !== "queued")
                .map((item) => (
                  <span
                    key={`${item.kind}-${item.match_id}`}
                    className="rounded border bg-background px-1.5 py-0.5 text-[10px] text-muted-foreground"
                  >
                    {item.cve_id || `#${item.match_id}`} · {BATCH_OUTCOME_LABEL[item.outcome]}
                    {item.reason_code ? ` · ${reviewErrorText(item.reason_code)}` : ""}
                  </span>
                ))}
            </div>
          </div>
        ) : null}

        <div className="grid grid-cols-[28px_minmax(210px,1.2fr)_150px_minmax(160px,1fr)_130px_110px_132px] gap-2 border-b bg-muted/20 px-3 py-2 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
          <span className="flex items-center">
            <Checkbox
              checked={allPageSelected ? true : somePageSelected ? "indeterminate" : false}
              disabled={pageSelectable.length === 0}
              aria-label={t("Select current page")}
              onCheckedChange={(checked) => toggleSelectPage(checked === true)}
            />
          </span>
          <span>{t("CVE / intelligence")}</span>
          <span>{t("Risk")}</span>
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
          ) : visibleItems.length ? (
            visibleItems.map((item) => (
              <div
                key={item.id}
                className="grid grid-cols-[28px_minmax(210px,1.2fr)_150px_minmax(160px,1fr)_130px_110px_132px] items-center gap-2 border-b px-3 py-2.5 text-xs last:border-b-0 hover:bg-muted/25"
              >
                <span className="flex items-center">
                  <Checkbox
                    checked={selectedSet.has(item.id)}
                    disabled={
                      !item.active || (item.triage_state !== "pending_review" && item.triage_state !== "in_review")
                    }
                    aria-label={t("Select {cve}", { cve: item.cve_id })}
                    onCheckedChange={(checked) => toggleSelected(item.id, checked === true)}
                  />
                </span>
                <button type="button" className="min-w-0 text-left" onClick={() => void openDetail(item.id)}>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-mono font-semibold">{item.cve_id}</span>
                    <Badge
                      variant="outline"
                      className={cn("h-4 px-1 text-[9px]", MATCH_STRENGTH_TONE[item.match_strength])}
                    >
                      {matchStrengthLabel(item)}
                    </Badge>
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
                    {item.review ? (
                      <Badge
                        variant="outline"
                        className={cn("h-4 px-1 text-[9px]", reviewVerdictTone(item.review.verdict))}
                      >
                        {REVIEW_VERDICT_LABEL[item.review.verdict]}
                      </Badge>
                    ) : null}
                    {item.rule_review && item.review?.source === "ai" && !item.rule_review.stale ? (
                      <Badge
                        variant="outline"
                        className={cn("h-4 px-1 text-[9px]", reviewVerdictTone(item.rule_review.verdict))}
                      >
                        {t("Rule")} · {REVIEW_VERDICT_LABEL[item.rule_review.verdict]}
                      </Badge>
                    ) : null}
                    {item.review?.outdated ? (
                      <Badge variant="outline" className="h-4 px-1 text-[9px] text-muted-foreground">
                        {t("Newer version available")}
                      </Badge>
                    ) : null}
                    {!item.review && item.rule_review?.stale ? (
                      <Badge variant="outline" className="h-4 border-amber-500/40 px-1 text-[9px] text-amber-500">
                        {t("Stale suggestion")}
                      </Badge>
                    ) : null}
                  </div>
                  <div className="mt-0.5 truncate text-[11px] text-muted-foreground">{item.title}</div>
                </button>
                <div className="min-w-0 space-y-0.5">
                  <Badge variant="outline" className={cn("h-4 w-fit px-1 text-[9px]", severityTone(item.severity))}>
                    {severityText(item.severity)}
                  </Badge>
                  <div className="text-[10px] tabular-nums text-muted-foreground">
                    {item.cvss > 0 ? t("CVSS {score}", { score: item.cvss.toFixed(1) }) : "—"}
                  </div>
                  <div
                    className={cn(
                      "truncate text-[10px] tabular-nums",
                      item.epss_scored && item.epss >= 0.5 ? "text-rose-500" : "text-muted-foreground",
                    )}
                  >
                    {epssText(item.epss, item.epss_scored)}
                  </div>
                </div>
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
                  {item.verification_kind && item.verification_status ? (
                    <Badge
                      variant="outline"
                      className={cn(
                        "mt-0.5 h-4 w-fit gap-1 px-1 text-[9px]",
                        item.verification_status === "running"
                          ? "border-sky-500/40 text-sky-500"
                          : "border-amber-500/40 text-amber-500",
                      )}
                    >
                      <span
                        className={cn(
                          "size-1.5 rounded-full",
                          item.verification_status === "running" ? "animate-pulse bg-sky-500" : "bg-amber-500",
                        )}
                      />
                      {item.verification_kind === "poc"
                        ? item.verification_status === "running"
                          ? t("POC verifying")
                          : t("POC queued")
                        : item.verification_status === "running"
                          ? t("Verifying")
                          : t("Queued")}
                    </Badge>
                  ) : null}
                </div>
                <div className="flex flex-col items-start gap-1">
                  <Badge variant="outline" className={cn("h-5 w-fit px-1.5 text-[9px]", stateTone(item.triage_state))}>
                    {TRIAGE_LABEL[item.triage_state]}
                  </Badge>
                  {item.triage_source === "rule" ? (
                    <Badge variant="outline" className="h-4 w-fit border-sky-500/40 px-1 text-[9px] text-sky-500">
                      {t("Rule auto-closed")}
                    </Badge>
                  ) : null}
                </div>
                <div className="flex justify-end gap-1">
                  <Button
                    variant="ghost"
                    size="icon"
                    className="size-7"
                    title={t("View suggestion")}
                    aria-label={t("View suggestion")}
                    onClick={() => void openDetail(item.id)}
                  >
                    <SparklesIcon className="size-3.5" />
                  </Button>
                  {item.active && (item.triage_state === "pending_review" || item.triage_state === "in_review") ? (
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-7 text-muted-foreground hover:text-amber-600"
                      title={t("Mark as false positive")}
                      aria-label={t("Mark as false positive")}
                      onClick={() => void openFalsePositive(item)}
                    >
                      <BanIcon className="size-3.5" />
                    </Button>
                  ) : null}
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
              <div>
                {batchOnlyQueued && (page?.items.length ?? 0) > 0
                  ? t("No items were queued in this batch")
                  : t("No matches in this queue")}
              </div>
              {totalOpen > 0 && state !== "pending_review" ? (
                <div>{t("{count} matches still await review", { count: totalOpen })}</div>
              ) : null}
            </div>
          )}
        </div>
        <TablePagination
          page={pageIndex}
          pageSize={pageSize}
          total={page?.total ?? 0}
          pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
          onPageChange={(next) => {
            setSelectedIDs([]);
            setPageIndex(next);
          }}
          onPageSizeChange={(nextSize) => {
            setSelectedIDs([]);
            setPageSize(nextSize);
            setPageIndex(1);
          }}
        />
      </Card>

      <Dialog
        open={Boolean(batchLevel)}
        onOpenChange={(open) => {
          if (!open) {
            setBatchLevel(null);
            setBatchConfirm(false);
          }
        }}
      >
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>
              {batchLevel === "poc" ? t("Batch POC validation") : t("Batch read-only verification")}
            </DialogTitle>
            <DialogDescription>{t("{count} selected matches", { count: selectedIDs.length })}</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-xs">
            <div className="max-h-56 space-y-1 overflow-y-auto rounded-md border p-2">
              {selectedItems.map((item) => (
                <div key={item.id} className="flex items-center gap-2 rounded px-1.5 py-1 hover:bg-muted/30">
                  <span className="font-mono font-medium">{item.cve_id}</span>
                  <span className="min-w-0 flex-1 truncate text-muted-foreground">{assetLabel(item)}</span>
                  {batchLevel === "poc" ? (
                    <Badge variant="outline" className="h-4 px-1 text-[9px]">
                      {item.plane}
                    </Badge>
                  ) : null}
                </div>
              ))}
            </div>
            <div className="rounded-md border bg-muted/20 p-2.5 text-[11px] text-muted-foreground">
              {batchLevel === "poc"
                ? t(
                    "External matches for the same asset share one isolated scan job with their CVE templates. Internal and cloud assets are skipped. POC jobs are never created automatically.",
                  )
                : t(
                    "The server derives checks and targets from each match's normalized verification plan. Clients cannot submit checks or targets.",
                  )}
            </div>
            {summary?.company_authorization && summary.company_authorization.state !== "active" ? (
              <div className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-2.5 py-2 text-[11px] text-amber-700 dark:text-amber-400">
                <ShieldAlertIcon className="mt-0.5 size-3.5 shrink-0" />
                <span>{companyAuthorizationNotice(summary.company_authorization)}</span>
              </div>
            ) : null}
            <label className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/5 px-2.5 py-2">
              <Checkbox checked={batchConfirm} onCheckedChange={(checked) => setBatchConfirm(checked === true)} />
              <span className="text-[11px]">
                {t(
                  "I confirm these actions only target single matched assets inside the active company authorization and approved scope.",
                )}
              </span>
            </label>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setBatchLevel(null)}>
              {t("Cancel")}
            </Button>
            <Button
              onClick={() => void submitBatchVerification()}
              disabled={!batchConfirm || batchBusy || selectedIDs.length === 0}
            >
              {batchBusy ? (
                <Loader2Icon className="size-4 animate-spin" />
              ) : batchLevel === "poc" ? (
                <BugIcon className="size-4" />
              ) : (
                <ShieldCheckIcon className="size-4" />
              )}
              {batchLevel === "poc" ? t("Queue POC validations") : t("Queue read-only verifications")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(pocTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setPocTarget(null);
            setPocConfirm(false);
          }
        }}
      >
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <BugIcon className="size-4 text-rose-500" />
              {t("Escalate to POC validation job")}
            </DialogTitle>
            <DialogDescription>
              {pocTarget?.cve_id}
              {pocTarget ? ` · ${assetLabel(pocTarget)}` : ""}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-xs">
            <div className="grid gap-2 sm:grid-cols-2">
              <div className="rounded-md border p-2.5">
                <div className="text-[10px] text-muted-foreground">{t("Template id")}</div>
                <div className="mt-0.5 font-mono font-medium">{detail?.verification_plan?.poc_template_id}</div>
              </div>
              <div className="rounded-md border p-2.5">
                <div className="text-[10px] text-muted-foreground">{t("Single target")}</div>
                <div className="mt-0.5 truncate">{pocTarget?.asset_url || pocTarget?.asset_ip || "—"}</div>
              </div>
            </div>
            <div className="rounded-md border border-amber-500/40 bg-amber-500/5 p-2.5 text-[11px] text-muted-foreground">
              {t(
                "This queues the CVE template for an explicit scan-plane job on the authorized target; templates for the same asset share one job. It queues behind the POC concurrency limit and only writes evidence after the job completes.",
              )}
            </div>
            <label className="flex items-start gap-2 rounded-md border px-2.5 py-2">
              <Checkbox checked={pocConfirm} onCheckedChange={(checked) => setPocConfirm(checked === true)} />
              <span className="text-[11px]">
                {t("I confirm this POC validation targets only the single matched authorized external asset.")}
              </span>
            </label>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setPocTarget(null)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitPOCVerification()} disabled={!pocConfirm || saving}>
              {saving ? <Loader2Icon className="size-4 animate-spin" /> : <BugIcon className="size-4" />}
              {t("Queue POC validation")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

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

      <Dialog
        open={Boolean(acceptTarget)}
        onOpenChange={(open) => {
          if (!open) setAcceptTarget(null);
        }}
      >
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{acceptTarget?.transitioned ? t("Accept suggestion") : t("Mark as accepted")}</DialogTitle>
            <DialogDescription>
              {acceptTarget?.suggestion.cve_id} · {acceptTarget ? TRIAGE_LABEL[acceptTarget.state] : ""}
            </DialogDescription>
          </DialogHeader>
          {acceptTarget ? (
            <div className="space-y-2 text-xs">
              <div className="rounded bg-muted/35 p-2 text-[11px] text-muted-foreground">
                {suggestionReasonText(acceptTarget.suggestion)}
              </div>
              <Textarea
                value={acceptTarget.reason}
                onChange={(event) => setAcceptTarget({ ...acceptTarget, reason: event.target.value })}
                placeholder={t("Reason, scope decision, or verification note")}
                maxLength={2000}
              />
            </div>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setAcceptTarget(null)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitAccept()} disabled={saving}>
              {saving ? <Loader2Icon className="size-4 animate-spin" /> : null}
              {acceptTarget?.transitioned ? t("Accept suggestion") : t("Mark as accepted")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(verifyTarget)}
        onOpenChange={(open) => {
          if (!open) setVerifyTarget(null);
        }}
      >
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{t("Start verification")}</DialogTitle>
            <DialogDescription>
              {verifyTarget?.cve_id}
              {detail ? ` · ${assetLabel(detail.match)}` : ""}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-xs">
            <div className="grid gap-2 sm:grid-cols-2">
              <div className="space-y-1">
                <div className="text-[11px] text-muted-foreground">{t("Verification mode")}</div>
                <Select
                  value={verifyMode}
                  onValueChange={(value) => changeVerifyMode(value as "detect_only" | "template_scan")}
                >
                  <SelectTrigger className="h-8 text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="detect_only">{t("Detect only")}</SelectItem>
                    <SelectItem value="template_scan">{t("Template scan")}</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1">
                <div className="text-[11px] text-muted-foreground">{t("Target")}</div>
                <div className="truncate rounded-md border px-2.5 py-2 font-mono text-[11px]">
                  {detail?.match.asset_url || detail?.match.asset_ip || "—"}
                </div>
              </div>
            </div>
            <div className="space-y-1.5">
              <div className="text-[11px] text-muted-foreground">{t("Read-only checks")}</div>
              {(detail?.available_checks ?? ["http_fingerprint", "version_probe", "nuclei_tech", "tls_cert"]).map(
                (check) => (
                  <label key={check} className="flex items-center gap-2 rounded-md border px-2.5 py-2">
                    <Checkbox
                      checked={verifyChecks.includes(check)}
                      disabled={verifyMode === "template_scan" && check === "nuclei_tech"}
                      onCheckedChange={(checked) => toggleVerifyCheck(check, checked === true)}
                    />
                    <span className="flex-1">{VERIFY_CHECK_LABEL[check] ?? check}</span>
                    <span className="font-mono text-[10px] text-muted-foreground">{check}</span>
                  </label>
                ),
              )}
            </div>
            <label className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/5 px-2.5 py-2">
              <Checkbox checked={verifyConfirm} onCheckedChange={(checked) => setVerifyConfirm(checked === true)} />
              <span className="text-[11px]">
                {t(
                  "I confirm this verification only targets the single matched asset and runs allowlisted read-only checks.",
                )}
              </span>
            </label>
            <div className="text-[10px] text-muted-foreground">
              {t(
                "Verification tasks never receive the general agent toolset and all targets are resolved by the server.",
              )}
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setVerifyTarget(null)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void submitVerification()} disabled={saving || !verifyConfirm}>
              {saving ? <Loader2Icon className="size-4 animate-spin" /> : <ShieldCheckIcon className="size-4" />}
              {t("Create verification task")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(falsePositiveTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setFalsePositiveTarget(null);
            setFalsePositiveDetail(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <BanIcon className="size-4 text-amber-500" />
              {t("Mark as false positive")}
            </DialogTitle>
            <DialogDescription>
              {falsePositiveTarget?.cve_id} · {falsePositiveTarget ? assetLabel(falsePositiveTarget) : ""}
            </DialogDescription>
          </DialogHeader>
          {falsePositiveLoading ? (
            <div className="space-y-2 py-2">
              <Skeleton className="h-20 w-full" />
              <Skeleton className="h-8 w-full" />
              <Skeleton className="h-16 w-full" />
            </div>
          ) : falsePositiveDetail ? (
            <div className="space-y-3 text-xs">
              <div className="space-y-2 rounded-md border bg-muted/20 p-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{t("Match evidence")}</span>
                  <Badge
                    variant="outline"
                    className={cn(
                      "h-5 px-1.5 text-[10px]",
                      MATCH_STRENGTH_TONE[falsePositiveDetail.match.match_strength],
                    )}
                  >
                    {matchStrengthLabel(falsePositiveDetail.match)}
                  </Badge>
                  {falsePositiveDetail.match.linked_finding_count > 0 ? (
                    <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                      {t("{count} findings", { count: falsePositiveDetail.match.linked_finding_count })}
                    </Badge>
                  ) : null}
                </div>
                <div className="flex flex-wrap gap-1">
                  {falsePositiveDetail.match.match_reasons.map((value) => (
                    <Badge key={value} variant="secondary" className="text-[9px]" title={value}>
                      {MATCH_REASON_LABEL[value] ?? value}
                    </Badge>
                  ))}
                </div>
                {falsePositiveDetail.review_suggestions.filter((item) => item.status === "active").length ? (
                  <div className="space-y-1.5 border-t pt-2">
                    {falsePositiveDetail.review_suggestions
                      .filter((item) => item.status === "active")
                      .map((suggestion) => (
                        <div key={suggestion.id} className="text-[11px] leading-relaxed">
                          <span className="mr-1 font-medium">
                            {suggestion.source === "ai" ? t("AI layer") : t("Rule layer")}:
                          </span>
                          <span className="text-muted-foreground">
                            {REVIEW_VERDICT_LABEL[suggestion.verdict]} · {suggestionReasonText(suggestion)}
                          </span>
                        </div>
                      ))}
                  </div>
                ) : (
                  <div className="border-t pt-2 text-[11px] text-muted-foreground">
                    {t("No review suggestion is available yet.")}
                  </div>
                )}
                {falsePositiveDetail.match.match_strength === "weak" ? (
                  <div className="rounded border border-amber-500/30 bg-amber-500/5 px-2 py-1.5 text-[11px] text-amber-600 dark:text-amber-400">
                    {t(
                      "This is only a product-name fallback match. Verify the product and version before confirming a false positive.",
                    )}
                  </div>
                ) : matchNeedsVersionVerification(falsePositiveDetail.match) ? (
                  <div className="rounded border border-sky-500/30 bg-sky-500/5 px-2 py-1.5 text-[11px] text-sky-600 dark:text-sky-400">
                    {t(
                      "Version evidence is still missing. Verify the product and version before confirming a false positive.",
                    )}
                  </div>
                ) : null}
              </div>

              <div className="space-y-1.5">
                <label className="text-[11px] font-medium" htmlFor="risk-false-positive-reason">
                  {t("Why is this a false positive?")}
                </label>
                <Select
                  value={falsePositiveReason}
                  onValueChange={(value) => setFalsePositiveReason(value as FalsePositiveReason)}
                >
                  <SelectTrigger id="risk-false-positive-reason" className="h-9 text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {FALSE_POSITIVE_REASONS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <Textarea
                value={falsePositiveNote}
                onChange={(event) => setFalsePositiveNote(event.target.value)}
                placeholder={
                  falsePositiveReason === "other" ? t("Describe the false-positive reason") : t("Optional note")
                }
                maxLength={2000}
              />
              <div className="rounded-md border px-3 py-2 text-[11px] text-muted-foreground">
                {t(
                  "This is saved as ignored. The match, evidence, and review history are retained and can be reopened.",
                )}
              </div>
            </div>
          ) : (
            <div className="py-4 text-xs text-muted-foreground">{t("Unable to load match evidence.")}</div>
          )}
          <DialogFooter className="flex-wrap gap-2">
            <Button
              variant="outline"
              onClick={() => {
                const item = falsePositiveTarget;
                const loaded = falsePositiveDetail;
                setFalsePositiveTarget(null);
                if (loaded) {
                  setDetail(loaded);
                } else if (item) {
                  void openDetail(item.id);
                }
              }}
            >
              {t("Open full evidence")}
            </Button>
            {falsePositiveVerifySuggestion && falsePositiveDetail?.verify_enabled ? (
              <Button
                variant="outline"
                onClick={() => {
                  if (!falsePositiveDetail || !falsePositiveVerifySuggestion) return;
                  setFalsePositiveTarget(null);
                  setDetail(falsePositiveDetail);
                  openVerifyDialog(falsePositiveVerifySuggestion, falsePositiveDetail);
                }}
              >
                <ShieldCheckIcon className="size-4" />
                {t("Start read-only verification")}
              </Button>
            ) : null}
            <Button variant="outline" className="ml-auto" onClick={() => setFalsePositiveTarget(null)}>
              {t("Cancel")}
            </Button>
            <Button
              variant="outline"
              className="border-amber-500/40 text-amber-600 hover:bg-amber-500/10 hover:text-amber-600 dark:text-amber-400"
              onClick={() => void submitFalsePositive()}
              disabled={falsePositiveBusy || falsePositiveLoading || !falsePositiveDetail}
            >
              {falsePositiveBusy ? <Loader2Icon className="size-4 animate-spin" /> : <BanIcon className="size-4" />}
              {t("Confirm false positive")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(detail) || detailLoading} onOpenChange={(open) => !open && setDetail(null)}>
        <DialogContent className="flex max-h-[88dvh] flex-col gap-0 overflow-hidden p-0 sm:max-w-5xl">
          {detailLoading && !detail ? (
            <div className="space-y-3 p-5">
              <Skeleton className="h-6 w-56" />
              <Skeleton className="h-24 w-full" />
              <Skeleton className="h-40 w-full" />
            </div>
          ) : detail ? (
            <>
              <div className="shrink-0 border-b bg-muted/20 px-5 py-4 pr-12">
                <DialogHeader>
                  <DialogTitle className="flex flex-wrap items-center gap-2">
                    <span className="font-mono">{detail.match.cve_id}</span>
                    <Badge variant="outline" className={severityTone(detail.match.severity)}>
                      {severityText(detail.match.severity)}
                    </Badge>
                    <Badge variant="outline">{TRIAGE_LABEL[detail.match.triage_state]}</Badge>
                    {detail.match.kev ? (
                      <Badge variant="outline" className="border-rose-500/40 text-rose-500">
                        KEV
                      </Badge>
                    ) : null}
                    {detail.match.active &&
                    (detail.match.triage_state === "pending_review" || detail.match.triage_state === "in_review") ? (
                      <Button
                        variant="ghost"
                        size="sm"
                        className="ml-auto h-7 px-2 text-[11px] text-muted-foreground hover:text-amber-600"
                        onClick={() => {
                          if (!detail) return;
                          const item = detail.match;
                          setDetail(null);
                          void openFalsePositive(item);
                        }}
                      >
                        <BanIcon className="size-3.5" />
                        {t("Mark as false positive")}
                      </Button>
                    ) : null}
                  </DialogTitle>
                  <DialogDescription>{detail.match.title || detail.match.description}</DialogDescription>
                </DialogHeader>
              </div>

              <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4">
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  <Card className="space-y-1.5 p-3 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-semibold">{t("Matched asset")}</span>
                      <Badge
                        variant="outline"
                        className={cn("h-4 px-1 text-[9px]", MATCH_STRENGTH_TONE[detail.match.match_strength])}
                      >
                        {matchStrengthLabel(detail.match)}
                      </Badge>
                    </div>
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
                        <Badge key={value} variant="secondary" className="text-[9px]" title={value}>
                          {MATCH_REASON_LABEL[value] ?? value}
                        </Badge>
                      ))}
                    </div>
                    {matchNeedsVersionVerification(detail.match) ? (
                      <div className="rounded border border-sky-500/30 bg-sky-500/5 px-2 py-1.5 text-[11px] text-sky-600 dark:text-sky-400">
                        {t("Version evidence is still missing; verify the deployed product version.")}
                      </div>
                    ) : null}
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

                  <Card className="space-y-2 p-3 sm:col-span-2 lg:col-span-1">
                    <div className="flex items-center gap-1.5 text-xs font-semibold">
                      <ShieldAlertIcon className="size-3.5 text-rose-500" />
                      {t("Risk overview")}
                    </div>
                    <div className="flex flex-wrap items-center gap-2 text-[11px]">
                      <Badge variant="outline" className={cn("h-6 px-2", severityTone(detail.match.severity))}>
                        {severityText(detail.match.severity)}
                      </Badge>
                      <span className="rounded-md border px-2 py-1 tabular-nums">
                        {detail.match.cvss > 0 ? t("CVSS {score}", { score: detail.match.cvss.toFixed(1) }) : "—"}
                      </span>
                      <span
                        className={cn(
                          "rounded-md border px-2 py-1 tabular-nums",
                          detail.match.epss_scored && detail.match.epss >= 0.5
                            ? "border-rose-500/40 text-rose-500"
                            : "",
                        )}
                      >
                        {epssText(detail.match.epss, detail.match.epss_scored)}
                      </span>
                      {detail.match.kev ? (
                        <Badge variant="outline" className="h-6 border-rose-500/40 px-2 text-rose-500">
                          KEV
                        </Badge>
                      ) : null}
                      {detail.match.kev_due_at ? (
                        <span className="text-muted-foreground">
                          {t("KEV due {date}", { date: detail.match.kev_due_at })}
                        </span>
                      ) : null}
                    </div>
                  </Card>
                </div>

                <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,0.9fr)]">
                  <div className="space-y-4">
                    {detail.verification_plan ? (
                      <Card className="space-y-2.5 p-3">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5 text-xs font-semibold">
                            <ShieldCheckIcon className="size-3.5 text-emerald-500" />
                            {t("Suggested verification plan")}
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                              {detail.verification_plan.source === "ai"
                                ? t("AI layer")
                                : detail.verification_plan.source === "rule"
                                  ? t("Rule layer")
                                  : t("Default plan")}
                            </Badge>
                            <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                              {detail.verification_plan.mode === "template_scan"
                                ? t("Template scan")
                                : t("Detect only")}
                            </Badge>
                          </div>
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5">
                          {detail.verification_plan.read_only_checks.map((check) => (
                            <Badge key={check} variant="outline" className="text-[10px]">
                              {VERIFY_CHECK_LABEL[check] ?? check}
                            </Badge>
                          ))}
                        </div>
                        <div className="flex flex-wrap items-center gap-2">
                          {detail.verify_enabled ? (
                            <Button
                              size="sm"
                              variant="outline"
                              className="h-7 px-2 text-[11px]"
                              disabled={
                                !detail.match.active ||
                                detail.match.triage_state === "ignored" ||
                                detail.match.triage_state === "closed"
                              }
                              onClick={() => openVerifyDialog(null, detail)}
                            >
                              <ShieldCheckIcon className="size-3.5" />
                              {t("Start read-only verification")}
                            </Button>
                          ) : null}
                          {detail.verification_plan.poc_available ? (
                            <Button
                              size="sm"
                              variant="outline"
                              className="h-7 px-2 text-[11px]"
                              disabled={
                                !detail.match.active ||
                                detail.match.plane !== "external" ||
                                detail.match.triage_state === "ignored" ||
                                detail.match.triage_state === "closed"
                              }
                              onClick={() => {
                                setPocTarget(detail.match);
                                setPocConfirm(false);
                              }}
                            >
                              <BugIcon className="size-3.5" />
                              {t("Escalate to POC validation job")}
                            </Button>
                          ) : (
                            <span className="text-[10px] text-muted-foreground">
                              {t("POC unavailable")}:{" "}
                              {reviewErrorText(detail.verification_plan.poc_unavailable_reason ?? "")}
                            </span>
                          )}
                          {detail.verification_plan.poc_template_id ? (
                            <span className="font-mono text-[10px] text-muted-foreground">
                              {detail.verification_plan.poc_template_id}
                            </span>
                          ) : null}
                        </div>
                      </Card>
                    ) : null}

                    <Card className="space-y-3 p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex items-center gap-1.5 text-xs font-semibold">
                          <LayersIcon className="size-3.5 text-primary" />
                          {t("Review layers")}
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Button
                            size="sm"
                            variant="outline"
                            className="h-7 px-2 text-[11px]"
                            onClick={() => void rerunRuleReview()}
                            disabled={rerunningRule}
                          >
                            <ShieldCheckIcon className={cn("size-3.5", rerunningRule && "animate-spin")} />
                            {t("Run rule review")}
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            className="h-7 px-2 text-[11px]"
                            onClick={() => void rerunReview()}
                            disabled={rerunning}
                          >
                            <RefreshCwIcon className={cn("size-3.5", rerunning && "animate-spin")} />
                            {t("Re-analyze")}
                          </Button>
                        </div>
                      </div>

                      <div className="space-y-2 rounded-md border p-2.5">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5 text-[11px] font-semibold">
                            <ShieldCheckIcon className="size-3.5 text-sky-500" />
                            {t("Rule layer")}
                            <Badge variant="outline" className="h-4 px-1 text-[9px] text-muted-foreground">
                              {t("Runs automatically")}
                            </Badge>
                          </div>
                          {ruleSuggestion ? (
                            <div className="flex flex-wrap items-center gap-1.5">
                              {renderSuggestionActions(ruleSuggestion)}
                            </div>
                          ) : null}
                        </div>
                        {ruleSuggestion ? (
                          renderSuggestionBody(ruleSuggestion)
                        ) : (
                          <div className="text-[11px] text-muted-foreground">
                            {t("No deterministic rule matched this match.")}
                          </div>
                        )}
                      </div>

                      <div className="space-y-2 rounded-md border p-2.5">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5 text-[11px] font-semibold">
                            <SparklesIcon className="size-3.5 text-violet-500" />
                            {t("AI layer")}
                          </div>
                          {aiSuggestion ? (
                            <div className="flex flex-wrap items-center gap-1.5">
                              {renderSuggestionActions(aiSuggestion)}
                            </div>
                          ) : null}
                        </div>
                        {aiSuggestion ? (
                          renderSuggestionBody(aiSuggestion)
                        ) : (
                          <div className="text-[11px] text-muted-foreground">
                            {summary?.ai_enabled
                              ? t("No AI suggestion yet. Re-analyze to queue an AI review.")
                              : t("AI review is disabled in system settings.")}
                          </div>
                        )}
                      </div>

                      {verificationRecords.length ? (
                        <div className="space-y-1.5 border-t pt-2">
                          <div className="text-[11px] font-semibold">{t("Verification records")}</div>
                          {verificationRecords.map((record) =>
                            record.kind === "read_only" ? (
                              <div
                                key={record.key}
                                className="flex flex-wrap items-center gap-2 rounded-md border px-2.5 py-2 text-[11px]"
                              >
                                <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                                  {t("Read-only")}
                                </Badge>
                                <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                                  {verificationSummary(record.request)}
                                </Badge>
                                {record.request.requested_by == null ? (
                                  <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                                    {t("Automatic")}
                                  </Badge>
                                ) : null}
                                <span className="text-muted-foreground">
                                  {record.request.mode === "detect_only" ? t("Detect only") : t("Template scan")}
                                </span>
                                {record.request.task_id ? (
                                  <Link
                                    href={`/function/tasks/detail?id=${record.request.task_id}`}
                                    className="inline-flex items-center gap-1 text-primary hover:underline"
                                  >
                                    {t("Task #{id}", { id: record.request.task_id })}
                                    <ArrowUpRightIcon className="size-3" />
                                  </Link>
                                ) : null}
                                {record.request.observation_id ? (
                                  <span className="text-muted-foreground">
                                    {t("Observation #{id}", { id: record.request.observation_id })}
                                  </span>
                                ) : null}
                                {record.request.retest_id ? (
                                  <span className="text-muted-foreground">
                                    {t("Retest #{id}", { id: record.request.retest_id })}
                                  </span>
                                ) : null}
                                {record.request.conclusion_note ? (
                                  <span className="w-full truncate text-muted-foreground">
                                    {record.request.conclusion_note}
                                  </span>
                                ) : null}
                                {record.request.status === "queued" || record.request.status === "running" ? (
                                  <Button
                                    variant="ghost"
                                    size="sm"
                                    className="ml-auto h-6 px-2 text-[11px]"
                                    onClick={() => void cancelVerification(record.request)}
                                  >
                                    {t("Cancel")}
                                  </Button>
                                ) : null}
                              </div>
                            ) : (
                              <div
                                key={record.key}
                                className="flex flex-wrap items-center gap-2 rounded-md border px-2.5 py-2 text-[11px]"
                              >
                                <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                                  POC
                                </Badge>
                                <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                                  {validationSummary(record.job)}
                                </Badge>
                                {record.job.requested_by == null ? (
                                  <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                                    {t("Automatic")}
                                  </Badge>
                                ) : null}
                                <span className="font-mono text-[10px] text-muted-foreground">
                                  {record.job.template_id}
                                </span>
                                {record.job.scan_job_id ? (
                                  <Link
                                    href={`/scan/jobs/detail?id=${record.job.scan_job_id}`}
                                    className="inline-flex items-center gap-1 text-primary hover:underline"
                                  >
                                    {t("Scan job #{id}", { id: record.job.scan_job_id })}
                                    <ArrowUpRightIcon className="size-3" />
                                  </Link>
                                ) : null}
                                {record.job.conclusion_note ? (
                                  <span className="w-full truncate text-muted-foreground">
                                    {record.job.conclusion_note}
                                  </span>
                                ) : null}
                                {record.job.status === "queued" || record.job.status === "running" ? (
                                  <Button
                                    variant="ghost"
                                    size="sm"
                                    className="ml-auto h-6 px-2 text-[11px]"
                                    onClick={() => void cancelValidation(record.job)}
                                  >
                                    {t("Cancel")}
                                  </Button>
                                ) : null}
                              </div>
                            ),
                          )}
                        </div>
                      ) : null}

                      {olderSuggestions.length ? (
                        <details className="border-t pt-2 text-[11px]">
                          <summary className="flex cursor-pointer items-center gap-1.5 text-muted-foreground">
                            <HistoryIcon className="size-3.5" />
                            {t("Suggestion history ({count})", { count: olderSuggestions.length })}
                          </summary>
                          <div className="mt-2 space-y-1.5">
                            {olderSuggestions.map((item) => (
                              <div key={item.id} className="rounded-md border px-2.5 py-2">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <Badge variant="outline" className="h-5 px-1.5 text-[10px]">
                                    {REVIEW_VERDICT_LABEL[item.verdict]}
                                  </Badge>
                                  <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
                                    {item.source === "ai" ? t("AI suggestion") : t("Rule suggestion")}
                                  </Badge>
                                  <span className="text-muted-foreground">
                                    {SUGGESTION_STATUS_LABEL[item.status] ?? item.status}
                                  </span>
                                  {item.stale ? (
                                    <Badge
                                      variant="outline"
                                      className="h-4 border-amber-500/40 px-1 text-[9px] text-amber-500"
                                    >
                                      {t("Stale suggestion")}
                                    </Badge>
                                  ) : null}
                                  <span className="text-muted-foreground">{formatShortDateTime(item.created_at)}</span>
                                </div>
                                <div className="mt-1 text-muted-foreground">{suggestionReasonText(item)}</div>
                              </div>
                            ))}
                          </div>
                        </details>
                      ) : null}
                    </Card>
                  </div>

                  <div className="space-y-4">
                    <Card className="space-y-3 p-3">
                      <div className="flex items-center gap-1.5 text-xs font-semibold">
                        <ShieldAlertIcon className="size-3.5 text-amber-500" />
                        {t("Record evidence")}
                      </div>
                      <div className="grid gap-2 sm:grid-cols-2">
                        <Select
                          value={evidenceLevel}
                          onValueChange={(value) => setEvidenceLevel(value as RiskEvidenceLevel)}
                        >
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
                      <Button size="sm" className="self-end" onClick={() => void submitEvidence()} disabled={saving}>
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
                      <div className="grid gap-2">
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

                    <Card className="space-y-2 p-3">
                      <div className="flex items-center gap-1.5 text-xs font-semibold">
                        <HistoryIcon className="size-3.5 text-muted-foreground" />
                        {t("Audit history")}
                      </div>
                      <div className="space-y-1.5">
                        {detail.history.map((event) => (
                          <div key={event.id} className="rounded-md border px-2.5 py-2 text-[11px]">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Badge variant="secondary" className="text-[9px]">
                                {event.event_kind}
                              </Badge>
                              {event.actor_kind && event.actor_kind !== "user" ? (
                                <Badge variant="outline" className="text-[9px]">
                                  {event.actor_kind}
                                </Badge>
                              ) : null}
                              <span className="text-muted-foreground">{formatShortDateTime(event.created_at)}</span>
                              {event.to_triage_state ? (
                                <span>
                                  {event.from_triage_state ? `${event.from_triage_state} → ` : ""}
                                  {event.to_triage_state}
                                </span>
                              ) : null}
                              {event.to_evidence_level ? (
                                <span className="font-mono">{event.to_evidence_level}</span>
                              ) : null}
                            </div>
                            {event.reason ? <div className="mt-1 text-muted-foreground">{event.reason}</div> : null}
                          </div>
                        ))}
                      </div>
                    </Card>
                  </div>
                </div>
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
      <CompanyAuthorizationDialog
        open={authorizationOpen}
        onOpenChange={setAuthorizationOpen}
        defaultCompany={companyId ?? undefined}
        startCreating
        context="risk"
        onDone={reload}
      />
    </div>
  );
}
