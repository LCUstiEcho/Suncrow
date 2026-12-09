-- Custom company logo images uploaded from the console. URLs remain in
-- companies.logo; uploaded bytes live here so list responses stay small.
CREATE TABLE IF NOT EXISTS company_logos (
    company_id   BIGINT PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    content_type TEXT NOT NULL,
    bytes        BYTEA NOT NULL CHECK (octet_length(bytes) BETWEEN 1 AND 524288),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
