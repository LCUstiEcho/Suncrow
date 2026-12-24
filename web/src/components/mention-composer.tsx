"use client";

import * as React from "react";

import { LexicalComposer } from "@lexical/react/LexicalComposer";
import { useLexicalComposerContext } from "@lexical/react/LexicalComposerContext";
import { ContentEditable } from "@lexical/react/LexicalContentEditable";
import { LexicalErrorBoundary } from "@lexical/react/LexicalErrorBoundary";
import { HistoryPlugin } from "@lexical/react/LexicalHistoryPlugin";
import { PlainTextPlugin } from "@lexical/react/LexicalPlainTextPlugin";
import {
  $createNodeSelection,
  $createParagraphNode,
  $createTextNode,
  $getNodeByKey,
  $getRoot,
  $getSelection,
  $isElementNode,
  $isLineBreakNode,
  $isNodeSelection,
  $isParagraphNode,
  $isRangeSelection,
  $isTabNode,
  $isTextNode,
  $nodesOfType,
  $setSelection,
  COMMAND_PRIORITY_HIGH,
  KEY_BACKSPACE_COMMAND,
  KEY_DELETE_COMMAND,
  type LexicalNode,
} from "lexical";
import {
  AtSignIcon,
  Building2Icon,
  CheckIcon,
  LayersIcon,
  Loader2Icon,
  SearchIcon,
  ShieldAlertIcon,
  XIcon,
} from "lucide-react";

import { MentionEditorContext } from "@/components/mention-editor-context";
import { $createMentionNode, $isMentionNode, $removeMentionNodeByKey, MentionNode } from "@/components/mention-node";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import {
  displayLabel,
  draftDisplayFromPreview,
  findMentionTrigger,
  MAX_MENTION_QUERY_CODE_POINTS,
  MAX_UNIQUE_MENTIONS,
  type MentionTrigger,
  mentionEntryForSource,
  mentionQueryTooLong,
  newMentionId,
  normalizeMentionDraft,
  serializeMentionDraft,
  sourceRefKey,
} from "@/lib/chat-mentions";
import type {
  MentionCatalog,
  MentionDraft,
  MentionDraftEntry,
  MentionFilterDescriptor,
  MentionPreview,
  MessagePart,
} from "@/lib/types";
import { cn } from "@/lib/utils";

const FALLBACK_CATALOG: MentionCatalog = {
  schema_version: 2,
  kinds: [
    {
      entity_kind: "asset",
      label_key: "mention.kind.asset",
      icon_key: "layers",
      allowed_contexts: [],
      filters: [],
    },
    {
      entity_kind: "finding",
      label_key: "mention.kind.finding",
      icon_key: "shield-alert",
      allowed_contexts: [],
      filters: [],
    },
    {
      entity_kind: "company",
      label_key: "mention.kind.company",
      icon_key: "building-2",
      allowed_contexts: [],
      filters: [],
    },
  ],
};

const ANY_FILTER_VALUE = "__any__";

type TriggerContext = MentionTrigger & {
  nodeKey: string;
  startOffset: number;
  endOffset: number;
  key: string;
};

type SearchResultState = {
  key: string;
  items: MentionPreview[];
  has_more: boolean;
  limit: number;
  loading: boolean;
  loadingMore: boolean;
  error?: string;
};

function appendText(parts: MessagePart[], text: string) {
  if (!text) return;
  const last = parts.at(-1);
  if (last?.type === "text") last.text = (last.text ?? "") + text;
  else parts.push({ type: "text", text });
}

function walkInlineNode(
  node: LexicalNode,
  parts: MessagePart[],
  entries: MentionDraftEntry[],
  byID: Map<string, MentionDraftEntry>,
) {
  if ($isMentionNode(node)) {
    const entry = node.toDraftEntry();
    const existing = byID.get(entry.mention_id);
    if (!existing) {
      byID.set(entry.mention_id, entry);
      entries.push(entry);
    } else if (!existing.display && entry.display) {
      existing.display = entry.display;
    }
    parts.push({ type: "mention", mention_id: entry.mention_id });
    return;
  }
  if ($isTextNode(node)) {
    appendText(parts, node.getTextContent());
    return;
  }
  if ($isLineBreakNode(node)) {
    appendText(parts, "\n");
    return;
  }
  if ($isTabNode(node)) {
    appendText(parts, "\t");
    return;
  }
  if ($isElementNode(node)) {
    for (const child of node.getChildren()) walkInlineNode(child, parts, entries, byID);
  }
}

function $readDraftFromEditor(): MentionDraft {
  const parts: MessagePart[] = [];
  const entries: MentionDraftEntry[] = [];
  const byID = new Map<string, MentionDraftEntry>();
  const root = $getRoot();
  const blocks = root.getChildren();
  blocks.forEach((block, index) => {
    if (index > 0) appendText(parts, "\n");
    if ($isParagraphNode(block)) {
      for (const child of block.getChildren()) walkInlineNode(child, parts, entries, byID);
    } else {
      walkInlineNode(block, parts, entries, byID);
    }
  });
  return normalizeMentionDraft({ parts, mentions: entries });
}

function $buildTextBeforeSelection(): { text: string; anchorStart: number; offset: number } | null {
  const selection = $getSelection();
  if (!$isRangeSelection(selection) || !selection.isCollapsed()) return null;
  const anchor = selection.anchor;
  if (anchor.type !== "text") return null;
  const anchorNode = anchor.getNode();
  if (!$isTextNode(anchorNode)) return null;
  const root = $getRoot();
  let text = "";
  let anchorStart = -1;
  let stopped = false;
  const walk = (node: LexicalNode): boolean => {
    if (node.getKey() === anchorNode.getKey()) {
      anchorStart = text.length;
      text += node.getTextContent().slice(0, anchor.offset);
      return true;
    }
    if ($isMentionNode(node)) {
      text += "\uFFFC";
      return false;
    }
    if ($isTextNode(node)) {
      text += node.getTextContent();
      return false;
    }
    if ($isLineBreakNode(node)) {
      text += "\n";
      return false;
    }
    if ($isTabNode(node)) {
      text += "\t";
      return false;
    }
    if ($isElementNode(node)) {
      for (const child of node.getChildren()) {
        if (walk(child)) return true;
      }
    }
    return false;
  };
  const blocks = root.getChildren();
  for (let index = 0; index < blocks.length && !stopped; index++) {
    if (index > 0) text += "\n";
    const block = blocks[index];
    if ($isParagraphNode(block)) {
      for (const child of block.getChildren()) {
        if (walk(child)) {
          stopped = true;
          break;
        }
      }
    } else {
      stopped = walk(block);
    }
  }
  if (!stopped || anchorStart < 0) return null;
  return { text, anchorStart, offset: anchor.offset };
}

function $readTriggerContext(): TriggerContext | null {
  const prefix = $buildTextBeforeSelection();
  if (!prefix) return null;
  const trigger = findMentionTrigger(prefix.text, prefix.text.length);
  if (!trigger || trigger.start < prefix.anchorStart) return null;
  const nodeKey = $getNearestSelectionTextKey();
  if (!nodeKey) return null;
  const node = $getNodeByKey(nodeKey);
  if (!$isTextNode(node)) return null;
  const startOffset = trigger.start - prefix.anchorStart;
  const endOffset = prefix.offset;
  if (node.getTextContent().slice(startOffset, endOffset) !== `@${trigger.query}`) return null;
  return {
    ...trigger,
    nodeKey,
    startOffset,
    endOffset,
    key: `${nodeKey}:${startOffset}:${endOffset}:${trigger.query}`,
  };
}

function $getNearestSelectionTextKey(): string | null {
  const selection = $getSelection();
  if (!$isRangeSelection(selection) || !selection.isCollapsed() || selection.anchor.type !== "text") return null;
  return selection.anchor.getNode().getKey();
}

function $setEditorContentFromDraft(draft: MentionDraft) {
  const normalized = normalizeMentionDraft(draft);
  const root = $getRoot();
  root.clear();
  let paragraph = $createParagraphNode();
  root.append(paragraph);
  const entries = new Map(normalized.mentions.map((entry) => [entry.mention_id, entry]));
  const appendLineBreak = () => {
    paragraph = $createParagraphNode();
    root.append(paragraph);
  };
  for (const part of normalized.parts) {
    if (part.type === "text") {
      const segments = (part.text ?? "").split("\n");
      segments.forEach((segment, index) => {
        if (index > 0) appendLineBreak();
        if (segment) paragraph.append($createTextNode(segment));
      });
      continue;
    }
    if (part.type === "mention" && part.mention_id) {
      const entry = entries.get(part.mention_id);
      if (entry) paragraph.append($createMentionNode(entry));
    }
  }
}

function $insertMentionAtTrigger(context: TriggerContext, entry: MentionDraftEntry) {
  const node = $getNodeByKey(context.nodeKey);
  if (!$isTextNode(node)) return false;
  const original = node.getTextContent();
  if (original.slice(context.startOffset, context.endOffset) !== `@${context.query}`) return false;
  const before = original.slice(0, context.startOffset);
  const after = original.slice(context.endOffset);
  const trailing = after && /^\s/.test(after) ? "" : " ";
  const beforeNode = before ? $createTextNode(before) : null;
  const mentionNode = $createMentionNode(entry);
  const afterNode = $createTextNode(`${trailing}${after}`);
  if (beforeNode) {
    node.replace(beforeNode);
    beforeNode.insertAfter(mentionNode);
  } else {
    node.replace(mentionNode);
  }
  mentionNode.insertAfter(afterNode);
  if (trailing) afterNode.select(1, 1);
  else afterNode.select(0, 0);
  return true;
}

function $removeAdjacentMention(backward: boolean): boolean {
  const selection = $getSelection();
  if ($isNodeSelection(selection)) {
    const mentions = selection.getNodes().filter($isMentionNode);
    if (mentions.length) {
      for (const node of mentions) node.remove();
      return true;
    }
  }
  if (!$isRangeSelection(selection) || !selection.isCollapsed() || selection.anchor.type !== "text") return false;
  const node = selection.anchor.getNode();
  if (!$isTextNode(node)) return false;
  if (backward && selection.anchor.offset === 0) {
    const previous = node.getPreviousSibling();
    if ($isMentionNode(previous)) {
      previous.remove();
      return true;
    }
  }
  if (!backward && selection.anchor.offset === node.getTextContentSize()) {
    const next = node.getNextSibling();
    if ($isMentionNode(next)) {
      next.remove();
      return true;
    }
  }
  return false;
}

function kindIcon(iconKey: string) {
  if (iconKey === "shield-alert") return ShieldAlertIcon;
  if (iconKey === "building-2") return Building2Icon;
  if (iconKey === "layers") return LayersIcon;
  return AtSignIcon;
}

function badgeLabel(code: string): string {
  if (code === "stale") return t("Stale");
  if (code === "retired" || code === "deleted") return t("Deleted");
  if (code === "merged") return t("Merged");
  return code.replaceAll("_", " ");
}

export type MentionComposerProps = {
  value: MentionDraft;
  onChange: (draft: MentionDraft) => void;
  placeholder?: string;
  disabled?: boolean;
  inputGroup?: boolean;
  className?: string;
  "aria-label"?: string;
  "aria-invalid"?: boolean;
  invalidMentionIds?: readonly string[];
  focusMentionId?: string | null;
  onKeyDown?: (event: React.KeyboardEvent<HTMLDivElement>) => void;
  autoFocus?: boolean;
};

function ComposerEditor({
  value,
  onChange,
  placeholder,
  disabled,
  inputGroup,
  className,
  ariaLabel,
  ariaInvalid,
  invalidMentionIds,
  focusMentionId,
  onKeyDown,
  autoFocus,
}: {
  value: MentionDraft;
  onChange: (draft: MentionDraft) => void;
  placeholder: string;
  disabled: boolean;
  inputGroup: boolean;
  className?: string;
  ariaLabel: string;
  ariaInvalid?: boolean;
  invalidMentionIds: readonly string[];
  focusMentionId?: string | null;
  onKeyDown?: (event: React.KeyboardEvent<HTMLDivElement>) => void;
  autoFocus?: boolean;
}) {
  const [editor] = useLexicalComposerContext();
  const anchorRef = React.useRef<HTMLDivElement>(null);
  const composingRef = React.useRef(false);
  const latestDraftRef = React.useRef(normalizeMentionDraft(value));
  const lastSerializedRef = React.useRef(serializeMentionDraft(value));
  const triggerContextRef = React.useRef<TriggerContext | null>(null);
  const abortRef = React.useRef<AbortController | null>(null);
  const sequenceRef = React.useRef(0);
  const [composing, setComposing] = React.useState(false);
  const [activeTrigger, setActiveTrigger] = React.useState<{ key: string; query: string } | null>(null);
  const [dismissedKey, setDismissedKey] = React.useState<string | null>(null);
  const [blockedByLimit, setBlockedByLimit] = React.useState(false);
  const [catalog, setCatalog] = React.useState<MentionCatalog>(FALLBACK_CATALOG);
  const [catalogError, setCatalogError] = React.useState<string | null>(null);
  const [selectedKinds, setSelectedKinds] = React.useState<string[]>([]);
  const [filterValues, setFilterValues] = React.useState<Record<string, string>>({});
  const [result, setResult] = React.useState<SearchResultState | null>(null);
  const [activeIndex, setActiveIndex] = React.useState(0);
  const [retryNonce, setRetryNonce] = React.useState(0);
  const listId = React.useId();
  const statusId = React.useId();

  const invalidIdsKey = invalidMentionIds.join("|");
  const invalidIds = React.useMemo(() => new Set(invalidIdsKey ? invalidIdsKey.split("|") : []), [invalidIdsKey]);

  React.useEffect(() => {
    if (!autoFocus) return;
    editor.focus();
  }, [autoFocus, editor]);

  React.useEffect(() => {
    let live = true;
    api
      .mentionCatalog()
      .then((next) => {
        if (!live) return;
        if (Array.isArray(next?.kinds) && next.kinds.length) setCatalog(next);
        setCatalogError(null);
      })
      .catch((error: unknown) => {
        if (!live) return;
        setCatalogError(error instanceof Error ? error.message : t("Could not load reference filters."));
      });
    return () => {
      live = false;
    };
  }, []);

  const emitFromEditor = React.useCallback(() => {
    const state = editor.getEditorState();
    state.read(() => {
      const draft = $readDraftFromEditor();
      latestDraftRef.current = draft;
      const serialized = serializeMentionDraft(draft);
      if (serialized !== lastSerializedRef.current && !composingRef.current && !editor.isComposing()) {
        lastSerializedRef.current = serialized;
        onChange(draft);
      }
      const context = disabled ? null : $readTriggerContext();
      triggerContextRef.current = context;
      if (context) {
        setActiveTrigger((current) =>
          current?.key === context.key ? current : { key: context.key, query: context.query },
        );
      } else {
        setActiveTrigger(null);
        setDismissedKey(null);
        setBlockedByLimit(false);
      }
    });
  }, [disabled, editor, onChange]);

  React.useEffect(() => {
    const unregister = editor.registerUpdateListener(() => {
      if (composingRef.current || editor.isComposing()) {
        setActiveTrigger(null);
        return;
      }
      emitFromEditor();
    });
    emitFromEditor();
    return unregister;
  }, [editor, emitFromEditor]);

  React.useEffect(() => {
    const unregister = editor.registerCommand(
      KEY_BACKSPACE_COMMAND,
      (event: KeyboardEvent) => {
        if (composingRef.current || event.isComposing) return false;
        return $removeAdjacentMention(true);
      },
      COMMAND_PRIORITY_HIGH,
    );
    return unregister;
  }, [editor]);

  React.useEffect(() => {
    const unregister = editor.registerCommand(
      KEY_DELETE_COMMAND,
      (event: KeyboardEvent) => {
        if (composingRef.current || event.isComposing) return false;
        return $removeAdjacentMention(false);
      },
      COMMAND_PRIORITY_HIGH,
    );
    return unregister;
  }, [editor]);

  React.useEffect(() => {
    const normalized = normalizeMentionDraft(value);
    const serialized = serializeMentionDraft(normalized);
    latestDraftRef.current = normalized;
    if (serialized === lastSerializedRef.current) return;
    lastSerializedRef.current = serialized;
    editor.update(() => {
      $setEditorContentFromDraft(normalized);
    });
  }, [editor, value]);

  React.useEffect(() => {
    editor.setEditable(!disabled);
    if (disabled) setActiveTrigger(null);
  }, [disabled, editor]);

  React.useEffect(() => {
    const targetIDs = focusMentionId ? [focusMentionId] : invalidIdsKey ? invalidIdsKey.split("|") : [];
    if (!targetIDs.length || disabled) return;
    let targetKey: string | null = null;
    editor.getEditorState().read(() => {
      for (const node of $nodesOfType(MentionNode)) {
        if (targetIDs.includes(node.getMentionId())) {
          targetKey = node.getKey();
          break;
        }
      }
    });
    if (!targetKey) return;
    const key = targetKey;
    requestAnimationFrame(() => {
      const element = editor.getElementByKey(key);
      element?.scrollIntoView({ block: "nearest", inline: "nearest" });
      editor.focus();
      editor.update(() => {
        const node = $getNodeByKey(key);
        if (!$isMentionNode(node)) return;
        const selection = $createNodeSelection();
        selection.add(key);
        $setSelection(selection);
      });
    });
  }, [disabled, editor, focusMentionId, invalidIdsKey]);

  React.useEffect(() => {
    return () => abortRef.current?.abort();
  }, []);

  const remove = React.useCallback(
    (nodeKey: string) => {
      if (!disabled) $removeMentionNodeByKey(editor, nodeKey);
    },
    [disabled, editor],
  );
  const editorContext = React.useMemo(() => ({ invalidIds, disabled, remove }), [disabled, invalidIds, remove]);

  const queryTooLong = activeTrigger ? mentionQueryTooLong(activeTrigger.query) : false;
  const open = !!activeTrigger && !composing && !disabled && dismissedKey !== activeTrigger.key;
  const singleKind =
    selectedKinds.length === 1 ? catalog.kinds.find((kind) => kind.entity_kind === selectedKinds[0]) : undefined;
  const activeFilters: MentionFilterDescriptor[] = React.useMemo(() => singleKind?.filters ?? [], [singleKind]);
  const effectiveFilters = React.useMemo(() => {
    const values: Record<string, string> = {};
    for (const descriptor of activeFilters) {
      const value = filterValues[descriptor.key];
      if (value) values[descriptor.key] = value;
    }
    return values;
  }, [activeFilters, filterValues]);
  const searchKey =
    open && activeTrigger && !queryTooLong
      ? JSON.stringify({
          trigger: activeTrigger.key,
          query: activeTrigger.query,
          kinds: selectedKinds,
          filters: effectiveFilters,
        })
      : "";
  const currentResult = result?.key === searchKey ? result : null;
  const items = currentResult?.items ?? [];
  const loading = !!searchKey && (!currentResult || currentResult.loading);
  const loadingMore = currentResult?.loadingMore ?? false;
  const duplicateCount = latestDraftRef.current.mentions.length;
  const atLimit = duplicateCount >= MAX_UNIQUE_MENTIONS;

  // biome-ignore lint/correctness/useExhaustiveDependencies: retryNonce explicitly retriggers the search.
  React.useEffect(() => {
    abortRef.current?.abort();
    if (!open || !activeTrigger || !searchKey || queryTooLong) return;
    const controller = new AbortController();
    abortRef.current = controller;
    const sequence = ++sequenceRef.current;
    const key = searchKey;
    const params = {
      q: activeTrigger.query,
      kinds: selectedKinds.length ? selectedKinds : undefined,
      ...effectiveFilters,
      limit: 20,
    };
    setResult({
      key,
      items: [],
      has_more: false,
      limit: 20,
      loading: true,
      loadingMore: false,
    });
    setActiveIndex(0);
    const timer = setTimeout(() => {
      api.searchMentions(params, controller.signal).then(
        (page) => {
          if (controller.signal.aborted || sequence !== sequenceRef.current) return;
          setResult({
            key,
            items: Array.isArray(page.items) ? page.items : [],
            has_more: !!page.has_more,
            limit: 20,
            loading: false,
            loadingMore: false,
          });
        },
        (error: unknown) => {
          if (controller.signal.aborted || sequence !== sequenceRef.current) return;
          setResult({
            key,
            items: [],
            has_more: false,
            limit: 20,
            loading: false,
            loadingMore: false,
            error: error instanceof Error ? error.message : t("Search failed"),
          });
        },
      );
    }, 200);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [activeTrigger, effectiveFilters, open, queryTooLong, retryNonce, searchKey, selectedKinds]);

  const loadMore = React.useCallback(() => {
    if (!activeTrigger || !searchKey || loadingMore || !currentResult?.has_more || currentResult.limit >= 50) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    const sequence = ++sequenceRef.current;
    const key = searchKey;
    setResult((current) => (current?.key === key ? { ...current, loadingMore: true } : current));
    api
      .searchMentions(
        {
          q: activeTrigger.query,
          kinds: selectedKinds.length ? selectedKinds : undefined,
          ...effectiveFilters,
          limit: 50,
        },
        controller.signal,
      )
      .then(
        (page) => {
          if (controller.signal.aborted || sequence !== sequenceRef.current) return;
          setResult({
            key,
            items: Array.isArray(page.items) ? page.items : [],
            has_more: !!page.has_more,
            limit: 50,
            loading: false,
            loadingMore: false,
          });
          setActiveIndex((index) => Math.min(index, Math.max(0, (page.items?.length ?? 1) - 1)));
        },
        (error: unknown) => {
          if (controller.signal.aborted || sequence !== sequenceRef.current) return;
          setResult((current) =>
            current?.key === key
              ? {
                  ...current,
                  loadingMore: false,
                  error: error instanceof Error ? error.message : t("Search failed"),
                }
              : current,
          );
        },
      );
  }, [
    activeTrigger,
    effectiveFilters,
    loadingMore,
    currentResult?.has_more,
    currentResult?.limit,
    searchKey,
    selectedKinds,
  ]);

  const choose = React.useCallback(
    (item: MentionPreview) => {
      const context = triggerContextRef.current;
      if (!context) return;
      const draft = latestDraftRef.current;
      const existing = mentionEntryForSource(draft, item.source_ref);
      if (!existing && draft.mentions.length >= MAX_UNIQUE_MENTIONS) {
        setBlockedByLimit(true);
        return;
      }
      const entry: MentionDraftEntry = existing
        ? {
            ...existing,
            display: existing.display ?? draftDisplayFromPreview(item),
            selected_hash: existing.selected_hash ?? item.preview_hash,
          }
        : {
            mention_id: newMentionId(),
            source_ref: { ...item.source_ref },
            selected_hash: item.preview_hash,
            display: draftDisplayFromPreview(item),
          };
      editor.update(() => {
        $insertMentionAtTrigger(context, entry);
      });
      setBlockedByLimit(false);
      setDismissedKey(context.key);
      editor.focus();
    },
    [editor],
  );

  const handleKeyDownCapture = React.useCallback(
    (event: React.KeyboardEvent<HTMLDivElement>) => {
      if (composingRef.current || event.nativeEvent.isComposing || event.keyCode === 229) return;
      if (open && activeTrigger && !event.altKey && !event.ctrlKey && !event.metaKey) {
        if (event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          setDismissedKey(activeTrigger.key);
          return;
        }
        if (event.key === "ArrowDown" || event.key === "ArrowUp") {
          if (items.length) {
            event.preventDefault();
            event.stopPropagation();
            setActiveIndex((index) =>
              event.key === "ArrowDown" ? (index + 1) % items.length : (index - 1 + items.length) % items.length,
            );
            return;
          }
        }
        if ((event.key === "Enter" || event.key === "Tab") && !event.shiftKey) {
          if (items.length) {
            event.preventDefault();
            event.stopPropagation();
            choose(items[Math.min(activeIndex, items.length - 1)]);
            return;
          }
          if (event.key === "Enter") {
            event.preventDefault();
            event.stopPropagation();
            if (!loading) setDismissedKey(activeTrigger.key);
            return;
          }
          if (!loading) setDismissedKey(activeTrigger.key);
        }
      }
      onKeyDown?.(event);
      if (event.defaultPrevented) event.stopPropagation();
    },
    [activeIndex, activeTrigger, choose, items, loading, onKeyDown, open],
  );

  const activeOptionId = open && items.length ? `${listId}-${Math.min(activeIndex, items.length - 1)}` : undefined;
  const statusText = blockedByLimit
    ? t("You can reference up to 10 distinct records.")
    : queryTooLong
      ? t("Search text is too long. Maximum {count} characters.", { count: MAX_MENTION_QUERY_CODE_POINTS })
      : loading
        ? t("Searching…")
        : currentResult?.error
          ? t("Search failed: {error}. Please retype and try again.", { error: currentResult.error })
          : items.length
            ? t("{count} reference candidates", { count: items.length })
            : open
              ? t("No matching records; try a different name, address, or ID")
              : "";

  return (
    <MentionEditorContext.Provider value={editorContext}>
      <Popover
        open={open}
        onOpenChange={(next) => {
          if (!next && activeTrigger) setDismissedKey(activeTrigger.key);
        }}
      >
        <PopoverAnchor asChild>
          <div
            ref={anchorRef}
            className={cn("relative min-w-0", inputGroup ? "flex min-h-9 flex-1 self-stretch" : "flex-1")}
            onKeyDownCapture={handleKeyDownCapture}
            onCompositionStartCapture={() => {
              composingRef.current = true;
              setComposing(true);
              setActiveTrigger(null);
            }}
            onCompositionEndCapture={() => {
              composingRef.current = false;
              setComposing(false);
              setTimeout(emitFromEditor, 0);
            }}
          >
            <PlainTextPlugin
              contentEditable={
                <ContentEditable
                  data-slot={inputGroup ? "input-group-control" : undefined}
                  aria-label={ariaLabel}
                  aria-invalid={ariaInvalid ?? undefined}
                  aria-autocomplete="list"
                  aria-expanded={open}
                  aria-controls={open ? listId : undefined}
                  aria-activedescendant={activeOptionId}
                  aria-describedby={statusId}
                  role="combobox"
                  className={cn(
                    "w-full overflow-y-auto whitespace-pre-wrap break-words text-sm outline-none [overflow-wrap:anywhere]",
                    inputGroup
                      ? "min-h-9 max-h-40 flex-1 border-0 bg-transparent px-2.5 py-2 shadow-none focus-visible:outline-none"
                      : "max-h-40 min-h-10 px-2 py-2",
                    disabled && "cursor-not-allowed opacity-60",
                    className,
                  )}
                />
              }
              placeholder={
                <div
                  className={cn(
                    "pointer-events-none absolute top-2 max-w-[calc(100%-1rem)] truncate text-muted-foreground text-sm",
                    inputGroup ? "left-2.5 max-w-[calc(100%-1.25rem)]" : "left-2",
                  )}
                >
                  {placeholder}
                </div>
              }
              ErrorBoundary={LexicalErrorBoundary}
            />
            <HistoryPlugin />
            <span id={statusId} role="status" aria-live="polite" className="sr-only">
              {statusText}
            </span>
          </div>
        </PopoverAnchor>
        <PopoverContent
          side="top"
          align="start"
          className="w-[min(34rem,calc(100vw-2rem))] gap-2 rounded-xl p-2 shadow-xl"
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
          onInteractOutside={(event) => {
            const target = event.target;
            if (
              target instanceof Node &&
              (anchorRef.current?.contains(target) ||
                (target instanceof Element && target.closest('[data-slot="select-content"]')))
            ) {
              event.preventDefault();
            }
          }}
          aria-label={t("Choose a reference record")}
        >
          <div className="flex flex-wrap items-center gap-1.5 px-1 pt-0.5">
            {catalog.kinds.map((kind) => {
              const Icon = kindIcon(kind.icon_key);
              const selected = selectedKinds.includes(kind.entity_kind);
              return (
                <button
                  key={kind.entity_kind}
                  type="button"
                  aria-pressed={selected}
                  className={cn(
                    "inline-flex h-7 items-center gap-1.5 rounded-md border px-2 text-xs transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
                    selected
                      ? "border-primary/50 bg-primary/10 text-foreground"
                      : "border-border/80 bg-background/40 text-muted-foreground hover:border-foreground/20 hover:bg-muted/50 hover:text-foreground",
                  )}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => {
                    setSelectedKinds((current) =>
                      current.includes(kind.entity_kind)
                        ? current.filter((item) => item !== kind.entity_kind)
                        : [...current, kind.entity_kind],
                    );
                    setFilterValues({});
                    setActiveIndex(0);
                  }}
                >
                  <Icon className={cn("size-3.5", selected && "text-primary")} aria-hidden="true" />
                  {t(kind.label_key)}
                  {selected && <CheckIcon className="size-3.5 text-primary" aria-hidden="true" />}
                </button>
              );
            })}
            {selectedKinds.length > 0 && (
              <button
                type="button"
                className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-muted-foreground text-xs transition-colors hover:bg-muted/50 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => {
                  setSelectedKinds([]);
                  setFilterValues({});
                }}
              >
                <XIcon className="size-3" aria-hidden="true" />
                {t("All kinds")}
              </button>
            )}
          </div>
          {activeFilters.length > 0 && (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-1">
              {activeFilters.map((filter) => {
                const options = filter.options ?? [];
                const rawValue = filterValues[filter.key] ?? "";
                const selectedValue = options.some((option) => option.value === rawValue) ? rawValue : "";
                return (
                  <div key={filter.key} className="inline-flex items-center gap-1.5 text-muted-foreground text-xs">
                    <span className="whitespace-nowrap">{t(filter.label_key)}</span>
                    <Select
                      value={selectedValue || ANY_FILTER_VALUE}
                      onValueChange={(next) => {
                        const value = next === ANY_FILTER_VALUE ? "" : next;
                        setFilterValues((current) => ({ ...current, [filter.key]: value }));
                        setActiveIndex(0);
                      }}
                    >
                      <SelectTrigger
                        size="sm"
                        aria-label={t(filter.label_key)}
                        className="min-w-[5rem] gap-1 border-input/80 bg-background/50 px-2 pr-1.5 text-foreground text-xs dark:bg-input/20 dark:hover:bg-input/40"
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent
                        position="popper"
                        align="start"
                        sideOffset={4}
                        collisionPadding={8}
                        className="min-w-[max(7.5rem,var(--radix-select-trigger-width))] p-1"
                        onCloseAutoFocus={(event) => {
                          event.preventDefault();
                          if (editor.isEditable()) editor.focus();
                        }}
                      >
                        <SelectItem value={ANY_FILTER_VALUE} className="min-h-7 py-1 pl-2 text-xs">
                          {t("Any")}
                        </SelectItem>
                        {options.map((option) => (
                          <SelectItem key={option.value} value={option.value} className="min-h-7 py-1 pl-2 text-xs">
                            {t(option.label_key)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                );
              })}
            </div>
          )}
          {atLimit && (
            <p className="rounded-md border border-warning/40 bg-warning/10 px-2 py-1.5 text-warning text-xs">
              {t("You have reached the 10-reference limit. You can still reuse an existing reference.")}
            </p>
          )}
          <div className="flex items-center justify-between gap-2 px-1 py-0.5 text-muted-foreground text-xs">
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <SearchIcon className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">
                {selectedKinds.length
                  ? t("Searching {kinds}", {
                      kinds: selectedKinds
                        .map((kind) => catalog.kinds.find((item) => item.entity_kind === kind)?.entity_kind ?? kind)
                        .join(", "),
                    })
                  : t("Search all reference kinds")}
                {activeTrigger?.query ? ` · ${activeTrigger.query}` : ""}
              </span>
            </span>
            <span className="hidden shrink-0 sm:inline">{t("↑↓ Select · Enter Confirm · Esc Close")}</span>
          </div>
          <div id={listId} role="listbox" aria-label={t("Reference candidates")} className="max-h-80 overflow-y-auto">
            {catalogError && (
              <p className="px-2 py-1 text-muted-foreground text-xs">
                {t("Reference filters could not be loaded; search still works.")}
              </p>
            )}
            {queryTooLong && (
              <div role="alert" className="p-3 text-destructive text-sm">
                {t("Search text is too long. Maximum {count} characters.", {
                  count: MAX_MENTION_QUERY_CODE_POINTS,
                })}
              </div>
            )}
            {!queryTooLong && loading && (
              <div role="status" className="flex items-center gap-2 p-3 text-muted-foreground text-sm">
                <Loader2Icon className="size-4 animate-spin" aria-hidden="true" />
                {t("Searching…")}
              </div>
            )}
            {!queryTooLong && !loading && currentResult?.error && (
              <div role="alert" className="flex items-center justify-between gap-2 p-3 text-destructive text-sm">
                <span>{t("Search failed: {error}. Please retype and try again.", { error: currentResult.error })}</span>
                <Button type="button" size="sm" variant="outline" onClick={() => setRetryNonce((value) => value + 1)}>
                  {t("Retry")}
                </Button>
              </div>
            )}
            {!queryTooLong && !loading && !currentResult?.error && items.length === 0 && (
              <div role="status" className="p-3 text-muted-foreground text-sm">
                {t("No matching records; try a different name, address, or ID")}
              </div>
            )}
            {!queryTooLong &&
              items.map((item, index) => {
                const kind = catalog.kinds.find((entry) => entry.entity_kind === item.source_ref.entity_kind) ?? {
                  entity_kind: item.source_ref.entity_kind,
                  label_key: item.display.kind_label_key,
                  icon_key: "",
                  allowed_contexts: [],
                  filters: [],
                };
                const Icon = kindIcon(kind.icon_key);
                const selected = activeIndex === index;
                const duplicate = !!mentionEntryForSource(latestDraftRef.current, item.source_ref);
                const disabledByLimit = atLimit && !duplicate;
                return (
                  <button
                    key={`${sourceRefKey(item.source_ref)}:${item.preview_hash}`}
                    id={`${listId}-${index}`}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    aria-disabled={disabledByLimit || undefined}
                    className={cn(
                      "flex w-full flex-col gap-1 rounded-md px-2 py-2 text-left transition-colors",
                      selected
                        ? "bg-[var(--muted)] text-[var(--foreground)]"
                        : "text-[var(--foreground)] hover:bg-[var(--muted)]",
                      disabledByLimit && "cursor-not-allowed opacity-55",
                    )}
                    style={selected ? { boxShadow: "inset 0 0 0 2px var(--primary)" } : undefined}
                    onMouseDown={(event) => event.preventDefault()}
                    onMouseEnter={() => setActiveIndex(index)}
                    onClick={() => choose(item)}
                  >
                    <span className="flex w-full min-w-0 items-center gap-2">
                      <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md border bg-background text-primary">
                        <Icon className="size-3.5" aria-hidden="true" />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="flex min-w-0 items-center gap-1.5">
                          <span className="truncate font-medium text-sm">
                            {displayLabel(item.display, t("Reference"))}
                          </span>
                          {duplicate && (
                            <Badge variant="outline" className="shrink-0">
                              {t("Already referenced")}
                            </Badge>
                          )}
                        </span>
                        <span className="flex min-w-0 flex-wrap items-center gap-1 text-muted-foreground text-xs">
                          <span>{t(kind.label_key)}</span>
                          {item.display.type_label_key && (
                            <>
                              <span aria-hidden="true">·</span>
                              <span>{t(item.display.type_label_key)}</span>
                            </>
                          )}
                          {item.owner_scope?.label && (
                            <>
                              <span aria-hidden="true">·</span>
                              <span className="truncate">{item.owner_scope.label}</span>
                            </>
                          )}
                        </span>
                      </span>
                      {item.freshness === "stale" && (
                        <Badge variant="outline" className="shrink-0 border-warning/50 text-warning">
                          {t("Stale")}
                        </Badge>
                      )}
                    </span>
                    {item.display.description && (
                      <span className="line-clamp-2 w-full pl-8 text-muted-foreground text-xs">
                        {item.display.description}
                      </span>
                    )}
                    {item.badges.length > 0 && (
                      <span className="flex flex-wrap gap-1 pl-8">
                        {item.badges
                          .filter((badge) => badge.code !== "stale")
                          .map((badge) => (
                            <Badge key={badge.code} variant="outline" className="text-[10px]">
                              {badgeLabel(badge.code)}
                            </Badge>
                          ))}
                      </span>
                    )}
                  </button>
                );
              })}
          </div>
          {!queryTooLong && !loading && !currentResult?.error && items.length > 0 && (
            <div className="flex items-center justify-between gap-2 px-2 py-1 text-muted-foreground text-xs">
              <span>
                {currentResult?.has_more && currentResult.limit >= 50
                  ? t("Showing the first 50 matches; refine the search to narrow results.")
                  : t("Showing {count} matches", { count: items.length })}
              </span>
              {currentResult?.has_more && currentResult.limit < 50 && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  className="h-6"
                  disabled={loadingMore}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={loadMore}
                >
                  {loadingMore ? (
                    <>
                      <Loader2Icon className="size-3 animate-spin" aria-hidden="true" />
                      {t("Loading more…")}
                    </>
                  ) : (
                    t("Show more")
                  )}
                </Button>
              )}
            </div>
          )}
        </PopoverContent>
      </Popover>
    </MentionEditorContext.Provider>
  );
}

export function MentionComposer(props: MentionComposerProps) {
  const initialValue = React.useRef(normalizeMentionDraft(props.value));
  const initialConfig = React.useMemo(
    () => ({
      namespace: "suncrow-mention-composer",
      nodes: [MentionNode],
      onError: (error: Error) => {
        console.error(error);
      },
      editorState: () => {
        $setEditorContentFromDraft(initialValue.current);
      },
    }),
    [],
  );
  const placeholder = props.placeholder ?? t("Message, type @ to reference records");
  const ariaLabel = props["aria-label"] ?? t("Message, type @ to reference records");
  return (
    <LexicalComposer initialConfig={initialConfig}>
      <ComposerEditor
        value={props.value}
        onChange={props.onChange}
        placeholder={placeholder}
        disabled={props.disabled ?? false}
        inputGroup={props.inputGroup ?? false}
        className={props.className}
        ariaLabel={ariaLabel}
        ariaInvalid={props["aria-invalid"]}
        invalidMentionIds={props.invalidMentionIds ?? []}
        focusMentionId={props.focusMentionId}
        onKeyDown={props.onKeyDown}
        autoFocus={props.autoFocus}
      />
    </LexicalComposer>
  );
}
