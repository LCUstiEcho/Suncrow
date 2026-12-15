import { locale } from "@/i18n";

export function planeText(zh: string, en: string): string {
  return locale === "zh-CN" ? zh : en;
}
