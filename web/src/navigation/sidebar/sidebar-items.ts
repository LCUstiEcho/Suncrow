import {
  Activity,
  Ban,
  BellRing,
  Bot,
  Brain,
  Bug,
  BuildingIcon,
  CalendarClock,
  ClipboardList,
  FolderOpen,
  FolderSync,
  Globe,
  LayoutDashboard,
  type LucideIcon,
  MessageSquare,
  Network,
  Plug,
  Radio,
  ScanLine,
  ScrollText,
  Send,
  Server,
  Settings2,
  ShieldAlert,
  Sparkles,
  Target,
  Terminal,
  Workflow,
  Wrench,
} from "lucide-react";

import { t } from "@/i18n";

export type NavBadge = "new" | "soon";

export interface NavSubItem {
  id: string;
  title: string;
  url: string;
  icon?: LucideIcon;
  badge?: NavBadge;
  disabled?: boolean;
  newTab?: boolean;
}

interface NavItemBase {
  id: string;
  title: string;
  icon?: LucideIcon;
  badge?: NavBadge;
  disabled?: boolean;
  newTab?: boolean;
}

export interface NavMainLinkItem extends NavItemBase {
  url: string;
  subItems?: never;
}

export interface NavMainParentItem extends NavItemBase {
  subItems: NavSubItem[];
}

export type NavMainItem = NavMainLinkItem | NavMainParentItem;

export interface NavGroup {
  id: number;
  label?: string;
  items: NavMainItem[];
}

export const sidebarItems: NavGroup[] = [
  {
    id: 1,
    label: t("Functions"),
    items: [
      { id: "dashboard", title: t("Dashboard"), url: "/dashboard", icon: LayoutDashboard },
      { id: "chat", title: t("Chat"), url: "/chat", icon: MessageSquare },
      { id: "tasks", title: t("Tasks"), url: "/function/tasks", icon: Target },
      { id: "traffic", title: t("Traffic"), url: "/function/traffic", icon: Activity },
      { id: "browser", title: t("Browser"), url: "/function/browser", icon: Globe },
      { id: "commands", title: t("Tool Execution"), url: "/function/commands", icon: Terminal },
      { id: "llm-records", title: t("LLM Recording"), url: "/function/llm-records", icon: Radio },
      { id: "workspace", title: t("Workspace"), url: "/function/workspace", icon: FolderOpen },
    ],
  },
  {
    id: 2,
    label: t("Scan"),
    items: [
      { id: "scan-jobs", title: t("Scan jobs"), url: "/scan/jobs", icon: ScanLine },
      { id: "scan-schedules", title: t("Scan schedules"), url: "/scan/schedules", icon: CalendarClock },
      { id: "scan-nodes", title: t("Scan nodes"), url: "/scan/nodes", icon: Server },
      { id: "scan-workflows", title: t("Scan workflows"), url: "/scan/workflows", icon: Workflow },
    ],
  },
  {
    id: 3,
    label: t("Assets & Risk"),
    items: [
      { id: "assets", title: t("Assets"), url: "/function/assets", icon: Network },
      { id: "companies", title: t("Companies"), url: "/function/companies", icon: BuildingIcon },
      { id: "sync", title: t("Asset Sync"), url: "/function/sync", icon: FolderSync },
      { id: "findings", title: t("Findings"), url: "/function/findings", icon: Bug },
    ],
  },
  {
    id: 4,
    label: t("System"),
    items: [
      { id: "llm", title: t("LLM"), url: "/system/llm", icon: Brain },
      { id: "agents", title: t("Agent"), url: "/system/agents", icon: Bot },
      { id: "mcp", title: t("MCP"), url: "/system/mcp", icon: Plug },
      { id: "skills", title: t("Skill"), url: "/system/skills", icon: Sparkles },
      { id: "tools", title: t("Tools"), url: "/system/tools", icon: Wrench },
      { id: "notify", title: t("Notifications"), url: "/system/notify", icon: BellRing },
      { id: "chat-bridge", title: t("Chat bot"), url: "/system/chat-bridge", icon: Send },
      { id: "intercept", title: t("Interception Rules"), url: "/system/intercept", icon: ShieldAlert },
      { id: "asset-intercept", title: t("Asset Interception"), url: "/system/intercept/assets", icon: Ban },
      { id: "approvals", title: t("Approval Records"), url: "/system/intercept/approvals", icon: ClipboardList },
      { id: "logs", title: t("Logs"), url: "/system/logs", icon: ScrollText },
      { id: "settings", title: t("System Settings"), url: "/system/settings", icon: Settings2 },
    ],
  },
];
