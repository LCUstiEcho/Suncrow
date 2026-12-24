import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = join(dirname(fileURLToPath(import.meta.url)), "..");
const presetDir = join(webRoot, "src/styles/presets");
const globalsPath = join(webRoot, "src/app/globals.css");
const familyPath = join(webRoot, "src/styles/suncrow-family.css");
const loginPath = join(webRoot, "src/styles/login.css");
const themeSourcePath = join(webRoot, "src/lib/preferences/theme.ts");
const bootSourcePath = join(webRoot, "src/scripts/theme-boot.tsx");

const REQUIRED_TOKENS = [
  "background",
  "foreground",
  "card",
  "card-foreground",
  "popover",
  "popover-foreground",
  "primary",
  "primary-foreground",
  "secondary",
  "secondary-foreground",
  "muted",
  "muted-foreground",
  "accent",
  "accent-foreground",
  "destructive",
  "border",
  "input",
  "ring",
  "chart-1",
  "chart-2",
  "chart-3",
  "chart-4",
  "chart-5",
  "sidebar",
  "sidebar-foreground",
  "sidebar-primary",
  "sidebar-primary-foreground",
  "sidebar-accent",
  "sidebar-accent-foreground",
  "sidebar-border",
  "sidebar-ring",
];

const CONTRAST_PAIRS = [
  ["foreground", "background"],
  ["card-foreground", "card"],
  ["popover-foreground", "popover"],
  ["primary-foreground", "primary"],
  ["secondary-foreground", "secondary"],
  ["accent-foreground", "accent"],
  ["muted-foreground", "background"],
  ["muted-foreground", "muted"],
  ["sidebar-foreground", "sidebar"],
  ["sidebar-accent-foreground", "sidebar-accent"],
];

const SEMANTIC_TOKENS = [
  "destructive-foreground",
  "success",
  "success-foreground",
  "warning",
  "warning-foreground",
  "info",
  "info-foreground",
  "overlay",
];

function extractBlock(content, selector) {
  const start = content.search(selector);
  if (start < 0) return "";
  const open = content.indexOf("{", start);
  if (open < 0) return "";

  let depth = 0;
  for (let index = open; index < content.length; index += 1) {
    if (content[index] === "{") depth += 1;
    if (content[index] !== "}") continue;
    depth -= 1;
    if (depth === 0) return content.slice(open + 1, index);
  }
  return "";
}

function parseTokens(block) {
  const tokens = {};
  for (const match of block.matchAll(/--([\w-]+)\s*:\s*([^;]+);/g)) {
    tokens[match[1]] = match[2].trim().replace(/\s+/g, " ");
  }
  return tokens;
}

function resolveToken(tokens, key, seen = new Set()) {
  const value = tokens[key] ?? "";
  const reference = /^var\(--([\w-]+)\)$/.exec(value);
  if (!reference) return value;
  if (seen.has(key)) return "";
  seen.add(key);
  return resolveToken(tokens, reference[1], seen);
}

function parseColor(raw) {
  if (!raw) return null;
  const value = raw.trim();

  const hex = /^#([0-9a-f]{6})([0-9a-f]{2})?$/i.exec(value);
  if (hex) {
    const number = Number.parseInt(hex[1], 16);
    return [(number >> 16) & 255, (number >> 8) & 255, number & 255, hex[2] ? Number.parseInt(hex[2], 16) / 255 : 1];
  }

  const rgb = /^rgba?\(\s*([\d.]+)(?:,|\s)\s*([\d.]+)(?:,|\s)\s*([\d.]+)(?:\s*(?:\/|,)\s*([\d.]+)(%?))?\s*\)$/i.exec(
    value,
  );
  if (rgb) {
    const alpha = rgb[4] ? Number(rgb[4]) / (rgb[5] ? 100 : 1) : 1;
    return [Number(rgb[1]), Number(rgb[2]), Number(rgb[3]), alpha];
  }

  const oklch = /^oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)(?:deg)?(?:\s*\/\s*([\d.]+)(%?))?\s*\)$/i.exec(value);
  if (!oklch) return null;

  const lightness = Number(oklch[1]);
  const chroma = Number(oklch[2]);
  const hue = (Number(oklch[3]) * Math.PI) / 180;
  const alpha = oklch[4] ? Number(oklch[4]) / (oklch[5] ? 100 : 1) : 1;
  const a = chroma * Math.cos(hue);
  const b = chroma * Math.sin(hue);
  const lPrime = lightness + 0.3963377774 * a + 0.2158037573 * b;
  const mPrime = lightness - 0.1055613458 * a - 0.0638541728 * b;
  const sPrime = lightness - 0.0894841775 * a - 1.291485548 * b;
  const l = lPrime ** 3;
  const m = mPrime ** 3;
  const s = sPrime ** 3;
  const linear = [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
  const encoded = linear.map((channel) => {
    const clamped = Math.min(1, Math.max(0, channel));
    return clamped <= 0.0031308 ? clamped * 12.92 : 1.055 * clamped ** (1 / 2.4) - 0.055;
  });
  return [...encoded.map((channel) => Math.round(channel * 255)), alpha];
}

function toLinear(channel) {
  const normalized = channel / 255;
  return normalized <= 0.04045 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4;
}

function luminance([red, green, blue]) {
  return 0.2126 * toLinear(red) + 0.7152 * toLinear(green) + 0.0722 * toLinear(blue);
}

function lightnessStar(color) {
  const value = luminance(color);
  return value > 0.008856 ? 116 * Math.cbrt(value) - 16 : 903.3 * value;
}

function composite(color, backdrop) {
  const alpha = color[3] ?? 1;
  if (alpha >= 1) return color;
  return [
    color[0] * alpha + backdrop[0] * (1 - alpha),
    color[1] * alpha + backdrop[1] * (1 - alpha),
    color[2] * alpha + backdrop[2] * (1 - alpha),
    1,
  ];
}

function contrast(first, second) {
  const backdrop = composite(second, [255, 255, 255, 1]);
  const foreground = composite(first, backdrop);
  const firstLuminance = luminance(foreground);
  const secondLuminance = luminance(backdrop);
  return (Math.max(firstLuminance, secondLuminance) + 0.05) / (Math.min(firstLuminance, secondLuminance) + 0.05);
}

function oklab([red, green, blue]) {
  const r = toLinear(red);
  const g = toLinear(green);
  const b = toLinear(blue);
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return {
    L: 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    a: 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    b: 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
  };
}

function deltaE(first, second) {
  const firstLab = oklab(first);
  const secondLab = oklab(second);
  return Math.hypot(firstLab.L - secondLab.L, firstLab.a - secondLab.a, firstLab.b - secondLab.b);
}

function hue([red, green, blue]) {
  const r = red / 255;
  const g = green / 255;
  const b = blue / 255;
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const delta = max - min;
  if (delta === 0) return 0;
  let value;
  if (max === r) value = ((g - b) / delta) % 6;
  else if (max === g) value = (b - r) / delta + 2;
  else value = (r - g) / delta + 4;
  return (value * 60 + 360) % 360;
}

function hueDistance(first, second) {
  const difference = Math.abs(first - second) % 360;
  return Math.min(difference, 360 - difference);
}

function resolvedColor(tokens, key) {
  const raw = resolveToken(tokens, key);
  const color = parseColor(raw);
  assert.ok(color, `missing or invalid colour --${key}: ${raw || "<empty>"}`);
  return color;
}

const globals = readFileSync(globalsPath, "utf8");
const defaultLight = parseTokens(extractBlock(globals, /^:root\s*\{/m));
const defaultDark = parseTokens(extractBlock(globals, /^\.dark\s*\{/m));

const presetFiles = readdirSync(presetDir)
  .filter((file) => file.endsWith(".css"))
  .sort();

const presets = new Map();
for (const file of presetFiles) {
  const content = readFileSync(join(presetDir, file), "utf8");
  const label = /label:\s*(.+)/.exec(content)?.[1]?.trim();
  const value = /value:\s*(.+)/.exec(content)?.[1]?.trim();
  assert.ok(label && value, `${file} must declare label and value`);
  assert.equal(file, `${value}.css`, `${file} filename must match its value`);
  assert.ok(!presets.has(value), `duplicate preset value ${value}`);
  presets.set(value, {
    label,
    light: parseTokens(extractBlock(content, /^:root\[data-theme-preset=/m)),
    dark: parseTokens(extractBlock(content, /^\.dark:root\[data-theme-preset=/m)),
  });
}

const allThemes = [
  { value: "default", light: defaultLight, dark: defaultDark },
  ...[...presets.entries()].map(([value, preset]) => ({ value, ...preset })),
];

function tokensFor(theme, mode) {
  const base = mode === "light" ? defaultLight : defaultDark;
  return theme.value === "default" ? base : { ...base, ...theme[mode] };
}

test("every preset CSS file is imported by globals.css", () => {
  const imported = [...globals.matchAll(/@import "\.\.\/styles\/presets\/([^"]+)";/g)].map((match) => match[1]).sort();
  assert.deepEqual(imported, presetFiles);
});

test("shared finish and login layers are theme-agnostic", () => {
  const family = readFileSync(familyPath, "utf8");
  const login = readFileSync(loginPath, "utf8");
  assert.ok(!family.includes("data-theme-preset"), "suncrow-family.css should key off data-theme-family only");
  assert.ok(!login.includes("data-theme-preset"), "login.css should not hardcode individual presets");
  assert.ok(family.includes(':root[data-theme-family="suncrow"]'), "family finish must target data-theme-family");
  assert.ok(
    !globals.includes(':not([data-theme-preset="default"])'),
    "shadow utilities must include the default Mono preset in the shared family finish",
  );
  assert.ok(
    globals.includes('[data-theme-family="suncrow"] .shadow-sm'),
    "shadow utilities must key off data-theme-family",
  );
  assert.match(
    family,
    /\[data-slot="sidebar-group-label"\][\s\S]*?var\(--sidebar-foreground\) 68%/,
    "sidebar group labels must keep AA contrast across light presets",
  );

  const themeSource = readFileSync(themeSourcePath, "utf8");
  assert.match(
    themeSource,
    /SUNCROW_FAMILY_PRESETS[^=]*=\s*THEME_PRESET_VALUES/,
    "all registered presets must share the family finish",
  );
});

test("boot script validates presets against the registered values", () => {
  const bootSource = readFileSync(bootSourcePath, "utf8");
  assert.match(bootSource, /THEME_PRESET_VALUES/);
  assert.match(bootSource, /PRESET_VALUES\.indexOf\(mappedPreset\)/);
});

test("globals.css defines the shared semantic tokens and Tailwind mappings", () => {
  for (const tokens of [defaultLight, defaultDark]) {
    for (const token of SEMANTIC_TOKENS) {
      assert.ok(tokens[token], `globals.css is missing --${token}`);
      const color = parseColor(resolveToken(tokens, token));
      assert.ok(color, `--${token} is not a valid colour: ${tokens[token]}`);
    }
  }
  for (const token of ["destructive-foreground", "success", "warning", "info", "overlay"]) {
    assert.ok(
      globals.includes(`--color-${token}: var(--${token});`),
      `missing Tailwind colour mapping --color-${token}`,
    );
  }
});

test("every theme defines complete light and dark token sets with consistent radius", () => {
  for (const theme of allThemes) {
    for (const [mode, tokens] of [
      ["light", theme.light],
      ["dark", theme.dark],
    ]) {
      for (const token of REQUIRED_TOKENS) {
        assert.ok(tokens[token], `${theme.value} ${mode} is missing --${token}`);
        const raw = resolveToken(tokens, token);
        assert.ok(parseColor(raw), `${theme.value} ${mode} --${token} is invalid: ${raw}`);
      }
      if (tokens.radius) {
        assert.equal(tokens.radius, defaultLight.radius, `${theme.value} ${mode} changes the shared radius`);
      }
    }
  }
});

test("preset stylesheets only customise shared colour tokens", () => {
  for (const [value, preset] of presets) {
    for (const [mode, tokens] of [
      ["light", preset.light],
      ["dark", preset.dark],
    ]) {
      for (const token of Object.keys(tokens)) {
        assert.ok(
          REQUIRED_TOKENS.includes(token),
          `${value} ${mode} defines --${token} outside the shared colour-token contract`,
        );
      }
    }
  }
});

test("key text pairs meet the 5.5:1 small-text contrast target", () => {
  for (const theme of allThemes) {
    for (const [mode, tokens] of [
      ["light", theme.light],
      ["dark", theme.dark],
    ]) {
      for (const [foreground, background] of CONTRAST_PAIRS) {
        const ratio = contrast(resolvedColor(tokens, foreground), resolvedColor(tokens, background));
        assert.ok(ratio >= 5.5, `${theme.value} ${mode} ${foreground}/${background} contrast is ${ratio.toFixed(2)}:1`);
      }
    }
  }
});

test("interactive and semantic colours stay readable as text", () => {
  const pairs = [
    ["primary", "background"],
    ["primary", "card"],
    ["primary", "muted"],
    ["destructive", "background"],
    ["destructive", "card"],
    ["destructive-foreground", "destructive"],
    ["foreground", "accent"],
    ["muted-foreground", "accent"],
    ["success", "card"],
    ["success", "background"],
    ["success-foreground", "success"],
    ["warning", "card"],
    ["warning", "background"],
    ["warning-foreground", "warning"],
    ["info", "card"],
    ["info", "background"],
    ["info-foreground", "info"],
  ];
  for (const theme of allThemes) {
    for (const mode of ["light", "dark"]) {
      const tokens = tokensFor(theme, mode);
      for (const [foreground, background] of pairs) {
        const ratio = contrast(resolvedColor(tokens, foreground), resolvedColor(tokens, background));
        assert.ok(ratio >= 4.5, `${theme.value} ${mode} ${foreground}/${background} contrast is ${ratio.toFixed(2)}:1`);
      }
    }
  }
});

test("interactive boundaries meet the focus and input contrast targets", () => {
  const pairs = [
    ["ring", "background", 3],
    ["ring", "card", 3],
    ["sidebar-primary", "sidebar", 3],
    ["input", "card", 2.5],
    ["input", "background", 2.5],
  ];
  for (const theme of allThemes) {
    for (const mode of ["light", "dark"]) {
      const tokens = tokensFor(theme, mode);
      for (const [foreground, background, minimum] of pairs) {
        const ratio = contrast(resolvedColor(tokens, foreground), resolvedColor(tokens, background));
        assert.ok(
          ratio >= minimum,
          `${theme.value} ${mode} ${foreground}/${background} contrast is ${ratio.toFixed(2)}:1 (expected ${minimum}:1)`,
        );
      }
    }
  }
});

test("chart palettes stay visible, readable and distinguishable", () => {
  for (const theme of allThemes) {
    const distinctnessTarget = theme.value === "default" ? 0.075 : 0.09;
    for (const mode of ["light", "dark"]) {
      const tokens = tokensFor(theme, mode);
      const card = resolvedColor(tokens, "card");
      const background = resolvedColor(tokens, "background");
      const charts = [1, 2, 3, 4, 5].map((index) => resolvedColor(tokens, `chart-${index}`));

      for (const [index, chart] of charts.entries()) {
        const ratio = contrast(chart, card);
        assert.ok(ratio >= 2.8, `${theme.value} ${mode} chart-${index + 1}/card contrast is ${ratio.toFixed(2)}:1`);
      }
      for (const index of [1, 2, 3]) {
        const ratio = contrast(charts[index], background);
        assert.ok(
          ratio >= 4.5,
          `${theme.value} ${mode} chart-${index + 1}/background syntax contrast is ${ratio.toFixed(2)}:1`,
        );
      }

      let minimumDistance = Number.POSITIVE_INFINITY;
      let closestPair = "";
      for (let first = 0; first < charts.length; first += 1) {
        for (let second = first + 1; second < charts.length; second += 1) {
          const distance = deltaE(charts[first], charts[second]);
          if (distance < minimumDistance) {
            minimumDistance = distance;
            closestPair = `chart-${first + 1}/chart-${second + 1}`;
          }
        }
      }
      assert.ok(
        minimumDistance >= distinctnessTarget,
        `${theme.value} ${mode} ${closestPair} is too similar (ΔE ${minimumDistance.toFixed(3)})`,
      );
    }
  }
});

test("dark surfaces keep a readable card and popover hierarchy", () => {
  for (const theme of allThemes) {
    const tokens = tokensFor(theme, "dark");
    const background = lightnessStar(resolvedColor(tokens, "background"));
    const card = lightnessStar(resolvedColor(tokens, "card"));
    const popover = lightnessStar(resolvedColor(tokens, "popover"));
    assert.ok(card - background >= 2, `${theme.value} dark card is too close to background`);
    assert.ok(popover - card >= 1, `${theme.value} dark popover is too close to card`);
  }
});

test("dark muted and secondary surfaces stay distinct from cards", () => {
  for (const theme of allThemes) {
    const tokens = tokensFor(theme, "dark");
    const card = resolvedColor(tokens, "card");
    const muted = resolvedColor(tokens, "muted");
    const secondary = resolvedColor(tokens, "secondary");
    const mutedRatio = contrast(muted, card);
    const secondaryRatio = contrast(secondary, card);
    assert.ok(
      mutedRatio >= 1.1,
      `${theme.value} dark muted/card contrast is ${mutedRatio.toFixed(2)}:1 (expected >= 1.1:1)`,
    );
    assert.ok(
      secondaryRatio >= 1.1,
      `${theme.value} dark secondary/card contrast is ${secondaryRatio.toFixed(2)}:1 (expected >= 1.1:1)`,
    );
  }
});

test("dark backgrounds stay in the compact low-light band", () => {
  for (const theme of allThemes) {
    const lightness = oklab(resolvedColor(tokensFor(theme, "dark"), "background")).L;
    assert.ok(
      lightness >= 0.11 && lightness <= 0.17,
      `${theme.value} dark background OKLCH lightness is ${lightness.toFixed(3)} (expected 0.11–0.17)`,
    );
  }
});

test("Dusk and Iris stay distinguishable in both modes", () => {
  const dusk = presets.get("suncrow-dusk");
  const iris = presets.get("suncrow-iris");
  assert.ok(dusk && iris);
  for (const mode of ["light", "dark"]) {
    const distance = hueDistance(hue(resolvedColor(dusk[mode], "primary")), hue(resolvedColor(iris[mode], "primary")));
    assert.ok(distance >= 25, `Dusk and Iris ${mode} primary hues are only ${distance.toFixed(1)}° apart`);
  }
});
