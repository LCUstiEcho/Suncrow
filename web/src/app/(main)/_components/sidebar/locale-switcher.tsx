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
      size="icon"
      variant="ghost"
      className="text-muted-foreground hover:text-foreground font-medium text-xs"
      onClick={() => setLocale(next)}
      aria-label={`${t("Language")}: ${nextLabel}`}
      title={nextLabel}
    >
      {isChinese ? "EN" : "CN"}
    </Button>
  );
}
