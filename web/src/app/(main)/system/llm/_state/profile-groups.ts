import type { LLMProfile } from "@/lib/types";

import { type ProviderPreset, presetForProfile } from "../_data/providers";

export type LLMProfileGroup = {
  /** Stable grouping id; profiles sharing it are interchangeable keys. */
  id: string;
  /** Provider/model label shown on the group card. */
  name: string;
  /** Active key first, then pool priority, then creation order. */
  profiles: LLMProfile[];
  preset?: ProviderPreset;
};

function endpointPart(value: string | undefined): string {
  return (value ?? "").trim().replace(/\/+$/, "");
}

/**
 * The backend stores key_group when a second key is added. Older rows have an
 * empty value, so the same provider/model/endpoint fallback keeps them visible
 * in one card without a migration backfill.
 */
export function profileGroupId(profile: LLMProfile): string {
  const stored = profile.key_group?.trim();
  if (stored) return stored;
  return `${profile.format}|${endpointPart(profile.base_url)}|${profile.model.trim()}`;
}

/** Groups profiles and puts the active key first, matching the pool's head. */
export function groupLLMProfiles(profiles: LLMProfile[]): LLMProfileGroup[] {
  const groups = new Map<string, LLMProfile[]>();
  for (const profile of profiles) {
    const id = profileGroupId(profile);
    const current = groups.get(id);
    if (current) current.push(profile);
    else groups.set(id, [profile]);
  }
  return [...groups].map(([id, members]) => {
    const ordered = [...members].sort((a, b) => {
      if (a.is_default !== b.is_default) return a.is_default ? -1 : 1;
      const priority = (b.priority ?? 0) - (a.priority ?? 0);
      if (priority !== 0) return priority;
      return Number(a.id) - Number(b.id);
    });
    const preset = presetForProfile(ordered[0]);
    const name = preset ? preset.name : ordered[0].name;
    return {
      id,
      name,
      profiles: ordered,
      preset,
    };
  });
}
