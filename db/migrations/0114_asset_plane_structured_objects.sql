-- Structured AD / Entra configuration, permission and trust objects plus
-- cross-plane exploration anchors. Primary asset tables stay unchanged.

CREATE TABLE IF NOT EXISTS ad_acl_entries (
    id              BIGSERIAL PRIMARY KEY,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    domain_ref_id   BIGINT NOT NULL REFERENCES ad_domains(ref_id) ON DELETE CASCADE,
    object_ref_id   BIGINT REFERENCES asset_refs(id) ON DELETE CASCADE,
    trustee_ref_id  BIGINT REFERENCES asset_refs(id) ON DELETE SET NULL,
    object_guid     TEXT NOT NULL DEFAULT '',
    object_dn       TEXT NOT NULL,
    object_name     TEXT NOT NULL DEFAULT '',
    object_class    TEXT NOT NULL DEFAULT '',
    trustee_sid     TEXT NOT NULL,
    trustee_dn      TEXT NOT NULL DEFAULT '',
    trustee_name    TEXT NOT NULL DEFAULT '',
    access_type     TEXT NOT NULL DEFAULT 'allow'
                    CHECK (access_type IN ('allow', 'deny', 'audit')),
    access_mask     BIGINT NOT NULL DEFAULT 0,
    rights          TEXT[] NOT NULL DEFAULT '{}',
    inherited       BOOLEAN NOT NULL DEFAULT FALSE,
    inheritance     TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, domain_ref_id, object_dn, trustee_sid, access_type, access_mask, inherited)
);

CREATE INDEX IF NOT EXISTS idx_ad_acl_entries_object
    ON ad_acl_entries(object_ref_id, status);
CREATE INDEX IF NOT EXISTS idx_ad_acl_entries_trustee
    ON ad_acl_entries(trustee_ref_id, status);
CREATE INDEX IF NOT EXISTS idx_ad_acl_entries_domain
    ON ad_acl_entries(owner_scope_id, domain_ref_id, status);

CREATE TABLE IF NOT EXISTS adcs_authorities (
    id                  BIGSERIAL PRIMARY KEY,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    domain_ref_id       BIGINT NOT NULL REFERENCES ad_domains(ref_id) ON DELETE CASCADE,
    authority_key       TEXT NOT NULL,
    name                TEXT NOT NULL DEFAULT '',
    display_name        TEXT NOT NULL DEFAULT '',
    dns_host_name       TEXT NOT NULL DEFAULT '',
    certificate_templates TEXT[] NOT NULL DEFAULT '{}',
    flags               INTEGER NOT NULL DEFAULT 0,
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'stale', 'deleted')),
    extra               JSONB NOT NULL DEFAULT '{}',
    first_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen           TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, domain_ref_id, authority_key)
);

CREATE INDEX IF NOT EXISTS idx_adcs_authorities_domain
    ON adcs_authorities(owner_scope_id, domain_ref_id, status);

CREATE TABLE IF NOT EXISTS adcs_templates (
    id                  BIGSERIAL PRIMARY KEY,
    owner_scope_id      BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    domain_ref_id       BIGINT NOT NULL REFERENCES ad_domains(ref_id) ON DELETE CASCADE,
    template_key        TEXT NOT NULL,
    name                TEXT NOT NULL DEFAULT '',
    display_name        TEXT NOT NULL DEFAULT '',
    schema_version      INTEGER NOT NULL DEFAULT 0,
    enrollment_flags    INTEGER NOT NULL DEFAULT 0,
    name_flags          INTEGER NOT NULL DEFAULT 0,
    ra_signature        INTEGER NOT NULL DEFAULT 0,
    extended_key_usage  TEXT[] NOT NULL DEFAULT '{}',
    indicators          TEXT[] NOT NULL DEFAULT '{}',
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'stale', 'deleted')),
    extra               JSONB NOT NULL DEFAULT '{}',
    first_seen          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen           TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, domain_ref_id, template_key)
);

CREATE INDEX IF NOT EXISTS idx_adcs_templates_domain
    ON adcs_templates(owner_scope_id, domain_ref_id, status);

CREATE TABLE IF NOT EXISTS ad_ous (
    id              BIGSERIAL PRIMARY KEY,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    domain_ref_id   BIGINT NOT NULL REFERENCES ad_domains(ref_id) ON DELETE CASCADE,
    ou_key          TEXT NOT NULL,
    name            TEXT NOT NULL DEFAULT '',
    dn              TEXT NOT NULL,
    linked_gpo_dns  TEXT[] NOT NULL DEFAULT '{}',
    gpo_options     INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    extra           JSONB NOT NULL DEFAULT '{}',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, domain_ref_id, ou_key)
);

CREATE INDEX IF NOT EXISTS idx_ad_ous_domain
    ON ad_ous(owner_scope_id, domain_ref_id, status);

CREATE TABLE IF NOT EXISTS ad_gpos (
    id              BIGSERIAL PRIMARY KEY,
    owner_scope_id  BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    domain_ref_id   BIGINT NOT NULL REFERENCES ad_domains(ref_id) ON DELETE CASCADE,
    gpo_key         TEXT NOT NULL,
    display_name    TEXT NOT NULL DEFAULT '',
    dn              TEXT NOT NULL,
    sysvol_path     TEXT NOT NULL DEFAULT '',
    flags           INTEGER NOT NULL DEFAULT 0,
    version         INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'stale', 'deleted')),
    extra           JSONB NOT NULL DEFAULT '{}',
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, domain_ref_id, gpo_key)
);

CREATE INDEX IF NOT EXISTS idx_ad_gpos_domain
    ON ad_gpos(owner_scope_id, domain_ref_id, status);

CREATE TABLE IF NOT EXISTS cloud_pim_assignments (
    id                    BIGSERIAL PRIMARY KEY,
    owner_scope_id        BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id   BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    principal_ref_id      BIGINT REFERENCES cloud_identities(ref_id) ON DELETE SET NULL,
    principal_object_id   TEXT NOT NULL,
    principal_display     TEXT NOT NULL DEFAULT '',
    role_definition_id    TEXT NOT NULL,
    role_name             TEXT NOT NULL DEFAULT '',
    assignment_type       TEXT NOT NULL CHECK (assignment_type IN ('eligible', 'active')),
    scope                 TEXT NOT NULL DEFAULT '',
    start_time            TIMESTAMPTZ,
    end_time              TIMESTAMPTZ,
    status                TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'stale', 'deleted')),
    extra                 JSONB NOT NULL DEFAULT '{}',
    first_seen            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, cloud_tenant_ref_id, principal_object_id, role_definition_id, assignment_type, scope)
);

CREATE INDEX IF NOT EXISTS idx_cloud_pim_principal
    ON cloud_pim_assignments(principal_ref_id, status);

CREATE TABLE IF NOT EXISTS cloud_conditional_access_policies (
    id                    BIGSERIAL PRIMARY KEY,
    owner_scope_id        BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id   BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    policy_id             TEXT NOT NULL,
    display_name          TEXT NOT NULL DEFAULT '',
    state                 TEXT NOT NULL DEFAULT '',
    conditions            JSONB NOT NULL DEFAULT '{}',
    grant_controls        JSONB NOT NULL DEFAULT '{}',
    session_controls      JSONB NOT NULL DEFAULT '{}',
    target_summary        JSONB NOT NULL DEFAULT '{}',
    status                TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'stale', 'deleted')),
    first_seen            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, cloud_tenant_ref_id, policy_id)
);

CREATE INDEX IF NOT EXISTS idx_cloud_ca_tenant
    ON cloud_conditional_access_policies(owner_scope_id, cloud_tenant_ref_id, status);

CREATE TABLE IF NOT EXISTS cloud_rbac_assignments (
    id                    BIGSERIAL PRIMARY KEY,
    owner_scope_id        BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id   BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    assignment_key        TEXT NOT NULL,
    assignment_id         TEXT NOT NULL DEFAULT '',
    subscription_id       TEXT NOT NULL DEFAULT '',
    subscription_name     TEXT NOT NULL DEFAULT '',
    principal_object_id   TEXT NOT NULL DEFAULT '',
    principal_ref_id      BIGINT REFERENCES cloud_identities(ref_id) ON DELETE SET NULL,
    principal_display     TEXT NOT NULL DEFAULT '',
    role_definition_id    TEXT NOT NULL DEFAULT '',
    role_name             TEXT NOT NULL DEFAULT '',
    scope                 TEXT NOT NULL DEFAULT '',
    status                TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'stale', 'deleted')),
    extra                 JSONB NOT NULL DEFAULT '{}',
    first_seen            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, cloud_tenant_ref_id, assignment_key)
);

CREATE INDEX IF NOT EXISTS idx_cloud_rbac_principal
    ON cloud_rbac_assignments(principal_ref_id, status);

CREATE TABLE IF NOT EXISTS cloud_app_permission_grants (
    id                    BIGSERIAL PRIMARY KEY,
    owner_scope_id        BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id   BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    app_ref_id            BIGINT REFERENCES cloud_applications(ref_id) ON DELETE CASCADE,
    grant_key             TEXT NOT NULL,
    grant_id              TEXT NOT NULL DEFAULT '',
    grant_kind            TEXT NOT NULL CHECK (grant_kind IN ('delegated', 'application')),
    client_id             TEXT NOT NULL DEFAULT '',
    resource_id           TEXT NOT NULL DEFAULT '',
    resource_display      TEXT NOT NULL DEFAULT '',
    principal_id          TEXT NOT NULL DEFAULT '',
    principal_type        TEXT NOT NULL DEFAULT '',
    permission            TEXT NOT NULL DEFAULT '',
    consent_type          TEXT NOT NULL DEFAULT '',
    app_role_id           TEXT NOT NULL DEFAULT '',
    status                TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'stale', 'deleted')),
    extra                 JSONB NOT NULL DEFAULT '{}',
    first_seen            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, cloud_tenant_ref_id, grant_key)
);

CREATE INDEX IF NOT EXISTS idx_cloud_app_grants_app
    ON cloud_app_permission_grants(app_ref_id, status);

CREATE TABLE IF NOT EXISTS cloud_federation_configs (
    id                    BIGSERIAL PRIMARY KEY,
    owner_scope_id        BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id   BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    config_kind           TEXT NOT NULL,
    identifier            TEXT NOT NULL,
    display_name          TEXT NOT NULL DEFAULT '',
    enabled               BOOLEAN NOT NULL DEFAULT TRUE,
    details               JSONB NOT NULL DEFAULT '{}',
    status                TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'stale', 'deleted')),
    first_seen            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, cloud_tenant_ref_id, config_kind, identifier)
);

CREATE INDEX IF NOT EXISTS idx_cloud_federation_tenant
    ON cloud_federation_configs(owner_scope_id, cloud_tenant_ref_id, status);

CREATE TABLE IF NOT EXISTS cloud_external_tenants (
    id                    BIGSERIAL PRIMARY KEY,
    owner_scope_id        BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id   BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    external_tenant_id    TEXT NOT NULL,
    display_name          TEXT NOT NULL DEFAULT '',
    default_domain        TEXT NOT NULL DEFAULT '',
    status                TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'stale', 'deleted')),
    extra                 JSONB NOT NULL DEFAULT '{}',
    first_seen            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, cloud_tenant_ref_id, external_tenant_id)
);

CREATE TABLE IF NOT EXISTS cloud_intune_records (
    id                    BIGSERIAL PRIMARY KEY,
    owner_scope_id        BIGINT NOT NULL REFERENCES asset_owner_scopes(id) ON DELETE CASCADE,
    cloud_tenant_ref_id   BIGINT NOT NULL REFERENCES cloud_tenants(ref_id) ON DELETE CASCADE,
    device_ref_id         BIGINT REFERENCES cloud_devices(ref_id) ON DELETE SET NULL,
    managed_device_id     TEXT NOT NULL,
    azure_ad_device_id    TEXT NOT NULL DEFAULT '',
    device_name           TEXT NOT NULL DEFAULT '',
    owner_type            TEXT NOT NULL DEFAULT '',
    management_agent      TEXT NOT NULL DEFAULT '',
    operating_system      TEXT NOT NULL DEFAULT '',
    compliance_state      TEXT NOT NULL DEFAULT '',
    status                TEXT NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'stale', 'deleted')),
    details               JSONB NOT NULL DEFAULT '{}',
    first_seen            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_scope_id, cloud_tenant_ref_id, managed_device_id)
);

CREATE INDEX IF NOT EXISTS idx_cloud_intune_device
    ON cloud_intune_records(device_ref_id, status);

CREATE TABLE IF NOT EXISTS exploration_asset_refs (
    node_id         BIGINT NOT NULL REFERENCES exploration_nodes(id) ON DELETE CASCADE,
    asset_ref_id    BIGINT NOT NULL REFERENCES asset_refs(id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (node_id, asset_ref_id)
);

CREATE INDEX IF NOT EXISTS idx_exploration_asset_refs_ref
    ON exploration_asset_refs(asset_ref_id);
