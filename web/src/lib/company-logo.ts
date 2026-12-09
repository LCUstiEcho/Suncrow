"use client";

import * as React from "react";

import { apiFetch } from "@/lib/api-fetch";

const MAX_CACHE = 80;
const logoCache = new Map<string, Promise<string | null>>();

function logoEndpoint(raw?: string | null): string | undefined {
  const value = raw?.trim();
  if (!value) return undefined;
  if (/^data:image\//i.test(value)) return value;
  if (/^blob:/i.test(value)) return value;
  if (value.startsWith("/api/")) return value.slice(4);
  if (/^https?:\/\//i.test(value)) return `/assets/favicon?url=${encodeURIComponent(value)}`;
  return undefined;
}

function loadLogo(endpoint: string): Promise<string | null> {
  if (endpoint.startsWith("data:image/") || endpoint.startsWith("blob:")) return Promise.resolve(endpoint);
  const existing = logoCache.get(endpoint);
  if (existing) return existing;
  const pending = apiFetch(endpoint)
    .then(async (response) => {
      if (!response.ok) return null;
      const blob = await response.blob();
      if (!blob.type.startsWith("image/")) return null;
      return URL.createObjectURL(blob);
    })
    .catch(() => null);
  logoCache.set(endpoint, pending);
  void pending.then((src) => {
    if (!src) logoCache.delete(endpoint);
  });
  if (logoCache.size > MAX_CACHE) {
    const oldest = logoCache.keys().next().value;
    if (oldest) logoCache.delete(oldest);
  }
  return pending;
}

export function useCompanyLogo(raw?: string | null): { src?: string; failed: boolean; loading: boolean } {
  const endpoint = logoEndpoint(raw);
  const [src, setSrc] = React.useState<string | undefined>();
  const [failed, setFailed] = React.useState(!endpoint);
  const [loading, setLoading] = React.useState(Boolean(endpoint));

  React.useEffect(() => {
    let active = true;
    setSrc(undefined);
    setFailed(!endpoint);
    setLoading(Boolean(endpoint));
    if (!endpoint) {
      return () => {
        active = false;
      };
    }
    void loadLogo(endpoint).then((url) => {
      if (!active) return;
      setLoading(false);
      if (url) setSrc(url);
      else setFailed(true);
    });
    return () => {
      active = false;
    };
  }, [endpoint]);

  return { src, failed, loading };
}
