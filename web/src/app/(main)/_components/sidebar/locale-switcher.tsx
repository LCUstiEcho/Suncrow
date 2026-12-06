"use client";

import { Button } from "@/components/ui/button";
import { LOCALES, locale, setLocale, t } from "@/i18n";

// Quick bilingual shortcut for the header. The label shows the language you will
// switch to, so the current locale stays visible in the UI copy itself.
export function LocaleSwitcher() {
  const isChinese = locale === "zh-CN";
  const next = isChinese ? "en" : "zh-CN";
  const nextLabel = LOCALES.find((item) => item.code === next)?.label ?? next;

  return (
    <Button
      size="sm"
      variant="outline"
      className="h-9 min-w-10 px-2.5 font-medium text-xs"
      onClick={() => setLocale(next)}
      aria-label={`${t("Language")}: ${nextLabel}`}
      title={nextLabel}
    >
      {isChinese ? "EN" : "中文"}
    </Button>
  );
}
