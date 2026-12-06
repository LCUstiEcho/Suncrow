import { t } from "@/i18n";

import packageJson from "../../package.json";

const currentYear = new Date().getFullYear();

export const APP_CONFIG = {
  name: "Suncrow",
  tagline: t("Autonomous pentest"),
  version: packageJson.version,
  copyright: `© ${currentYear}, Suncrow.`,
  meta: {
    title: "Suncrow — Autonomous Penetration Testing Console",
    description: t("Console for the LLM-driven autonomous penetration testing system"),
  },
};
