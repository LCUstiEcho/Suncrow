import { mergePatch, setSlice } from "@/lib/reducers/slice";
import type {
  Activity,
  Agent,
  AssetOverview,
  Finding,
  FindingStats,
  InterceptPending,
  LLMProfile,
  MCPServer,
  ProxyCoverageResponse,
  ScanJob,
  ScanNode,
  Settings,
  SkillItem,
  Stats,
  Task,
  TokenTotal,
  Tool,
  TrafficExchange,
  UsageStats,
} from "@/lib/types";

/** "all" = every profile; a number (or null for the default bucket) = one profile. */
export type TokenTab = number | null | "all";
export type TokenDays = 7 | 30 | 90 | 180 | 365;

/** Fast-poll sources (every 5s), fetched together and applied in one dispatch. */
export type DashboardLive = {
  findings: Finding[];
  findingStats: FindingStats | null;
  stats: Stats | null;
  settings: Settings | null;
  pending: InterceptPending[];
  activity: Activity[];
  tokens: TokenTotal | null;
};

/** Slow-poll sources (every 15s): traffic, assets and mostly static system config. */
export type DashboardSystem = {
  traffic: TrafficExchange[];
  assetCounts: Record<string, number>;
  agents: Agent[];
  mcpServers: MCPServer[];
  skills: SkillItem[];
  tools: Tool[];
  llmProfiles: LLMProfile[];
  usageStats: UsageStats | null;
};

/** Operational sources: scan plane, coverage and asset-level rollups. */
export type DashboardOps = {
  assetOverview: AssetOverview | null;
  scanNodes: ScanNode[];
  scanNodeStats: { nodes: number; online: number; active_leases: number; running_runs: number } | null;
  scanJobs: ScanJob[];
  scanJobTotal: number;
  proxyCoverage: ProxyCoverageResponse | null;
};

export type TokenView = {
  tab: TokenTab;
  days: TokenDays;
};

export type DashboardPageState = {
  /** Polled on its own: the task list is the most expensive source. */
  tasks: Task[];
  live: DashboardLive;
  system: DashboardSystem;
  ops: DashboardOps;
  tokenView: TokenView;
};

export type DashboardPageAction =
  | { type: "tasksLoaded"; tasks: Task[] }
  | { type: "liveLoaded"; live: DashboardLive }
  | { type: "systemLoaded"; system: DashboardSystem }
  | { type: "opsLoaded"; ops: DashboardOps }
  | { type: "tokenViewChanged"; patch: Partial<TokenView> };

export const initialDashboardPageState: DashboardPageState = {
  tasks: [],
  live: {
    findings: [],
    findingStats: null,
    stats: null,
    settings: null,
    pending: [],
    activity: [],
    tokens: null,
  },
  system: {
    traffic: [],
    assetCounts: {},
    agents: [],
    mcpServers: [],
    skills: [],
    tools: [],
    llmProfiles: [],
    usageStats: null,
  },
  ops: {
    assetOverview: null,
    scanNodes: [],
    scanNodeStats: null,
    scanJobs: [],
    scanJobTotal: 0,
    proxyCoverage: null,
  },
  tokenView: { tab: "all", days: 30 },
};

export function dashboardPageReducer(state: DashboardPageState, action: DashboardPageAction): DashboardPageState {
  switch (action.type) {
    case "tasksLoaded":
      return action.tasks === state.tasks ? state : { ...state, tasks: action.tasks };
    case "liveLoaded":
      return JSON.stringify(action.live) === JSON.stringify(state.live) ? state : { ...state, live: action.live };
    case "systemLoaded":
      return JSON.stringify(action.system) === JSON.stringify(state.system)
        ? state
        : { ...state, system: action.system };
    case "opsLoaded":
      return JSON.stringify(action.ops) === JSON.stringify(state.ops) ? state : { ...state, ops: action.ops };
    case "tokenViewChanged":
      return setSlice(state, "tokenView", mergePatch(state.tokenView, action.patch));
  }
}
