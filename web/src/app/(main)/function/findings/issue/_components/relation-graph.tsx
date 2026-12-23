"use client";

import * as React from "react";

import { t } from "@/i18n";
import type { FindingCaseMember, FindingCaseRelation } from "@/lib/types";

const SEVERITY_FILL: Record<string, string> = {
  critical: "#dc2626",
  high: "#ea580c",
  medium: "#d97706",
  low: "#0284c7",
};

function relationColor(kind: string): string {
  switch (kind) {
    case "composite_escalation":
      return "#dc2626";
    case "same_root_cause":
      return "#2563eb";
    case "fingerprint_duplicate":
      return "#64748b";
    default:
      return "#7c3aed";
  }
}

function relationLabel(kind: string): string {
  switch (kind) {
    case "composite_escalation":
      return t("Composite escalation");
    case "same_root_cause":
      return t("Same root cause");
    case "fingerprint_duplicate":
      return t("Fingerprint duplicate");
    case "related_manual":
      return t("Manual relation");
    case "legacy_manual":
      return t("Legacy relation");
    default:
      return kind;
  }
}

function truncateLabel(value: string, max: number): string {
  const text = (value || "").trim();
  if (text.length <= max) return text;
  return `${text.slice(0, max - 1)}…`;
}

export function RelationGraph({
  members,
  relations,
}: {
  members: FindingCaseMember[];
  relations: FindingCaseRelation[];
}) {
  const layout = React.useMemo(() => {
    const width = 680;
    const height = Math.max(240, Math.min(440, 150 + members.length * 24));
    const cx = width / 2;
    const cy = height / 2;
    const radius = Math.max(70, Math.min(width, height) / 2 - 64);
    const positions = new Map<number, { x: number; y: number }>();
    members.forEach((member, index) => {
      const angle = (2 * Math.PI * index) / Math.max(1, members.length) - Math.PI / 2;
      positions.set(member.finding_id, {
        x: cx + radius * Math.cos(angle),
        y: cy + radius * Math.sin(angle),
      });
    });
    return { width, height, positions };
  }, [members]);

  if (members.length === 0) return null;
  const showEdgeLabels = relations.length <= 8;
  const kinds = Array.from(new Set(relations.map((r) => r.relation_kind)));

  return (
    <div className="flex flex-col gap-2">
      <div className="scrollbar-soft overflow-x-auto rounded-lg border bg-muted/10 p-2">
        <svg
          viewBox={`0 0 ${layout.width} ${layout.height}`}
          className="h-auto w-full min-w-[560px]"
          role="img"
          aria-label={t("Relation graph")}
        >
          {relations.map((rel) => {
            const from = layout.positions.get(rel.finding_a);
            const to = layout.positions.get(rel.finding_b);
            if (!from || !to) return null;
            const color = relationColor(rel.relation_kind);
            const dashed = rel.relation_kind === "fingerprint_duplicate";
            return (
              <g key={rel.id}>
                <line
                  x1={from.x}
                  y1={from.y}
                  x2={to.x}
                  y2={to.y}
                  stroke={color}
                  strokeWidth={rel.relation_kind === "composite_escalation" ? 2.6 : 1.6}
                  strokeDasharray={dashed ? "5 4" : undefined}
                  strokeOpacity={0.85}
                >
                  <title>{`${relationLabel(rel.relation_kind)}${rel.rationale ? ` · ${rel.rationale}` : ""}`}</title>
                </line>
                {showEdgeLabels && (
                  <text
                    x={(from.x + to.x) / 2}
                    y={(from.y + to.y) / 2 - 4}
                    textAnchor="middle"
                    fontSize={9}
                    fill={color}
                  >
                    {relationLabel(rel.relation_kind)}
                  </text>
                )}
              </g>
            );
          })}
          {members.map((member) => {
            const pos = layout.positions.get(member.finding_id);
            if (!pos) return null;
            const color = SEVERITY_FILL[member.severity] ?? "#64748b";
            const label = member.name || member.vulnclass || `#${member.finding_id}`;
            return (
              <g key={member.finding_id}>
                <circle cx={pos.x} cy={pos.y} r={18} fill={color} fillOpacity={0.9} stroke="#ffffff" strokeWidth={1.5}>
                  <title>{`#${member.finding_id} ${label} · ${member.severity}`}</title>
                </circle>
                <text x={pos.x} y={pos.y + 4} textAnchor="middle" fontSize={10} fontWeight={600} fill="#ffffff">
                  {`#${member.finding_id}`}
                </text>
                <text x={pos.x} y={pos.y + 32} textAnchor="middle" fontSize={10} className="fill-foreground">
                  {truncateLabel(label, 18)}
                </text>
              </g>
            );
          })}
        </svg>
      </div>
      <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground">
        {kinds.map((kind) => (
          <span key={kind} className="inline-flex items-center gap-1.5">
            <span className="inline-block h-0.5 w-4 rounded" style={{ backgroundColor: relationColor(kind) }} />
            {relationLabel(kind)}
          </span>
        ))}
        <span className="ml-auto tabular-nums">
          {t("{members} members · {relations} relations", { members: members.length, relations: relations.length })}
        </span>
      </div>
    </div>
  );
}
