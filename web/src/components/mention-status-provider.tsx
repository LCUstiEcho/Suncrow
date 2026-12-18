"use client";

import * as React from "react";

import Link from "next/link";

import { ExternalLinkIcon, Loader2Icon, RefreshCwIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { mentionTargetHref } from "@/lib/mention-navigation";
import { MentionStatusBatcher } from "@/lib/mention-status";
import type {
  MentionCurrentStatus,
  MentionDisplay,
  MentionMessageStatus,
  MessageMentionStatus,
  MessagePart,
} from "@/lib/types";
import { cn } from "@/lib/utils";

export type MentionStatusEntry = {
  mentions: MentionCurrentStatus[];
  loading: boolean;
  loaded: boolean;
  error?: string;
};

type MentionStatusContextValue = {
  entries: Record<string, MentionStatusEntry>;
  retain: (messageUid: string) => () => void;
  refresh: (messageUid: string) => void;
};

const MentionStatusContext = React.createContext<MentionStatusContextValue | null>(null);

const IDLE_UNLOAD_MS = 60_000;

export function MentionStatusProvider({ children }: { children: React.ReactNode }) {
  const [entries, setEntries] = React.useState<Record<string, MentionStatusEntry>>({});
  const refs = React.useRef(new Map<string, number>());
  const cleanup = React.useRef(new Map<string, ReturnType<typeof setTimeout>>());
  const mounted = React.useRef(true);
  const batcher = React.useRef<MentionStatusBatcher | null>(null);
  if (!batcher.current) batcher.current = new MentionStatusBatcher((uids) => api.mentionCurrentStatuses(uids), 30);

  React.useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      batcher.current?.dispose();
      for (const timer of cleanup.current.values()) clearTimeout(timer);
      cleanup.current.clear();
    };
  }, []);

  const request = React.useCallback((messageUid: string) => {
    const uid = messageUid.trim();
    if (!uid) return;
    setEntries((current) => ({
      ...current,
      [uid]: {
        mentions: current[uid]?.mentions ?? [],
        loading: true,
        loaded: current[uid]?.loaded ?? false,
      },
    }));
    void batcher.current
      ?.request(uid)
      .then((result: MessageMentionStatus | null) => {
        if (!mounted.current) return;
        setEntries((current) => ({
          ...current,
          [uid]: {
            mentions: result?.mentions ?? [],
            loading: false,
            loaded: true,
          },
        }));
      })
      .catch((error: unknown) => {
        if (!mounted.current) return;
        setEntries((current) => ({
          ...current,
          [uid]: {
            mentions: current[uid]?.mentions ?? [],
            loading: false,
            loaded: false,
            error: error instanceof Error ? error.message : t("Could not load the latest reference status."),
          },
        }));
      });
  }, []);

  const retain = React.useCallback(
    (messageUid: string) => {
      const uid = messageUid.trim();
      if (!uid) return () => undefined;
      const timer = cleanup.current.get(uid);
      if (timer) {
        clearTimeout(timer);
        cleanup.current.delete(uid);
      }
      const count = refs.current.get(uid) ?? 0;
      refs.current.set(uid, count + 1);
      if (count === 0) request(uid);
      return () => {
        const next = (refs.current.get(uid) ?? 1) - 1;
        if (next > 0) {
          refs.current.set(uid, next);
          return;
        }
        refs.current.delete(uid);
        cleanup.current.set(
          uid,
          setTimeout(() => {
            cleanup.current.delete(uid);
            if ((refs.current.get(uid) ?? 0) === 0) {
              setEntries((current) => {
                if (!(uid in current)) return current;
                const nextEntries = { ...current };
                delete nextEntries[uid];
                return nextEntries;
              });
            }
          }, IDLE_UNLOAD_MS),
        );
      };
    },
    [request],
  );

  const refresh = React.useCallback(
    (messageUid: string) => {
      if (!messageUid.trim()) return;
      request(messageUid);
    },
    [request],
  );

  const value = React.useMemo(() => ({ entries, retain, refresh }), [entries, retain, refresh]);
  return <MentionStatusContext.Provider value={value}>{children}</MentionStatusContext.Provider>;
}

function useMentionStatusEntry(messageUid?: string): MentionStatusEntry | undefined {
  const context = React.useContext(MentionStatusContext);
  const retain = context?.retain;
  React.useEffect(() => {
    if (!messageUid || !retain) return;
    return retain(messageUid);
  }, [messageUid, retain]);
  return messageUid ? context?.entries[messageUid] : undefined;
}

function useRefreshMentionStatus(messageUid?: string) {
  const context = React.useContext(MentionStatusContext);
  return () => {
    if (messageUid) context?.refresh(messageUid);
  };
}

const LEGACY_TOKEN =
  /@\[(finding|asset|company|endpoint|IP|app|domain|subdomain|service)#([0-9]+)(?: ([^\]\r\n]*))?\]/g;

export function partsFromLegacyText(text: string): MessagePart[] {
  if (!text.includes("@[")) return text ? [{ type: "text", text }] : [];
  const parts: MessagePart[] = [];
  let cursor = 0;
  for (const match of text.matchAll(LEGACY_TOKEN)) {
    const start = match.index ?? 0;
    if (start > cursor) parts.push({ type: "text", text: text.slice(cursor, start) });
    const label = match[3]?.trim();
    parts.push({
      type: "mention",
      label: label ? `${match[1]} #${match[2]} · ${label}` : `${match[1]} #${match[2]}`,
      legacy_untracked: true,
    });
    cursor = start + match[0].length;
  }
  if (cursor < text.length) parts.push({ type: "text", text: text.slice(cursor) });
  return parts;
}

function statusTone(status?: MentionMessageStatus): string {
  switch (status) {
    case "stale":
      return "border-warning/60 bg-warning/10";
    case "merged":
      return "border-info/60 bg-info/10";
    case "deleted":
    case "redacted":
    case "unavailable":
      return "border-destructive/55 bg-destructive/10";
    default:
      return "border-primary/45 bg-primary/10";
  }
}

function primaryTone(status?: MentionMessageStatus): string {
  switch (status) {
    case "stale":
    case "merged":
    case "deleted":
    case "redacted":
    case "unavailable":
      return "border-primary-foreground/60 bg-primary-foreground/20 text-primary-foreground";
    default:
      return "border-primary-foreground/40 bg-primary-foreground/15 text-primary-foreground";
  }
}

function statusLabel(status: MentionMessageStatus): string {
  switch (status) {
    case "active":
      return t("Current");
    case "stale":
      return t("Stale");
    case "merged":
      return t("Merged");
    case "deleted":
      return t("Deleted");
    case "redacted":
      return t("Redacted");
    default:
      return t("Unavailable");
  }
}

function displaySubtitle(display?: MentionDisplay): string {
  if (!display) return "";
  const kind = display.kind_label_key ? t(display.kind_label_key) : "";
  return display.description ? `${kind} · ${display.description}` : kind;
}

function StructuredMentionChip({
  mentionId,
  status,
  loading,
  error,
  messageUid,
  tone,
}: {
  mentionId: string;
  status?: MentionCurrentStatus;
  loading: boolean;
  error?: string;
  messageUid: string;
  tone: "default" | "primary";
}) {
  const [open, setOpen] = React.useState(false);
  const refresh = useRefreshMentionStatus(messageUid);
  const effectiveStatus = status?.status;
  const sentLabel =
    status?.sent_display.label ||
    (effectiveStatus === "redacted"
      ? t("Redacted reference")
      : effectiveStatus === "unavailable"
        ? t("Unavailable reference")
        : mentionId);
  const current = status?.current;
  const canNavigate =
    !!status && (status.status === "active" || status.status === "stale" || status.status === "merged");
  const href = canNavigate ? mentionTargetHref(current) : null;
  const chipClass = tone === "primary" ? primaryTone(effectiveStatus) : statusTone(effectiveStatus);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={t("Reference {label} · {status}", {
            label: sentLabel,
            status: loading ? t("Loading") : status ? statusLabel(status.status) : t("Unavailable"),
          })}
          aria-busy={loading}
          className={cn(
            "mx-0.5 inline-flex max-w-[min(22rem,75vw)] items-center gap-1 rounded-md border px-1.5 py-0.5 align-baseline font-medium text-xs leading-5 transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
            chipClass,
          )}
        >
          {loading && <Loader2Icon className="size-3 shrink-0 animate-spin" aria-hidden="true" />}
          <span className="truncate">{loading ? t("Resolving reference…") : sentLabel}</span>
        </button>
      </PopoverTrigger>
      <PopoverContent side="top" align="start" className="w-80 max-w-[calc(100vw-2rem)]">
        {error ? (
          <div className="flex flex-col gap-2" role="alert">
            <p className="font-medium text-destructive">{t("Could not load the latest reference status.")}</p>
            <p className="text-muted-foreground text-xs">{error}</p>
            <Button type="button" size="sm" variant="outline" onClick={() => refresh()}>
              <RefreshCwIcon data-icon="inline-start" />
              {t("Retry")}
            </Button>
          </div>
        ) : !status ? (
          <div className="flex items-center gap-2 text-muted-foreground text-sm" role="status">
            <Loader2Icon className="size-4 animate-spin" />
            {t("Loading current record status…")}
          </div>
        ) : (
          <>
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <p className="break-words font-medium">
                  {status.sent_display.label ||
                    (status.status === "redacted" ? t("Redacted reference") : t("Unavailable reference"))}
                </p>
                <p className="mt-0.5 text-muted-foreground text-xs">
                  {displaySubtitle(status.sent_display) || t("Sent with this message")}
                </p>
              </div>
              <Badge variant="outline" className="shrink-0">
                {statusLabel(status.status)}
              </Badge>
            </div>
            {(status.updated || status.status === "stale") && status.current && (
              <div className="rounded-md border border-warning/45 bg-warning/10 px-2.5 py-2 text-xs">
                <p className="font-medium">{t("This record changed since it was sent")}</p>
                {status.current.display.label !== status.sent_display.label && (
                  <p className="mt-1 break-words">{status.current.display.label}</p>
                )}
                {status.current.display.description && (
                  <p className="mt-0.5 break-words text-muted-foreground">{status.current.display.description}</p>
                )}
              </div>
            )}
            {status.status === "merged" && status.current && (
              <div className="rounded-md border border-info/45 bg-info/10 px-2.5 py-2 text-xs">
                <p className="font-medium">{t("Merged into")}</p>
                <p className="mt-1 break-words">{status.current.display.label}</p>
                {status.current.display.description && (
                  <p className="mt-0.5 break-words text-muted-foreground">{status.current.display.description}</p>
                )}
              </div>
            )}
            {(status.status === "deleted" || status.status === "redacted" || status.status === "unavailable") && (
              <p className="text-muted-foreground text-xs">
                {status.status === "redacted"
                  ? t("The referenced record was redacted and its original snapshot is hidden.")
                  : status.status === "deleted"
                    ? t("The referenced record was deleted.")
                    : t("The referenced record is no longer available or you do not have access.")}
              </p>
            )}
            {href && (
              <Button asChild size="sm" variant="outline">
                <Link href={href} onClick={() => setOpen(false)}>
                  {t("Open current record")}
                  <ExternalLinkIcon data-icon="inline-end" />
                </Link>
              </Button>
            )}
          </>
        )}
      </PopoverContent>
    </Popover>
  );
}

function LegacyMentionChip({ label, primary }: { label: string; primary: boolean }) {
  return (
    <span
      title={t("Historical reference saved before current-state tracking")}
      className={cn(
        "mx-0.5 inline-flex max-w-[min(22rem,75vw)] items-center rounded-md border px-1.5 py-0.5 align-baseline font-medium text-xs leading-5",
        primary
          ? "border-primary-foreground/35 bg-primary-foreground/15 text-primary-foreground"
          : "border-border bg-muted text-muted-foreground",
      )}
    >
      <span className="truncate">{label}</span>
    </span>
  );
}

export function MentionParts({
  parts,
  fallbackText,
  messageUid,
  tone = "default",
  className,
}: {
  parts?: readonly MessagePart[];
  fallbackText?: string;
  messageUid?: string;
  tone?: "default" | "primary";
  className?: string;
}) {
  const entry = useMentionStatusEntry(messageUid);
  const resolved = React.useMemo(() => {
    if (parts?.length) return parts;
    return partsFromLegacyText(fallbackText ?? "");
  }, [parts, fallbackText]);
  return (
    <span className={cn("whitespace-pre-wrap [overflow-wrap:anywhere]", className)}>
      {resolved.map((part, index) => {
        if (part.type === "text") return <React.Fragment key={`t-${index}`}>{part.text ?? ""}</React.Fragment>;
        if (part.type !== "mention") return null;
        if (part.legacy_untracked || !part.mention_id || !messageUid) {
          return (
            <LegacyMentionChip
              key={`l-${index}`}
              label={part.label || t("Historical reference")}
              primary={tone === "primary"}
            />
          );
        }
        return (
          <StructuredMentionChip
            key={`m-${part.mention_id}-${index}`}
            mentionId={part.mention_id}
            status={entry ? entry.mentions.find((item) => item.mention_id === part.mention_id) : undefined}
            loading={!entry || entry.loading}
            error={entry?.error}
            messageUid={messageUid}
            tone={tone}
          />
        );
      })}
    </span>
  );
}
