-- The MMH3 hash alone can rank icons but cannot show them. httpx already
-- reports the absolute favicon URL alongside the hash; keep it so the asset
-- page can render the icon and operators can recognise a product at a glance.
ALTER TABLE assets ADD COLUMN IF NOT EXISTS favicon_url TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_assets_favicon_url
    ON assets (favicon_mmh3)
    WHERE favicon_url <> '';
