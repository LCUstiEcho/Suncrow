export interface AssetSourceRuntime {
  source: string;
  requests: number;
  cache_hits: number;
  shared_hits: number;
  stale_hits: number;
  rate_waits: number;
  failures: number;
  last_error?: string;
  last_error_at?: string;
  last_success_at?: string;
  last_latency_ms: number;
  avg_latency_ms: number;
}

export interface AssetSourceRuntimeResponse {
  sources: AssetSourceRuntime[];
  cache_entries: number;
}
