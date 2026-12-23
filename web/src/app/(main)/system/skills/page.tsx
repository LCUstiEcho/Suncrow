"use client";

import * as React from "react";

import {
  ActivityIcon,
  AlertTriangleIcon,
  ArchiveIcon,
  BookOpenIcon,
  ChartColumnIcon,
  ChevronRightIcon,
  ClockIcon,
  EyeIcon,
  FilePlusIcon,
  FileTextIcon,
  FolderIcon,
  FolderOpenIcon,
  FolderPlusIcon,
  HistoryIcon,
  LayersIcon,
  PlugIcon,
  PlusIcon,
  SearchIcon,
  Trash2Icon,
  UploadIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { StatCard, type StatTone } from "@/components/stat-card";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import type { MissingSkill, SkillItem } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  type Creating,
  initialSkillsPageState,
  type NewSkillForm,
  type PendingDelete,
  type Selected,
  skillsPageReducer,
} from "./_state/skills-page.reducer";

// ── Tree node ──────────────────────────────────────────────────────────────
interface TreeNode {
  name: string;
  path: string; // relative to skill root, dirs WITHOUT trailing slash
  type: "file" | "dir";
  children: TreeNode[];
}

// Backend returns dirs as "scripts/" (trailing slash) and files as "scripts/a.py".
function buildTree(entries: string[]): TreeNode[] {
  const root: TreeNode[] = [];
  const dirMap = new Map<string, TreeNode>();

  function ensureDir(dirPath: string, parentNodes: TreeNode[]): TreeNode[] {
    if (dirMap.has(dirPath)) return dirMap.get(dirPath)!.children;
    const parts = dirPath.split("/");
    let nodes = root;
    let cur = "";
    for (const part of parts) {
      cur = cur ? `${cur}/${part}` : part;
      if (!dirMap.has(cur)) {
        const d: TreeNode = { name: part, path: cur, type: "dir", children: [] };
        nodes.push(d);
        dirMap.set(cur, d);
      }
      nodes = dirMap.get(cur)!.children;
    }
    return nodes;
  }

  for (const entry of [...entries].sort()) {
    if (entry.endsWith("/")) {
      // Explicit directory entry — ensure the node exists (may already be created)
      ensureDir(entry.slice(0, -1), root);
    } else {
      // File — ensure parent dirs exist, then push file node
      const parts = entry.split("/");
      let nodes = root;
      let cur = "";
      for (let i = 0; i < parts.length - 1; i++) {
        cur = cur ? `${cur}/${parts[i]}` : parts[i];
        if (!dirMap.has(cur)) {
          const d: TreeNode = { name: parts[i], path: cur, type: "dir", children: [] };
          nodes.push(d);
          dirMap.set(cur, d);
        }
        nodes = dirMap.get(cur)!.children;
      }
      const fname = parts[parts.length - 1];
      if (fname) nodes.push({ name: fname, path: entry, type: "file", children: [] });
    }
  }
  sortNodes(root);
  return root;
}

// sortNodes orders every level like a file explorer: directories before files,
// then case-insensitive by name. Recurses into children.
function sortNodes(nodes: TreeNode[]): void {
  nodes.sort((a, b) => {
    if (a.type !== b.type) return a.type === "dir" ? -1 : 1;
    return a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
  });
  for (const n of nodes) {
    if (n.children.length > 0) sortNodes(n.children);
  }
}

// ── Overview (empty-state) ──────────────────────────────────────────────────
// CheckOption is a full-row checkbox tile: the whole rounded label is clickable
// and the checked state is tinted so selected agents/MCPs read at a glance.
function CheckOption({
  id,
  checked,
  onCheckedChange,
  children,
}: {
  id: string;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  children: React.ReactNode;
}) {
  return (
    <label
      htmlFor={id}
      className={cn(
        "group/option flex cursor-pointer items-center gap-2.5 rounded-lg border px-3 py-2 text-sm transition-colors",
        checked ? "border-primary/40 bg-primary/5" : "border-border/70 hover:bg-muted/50",
      )}
    >
      <Checkbox id={id} checked={checked} onCheckedChange={(on) => onCheckedChange(on === true)} />
      <span className="min-w-0 flex-1 truncate">{children}</span>
    </label>
  );
}

// Shown when nothing is selected: a library-wide snapshot from data already loaded
// (the skill list carries per-skill usage; missing is fetched alongside). No extra
// requests — this is pure aggregation over props.
function SkillsOverview({
  skills,
  missing,
  onSelect,
}: {
  skills: SkillItem[];
  missing: MissingSkill[];
  onSelect: (name: string) => void;
}) {
  const agg = React.useMemo(() => {
    const totalCalls = skills.reduce((n, s) => n + s.calls, 0);
    const used = skills.filter((s) => s.calls > 0);
    const ranked = [...used].sort((a, b) => b.calls - a.calls);
    const neverUsed = skills.filter((s) => s.calls === 0);
    const recent = skills
      .filter((s) => s.last_used)
      .sort((a, b) => (a.last_used! < b.last_used! ? 1 : -1))
      .slice(0, 6);
    const missingCalls = missing.reduce((n, m) => n + m.calls, 0);
    return {
      totalCalls,
      usedCount: used.length,
      ranked,
      topCalls: ranked[0]?.calls ?? 0,
      neverUsed,
      recent,
      missingCalls,
    };
  }, [skills, missing]);

  if (skills.length === 0) {
    return (
      <Card className="border-dashed">
        <CardContent className="flex flex-col items-center justify-center gap-3 px-6 py-16 text-center">
          <span className="bg-muted text-muted-foreground flex size-10 items-center justify-center rounded-full">
            <BookOpenIcon className="size-4" />
          </span>
          <p className="text-muted-foreground text-sm">{t('No skills yet — click "Create" to get started')}</p>
        </CardContent>
      </Card>
    );
  }

  const stats: {
    label: string;
    value: React.ReactNode;
    hint?: string;
    tone: StatTone;
    icon: React.ReactNode;
  }[] = [
    {
      label: t("Total skills"),
      value: skills.length,
      hint: t("{count} have been called", { count: agg.usedCount }),
      tone: "primary",
      icon: <BookOpenIcon className="size-4" />,
    },
    {
      label: t("Total calls"),
      value: agg.totalCalls,
      tone: "sky",
      icon: <ActivityIcon className="size-4" />,
    },
    {
      label: t("Unused"),
      value: agg.neverUsed.length,
      hint: agg.neverUsed.length > 0 ? t("never loaded by any agent") : t("all used"),
      tone: "muted",
      icon: <ArchiveIcon className="size-4" />,
    },
    {
      label: t("Missed calls"),
      value: agg.missingCalls,
      hint: missing.length > 0 ? t("{count} missing skills", { count: missing.length }) : t("none"),
      tone: "amber",
      icon: <AlertTriangleIcon className="size-4" />,
    },
  ];

  return (
    <>
      <div className="space-y-1">
        <h2 className="text-base font-semibold">{t("Skill library overview")}</h2>
        <p className="text-muted-foreground text-sm">
          {t(
            "Select a skill on the left to view details and call history, or get a quick picture of overall usage here.",
          )}
        </p>
      </div>

      {/* stat cards */}
      <div className="grid grid-cols-2 gap-3 @2xl/skills:grid-cols-4">
        {stats.map((s) => (
          <StatCard key={s.label} label={s.label} value={s.value} hint={s.hint} tone={s.tone} icon={s.icon} />
        ))}
      </div>

      {agg.totalCalls === 0 ? (
        <Card className="border-dashed">
          <CardContent className="flex flex-col items-center justify-center gap-3 px-6 py-12 text-center">
            <span className="bg-muted text-muted-foreground flex size-10 items-center justify-center rounded-full">
              <ActivityIcon className="size-4" />
            </span>
            <div className="space-y-1">
              <p className="text-sm font-medium">{t("No skill call records yet.")}</p>
              <p className="text-muted-foreground max-w-sm text-xs">
                {t("Calls appear here once an agent loads a skill.")}
              </p>
            </div>
          </CardContent>
        </Card>
      ) : (
        <>
          <div className="grid gap-4 @4xl/skills:grid-cols-2">
            {/* call ranking */}
            <Card className="flex flex-col">
              <CardHeader>
                <CardTitle className="flex items-center gap-2 text-base">
                  <ChartColumnIcon className="text-muted-foreground size-4" />
                  {t("Call ranking")}
                </CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-0.5">
                {agg.ranked.slice(0, 8).map((s) => (
                  <button
                    key={s.name}
                    type="button"
                    onClick={() => onSelect(s.name)}
                    className="group hover:bg-muted/60 flex w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left transition-colors"
                  >
                    <span className="w-40 shrink-0 truncate font-mono text-xs font-medium" title={s.name}>
                      {s.name}
                    </span>
                    <span className="bg-muted relative h-1.5 min-w-0 flex-1 overflow-hidden rounded-full">
                      <span
                        className="bg-primary/70 group-hover:bg-primary absolute inset-y-0 left-0 rounded-full transition-colors"
                        style={{ width: `${agg.topCalls > 0 ? (s.calls / agg.topCalls) * 100 : 0}%` }}
                      />
                    </span>
                    <span className="text-muted-foreground w-20 shrink-0 text-right text-xs tabular-nums">
                      {t("{count} calls", { count: s.calls })}
                    </span>
                  </button>
                ))}
              </CardContent>
            </Card>

            {/* recent calls */}
            <Card className="flex flex-col">
              <CardHeader>
                <CardTitle className="flex items-center gap-2 text-base">
                  <HistoryIcon className="text-muted-foreground size-4" />
                  {t("Recent calls")}
                </CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-0.5">
                {agg.recent.length === 0 ? (
                  <p className="text-muted-foreground px-2 py-1.5 text-sm">
                    {t("Calls appear here once an agent loads a skill.")}
                  </p>
                ) : (
                  agg.recent.map((s) => (
                    <button
                      key={s.name}
                      type="button"
                      onClick={() => onSelect(s.name)}
                      className="group hover:bg-muted/60 flex w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left transition-colors"
                    >
                      <span className="min-w-0 flex-1 truncate font-mono text-xs font-medium" title={s.name}>
                        {s.name}
                      </span>
                      <span className="text-muted-foreground shrink-0 text-xs tabular-nums">
                        {formatShortDateTime(s.last_used, { seconds: false, empty: t("Never called") })}
                      </span>
                    </button>
                  ))
                )}
              </CardContent>
            </Card>
          </div>

          {/* unused (candidates for cleanup / exposure) */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-base">
                <ArchiveIcon className="text-muted-foreground size-4" />
                {t("Unused skills")}
                {agg.neverUsed.length > 0 && (
                  <Badge variant="secondary" className="px-1.5 py-0 text-[11px] font-normal tabular-nums">
                    {agg.neverUsed.length}
                  </Badge>
                )}
              </CardTitle>
            </CardHeader>
            <CardContent>
              {agg.neverUsed.length === 0 ? (
                <p className="text-muted-foreground text-sm">{t("All skills have been called.")}</p>
              ) : (
                <div className="flex flex-wrap gap-1.5">
                  {agg.neverUsed.map((s) => (
                    <button
                      key={s.name}
                      type="button"
                      onClick={() => onSelect(s.name)}
                      title={s.name}
                      className="max-w-full"
                    >
                      <Badge
                        variant="outline"
                        className="hover:bg-muted max-w-[14rem] cursor-pointer truncate font-mono text-xs font-normal"
                      >
                        {s.name}
                      </Badge>
                    </button>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </>
      )}
    </>
  );
}

// ── Page ──────────────────────────────────────────────────────────────────
export default function SkillsPage() {
  const [state, dispatch] = React.useReducer(skillsPageReducer, initialSkillsPageState);
  const { library, expanded, selected, editor, inlineCreate, newSkill, detailMcps, usage, pendingDelete, requests } =
    state;
  const { skills, agents, mcpOptions, missing, visibility } = library;
  const [query, setQuery] = React.useState("");
  const optionPrefix = React.useId();
  const filteredSkills = React.useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return skills;
    return skills.filter(
      (skill) => skill.name.toLowerCase().includes(needle) || (skill.description ?? "").toLowerCase().includes(needle),
    );
  }, [skills, query]);

  // file editor
  const { content: fileContent, loading: fileLoading, dirty } = editor;
  const saving = requests.saveFile.pending;

  // inline create — using a ref to avoid stale closure in onBlur
  const { creating, name: newEntryName } = inlineCreate;
  const inlineRef = React.useRef<HTMLInputElement>(null);
  // cancelRef prevents onBlur from committing when Escape was pressed
  const cancelRef = React.useRef(false);

  // new skill dialog
  const { open: newOpen, form: newSkillForm } = newSkill;
  const {
    name: newName,
    desc: newDesc,
    license: newLicense,
    compat: newCompat,
    inst: newInst,
    mcps: newMcps,
    visibility: newVisibility,
  } = newSkillForm;
  const creatingSkill = requests.createSkill.pending;
  const uploading = requests.upload.pending;
  const uploadRef = React.useRef<HTMLInputElement>(null);

  // delete confirmation
  const deleting = requests.delete.pending;

  // Call stats: counts/last-used come back with api.skills(); selecting a skill fetches its
  // recent call details. missing = skills invoked by name that do not exist (wanted but absent).
  const { calls: usageCalls, loading: usageLoading } = usage;

  const setSelected = (next: Selected | null) => dispatch({ type: "selected", selected: next });
  const setPendingDelete = (next: PendingDelete) => dispatch({ type: "pendingDeleteChanged", pendingDelete: next });
  const setNewField = (patch: Partial<NewSkillForm>) => dispatch({ type: "newSkillFieldChanged", patch });

  // ── Data ──────────────────────────────────────────────────────────────────
  const load = React.useCallback(() => {
    api
      .agents()
      .then((items) => dispatch({ type: "libraryChanged", patch: { agents: items } }))
      .catch((error) => console.error("Failed to load agents for skill visibility:", error));
    api
      .mcpServers()
      .then((items) => dispatch({ type: "libraryChanged", patch: { mcpOptions: items } }))
      .catch((error) => console.error("Failed to load MCP servers for skills:", error));
    api
      .missingSkills()
      .then((items) => dispatch({ type: "libraryChanged", patch: { missing: items } }))
      .catch((error) => console.error("Failed to load missing skills:", error));
    api
      .skills()
      .then((ss) => {
        dispatch({ type: "libraryChanged", patch: { skills: ss } });
        ss.forEach((s) => {
          void api
            .skillVisibility(s.name)
            .then((ids) => dispatch({ type: "visibilityLoaded", skill: s.name, ids }))
            .catch((error) => console.error(`Failed to load visibility for skill ${s.name}:`, error));
        });
      })
      .catch((error) => console.error("Failed to load skills:", error));
  }, []);

  React.useEffect(() => {
    load();
  }, [load]);

  // ── Upload a .zip skill ───────────────────────────────────────────────────
  async function uploadZip(file: File, overwrite = false) {
    dispatch({ type: "request/started", key: "upload" });
    try {
      const r = await api.uploadSkill(file, overwrite);
      toast.success(t("Skill installed: {name} ({count} files)", { name: r.name, count: r.files }));
      load();
    } catch (e) {
      const msg = (e as Error).message;
      // offer overwrite when the skill already exists
      if (!overwrite && msg.includes("already exists")) {
        if (window.confirm(`${msg}\n\n${t("Overwrite the skill with the same name?")}`)) {
          await uploadZip(file, true);
          return;
        }
      } else {
        toast.error(t("Upload failed: {error}", { error: msg }));
      }
    } finally {
      dispatch({ type: "request/finished", key: "upload" });
    }
  }
  function onUploadPick(e: React.ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0];
    e.target.value = ""; // reset so picking the same file again re-fires
    if (f) void uploadZip(f);
  }

  React.useEffect(() => {
    if (creating) {
      // Small timeout so the element is actually in the DOM before focusing
      setTimeout(() => inlineRef.current?.focus(), 20);
    }
  }, [creating]);

  // Sync detail-panel MCP state when the selected skill changes.
  React.useEffect(() => {
    if (!selected || selected.path !== null) return;
    const sk = skills.find((s) => s.name === selected.skill);
    dispatch({ type: "detailMcpsSet", mcps: sk?.mcps ?? [] });
  }, [selected, skills]);

  // Recent calls for the selected skill (detail panel only).
  React.useEffect(() => {
    if (!selected || selected.path !== null) {
      dispatch({ type: "usageChanged", patch: { calls: [] } });
      return;
    }
    const name = selected.skill;
    dispatch({ type: "usageChanged", patch: { loading: true } });
    api
      .skillUsage(name, 20)
      .then((calls) => dispatch({ type: "usageChanged", patch: { calls } }))
      .catch(() => dispatch({ type: "usageChanged", patch: { calls: [] } }))
      .finally(() => dispatch({ type: "usageChanged", patch: { loading: false } }));
  }, [selected]);

  React.useEffect(() => {
    if (!selected || selected.path === null) {
      dispatch({ type: "fileCleared" });
      return;
    }
    dispatch({ type: "editorChanged", patch: { loading: true } });
    api
      .readSkillFile(selected.skill, selected.path)
      .then((c) => dispatch({ type: "fileLoaded", content: c }))
      .catch(() => toast.error(t("Failed to read the file")))
      .finally(() => dispatch({ type: "editorChanged", patch: { loading: false } }));
  }, [selected]);

  // ── Expand helpers ────────────────────────────────────────────────────────
  function toggleExpanded(key: string) {
    dispatch({ type: "nodeToggled", key });
  }
  function ensureExpanded(skill: string, dirPath: string) {
    dispatch({ type: "pathExpanded", skill, dirPath });
  }

  // ── Inline create ─────────────────────────────────────────────────────────
  function startCreate(skill: string, inDir: string, kind: "file" | "dir") {
    cancelRef.current = false;
    dispatch({ type: "inlineCreateStarted", skill, inDir, kind });
  }

  // Use a ref snapshot so commitCreate reads the latest creating value
  // without depending on potentially stale closure state.
  const creatingRef = React.useRef<Creating>(null);
  React.useEffect(() => {
    creatingRef.current = creating;
  }, [creating]);
  const newEntryRef = React.useRef("");
  React.useEffect(() => {
    newEntryRef.current = newEntryName;
  }, [newEntryName]);

  async function commitCreate() {
    if (cancelRef.current) {
      cancelRef.current = false;
      return;
    }
    const c = creatingRef.current;
    const name = newEntryRef.current.trim();
    dispatch({ type: "inlineCreateEnded" });
    if (!c || !name) return;

    const fullPath = c.inDir ? `${c.inDir}/${name}` : name;
    try {
      if (c.kind === "dir") {
        await api.createSkillDir(c.skill, fullPath);
        toast.success(t("Folder created: {path}", { path: fullPath }));
        ensureExpanded(c.skill, fullPath);
      } else {
        await api.writeSkillFile(c.skill, fullPath, "");
        toast.success(t("File created: {path}", { path: fullPath }));
        setSelected({ skill: c.skill, path: fullPath });
        ensureExpanded(c.skill, c.inDir);
      }
      load();
    } catch (e) {
      toast.error(t("Create failed: {error}", { error: (e as Error).message }));
    }
  }

  function cancelCreate() {
    cancelRef.current = true;
    dispatch({ type: "inlineCreateEnded" });
  }

  async function deletePath(skill: string, path: string) {
    try {
      await api.deleteSkillPath(skill, path);
      toast.success(t("Deleted: {path}", { path }));
      // Deselects only when the deleted file is the one open.
      dispatch({ type: "pathDeleted", skill, path });
      load();
    } catch (e) {
      toast.error(t("Delete failed: {error}", { error: (e as Error).message }));
    }
  }

  async function deleteSkill(name: string) {
    try {
      await api.deleteSkill(name);
      toast.success(t("Skill deleted: {name}", { name }));
      // Deselects only when the deleted skill is the one open.
      dispatch({ type: "skillDeleted", skill: name });
      load();
    } catch (e) {
      toast.error(t("Delete failed: {error}", { error: (e as Error).message }));
    }
  }

  async function runPendingDelete() {
    const p = pendingDelete;
    if (!p) return;
    dispatch({ type: "request/started", key: "delete" });
    try {
      if (p.kind === "skill") await deleteSkill(p.skill);
      else await deletePath(p.skill, p.path);
    } finally {
      dispatch({ type: "request/finished", key: "delete" });
      setPendingDelete(null);
    }
  }

  async function saveFile() {
    if (!selected || selected.path === null) return;
    dispatch({ type: "request/started", key: "saveFile" });
    try {
      await api.writeSkillFile(selected.skill, selected.path, fileContent);
      toast.success(t("Saved"));
      dispatch({ type: "fileSaved" });
    } catch (e) {
      toast.error(t("Save failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "saveFile" });
    }
  }

  async function toggleSkillMcp(skillName: string, mcpName: string, mcpOn: boolean) {
    const next = mcpOn ? [...detailMcps, mcpName] : detailMcps.filter((n) => n !== mcpName);
    dispatch({ type: "detailMcpsSet", mcps: next });
    try {
      await api.updateSkillMeta(skillName, { mcps: next });
      toast.success(mcpOn ? t('Linked "{name}"', { name: mcpName }) : t('Unlinked "{name}"', { name: mcpName }));
      load();
    } catch (e) {
      // roll back on error
      dispatch({ type: "detailMcpsSet", mcps: detailMcps });
      toast.error(t("Operation failed: {error}", { error: (e as Error).message }));
    }
  }

  async function toggleVisibility(skillName: string, agentId: string, agentName: string) {
    const on = (visibility[skillName] ?? []).includes(agentId);
    try {
      await api.toggleSkillVisibility(agentId, skillName, !on);
      toast.success(
        on
          ? t('Revoked visibility to "{name}"', { name: agentName })
          : t('Granted visibility to "{name}"', { name: agentName }),
      );
      const ids = await api.skillVisibility(skillName);
      dispatch({ type: "visibilityLoaded", skill: skillName, ids });
    } catch (e) {
      toast.error(t("Operation failed: {error}", { error: (e as Error).message }));
    }
  }

  async function createNewSkill() {
    if (!newName.trim()) {
      toast.error(t("Please fill in the name"));
      return;
    }
    if (!newDesc.trim()) {
      toast.error(t("description is required"));
      return;
    }
    dispatch({ type: "request/started", key: "createSkill" });
    try {
      const name = newName.trim();
      await api.createSkill({
        name,
        description: newDesc.trim(),
        license: newLicense.trim() || undefined,
        compatibility: newCompat.trim() || undefined,
        mcps: newMcps.length ? newMcps : undefined,
        instructions: newInst.trim() || undefined,
      });
      // apply initial visibility (fire-and-forget per agent; best-effort)
      await Promise.all(newVisibility.map((id) => api.toggleSkillVisibility(id, name, true)));
      toast.success(t("Skill created"));
      dispatch({ type: "newSkillCreated" });
      load();
    } catch (e) {
      toast.error(t("Create failed: {error}", { error: (e as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "createSkill" });
    }
  }

  // ── Inline input JSX helper (NOT a React component — avoids remount on re-render) ──
  // Defined as a plain function returning JSX so React never sees a new component type.
  function inlineInputJSX(indent: number) {
    return (
      <div key="__inline_create__" className="flex items-center gap-1.5 py-0.5 pr-2" style={{ paddingLeft: indent }}>
        {creating?.kind === "dir" ? (
          <FolderIcon className="text-muted-foreground size-3.5 shrink-0" />
        ) : (
          <FileTextIcon className="text-muted-foreground size-3.5 shrink-0" />
        )}
        <Input
          ref={inlineRef}
          className="h-6 flex-1 px-1.5 py-0 font-mono text-xs"
          placeholder={creating?.kind === "dir" ? "folder-name" : "filename.py"}
          value={newEntryName}
          onChange={(e) => dispatch({ type: "inlineCreateNameChanged", name: e.target.value })}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              cancelRef.current = false;
              void commitCreate();
            }
            if (e.key === "Escape") cancelCreate();
          }}
          onBlur={() => {
            void commitCreate();
          }}
        />
      </div>
    );
  }

  // ── Recursive tree renderer ───────────────────────────────────────────────
  function renderTree(nodes: TreeNode[], skill: string, depth: number): React.ReactNode {
    // depth+1: the skill root sits at 6px (pl-1.5); its children indent one step
    // further in so the tree reads as nested under the skill folder.
    const baseIndent = 10 + (depth + 1) * 14;
    return nodes.map((node) => {
      if (node.type === "dir") {
        const key = `${skill}:${node.path}`;
        const open = expanded.has(key);
        return (
          <div key={node.path}>
            <div
              role="treeitem"
              aria-expanded={open}
              tabIndex={0}
              className="group hover:bg-muted/60 focus-visible:ring-ring/50 relative flex cursor-pointer items-center gap-1 rounded-md py-1 pr-1 text-sm transition-colors outline-none select-none focus-visible:ring-2"
              style={{ paddingLeft: baseIndent }}
              onClick={() => toggleExpanded(key)}
              onKeyDown={(e) => {
                if (e.target !== e.currentTarget || (e.key !== "Enter" && e.key !== " ")) return;
                e.preventDefault();
                toggleExpanded(key);
              }}
            >
              <ChevronRightIcon
                className={cn("text-muted-foreground size-3.5 shrink-0 transition-transform", open && "rotate-90")}
              />
              {open ? (
                <FolderOpenIcon className="text-muted-foreground size-3.5 shrink-0" />
              ) : (
                <FolderIcon className="text-muted-foreground size-3.5 shrink-0" />
              )}
              <span className="min-w-0 flex-1 truncate" title={node.path}>
                {node.name}
              </span>
              {/* Absolute so a long name can never push the actions out of view */}
              <span className="bg-card ring-border absolute inset-y-0.5 right-1 hidden items-center gap-0.5 rounded-md px-0.5 shadow-sm ring-1 group-focus-visible:flex group-hover:flex">
                <Button
                  size="icon"
                  variant="ghost"
                  className="size-5"
                  title={t("New file")}
                  onClick={(e) => {
                    e.stopPropagation();
                    startCreate(skill, node.path, "file");
                  }}
                >
                  <FilePlusIcon className="size-3 text-muted-foreground" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  className="size-5"
                  title={t("New folder")}
                  onClick={(e) => {
                    e.stopPropagation();
                    startCreate(skill, node.path, "dir");
                  }}
                >
                  <FolderPlusIcon className="size-3 text-muted-foreground" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  className="size-5"
                  title={t("Delete folder")}
                  onClick={(e) => {
                    e.stopPropagation();
                    setPendingDelete({ kind: "dir", skill, path: node.path });
                  }}
                >
                  <Trash2Icon className="size-3 text-destructive" />
                </Button>
              </span>
            </div>
            {open && (
              <>
                {renderTree(node.children, skill, depth + 1)}
                {creating?.skill === skill && creating.inDir === node.path && inlineInputJSX(baseIndent + 18)}
              </>
            )}
          </div>
        );
      }

      // file node
      const isSelected = selected?.skill === skill && selected.path === node.path;
      return (
        <div
          key={node.path}
          role="treeitem"
          aria-selected={isSelected}
          tabIndex={0}
          className={cn(
            "group focus-visible:ring-ring/50 relative flex cursor-pointer items-center gap-1.5 rounded-md py-1 pr-1 text-sm transition-colors outline-none select-none focus-visible:ring-2",
            isSelected ? "bg-accent text-accent-foreground" : "hover:bg-muted/60",
          )}
          style={{ paddingLeft: baseIndent + 18 }}
          onClick={() => setSelected({ skill, path: node.path })}
          onKeyDown={(e) => {
            if (e.target !== e.currentTarget || (e.key !== "Enter" && e.key !== " ")) return;
            e.preventDefault();
            setSelected({ skill, path: node.path });
          }}
        >
          <FileTextIcon className="text-muted-foreground size-3.5 shrink-0" />
          <span className="min-w-0 flex-1 truncate font-mono text-xs" title={node.path}>
            {node.name}
          </span>
          <span className="bg-card ring-border absolute inset-y-0.5 right-1 hidden items-center gap-0.5 rounded-md px-0.5 shadow-sm ring-1 group-focus-visible:flex group-hover:flex">
            <Button
              size="icon"
              variant="ghost"
              className="size-5"
              title={t("Delete file")}
              onClick={(e) => {
                e.stopPropagation();
                setPendingDelete({ kind: "file", skill, path: node.path });
              }}
            >
              <Trash2Icon className="size-3 text-destructive" />
            </Button>
          </span>
        </div>
      );
    });
  }

  const selectedSkill = selected ? (skills.find((s) => s.name === selected.skill) ?? null) : null;

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <PageHeader
        title={t("Skill")}
        description={t("Skill library · agentskills.io spec · visibility granted per agent")}
        actions={
          <>
            {/* Gap list: skills agents invoke by name but missing from the library — direct evidence of what to add. */}
            {missing.length > 0 && (
              <Popover>
                <PopoverTrigger asChild>
                  <Button size="sm" variant="outline">
                    <AlertTriangleIcon className="size-3.5 text-amber-500" />
                    {t("{count} missed calls", { count: missing.length })}
                  </Button>
                </PopoverTrigger>
                <PopoverContent align="end" className="w-80">
                  <p className="text-muted-foreground mb-2 text-xs">
                    {t("Skills agents invoke by name that do not exist in the library. Sorted by invocation count.")}
                  </p>
                  <div className="space-y-1">
                    {missing.map((m) => (
                      <div key={m.skill} className="flex items-center gap-2 text-sm">
                        <code className="min-w-0 flex-1 truncate font-mono text-xs" title={m.skill}>
                          {m.skill}
                        </code>
                        <span className="text-muted-foreground shrink-0 text-xs tabular-nums">
                          {t("{count} calls", { count: m.calls })}
                        </span>
                        <span className="text-muted-foreground shrink-0 text-xs">
                          {formatShortDateTime(m.last_used, { seconds: false, empty: t("Never called") })}
                        </span>
                      </div>
                    ))}
                  </div>
                </PopoverContent>
              </Popover>
            )}
            <input
              ref={uploadRef}
              type="file"
              accept=".zip,application/zip"
              className="hidden"
              onChange={onUploadPick}
            />
            <Button
              size="sm"
              variant="outline"
              disabled={uploading}
              onClick={() => uploadRef.current?.click()}
              title={t("Upload a .zip archive containing SKILL.md")}
            >
              <UploadIcon className="size-3.5" />
              {uploading ? t("Uploading…") : t("Upload archive")}
            </Button>
            <Button size="sm" onClick={() => dispatch({ type: "newSkillOpenChanged", open: true })}>
              <PlusIcon className="size-3.5" />
              {t("Create skill")}
            </Button>
          </>
        }
      />

      <div className="flex min-h-0 flex-1 gap-4">
        {/* ── left: skill library ── */}
        <Card className="flex w-64 shrink-0 flex-col gap-0 overflow-hidden py-0 xl:w-72">
          <div className="flex shrink-0 flex-col gap-2 border-b px-3 py-3">
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">{t("Skill library")}</span>
              <span className="bg-muted text-muted-foreground rounded-full px-2 py-0.5 text-[11px] leading-none font-medium tabular-nums">
                {filteredSkills.length}
              </span>
            </div>
            <div className="relative">
              <SearchIcon className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2" />
              <Input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t("Search")}
                aria-label={t("Search")}
                className="h-8 pr-7 pl-7 text-xs"
              />
              {query && (
                <button
                  type="button"
                  onClick={() => setQuery("")}
                  aria-label={t("Clear search")}
                  className="text-muted-foreground hover:text-foreground absolute top-1/2 right-2 -translate-y-1/2"
                >
                  <XIcon className="size-3.5" />
                </button>
              )}
            </div>
          </div>
          {/* Radix viewport wraps children in a display:table div that grows with
              content — force it to block so long names truncate instead of
              widening the rows past the sidebar. */}
          <ScrollArea className="min-h-0 flex-1 [&>[data-slot=scroll-area-viewport]>div]:!block">
            <div className="flex flex-col gap-0.5 p-2">
              {filteredSkills.map((s) => {
                const isOpen = expanded.has(s.name);
                const tree = buildTree(s.files);
                const isSkillSelected = selected?.skill === s.name && selected.path === null;
                return (
                  <div key={s.name}>
                    {/* skill root node */}
                    <div
                      role="treeitem"
                      aria-expanded={isOpen}
                      aria-selected={isSkillSelected}
                      tabIndex={0}
                      className={cn(
                        "group focus-visible:ring-ring/50 relative flex cursor-pointer items-center gap-1.5 rounded-lg py-1.5 pr-2 pl-1.5 text-sm transition-colors outline-none select-none focus-visible:ring-2",
                        isSkillSelected ? "bg-accent text-accent-foreground" : "hover:bg-muted/60",
                      )}
                      onClick={() => {
                        toggleExpanded(s.name);
                        setSelected({ skill: s.name, path: null });
                      }}
                      onKeyDown={(e) => {
                        if (e.target !== e.currentTarget || (e.key !== "Enter" && e.key !== " ")) return;
                        e.preventDefault();
                        toggleExpanded(s.name);
                        setSelected({ skill: s.name, path: null });
                      }}
                    >
                      <ChevronRightIcon
                        className={cn(
                          "text-muted-foreground size-3.5 shrink-0 transition-transform",
                          isOpen && "rotate-90",
                        )}
                      />
                      {isOpen ? (
                        <FolderOpenIcon className="text-primary size-4 shrink-0" />
                      ) : (
                        <FolderIcon className="text-primary size-4 shrink-0" />
                      )}
                      <span className="min-w-0 flex-1 truncate font-medium" title={s.name}>
                        {s.name}
                      </span>
                      {s.calls > 0 && (
                        <span
                          className="bg-muted text-muted-foreground shrink-0 rounded-full px-1.5 py-0.5 text-[10px] leading-none font-medium tabular-nums"
                          title={t("Called {count} times · last {time}", {
                            count: s.calls,
                            time: formatShortDateTime(s.last_used, { seconds: false, empty: t("Never called") }),
                          })}
                        >
                          {s.calls}
                        </span>
                      )}
                      <span className="bg-card ring-border absolute inset-y-1 right-1 hidden items-center gap-0.5 rounded-md px-0.5 shadow-sm ring-1 group-focus-visible:flex group-hover:flex">
                        <Button
                          size="icon"
                          variant="ghost"
                          className="size-5"
                          title={t("New file")}
                          onClick={(e) => {
                            e.stopPropagation();
                            startCreate(s.name, "", "file");
                          }}
                        >
                          <FilePlusIcon className="size-3 text-muted-foreground" />
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="size-5"
                          title={t("New folder")}
                          onClick={(e) => {
                            e.stopPropagation();
                            startCreate(s.name, "", "dir");
                          }}
                        >
                          <FolderPlusIcon className="size-3 text-muted-foreground" />
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="size-5"
                          title={t("Delete skill")}
                          onClick={(e) => {
                            e.stopPropagation();
                            setPendingDelete({ kind: "skill", skill: s.name });
                          }}
                        >
                          <Trash2Icon className="size-3 text-destructive" />
                        </Button>
                      </span>
                    </div>

                    {/* expanded: recursive file tree */}
                    {isOpen && (
                      <>
                        {renderTree(tree, s.name, 0)}
                        {creating?.skill === s.name && creating.inDir === "" && inlineInputJSX(24)}
                      </>
                    )}
                  </div>
                );
              })}

              {filteredSkills.length === 0 && (
                <div className="flex flex-col items-center gap-2 px-3 py-10 text-center">
                  <SearchIcon className="text-muted-foreground/50 size-5" />
                  <p className="text-muted-foreground text-xs">
                    {query.trim() ? t("No matching skills") : t('No skills yet — click "Create" to get started')}
                  </p>
                </div>
              )}
            </div>
          </ScrollArea>
        </Card>

        {/* ── right: overview / skill detail / file editor ── */}
        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          {!selected && (
            <div className="@container/skills scrollbar-soft flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto pr-1">
              <SkillsOverview
                skills={skills}
                missing={missing}
                onSelect={(name) => setSelected({ skill: name, path: null })}
              />
            </div>
          )}

          {selected && selected.path === null && selectedSkill && (
            <div className="@container/skills scrollbar-soft flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto pr-1">
              <div className="min-w-0 space-y-2">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="font-mono text-lg font-semibold break-all">{selectedSkill.name}</h2>
                  {selectedSkill.license && (
                    <Badge variant="outline" className="text-xs font-normal">
                      {t("License: {license}", { license: selectedSkill.license })}
                    </Badge>
                  )}
                  {selectedSkill.compatibility && (
                    <Badge variant="secondary" className="text-xs font-normal">
                      {selectedSkill.compatibility}
                    </Badge>
                  )}
                </div>
                {selectedSkill.description && (
                  <p className="text-muted-foreground max-w-3xl text-sm leading-relaxed">{selectedSkill.description}</p>
                )}
              </div>

              <div className="grid grid-cols-2 gap-3 @lg/skills:grid-cols-3">
                <StatCard
                  label={t("Total calls")}
                  value={selectedSkill.calls}
                  hint={
                    selectedSkill.usage_agents.length > 0
                      ? `${t("Called by:")} ${selectedSkill.usage_agents.join(", ")}`
                      : undefined
                  }
                  tone="sky"
                  icon={<ActivityIcon className="size-4" />}
                />
                <StatCard
                  label={t("Tasks covered")}
                  value={selectedSkill.tasks}
                  tone="primary"
                  icon={<LayersIcon className="size-4" />}
                />
                <StatCard
                  label={t("Last called")}
                  value={
                    <span className="text-lg">
                      {formatShortDateTime(selectedSkill.last_used, { seconds: false, empty: t("Never called") })}
                    </span>
                  }
                  tone="emerald"
                  icon={<ClockIcon className="size-4" />}
                />
              </div>

              <div className="grid items-start gap-4 @4xl/skills:grid-cols-[minmax(0,1fr)_20rem]">
                {/* config: linked MCP + visibility */}
                <div className="flex min-w-0 flex-col gap-4">
                  <Card>
                    <CardHeader>
                      <CardTitle className="flex items-center gap-2 text-base">
                        <PlugIcon className="text-muted-foreground size-4" />
                        {t("Linked MCP")}
                      </CardTitle>
                      <CardDescription>
                        {t("The selected MCP's tools are disclosed and unlocked only when the skill loads.")}
                      </CardDescription>
                    </CardHeader>
                    <CardContent>
                      {mcpOptions.length === 0 ? (
                        <p className="text-muted-foreground text-sm">
                          {t('No MCP servers yet; add one on the "MCP" page.')}
                        </p>
                      ) : (
                        <div className="grid gap-2 @lg/skills:grid-cols-2">
                          {mcpOptions.map((m) => (
                            <CheckOption
                              key={m.id}
                              id={`${optionPrefix}-mcp-${m.id}`}
                              checked={detailMcps.includes(m.name)}
                              onCheckedChange={(on) => toggleSkillMcp(selectedSkill.name, m.name, on)}
                            >
                              {m.name}
                            </CheckOption>
                          ))}
                        </div>
                      )}
                    </CardContent>
                  </Card>

                  <Card>
                    <CardHeader>
                      <CardTitle className="flex items-center gap-2 text-base">
                        <EyeIcon className="text-muted-foreground size-4" />
                        {t("Visibility (granted per agent)")}
                      </CardTitle>
                    </CardHeader>
                    <CardContent>
                      {agents.length === 0 ? (
                        <p className="text-muted-foreground text-sm">{t("(no agents)")}</p>
                      ) : (
                        <div className="grid gap-2 @lg/skills:grid-cols-2">
                          {agents.map((a) => (
                            <CheckOption
                              key={a.key}
                              id={`${optionPrefix}-agent-${a.id}`}
                              checked={(visibility[selectedSkill.name] ?? []).includes(a.id)}
                              onCheckedChange={() => toggleVisibility(selectedSkill.name, a.id, a.name)}
                            >
                              {a.name}
                            </CheckOption>
                          ))}
                        </div>
                      )}
                    </CardContent>
                  </Card>
                </div>

                {/* recent usage */}
                <Card>
                  <CardHeader>
                    <CardTitle className="flex items-center gap-2 text-base">
                      <HistoryIcon className="text-muted-foreground size-4" />
                      {t("Recent calls")}
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-3">
                    {usageLoading ? (
                      <p className="text-muted-foreground text-xs">{t("Loading call details…")}</p>
                    ) : usageCalls.length > 0 ? (
                      <div className="overflow-hidden rounded-lg border">
                        <div className="bg-muted/40 text-muted-foreground border-b px-3 py-1.5 text-xs font-medium">
                          {t("Last {count} calls", { count: usageCalls.length })}
                        </div>
                        <div className="scrollbar-soft max-h-72 divide-y overflow-y-auto">
                          {usageCalls.map((c, i) => (
                            <div key={`${c.ts}-${i}`} className="flex items-center gap-2 px-3 py-1.5 text-xs">
                              <span className="text-muted-foreground shrink-0 tabular-nums">
                                {formatShortDateTime(c.ts, { seconds: false, empty: t("Never called") })}
                              </span>
                              <Badge variant="outline" className="shrink-0 font-normal">
                                {c.agent_key || "—"}
                              </Badge>
                              <span className="text-muted-foreground ml-auto truncate">
                                {c.task_id > 0
                                  ? t("Task #{id}", { id: c.task_id })
                                  : c.session_id
                                    ? t("Chat session")
                                    : "—"}
                              </span>
                            </div>
                          ))}
                        </div>
                      </div>
                    ) : (
                      <p className="text-muted-foreground text-xs">{t("No call records yet.")}</p>
                    )}
                  </CardContent>
                </Card>
              </div>
            </div>
          )}

          {selected && selected.path !== null && (
            <Card className="flex min-h-0 flex-1 flex-col gap-0 overflow-hidden py-0">
              <div className="flex shrink-0 flex-wrap items-center gap-2 border-b px-4 py-2.5 text-xs">
                <FileTextIcon className="text-muted-foreground size-4 shrink-0" />
                <span className="font-medium">{selected.skill}</span>
                <span className="text-muted-foreground">/</span>
                <span className="text-muted-foreground min-w-0 flex-1 truncate font-mono" title={selected.path}>
                  {selected.path}
                </span>
                <Button size="sm" className="ml-auto" onClick={saveFile} disabled={!dirty || saving}>
                  {saving ? t("Saving…") : t("Save")}
                </Button>
              </div>
              {fileLoading ? (
                <div className="flex flex-1 items-center justify-center p-6">
                  <p className="text-muted-foreground text-xs">{t("Loading…")}</p>
                </div>
              ) : (
                <Textarea
                  className="field-sizing-fixed max-h-none min-h-0 flex-1 resize-none rounded-none border-0 bg-transparent px-4 py-3 font-mono text-xs shadow-none focus-visible:ring-0 dark:bg-transparent"
                  value={fileContent}
                  onChange={(e) => dispatch({ type: "fileEdited", content: e.target.value })}
                />
              )}
            </Card>
          )}
        </div>
      </div>

      {/* ── delete confirmation ── */}
      <AlertDialog
        open={!!pendingDelete}
        onOpenChange={(o) => {
          if (!o) setPendingDelete(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {pendingDelete?.kind === "skill" && t('Delete skill "{name}"?', { name: pendingDelete.skill })}
              {pendingDelete?.kind === "dir" && t('Delete folder "{path}"?', { path: pendingDelete.path })}
              {pendingDelete?.kind === "file" && t('Delete file "{path}"?', { path: pendingDelete.path })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {pendingDelete?.kind === "skill"
                ? t(
                    "This deletes all of the skill's files, MCP links and visibility config. This action cannot be undone.",
                  )
                : pendingDelete?.kind === "dir"
                  ? t("This also deletes all files under the folder. This action cannot be undone.")
                  : t("This action cannot be undone.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault();
                void runPendingDelete();
              }}
            >
              {deleting ? t("Deleting…") : t("Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* ── create skill dialog ── */}
      <Sheet open={newOpen} onOpenChange={(open) => dispatch({ type: "newSkillOpenChanged", open })}>
        <SheetContent side="right" className="flex w-full flex-col gap-0 data-[side=right]:sm:max-w-xl">
          <SheetHeader className="px-4 pt-4">
            <SheetTitle>{t("Create skill")}</SheetTitle>
          </SheetHeader>
          <Tabs defaultValue="basic" className="flex min-h-0 flex-1 flex-col">
            <TabsList className="mx-4 mt-3 shrink-0 justify-start">
              <TabsTrigger value="basic">{t("Basics")}</TabsTrigger>
              <TabsTrigger value="mcp">
                {t("Linked MCP")}
                {newMcps.length > 0 && (
                  <span className="ml-1.5 rounded-full bg-primary px-1.5 py-0.5 text-[10px] leading-none text-primary-foreground">
                    {newMcps.length}
                  </span>
                )}
              </TabsTrigger>
              <TabsTrigger value="visibility">
                {t("Visibility")}
                {newVisibility.length > 0 && (
                  <span className="ml-1.5 rounded-full bg-primary px-1.5 py-0.5 text-[10px] leading-none text-primary-foreground">
                    {newVisibility.length}
                  </span>
                )}
              </TabsTrigger>
            </TabsList>

            {/* basics */}
            <TabsContent
              value="basic"
              className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4 pt-4 data-[state=inactive]:hidden"
            >
              <div className="grid gap-1.5">
                <Label htmlFor="sk-name">
                  {t("Name")} <span className="text-destructive">*</span>
                </Label>
                <Input
                  id="sk-name"
                  placeholder="sqli-deepdive"
                  value={newName}
                  onChange={(e) => setNewField({ name: e.target.value })}
                />
                <p className="text-muted-foreground text-xs">
                  {t("Lowercase letters / digits / hyphens, 1–64 characters")}
                </p>
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor="sk-desc">
                  {t("Description")} <span className="text-destructive">*</span>
                </Label>
                <Textarea
                  id="sk-desc"
                  rows={2}
                  className="resize-none"
                  placeholder={t("What this skill does and when to use it.")}
                  value={newDesc}
                  onChange={(e) => setNewField({ desc: e.target.value })}
                />
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div className="grid gap-1.5">
                  <Label htmlFor="sk-license" className="text-muted-foreground text-xs">
                    license
                  </Label>
                  <Input
                    id="sk-license"
                    placeholder={t("MIT / Proprietary")}
                    value={newLicense}
                    onChange={(e) => setNewField({ license: e.target.value })}
                  />
                </div>
                <div className="grid gap-1.5">
                  <Label htmlFor="sk-compatibility" className="text-muted-foreground text-xs">
                    compatibility
                  </Label>
                  <Input
                    id="sk-compatibility"
                    placeholder={t("Requires sqlmap, python3")}
                    value={newCompat}
                    onChange={(e) => setNewField({ compat: e.target.value })}
                  />
                </div>
              </div>
              <div className="flex min-h-0 flex-1 flex-col gap-1.5">
                <Label htmlFor="sk-inst">
                  {t("Body")}{" "}
                  <span className="text-muted-foreground text-xs font-normal">
                    {t("(skeleton generated automatically when empty)")}
                  </span>
                </Label>
                <Textarea
                  id="sk-inst"
                  className="min-h-40 flex-1 resize-none font-mono text-sm leading-relaxed"
                  placeholder={t(
                    "## How to run\n\n1. Probe for errors first\n2. Distinguish blind injection types\n\nScripts go in the scripts/ directory.",
                  )}
                  value={newInst}
                  onChange={(e) => setNewField({ inst: e.target.value })}
                />
              </div>
            </TabsContent>

            {/* linked MCP */}
            <TabsContent value="mcp" className="overflow-y-auto px-4 pb-4 pt-4 data-[state=inactive]:hidden">
              <p className="mb-3 text-xs text-muted-foreground">
                {t("The selected MCP's tools are disclosed and unlocked only when the skill loads.")}
              </p>
              {mcpOptions.length === 0 ? (
                <p className="text-xs text-muted-foreground">{t('No MCP servers yet; add one on the "MCP" page.')}</p>
              ) : (
                <div className="grid gap-2 sm:grid-cols-2">
                  {mcpOptions.map((m) => (
                    <CheckOption
                      key={m.id}
                      id={`${optionPrefix}-new-mcp-${m.id}`}
                      checked={newMcps.includes(m.name)}
                      onCheckedChange={(on) => dispatch({ type: "newSkillMcpToggled", name: m.name, on })}
                    >
                      {m.name}
                    </CheckOption>
                  ))}
                </div>
              )}
            </TabsContent>

            {/* visibility */}
            <TabsContent value="visibility" className="overflow-y-auto px-4 pb-4 pt-4 data-[state=inactive]:hidden">
              <p className="mb-3 text-xs text-muted-foreground">
                {t("The selected agents will see this skill once it is created.")}
              </p>
              {agents.length === 0 ? (
                <p className="text-xs text-muted-foreground">{t("(no agents)")}</p>
              ) : (
                <div className="grid gap-2 sm:grid-cols-2">
                  {agents.map((a) => (
                    <CheckOption
                      key={a.key}
                      id={`${optionPrefix}-new-agent-${a.id}`}
                      checked={newVisibility.includes(a.id)}
                      onCheckedChange={(on) => dispatch({ type: "newSkillAgentToggled", id: a.id, on })}
                    >
                      {a.name}
                    </CheckOption>
                  ))}
                </div>
              )}
            </TabsContent>
          </Tabs>

          <SheetFooter className="flex-row justify-end gap-2 border-t px-4 py-3">
            <Button variant="outline" onClick={() => dispatch({ type: "newSkillOpenChanged", open: false })}>
              {t("Cancel")}
            </Button>
            <Button onClick={createNewSkill} disabled={creatingSkill}>
              {creatingSkill ? t("Creating…") : t("Create")}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
    </div>
  );
}
