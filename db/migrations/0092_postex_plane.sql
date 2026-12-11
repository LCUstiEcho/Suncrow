-- Access Plane: C2 (Sliver) and WebShell post-exploitation sessions.
--
-- PostgreSQL is the authorization/approval/action ledger. Sliver remains the
-- source of truth for its own runtime sessions. Every execution-class action
-- is recorded here; control-plane operations (probe, close, sync, attach,
-- detach) only write state and audit_events.

CREATE TABLE IF NOT EXISTS c2_providers (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT 'sliver'
                      CHECK (kind IN ('sliver')),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    endpoint        TEXT NOT NULL,
    -- Sealed JSON: operator mTLS cert/key/CA PEM. Never returned by list/get.
    credential      JSONB NOT NULL DEFAULT '{}'::jsonb,
    tls_mode        TEXT NOT NULL DEFAULT 'verify'
                      CHECK (tls_mode IN ('verify','pinned')),
    tls_fingerprint TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'unknown'
                      CHECK (status IN ('unknown','healthy','degraded','disabled')),
    last_error      TEXT NOT NULL DEFAULT '',
    version         TEXT NOT NULL DEFAULT '',
    last_checked_at TIMESTAMPTZ,
    last_synced_at  TIMESTAMPTZ,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (tls_mode <> 'pinned' OR tls_fingerprint <> '')
);

CREATE UNIQUE INDEX IF NOT EXISTS c2_providers_company_name_uq
    ON c2_providers (company_id, lower(name));
CREATE INDEX IF NOT EXISTS c2_providers_company_status
    ON c2_providers (company_id, status);

CREATE TABLE IF NOT EXISTS webshell_connections (
    id              BIGSERIAL PRIMARY KEY,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id        BIGINT REFERENCES assets(id) ON DELETE RESTRICT,
    transport       TEXT NOT NULL DEFAULT 'direct'
                      CHECK (transport IN ('direct','task_egress')),
    name            TEXT NOT NULL,
    url             TEXT NOT NULL,
    shell_type      TEXT NOT NULL DEFAULT 'php'
                      CHECK (shell_type IN ('php','asp','aspx','jsp','custom')),
    auth_param      TEXT NOT NULL DEFAULT 'pass',
    cmd_param       TEXT NOT NULL DEFAULT 'cmd',
    -- Sealed JSON: password, cookies, extra headers. Never returned by list/get.
    secret          JSONB NOT NULL DEFAULT '{}'::jsonb,
    encoding        TEXT NOT NULL DEFAULT 'auto'
                      CHECK (encoding IN ('auto','utf-8','gbk','gb18030')),
    target_os       TEXT NOT NULL DEFAULT 'auto'
                      CHECK (target_os IN ('auto','linux','windows')),
    cwd             TEXT NOT NULL DEFAULT '',
    tls_mode        TEXT NOT NULL DEFAULT 'verify'
                      CHECK (tls_mode IN ('verify','pinned','insecure')),
    tls_fingerprint TEXT NOT NULL DEFAULT '',
    allow_unlisted_port BOOLEAN NOT NULL DEFAULT false,
    status          TEXT NOT NULL DEFAULT 'unverified'
                      CHECK (status IN ('unverified','online','offline','revoked')),
    last_error      TEXT NOT NULL DEFAULT '',
    last_probe_at   TIMESTAMPTZ,
    last_used_at    TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ,
    revoked_by      TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (url ~* '^https?://'),
    CHECK (url !~ '#'),
    CHECK (auth_param ~ '^[A-Za-z_][A-Za-z0-9_.-]{0,63}$'),
    CHECK (cmd_param  ~ '^[A-Za-z_][A-Za-z0-9_.-]{0,63}$'),
    CHECK (tls_mode <> 'pinned' OR tls_fingerprint <> '')
);

CREATE UNIQUE INDEX IF NOT EXISTS webshell_connections_company_name_uq
    ON webshell_connections (company_id, lower(name));
CREATE INDEX IF NOT EXISTS webshell_connections_company_status
    ON webshell_connections (company_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS webshell_connections_asset
    ON webshell_connections (asset_id, updated_at DESC)
    WHERE asset_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS postex_sessions (
    id                      BIGSERIAL PRIMARY KEY,
    kind                    TEXT NOT NULL CHECK (kind IN ('webshell','c2')),
    session_kind            TEXT NOT NULL
                              CHECK (session_kind IN ('http','interactive','beacon')),
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id                BIGINT REFERENCES assets(id) ON DELETE RESTRICT,
    attribution_status      TEXT NOT NULL DEFAULT 'unattributed'
                              CHECK (attribution_status IN ('unattributed','confirmed')),
    attribution_method      TEXT NOT NULL DEFAULT ''
                              CHECK (attribution_method IN ('','identity_match','operator_attested')),
    attributed_by           TEXT NOT NULL DEFAULT '',
    attributed_by_user_id   BIGINT REFERENCES users(id) ON DELETE RESTRICT,
    attributed_at           TIMESTAMPTZ,
    attribution_note        TEXT NOT NULL DEFAULT '',
    attribution_revision    BIGINT NOT NULL DEFAULT 0
                              CHECK (attribution_revision >= 0),
    webshell_connection_id  BIGINT REFERENCES webshell_connections(id) ON DELETE RESTRICT,
    c2_provider_id          BIGINT REFERENCES c2_providers(id) ON DELETE RESTRICT,
    external_id             TEXT NOT NULL DEFAULT '',
    listener_name           TEXT NOT NULL DEFAULT '',
    origin_task_id          BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    status                  TEXT NOT NULL DEFAULT 'active'
                              CHECK (status IN (
                                'active','idle','offline','closing','closed','killed','stale'
                              )),
    hostname                TEXT NOT NULL DEFAULT '',
    username                TEXT NOT NULL DEFAULT '',
    os                      TEXT NOT NULL DEFAULT '',
    arch                    TEXT NOT NULL DEFAULT '',
    pid                     INT,
    process_name            TEXT NOT NULL DEFAULT '',
    is_admin                BOOLEAN NOT NULL DEFAULT false,
    internal_ip             INET,
    external_ip             INET,
    target_host             TEXT NOT NULL DEFAULT '',
    target_port             INT CHECK (target_port IS NULL OR target_port BETWEEN 1 AND 65535),
    target_host_source      TEXT NOT NULL DEFAULT ''
                              CHECK (target_host_source IN (
                                '','url','hostname','internal_ip','external_ip','asset'
                              )),
    sleep_seconds           INT NOT NULL DEFAULT 0 CHECK (sleep_seconds >= 0),
    jitter_percent          INT NOT NULL DEFAULT 0 CHECK (jitter_percent BETWEEN 0 AND 100),
    state                   JSONB NOT NULL DEFAULT '{}'::jsonb,
    note                    TEXT NOT NULL DEFAULT '',
    owner_user_id           BIGINT REFERENCES users(id) ON DELETE SET NULL,
    first_seen_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    missed_sync_count       INT NOT NULL DEFAULT 0 CHECK (missed_sync_count >= 0),
    closed_at               TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        (kind = 'webshell' AND session_kind = 'http'
            AND webshell_connection_id IS NOT NULL
            AND c2_provider_id IS NULL)
        OR
        (kind = 'c2' AND session_kind IN ('interactive','beacon')
            AND c2_provider_id IS NOT NULL
            AND webshell_connection_id IS NULL)
    ),
    CHECK (attribution_status <> 'confirmed' OR asset_id IS NOT NULL),
    CHECK (attribution_status <> 'unattributed' OR asset_id IS NULL),
    CHECK (attribution_status = 'unattributed' OR attribution_method <> ''),
    CHECK (attribution_status = 'confirmed' OR attribution_method = ''),
    CHECK (attribution_method <> 'operator_attested'
           OR (attribution_note <> ''
               AND attributed_by <> ''
               AND attributed_by_user_id IS NOT NULL)),
    CHECK (target_host <> '' OR attribution_status = 'unattributed'),
    CHECK (target_host = '' OR target_host_source <> ''),
    CHECK (
        kind <> 'webshell'
        OR (asset_id IS NOT NULL
            AND attribution_status = 'confirmed'
            AND attribution_method = 'identity_match')
    ),
    CHECK (kind <> 'c2' OR target_port IS NULL),
    CHECK (kind <> 'webshell' OR target_port IS NOT NULL),
    CHECK (kind = 'webshell' OR status <> 'closing'),
    CHECK (kind = 'c2' OR status <> 'killed')
);

CREATE UNIQUE INDEX IF NOT EXISTS postex_sessions_c2_external_uq
    ON postex_sessions (c2_provider_id, session_kind, external_id)
    WHERE kind = 'c2' AND external_id <> '';
CREATE UNIQUE INDEX IF NOT EXISTS postex_sessions_webshell_active_uq
    ON postex_sessions (webshell_connection_id)
    WHERE kind = 'webshell' AND status NOT IN ('closed','killed');
CREATE INDEX IF NOT EXISTS postex_sessions_company_status
    ON postex_sessions (company_id, status, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS postex_sessions_asset
    ON postex_sessions (asset_id, last_seen_at DESC)
    WHERE asset_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS postex_sessions_target
    ON postex_sessions (company_id, lower(target_host), last_seen_at DESC)
    WHERE target_host <> '';
CREATE INDEX IF NOT EXISTS postex_sessions_unattributed
    ON postex_sessions (company_id, last_seen_at DESC)
    WHERE attribution_status = 'unattributed';
CREATE INDEX IF NOT EXISTS postex_sessions_origin_task
    ON postex_sessions (origin_task_id, last_seen_at DESC)
    WHERE origin_task_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS postex_actions (
    id                      BIGSERIAL PRIMARY KEY,
    session_id              BIGINT NOT NULL REFERENCES postex_sessions(id) ON DELETE RESTRICT,
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    asset_id                BIGINT NOT NULL REFERENCES assets(id) ON DELETE RESTRICT,
    authorization_id        BIGINT NOT NULL REFERENCES company_authorizations(id) ON DELETE RESTRICT,
    authorization_ref_snapshot   TEXT NOT NULL DEFAULT '',
    authorization_ends_at_snapshot TIMESTAMPTZ,
    company_name_snapshot   TEXT NOT NULL DEFAULT '',
    asset_label_snapshot    TEXT NOT NULL DEFAULT '',
    attribution_method_snapshot TEXT NOT NULL DEFAULT ''
                              CHECK (attribution_method_snapshot IN ('','identity_match','operator_attested')),
    attribution_note_snapshot   TEXT NOT NULL DEFAULT '',
    attributed_by_snapshot  TEXT NOT NULL DEFAULT '',
    attributed_by_user_id_snapshot BIGINT,
    attribution_revision_snapshot  BIGINT NOT NULL
                              CHECK (attribution_revision_snapshot >= 0),
    target_host_source_snapshot TEXT NOT NULL DEFAULT '',
    task_id                 BIGINT REFERENCES tasks(id) ON DELETE SET NULL,
    conversation_id         BIGINT REFERENCES conversations(id) ON DELETE SET NULL,
    task_name_snapshot      TEXT NOT NULL DEFAULT '',
    conversation_title_snapshot TEXT NOT NULL DEFAULT '',
    target_host             TEXT NOT NULL DEFAULT '',
    target_port             INT CHECK (target_port IS NULL OR target_port BETWEEN 1 AND 65535),
    network_path            TEXT NOT NULL DEFAULT 'direct'
                              CHECK (network_path IN ('direct','task_egress','provider')),
    egress_reservation_id   UUID,
    egress_runner_id        UUID,
    egress_scope_revision   BIGINT,
    egress_expires_at       TIMESTAMPTZ,
    action                  TEXT NOT NULL
                              CHECK (action IN (
                                'exec','file_list','file_read','file_write','file_delete',
                                'file_mkdir','file_rename','upload','download','task'
                              )),
    provider_task_type      TEXT NOT NULL DEFAULT ''
                              CHECK (provider_task_type IN (
                                '','exec','ls','ps','pwd','cd','download','upload',
                                'terminate_process','kill_implant','reconfigure'
                              )),
    risk_tier               TEXT NOT NULL DEFAULT 'L3'
                              CHECK (risk_tier IN ('L1','L2','L3','L4','L5')),
    risk_reason             TEXT NOT NULL DEFAULT '',
    classifier_version      TEXT NOT NULL DEFAULT '',
    source                  TEXT NOT NULL DEFAULT 'human'
                              CHECK (source IN ('human','ai','api','system')),
    actor_id                TEXT NOT NULL DEFAULT '',
    agent_key               TEXT NOT NULL DEFAULT '',
    run_id                  TEXT NOT NULL DEFAULT '',
    tool_use_id             TEXT NOT NULL DEFAULT '',
    status                  TEXT NOT NULL DEFAULT 'queued'
                              CHECK (status IN (
                                'awaiting_approval','queued','dispatching','running','cancelling',
                                'success','failed','unknown','denied','timeout','cancelled'
                              )),
    approval_id             BIGINT REFERENCES intercept_pending(id) ON DELETE SET NULL,
    approval_expires_at     TIMESTAMPTZ,
    approved_by_snapshot    TEXT NOT NULL DEFAULT '',
    approved_at_snapshot    TIMESTAMPTZ,
    idempotency_key         TEXT NOT NULL DEFAULT '',
    request_sha256          TEXT NOT NULL DEFAULT '',
    request                 JSONB NOT NULL DEFAULT '{}'::jsonb,
    command                 TEXT NOT NULL DEFAULT '',
    cwd_snapshot            TEXT NOT NULL DEFAULT '',
    exit_code               INT,
    output_preview          TEXT NOT NULL DEFAULT '',
    output_sha256           TEXT NOT NULL DEFAULT '',
    output_bytes            BIGINT NOT NULL DEFAULT 0,
    output_truncated        BOOLEAN NOT NULL DEFAULT false,
    external_task_id        TEXT NOT NULL DEFAULT '',
    cancel_requested_at     TIMESTAMPTZ,
    cancel_requested_by     TEXT NOT NULL DEFAULT '',
    error                   TEXT NOT NULL DEFAULT '',
    policy_epoch            BIGINT NOT NULL DEFAULT 0,
    dispatch_lease_expires_at TIMESTAMPTZ,
    next_poll_at            TIMESTAMPTZ,
    started_at              TIMESTAMPTZ,
    finished_at             TIMESTAMPTZ,
    unknown_at              TIMESTAMPTZ,
    resolved_at             TIMESTAMPTZ,
    resolved_by             TEXT NOT NULL DEFAULT '',
    resolution_note         TEXT NOT NULL DEFAULT '',
    duration_ms             BIGINT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (target_host <> ''),
    CHECK (target_host_source_snapshot IN (
        'url','hostname','internal_ip','external_ip','asset'
    )),
    CHECK (target_host_source_snapshot <> ''),
    CHECK (idempotency_key = '' OR actor_id <> ''),
    CHECK (idempotency_key = '' OR request_sha256 <> ''),
    CHECK (action <> 'task' OR provider_task_type <> ''),
    CHECK (network_path <> 'provider' OR provider_task_type <> ''),
    CHECK (network_path = 'provider' OR provider_task_type = ''),
    CHECK (action <> 'task' OR provider_task_type IN (
        'ps','pwd','cd','terminate_process','kill_implant','reconfigure'
    )),
    CHECK (action <> 'exec' OR provider_task_type IN ('','exec')),
    CHECK (action <> 'file_list' OR provider_task_type IN ('','ls')),
    CHECK (action <> 'download' OR provider_task_type IN ('','download')),
    CHECK (action <> 'upload' OR provider_task_type IN ('','upload')),
    CHECK (network_path <> 'provider' OR target_port IS NULL),
    CHECK (network_path = 'provider' OR target_port IS NOT NULL),
    CHECK (attribution_method_snapshot <> ''),
    CHECK (attribution_method_snapshot <> 'operator_attested'
           OR (attribution_note_snapshot <> ''
               AND attributed_by_snapshot <> ''
               AND attributed_by_user_id_snapshot IS NOT NULL)),
    CHECK (classifier_version <> ''),
    CHECK (
        network_path <> 'task_egress'
        OR (egress_reservation_id IS NOT NULL
            AND egress_runner_id IS NOT NULL
            AND egress_scope_revision IS NOT NULL
            AND egress_expires_at IS NOT NULL)
    ),
    CHECK (
        network_path = 'task_egress'
        OR (egress_reservation_id IS NULL
            AND egress_runner_id IS NULL
            AND egress_scope_revision IS NULL
            AND egress_expires_at IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS postex_actions_idem
    ON postex_actions (session_id, actor_id, idempotency_key)
    WHERE idempotency_key <> '';
CREATE UNIQUE INDEX IF NOT EXISTS postex_actions_external_task
    ON postex_actions (session_id, external_task_id)
    WHERE external_task_id <> '';
CREATE INDEX IF NOT EXISTS postex_actions_session_time
    ON postex_actions (session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS postex_actions_session_pending
    ON postex_actions (session_id, status)
    WHERE status = 'awaiting_approval';
CREATE INDEX IF NOT EXISTS postex_actions_company_time
    ON postex_actions (company_id, created_at DESC);
CREATE INDEX IF NOT EXISTS postex_actions_task_time
    ON postex_actions (task_id, created_at DESC)
    WHERE task_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS postex_actions_approval
    ON postex_actions (approval_id)
    WHERE approval_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS postex_actions_egress_reservation
    ON postex_actions (egress_reservation_id)
    WHERE egress_reservation_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS postex_actions_dispatch
    ON postex_actions (status, next_poll_at, id)
    WHERE status IN ('queued','dispatching','running','cancelling');

CREATE TABLE IF NOT EXISTS postex_artifacts (
    id              BIGSERIAL PRIMARY KEY,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE RESTRICT,
    session_id      BIGINT NOT NULL REFERENCES postex_sessions(id) ON DELETE RESTRICT,
    action_id       BIGINT REFERENCES postex_actions(id) ON DELETE RESTRICT,
    kind            TEXT NOT NULL DEFAULT 'output'
                      CHECK (kind IN ('output','upload','download','other')),
    filename        TEXT NOT NULL DEFAULT '',
    content_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    sha256          TEXT NOT NULL,
    storage_uri     TEXT NOT NULL,
    expires_at      TIMESTAMPTZ,
    deleted_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS postex_artifacts_company
    ON postex_artifacts (company_id, created_at DESC);
CREATE INDEX IF NOT EXISTS postex_artifacts_session
    ON postex_artifacts (session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS postex_artifacts_action
    ON postex_artifacts (action_id, created_at DESC)
    WHERE action_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS postex_artifacts_sha
    ON postex_artifacts (sha256);

CREATE TABLE IF NOT EXISTS finding_postex_actions (
    id          BIGSERIAL PRIMARY KEY,
    finding_id  BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    action_id   BIGINT NOT NULL REFERENCES postex_actions(id) ON DELETE RESTRICT,
    role        TEXT NOT NULL DEFAULT 'supporting'
                  CHECK (role IN ('primary','supporting','counter')),
    note        TEXT NOT NULL DEFAULT '',
    position    INT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (finding_id, action_id)
);

CREATE INDEX IF NOT EXISTS finding_postex_actions_action
    ON finding_postex_actions (action_id, created_at DESC);

ALTER TABLE intercept_pending ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_intercept_pending_expiry
    ON intercept_pending (expires_at)
    WHERE status = 'pending';

ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS asset_id
    BIGINT REFERENCES assets(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS postex_session_id
    BIGINT REFERENCES postex_sessions(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS postex_action_id
    BIGINT REFERENCES postex_actions(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS approval_id
    BIGINT REFERENCES intercept_pending(id) ON DELETE SET NULL;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS network_path
    TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS egress_reservation_id UUID;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS egress_runner_id UUID;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS egress_scope_revision BIGINT;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS risk_tier
    TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_audit_events_postex_action
    ON audit_events (postex_action_id, occurred_at DESC)
    WHERE postex_action_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_audit_events_postex_session
    ON audit_events (postex_session_id, occurred_at DESC)
    WHERE postex_session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_audit_events_egress_reservation
    ON audit_events (egress_reservation_id, occurred_at DESC)
    WHERE egress_reservation_id IS NOT NULL;

DROP TRIGGER IF EXISTS trg_c2_providers_upd ON c2_providers;
CREATE TRIGGER trg_c2_providers_upd BEFORE UPDATE ON c2_providers
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_webshell_connections_upd ON webshell_connections;
CREATE TRIGGER trg_webshell_connections_upd BEFORE UPDATE ON webshell_connections
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_postex_sessions_upd ON postex_sessions;
CREATE TRIGGER trg_postex_sessions_upd BEFORE UPDATE ON postex_sessions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_postex_actions_upd ON postex_actions;
CREATE TRIGGER trg_postex_actions_upd BEFORE UPDATE ON postex_actions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

INSERT INTO settings(key, value) VALUES
    ('access.enabled', 'false'),
    ('access.task_egress.enabled', 'false'),
    ('c2.enabled', 'false'),
    ('access.policy_epoch', '0')
ON CONFLICT (key) DO NOTHING;

-- Rebuild the canonical asset merge from 0062. Access rows point at assets
-- with RESTRICT, so they must be rewritten to the keeper before the duplicate
-- row is deleted. The action ledger keeps its label snapshot.
CREATE OR REPLACE FUNCTION suncrow_merge_duplicate_assets() RETURNS INTEGER
LANGUAGE plpgsql AS $$
DECLARE
    grp RECORD;
    keeper BIGINT;
    dup BIGINT;
    i INTEGER;
    merged INTEGER := 0;
BEGIN
    FOR grp IN
        SELECT canonical_key, array_agg(id ORDER BY id) AS ids
        FROM assets
        WHERE COALESCE(canonical_key,'') <> ''
        GROUP BY canonical_key
        HAVING count(*) > 1
    LOOP
        keeper := grp.ids[1];
        FOR i IN 2..array_length(grp.ids, 1) LOOP
            dup := grp.ids[i];

            UPDATE assets a SET
                company_id = CASE
                    WHEN a.company_source = 'explicit' AND a.company_id IS NOT NULL THEN a.company_id
                    WHEN b.company_source = 'explicit' AND b.company_id IS NOT NULL THEN b.company_id
                    ELSE COALESCE(a.company_id, b.company_id)
                END,
                company_source = CASE
                    WHEN a.company_source = 'explicit' AND a.company_id IS NOT NULL THEN 'explicit'
                    WHEN b.company_source = 'explicit' AND b.company_id IS NOT NULL THEN 'explicit'
                    WHEN a.company_id IS NULL THEN b.company_source
                    ELSE a.company_source
                END,
                task_ids = (SELECT ARRAY(SELECT DISTINCT unnest(a.task_ids || b.task_ids))),
                domain = COALESCE(NULLIF(a.domain,''), b.domain),
                root_domain = COALESCE(NULLIF(a.root_domain,''), b.root_domain),
                ip = COALESCE(NULLIF(a.ip,''), b.ip),
                c_segment = COALESCE(a.c_segment, b.c_segment),
                port = COALESCE(a.port, b.port),
                icp = COALESCE(NULLIF(a.icp,''), b.icp),
                bound_domains = (SELECT ARRAY(SELECT DISTINCT unnest(a.bound_domains || b.bound_domains))),
                open_ports = (SELECT ARRAY(SELECT DISTINCT unnest(a.open_ports || b.open_ports))),
                record_type = COALESCE(NULLIF(a.record_type,''), b.record_type),
                record_value = (SELECT ARRAY(SELECT DISTINCT unnest(COALESCE(a.record_value,'{}') || COALESCE(b.record_value,'{}')))),
                bundle_id = COALESCE(NULLIF(a.bundle_id,''), b.bundle_id),
                app_name = COALESCE(NULLIF(a.app_name,''), b.app_name),
                category = COALESCE(NULLIF(a.category,''), b.category),
                app_description = COALESCE(NULLIF(a.app_description,''), b.app_description),
                app_icp = COALESCE(NULLIF(a.app_icp,''), b.app_icp),
                url = COALESCE(NULLIF(a.url,''), b.url),
                service_type = COALESCE(NULLIF(a.service_type,''), b.service_type),
                service_name = COALESCE(NULLIF(a.service_name,''), b.service_name),
                favicon_mmh3 = COALESCE(NULLIF(a.favicon_mmh3,''), b.favicon_mmh3),
                favicon_url = COALESCE(NULLIF(a.favicon_url,''), b.favicon_url),
                status_code = COALESCE(a.status_code, b.status_code),
                content_length = COALESCE(a.content_length, b.content_length),
                page_title = COALESCE(NULLIF(a.page_title,''), b.page_title),
                technologies = (SELECT ARRAY(SELECT DISTINCT unnest(a.technologies || b.technologies))),
                auth = (SELECT ARRAY(SELECT DISTINCT unnest(a.auth || b.auth))),
                method = COALESCE(NULLIF(a.method,''), b.method),
                params = (SELECT ARRAY(SELECT DISTINCT unnest(a.params || b.params))),
                extra = b.extra || a.extra,
                tls = b.tls || a.tls,
                tags = (SELECT ARRAY(SELECT DISTINCT unnest(a.tags || b.tags))),
                web_server = COALESCE(NULLIF(a.web_server,''), b.web_server),
                cdn_name = COALESCE(NULLIF(a.cdn_name,''), b.cdn_name),
                jarm = COALESCE(NULLIF(a.jarm,''), b.jarm),
                response_body_hash = COALESCE(NULLIF(a.response_body_hash,''), b.response_body_hash),
                country_code = COALESCE(NULLIF(a.country_code,''), b.country_code),
                screenshot_artifact_id = COALESCE(a.screenshot_artifact_id, b.screenshot_artifact_id),
                screenshot_attempted_at = COALESCE(a.screenshot_attempted_at, b.screenshot_attempted_at),
                primary_source_kind = COALESCE(NULLIF(a.primary_source_kind,''), b.primary_source_kind),
                primary_source_ref = COALESCE(NULLIF(a.primary_source_ref,''), b.primary_source_ref),
                source_count = GREATEST(a.source_count, b.source_count),
                quality = CASE WHEN a.quality = 'ok' OR b.quality = 'ok' THEN 'ok' ELSE a.quality END,
                quality_reason = CASE WHEN a.quality = 'ok' OR b.quality = 'ok' THEN NULL
                                      ELSE COALESCE(NULLIF(a.quality_reason,''), b.quality_reason) END,
                first_seen = LEAST(a.first_seen, b.first_seen),
                last_seen = GREATEST(a.last_seen, b.last_seen)
            FROM assets b
            WHERE a.id = keeper AND b.id = dup;

            INSERT INTO asset_provenance(
                asset_id, source_kind, source_ref, engine, external_id,
                source_observed_at, retrieved_at, confidence, metadata)
            SELECT keeper, source_kind, source_ref, engine, external_id,
                   source_observed_at, retrieved_at, confidence, metadata
            FROM asset_provenance WHERE asset_id = dup
            ON CONFLICT (asset_id, source_kind, source_ref, engine, external_id) DO NOTHING;
            DELETE FROM asset_provenance WHERE asset_id = dup;

            INSERT INTO task_asset_links(task_id, asset_id, source, source_summary)
            SELECT task_id, keeper, source, source_summary
            FROM task_asset_links WHERE asset_id = dup
            ON CONFLICT (task_id, asset_id) DO NOTHING;
            DELETE FROM task_asset_links WHERE asset_id = dup;

            INSERT INTO exploration_anchors(node_id, asset_id)
            SELECT node_id, keeper FROM exploration_anchors WHERE asset_id = dup
            ON CONFLICT (node_id, asset_id) DO NOTHING;
            DELETE FROM exploration_anchors WHERE asset_id = dup;

            UPDATE scan_import_items SET asset_id = keeper WHERE asset_id = dup;
            UPDATE asset_source_run_items SET asset_id = keeper WHERE asset_id = dup;

            UPDATE findings f SET asset_ids = (
                SELECT COALESCE(jsonb_agg(DISTINCT v), '[]'::jsonb)
                FROM (
                    SELECT CASE WHEN elem = to_jsonb(dup) THEN to_jsonb(keeper) ELSE elem END AS v
                    FROM jsonb_array_elements(f.asset_ids) elem
                ) s
            )
            WHERE f.asset_ids @> to_jsonb(dup);

            UPDATE webshell_connections SET asset_id = keeper WHERE asset_id = dup;
            UPDATE postex_sessions SET asset_id = keeper WHERE asset_id = dup;
            UPDATE postex_actions SET asset_id = keeper WHERE asset_id = dup;
            UPDATE audit_events SET asset_id = keeper WHERE asset_id = dup;

            DELETE FROM assets WHERE id = dup;

            UPDATE assets a SET
                source_count = GREATEST(
                    1,
                    (SELECT count(DISTINCT p.source_kind) FROM asset_provenance p WHERE p.asset_id = a.id)
                ),
                primary_source_kind = COALESCE((
                    SELECT p.source_kind FROM asset_provenance p
                    WHERE p.asset_id = a.id
                    ORDER BY CASE p.source_kind
                                 WHEN 'manual' THEN 100
                                 WHEN 'scan' THEN 80
                                 WHEN 'agent' THEN 60
                                 WHEN 'fofa' THEN 40
                                 WHEN 'scopesentry' THEN 35
                                 WHEN 'import' THEN 30
                                 WHEN 'system' THEN 20
                                 ELSE 0 END DESC,
                             p.retrieved_at DESC, p.id DESC
                    LIMIT 1
                ), a.primary_source_kind),
                primary_source_ref = COALESCE((
                    SELECT p.source_ref FROM asset_provenance p
                    WHERE p.asset_id = a.id
                    ORDER BY CASE p.source_kind
                                 WHEN 'manual' THEN 100
                                 WHEN 'scan' THEN 80
                                 WHEN 'agent' THEN 60
                                 WHEN 'fofa' THEN 40
                                 WHEN 'scopesentry' THEN 35
                                 WHEN 'import' THEN 30
                                 WHEN 'system' THEN 20
                                 ELSE 0 END DESC,
                             p.retrieved_at DESC, p.id DESC
                    LIMIT 1
                ), a.primary_source_ref)
            WHERE a.id = keeper;

            merged := merged + 1;
        END LOOP;
    END LOOP;
    RETURN merged;
END
$$;
