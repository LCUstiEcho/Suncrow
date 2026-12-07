-- Enrollment tokens are bearer secrets. Store only a SHA-256 hash, make the
-- hash unique, and never allow a runner to be marked enrolled without the
-- corresponding certificate metadata.

CREATE UNIQUE INDEX IF NOT EXISTS runner_enrollments_token_hash_uq
    ON runner_enrollments (token_hash);

ALTER TABLE runner_enrollments DROP CONSTRAINT IF EXISTS runner_enrollments_token_hash_ck;
ALTER TABLE runner_enrollments ADD CONSTRAINT runner_enrollments_token_hash_ck
    CHECK (token_hash ~ '^[0-9a-f]{64}$');

ALTER TABLE runner_enrollments DROP CONSTRAINT IF EXISTS runner_enrollments_expiry_ck;
ALTER TABLE runner_enrollments ADD CONSTRAINT runner_enrollments_expiry_ck
    CHECK (expires_at > created_at);

ALTER TABLE runners DROP CONSTRAINT IF EXISTS runners_enrolled_cert_ck;
ALTER TABLE runners ADD CONSTRAINT runners_enrolled_cert_ck
    CHECK (enrolled_at IS NULL OR (cert_serial IS NOT NULL AND cert_fingerprint IS NOT NULL));

CREATE UNIQUE INDEX IF NOT EXISTS runner_certificates_fingerprint_uq
    ON runner_certificates (fingerprint);

ALTER TABLE runner_certificates DROP CONSTRAINT IF EXISTS runner_certificates_window_ck;
ALTER TABLE runner_certificates ADD CONSTRAINT runner_certificates_window_ck
    CHECK (not_after > not_before);
