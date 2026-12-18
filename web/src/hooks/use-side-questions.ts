"use client";

import { useCallback, useEffect, useRef, useState } from "react";

import { toast } from "sonner";

import { t } from "@/i18n";
import { openSSE } from "@/lib/api";
import {
  buildMentionPayload,
  draftFromPlainText,
  emptyMentionDraft,
  invalidMentionIdsFromError,
  mentionDraftHasContent,
  newClientMessageId,
  normalizeMentionDraft,
  serializeMentionDraft,
} from "@/lib/chat-mentions";
import { setVisibleInterval } from "@/lib/polling";
import { isBtwCommand, type SideExchange, type SideHistory, sideAPI } from "@/lib/side-questions";
import type { MentionDraft } from "@/lib/types";

const EMPTY_DRAFT = emptyMentionDraft();

function merge(old: SideExchange[], incoming: SideExchange[]) {
  const byID = new Map(old.map((item) => [item.id, item]));
  for (const item of incoming) {
    if ((byID.get(item.id)?.sequence ?? -1) <= item.sequence) byID.set(item.id, item);
  }
  return [...byID.values()].sort((a, b) => a.ordinal - b.ordinal);
}

export function useSideQuestions(parent: string | null) {
  const [stateParent, setStateParent] = useState(parent);
  const current = stateParent === parent;
  const [open, setOpen] = useState(false);
  const [items, setItems] = useState<SideExchange[]>([]);
  const [snapshot, setSnapshot] = useState<SideHistory["snapshot"]>(null);
  const [draft, setDraftState] = useState<MentionDraft>(EMPTY_DRAFT);
  const draftRef = useRef<MentionDraft>(EMPTY_DRAFT);
  const clientIdRef = useRef(newClientMessageId("side"));
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);
  const [nextCursor, setNextCursor] = useState(0);
  const [error, setError] = useState("");
  const [loadError, setLoadError] = useState("");
  const [invalidMentionIds, setInvalidMentionIds] = useState<string[]>([]);
  const epoch = useRef(0);
  const [streamEpoch, setStreamEpoch] = useState(0);
  const cursor = useRef(0);
  const submitting = useRef(false);
  const retry = useRef<{ key: string; draft: MentionDraft; id: string } | null>(null);
  const accepted = useRef<{ id: string; draft: MentionDraft; key: string } | null>(null);
  const running = current ? items.find((item) => item.status === "running") : undefined;
  const runningID = running?.id;

  const restoreFailedDraft = useCallback((incoming: SideExchange[]) => {
    const pending = accepted.current;
    if (!pending) return;
    const item = incoming.find((entry) => entry.id === pending.id);
    if (!item || item.status === "running") return;
    accepted.current = null;
    if (item.status === "failed" || item.status === "interrupted") {
      if (!mentionDraftHasContent(draftRef.current)) {
        draftRef.current = normalizeMentionDraft(pending.draft);
        setDraftState(draftRef.current);
        clientIdRef.current = newClientMessageId("side");
      }
    }
  }, []);

  const setDraft = useCallback((next: MentionDraft) => {
    const normalized = normalizeMentionDraft(next);
    draftRef.current = normalized;
    clientIdRef.current = newClientMessageId("side");
    retry.current = null;
    setInvalidMentionIds([]);
    setError("");
    setDraftState(normalized);
  }, []);

  const load = useCallback(
    async (before = 0) => {
      if (!parent) return;
      const version = epoch.current;
      try {
        const data = await sideAPI.history(parent, before);
        if (version !== epoch.current) return;
        setItems((old) => merge(old, data.items));
        restoreFailedDraft(data.items);
        setSnapshot(data.snapshot);
        setLoadError("");
        if (before || !cursor.current) {
          cursor.current = data.next_cursor;
          setNextCursor(data.next_cursor);
        }
      } catch (err) {
        if (version === epoch.current) setLoadError((err as Error).message);
      }
    },
    [parent, restoreFailedDraft],
  );

  useEffect(() => {
    epoch.current++;
    setStateParent(parent);
    setItems([]);
    setSnapshot(null);
    setNextCursor(0);
    draftRef.current = EMPTY_DRAFT;
    clientIdRef.current = newClientMessageId("side");
    setDraftState(EMPTY_DRAFT);
    setError("");
    setLoadError("");
    setInvalidMentionIds([]);
    setBusy(false);
    submitting.current = false;
    retry.current = null;
    accepted.current = null;
    cursor.current = 0;
    if (!parent) {
      setOpen(false);
      setLoading(false);
      return;
    }
    const version = epoch.current;
    setLoading(true);
    void sideAPI
      .history(parent)
      .then((data) => {
        if (version !== epoch.current) return;
        setItems((old) => merge(old, data.items));
        setSnapshot(data.snapshot);
        setNextCursor(data.next_cursor);
        cursor.current = data.next_cursor;
      })
      .catch((err: Error) => {
        if (version === epoch.current) setError(err.message);
      })
      .finally(() => {
        if (version === epoch.current) setLoading(false);
      });
    return () => {
      epoch.current++;
    };
  }, [parent]);

  useEffect(() => {
    if (!open || !parent) return;
    void load();
    const stopPolling = setVisibleInterval(() => void load(), 2000);
    return stopPolling;
  }, [open, parent, load]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: Reconnect after a clear attempt invalidates older callbacks.
  useEffect(() => {
    if (!runningID) return;
    const version = epoch.current;
    const stream = openSSE(`/api/side-questions/${runningID}/events`);
    stream.addEventListener("snapshot", (event) => {
      if (version !== epoch.current) return;
      try {
        const item = JSON.parse((event as MessageEvent).data) as SideExchange;
        if (item.id !== runningID) return;
        setItems((old) => merge(old, [item]));
        restoreFailedDraft([item]);
        if (item.status !== "running") stream.close();
      } catch {
        setError(t("Failed to parse side-question data; please reopen the panel"));
      }
    });
    stream.addEventListener("cleared", () => {
      stream.close();
      if (version === epoch.current) setItems([]);
    });
    return () => stream.close();
  }, [runningID, streamEpoch, restoreFailedDraft]);

  const ask = async (input?: MentionDraft, explicitClientId?: string) => {
    const questionDraft = normalizeMentionDraft(input ?? draftRef.current);
    if (!parent || !mentionDraftHasContent(questionDraft) || submitting.current || running) return;
    const key = serializeMentionDraft(questionDraft);
    if (explicitClientId) {
      clientIdRef.current = explicitClientId;
      retry.current = { key, draft: questionDraft, id: explicitClientId };
    } else if (retry.current?.key !== key) {
      retry.current = { key, draft: questionDraft, id: clientIdRef.current || newClientMessageId("side") };
    }
    const clientMessageId = retry.current.id;
    const version = epoch.current;
    submitting.current = true;
    setBusy(true);
    setError("");
    setInvalidMentionIds([]);
    draftRef.current = questionDraft;
    setDraftState(questionDraft);
    setOpen(true);
    try {
      const item = await sideAPI.ask(parent, buildMentionPayload(questionDraft, clientMessageId));
      if (version !== epoch.current) return;
      setItems((old) => merge(old, [item]));
      accepted.current = { id: item.id, draft: questionDraft, key };
      draftRef.current = EMPTY_DRAFT;
      clientIdRef.current = newClientMessageId("side");
      setDraftState(EMPTY_DRAFT);
      setError("");
      retry.current = null;
      void load();
    } catch (err) {
      if (version === epoch.current) {
        setError((err as Error).message);
        setInvalidMentionIds(invalidMentionIdsFromError(err));
      }
    } finally {
      if (version === epoch.current) {
        submitting.current = false;
        setBusy(false);
      }
    }
  };

  const handleCommand = (text: string, clear: () => void) => {
    if (!parent || !isBtwCommand(text)) return false;
    const question = text.trim().slice(4).trim();
    setOpen(true);
    clear();
    if (question) {
      const next = draftFromPlainText(question);
      const id = newClientMessageId("side");
      draftRef.current = next;
      clientIdRef.current = id;
      retry.current = { key: serializeMentionDraft(next), draft: next, id };
      setDraftState(next);
      void ask(next, id);
    }
    return true;
  };

  const clear = async () => {
    if (!parent || submitting.current) return;
    submitting.current = true;
    setBusy(true);
    const version = ++epoch.current;
    try {
      await sideAPI.clear(parent);
      if (version !== epoch.current) return;
      setItems([]);
      setNextCursor(0);
      cursor.current = 0;
      setError("");
      retry.current = null;
      accepted.current = null;
    } catch (err) {
      if (version === epoch.current) toast.error((err as Error).message);
    } finally {
      if (version === epoch.current) {
        submitting.current = false;
        setBusy(false);
        setStreamEpoch((value) => value + 1);
        void load();
      }
    }
  };

  const stop = async () => {
    if (running) {
      try {
        await sideAPI.cancel(running.id);
      } catch (err) {
        toast.error((err as Error).message);
      }
    }
  };
  return {
    open,
    setOpen,
    items: current ? items : [],
    snapshot: current ? snapshot : null,
    draft: current ? draft : EMPTY_DRAFT,
    setDraft,
    invalidMentionIds: current ? invalidMentionIds : [],
    busy: current && busy,
    loading: !current || loading,
    error: current ? error || loadError : "",
    running,
    nextCursor: current ? nextCursor : 0,
    load,
    ask,
    handleCommand,
    clear,
    stop,
    enabled: !!parent,
  };
}

export type SideQuestions = ReturnType<typeof useSideQuestions>;
