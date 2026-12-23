export type ReportDiffLine = { kind: "same" | "add" | "del"; text: string };

function splitReportLines(text: string): string[] {
  if (!text) return [];
  return text.replace(/\r\n/g, "\n").split("\n");
}

// diffReportLines returns an LCS-based line diff between two report bodies.
// Very large inputs fall back to a plain "everything replaced" diff so the UI
// never freezes on pathological reports.
export function diffReportLines(before: string, after: string): ReportDiffLine[] {
  const a = splitReportLines(before);
  const b = splitReportLines(after);
  const n = a.length;
  const m = b.length;
  if (n * m > 2_000_000) {
    return [...a.map((text) => ({ kind: "del" as const, text })), ...b.map((text) => ({ kind: "add" as const, text }))];
  }
  const dp: Int32Array[] = Array.from({ length: n + 1 }, () => new Int32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
    }
  }
  const out: ReportDiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (a[i] === b[j]) {
      out.push({ kind: "same", text: a[i] });
      i++;
      j++;
    } else if (dp[i + 1][j] >= dp[i][j + 1]) {
      out.push({ kind: "del", text: a[i] });
      i++;
    } else {
      out.push({ kind: "add", text: b[j] });
      j++;
    }
  }
  while (i < n) out.push({ kind: "del", text: a[i++] });
  while (j < m) out.push({ kind: "add", text: b[j++] });
  return out;
}

export function hasReportDiff(lines: ReportDiffLine[]): boolean {
  return lines.some((line) => line.kind !== "same");
}

export type ReportTemplateKey = "standard" | "executive" | "remediation";
export const REPORT_TEMPLATE_KEYS: ReportTemplateKey[] = ["standard", "executive", "remediation"];

const REPORT_TEMPLATE_SKELETONS: Record<ReportTemplateKey, string> = {
  standard: `## Overview

## Severity and Escalation Rationale

## Consolidated Findings

## Root Cause and Attack Chain

## Affected Assets and Scope

## Verification, Status and Retests

## Conflicts and Caveats

## Recommendations

## Source Index`,
  executive: `## Executive Summary

## Business Impact

## Risk Rating

## Key Evidence

## Recommended Actions`,
  remediation: `## Remediation Plan

### Immediate Actions

### Short-term Fixes

### Long-term Hardening

### Verification Steps`,
};

export function reportTemplateSkeleton(key: ReportTemplateKey): string {
  return REPORT_TEMPLATE_SKELETONS[key] ?? REPORT_TEMPLATE_SKELETONS.standard;
}

// applyReportTemplate fills an empty draft with the skeleton or appends it to
// existing content without discarding anything the operator already wrote.
export function applyReportTemplate(draft: string, key: ReportTemplateKey): string {
  const skeleton = reportTemplateSkeleton(key);
  if (!draft.trim()) return skeleton;
  return `${draft.replace(/\s+$/u, "")}\n\n${skeleton}`;
}
