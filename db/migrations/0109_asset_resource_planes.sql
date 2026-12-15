-- Resource-plane asset foundation.
--
-- External assets keep their existing table. Intranet and cloud assets use
-- separate tables, a non-null owner scope, and a shared asset_refs registry so
-- findings, tasks, relations and AI context can address objects across planes
-- without mixing foreign keys or recyclable numeric IDs.

CREATE TABLE IF NOT EXISTS asset_owner_scopes (
    id          BIGSERIAL PRIMARY KEY,
    kind        TEXT NOT NULL CHECK (kind IN ('company', 'unassigned')),
    company_id  BIGINT REFERENCES companies(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ck_asset_owner_scope_company CHECK (
        (kind = 'company' AND company_id IS NOT NULL)
        OR (kind = 'unassigned' AND company_id IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_owner_scope_company
    ON asset_owner_scopes(company_id) WHERE kind = 'company';
CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_owner_scope_unassigned
    ON asset_owner_scopes(kind) WHERE kind = 'unassigned';

INSERT INTO asset_owner_scopes(kind, company_id)
SELECT 'unassigned', NULL
WHERE NOT EXISTS (SELECT 1 FROM asset_owner_scopes WHERE kind = 'unassigned');

INSERT INTO asset_owner_scopes(kind, company_id)
SELECT 'company', c.id
FROM companies c
WHERE NOT EXISTS (
    SELECT 1 FROM asset_owner_scopes s
    WHERE s.kind = 'company' AND s.company_id = c.id
);

CREATE OR REPLACE FUNCTION ensure_company_asset_owner_scope() RETURNS TRIGGER AS $$
BEGIN
    INSERT INTO asset_owner_scopes(kind, company_id)
    VALUES ('company', NEW.id)
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_companies_asset_owner_scope ON companies;
CREATE TRIGGER trg_companies_asset_owner_scope
    AFTER INSERT ON companies
    FOR EACH ROW EXECUTE FUNCTION ensure_company_asset_owner_scope();

CREATE TABLE IF NOT EXISTS asset_refs (
    id              BIGSERIAL PRIMARY KEY,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    plane           TEXT NOT NULL CHECK (plane IN ('external', 'intranet', 'cloud')),
    kind            TEXT NOT NULL,
    ref_key         TEXT NOT NULL,
    local_id        BIGINT,
    display_name    TEXT NOT NULL DEFAULT '',
    first_seen      TIMESTAMPTZ,
    last_seen       TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, plane, kind, ref_key)
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_asset_refs_local
    ON asset_refs(plane, kind, local_id) WHERE local_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_asset_refs_scope_plane
    ON asset_refs(owner_scope_id, plane, kind);

-- Backfill the existing public plane into the shared registry. External
-- endpoints continue to use assets.id directly; this table is an adapter for
-- cross-plane relations and new link tables.
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, local_id, display_name, first_seen, last_seen)
SELECT s.id,
       'external',
       a.type,
       'asset:' || a.id::text,
       a.id,
       COALESCE(NULLIF(a.domain, ''), NULLIF(a.ip, ''), NULLIF(a.url, ''), NULLIF(a.app_name, ''), ''),
       a.created_at,
       a.last_seen
FROM assets a
JOIN asset_owner_scopes s
  ON (a.company_id IS NULL AND s.kind = 'unassigned')
  OR (a.company_id IS NOT NULL AND s.kind = 'company' AND s.company_id = a.company_id)
ON CONFLICT (owner_scope_id, plane, kind, ref_key) DO UPDATE SET
    owner_scope_id = EXCLUDED.owner_scope_id,
    local_id = EXCLUDED.local_id,
    display_name = EXCLUDED.display_name,
    last_seen = GREATEST(asset_refs.last_seen, EXCLUDED.last_seen),
    updated_at = now();

-- Keep the external compatibility adapter in lockstep with the legacy assets
-- table after the initial backfill. Internal writes keep using assets.id while
-- cross-plane relations and link tables can address the stable ref_id.
CREATE OR REPLACE FUNCTION sync_external_asset_ref() RETURNS TRIGGER AS $$
DECLARE
    target_scope BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        DELETE FROM asset_refs
        WHERE plane = 'external' AND local_id = OLD.id AND kind = OLD.type;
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

    IF TG_OP = 'UPDATE' AND (OLD.id <> NEW.id OR OLD.type <> NEW.type) THEN
        DELETE FROM asset_refs
        WHERE plane = 'external' AND local_id = OLD.id AND kind = OLD.type;
    END IF;

    UPDATE asset_refs
    SET owner_scope_id = target_scope,
        kind = NEW.type,
        ref_key = 'asset:' || NEW.id::text,
        display_name = COALESCE(NULLIF(NEW.domain, ''), NULLIF(NEW.ip, ''),
                                NULLIF(NEW.url, ''), NULLIF(NEW.app_name, ''), ''),
        first_seen = LEAST(asset_refs.first_seen, NEW.created_at),
        last_seen = GREATEST(asset_refs.last_seen, NEW.last_seen),
        updated_at = now()
    WHERE plane = 'external' AND local_id = NEW.id AND kind = NEW.type;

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

DROP TRIGGER IF EXISTS trg_assets_external_ref ON assets;
CREATE TRIGGER trg_assets_external_ref
    AFTER INSERT OR UPDATE OR DELETE ON assets
    FOR EACH ROW EXECUTE FUNCTION sync_external_asset_ref();

CREATE TABLE IF NOT EXISTS network_scopes (
    id              BIGSERIAL PRIMARY KEY,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    scope_key       TEXT NOT NULL,
    name            TEXT NOT NULL,
    scope_kind      TEXT NOT NULL DEFAULT 'manual'
                    CHECK (scope_kind IN ('site', 'vlan', 'vrf', 'scan_source', 'manual', 'unknown')),
    cidrs           TEXT[] NOT NULL DEFAULT '{}',
    labels          JSONB NOT NULL DEFAULT '{}',
    provisional     BOOLEAN NOT NULL DEFAULT FALSE,
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'needs_confirmation', 'archived')),
    source_kind     TEXT NOT NULL DEFAULT '',
    source_ref      TEXT NOT NULL DEFAULT '',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, scope_key)
);

CREATE INDEX IF NOT EXISTS idx_network_scopes_scope_status
    ON network_scopes(owner_scope_id, status);

CREATE TABLE IF NOT EXISTS ad_forests (
    ref_id          BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    forest_key      TEXT NOT NULL,
    forest_root_sid TEXT NOT NULL DEFAULT '',
    root_domain     TEXT NOT NULL DEFAULT '',
    name            TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields  TEXT[] NOT NULL DEFAULT '{}',
    extra           JSONB NOT NULL DEFAULT '{}',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, forest_key)
);

CREATE TABLE IF NOT EXISTS ad_domains (
    ref_id          BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    forest_ref_id   BIGINT REFERENCES ad_forests(ref_id) ON DELETE SET NULL,
    domain_key      TEXT NOT NULL,
    domain_sid      TEXT NOT NULL DEFAULT '',
    fqdn            TEXT NOT NULL DEFAULT '',
    netbios         TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields  TEXT[] NOT NULL DEFAULT '{}',
    extra           JSONB NOT NULL DEFAULT '{}',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, domain_key)
);

CREATE INDEX IF NOT EXISTS idx_ad_domains_scope_fqdn
    ON ad_domains(owner_scope_id, lower(fqdn));

CREATE TABLE IF NOT EXISTS cloud_tenants (
    ref_id              BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    tenant_id           TEXT NOT NULL,
    display_name        TEXT NOT NULL DEFAULT '',
    verified_domains    TEXT[] NOT NULL DEFAULT '{}',
    cloud_environment   TEXT NOT NULL DEFAULT 'global',
    service_provider    TEXT NOT NULL DEFAULT 'microsoft',
    sync_status         TEXT NOT NULL DEFAULT 'stale'
                        CHECK (sync_status IN ('ready', 'syncing', 'stale', 'error', 'configured_not_synced')),
    extra               JSONB NOT NULL DEFAULT '{}',
    first_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen           TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_sync_at        TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, tenant_id)
);

CREATE TABLE IF NOT EXISTS intranet_hosts (
    ref_id              BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    network_scope_id    BIGINT REFERENCES network_scopes(id) ON DELETE SET NULL,
    host_key            TEXT NOT NULL,
    hostname            TEXT NOT NULL DEFAULT '',
    fqdn                TEXT NOT NULL DEFAULT '',
    ip_addresses        TEXT[] NOT NULL DEFAULT '{}',
    mac_addresses       TEXT[] NOT NULL DEFAULT '{}',
    operating_system    TEXT NOT NULL DEFAULT '',
    join_state          TEXT NOT NULL DEFAULT 'unknown'
                        CHECK (join_state IN ('ad_domain', 'entra_hybrid', 'entra_joined', 'entra_registered', 'workgroup', 'standalone', 'unknown')),
    workgroup_name      TEXT NOT NULL DEFAULT '',
    critical_roles      TEXT[] NOT NULL DEFAULT '{}',
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields      TEXT[] NOT NULL DEFAULT '{}',
    extra               JSONB NOT NULL DEFAULT '{}',
    first_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen           TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, host_key)
);

CREATE INDEX IF NOT EXISTS idx_intranet_hosts_scope_status
    ON intranet_hosts(owner_scope_id, status, join_state);
CREATE INDEX IF NOT EXISTS idx_intranet_hosts_scope_name
    ON intranet_hosts(owner_scope_id, lower(hostname));
CREATE INDEX IF NOT EXISTS idx_intranet_hosts_scope_fqdn
    ON intranet_hosts(owner_scope_id, lower(fqdn));
CREATE INDEX IF NOT EXISTS idx_intranet_hosts_roles
    ON intranet_hosts USING GIN(critical_roles);

CREATE TABLE IF NOT EXISTS intranet_host_addresses (
    id               BIGSERIAL PRIMARY KEY,
    owner_scope_id   BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    host_ref_id      BIGINT NOT NULL REFERENCES intranet_hosts(ref_id) ON DELETE CASCADE,
    network_scope_id BIGINT REFERENCES network_scopes(id) ON DELETE SET NULL,
    ip_address       INET NOT NULL,
    mac_address      TEXT NOT NULL DEFAULT '',
    valid_from       TIMESTAMPTZ NOT NULL DEFAULT now(),
    valid_to         TIMESTAMPTZ,
    source_kind      TEXT NOT NULL DEFAULT '',
    source_ref       TEXT NOT NULL DEFAULT '',
    first_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen        TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_intranet_addresses_host
    ON intranet_host_addresses(host_ref_id, last_seen DESC);
CREATE INDEX IF NOT EXISTS idx_intranet_addresses_scope_ip
    ON intranet_host_addresses(owner_scope_id, network_scope_id, ip_address);

CREATE TABLE IF NOT EXISTS host_directory_bindings (
    id                BIGSERIAL PRIMARY KEY,
    owner_scope_id    BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    host_ref_id       BIGINT NOT NULL REFERENCES intranet_hosts(ref_id) ON DELETE CASCADE,
    binding_kind      TEXT NOT NULL
                      CHECK (binding_kind IN ('ad_domain', 'entra_hybrid', 'entra_joined', 'entra_registered', 'workgroup', 'standalone', 'unknown')),
    target_key        TEXT NOT NULL DEFAULT '',
    ad_domain_ref_id  BIGINT REFERENCES ad_domains(ref_id) ON DELETE SET NULL,
    cloud_tenant_ref_id BIGINT REFERENCES cloud_tenants(ref_id) ON DELETE SET NULL,
    confidence        DOUBLE PRECISION NOT NULL DEFAULT 1.0 CHECK (confidence >= 0 AND confidence <= 1),
    source_kind       TEXT NOT NULL DEFAULT '',
    source_ref        TEXT NOT NULL DEFAULT '',
    first_seen        TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen         TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (host_ref_id, binding_kind, target_key)
);

CREATE INDEX IF NOT EXISTS idx_host_bindings_scope
    ON host_directory_bindings(owner_scope_id, binding_kind);

CREATE TABLE IF NOT EXISTS intranet_identities (
    ref_id              BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    identity_key        TEXT NOT NULL,
    identity_source     TEXT NOT NULL CHECK (identity_source IN ('ad', 'local')),
    ad_domain_ref_id    BIGINT REFERENCES ad_domains(ref_id) ON DELETE SET NULL,
    host_ref_id         BIGINT REFERENCES intranet_hosts(ref_id) ON DELETE CASCADE,
    object_guid         TEXT NOT NULL DEFAULT '',
    sid                 TEXT NOT NULL DEFAULT '',
    username            TEXT NOT NULL DEFAULT '',
    upn                 TEXT NOT NULL DEFAULT '',
    display_name        TEXT NOT NULL DEFAULT '',
    subtype             TEXT NOT NULL DEFAULT '',
    account_enabled     BOOLEAN,
    is_admin            BOOLEAN NOT NULL DEFAULT FALSE,
    roles               TEXT[] NOT NULL DEFAULT '{}',
    group_names         TEXT[] NOT NULL DEFAULT '{}',
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields      TEXT[] NOT NULL DEFAULT '{}',
    extra               JSONB NOT NULL DEFAULT '{}',
    first_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen           TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, identity_key),
    CONSTRAINT ck_intranet_identity_anchor CHECK (
        (identity_source = 'ad' AND ad_domain_ref_id IS NOT NULL)
        OR (identity_source = 'local' AND host_ref_id IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_intranet_identities_scope_source
    ON intranet_identities(owner_scope_id, identity_source, status);
CREATE INDEX IF NOT EXISTS idx_intranet_identities_host
    ON intranet_identities(host_ref_id) WHERE host_ref_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_intranet_identities_domain
    ON intranet_identities(ad_domain_ref_id) WHERE ad_domain_ref_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_intranet_identities_search
    ON intranet_identities(owner_scope_id, lower(username), lower(upn));

CREATE TABLE IF NOT EXISTS intranet_services (
    ref_id          BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    host_ref_id     BIGINT NOT NULL REFERENCES intranet_hosts(ref_id) ON DELETE CASCADE,
    service_key     TEXT NOT NULL,
    sub_type        TEXT NOT NULL DEFAULT 'network_service',
    transport       TEXT NOT NULL DEFAULT 'tcp' CHECK (transport IN ('tcp', 'udp', 'other')),
    port            INTEGER CHECK (port BETWEEN 1 AND 65535),
    protocol        TEXT NOT NULL DEFAULT '',
    service_name    TEXT NOT NULL DEFAULT '',
    product         TEXT NOT NULL DEFAULT '',
    version         TEXT NOT NULL DEFAULT '',
    banner          TEXT NOT NULL DEFAULT '',
    auth_method     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields  TEXT[] NOT NULL DEFAULT '{}',
    extra           JSONB NOT NULL DEFAULT '{}',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (host_ref_id, service_key)
);

CREATE INDEX IF NOT EXISTS idx_intranet_services_scope_status
    ON intranet_services(owner_scope_id, status, sub_type);
CREATE INDEX IF NOT EXISTS idx_intranet_services_host
    ON intranet_services(host_ref_id);

CREATE TABLE IF NOT EXISTS intranet_apps (
    ref_id          BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    app_key         TEXT NOT NULL,
    name            TEXT NOT NULL DEFAULT '',
    url             TEXT NOT NULL DEFAULT '',
    host_ref_id     BIGINT REFERENCES intranet_hosts(ref_id) ON DELETE SET NULL,
    service_ref_id  BIGINT REFERENCES intranet_services(ref_id) ON DELETE SET NULL,
    sub_type        TEXT NOT NULL DEFAULT 'internal_web',
    tech_stack      TEXT[] NOT NULL DEFAULT '{}',
    auth_method     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields  TEXT[] NOT NULL DEFAULT '{}',
    extra           JSONB NOT NULL DEFAULT '{}',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, app_key)
);

CREATE INDEX IF NOT EXISTS idx_intranet_apps_scope_status
    ON intranet_apps(owner_scope_id, status);
CREATE INDEX IF NOT EXISTS idx_intranet_apps_name
    ON intranet_apps(owner_scope_id, lower(name));

CREATE TABLE IF NOT EXISTS intranet_endpoints (
    ref_id          BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    app_ref_id      BIGINT NOT NULL REFERENCES intranet_apps(ref_id) ON DELETE CASCADE,
    endpoint_key    TEXT NOT NULL,
    url             TEXT NOT NULL DEFAULT '',
    path            TEXT NOT NULL DEFAULT '',
    method          TEXT NOT NULL DEFAULT '',
    auth_method     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields  TEXT[] NOT NULL DEFAULT '{}',
    extra           JSONB NOT NULL DEFAULT '{}',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (app_ref_id, endpoint_key)
);

CREATE INDEX IF NOT EXISTS idx_intranet_endpoints_scope_status
    ON intranet_endpoints(owner_scope_id, status);

CREATE TABLE IF NOT EXISTS cloud_identities (
    ref_id                  BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id          BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id     BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    object_id               TEXT NOT NULL,
    identity_kind           TEXT NOT NULL CHECK (identity_kind IN ('user', 'group', 'managed_identity')),
    origin                  TEXT NOT NULL DEFAULT 'cloud' CHECK (origin IN ('cloud', 'ad_synced', 'guest', 'external')),
    upn                     TEXT NOT NULL DEFAULT '',
    display_name            TEXT NOT NULL DEFAULT '',
    account_enabled         BOOLEAN,
    on_prem_immutable_id    TEXT NOT NULL DEFAULT '',
    on_prem_sid             TEXT NOT NULL DEFAULT '',
    roles                   TEXT[] NOT NULL DEFAULT '{}',
    groups                  TEXT[] NOT NULL DEFAULT '{}',
    pim_state               TEXT NOT NULL DEFAULT '',
    external_access         TEXT NOT NULL DEFAULT '',
    status                  TEXT NOT NULL DEFAULT 'active'
                            CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields          TEXT[] NOT NULL DEFAULT '{}',
    extra                   JSONB NOT NULL DEFAULT '{}',
    first_seen              TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen               TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cloud_tenant_ref_id, object_id)
);

CREATE INDEX IF NOT EXISTS idx_cloud_identities_scope_status
    ON cloud_identities(owner_scope_id, identity_kind, status);
CREATE INDEX IF NOT EXISTS idx_cloud_identities_tenant
    ON cloud_identities(cloud_tenant_ref_id);

CREATE TABLE IF NOT EXISTS cloud_applications (
    ref_id                      BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id              BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id         BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    app_id                      TEXT NOT NULL,
    display_name                TEXT NOT NULL DEFAULT '',
    registration_object_id      TEXT NOT NULL DEFAULT '',
    service_principal_id        TEXT NOT NULL DEFAULT '',
    home_tenant_id              TEXT NOT NULL DEFAULT '',
    app_sub_type                TEXT NOT NULL DEFAULT 'enterprise_app',
    publisher                   TEXT NOT NULL DEFAULT '',
    owners                      TEXT[] NOT NULL DEFAULT '{}',
    permissions_summary         JSONB NOT NULL DEFAULT '{}',
    consent_state               TEXT NOT NULL DEFAULT '',
    external_tenant_count       INTEGER NOT NULL DEFAULT 0,
    credential_status           TEXT NOT NULL DEFAULT '',
    credential_expires_at       TIMESTAMPTZ,
    redirect_uris               TEXT[] NOT NULL DEFAULT '{}',
    status                      TEXT NOT NULL DEFAULT 'active'
                                CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields              TEXT[] NOT NULL DEFAULT '{}',
    extra                       JSONB NOT NULL DEFAULT '{}',
    first_seen                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen                   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cloud_tenant_ref_id, app_id)
);

CREATE INDEX IF NOT EXISTS idx_cloud_applications_scope_status
    ON cloud_applications(owner_scope_id, status);
CREATE INDEX IF NOT EXISTS idx_cloud_applications_tenant
    ON cloud_applications(cloud_tenant_ref_id);

CREATE TABLE IF NOT EXISTS cloud_devices (
    ref_id                  BIGINT PRIMARY KEY REFERENCES asset_refs(id) ON DELETE CASCADE,
    owner_scope_id          BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id     BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    device_id               TEXT NOT NULL,
    display_name            TEXT NOT NULL DEFAULT '',
    join_type               TEXT NOT NULL DEFAULT 'unknown',
    management_state        TEXT NOT NULL DEFAULT '',
    compliance_state        TEXT NOT NULL DEFAULT '',
    owner_display           TEXT NOT NULL DEFAULT '',
    hostname                TEXT NOT NULL DEFAULT '',
    ip_addresses            TEXT[] NOT NULL DEFAULT '{}',
    status                  TEXT NOT NULL DEFAULT 'active'
                            CHECK (status IN ('active', 'stale', 'deleted')),
    missing_fields          TEXT[] NOT NULL DEFAULT '{}',
    extra                   JSONB NOT NULL DEFAULT '{}',
    first_seen              TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen               TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cloud_tenant_ref_id, device_id)
);

CREATE INDEX IF NOT EXISTS idx_cloud_devices_scope_status
    ON cloud_devices(owner_scope_id, status, join_type);
CREATE INDEX IF NOT EXISTS idx_cloud_devices_tenant
    ON cloud_devices(cloud_tenant_ref_id);

CREATE TABLE IF NOT EXISTS asset_plane_sources (
    id                  BIGSERIAL PRIMARY KEY,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    plane               TEXT NOT NULL CHECK (plane IN ('intranet', 'cloud')),
    source_kind         TEXT NOT NULL CHECK (source_kind IN ('ad_directory', 'entra_directory', 'internal_scan')),
    source_key          TEXT NOT NULL,
    name                TEXT NOT NULL,
    config              JSONB NOT NULL DEFAULT '{}',
    credential_ref      TEXT NOT NULL DEFAULT '',
    enabled             BOOLEAN NOT NULL DEFAULT TRUE,
    status              TEXT NOT NULL DEFAULT 'configured_not_synced'
                        CHECK (status IN ('configured_not_synced', 'syncing', 'ready', 'stale', 'error', 'disabled')),
    last_attempt_at     TIMESTAMPTZ,
    last_success_at     TIMESTAMPTZ,
    stale_after         TIMESTAMPTZ,
    last_error          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, plane, source_kind, source_key)
);

CREATE INDEX IF NOT EXISTS idx_asset_plane_sources_scope
    ON asset_plane_sources(owner_scope_id, plane);

CREATE TABLE IF NOT EXISTS asset_plane_capabilities (
    id                  BIGSERIAL PRIMARY KEY,
    source_id           BIGINT NOT NULL REFERENCES asset_plane_sources(id) ON DELETE CASCADE,
    capability_key      TEXT NOT NULL,
    state               TEXT NOT NULL DEFAULT 'not_configured'
                        CHECK (state IN ('not_configured', 'configured_not_synced', 'syncing', 'ready', 'stale', 'error', 'unsupported')),
    last_success_at     TIMESTAMPTZ,
    last_error          TEXT NOT NULL DEFAULT '',
    detail              JSONB NOT NULL DEFAULT '{}',
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_id, capability_key)
);

CREATE INDEX IF NOT EXISTS idx_asset_plane_capabilities_state
    ON asset_plane_capabilities(capability_key, state);

CREATE TABLE IF NOT EXISTS asset_observations (
    id                  BIGSERIAL PRIMARY KEY,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    asset_ref_id        BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    source_kind         TEXT NOT NULL,
    source_id           TEXT NOT NULL DEFAULT '',
    method              TEXT NOT NULL DEFAULT 'snapshot',
    confidence          DOUBLE PRECISION NOT NULL DEFAULT 1.0 CHECK (confidence >= 0 AND confidence <= 1),
    first_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen           TIMESTAMPTZ NOT NULL DEFAULT now(),
    evidence            JSONB NOT NULL DEFAULT '{}',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (asset_ref_id, source_kind, source_id, method)
);

CREATE INDEX IF NOT EXISTS idx_asset_observations_ref_seen
    ON asset_observations(asset_ref_id, last_seen DESC);
CREATE INDEX IF NOT EXISTS idx_asset_observations_source
    ON asset_observations(owner_scope_id, source_kind, source_id);

CREATE TABLE IF NOT EXISTS asset_relations (
    id                  BIGSERIAL PRIMARY KEY,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    from_ref_id         BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    to_ref_id           BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    relation_kind       TEXT NOT NULL,
    direction           TEXT NOT NULL DEFAULT 'directed' CHECK (direction IN ('directed', 'undirected')),
    confidence          DOUBLE PRECISION NOT NULL DEFAULT 1.0 CHECK (confidence >= 0 AND confidence <= 1),
    state               TEXT NOT NULL DEFAULT 'observed' CHECK (state IN ('observed', 'inferred', 'candidate')),
    source_kind         TEXT NOT NULL DEFAULT '',
    source_id           TEXT NOT NULL DEFAULT '',
    evidence            JSONB NOT NULL DEFAULT '{}',
    first_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen           TIMESTAMPTZ NOT NULL DEFAULT now(),
    confirmed_at        TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (from_ref_id, to_ref_id, relation_kind, source_kind, source_id)
);

CREATE INDEX IF NOT EXISTS idx_asset_relations_from
    ON asset_relations(from_ref_id, relation_kind);
CREATE INDEX IF NOT EXISTS idx_asset_relations_to
    ON asset_relations(to_ref_id, relation_kind);
CREATE INDEX IF NOT EXISTS idx_asset_relations_scope
    ON asset_relations(owner_scope_id, relation_kind, state);

CREATE TABLE IF NOT EXISTS asset_scope_audit (
    id                  BIGSERIAL PRIMARY KEY,
    entity_ref_id       BIGINT REFERENCES asset_refs(id) ON DELETE SET NULL,
    action              TEXT NOT NULL,
    from_owner_scope_id BIGINT REFERENCES asset_owner_scopes(id) ON DELETE SET NULL,
    to_owner_scope_id   BIGINT REFERENCES asset_owner_scopes(id) ON DELETE SET NULL,
    actor               TEXT NOT NULL DEFAULT '',
    detail              JSONB NOT NULL DEFAULT '{}',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_asset_scope_audit_ref
    ON asset_scope_audit(entity_ref_id, created_at DESC);

-- Cross-module links stay separate from findings.asset_ids and task_ids so the
-- legacy external integer IDs are never mixed with intranet/cloud references.
CREATE TABLE IF NOT EXISTS finding_asset_refs (
    finding_id      BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    asset_ref_id    BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    source_kind     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (finding_id, asset_ref_id)
);

CREATE INDEX IF NOT EXISTS idx_finding_asset_refs_ref
    ON finding_asset_refs(asset_ref_id);

CREATE TABLE IF NOT EXISTS task_asset_refs (
    task_id         BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    asset_ref_id    BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    role            TEXT NOT NULL DEFAULT 'target',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, asset_ref_id, role)
);

CREATE INDEX IF NOT EXISTS idx_task_asset_refs_ref
    ON task_asset_refs(asset_ref_id);
