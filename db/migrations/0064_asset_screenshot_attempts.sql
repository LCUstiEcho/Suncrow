-- A 204 or redirect-only response often has no renderable page. httpx still
-- reports a screenshot path, but the PNG is zero bytes, so those assets would
-- otherwise create a new automatic screenshot job every retry window forever.
-- Count claims and stop retrying only the non-renderable status classes after
-- three real attempts; a later scan that changes the status makes the asset
-- eligible again.

ALTER TABLE assets
    ADD COLUMN IF NOT EXISTS screenshot_attempts INTEGER NOT NULL DEFAULT 0;
