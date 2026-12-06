import { t } from "@/i18n";

export const THEME_MODE_OPTIONS = [
  { label: t("Light"), value: "light" },
  { label: t("Dark"), value: "dark" },
  { label: t("System"), value: "system" },
] as const;

export const THEME_MODE_VALUES = THEME_MODE_OPTIONS.map((o) => o.value);
export type ThemeMode = (typeof THEME_MODE_VALUES)[number];
export type ResolvedThemeMode = "light" | "dark";

// --- generated:themePresets:start ---

export const THEME_PRESET_OPTIONS = [
  {
    label: "Suncrow Mono",
    value: "default",
    primary: {
      light: "oklch(0.205 0 0)",
      dark: "oklch(0.922 0 0)",
    },
  },
  {
    label: "Suncrow Aurora",
    value: "neon",
    primary: {
      light: "#00685f",
      dark: "#54eccd",
    },
  },
  {
    label: "Suncrow Citrus",
    value: "tangerine",
    primary: {
      light: "oklch(0.64 0.17 36.44)",
      dark: "oklch(0.64 0.17 36.44)",
    },
  },
  {
    label: "Suncrow Cyan",
    value: "suncrow-cyan",
    primary: {
      light: "#0e7490",
      dark: "#2dd4e8",
    },
  },
  {
    label: "Suncrow Dawn",
    value: "suncrow-dawn",
    primary: {
      light: "#a83252",
      dark: "#f29aaf",
    },
  },
  {
    label: "Suncrow Dusk",
    value: "suncrow-dusk",
    primary: {
      light: "#4d55c7",
      dark: "#a7a5ff",
    },
  },
  {
    label: "Suncrow Ember",
    value: "suncrow-ember",
    primary: {
      light: "#a33a22",
      dark: "#f0976b",
    },
  },
  {
    label: "Suncrow Gold",
    value: "suncrow-gold",
    primary: {
      light: "#9a5a08",
      dark: "#e8ad58",
    },
  },
  {
    label: "Suncrow Iris",
    value: "soft-pop",
    primary: {
      light: "oklch(0.5106 0.2301 276.9656)",
      dark: "oklch(0.6801 0.1583 276.9349)",
    },
  },
  {
    label: "Suncrow Jade",
    value: "suncrow-jade",
    primary: {
      light: "#2e6b4e",
      dark: "#77c99c",
    },
  },
  {
    label: "Suncrow Signal",
    value: "brutalist",
    primary: {
      light: "oklch(0.6489 0.237 26.9728)",
      dark: "oklch(0.7044 0.1872 23.1858)",
    },
  },
] as const;

export const THEME_PRESET_VALUES = THEME_PRESET_OPTIONS.map((p) => p.value);

export type ThemePreset = (typeof THEME_PRESET_OPTIONS)[number]["value"];

// --- generated:themePresets:end ---
