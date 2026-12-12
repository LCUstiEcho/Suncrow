"use client";

import { useRouter } from "next/navigation";

import { FileDiff, Fingerprint, LibraryBig, Puzzle, Webhook } from "lucide-react";

import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { locale, t } from "@/i18n";

export type ScanResourceTab = "content" | "fingerprints" | "page-monitors" | "collectors" | "ingest-hooks";

const TABS = [
  { value: "content", url: "/scan/content", label: t("Content library"), icon: LibraryBig },
  { value: "fingerprints", url: "/scan/fingerprints", label: t("Fingerprints"), icon: Fingerprint },
  { value: "page-monitors", url: "/scan/page-monitors", label: t("Page monitors"), icon: FileDiff },
  {
    value: "collectors",
    url: "/scan/collectors",
    label: locale === "zh-CN" ? "采集插件" : "Collector plugins",
    icon: Puzzle,
  },
  {
    value: "ingest-hooks",
    url: "/scan/ingest-hooks",
    label: t("Asset ingest hooks"),
    icon: Webhook,
  },
] as const;

export function ScanResourcesTabs({ active }: { active: ScanResourceTab }) {
  const router = useRouter();

  return (
    <Tabs
      value={active}
      onValueChange={(value) => {
        const next = TABS.find((tab) => tab.value === value);
        if (next) router.push(next.url);
      }}
    >
      <TabsList aria-label={t("Config & monitoring")}>
        {TABS.map(({ value, label, icon: Icon }) => (
          <TabsTrigger key={value} value={value} className="gap-1.5 px-3 text-xs">
            <Icon className="size-3.5" />
            {label}
          </TabsTrigger>
        ))}
      </TabsList>
    </Tabs>
  );
}
