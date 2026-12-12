"use client";

import * as React from "react";

import { openSSE } from "@/lib/api";
import type { AccessEvent } from "@/lib/types";

// useAccessEvents tails the DB-backed Access audit stream. Every panel instance
// reads the same audit_events sequence, so a reconnect or another instance does
// not lose state changes; callers only need to refresh the data they render.
export function useAccessEvents(
  companyId: number | null | undefined,
  enabled: boolean,
  onEvent: (event: AccessEvent) => void,
) {
  const callback = React.useRef(onEvent);
  callback.current = onEvent;

  React.useEffect(() => {
    if (!enabled) return;
    const query = companyId && companyId > 0 ? `?company=${companyId}` : "";
    const stream = openSSE(`/api/access/events${query}`);
    const handler = (event: Event) => {
      const message = event as MessageEvent<string>;
      try {
        callback.current(JSON.parse(message.data) as AccessEvent);
      } catch {
        // A malformed audit row must not break live refresh.
      }
    };
    stream.addEventListener("access", handler);
    return () => {
      stream.removeEventListener("access", handler);
      stream.close();
    };
  }, [companyId, enabled]);
}
