import type {
  MentionDisplay,
  MentionDraft,
  MentionDraftDisplay,
  MentionDraftEntry,
  MentionPreview,
  MentionSelection,
  MentionSendPayload,
  MessagePart,
  SourceRef,
} from "@/lib/types";

export const MENTION_DRAFT_SCHEMA_VERSION = 1 as const;
export const MENTION_CONTENT_VERSION = 2 as const;
export const MAX_MENTION_QUERY_CODE_POINTS = 200;
export const MAX_UNIQUE_MENTIONS = 10;

export interface MentionTrigger {
  start: number;
  end: number;
  query: string;
}

export function emptyMentionDraft(): MentionDraft {
  return { schema_version: MENTION_DRAFT_SCHEMA_VERSION, parts: [], mentions: [] };
}

export function newMentionId(): string {
  const random =
    globalThis.crypto?.randomUUID?.().replaceAll("-", "").slice(0, 12) ?? Math.random().toString(36).slice(2, 14);
  return `m${random
    .toLowerCase()
    .replace(/[^a-z0-9]/g, "")
    .padEnd(8, "0")
    .slice(0, 20)}`;
}

export function newClientMessageId(prefix = "msg"): string {
  const random =
    globalThis.crypto?.randomUUID?.().replaceAll("-", "") ??
    `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 14)}`;
  return `${prefix}-${random.toLowerCase()}`.slice(0, 128);
}

export function sourceRefKey(ref: SourceRef): string {
  const kind = typeof ref.entity_kind === "string" ? ref.entity_kind.trim().toLowerCase() : "";
  if (typeof ref.resource_ref_id === "number" && ref.resource_ref_id > 0) {
    return `${kind}:r:${ref.resource_ref_id}`;
  }
  const legacyKind = typeof ref.legacy_kind === "string" ? ref.legacy_kind.trim().toLowerCase() : "";
  const legacyID = typeof ref.legacy_id === "number" && ref.legacy_id > 0 ? ref.legacy_id : 0;
  return `${kind}:l:${legacyKind}:${legacyID}`;
}

function codePointLength(value: string): number {
  return Array.from(value).length;
}

function insideFencedCode(lines: string[]): boolean {
  let open: { char: string; length: number } | null = null;
  for (const line of lines) {
    const match = line.match(/^\s*(`{3,}|~{3,})/);
    if (!match) continue;
    const marker = match[1];
    if (!open) {
      open = { char: marker[0], length: marker.length };
      continue;
    }
    if (marker[0] === open.char && marker.length >= open.length) open = null;
  }
  return open !== null;
}

function insideInlineCode(linePrefix: string): boolean {
  let open = 0;
  for (let i = 0; i < linePrefix.length; i++) {
    if (linePrefix[i] !== "`") continue;
    let run = 1;
    while (linePrefix[i + run] === "`") run++;
    if (open === 0) open = run;
    else if (open === run) open = 0;
    i += run - 1;
  }
  return open !== 0;
}

function insideCode(text: string, index: number): boolean {
  const prefix = text.slice(0, index);
  const lines = prefix.split(/\r?\n/);
  const currentLine = lines.pop() ?? "";
  if (insideFencedCode(lines)) return true;
  if (insideInlineCode(currentLine)) return true;
  return insideFencedCode([...lines, currentLine]);
}

function prefixAllowsMention(text: string, at: number): boolean {
  if (at <= 0) return true;
  const prev = text[at - 1];
  if (prev === "@" || /[\p{L}\p{N}_%+./\\-]/u.test(prev)) return false;
  if (/[\s([{"'“‘（【「『，。！？；：、,;:!?]/u.test(prev)) return true;
  return false;
}

function insideUrl(text: string, at: number): boolean {
  let start = at;
  while (start > 0 && !/\s/.test(text[start - 1])) start--;
  const token = text.slice(start, at);
  return /(?:[a-z][a-z0-9+.-]*:\/\/|www\.)/i.test(token) || /^[^/\s]+@[^/\s]+$/.test(token);
}

/**
 * Locate an active `@` trigger immediately before the caret. Email addresses,
 * URLs, legacy `@[...]` tokens, and inline/fenced code are deliberately ignored.
 */
export function findMentionTrigger(text: string, caret: number): MentionTrigger | null {
  const end = Math.max(0, Math.min(caret, text.length));
  if (end === 0) return null;
  const before = text.slice(0, end);
  const lineStart = Math.max(before.lastIndexOf("\n"), before.lastIndexOf("\r")) + 1;
  const at = before.lastIndexOf("@");
  if (at < lineStart) return null;
  if (!prefixAllowsMention(text, at)) return null;
  if (insideCode(text, at) || insideUrl(text, at)) return null;
  const query = text.slice(at + 1, end);
  if (query.startsWith("[") || query.includes("[") || query.includes("]") || query.includes("@")) return null;
  return { start: at, end, query };
}

/** Compatibility name for callers that still use the pre-v2 helper. */
export const activeMention = findMentionTrigger;

export function mentionQueryTooLong(query: string): boolean {
  return codePointLength(query) > MAX_MENTION_QUERY_CODE_POINTS;
}

function nonEmptyString(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value : undefined;
}

function normalizeSourceRef(value: unknown): SourceRef | null {
  if (!value || typeof value !== "object") return null;
  const raw = value as Record<string, unknown>;
  const entityKind = nonEmptyString(raw.entity_kind)?.trim().toLowerCase();
  if (!entityKind) return null;
  const ref: SourceRef = { entity_kind: entityKind };
  const resourceRefID = typeof raw.resource_ref_id === "number" ? raw.resource_ref_id : Number(raw.resource_ref_id);
  if (Number.isSafeInteger(resourceRefID) && resourceRefID > 0) {
    ref.resource_ref_id = resourceRefID;
  } else {
    const legacyKind = nonEmptyString(raw.legacy_kind)?.trim().toLowerCase();
    const legacyID = typeof raw.legacy_id === "number" ? raw.legacy_id : Number(raw.legacy_id);
    if (!legacyKind && !(Number.isSafeInteger(legacyID) && legacyID > 0)) return null;
    if (legacyKind) ref.legacy_kind = legacyKind;
    if (Number.isSafeInteger(legacyID) && legacyID > 0) ref.legacy_id = legacyID;
  }
  return ref;
}

function normalizeDisplay(value: unknown): MentionDraftDisplay | undefined {
  if (!value || typeof value !== "object") return undefined;
  const raw = value as Record<string, unknown>;
  const kindLabelKey = nonEmptyString(raw.kind_label_key);
  const label = nonEmptyString(raw.label);
  if (!kindLabelKey || !label) return undefined;
  const display: MentionDraftDisplay = { kind_label_key: kindLabelKey, label };
  const typeLabelKey = nonEmptyString(raw.type_label_key);
  const description = nonEmptyString(raw.description);
  if (typeLabelKey) display.type_label_key = typeLabelKey;
  if (description) display.description = description;
  if (raw.facets && typeof raw.facets === "object" && !Array.isArray(raw.facets)) {
    display.facets = { ...(raw.facets as Record<string, unknown>) };
  }
  if (raw.owner_scope && typeof raw.owner_scope === "object" && !Array.isArray(raw.owner_scope)) {
    const owner = raw.owner_scope as Record<string, unknown>;
    const kind = nonEmptyString(owner.kind);
    if (kind) {
      const companyID = typeof owner.company_id === "number" ? owner.company_id : Number(owner.company_id);
      display.owner_scope = {
        kind,
        ...(nonEmptyString(owner.label) ? { label: nonEmptyString(owner.label) } : {}),
        ...(Number.isSafeInteger(companyID) && companyID > 0 ? { company_id: companyID } : {}),
      };
    }
  }
  return display;
}

function normalizeMentionEntry(value: unknown): MentionDraftEntry | null {
  if (!value || typeof value !== "object") return null;
  const raw = value as Record<string, unknown>;
  const mentionID = nonEmptyString(raw.mention_id)?.trim();
  const sourceRef = normalizeSourceRef(raw.source_ref);
  if (!mentionID || !sourceRef) return null;
  const entry: MentionDraftEntry = { mention_id: mentionID, source_ref: sourceRef };
  const selectedHash = nonEmptyString(raw.selected_hash)?.trim();
  if (selectedHash) entry.selected_hash = selectedHash;
  const display = normalizeDisplay(raw.display);
  if (display) entry.display = display;
  return entry;
}

function appendText(parts: MessagePart[], text: string) {
  if (!text) return;
  const previous = parts.at(-1);
  if (previous?.type === "text") previous.text = (previous.text ?? "") + text;
  else parts.push({ type: "text", text });
}

/**
 * Canonicalize local draft state: adjacent text parts merge, empty text drops,
 * orphan mention parts drop, and references are unique by id and source ref.
 */
export function normalizeMentionDraft(input: Partial<MentionDraft> | null | undefined): MentionDraft {
  if (!input) return emptyMentionDraft();
  const mentions: MentionDraftEntry[] = [];
  const byID = new Map<string, MentionDraftEntry>();
  const sourceIDs = new Map<string, string>();
  for (const raw of Array.isArray(input.mentions) ? input.mentions : []) {
    const entry = normalizeMentionEntry(raw);
    if (!entry || byID.has(entry.mention_id)) continue;
    const key = sourceRefKey(entry.source_ref);
    const existingID = sourceIDs.get(key);
    if (existingID && existingID !== entry.mention_id) continue;
    sourceIDs.set(key, entry.mention_id);
    byID.set(entry.mention_id, entry);
    mentions.push(entry);
  }

  const parts: MessagePart[] = [];
  for (const raw of Array.isArray(input.parts) ? input.parts : []) {
    if (!raw || typeof raw !== "object") continue;
    if (raw.type === "text") {
      if (typeof raw.text === "string") appendText(parts, raw.text);
      continue;
    }
    if (raw.type === "mention" && typeof raw.mention_id === "string" && byID.has(raw.mention_id)) {
      const previous = parts.at(-1);
      if (!(previous?.type === "mention" && previous.mention_id === raw.mention_id)) {
        parts.push({ type: "mention", mention_id: raw.mention_id });
      }
    }
  }
  const usedIDs = new Set(parts.filter((part) => part.type === "mention").map((part) => part.mention_id));
  return {
    schema_version: MENTION_DRAFT_SCHEMA_VERSION,
    parts,
    mentions: mentions.filter((entry) => usedIDs.has(entry.mention_id)),
  };
}

export function serializeMentionDraft(draft: MentionDraft): string {
  return JSON.stringify(normalizeMentionDraft(draft));
}

export function parseMentionDraft(value: string | null | undefined): MentionDraft {
  if (!value) return emptyMentionDraft();
  try {
    return normalizeMentionDraft(JSON.parse(value) as Partial<MentionDraft>);
  } catch {
    return emptyMentionDraft();
  }
}

export function draftFromPlainText(text: string): MentionDraft {
  return normalizeMentionDraft({ parts: text ? [{ type: "text", text }] : [], mentions: [] });
}

export function draftFromParts(
  parts: readonly MessagePart[],
  mentions: readonly MentionDraftEntry[] = [],
): MentionDraft {
  return normalizeMentionDraft({
    parts: [...parts].map((part) => ({ ...part })),
    mentions: mentions.map((entry) => ({
      ...entry,
      source_ref: { ...entry.source_ref },
      ...(entry.display ? { display: { ...entry.display } } : {}),
    })),
  });
}

export function draftDisplayFromPreview(preview: MentionPreview): MentionDraftDisplay {
  return {
    ...preview.display,
    facets: { ...(preview.facets ?? {}) },
    ...(preview.owner_scope ? { owner_scope: { ...preview.owner_scope } } : {}),
  };
}

export function mentionEntryForSource(draft: MentionDraft, ref: SourceRef): MentionDraftEntry | undefined {
  const key = sourceRefKey(ref);
  return draft.mentions.find((entry) => sourceRefKey(entry.source_ref) === key);
}

export function canAddMention(draft: MentionDraft, ref: SourceRef): boolean {
  return !!mentionEntryForSource(draft, ref) || draft.mentions.length < MAX_UNIQUE_MENTIONS;
}

/**
 * Add a candidate atomically: a repeated source ref reuses its existing
 * mention_id, while an 11th unique reference is refused.
 */
export function addMentionToParts(
  parts: readonly MessagePart[],
  draft: MentionDraft,
  ref: SourceRef,
  display?: MentionDraftDisplay,
  selectedHash?: string,
): { parts: MessagePart[]; mentions: MentionDraftEntry[]; mentionId: string } | null {
  const existing = mentionEntryForSource(draft, ref);
  if (!existing && draft.mentions.length >= MAX_UNIQUE_MENTIONS) return null;
  const mentionId = existing?.mention_id ?? newMentionId();
  const entries = existing
    ? draft.mentions
    : [
        ...draft.mentions,
        {
          mention_id: mentionId,
          source_ref: ref,
          ...(selectedHash ? { selected_hash: selectedHash } : {}),
          ...(display ? { display } : {}),
        },
      ];
  const nextParts: MessagePart[] = [];
  for (const part of parts) {
    if (part.type === "text") appendText(nextParts, part.text ?? "");
    else if (part.type === "mention" && part.mention_id)
      nextParts.push({ type: "mention", mention_id: part.mention_id });
  }
  nextParts.push({ type: "mention", mention_id: mentionId });
  return { parts: nextParts, mentions: entries, mentionId };
}

export function mentionDraftPlainText(draft: MentionDraft): string {
  const byID = new Map(draft.mentions.map((entry) => [entry.mention_id, entry]));
  return normalizeMentionDraft(draft)
    .parts.map((part) => {
      if (part.type === "text") return part.text ?? "";
      const entry = part.mention_id ? byID.get(part.mention_id) : undefined;
      return entry?.display?.label ?? `@${entry?.mention_id ?? part.mention_id ?? ""}`;
    })
    .join("");
}

export function mentionDraftVisibleLength(draft: MentionDraft): number {
  const byID = new Map(draft.mentions.map((entry) => [entry.mention_id, entry]));
  let total = 0;
  for (const part of normalizeMentionDraft(draft).parts) {
    if (part.type === "text") {
      total += codePointLength(part.text ?? "");
      continue;
    }
    const entry = part.mention_id ? byID.get(part.mention_id) : undefined;
    total += 1 + codePointLength(entry?.display?.label ?? entry?.mention_id ?? "");
  }
  return total;
}

export function mentionDraftHasMentions(draft: MentionDraft): boolean {
  return normalizeMentionDraft(draft).parts.some((part) => part.type === "mention");
}

export function mentionDraftHasContent(draft: MentionDraft): boolean {
  const normalized = normalizeMentionDraft(draft);
  return normalized.parts.some((part) => part.type === "mention" || (part.type === "text" && !!part.text?.trim()));
}

export function mentionDraftBtwCommand(draft: MentionDraft): string | null {
  const normalized = normalizeMentionDraft(draft);
  if (normalized.parts.some((part) => part.type === "mention")) return null;
  const text = normalized.parts.map((part) => part.text ?? "").join("");
  return /^\/btw(?:\s|$)/.test(text.trim()) ? text : null;
}

export function buildMentionPayload(draft: MentionDraft, clientMessageId: string): MentionSendPayload {
  const normalized = normalizeMentionDraft(draft);
  const entries = new Map(normalized.mentions.map((entry) => [entry.mention_id, entry]));
  const parts: MessagePart[] = [];
  const usedIDs = new Set<string>();
  for (const part of normalized.parts) {
    if (part.type === "text") {
      appendText(parts, part.text ?? "");
      continue;
    }
    if (part.type !== "mention" || !part.mention_id || !entries.has(part.mention_id)) {
      continue;
    }
    usedIDs.add(part.mention_id);
    parts.push({ type: "mention", mention_id: part.mention_id });
  }

  const mentions: MentionSelection[] = [];
  for (const entry of [...entries.values()]
    .filter((item) => usedIDs.has(item.mention_id))
    .sort((a, b) => a.mention_id.localeCompare(b.mention_id))) {
    const selection: MentionSelection = { mention_id: entry.mention_id, source_ref: { ...entry.source_ref } };
    if (entry.selected_hash) selection.selected_hash = entry.selected_hash;
    mentions.push(selection);
  }
  return {
    content_version: MENTION_CONTENT_VERSION,
    client_message_id: clientMessageId,
    parts,
    mentions,
  };
}

export function invalidMentionIdsFromError(error: unknown): string[] {
  const details =
    error && typeof error === "object" && "details" in error ? (error as { details?: unknown }).details : undefined;
  const ids: string[] = [];
  const visit = (value: unknown) => {
    if (!value) return;
    if (Array.isArray(value)) {
      for (const item of value) visit(item);
      return;
    }
    if (typeof value === "string") return;
    if (typeof value === "object") {
      const record = value as Record<string, unknown>;
      const id = typeof record.mention_id === "string" ? record.mention_id : "";
      if (id && !ids.includes(id)) ids.push(id);
    }
  };
  visit(details);
  return ids;
}

export function displayLabel(
  display: MentionDisplay | MentionDraftDisplay | undefined,
  fallback = "reference",
): string {
  return nonEmptyString(display?.label) ?? fallback;
}
