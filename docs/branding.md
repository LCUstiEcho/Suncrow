# Branding and theme presets

Suncrow uses a four-bird solar mark. Four birds form a pinwheel around a warm solar core,
inside a thin outer ring. The current treatment is **Burnished Copper Relief**: solid copper
surfaces, engraved feather grooves and a bright ember core. The mark appears on the login and
setup screens, in the sidebar and in the README.

![Suncrow mark](../web/public/logo.svg)

## Asset sources

| Path | Purpose |
| --- | --- |
| `web/public/logo.svg` | Source of truth for the mark. Edit this file first. |
| `web/public/logo.png` | 512×512 raster fallback for older renderers and README previews. |
| `web/public/logo.webp` | 512×512 WebP fallback, quality 92. |
| `web/src/app/icon.png` | Next.js app icon. Keep it byte-identical to `logo.png`. |
| `web/src/app/favicon.ico` | Browser tab icon with 16, 32, 48 and 64 px frames. |
| `docs/assets/readme-hero-scope.webp` | README hero banner (radar scope motif), 2560×640 WebP (quality 88). |
| `docs/assets/readme-hero-scope.png` | 1280×320 PNG fallback referenced by the README `<picture>`. |
| `docs/assets/readme-hero-scope.zh-CN.webp` | Simplified Chinese README banner, 2560×640 WebP. |
| `docs/assets/readme-hero-scope.zh-CN.png` | Simplified Chinese 1280×320 PNG fallback. |

Keep the following rules when changing the mark:

- Derive every raster from the SVG. Do not upscale an existing PNG.
- Render favicon frames directly from the SVG at each target size. Resizing the 512 px PNG
  introduces soft or coloured edges at 16 px.
- Regenerate `logo.png`, `logo.webp`, `icon.png` and `favicon.ico` together. A partial update
  leaves the login screen, sidebar, installed app and tab icon out of sync.
- Check transparent edges on a dark background before committing.
- The README banners are laid out at 1280×320 with 28 px rounded corners, a copper rim and an
  inset radar scope on the 160 px centre line (compass numerals, bearing ticks, sweep beam,
  a signal constellation spread across all quadrants and a centred lock reticle) over a dotted
  matrix, with the copy block optically centred on the same axis. Artwork and rounded corners are
  baked into the alpha channel (GitHub strips inline `style`), drawn from the 512 px mark, the
  Burnished Copper Relief palette and a system sans stack. Regenerate both language variants
  together and use fresh filenames when the mark, tagline or artwork changes so GitHub's image
  cache picks them up.

Next.js adds a content hash to the emitted icon URLs, so a new build produces a new URL. An
already-open tab can still keep the previous icon until it is reloaded or reopened. Browser
automation extensions can also overlay their own badge on the tab; that badge is extension UI,
not the Suncrow favicon.

## Theme presets

Theme presets live in `web/src/styles/presets/` and are listed in
`web/src/lib/preferences/theme.ts`. The default preference is the original neutral theme:
`theme_preset = "default"` with light mode.

| Value | Character |
| --- | --- |
| `default` | Suncrow Mono: neutral black, white and grey; the default palette. |
| `suncrow-signal` | Suncrow Signal: high-contrast vermilion over warm charcoal and ivory. |
| `suncrow-aurora` | Suncrow Aurora: dark surfaces with bright teal accents. |
| `suncrow-iris` | Suncrow Iris: violet accents, cool mint support and lavender-grey surfaces. |
| `suncrow-cyan` | Cool cyan accent on neutral light or dark surfaces. |
| `suncrow-gold` | Warm copper and gold palette that matches the burnished mark. |
| `suncrow-dawn` | Rose and peach morning light over warm ivory surfaces. |
| `suncrow-jade` | Calm tea-green and pine tones with a cool mineral edge. |
| `suncrow-dusk` | Indigo and violet twilight with a soft periwinkle glow. |
| `suncrow-ember` | Burnt clay and ember orange over grounded stone surfaces. |
| `suncrow-citrus` | Suncrow Citrus: tangerine over warm cream and deep umber surfaces. |

Every preset provides both light and dark token sets. Preset files define colour tokens only;
shadows, radii and shared interactive surfaces come from `suncrow-family.css`. They do not
change routes, data, permissions or component behaviour. The selected preset is stored in the
client cookie and applied before first paint by the theme boot script.

Light and dark comparison captures for all 11 presets live in `screenshots/v2/themes/`; the Themes
section of the README embeds them as a collapsible gallery. Add a matching capture when you add
a preset.

The ten `suncrow-*` presets use a `Suncrow <semantic name>` display name and the matching
`value` slug (`suncrow-aurora`, `suncrow-citrus`, `suncrow-iris`, `suncrow-signal` and so on).
The default neutral theme keeps the compatibility value `default` and is displayed as Suncrow
Mono. Theme cookies written before the rename (`neon`, `tangerine`, `soft-pop`, `brutalist`)
are mapped to the new values by the boot script and rewritten automatically.

All 11 presets now share the finish in `web/src/styles/suncrow-family.css`; each preset file
only supplies colour and surface tokens. The shared layer covers sidebar selection, cards,
buttons, tabs, quota bars and text selection. `SUNCROW_FAMILY_PRESETS` follows the generated
theme value list, so adding a preset no longer requires maintaining a second family allowlist.
See [`theme-audit.zh-CN.md`](theme-audit.zh-CN.md) for the review and implementation record.

The login page uses `--login-card-radius` and `--login-card-shadow` from
`web/src/styles/login.css`. The sign-in and SSO pages share the same variables, every preset
uses the `0.625rem` radius, and the card shadow is derived from the active `--primary`. The
brand stage backdrop is also tinted from the active primary instead of a fixed warm black.

## Adding a preset

1. Create `web/src/styles/presets/<value>.css`.
2. Add the generator header:

   ```css
   /*
   label: Display Name
   value: display-name
   */
   ```

3. Define the light palette under `:root[data-theme-preset="display-name"]` and the dark
   palette under `.dark:root[data-theme-preset="display-name"]`. Provide concrete values for
   `--background`, `--card`, `--foreground`, `--primary`, `--sidebar`, `--sidebar-accent` and
   `--border` (simple `var(...)` references within the same block are resolved). Every
   registered preset inherits the shared finish; add its `neutral` / `cool` / `warm` group to
   `GROUP_BY_VALUE` in the generator.
4. Keep the semantic token names used by the default theme (`--background`, `--foreground`,
   `--card`, `--primary`, `--sidebar-*`, `--chart-*` and so on). Do not hard-code colours in
   components, and do not redeclare radius or shadow tokens inside a preset; the shared finish
   layer owns them.
5. Import the new preset CSS file in `web/src/app/globals.css`.
6. From `web/`, run `npm run generate:presets` to update the generated preset list.
7. Check the new preset in both light and dark modes, then run:

   ```bash
   npm run test:themes
   npx tsc --noEmit -p tsconfig.json
   npm run build
   ```
