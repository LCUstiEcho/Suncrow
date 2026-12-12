"use client";

import * as React from "react";

import { api } from "@/lib/api";
import type { AccessStatus } from "@/lib/types";

export const ACCESS_STATUS_EVENT = "suncrow:access-status-changed";

const EMPTY: AccessStatus = { enabled: false, c2_enabled: false, task_egress_enabled: false };

let cached: AccessStatus | null = null;
let inflight: Promise<AccessStatus> | null = null;

export function announceAccessStatusChanged() {
  cached = null;
  if (typeof window !== "undefined") window.dispatchEvent(new Event(ACCESS_STATUS_EVENT));
}

async function loadAccessStatus(force: boolean): Promise<AccessStatus> {
  if (!force && cached) return cached;
  if (!inflight) {
    inflight = api
      .accessStatus()
      .then((value) => {
        const next: AccessStatus = {
          enabled: Boolean(value?.enabled),
          c2_enabled: Boolean(value?.c2_enabled),
          task_egress_enabled: Boolean(value?.task_egress_enabled),
        };
        cached = next;
        return next;
      })
      .catch(() => EMPTY)
      .finally(() => {
        inflight = null;
      });
  }
  return inflight;
}

// One shared read of GET /api/access/status. The sidebar hides the whole group
// when Access is off and pages use the same cached value rather than each
// polling the endpoint.
export function useAccessStatus() {
  const [status, setStatus] = React.useState<AccessStatus | null>(cached);
  const [loading, setLoading] = React.useState(cached === null);

  const refresh = React.useCallback(async (force = true) => {
    setLoading(true);
    const next = await loadAccessStatus(force);
    setStatus(next);
    setLoading(false);
    return next;
  }, []);

  React.useEffect(() => {
    let live = true;
    void loadAccessStatus(false).then((next) => {
      if (!live) return;
      setStatus(next);
      setLoading(false);
    });
    const onChange = () => {
      void loadAccessStatus(true).then((next) => {
        if (live) setStatus(next);
      });
    };
    window.addEventListener(ACCESS_STATUS_EVENT, onChange);
    return () => {
      live = false;
      window.removeEventListener(ACCESS_STATUS_EVENT, onChange);
    };
  }, []);

  return { status, loading, refresh };
}
