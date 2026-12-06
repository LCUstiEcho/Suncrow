"use client";

import * as React from "react";

import {
  ArrowDownIcon,
  ArrowRightIcon,
  ArrowUpIcon,
  BoxesIcon,
  BracesIcon,
  CheckIcon,
  CircleAlertIcon,
  CopyIcon,
  FileCode2Icon,
  GitBranchIcon,
  LayersIcon,
  PlusIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  WorkflowIcon,
  WrenchIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ScanEnginePack, ScanProfile } from "@/lib/types";
import { cn } from "@/lib/utils";

import { JsonBlock, ScanTime } from "../_components/scan-shared";

type StageDefinition = {
  id: string;
  stage: string;
  engine: string;
  depends_on?: string[];
  input: string;
  batch_size?: number;
  params?: Record<string, unknown>;
};

type ProfileDefinition = {
  version: number;
  stages: StageDefinition[];
};

type EditableStage = {
  key: string;
  id: string;
  stage: string;
  engine: string;
  input: string;
  batchSize: string;
  dependsOn: string;
  params: string;
};

const INPUT_KINDS = ["root_domain", "subdomain", "host", "ip", "cidr", "http_url", "url", "service"];

const SEVERITY_PARAMS = { severity: ["low", "medium", "high", "critical"] };

// crypto.randomUUID is only available in secure contexts (https/localhost);
// it degrades when the UI is opened via IP + http.
function newStageKey(): string {
  return (
    globalThis.crypto?.randomUUID?.() ?? `stage-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
  );
}

const WORKFLOW_PRESETS: { id: string; label: string; stages: StageDefinition[] }[] = [
  {
    id: "web-baseline",
    label: "Web baseline",
    stages: [
      { id: "discovery", stage: "discovery", engine: "subfinder", input: "root_domain", batch_size: 1 },
      {
        id: "websites",
        stage: "websites",
        engine: "httpx",
        input: "subdomain",
        batch_size: 100,
        depends_on: ["discovery"],
      },
      {
        id: "vulnerability",
        stage: "vulnerability",
        engine: "nuclei",
        input: "http_url",
        batch_size: 50,
        depends_on: ["websites"],
        params: SEVERITY_PARAMS,
      },
    ],
  },
  {
    id: "web-deep",
    label: "Deep web",
    stages: [
      { id: "discovery", stage: "discovery", engine: "subfinder", input: "root_domain", batch_size: 1 },
      {
        id: "websites",
        stage: "websites",
        engine: "httpx",
        input: "subdomain",
        batch_size: 100,
        depends_on: ["discovery"],
      },
      { id: "crawl", stage: "crawl", engine: "katana", input: "http_url", batch_size: 50, depends_on: ["websites"] },
      {
        id: "vulnerability",
        stage: "vulnerability",
        engine: "nuclei",
        input: "http_url",
        batch_size: 50,
        depends_on: ["crawl"],
        params: SEVERITY_PARAMS,
      },
    ],
  },
  {
    id: "port-surface",
    label: "Port surface",
    stages: [
      { id: "ports", stage: "ports", engine: "naabu", input: "host", batch_size: 1 },
      { id: "services", stage: "services", engine: "nmap", input: "host", batch_size: 10, depends_on: ["ports"] },
    ],
  },
  {
    id: "domain-sweep",
    label: "Subdomain sweep",
    stages: [{ id: "discovery", stage: "discovery", engine: "subfinder", input: "root_domain", batch_size: 1 }],
  },
  {
    id: "full-surface",
    label: "Full surface",
    stages: [
      { id: "discovery", stage: "discovery", engine: "subfinder", input: "root_domain", batch_size: 1 },
      {
        id: "websites",
        stage: "websites",
        engine: "httpx",
        input: "subdomain",
        batch_size: 100,
        depends_on: ["discovery"],
      },
      { id: "ports", stage: "ports", engine: "naabu", input: "host", batch_size: 1, depends_on: ["websites"] },
      { id: "services", stage: "services", engine: "nmap", input: "host", batch_size: 10, depends_on: ["ports"] },
      {
        id: "vulnerability",
        stage: "vulnerability",
        engine: "nuclei",
        input: "http_url",
        batch_size: 50,
        depends_on: ["websites"],
        params: SEVERITY_PARAMS,
      },
    ],
  },
];

export default function ScanWorkflowsPage() {
  const [profiles, setProfiles] = React.useState<ScanProfile[]>([]);
  const [packs, setPacks] = React.useState<ScanEnginePack[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [createOpen, setCreateOpen] = React.useState(false);
  const [seed, setSeed] = React.useState<{ profile?: ScanProfile }>({});

  const load = React.useCallback(async () => {
    try {
      const [templateResp, packResp] = await Promise.all([api.scanTemplates(), api.scanEnginePacks()]);
      setProfiles(templateResp.templates ?? []);
      setPacks(packResp.engine_packs ?? []);
    } catch (err) {
      toast.error(t("Failed to load scan workflows: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  const groups = React.useMemo(() => {
    const out = new Map<string, ScanProfile[]>();
    for (const profile of profiles) {
      const list = out.get(profile.name) ?? [];
      list.push(profile);
      out.set(profile.name, list);
    }
    return [...out.entries()]
      .map(([name, versions]) => ({ name, versions: versions.sort((a, b) => b.version - a.version) }))
      .sort((a, b) => a.name.localeCompare(b.name));
  }, [profiles]);

  const enabledPacks = packs.filter((pack) => pack.enabled);
  const pinnedPacks = packs.filter((pack) => pack.image_digest.startsWith("sha256:"));

  return (
    <div className="p-4 md:p-6">
      <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 font-semibold text-xl">
            <WorkflowIcon className="size-5 text-primary" /> {t("Scan workflows")}
          </h1>
          <p className="mt-1 max-w-3xl text-muted-foreground text-sm">
            {t(
              "Workflows are versioned, structured Stage/Step definitions. They contain no shell commands; the scan node maps each engine and typed input to a hardened adapter.",
            )}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCwIcon className={loading ? "size-4 animate-spin" : "size-4"} />
          </Button>
          <Button
            size="sm"
            onClick={() => {
              setSeed({});
              setCreateOpen(true);
            }}
          >
            <PlusIcon className="size-4" /> {t("New workflow")}
          </Button>
        </div>
      </div>

      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard
          label={t("Workflows")}
          value={groups.length}
          detail={t("{count} versions", { count: profiles.length })}
          icon={<WorkflowIcon className="size-4" />}
        />
        <StatCard
          label={t("Engine packs")}
          value={packs.length}
          detail={t("{count} enabled", { count: enabledPacks.length })}
          icon={<BoxesIcon className="size-4" />}
        />
        <StatCard
          label={t("Pinned digests")}
          value={pinnedPacks.length}
          detail={t("sha256-locked images")}
          icon={<ShieldCheckIcon className="size-4" />}
        />
        <StatCard
          label={t("Stages")}
          value={profiles.reduce((sum, profile) => sum + definitionOf(profile).stages.length, 0)}
          detail={t("across all versions")}
          icon={<LayersIcon className="size-4" />}
        />
      </div>

      <Tabs defaultValue="workflows">
        <TabsList className="flex h-auto flex-wrap justify-start">
          <TabsTrigger value="workflows">
            {t("Workflows")} ({groups.length})
          </TabsTrigger>
          <TabsTrigger value="engines">
            {t("Engine packs")} ({packs.length})
          </TabsTrigger>
        </TabsList>

        <TabsContent value="workflows" className="mt-4">
          {loading ? (
            <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
              {[0, 1, 2, 3].map((i) => (
                <Skeleton key={i} className="h-64 rounded-xl" />
              ))}
            </div>
          ) : groups.length === 0 ? (
            <Card>
              <CardContent className="flex flex-col items-center gap-3 py-14 text-center">
                <WorkflowIcon className="size-10 text-muted-foreground/50" />
                <div>
                  <p className="font-medium">{t("No workflows yet")}</p>
                  <p className="mt-1 text-muted-foreground text-sm">
                    {t("Create a versioned workflow from structured stages.")}
                  </p>
                </div>
                <Button
                  onClick={() => {
                    setSeed({});
                    setCreateOpen(true);
                  }}
                >
                  <PlusIcon className="size-4" /> {t("New workflow")}
                </Button>
              </CardContent>
            </Card>
          ) : (
            <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
              {groups.map((group) => (
                <WorkflowGroup
                  key={group.name}
                  name={group.name}
                  versions={group.versions}
                  onNewVersion={(profile) => {
                    setSeed({ profile });
                    setCreateOpen(true);
                  }}
                />
              ))}
            </div>
          )}
        </TabsContent>

        <TabsContent value="engines" className="mt-4">
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="flex items-center gap-2 text-base">
                <WrenchIcon className="size-4" /> {t("Engine packs")}
              </CardTitle>
            </CardHeader>
            <CardContent>
              <p className="mb-3 text-muted-foreground text-xs">
                {t(
                  "Runtime only uses an enabled pack whose image is pinned by sha256 digest. An unpinned local development image must be explicitly allowed on the server.",
                )}
              </p>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("Engine")}</TableHead>
                    <TableHead>{t("Version")}</TableHead>
                    <TableHead>{t("Image")}</TableHead>
                    <TableHead>{t("Digest")}</TableHead>
                    <TableHead>{t("Enabled")}</TableHead>
                    <TableHead>{t("Created")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {packs.map((pack) => (
                    <TableRow key={pack.id}>
                      <TableCell>
                        <Badge variant="secondary" className="font-mono text-[10px]">
                          {pack.engine}
                        </Badge>
                      </TableCell>
                      <TableCell className="font-mono text-xs">{pack.version}</TableCell>
                      <TableCell className="max-w-[260px] truncate font-mono text-[10px]" title={pack.image}>
                        {pack.image}
                      </TableCell>
                      <TableCell>
                        <DigestBadge digest={pack.image_digest} />
                      </TableCell>
                      <TableCell>
                        <Badge variant={pack.enabled ? "default" : "secondary"} className="text-[10px]">
                          {pack.enabled ? t("Enabled") : t("Disabled")}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        <ScanTime value={pack.created_at} />
                      </TableCell>
                    </TableRow>
                  ))}
                  {!loading && packs.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={6} className="py-8 text-center text-muted-foreground text-sm">
                        {t("No engine packs configured.")}
                      </TableCell>
                    </TableRow>
                  )}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      <WorkflowDialog open={createOpen} onOpenChange={setCreateOpen} seed={seed.profile} onSaved={load} />
    </div>
  );
}

function StatCard({
  label,
  value,
  detail,
  icon,
}: {
  label: string;
  value: number;
  detail: string;
  icon: React.ReactNode;
}) {
  return (
    <Card className="py-3">
      <CardContent className="flex items-center justify-between px-4">
        <div className="min-w-0">
          <p className="text-muted-foreground text-xs">{label}</p>
          <p className="mt-1 font-semibold text-2xl tabular-nums">{value}</p>
          <p className="truncate text-[10px] text-muted-foreground">{detail}</p>
        </div>
        <div className="rounded-lg bg-muted p-2 text-muted-foreground">{icon}</div>
      </CardContent>
    </Card>
  );
}

function WorkflowGroup({
  name,
  versions,
  onNewVersion,
}: {
  name: string;
  versions: ScanProfile[];
  onNewVersion: (profile: ScanProfile) => void;
}) {
  const [selectedID, setSelectedID] = React.useState(String(versions[0]?.id ?? ""));
  const [viewOpen, setViewOpen] = React.useState(false);
  const selected = versions.find((version) => String(version.id) === selectedID) ?? versions[0];
  const def = definitionOf(selected);

  return (
    <Card>
      <CardHeader className="gap-2 pb-2">
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0">
            <CardTitle className="truncate text-base">{name}</CardTitle>
            <p className="mt-1 line-clamp-2 text-muted-foreground text-xs">
              {selected?.description || t("No description")}
            </p>
          </div>
          <Badge variant={selected?.enabled ? "default" : "secondary"} className="text-[10px]">
            {selected?.enabled ? t("Enabled") : t("Disabled")}
          </Badge>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <select
            className="h-7 rounded-md border bg-background px-2 font-mono text-[10px]"
            value={selectedID}
            onChange={(event) => setSelectedID(event.target.value)}
            aria-label={t("Workflow version")}
          >
            {versions.map((version) => (
              <option key={version.id} value={version.id}>
                v{version.version} · #{version.id}
              </option>
            ))}
          </select>
          <span className="text-[10px] text-muted-foreground">
            {t("Updated")} <ScanTime value={selected?.updated_at} />
          </span>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex gap-2 overflow-x-auto pb-1">
          {def.stages.length === 0 ? (
            <span className="text-muted-foreground text-xs">{t("No stages defined.")}</span>
          ) : (
            stageWaves(def.stages).map((wave, waveIndex) => (
              <React.Fragment key={wave[0]?.id ?? waveIndex}>
                {waveIndex > 0 && <ArrowRightIcon className="mt-5 size-3 shrink-0 text-muted-foreground/50" />}
                <div className="min-w-28 space-y-1.5">
                  <p className="text-[9px] text-muted-foreground uppercase tracking-wide">
                    {t("Wave {index}", { index: waveIndex + 1 })}
                  </p>
                  {wave.map((stage) => (
                    <div
                      key={stage.id}
                      className={cn("rounded-md border px-2 py-1", waveIndex === 0 && "border-primary/30 bg-primary/5")}
                    >
                      <p className="truncate font-medium text-[10px]">{stage.stage}</p>
                      <p className="truncate font-mono text-[9px] text-muted-foreground">{stage.engine}</p>
                      {stage.depends_on?.length ? (
                        <p
                          className="mt-0.5 truncate text-[8px] text-muted-foreground"
                          title={stage.depends_on.join(", ")}
                        >
                          ← {stage.depends_on.join(", ")}
                        </p>
                      ) : null}
                    </div>
                  ))}
                </div>
              </React.Fragment>
            ))
          )}
        </div>
        <div className="flex flex-wrap items-center justify-end gap-1 border-t pt-2">
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={() => setViewOpen(true)}>
            <BracesIcon className="size-3.5" /> {t("View definition")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            className="h-7 px-2 text-xs"
            onClick={() => selected && onNewVersion(selected)}
          >
            <GitBranchIcon className="size-3.5" /> {t("New version")}
          </Button>
        </div>
      </CardContent>

      <Dialog open={viewOpen} onOpenChange={setViewOpen}>
        <DialogContent className="max-h-[88vh] max-w-4xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t("{name} v{version}", { name, version: selected?.version ?? 0 })}</DialogTitle>
            <DialogDescription>
              {t("The definition is immutable for running jobs. Saving an edit creates a new version.")}
            </DialogDescription>
          </DialogHeader>
          <DefinitionView definition={def} />
        </DialogContent>
      </Dialog>
    </Card>
  );
}

function DefinitionView({ definition }: { definition: ProfileDefinition }) {
  return (
    <Tabs defaultValue="structured">
      <TabsList className="flex h-auto flex-wrap justify-start">
        <TabsTrigger value="structured">{t("Structured")}</TabsTrigger>
        <TabsTrigger value="json">JSON</TabsTrigger>
        <TabsTrigger value="yaml">YAML</TabsTrigger>
      </TabsList>
      <TabsContent value="structured" className="mt-3 space-y-2">
        {definition.stages.map((stage, index) => (
          <div key={stage.id} className="rounded-lg border p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="flex size-5 items-center justify-center rounded-full bg-muted font-mono text-[10px]">
                {index + 1}
              </span>
              <span className="font-medium text-sm">{stage.stage}</span>
              <Badge variant="secondary" className="font-mono text-[10px]">
                {stage.engine}
              </Badge>
              <Badge variant="outline" className="font-mono text-[10px]">
                {stage.input}
              </Badge>
            </div>
            <p className="mt-2 font-mono text-[10px] text-muted-foreground">
              id={stage.id}
              {stage.depends_on?.length ? ` · depends_on=${stage.depends_on.join(",")}` : ""}
              {stage.batch_size ? ` · batch_size=${stage.batch_size}` : ""}
            </p>
            {stage.params && Object.keys(stage.params).length > 0 && (
              <JsonBlock value={stage.params} className="mt-2 max-h-40" />
            )}
          </div>
        ))}
      </TabsContent>
      <TabsContent value="json" className="mt-3">
        <JsonBlock value={definition} className="max-h-[55vh]" />
      </TabsContent>
      <TabsContent value="yaml" className="mt-3">
        <pre className="max-h-[55vh] overflow-auto rounded-md border bg-muted/30 p-3 font-mono text-[10px] leading-relaxed">
          {toYaml(definition)}
        </pre>
      </TabsContent>
    </Tabs>
  );
}

function WorkflowDialog({
  open,
  onOpenChange,
  seed,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  seed?: ScanProfile;
  onSaved: () => Promise<void>;
}) {
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [enabled, setEnabled] = React.useState(true);
  const [stages, setStages] = React.useState<EditableStage[]>([]);
  const [busy, setBusy] = React.useState(false);
  const [copied, setCopied] = React.useState(false);
  const [preset, setPreset] = React.useState("web-baseline");

  React.useEffect(() => {
    if (!open) return;
    const seedDef = seed ? definitionOf(seed) : null;
    setName(seed ? seed.name : "");
    setDescription(seed?.description ?? "");
    setEnabled(seed?.enabled ?? true);
    setStages((seedDef && seedDef.stages.length ? seedDef.stages : defaultStages()).map(toEditableStage));
    setPreset(seed ? "" : "web-baseline");
    setCopied(false);
  }, [open, seed]);

  const preview = React.useMemo(() => {
    try {
      return buildDefinition(stages);
    } catch {
      return { version: 1, stages: [] };
    }
  }, [stages]);

  const updateStage = (key: string, patch: Partial<EditableStage>) => {
    setStages((current) => current.map((stage) => (stage.key === key ? { ...stage, ...patch } : stage)));
  };

  const addStage = () => {
    setStages((current) => [
      ...current,
      {
        key: newStageKey(),
        id: `stage-${current.length + 1}`,
        stage: "",
        engine: "",
        input: "subdomain",
        batchSize: "50",
        dependsOn: current.at(-1)?.id ?? "",
        params: "",
      },
    ]);
  };

  const removeStage = (key: string) => {
    setStages((current) => current.filter((stage) => stage.key !== key));
  };

  const moveStage = (key: string, delta: -1 | 1) => {
    setStages((current) => {
      const index = current.findIndex((stage) => stage.key === key);
      const target = index + delta;
      if (index < 0 || target < 0 || target >= current.length) return current;
      const next = [...current];
      [next[index], next[target]] = [next[target], next[index]];
      return next;
    });
  };

  const applyPreset = (id: string) => {
    setPreset(id);
    const found = WORKFLOW_PRESETS.find((item) => item.id === id);
    if (!found) return;
    setStages(found.stages.map(toEditableStage));
    if (!name.trim()) setName(found.label);
  };

  const submit = async () => {
    if (!name.trim()) {
      toast.error(t("Workflow name is required"));
      return;
    }
    if (stages.length === 0) {
      toast.error(t("Add at least one stage"));
      return;
    }
    let definition: ProfileDefinition;
    try {
      definition = buildDefinition(stages);
    } catch (err) {
      toast.error((err as Error).message);
      return;
    }
    setBusy(true);
    try {
      await api.scanCreateTemplate({
        name: name.trim(),
        description: description.trim(),
        definition: definition as unknown as Record<string, unknown>,
        enabled,
      });
      toast.success(seed ? t("New workflow version created") : t("Workflow created"));
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(t("Create workflow failed: {error}", { error: (err as Error).message }));
    } finally {
      setBusy(false);
    }
  };

  const copyDefinition = async () => {
    try {
      await navigator.clipboard.writeText(JSON.stringify(preview, null, 2));
      setCopied(true);
      toast.success(t("Definition copied"));
      window.setTimeout(() => setCopied(false), 1500);
    } catch (err) {
      toast.error(t("Copy failed: {error}", { error: (err as Error).message }));
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[92vh] max-w-5xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {seed ? t("Create new version of {name}", { name: seed.name }) : t("New scan workflow")}
          </DialogTitle>
          <DialogDescription>
            {t(
              "Define structured stages only. Stage IDs and dependencies are validated on the server; edits create a new immutable version.",
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="grid gap-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="grid gap-1.5">
              <Label>{t("Name")}</Label>
              <Input value={name} onChange={(event) => setName(event.target.value)} />
            </div>
            <div className="grid gap-1.5">
              <Label>{t("Description")}</Label>
              <Input value={description} onChange={(event) => setDescription(event.target.value)} />
            </div>
          </div>

          {!seed && (
            <div className="grid gap-1.5">
              <Label>{t("Start from template")}</Label>
              <div className="flex flex-wrap gap-1">
                {WORKFLOW_PRESETS.map((item) => (
                  <Button
                    key={item.id}
                    type="button"
                    variant={preset === item.id ? "default" : "outline"}
                    size="sm"
                    className="h-7 text-xs"
                    onClick={() => applyPreset(item.id)}
                  >
                    {t(item.label)}
                  </Button>
                ))}
              </div>
              <p className="text-[10px] text-muted-foreground">
                {t(
                  "Templates fill the stage list; every field stays editable and saving creates a versioned workflow.",
                )}
              </p>
            </div>
          )}

          <div className="flex items-center justify-between gap-2">
            <div>
              <p className="font-medium text-sm">{t("Stages")}</p>
              <p className="text-[10px] text-muted-foreground">{t("Each row becomes one Stage/Step in the job.")}</p>
            </div>
            <div className="flex items-center gap-2">
              <label className="flex items-center gap-2 text-xs">
                <input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />
                {t("Enabled")}
              </label>
              <Button variant="outline" size="sm" onClick={addStage}>
                <PlusIcon className="size-4" /> {t("Add stage")}
              </Button>
            </div>
          </div>

          <div className="space-y-2">
            {stages.map((stage, index) => (
              <div key={stage.key} className="rounded-lg border p-3">
                <div className="mb-2 flex items-center justify-between">
                  <span className="font-medium text-xs">{t("Stage {index}", { index: index + 1 })}</span>
                  <div className="flex items-center gap-1">
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-6 w-6 p-0"
                      onClick={() => moveStage(stage.key, -1)}
                      disabled={index === 0}
                      aria-label={t("Move stage up")}
                    >
                      <ArrowUpIcon className="size-3" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-6 w-6 p-0"
                      onClick={() => moveStage(stage.key, 1)}
                      disabled={index === stages.length - 1}
                      aria-label={t("Move stage down")}
                    >
                      <ArrowDownIcon className="size-3" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-6 px-2 text-destructive text-xs"
                      onClick={() => removeStage(stage.key)}
                      disabled={stages.length === 1}
                    >
                      {t("Remove")}
                    </Button>
                  </div>
                </div>
                <div className="grid gap-2 md:grid-cols-6">
                  <Field label={t("ID")}>
                    <Input
                      value={stage.id}
                      onChange={(event) => updateStage(stage.key, { id: event.target.value })}
                      className="h-8 font-mono text-xs"
                    />
                  </Field>
                  <Field label={t("Stage")}>
                    <Input
                      value={stage.stage}
                      onChange={(event) => updateStage(stage.key, { stage: event.target.value })}
                      className="h-8 text-xs"
                      placeholder="discovery"
                    />
                  </Field>
                  <Field label={t("Engine")}>
                    <Input
                      value={stage.engine}
                      onChange={(event) => updateStage(stage.key, { engine: event.target.value })}
                      className="h-8 font-mono text-xs"
                      placeholder="subfinder"
                    />
                  </Field>
                  <Field label={t("Input")}>
                    <select
                      className="h-8 w-full rounded-md border bg-background px-2 font-mono text-xs"
                      value={stage.input}
                      onChange={(event) => updateStage(stage.key, { input: event.target.value })}
                    >
                      {INPUT_KINDS.map((input) => (
                        <option key={input} value={input}>
                          {input}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field label={t("Batch size")}>
                    <Input
                      type="number"
                      min={1}
                      value={stage.batchSize}
                      onChange={(event) => updateStage(stage.key, { batchSize: event.target.value })}
                      className="h-8 text-xs"
                    />
                  </Field>
                  <Field label={t("Depends on")}>
                    <Input
                      value={stage.dependsOn}
                      onChange={(event) => updateStage(stage.key, { dependsOn: event.target.value })}
                      className="h-8 font-mono text-xs"
                      placeholder="discovery"
                    />
                  </Field>
                </div>
                <Field label={t("Params JSON")} className="mt-2">
                  <Textarea
                    value={stage.params}
                    onChange={(event) => updateStage(stage.key, { params: event.target.value })}
                    rows={3}
                    className="font-mono text-xs"
                    placeholder={'{\n  "severity": ["low", "medium", "high", "critical"]\n}'}
                  />
                </Field>
              </div>
            ))}
          </div>

          <div className="rounded-lg border bg-muted/20 p-3">
            <div className="mb-2 flex items-center justify-between gap-2">
              <p className="flex items-center gap-1.5 font-medium text-xs">
                <FileCode2Icon className="size-3.5" /> {t("Definition preview")}
              </p>
              <Button variant="outline" size="sm" className="h-7 px-2 text-xs" onClick={() => void copyDefinition()}>
                {copied ? <CheckIcon className="size-3.5" /> : <CopyIcon className="size-3.5" />} {t("Copy JSON")}
              </Button>
            </div>
            <pre className="max-h-64 overflow-auto rounded-md bg-background/60 p-2 font-mono text-[10px]">
              {JSON.stringify(preview, null, 2)}
            </pre>
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={busy}>
            {busy ? t("Saving…") : seed ? t("Create version") : t("Create workflow")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function Field({ label, className, children }: { label: string; className?: string; children: React.ReactNode }) {
  return (
    <div className={cn("grid gap-1", className)}>
      <span className="text-[9px] text-muted-foreground uppercase tracking-wide">{label}</span>
      {children}
    </div>
  );
}

function DigestBadge({ digest }: { digest: string }) {
  const pinned = digest.startsWith("sha256:");
  return (
    <div className="flex items-center gap-1.5">
      {pinned ? (
        <ShieldCheckIcon className="size-3 text-emerald-500" />
      ) : (
        <CircleAlertIcon className="size-3 text-amber-500" />
      )}
      <span
        className={cn("max-w-[180px] truncate font-mono text-[10px]", !pinned && "text-amber-600 dark:text-amber-400")}
      >
        {digest || "—"}
      </span>
    </div>
  );
}

function definitionOf(profile: ScanProfile | undefined): ProfileDefinition {
  if (!profile) return { version: 1, stages: [] };
  const raw = profile.definition as Partial<ProfileDefinition> | undefined;
  const stages = Array.isArray(raw?.stages) ? raw.stages : [];
  return { version: Number(raw?.version) || 1, stages };
}

// stageWaves groups stages by dependency depth so the card view reads as a DAG
// instead of a flat list. Missing or unknown dependencies fall back to wave 0.
function stageWaves(stages: StageDefinition[]): StageDefinition[][] {
  const byID = new Map(stages.map((stage) => [stage.id, stage]));
  const depth = new Map<string, number>();
  const resolve = (id: string, visiting: Set<string>): number => {
    const cached = depth.get(id);
    if (cached != null) return cached;
    if (visiting.has(id)) return 0;
    const stage = byID.get(id);
    if (!stage) return 0;
    visiting.add(id);
    const deps = stage.depends_on ?? [];
    const level = deps.length === 0 ? 0 : 1 + Math.max(...deps.map((dep) => resolve(dep, visiting)));
    visiting.delete(id);
    depth.set(id, level);
    return level;
  };
  for (const stage of stages) resolve(stage.id, new Set());
  const max = Math.max(0, ...depth.values());
  const waves: StageDefinition[][] = Array.from({ length: max + 1 }, () => []);
  for (const stage of stages) waves[depth.get(stage.id) ?? 0].push(stage);
  return waves;
}

function defaultStages(): StageDefinition[] {
  return [
    { id: "discovery", stage: "discovery", engine: "subfinder", input: "root_domain", batch_size: 1 },
    {
      id: "websites",
      stage: "websites",
      engine: "httpx",
      input: "subdomain",
      batch_size: 100,
      depends_on: ["discovery"],
    },
    {
      id: "vulnerability",
      stage: "vulnerability",
      engine: "nuclei",
      input: "http_url",
      batch_size: 50,
      depends_on: ["websites"],
      params: { severity: ["low", "medium", "high", "critical"] },
    },
  ];
}

function toEditableStage(stage: StageDefinition): EditableStage {
  return {
    key: newStageKey(),
    id: stage.id,
    stage: stage.stage,
    engine: stage.engine,
    input: stage.input,
    batchSize: String(stage.batch_size ?? 1),
    dependsOn: (stage.depends_on ?? []).join(", "),
    params: stage.params && Object.keys(stage.params).length > 0 ? JSON.stringify(stage.params, null, 2) : "",
  };
}

function buildDefinition(stages: EditableStage[]): ProfileDefinition {
  const ids = new Set<string>();
  const out: StageDefinition[] = stages.map((stage, index) => {
    const id = stage.id.trim();
    const stageName = stage.stage.trim();
    const engine = stage.engine.trim();
    if (!id) throw new Error(t("Stage {index}: ID is required", { index: index + 1 }));
    if (ids.has(id)) throw new Error(t("Stage {index}: duplicate ID {id}", { index: index + 1, id }));
    ids.add(id);
    if (!stageName) throw new Error(t("Stage {index}: name is required", { index: index + 1 }));
    if (!engine) throw new Error(t("Stage {index}: engine is required", { index: index + 1 }));
    const batchSize = Number(stage.batchSize) || 1;
    const dependsOn = stage.dependsOn
      .split(",")
      .map((value) => value.trim())
      .filter(Boolean);
    let params: Record<string, unknown> | undefined;
    if (stage.params.trim()) {
      try {
        params = JSON.parse(stage.params) as Record<string, unknown>;
      } catch {
        throw new Error(t("Stage {index}: params must be valid JSON", { index: index + 1 }));
      }
    }
    return {
      id,
      stage: stageName,
      engine,
      input: stage.input,
      batch_size: batchSize,
      ...(dependsOn.length > 0 ? { depends_on: dependsOn } : {}),
      ...(params && Object.keys(params).length > 0 ? { params } : {}),
    };
  });
  return { version: 1, stages: out };
}

function toYaml(value: unknown, indent = 0): string {
  const pad = " ".repeat(indent);
  if (value === null || value === undefined) return "null";
  if (typeof value !== "object") return JSON.stringify(value);
  if (Array.isArray(value)) {
    if (value.length === 0) return "[]";
    return value
      .map((item) => {
        if (item && typeof item === "object" && !Array.isArray(item)) {
          const body = toYaml(item, indent + 2);
          return `${pad}- ${body.trimStart()}`;
        }
        return `${pad}- ${toYaml(item, indent + 2)}`;
      })
      .join("\n");
  }
  const entries = Object.entries(value as Record<string, unknown>);
  if (entries.length === 0) return "{}";
  return entries
    .map(([key, item]) => {
      if (item && typeof item === "object") {
        return `${pad}${key}:\n${toYaml(item, indent + 2)}`;
      }
      return `${pad}${key}: ${toYaml(item, indent + 2)}`;
    })
    .join("\n");
}
