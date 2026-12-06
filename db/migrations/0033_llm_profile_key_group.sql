-- Logical key groups: several profiles can be one provider/model with a pool of
-- interchangeable API keys. The UI groups by this value, falling back to
-- format + base_url + model for rows created before this column existed.
ALTER TABLE llm_profiles ADD COLUMN IF NOT EXISTS key_group TEXT NOT NULL DEFAULT '';
