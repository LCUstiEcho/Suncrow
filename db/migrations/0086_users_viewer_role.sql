-- Read-only viewer role. The API already treats View as the read capability;
-- this only widens the stored role constraint so users.role can hold it.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_valid;
ALTER TABLE users ADD CONSTRAINT users_role_valid
    CHECK (role IN ('viewer', 'operator', 'admin'));
