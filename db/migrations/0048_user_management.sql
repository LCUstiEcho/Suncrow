-- User management storage, phase 1.
--
-- This migration is intentionally additive. Login still reads
-- settings.auth.password_hash until 0049_auth_users_cutover.sql and the new
-- authentication code ship together, so that a phase-1 deployment can be
-- rolled back without changing how anyone signs in.

ALTER TABLE users ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT 'operator';
ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS created_by BIGINT REFERENCES users(id) ON DELETE SET NULL;

-- Existing installations pre-date roles and must keep their management access.
-- The settings marker makes the broad backfill a one-time operation; later
-- users are created with the role the administrator chooses.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM settings WHERE key = 'auth.roles_backfilled_v1') THEN
    UPDATE users SET role = 'admin', updated_at = now();
    INSERT INTO settings (key, value) VALUES ('auth.roles_backfilled_v1', '1')
    ON CONFLICT (key) DO NOTHING;
  END IF;
END $$;

-- The seeded account is the local recovery path and must always be an admin.
UPDATE users
SET is_break_glass = TRUE, role = 'admin', updated_at = now()
WHERE lower(username) = 'suncrow';

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_valid;
ALTER TABLE users ADD CONSTRAINT users_role_valid
    CHECK (role IN ('operator', 'admin'));

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_must_change_has_password;
ALTER TABLE users ADD CONSTRAINT users_must_change_has_password
    CHECK (NOT must_change_password OR password_hash IS NOT NULL);

CREATE INDEX IF NOT EXISTS idx_users_role_enabled
    ON users (role)
    WHERE disabled_at IS NULL;

ALTER TABLE audit_events
    ADD COLUMN IF NOT EXISTS actor_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_audit_events_actor_user
    ON audit_events (actor_user_id, occurred_at DESC, id DESC);

ALTER TABLE intercept_pending
    ADD COLUMN IF NOT EXISTS decided_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE target_pins
    ADD COLUMN IF NOT EXISTS decided_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_intercept_pending_decided_by_user
    ON intercept_pending (decided_by_user_id, decided_at DESC);
CREATE INDEX IF NOT EXISTS idx_target_pins_decided_by_user
    ON target_pins (decided_by_user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS chat_bridge_user_links (
    kind         TEXT NOT NULL
                 CONSTRAINT chat_bridge_user_links_kind_nonblank CHECK (kind <> ''),
    chat_user_id TEXT NOT NULL
                 CONSTRAINT chat_bridge_user_links_chat_user_nonblank CHECK (chat_user_id <> ''),
    user_id      BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    linked_by    BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, chat_user_id)
);

CREATE INDEX IF NOT EXISTS idx_chat_bridge_user_links_user
    ON chat_bridge_user_links (user_id);
