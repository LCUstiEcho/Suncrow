"use client";

import { BanIcon } from "lucide-react";

import { t } from "@/i18n";

import { AssetInterceptPanel } from "./_components/asset-intercept-panel";

export default function AssetInterceptPage() {
  return (
    <div className="flex flex-1 flex-col gap-5 p-6">
      <div className="flex items-center gap-2.5">
        <BanIcon className="h-5 w-5 shrink-0" />
        <h1 className="text-lg font-semibold leading-tight">{t("Asset interception")}</h1>
      </div>
      <AssetInterceptPanel />
    </div>
  );
}
