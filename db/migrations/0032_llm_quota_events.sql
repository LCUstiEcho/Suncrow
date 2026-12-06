-- LLM quota alerts share the notification pipeline with findings. Their events
-- have no finding, and dedupe_key makes one alert per profile/window/threshold/
-- reset window survive restarts and multiple server processes.
ALTER TABLE notification_events ALTER COLUMN finding_id DROP NOT NULL;
ALTER TABLE notification_events ADD COLUMN IF NOT EXISTS dedupe_key TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_notification_events_dedupe
    ON notification_events(dedupe_key) WHERE dedupe_key IS NOT NULL;
