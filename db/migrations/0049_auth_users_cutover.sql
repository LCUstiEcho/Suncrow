-- Authentication cutover from the single settings account to users.
--
-- This migration ships with the code that reads users/user_sessions. The old
-- settings keys are copied at deployment time (not in 0048) so a password
-- changed between the two releases is not lost.

UPDATE users u
SET password_hash = s.value,
    password_changed_at = now(),
    updated_at = now()
FROM settings s
WHERE s.key = 'auth.password_hash'
  AND s.value <> ''
  AND lower(u.username) = 'suncrow';

UPDATE users
SET is_break_glass = TRUE, role = 'admin', updated_at = now()
WHERE lower(username) = 'suncrow';

DELETE FROM settings
WHERE key IN ('auth.password_hash', 'auth.password_version');

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM users WHERE role = 'admin' AND disabled_at IS NULL
  ) THEN
    RAISE EXCEPTION 'auth users cutover: no enabled admin; run reset-password.sh --account Suncrow';
  END IF;
END $$;
