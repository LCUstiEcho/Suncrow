"use client";

import * as React from "react";

import { Loader2Icon, PlusIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { t } from "@/i18n";
import { api } from "@/lib/api";

import type { LLMProfileGroup } from "../_state/profile-groups";

export function AddKeyDialog({
  group,
  takenNames,
  open,
  onOpenChange,
  onAdded,
}: {
  group: LLMProfileGroup | null;
  takenNames: string[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onAdded: (id: string) => void;
}) {
  const source = group?.profiles[0];
  const [name, setName] = React.useState("");
  const [apiKey, setApiKey] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!open || !group) return;
    setName(t("Key {n}", { n: group.profiles.length + 1 }));
    setApiKey("");
    setBusy(false);
  }, [open, group]);

  if (!group || !source) return null;

  const keyOptional = source.format === "ollama";
  const keyPlaceholder = source.api_key_hint ? source.api_key_hint : "sk-…";

  async function submit() {
    if (!source || busy) return;
    if (!name.trim()) {
      toast.error(t("Key name is required"));
      return;
    }
    if (!apiKey.trim() && !keyOptional) {
      toast.error(t("API Key is required"));
      return;
    }
    setBusy(true);
    try {
      const used = new Set(takenNames.map((value) => value.trim().toLowerCase()));
      const base = `${group.name} · ${name.trim()}`;
      let storedName = base;
      for (let suffix = 2; used.has(storedName.toLowerCase()) && suffix < 100; suffix++) {
        storedName = `${base} (${suffix})`;
      }
      const result = await api.testLLM(
        source.format,
        source.model,
        source.base_url ?? "",
        apiKey.trim(),
        source.proxy ?? "",
        source.thinking_type ?? "",
        source.reasoning_effort ?? "",
        Number(source.id),
        source.streaming ?? true,
        source.session_header_key ?? "",
        source.user_agent ?? "",
        "",
        source.max_tokens_field ?? "",
        "agent",
      );
      if (!result.ok) {
        toast.error(t("Agent test failed: {error}", { error: result.error ?? t("unknown") }));
        return;
      }
      const { id } = await api.addLLMProfileKey(source.id, {
        name: storedName,
        api_key: apiKey.trim(),
        priority: source.priority ?? 0,
        pool_exclude: source.pool_exclude ?? false,
      });
      toast.success(t("Key added: {name}", { name: name.trim() }));
      onAdded(String(id));
      onOpenChange(false);
    } catch (error) {
      toast.error(t("Add key failed: {error}", { error: (error as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader className="text-left">
          <DialogTitle className="flex items-center gap-2">
            <PlusIcon className="size-4" />
            {t("Add key")}
          </DialogTitle>
          <DialogDescription>
            {t("This key inherits the provider, model and network settings. Only the name and key are new.")}
          </DialogDescription>
        </DialogHeader>

        <div className="grid gap-4">
          <div className="rounded-lg border bg-muted/20 px-3 py-2 text-sm">
            <div className="font-medium">{group.name}</div>
            <div className="truncate font-mono text-muted-foreground text-xs">{source.model}</div>
          </div>

          <div className="grid gap-2">
            <Label htmlFor="new-key-name">{t("Key name")}</Label>
            <Input
              id="new-key-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              autoComplete="off"
            />
          </div>

          <div className="grid gap-2">
            <Label htmlFor="new-key-value">API Key</Label>
            <Input
              id="new-key-value"
              type="password"
              value={apiKey}
              placeholder={keyOptional ? t("optional — local servers can run without a key") : keyPlaceholder}
              onChange={(event) => setApiKey(event.target.value)}
              autoComplete="new-password"
              spellCheck={false}
              data-1p-ignore="true"
              data-lpignore="true"
              onKeyDown={(event) => {
                if (event.key === "Enter") void submit();
              }}
            />
          </div>

          <Button type="button" disabled={busy} onClick={() => void submit()}>
            {busy ? <Loader2Icon className="animate-spin" /> : <PlusIcon />}
            {busy ? t("Testing…") : t("Test agent & add")}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
