-- Task initiator attribution. Access tools resolve this user's live role at
-- execution time so an agent cannot drive a C2 session on behalf of an
-- operator who lacks C2Operate. Deleting the user leaves the task readable
-- (scoped as before) but fails closed for new Access actions.

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS created_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_tasks_created_by_user ON tasks(created_by_user_id) WHERE deleted_at IS NULL;
