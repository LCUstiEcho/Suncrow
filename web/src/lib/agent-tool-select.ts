// Traffic tools are host tools gated by the global traffic capture switch:
// bindable, but only usable when capture is on. Keep this list in sync with
// traffic.SeedToolMetas.
export const TRAFFIC_TOOL_KEYS = new Set(["traffic_search", "traffic_get"]);

export interface AgentToolSelectItem {
  key: string;
  enabled: boolean;
}

// A tool participates in the Agent editor's "Select all" only when it is
// enabled and not gated off by the traffic capture switch. Globally disabled
// tools are left out on purpose: selecting them in bulk would create a latent
// binding that silently activates when the tool is re-enabled (§3.4/§7-4).
export function isToolSelectableForAll(tool: AgentToolSelectItem, captureOn: boolean): boolean {
  if (!tool.enabled) return false;
  if (TRAFFIC_TOOL_KEYS.has(tool.key) && !captureOn) return false;
  return true;
}
