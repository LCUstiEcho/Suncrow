import {
  Activity,
  Bot,
  Brain,
  Bug,
  BuildingIcon,
  CalendarClock,
  ClipboardList,
  FolderOpen,
  Globe,
  LayoutDashboard,
  type LucideIcon,
  MessageSquare,
  MessagesSquare,
  Network,
  Plug,
  Radar,
  Radio,
  ScanLine,
  ScrollText,
  Server,
  ServerCog,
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
    ],
  },
  {
    id: 6,
    label: t("Runtime"),
    items: [
      { id: "browser", title: t("Browser"), url: "/function/browser", icon: Globe },
      { id: "commands", title: t("Tool Execution"), url: "/function/commands", icon: Terminal },
      { id: "llm-records", title: t("LLM Recording"), url: "/function/llm-records", icon: Radio },
      { id: "workspace", title: t("Workspace"), url: "/function/workspace", icon: FolderOpen },
      { id: "traffic", title: t("Traffic"), url: "/function/traffic", icon: Activity },
    ],
  },
  {
    id: 2,
    label: t("Scan"),
    items: [
      { id: "scan-jobs", title: t("Jobs"), url: "/scan/jobs", icon: ScanLine },
      { id: "scan-schedules", title: t("Schedules"), url: "/scan/schedules", icon: CalendarClock },
      { id: "scan-nodes", title: t("Scan nodes"), url: "/scan/nodes", icon: Server },
      { id: "scan-workflows", title: t("Workflows"), url: "/scan/workflows", icon: Workflow },
    ],
  },
  {
    id: 3,
    label: t("Assets & Risk"),
    items: [
      { id: "assets", title: t("Assets"), url: "/function/assets", icon: Network },
      { id: "companies", title: t("Companies"), url: "/function/companies", icon: BuildingIcon },
      { id: "findings", title: t("Findings"), url: "/function/findings", icon: Bug },
    ],
  },
  {
    id: 4,
    label: t("Internal proxy"),
    items: [
      { id: "proxy-nodes", title: t("Proxy nodes"), url: "/proxy/nodes", icon: ServerCog },
      { id: "proxy-coverage", title: t("Network coverage"), url: "/proxy/coverage", icon: Radar },
    ],
  },
  {
    id: 5,
    label: t("System"),
    items: [
      { id: "llm", title: t("Model"), url: "/system/llm", icon: Brain },
      { id: "agents", title: t("Agent"), url: "/system/agents", icon: Bot },
      { id: "mcp", title: t("MCP"), url: "/system/mcp", icon: Plug },
      { id: "skills", title: t("Skill"), url: "/system/skills", icon: Sparkles },
      { id: "tools", title: t("Tools"), url: "/system/tools", icon: Wrench },
      { id: "intercept", title: t("Interception"), url: "/system/intercept", icon: ShieldAlert },
      { id: "notify", title: t("Message center"), url: "/system/notify", icon: MessagesSquare },
      { id: "approvals", title: t("Approval Records"), url: "/system/intercept/approvals", icon: ClipboardList },
      { id: "logs", title: t("System logs"), url: "/system/logs", icon: ScrollText },
      { id: "settings", title: t("System Settings"), url: "/system/settings", icon: Settings2 },
    ],
  },
];
