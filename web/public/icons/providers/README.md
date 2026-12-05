# Provider marks

The SVG files in this directory identify third-party model providers in the
LLM settings UI. They come from [lobehub/icons](https://github.com/lobehub/lobe-icons),
which is distributed under the MIT License.

All product names, logos, and brands are the property of their respective
owners. They are used here only to identify the provider a configuration points
at. Suncrow is not affiliated with, endorsed by, or sponsored by these vendors.

When adding a mark:

- Keep the vendor's original colours and shapes; do not recolour a logo.
- Use the `-color` variant when one exists, and mark `mono` in
  `web/src/app/(main)/system/llm/_data/providers.ts` only for SVGs that paint
  with `currentColor`.
- Provide a monogram fallback instead of inventing a mark for a vendor without
  an icon.
