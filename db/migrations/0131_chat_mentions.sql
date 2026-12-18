-- Unified conversation resource references, immutable message snapshots,
-- idempotent submissions and durable dispatch outbox.
--
-- Existing domain tables keep their own primary keys. A permanent resource_ref
-- is allocated once and never reused; deleting the underlying object records a
-- tombstone instead of removing the conversation identity.

CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

CREATE TABLE IF NOT EXISTS resource_refs (
    id          BIGSERIAL PRIMARY KEY,
    entity_kind TEXT NOT NULL CHECK (entity_kind ~ '^[a-z][a-z0-9_]{0,31}$'),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS resource_ref_state (
    resource_ref_id BIGINT PRIMARY KEY REFERENCES resource_refs(id) ON DELETE CASCADE,
    lifecycle       TEXT NOT NULL DEFAULT 'active'
                    CHECK (lifecycle IN ('active', 'merged', 'deleted', 'redacted')),
    canonical_ref_id BIGINT REFERENCES resource_refs(id),
    safe_label      TEXT NOT NULL DEFAULT '',
    first_seen_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    merged_at       TIMESTAMPTZ,
    deleted_at      TIMESTAMPTZ,
    redacted_at     TIMESTAMPTZ,
    purge_after     TIMESTAMPTZ,
    revision        BIGINT NOT NULL DEFAULT 1,
    CONSTRAINT ck_resource_ref_merged_target CHECK (
        (lifecycle = 'merged' AND canonical_ref_id IS NOT NULL AND canonical_ref_id <> resource_ref_id)
        OR (lifecycle <> 'merged' AND canonical_ref_id IS NULL)
    )
);
CREATE INDEX IF NOT EXISTS idx_resource_ref_state_canonical
    ON resource_ref_state(canonical_ref_id) WHERE canonical_ref_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS resource_ref_events (
    id              BIGSERIAL PRIMARY KEY,
    resource_ref_id BIGINT NOT NULL REFERENCES resource_refs(id) ON DELETE CASCADE,
    event_type      TEXT NOT NULL
                    CHECK (event_type IN ('linked', 'merged', 'unmerged', 'deleted', 'restored', 'redacted')),
    actor_id        BIGINT,
    source          TEXT NOT NULL,
    occurred_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    metadata        JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_resource_ref_events_ref
    ON resource_ref_events(resource_ref_id, id DESC);

CREATE TABLE IF NOT EXISTS resource_ref_findings (
    resource_ref_id BIGINT PRIMARY KEY REFERENCES resource_refs(id) ON DELETE CASCADE,
    finding_id      BIGINT UNIQUE REFERENCES findings(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_resource_ref_findings_finding
    ON resource_ref_findings(finding_id) WHERE finding_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS resource_ref_companies (
    resource_ref_id BIGINT PRIMARY KEY REFERENCES resource_refs(id) ON DELETE CASCADE,
    company_id      BIGINT UNIQUE REFERENCES companies(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_resource_ref_companies_company
    ON resource_ref_companies(company_id) WHERE company_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS resource_ref_assets (
    resource_ref_id BIGINT PRIMARY KEY REFERENCES resource_refs(id) ON DELETE CASCADE,
    asset_ref_id    BIGINT UNIQUE REFERENCES asset_refs(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_resource_ref_assets_asset
    ON resource_ref_assets(asset_ref_id) WHERE asset_ref_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS resource_search_documents (
    resource_ref_id          BIGINT PRIMARY KEY REFERENCES resource_refs(id) ON DELETE CASCADE,
    entity_kind              TEXT NOT NULL,
    lifecycle                TEXT NOT NULL DEFAULT 'active',
    freshness                TEXT NOT NULL DEFAULT 'fresh'
                             CHECK (freshness IN ('fresh', 'stale', 'unknown')),
    scope_keys               TEXT[] NOT NULL DEFAULT '{}',
    label                    TEXT NOT NULL DEFAULT '',
    description              TEXT NOT NULL DEFAULT '',
    normalized_identifiers   TEXT[] NOT NULL DEFAULT '{}',
    facets                   JSONB NOT NULL DEFAULT '{}',
    search_text              TEXT NOT NULL DEFAULT '',
    search_tsv               TSVECTOR,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_resource_search_kind_lifecycle
    ON resource_search_documents(entity_kind, lifecycle);
CREATE INDEX IF NOT EXISTS idx_resource_search_scope
    ON resource_search_documents USING GIN(scope_keys);
CREATE INDEX IF NOT EXISTS idx_resource_search_facets
    ON resource_search_documents USING GIN(facets);
CREATE INDEX IF NOT EXISTS idx_resource_search_tsv
    ON resource_search_documents USING GIN(search_tsv);
CREATE INDEX IF NOT EXISTS idx_resource_search_label_prefix
    ON resource_search_documents(lower(label) text_pattern_ops);
CREATE INDEX IF NOT EXISTS idx_resource_search_text_trgm
    ON resource_search_documents USING GIN(search_text gin_trgm_ops);

CREATE TABLE IF NOT EXISTS message_envelopes (
    message_uid    UUID PRIMARY KEY,
    actor_id       BIGINT NOT NULL DEFAULT 0,
    entry_kind     TEXT NOT NULL
                    CHECK (entry_kind IN ('chat', 'draft_chat', 'task_chat', 'worker', 'side_question', 'bridge')),
    scope_id       TEXT NOT NULL,
    content_version SMALLINT NOT NULL CHECK (content_version >= 2),
    parts          JSONB NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_message_envelopes_scope
    ON message_envelopes(actor_id, entry_kind, scope_id, created_at DESC);

CREATE TABLE IF NOT EXISTS mention_snapshots (
    id               BIGSERIAL PRIMARY KEY,
    schema_version   INTEGER NOT NULL,
    entity_kind      TEXT NOT NULL,
    resource_ref_id  BIGINT NOT NULL REFERENCES resource_refs(id),
    canonical_ref_id BIGINT NOT NULL REFERENCES resource_refs(id),
    lifecycle        TEXT NOT NULL
                     CHECK (lifecycle IN ('active', 'merged', 'deleted', 'redacted')),
    freshness        TEXT NOT NULL
                     CHECK (freshness IN ('fresh', 'stale', 'unknown')),
    display_label    TEXT,
    display_metadata JSONB NOT NULL DEFAULT '{}',
    agent_payload    JSONB NOT NULL,
    payload_sha256   TEXT NOT NULL,
    snapshot_hash    TEXT NOT NULL,
    truncation       JSONB NOT NULL DEFAULT '{}',
    resolved_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_mention_snapshots_ref
    ON mention_snapshots(resource_ref_id, id DESC);

CREATE TABLE IF NOT EXISTS message_bindings (
    message_uid             UUID NOT NULL REFERENCES message_envelopes(message_uid) ON DELETE CASCADE,
    mention_id              TEXT NOT NULL CHECK (mention_id ~ '^[a-z][a-z0-9_-]{0,31}$'),
    first_ordinal           INTEGER NOT NULL CHECK (first_ordinal >= 0),
    source_ref              JSONB NOT NULL,
    canonical_ref           JSONB NOT NULL,
    selected_hash           TEXT,
    resolved_preview_hash   TEXT NOT NULL,
    resolution_result       TEXT NOT NULL
                            CHECK (resolution_result IN ('resolved', 'merged_notice', 'updated_notice')),
    snapshot_id             BIGINT NOT NULL UNIQUE REFERENCES mention_snapshots(id),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (message_uid, mention_id)
);
CREATE INDEX IF NOT EXISTS idx_message_bindings_canonical
    ON message_bindings((canonical_ref->>'resource_ref_id'));

CREATE TABLE IF NOT EXISTS message_submissions (
    actor_id           BIGINT NOT NULL,
    entry_kind         TEXT NOT NULL,
    scope_id           TEXT NOT NULL,
    client_message_id  TEXT NOT NULL,
    payload_hash       TEXT NOT NULL,
    message_uid        UUID NOT NULL UNIQUE REFERENCES message_envelopes(message_uid) ON DELETE CASCADE,
    committed_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (actor_id, entry_kind, scope_id, client_message_id)
);
CREATE INDEX IF NOT EXISTS idx_message_submissions_message
    ON message_submissions(message_uid);

CREATE TABLE IF NOT EXISTS message_dispatch_outbox (
    message_uid   UUID NOT NULL REFERENCES message_envelopes(message_uid) ON DELETE CASCADE,
    pipeline      TEXT NOT NULL
                  CHECK (pipeline IN ('agent', 'worker', 'side_question', 'task_agent')),
    state         TEXT NOT NULL DEFAULT 'pending'
                  CHECK (state IN ('pending', 'claimed', 'dispatched', 'failed')),
    attempts      INTEGER NOT NULL DEFAULT 0,
    available_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error    TEXT NOT NULL DEFAULT '',
    entry_data    JSONB NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (message_uid, pipeline)
);
CREATE INDEX IF NOT EXISTS idx_message_dispatch_due
    ON message_dispatch_outbox(state, available_at);

ALTER TABLE activity ADD COLUMN IF NOT EXISTS message_uid UUID;
ALTER TABLE activity ADD COLUMN IF NOT EXISTS content_version SMALLINT;
ALTER TABLE activity ADD COLUMN IF NOT EXISTS parts JSONB;
CREATE INDEX IF NOT EXISTS idx_activity_message
    ON activity(message_uid) WHERE message_uid IS NOT NULL;

ALTER TABLE conversation_activities ADD COLUMN IF NOT EXISTS message_uid UUID;
ALTER TABLE conversation_activities ADD COLUMN IF NOT EXISTS content_version SMALLINT;
ALTER TABLE conversation_activities ADD COLUMN IF NOT EXISTS parts JSONB;
CREATE INDEX IF NOT EXISTS idx_conv_activity_message
    ON conversation_activities(message_uid) WHERE message_uid IS NOT NULL;

ALTER TABLE side_question_requests ADD COLUMN IF NOT EXISTS message_uid UUID;
ALTER TABLE side_question_requests ADD COLUMN IF NOT EXISTS content_version SMALLINT;
ALTER TABLE side_question_requests ADD COLUMN IF NOT EXISTS parts JSONB;
ALTER TABLE side_question_requests ADD COLUMN IF NOT EXISTS agent_prompt TEXT NOT NULL DEFAULT '';
ALTER TABLE side_question_requests ADD COLUMN IF NOT EXISTS context_snapshot JSONB;
CREATE INDEX IF NOT EXISTS idx_side_request_message
    ON side_question_requests(message_uid) WHERE message_uid IS NOT NULL;

-- A new-session draft is created before the first message so that creation,
-- upload handoff and the first send share one idempotent scope. Older rows keep
-- NULL and retain their existing create-then-send behaviour.
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS draft_id TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS uq_conversations_draft_id
    ON conversations(draft_id) WHERE draft_id IS NOT NULL;

-- Allocate a permanent identity. The caller is responsible for writing the
-- kind-specific mapping in the same transaction.
CREATE OR REPLACE FUNCTION new_resource_ref(p_kind TEXT, p_label TEXT) RETURNS BIGINT AS $$
DECLARE
    rid BIGINT;
BEGIN
    INSERT INTO resource_refs(entity_kind) VALUES (p_kind) RETURNING id INTO rid;
    INSERT INTO resource_ref_state(resource_ref_id, lifecycle, safe_label)
    VALUES (rid, 'active', left(COALESCE(p_label, ''), 240));
    INSERT INTO resource_ref_events(resource_ref_id, event_type, source)
    VALUES (rid, 'linked', 'domain_trigger');
    RETURN rid;
END;
$$ LANGUAGE plpgsql;

-- Follow canonical aliases with a hard depth limit. The final identity is
-- returned even when its lifecycle is deleted/redacted; resolution applies the
-- publication rules separately. NULL means a cycle or a broken chain.
CREATE OR REPLACE FUNCTION canonical_resource_ref(p_ref BIGINT) RETURNS BIGINT AS $$
DECLARE
    cur BIGINT := p_ref;
    nxt BIGINT;
    life TEXT;
    seen BIGINT[] := ARRAY[p_ref];
    i INTEGER;
BEGIN
    FOR i IN 1..32 LOOP
        SELECT lifecycle, canonical_ref_id INTO life, nxt
        FROM resource_ref_state WHERE resource_ref_id = cur;
        IF NOT FOUND OR life <> 'merged' OR nxt IS NULL THEN
            RETURN cur;
        END IF;
        IF nxt = ANY(seen) THEN
            RETURN NULL;
        END IF;
        seen := array_append(seen, nxt);
        cur := nxt;
    END LOOP;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION merge_resource_refs(
    p_from BIGINT,
    p_to BIGINT,
    p_source TEXT DEFAULT 'domain'
) RETURNS VOID AS $$
DECLARE
    target BIGINT;
BEGIN
    IF p_from = p_to THEN
        RETURN;
    END IF;
    target := canonical_resource_ref(p_to);
    IF target IS NULL OR target = p_from THEN
        RETURN;
    END IF;
    UPDATE resource_ref_state
    SET lifecycle = 'merged',
        canonical_ref_id = target,
        merged_at = COALESCE(merged_at, now()),
        revision = revision + 1
    WHERE resource_ref_id = p_from
      AND lifecycle <> 'redacted'
      AND (lifecycle <> 'merged' OR canonical_ref_id <> target);
    IF FOUND THEN
        INSERT INTO resource_ref_events(resource_ref_id, event_type, source, metadata)
        VALUES (p_from, 'merged', p_source, jsonb_build_object('canonical_ref_id', target));
        -- Keep aliases flat so a later merge can be resolved in one hop.
        UPDATE resource_ref_state
        SET canonical_ref_id = target, revision = revision + 1
        WHERE canonical_ref_id = p_from AND lifecycle = 'merged' AND resource_ref_id <> target;
        DELETE FROM resource_search_documents WHERE resource_ref_id = p_from;
    END IF;
END;
$$ LANGUAGE plpgsql;

-- Rebuild the caller-safe search projection for one permanent identity. This is
-- deliberately a whitelist: credentials, arbitrary extra JSON, reports and raw
-- evidence never enter this table.
CREATE OR REPLACE FUNCTION refresh_resource_search_document(p_ref BIGINT) RETURNS VOID AS $$
DECLARE
    kind TEXT;
    life TEXT;
    safe TEXT;
    label TEXT := '';
    descr TEXT := '';
    ids TEXT[] := '{}';
    scopes TEXT[] := '{}';
    facet JSONB := '{}';
    fresh TEXT := 'fresh';
    owner_label TEXT := '';
    anchor_id BIGINT;
    plane TEXT;
    asset_kind TEXT;
    status_text TEXT;
    scope_text TEXT := '';
BEGIN
    SELECT r.entity_kind, s.lifecycle, s.safe_label
      INTO kind, life, safe
      FROM resource_refs r JOIN resource_ref_state s ON s.resource_ref_id = r.id
     WHERE r.id = p_ref;
    IF NOT FOUND OR life <> 'active' THEN
        DELETE FROM resource_search_documents WHERE resource_ref_id = p_ref;
        RETURN;
    END IF;

    IF kind = 'finding' THEN
        SELECT f.id,
               COALESCE(NULLIF(f.name, ''), NULLIF(f.vulnclass, ''), 'Finding #' || f.id::text),
               concat_ws(' · ', NULLIF(f.severity, ''), NULLIF(f.status, ''), left(f.summary, 240)),
               array_remove(ARRAY[
                   lower(COALESCE(f.name, '')),
                   lower(COALESCE(f.vulnclass, '')),
                   f.id::text
               ], ''),
               jsonb_strip_nulls(jsonb_build_object(
                   'severity', NULLIF(f.severity, ''),
                   'status', NULLIF(f.status, '')
               ))
          INTO anchor_id, label, descr, ids, facet
          FROM resource_ref_findings m JOIN findings f ON f.id = m.finding_id
         WHERE m.resource_ref_id = p_ref;
    ELSIF kind = 'company' THEN
        SELECT c.id, c.name, c.nkey,
               array_remove(ARRAY[lower(c.name), c.nkey, c.id::text], ''),
               jsonb_strip_nulls(jsonb_build_object('status', 'active'))
          INTO anchor_id, label, descr, ids, facet
          FROM resource_ref_companies m JOIN companies c ON c.id = m.company_id
         WHERE m.resource_ref_id = p_ref;
        IF FOUND THEN
            scopes := ARRAY['company:' || anchor_id::text];
        END IF;
    ELSIF kind = 'asset' THEN
        SELECT a.id, a.plane, a.kind
          INTO anchor_id, plane, asset_kind
          FROM resource_ref_assets m JOIN asset_refs a ON a.id = m.asset_ref_id
         WHERE m.resource_ref_id = p_ref;
        IF NOT FOUND THEN
            DELETE FROM resource_search_documents WHERE resource_ref_id = p_ref;
            RETURN;
        END IF;
        SELECT CASE WHEN os.kind = 'company' THEN 'company:' || os.company_id::text ELSE 'unassigned' END,
               COALESCE(c.name, '')
          INTO scope_text, owner_label
          FROM asset_refs a
          JOIN asset_owner_scopes os ON os.id = a.owner_scope_id
          LEFT JOIN companies c ON c.id = os.company_id
         WHERE a.id = anchor_id;
        IF COALESCE(scope_text, '') <> '' THEN
            scopes := ARRAY[scope_text];
        END IF;
        facet := jsonb_build_object('plane', plane, 'asset_kind', asset_kind);

        IF plane = 'external' THEN
            SELECT
                COALESCE(NULLIF(a.app_name, ''), NULLIF(a.page_title, ''), NULLIF(a.domain, ''),
                         NULLIF(a.ip, ''), NULLIF(a.url, ''), NULLIF(a.service_name, ''), r.ref_key),
                concat_ws(' · ', NULLIF(a.type, ''), NULLIF(a.ip, ''), NULLIF(a.domain, ''),
                          NULLIF(a.page_title, ''), NULLIF(a.service_name, '')),
                array_remove(ARRAY[
                    lower(COALESCE(a.domain, '')), lower(COALESCE(a.root_domain, '')),
                    lower(COALESCE(a.ip, '')), lower(COALESCE(a.url, '')),
                    lower(COALESCE(a.app_name, '')), lower(COALESCE(a.bundle_id, '')),
                    lower(COALESCE(a.page_title, '')), lower(COALESCE(a.service_name, ''))
                ], '')
              INTO label, descr, ids
              FROM assets a JOIN asset_refs r ON r.local_id = a.id AND r.plane = 'external'
             WHERE a.id = anchor_id
             LIMIT 1;
            IF label IS NULL THEN
                SELECT a.display_name, a.ref_key, array_remove(ARRAY[lower(a.display_name), lower(a.ref_key)], '')
                  INTO label, descr, ids
                  FROM asset_refs a WHERE a.id = (
                    SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
            END IF;
        ELSIF plane = 'intranet' AND asset_kind = 'host' THEN
            SELECT COALESCE(NULLIF(h.fqdn, ''), NULLIF(h.hostname, ''), h.host_key),
                   concat_ws(' · ', NULLIF(h.operating_system, ''), NULLIF(h.join_state, ''),
                             NULLIF(array_to_string(h.critical_roles, ' / '), '')),
                   array_remove(ARRAY[
                       lower(COALESCE(h.fqdn, '')), lower(COALESCE(h.hostname, ''))
                   ] || ARRAY(SELECT lower(x) FROM unnest(h.ip_addresses) x), ''),
                   h.status
              INTO label, descr, ids, status_text
              FROM intranet_hosts h
             WHERE h.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
            facet := facet || jsonb_strip_nulls(jsonb_build_object('join_state', NULLIF((SELECT join_state FROM intranet_hosts WHERE ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref)), '')));
        ELSIF plane = 'intranet' AND asset_kind = 'identity' THEN
            SELECT COALESCE(NULLIF(i.display_name, ''), NULLIF(i.upn, ''), NULLIF(i.username, ''), i.identity_key),
                   concat_ws(' · ', NULLIF(i.identity_source, ''), NULLIF(i.subtype, ''),
                             NULLIF(array_to_string(i.roles, ' / '), '')),
                   array_remove(ARRAY[
                       lower(COALESCE(i.username, '')), lower(COALESCE(i.upn, '')),
                       lower(COALESCE(i.sid, '')), lower(COALESCE(i.display_name, ''))
                   ], ''),
                   i.status
              INTO label, descr, ids, status_text
              FROM intranet_identities i
             WHERE i.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'intranet' AND asset_kind = 'service' THEN
            SELECT COALESCE(NULLIF(s.service_name, ''), NULLIF(s.product, ''), s.service_key),
                   concat_ws(' · ', NULLIF(s.product, ''), NULLIF(s.version, ''),
                             NULLIF(s.protocol, ''), NULLIF(s.port::text, '')),
                   array_remove(ARRAY[
                       lower(COALESCE(s.service_name, '')), lower(COALESCE(s.product, '')),
                       COALESCE(s.port::text, '')
                   ], ''),
                   s.status
              INTO label, descr, ids, status_text
              FROM intranet_services s
             WHERE s.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'intranet' AND asset_kind = 'app' THEN
            SELECT COALESCE(NULLIF(a.name, ''), a.app_key),
                   concat_ws(' · ', NULLIF(a.sub_type, ''), NULLIF(array_to_string(a.tech_stack, ' / '), '')),
                   array_remove(ARRAY[lower(COALESCE(a.name, '')), lower(COALESCE(a.url, ''))], ''),
                   a.status
              INTO label, descr, ids, status_text
              FROM intranet_apps a
             WHERE a.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'intranet' AND asset_kind = 'endpoint' THEN
            SELECT COALESCE(NULLIF(concat_ws(' ', e.method, e.path), ''), NULLIF(e.url, ''), e.endpoint_key),
                   concat_ws(' · ', NULLIF(e.method, ''), NULLIF(e.path, ''), NULLIF(e.url, '')),
                   array_remove(ARRAY[
                       lower(COALESCE(e.url, '')), lower(COALESCE(e.path, '')), lower(COALESCE(e.method, ''))
                   ], ''),
                   e.status
              INTO label, descr, ids, status_text
              FROM intranet_endpoints e
             WHERE e.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'intranet' AND asset_kind = 'ad_domain' THEN
            SELECT COALESCE(NULLIF(d.fqdn, ''), NULLIF(d.netbios, ''), d.domain_key),
                   concat_ws(' · ', NULLIF(d.fqdn, ''), NULLIF(d.domain_sid, '')),
                   array_remove(ARRAY[
                       lower(COALESCE(d.fqdn, '')), lower(COALESCE(d.netbios, '')), lower(COALESCE(d.domain_key, ''))
                   ], ''),
                   d.status
              INTO label, descr, ids, status_text
              FROM ad_domains d
             WHERE d.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'intranet' AND asset_kind = 'ad_forest' THEN
            SELECT COALESCE(NULLIF(f.name, ''), NULLIF(f.root_domain, ''), f.forest_key),
                   concat_ws(' · ', NULLIF(f.root_domain, ''), NULLIF(f.forest_root_sid, '')),
                   array_remove(ARRAY[
                       lower(COALESCE(f.name, '')), lower(COALESCE(f.root_domain, ''))
                   ], ''),
                   f.status
              INTO label, descr, ids, status_text
              FROM ad_forests f
             WHERE f.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'cloud' AND asset_kind = 'aad_tenant' THEN
            SELECT COALESCE(NULLIF(t.display_name, ''), t.tenant_id),
                   concat_ws(' · ', NULLIF(t.cloud_environment, ''), NULLIF(t.service_provider, '')),
                   array_remove(ARRAY[
                       lower(COALESCE(t.display_name, '')), lower(COALESCE(t.tenant_id, ''))
                   ] || ARRAY(SELECT lower(x) FROM unnest(t.verified_domains) x), ''),
                   t.sync_status
              INTO label, descr, ids, status_text
              FROM cloud_tenants t
             WHERE t.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'cloud' AND asset_kind = 'identity_principal' THEN
            SELECT COALESCE(NULLIF(i.display_name, ''), NULLIF(i.upn, ''), i.object_id),
                   concat_ws(' · ', NULLIF(i.identity_kind, ''), NULLIF(i.origin, ''),
                             NULLIF(array_to_string(i.roles, ' / '), '')),
                   array_remove(ARRAY[
                       lower(COALESCE(i.upn, '')), lower(COALESCE(i.object_id, '')),
                       lower(COALESCE(i.on_prem_sid, ''))
                   ], ''),
                   i.status
              INTO label, descr, ids, status_text
              FROM cloud_identities i
             WHERE i.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'cloud' AND asset_kind = 'app_sp' THEN
            SELECT COALESCE(NULLIF(a.display_name, ''), a.app_id),
                   concat_ws(' · ', NULLIF(a.app_sub_type, ''), NULLIF(a.publisher, ''), NULLIF(a.consent_state, '')),
                   array_remove(ARRAY[
                       lower(COALESCE(a.display_name, '')), lower(COALESCE(a.app_id, '')),
                       lower(COALESCE(a.service_principal_id, ''))
                   ], ''),
                   a.status
              INTO label, descr, ids, status_text
              FROM cloud_applications a
             WHERE a.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        ELSIF plane = 'cloud' AND asset_kind = 'device' THEN
            SELECT COALESCE(NULLIF(d.display_name, ''), NULLIF(d.hostname, ''), d.device_id),
                   concat_ws(' · ', NULLIF(d.management_state, ''), NULLIF(d.compliance_state, '')),
                   array_remove(ARRAY[
                       lower(COALESCE(d.display_name, '')), lower(COALESCE(d.hostname, '')),
                       lower(COALESCE(d.device_id, ''))
                   ] || ARRAY(SELECT lower(x) FROM unnest(d.ip_addresses) x), ''),
                   d.status
              INTO label, descr, ids, status_text
              FROM cloud_devices d
             WHERE d.ref_id = (SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        END IF;

        IF status_text IN ('stale', 'error', 'configured_not_synced', 'syncing') THEN
            fresh := 'stale';
        END IF;
        IF status_text <> '' THEN
            facet := facet || jsonb_build_object('lifecycle_status', status_text);
        END IF;
        IF COALESCE(label, '') = '' THEN
            SELECT COALESCE(NULLIF(a.display_name, ''), a.ref_key)
              INTO label
              FROM asset_refs a WHERE a.id = (
                SELECT asset_ref_id FROM resource_ref_assets WHERE resource_ref_id = p_ref);
        END IF;
    END IF;

    label := COALESCE(left(label, 240), '');
    descr := concat_ws(' · ', NULLIF(left(descr, 480), ''), NULLIF(owner_label, ''));
    SELECT COALESCE(array_agg(DISTINCT v ORDER BY v), '{}')
      INTO ids FROM unnest(COALESCE(ids, '{}')) v WHERE v <> '';

    IF safe IS DISTINCT FROM label THEN
        UPDATE resource_ref_state
        SET safe_label = label, revision = revision + 1, last_seen_at = now()
        WHERE resource_ref_id = p_ref;
    ELSE
        UPDATE resource_ref_state SET last_seen_at = now() WHERE resource_ref_id = p_ref;
    END IF;

    INSERT INTO resource_search_documents(
        resource_ref_id, entity_kind, lifecycle, freshness, scope_keys,
        label, description, normalized_identifiers, facets,
        search_text, search_tsv, updated_at
    ) VALUES (
        p_ref, kind, 'active', fresh, COALESCE(scopes, '{}'),
        label, descr, COALESCE(ids, '{}'), COALESCE(facet, '{}'),
        lower(concat_ws(' ', label, descr, array_to_string(COALESCE(ids, '{}'), ' '))),
        to_tsvector('simple', concat_ws(' ', label, descr, array_to_string(COALESCE(ids, '{}'), ' '))),
        now()
    )
    ON CONFLICT (resource_ref_id) DO UPDATE SET
        entity_kind = EXCLUDED.entity_kind,
        lifecycle = EXCLUDED.lifecycle,
        freshness = EXCLUDED.freshness,
        scope_keys = EXCLUDED.scope_keys,
        label = EXCLUDED.label,
        description = EXCLUDED.description,
        normalized_identifiers = EXCLUDED.normalized_identifiers,
        facets = EXCLUDED.facets,
        search_text = EXCLUDED.search_text,
        search_tsv = EXCLUDED.search_tsv,
        updated_at = now();
END;
$$ LANGUAGE plpgsql;

-- Findings: create identity on insert, merge/unmerge aliases when duplicate_of
-- changes, refresh document on searchable changes, and tombstone on delete.
CREATE OR REPLACE FUNCTION sync_finding_resource_ref() RETURNS TRIGGER AS $$
DECLARE
    rid BIGINT;
    canonical BIGINT;
    label TEXT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        SELECT resource_ref_id INTO rid FROM resource_ref_findings WHERE finding_id = OLD.id;
        IF rid IS NOT NULL THEN
            UPDATE resource_ref_state
            SET lifecycle = 'deleted', canonical_ref_id = NULL, deleted_at = now(), revision = revision + 1
            WHERE resource_ref_id = rid AND lifecycle = 'active';
            IF FOUND THEN
                INSERT INTO resource_ref_events(resource_ref_id, event_type, source)
                VALUES (rid, 'deleted', 'findings_delete');
            END IF;
            DELETE FROM resource_search_documents WHERE resource_ref_id = rid;
        END IF;
        RETURN OLD;
    END IF;

    label := COALESCE(NULLIF(NEW.name, ''), NULLIF(NEW.vulnclass, ''), 'Finding #' || NEW.id::text);
    IF TG_OP = 'INSERT' THEN
        rid := new_resource_ref('finding', label);
        INSERT INTO resource_ref_findings(resource_ref_id, finding_id) VALUES (rid, NEW.id);
    ELSE
        SELECT resource_ref_id INTO rid FROM resource_ref_findings WHERE finding_id = NEW.id;
        IF rid IS NULL THEN
            rid := new_resource_ref('finding', label);
            INSERT INTO resource_ref_findings(resource_ref_id, finding_id) VALUES (rid, NEW.id);
        END IF;
    END IF;

    IF NEW.duplicate_of IS NOT NULL THEN
        SELECT resource_ref_id INTO canonical FROM resource_ref_findings WHERE finding_id = NEW.duplicate_of;
        IF canonical IS NOT NULL AND canonical <> rid THEN
            PERFORM merge_resource_refs(rid, canonical, 'findings_duplicate_of');
        END IF;
    ELSIF TG_OP = 'UPDATE' AND OLD.duplicate_of IS NOT NULL THEN
        UPDATE resource_ref_state
        SET lifecycle = 'active', canonical_ref_id = NULL, merged_at = NULL, revision = revision + 1
        WHERE resource_ref_id = rid AND lifecycle = 'merged';
        IF FOUND THEN
            INSERT INTO resource_ref_events(resource_ref_id, event_type, source)
            VALUES (rid, 'unmerged', 'findings_duplicate_of');
        END IF;
    END IF;

    PERFORM refresh_resource_search_document(rid);
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION sync_company_resource_ref() RETURNS TRIGGER AS $$
DECLARE
    rid BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        SELECT resource_ref_id INTO rid FROM resource_ref_companies WHERE company_id = OLD.id;
        IF rid IS NOT NULL THEN
            UPDATE resource_ref_state
            SET lifecycle = 'deleted', canonical_ref_id = NULL, deleted_at = now(), revision = revision + 1
            WHERE resource_ref_id = rid AND lifecycle = 'active';
            IF FOUND THEN
                INSERT INTO resource_ref_events(resource_ref_id, event_type, source)
                VALUES (rid, 'deleted', 'companies_delete');
            END IF;
            DELETE FROM resource_search_documents WHERE resource_ref_id = rid;
        END IF;
        RETURN OLD;
    END IF;

    IF TG_OP = 'INSERT' THEN
        rid := new_resource_ref('company', NEW.name);
        INSERT INTO resource_ref_companies(resource_ref_id, company_id) VALUES (rid, NEW.id);
    ELSE
        SELECT resource_ref_id INTO rid FROM resource_ref_companies WHERE company_id = NEW.id;
        IF rid IS NULL THEN
            rid := new_resource_ref('company', NEW.name);
            INSERT INTO resource_ref_companies(resource_ref_id, company_id) VALUES (rid, NEW.id);
        END IF;
    END IF;
    PERFORM refresh_resource_search_document(rid);
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- asset_refs is the shared registry for all three planes. Deleting it records a
-- tombstone for the permanent conversation identity; the mapping's FK then
-- clears asset_ref_id without deleting resource_refs.
CREATE OR REPLACE FUNCTION sync_asset_ref_resource_ref() RETURNS TRIGGER AS $$
DECLARE
    rid BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        SELECT resource_ref_id INTO rid FROM resource_ref_assets WHERE asset_ref_id = OLD.id;
        IF rid IS NOT NULL THEN
            UPDATE resource_ref_state
            SET lifecycle = 'deleted', canonical_ref_id = NULL, deleted_at = now(), revision = revision + 1
            WHERE resource_ref_id = rid AND lifecycle = 'active';
            IF FOUND THEN
                INSERT INTO resource_ref_events(resource_ref_id, event_type, source)
                VALUES (rid, 'deleted', 'asset_refs_delete');
            END IF;
            DELETE FROM resource_search_documents WHERE resource_ref_id = rid;
        END IF;
        RETURN OLD;
    END IF;

    IF TG_OP = 'INSERT' THEN
        rid := new_resource_ref('asset', COALESCE(NULLIF(NEW.display_name, ''), NEW.ref_key));
        INSERT INTO resource_ref_assets(resource_ref_id, asset_ref_id) VALUES (rid, NEW.id);
    ELSE
        SELECT resource_ref_id INTO rid FROM resource_ref_assets WHERE asset_ref_id = NEW.id;
        IF rid IS NULL THEN
            rid := new_resource_ref('asset', COALESCE(NULLIF(NEW.display_name, ''), NEW.ref_key));
            INSERT INTO resource_ref_assets(resource_ref_id, asset_ref_id) VALUES (rid, NEW.id);
        END IF;
    END IF;
    PERFORM refresh_resource_search_document(rid);
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Core intranet/cloud tables expose active|stale|deleted (cloud_tenants uses
-- sync_status). Soft deletion and restoration flow through the same lifecycle.
CREATE OR REPLACE FUNCTION sync_asset_plane_status_ref() RETURNS TRIGGER AS $$
DECLARE
    v_ref BIGINT;
    v_status TEXT;
    rid BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        v_ref := OLD.ref_id;
        v_status := 'deleted';
    ELSE
        v_ref := NEW.ref_id;
        v_status := COALESCE(to_jsonb(NEW) ->> TG_ARGV[0], '');
    END IF;
    SELECT resource_ref_id INTO rid FROM resource_ref_assets WHERE asset_ref_id = v_ref;
    IF rid IS NULL THEN
        IF TG_OP = 'DELETE' THEN
            RETURN OLD;
        END IF;
        RETURN NEW;
    END IF;
    IF v_status = 'deleted' THEN
        UPDATE resource_ref_state
        SET lifecycle = 'deleted', canonical_ref_id = NULL, deleted_at = now(), revision = revision + 1
        WHERE resource_ref_id = rid AND lifecycle = 'active';
        IF FOUND THEN
            INSERT INTO resource_ref_events(resource_ref_id, event_type, source, metadata)
            VALUES (rid, 'deleted', TG_TABLE_NAME || '_status', jsonb_build_object('status', v_status));
        END IF;
        DELETE FROM resource_search_documents WHERE resource_ref_id = rid;
    ELSE
        IF EXISTS (SELECT 1 FROM asset_refs WHERE id = v_ref) THEN
            UPDATE resource_ref_state
            SET lifecycle = 'active', deleted_at = NULL, revision = revision + 1
            WHERE resource_ref_id = rid AND lifecycle = 'deleted';
            IF FOUND THEN
                INSERT INTO resource_ref_events(resource_ref_id, event_type, source, metadata)
                VALUES (rid, 'restored', TG_TABLE_NAME || '_status', jsonb_build_object('status', v_status));
            END IF;
            PERFORM refresh_resource_search_document(rid);
        END IF;
    END IF;
    IF v_status <> 'deleted' THEN
        PERFORM refresh_resource_search_document(rid);
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- External asset rows share the old assets primary key with asset_refs. Once
-- allocated, a resource_ref must survive type corrections, re-ownership and
-- company cleanup. Replacing the 0109 function keeps its idempotent upsert but
-- updates the existing registry row in place instead of deleting/recreating it
-- when the legacy type changes.
CREATE OR REPLACE FUNCTION sync_external_asset_ref() RETURNS TRIGGER AS $$
DECLARE
    target_scope BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        DELETE FROM asset_refs
        WHERE plane = 'external' AND local_id = OLD.id;
        RETURN OLD;
    END IF;

    IF NEW.company_id IS NULL THEN
        SELECT id INTO target_scope
        FROM asset_owner_scopes WHERE kind = 'unassigned' LIMIT 1;
    ELSE
        INSERT INTO asset_owner_scopes(kind, company_id)
        VALUES ('company', NEW.company_id)
        ON CONFLICT (company_id) WHERE kind = 'company' DO NOTHING;
        SELECT id INTO target_scope
        FROM asset_owner_scopes
        WHERE kind = 'company' AND company_id = NEW.company_id;
    END IF;
    IF target_scope IS NULL THEN
        SELECT id INTO target_scope
        FROM asset_owner_scopes WHERE kind = 'unassigned' LIMIT 1;
    END IF;

    UPDATE asset_refs
    SET owner_scope_id = target_scope,
        kind = NEW.type,
        ref_key = 'asset:' || NEW.id::text,
        display_name = COALESCE(NULLIF(NEW.domain, ''), NULLIF(NEW.ip, ''),
                                NULLIF(NEW.url, ''), NULLIF(NEW.app_name, ''), ''),
        first_seen = LEAST(COALESCE(asset_refs.first_seen, NEW.created_at), NEW.created_at),
        last_seen = GREATEST(asset_refs.last_seen, NEW.last_seen),
        updated_at = now()
    WHERE plane = 'external' AND local_id = NEW.id;

    IF NOT FOUND THEN
        INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, local_id,
                               display_name, first_seen, last_seen)
        VALUES (target_scope, 'external', NEW.type, 'asset:' || NEW.id::text, NEW.id,
                COALESCE(NULLIF(NEW.domain, ''), NULLIF(NEW.ip, ''),
                         NULLIF(NEW.url, ''), NULLIF(NEW.app_name, ''), ''),
                NEW.created_at, NEW.last_seen)
        ON CONFLICT (owner_scope_id, plane, kind, ref_key) DO UPDATE SET
            local_id = EXCLUDED.local_id,
            display_name = EXCLUDED.display_name,
            first_seen = LEAST(asset_refs.first_seen, EXCLUDED.first_seen),
            last_seen = GREATEST(asset_refs.last_seen, EXCLUDED.last_seen),
            updated_at = now();
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Company deletion cascades through asset_owner_scopes. Move live external
-- refs to the unassigned bucket first so they keep their resource_ref through
-- re-attribution; intranet/cloud refs are explicitly deleted so the registry
-- trigger records a tombstone before their domain rows cascade away.
CREATE OR REPLACE FUNCTION preserve_asset_refs_on_scope_delete() RETURNS TRIGGER AS $$
DECLARE
    fallback_scope BIGINT;
BEGIN
    SELECT id INTO fallback_scope
    FROM asset_owner_scopes
    WHERE kind = 'unassigned'
    ORDER BY id
    LIMIT 1;

    IF fallback_scope IS NOT NULL AND fallback_scope <> OLD.id THEN
        UPDATE asset_refs
        SET owner_scope_id = fallback_scope, updated_at = now()
        WHERE owner_scope_id = OLD.id
          AND plane = 'external'
          AND EXISTS (
              SELECT 1 FROM assets a WHERE a.id = asset_refs.local_id
          );
    END IF;

    DELETE FROM asset_refs WHERE owner_scope_id = OLD.id;
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;

-- The legacy duplicate cleanup physically deletes duplicate rows. Wrap it
-- with an explicit merge scope so the BEFORE DELETE trigger preserves an alias
-- while ordinary user deletes still create tombstones.
DO $$
BEGIN
    IF to_regprocedure('suncrow_merge_duplicate_assets_legacy()') IS NULL THEN
        ALTER FUNCTION suncrow_merge_duplicate_assets() RENAME TO suncrow_merge_duplicate_assets_legacy;
        CREATE FUNCTION suncrow_merge_duplicate_assets() RETURNS INTEGER
        LANGUAGE plpgsql AS $fn$
        DECLARE
            merged_count INTEGER;
        BEGIN
            PERFORM set_config('suncrow.asset_merge_active', 'on', true);
            merged_count := suncrow_merge_duplicate_assets_legacy();
            PERFORM set_config('suncrow.asset_merge_active', 'off', true);
            RETURN merged_count;
        END;
        $fn$;
    END IF;
END $$;

CREATE OR REPLACE FUNCTION sync_asset_delete_resource_ref() RETURNS TRIGGER AS $$
DECLARE
    keeper_ref BIGINT;
    dropped_ref BIGINT;
BEGIN
    IF TG_OP = 'DELETE'
       AND COALESCE(current_setting('suncrow.asset_merge_active', true), '') = 'on'
       AND COALESCE(OLD.canonical_key, '') <> '' THEN
        SELECT keep.resource_ref_id INTO keeper_ref
          FROM assets keeper
          JOIN asset_refs ar
            ON ar.plane = 'external' AND ar.local_id = keeper.id
          JOIN resource_ref_assets keep ON keep.asset_ref_id = ar.id
         WHERE keeper.id <> OLD.id
           AND keeper.canonical_key = OLD.canonical_key
         ORDER BY keeper.id
         LIMIT 1;
        SELECT k.resource_ref_id INTO dropped_ref
          FROM asset_refs ar
          JOIN resource_ref_assets k ON k.asset_ref_id = ar.id
         WHERE ar.plane = 'external' AND ar.local_id = OLD.id
         LIMIT 1;
        IF keeper_ref IS NOT NULL AND dropped_ref IS NOT NULL AND keeper_ref <> dropped_ref THEN
            PERFORM merge_resource_refs(dropped_ref, keeper_ref, 'assets_merge');
        END IF;
    END IF;
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;

-- Backfill current live objects without inventing identities for rows that were
-- already deleted before this migration.
DO $$
DECLARE
    r RECORD;
    rid BIGINT;
BEGIN
    FOR r IN SELECT id, name, vulnclass FROM findings ORDER BY id LOOP
        IF EXISTS (SELECT 1 FROM resource_ref_findings WHERE finding_id = r.id) THEN
            CONTINUE;
        END IF;
        rid := new_resource_ref('finding', COALESCE(NULLIF(r.name, ''), NULLIF(r.vulnclass, ''), 'Finding #' || r.id::text));
        INSERT INTO resource_ref_findings(resource_ref_id, finding_id) VALUES (rid, r.id);
    END LOOP;

    FOR r IN SELECT id, name FROM companies ORDER BY id LOOP
        IF EXISTS (SELECT 1 FROM resource_ref_companies WHERE company_id = r.id) THEN
            CONTINUE;
        END IF;
        rid := new_resource_ref('company', r.name);
        INSERT INTO resource_ref_companies(resource_ref_id, company_id) VALUES (rid, r.id);
    END LOOP;

    FOR r IN SELECT id, display_name, ref_key FROM asset_refs ORDER BY id LOOP
        IF EXISTS (SELECT 1 FROM resource_ref_assets WHERE asset_ref_id = r.id) THEN
            CONTINUE;
        END IF;
        rid := new_resource_ref('asset', COALESCE(NULLIF(r.display_name, ''), r.ref_key));
        INSERT INTO resource_ref_assets(resource_ref_id, asset_ref_id) VALUES (rid, r.id);
    END LOOP;

    -- Restore existing finding dedup aliases. canonical_resource_ref flattens
    -- chains, and a cycle is left alone rather than crashing the migration.
    FOR r IN
        SELECT src.resource_ref_id AS from_ref, dst.resource_ref_id AS to_ref
          FROM findings f
          JOIN resource_ref_findings src ON src.finding_id = f.id
          JOIN resource_ref_findings dst ON dst.finding_id = f.duplicate_of
         WHERE f.duplicate_of IS NOT NULL
           AND src.resource_ref_id <> dst.resource_ref_id
    LOOP
        PERFORM merge_resource_refs(r.from_ref, r.to_ref, 'migration_dedup');
    END LOOP;

    FOR r IN SELECT resource_ref_id FROM resource_ref_state WHERE lifecycle = 'active' ORDER BY resource_ref_id LOOP
        PERFORM refresh_resource_search_document(r.resource_ref_id);
    END LOOP;
END $$;

-- Legacy messages are display-only snapshots of their original text. They are
-- split into parts without consulting current resources, so a later object
-- with a reused numeric id or identical name can never be guessed as the old
-- reference. Such parts keep `legacy_untracked=true` and have no binding.
CREATE OR REPLACE FUNCTION legacy_message_parts(p_text TEXT) RETURNS JSONB AS $$
DECLARE
    rest TEXT := COALESCE(p_text, '');
    found TEXT[];
    match_text TEXT;
    pos INTEGER;
    seq INTEGER := 0;
    arr JSONB := '[]'::jsonb;
    pattern TEXT := '@\[(finding|asset|company|endpoint|IP|app|domain|subdomain|service)#([0-9]+)( [^\]\r\n]*)?\]';
    kind_name TEXT;
    raw_id TEXT;
    raw_label TEXT;
BEGIN
    WHILE rest ~ pattern LOOP
        found := regexp_match(rest, pattern);
        kind_name := found[1];
        raw_id := found[2];
        raw_label := btrim(COALESCE(found[3], ''));
        match_text := '@[' || kind_name || '#' || raw_id || COALESCE(found[3], '') || ']';
        pos := strpos(rest, match_text);
        IF pos > 1 THEN
            arr := arr || jsonb_build_array(jsonb_build_object('type', 'text', 'text', left(rest, pos - 1)));
        END IF;
        seq := seq + 1;
        arr := arr || jsonb_build_array(jsonb_build_object(
            'type', 'mention',
            'mention_id', 'legacy_' || seq::text,
            'legacy_untracked', true,
            'label', CASE
                WHEN raw_label <> '' THEN kind_name || ' #' || raw_id || ' · ' || raw_label
                ELSE kind_name || ' #' || raw_id
            END
        ));
        rest := substr(rest, pos + length(match_text));
    END LOOP;
    IF rest <> '' THEN
        arr := arr || jsonb_build_array(jsonb_build_object('type', 'text', 'text', rest));
    END IF;
    RETURN arr;
END;
$$ LANGUAGE plpgsql IMMUTABLE;

UPDATE conversation_activities
SET content_version = 1,
    parts = legacy_message_parts(detail)
WHERE parts IS NULL AND kind = 'user' AND COALESCE(detail, '') <> '';

UPDATE activity
SET content_version = 1,
    parts = legacy_message_parts(detail)
WHERE parts IS NULL AND kind = 'user' AND COALESCE(detail, '') <> '';

UPDATE side_question_requests
SET content_version = 1,
    parts = legacy_message_parts(question)
WHERE parts IS NULL AND COALESCE(question, '') <> '';

-- Domain triggers are installed after backfill so the loop above remains
-- deterministic and does not generate duplicate lifecycle events.
DROP TRIGGER IF EXISTS trg_findings_resource_ref ON findings;
CREATE TRIGGER trg_findings_resource_ref
    AFTER INSERT OR UPDATE OF name, vulnclass, severity, status, summary, duplicate_of
    ON findings FOR EACH ROW EXECUTE FUNCTION sync_finding_resource_ref();
DROP TRIGGER IF EXISTS trg_findings_resource_ref_delete ON findings;
CREATE TRIGGER trg_findings_resource_ref_delete
    BEFORE DELETE ON findings FOR EACH ROW EXECUTE FUNCTION sync_finding_resource_ref();

DROP TRIGGER IF EXISTS trg_companies_resource_ref ON companies;
CREATE TRIGGER trg_companies_resource_ref
    AFTER INSERT OR UPDATE OF name
    ON companies FOR EACH ROW EXECUTE FUNCTION sync_company_resource_ref();
DROP TRIGGER IF EXISTS trg_companies_resource_ref_delete ON companies;
CREATE TRIGGER trg_companies_resource_ref_delete
    BEFORE DELETE ON companies FOR EACH ROW EXECUTE FUNCTION sync_company_resource_ref();

DROP TRIGGER IF EXISTS trg_asset_refs_resource_ref ON asset_refs;
CREATE TRIGGER trg_asset_refs_resource_ref
    AFTER INSERT OR UPDATE OF owner_scope_id, kind, ref_key, local_id, display_name, last_seen
    ON asset_refs FOR EACH ROW EXECUTE FUNCTION sync_asset_ref_resource_ref();
DROP TRIGGER IF EXISTS trg_asset_refs_resource_ref_delete ON asset_refs;
CREATE TRIGGER trg_asset_refs_resource_ref_delete
    BEFORE DELETE ON asset_refs FOR EACH ROW EXECUTE FUNCTION sync_asset_ref_resource_ref();

DROP TRIGGER IF EXISTS trg_assets_resource_ref_delete ON assets;
CREATE TRIGGER trg_assets_resource_ref_delete
    BEFORE DELETE ON assets FOR EACH ROW EXECUTE FUNCTION sync_asset_delete_resource_ref();

DROP TRIGGER IF EXISTS trg_owner_scopes_resource_ref_delete ON asset_owner_scopes;
CREATE TRIGGER trg_owner_scopes_resource_ref_delete
    BEFORE DELETE ON asset_owner_scopes FOR EACH ROW EXECUTE FUNCTION preserve_asset_refs_on_scope_delete();

DO $$
DECLARE
    item RECORD;
    trig TEXT;
BEGIN
    FOR item IN
        SELECT * FROM (VALUES
            ('ad_forests', 'status'),
            ('ad_domains', 'status'),
            ('cloud_tenants', 'sync_status'),
            ('intranet_hosts', 'status'),
            ('intranet_identities', 'status'),
            ('intranet_services', 'status'),
            ('intranet_apps', 'status'),
            ('intranet_endpoints', 'status'),
            ('cloud_identities', 'status'),
            ('cloud_applications', 'status'),
            ('cloud_devices', 'status')
        ) AS t(tbl, col)
    LOOP
        trig := 'trg_' || item.tbl || '_resource_lifecycle';
        EXECUTE format('DROP TRIGGER IF EXISTS %I ON %I', trig, item.tbl);
        EXECUTE format(
            'CREATE TRIGGER %I AFTER INSERT OR DELETE OR UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION sync_asset_plane_status_ref(%L)',
            trig, item.tbl, item.col);
    END LOOP;
END $$;
