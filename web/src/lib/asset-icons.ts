"use client";

import * as React from "react";

import { apiFetch } from "@/lib/api-fetch";

// The console CSP only allows same-origin, data: and blob: images. Favicons are
// fetched through /api/assets/favicon with the session token, then turned into
// blob URLs so a plain <img> can render them.
const MAX_CACHE = 160;
const iconCache = new Map<string, Promise<string | null>>();

export function faviconProxyPath(raw?: string | null): string | undefined {
  const value = raw?.trim();
  if (!value) return undefined;
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    return undefined;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return undefined;
  return `/assets/favicon?url=${encodeURIComponent(parsed.toString())}`;
}

function loadIcon(path: string): Promise<string | null> {
  const existing = iconCache.get(path);
  if (existing) return existing;

  const pending = apiFetch(path)
    .then(async (response) => {
      if (!response.ok) return null;
      const blob = await response.blob();
      if (!blob.type.startsWith("image/")) return null;
      return URL.createObjectURL(blob);
    })
    .catch(() => null);

  iconCache.set(path, pending);
  void pending.then((src) => {
    // A failed fetch should be retryable on the next mount; a cached success
    // stays for the life of the tab.
    if (!src) iconCache.delete(path);
  });
  if (iconCache.size > MAX_CACHE) {
    const oldest = iconCache.keys().next().value;
    if (oldest) iconCache.delete(oldest);
  }
  return pending;
}

export function useAssetFavicon(raw?: string | null): { src?: string; failed: boolean; loading: boolean } {
  const path = faviconProxyPath(raw);
  const [src, setSrc] = React.useState<string | undefined>();
  const [failed, setFailed] = React.useState(!path);
  const [loading, setLoading] = React.useState(Boolean(path));

  React.useEffect(() => {
    let active = true;
    setSrc(undefined);
    setFailed(!path);
    setLoading(Boolean(path));
    if (!path)
      return () => {
        active = false;
      };
    void loadIcon(path).then((url) => {
      if (!active) return;
      setLoading(false);
      if (url) setSrc(url);
      else setFailed(true);
    });
    return () => {
      active = false;
    };
  }, [path]);

  return { src, failed, loading };
}
