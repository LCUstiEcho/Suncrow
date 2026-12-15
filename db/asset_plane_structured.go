package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

func capabilityCollected(caps []assetplane.CapabilityResult, key string) bool {
	for _, capability := range caps {
		if capability.Key == key {
			return capability.State == "ready" || capability.State == "empty"
		}
	}
	return false
}

func stableStructuredKey(prefix string, parts ...string) string {
	hash := sha256.New()
	hash.Write([]byte(prefix))
	for _, part := range parts {
		hash.Write([]byte{0})
		hash.Write([]byte(strings.TrimSpace(part)))
	}
	return prefix + ":" + hex.EncodeToString(hash.Sum(nil)[:16])
}

func nullableTimeArg(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

func jsonObjectString(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}

func (p *planeIngestTx) addStaleCount(stale int) {
	if stale > 0 {
		p.result.Stale += stale
	}
}

func (p *planeIngestTx) ingestADStructured(
	snap *assetplane.ADSnapshot,
	domainRefByFQDN map[string]int64,
	defaultDomainRef int64,
	refByGUID, refBySID, refByDN map[string]int64,
) error {
	if snap == nil {
		return nil
	}
	domainRefs := map[int64]bool{}
	for _, refID := range domainRefByFQDN {
		if refID > 0 {
			domainRefs[refID] = true
		}
	}
	if defaultDomainRef > 0 {
		domainRefs[defaultDomainRef] = true
	}
	if len(domainRefs) == 0 {
		return nil
	}
	resolveDomain := func(fqdn, fallbackDN string) int64 {
		normalized := normalizeADDomainFQDN(fqdn)
		if normalized == "" {
			normalized = dnADDomainFQDN(fallbackDN)
		}
		if refID := domainRefByFQDN[normalized]; refID > 0 {
			return refID
		}
		return defaultDomainRef
	}
	staleTable := func(table, capability string) error {
		if !capabilityCollected(snap.Capabilities, capability) || !snap.Full || !snap.Complete {
			return nil
		}
		for domainRef := range domainRefs {
			res, err := p.tx.Exec(`
UPDATE `+table+` SET status='stale', updated_at=now()
WHERE owner_scope_id=$1 AND domain_ref_id=$2 AND status='active' AND last_seen < $3`,
				p.scopeID, domainRef, snap.StartedAt)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				p.addStaleCount(int(n))
			}
		}
		return nil
	}
	for _, ace := range snap.ACLs {
		objectDN := strings.TrimSpace(ace.ObjectDN)
		trusteeSID := strings.ToUpper(strings.TrimSpace(ace.TrusteeSID))
		if objectDN == "" || trusteeSID == "" {
			continue
		}
		accessType := strings.ToLower(strings.TrimSpace(ace.AccessType))
		if accessType != "allow" && accessType != "deny" && accessType != "audit" {
			accessType = "allow"
		}
		domainRef := resolveDomain(ace.DomainFQDN, objectDN)
		if domainRef <= 0 {
			continue
		}
		objectRef := int64(0)
		if guid := strings.ToLower(strings.TrimSpace(ace.ObjectGUID)); guid != "" {
			objectRef = refByGUID[guid]
		}
		if objectRef == 0 {
			objectRef = refByDN[strings.ToLower(objectDN)]
		}
		trusteeRef := refBySID[trusteeSID]
		rights := cleanStrings(ace.Rights, 32, 64)
		if _, err := p.tx.Exec(`
INSERT INTO ad_acl_entries(owner_scope_id, domain_ref_id, object_ref_id, trustee_ref_id,
                           object_guid, object_dn, object_name, object_class,
                           trustee_sid, trustee_dn, trustee_name, access_type, access_mask,
                           rights, inherited, inheritance, status, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,
        COALESCE(NULLIF($11,''), (SELECT display_name FROM asset_refs WHERE id=$4), ''),
        $12,$13,$14::text[],$15,$16,'active',$17,$17)
ON CONFLICT (owner_scope_id, domain_ref_id, object_dn, trustee_sid, access_type, access_mask, inherited)
DO UPDATE SET
    object_ref_id = COALESCE(EXCLUDED.object_ref_id, ad_acl_entries.object_ref_id),
    trustee_ref_id = COALESCE(EXCLUDED.trustee_ref_id, ad_acl_entries.trustee_ref_id),
    object_guid = CASE WHEN EXCLUDED.object_guid <> '' THEN EXCLUDED.object_guid ELSE ad_acl_entries.object_guid END,
    object_name = CASE WHEN EXCLUDED.object_name <> '' THEN EXCLUDED.object_name ELSE ad_acl_entries.object_name END,
    object_class = CASE WHEN EXCLUDED.object_class <> '' THEN EXCLUDED.object_class ELSE ad_acl_entries.object_class END,
    trustee_dn = CASE WHEN EXCLUDED.trustee_dn <> '' THEN EXCLUDED.trustee_dn ELSE ad_acl_entries.trustee_dn END,
    trustee_name = CASE WHEN EXCLUDED.trustee_name <> '' THEN EXCLUDED.trustee_name ELSE ad_acl_entries.trustee_name END,
    rights = EXCLUDED.rights,
    inheritance = EXCLUDED.inheritance,
    status = 'active',
    last_seen = GREATEST(ad_acl_entries.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, domainRef, nullableInt64(sql.NullInt64{Int64: objectRef, Valid: objectRef > 0}),
			nullableInt64(sql.NullInt64{Int64: trusteeRef, Valid: trusteeRef > 0}),
			strings.ToLower(strings.TrimSpace(ace.ObjectGUID)), objectDN, ace.ObjectName, ace.ObjectClass,
			trusteeSID, ace.TrusteeDN, ace.TrusteeName, accessType, int64(ace.AccessMask),
			marshalStringArray(rights), ace.Inherited, ace.Inheritance, snap.StartedAt,
		); err != nil {
			return err
		}
		if objectRef > 0 && trusteeRef > 0 && accessType != "audit" {
			if err := p.relate(objectRef, trusteeRef, "acl_grant", "directed", 0.99, "observed", map[string]any{
				"access_type": accessType,
				"access_mask": ace.AccessMask,
				"rights":      rights,
				"inherited":   ace.Inherited,
			}); err != nil {
				return err
			}
		}
		p.result.Counts["ad_acl"]++
	}
	if err := staleTable("ad_acl_entries", "ad_acl"); err != nil {
		return err
	}

	for _, authority := range snap.ADCSAuthorities {
		key := strings.ToLower(strings.TrimSpace(firstText(authority.Key, authority.Name, authority.DNSHostName)))
		if key == "" {
			continue
		}
		domainRef := resolveDomain(authority.DomainFQDN, "")
		if domainRef <= 0 {
			continue
		}
		extra := mergeEvidenceJSON(nil, authority.Extra)
		if _, err := p.tx.Exec(`
INSERT INTO adcs_authorities(owner_scope_id, domain_ref_id, authority_key, name, display_name,
                            dns_host_name, certificate_templates, flags, status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7::text[],$8,'active',$9::jsonb,$10,$10)
ON CONFLICT (owner_scope_id, domain_ref_id, authority_key) DO UPDATE SET
    name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE adcs_authorities.name END,
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE adcs_authorities.display_name END,
    dns_host_name = CASE WHEN EXCLUDED.dns_host_name <> '' THEN EXCLUDED.dns_host_name ELSE adcs_authorities.dns_host_name END,
    certificate_templates = EXCLUDED.certificate_templates,
    flags = EXCLUDED.flags,
    status = 'active',
    extra = adcs_authorities.extra || EXCLUDED.extra,
    last_seen = GREATEST(adcs_authorities.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, domainRef, key, authority.Name, authority.DisplayName, authority.DNSHostName,
			marshalStringArray(cleanStrings(authority.CertificateTemplates, 256, 256)),
			authority.Flags, extra, snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["adcs_authority"]++
	}
	for _, template := range snap.ADCSTemplates {
		key := strings.ToLower(strings.TrimSpace(firstText(template.Key, template.Name, template.DisplayName)))
		if key == "" {
			continue
		}
		domainRef := resolveDomain(template.DomainFQDN, "")
		if domainRef <= 0 {
			continue
		}
		if _, err := p.tx.Exec(`
INSERT INTO adcs_templates(owner_scope_id, domain_ref_id, template_key, name, display_name,
                           schema_version, enrollment_flags, name_flags, ra_signature,
                           extended_key_usage, indicators, status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::text[],$11::text[],'active',$12::jsonb,$13,$13)
ON CONFLICT (owner_scope_id, domain_ref_id, template_key) DO UPDATE SET
    name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE adcs_templates.name END,
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE adcs_templates.display_name END,
    schema_version = EXCLUDED.schema_version,
    enrollment_flags = EXCLUDED.enrollment_flags,
    name_flags = EXCLUDED.name_flags,
    ra_signature = EXCLUDED.ra_signature,
    extended_key_usage = EXCLUDED.extended_key_usage,
    indicators = EXCLUDED.indicators,
    status = 'active',
    extra = adcs_templates.extra || EXCLUDED.extra,
    last_seen = GREATEST(adcs_templates.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, domainRef, key, template.Name, template.DisplayName,
			template.SchemaVersion, template.EnrollmentFlags, template.NameFlags, template.RASignature,
			marshalStringArray(cleanStrings(template.ExtendedKeyUsage, 64, 128)),
			marshalStringArray(cleanStrings(template.Indicators, 32, 128)),
			mergeEvidenceJSON(nil, template.Extra), snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["adcs_template"]++
	}
	for _, table := range []string{"adcs_authorities", "adcs_templates"} {
		if err := staleTable(table, "ad_adcs"); err != nil {
			return err
		}
	}

	for _, ou := range snap.OUs {
		key := strings.ToLower(strings.TrimSpace(firstText(ou.Key, ou.DN)))
		if key == "" {
			continue
		}
		domainRef := resolveDomain(ou.DomainFQDN, ou.DN)
		if domainRef <= 0 {
			continue
		}
		if _, err := p.tx.Exec(`
INSERT INTO ad_ous(owner_scope_id, domain_ref_id, ou_key, name, dn, linked_gpo_dns, gpo_options,
                   status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6::text[],$7,'active',$8::jsonb,$9,$9)
ON CONFLICT (owner_scope_id, domain_ref_id, ou_key) DO UPDATE SET
    name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE ad_ous.name END,
    dn = EXCLUDED.dn,
    linked_gpo_dns = EXCLUDED.linked_gpo_dns,
    gpo_options = EXCLUDED.gpo_options,
    status = 'active',
    extra = ad_ous.extra || EXCLUDED.extra,
    last_seen = GREATEST(ad_ous.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, domainRef, key, ou.Name, ou.DN,
			marshalStringArray(cleanStrings(ou.LinkedGPODNs, 128, 512)),
			ou.GPOOptions, mergeEvidenceJSON(nil, ou.Extra), snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["ad_ou"]++
	}
	for _, gpo := range snap.GPOs {
		key := strings.ToLower(strings.TrimSpace(firstText(gpo.Key, gpo.DN)))
		if key == "" {
			continue
		}
		domainRef := resolveDomain(gpo.DomainFQDN, gpo.DN)
		if domainRef <= 0 {
			continue
		}
		if _, err := p.tx.Exec(`
INSERT INTO ad_gpos(owner_scope_id, domain_ref_id, gpo_key, display_name, dn, sysvol_path,
                    flags, version, status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'active',$9::jsonb,$10,$10)
ON CONFLICT (owner_scope_id, domain_ref_id, gpo_key) DO UPDATE SET
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE ad_gpos.display_name END,
    dn = EXCLUDED.dn,
    sysvol_path = CASE WHEN EXCLUDED.sysvol_path <> '' THEN EXCLUDED.sysvol_path ELSE ad_gpos.sysvol_path END,
    flags = EXCLUDED.flags,
    version = EXCLUDED.version,
    status = 'active',
    extra = ad_gpos.extra || EXCLUDED.extra,
    last_seen = GREATEST(ad_gpos.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, domainRef, key, gpo.DisplayName, gpo.DN, gpo.SYSVolPath, gpo.Flags, gpo.Version,
			mergeEvidenceJSON(nil, gpo.Extra), snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["ad_gpo"]++
	}
	for _, table := range []string{"ad_ous", "ad_gpos"} {
		if err := staleTable(table, "ad_ou_gpo"); err != nil {
			return err
		}
	}
	return nil
}

func (p *planeIngestTx) ingestEntraStructured(
	snap *assetplane.EntraSnapshot,
	tenantRef int64,
	identityRefs, appRefs, spRefs, deviceRefsByDeviceID, deviceRefsByObjectID map[string]int64,
) error {
	if snap == nil || tenantRef <= 0 {
		return nil
	}
	for _, assignment := range snap.PIMAssignments {
		principalID := strings.TrimSpace(assignment.PrincipalID)
		roleDefID := strings.TrimSpace(assignment.RoleDefinitionID)
		if principalID == "" || roleDefID == "" {
			continue
		}
		assignmentType := strings.ToLower(strings.TrimSpace(assignment.AssignmentType))
		if assignmentType != "eligible" && assignmentType != "active" {
			continue
		}
		scope := strings.TrimSpace(assignment.Scope)
		principalRef := identityRefs[principalID]
		if _, err := p.tx.Exec(`
INSERT INTO cloud_pim_assignments(owner_scope_id, cloud_tenant_ref_id, principal_ref_id,
                                 principal_object_id, principal_display, role_definition_id,
                                 role_name, assignment_type, scope, start_time, end_time,
                                 status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::timestamptz,$11::timestamptz,'active',$12::jsonb,$13,$13)
ON CONFLICT (owner_scope_id, cloud_tenant_ref_id, principal_object_id, role_definition_id, assignment_type, scope)
DO UPDATE SET
    principal_ref_id = COALESCE(EXCLUDED.principal_ref_id, cloud_pim_assignments.principal_ref_id),
    principal_display = CASE WHEN EXCLUDED.principal_display <> '' THEN EXCLUDED.principal_display ELSE cloud_pim_assignments.principal_display END,
    role_name = CASE WHEN EXCLUDED.role_name <> '' THEN EXCLUDED.role_name ELSE cloud_pim_assignments.role_name END,
    start_time = EXCLUDED.start_time,
    end_time = EXCLUDED.end_time,
    status = 'active',
    extra = cloud_pim_assignments.extra || EXCLUDED.extra,
    last_seen = GREATEST(cloud_pim_assignments.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, tenantRef, nullableInt64(sql.NullInt64{Int64: principalRef, Valid: principalRef > 0}),
			principalID, assignment.PrincipalDisplay, roleDefID, assignment.RoleName, assignmentType, scope,
			nullableTimeArg(assignment.StartTime), nullableTimeArg(assignment.EndTime),
			mergeEvidenceJSON(nil, assignment.Extra), snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["pim_assignment"]++
	}
	for _, policy := range snap.ConditionalAccessPolicies {
		policyID := strings.TrimSpace(policy.PolicyID)
		if policyID == "" {
			continue
		}
		if _, err := p.tx.Exec(`
INSERT INTO cloud_conditional_access_policies(owner_scope_id, cloud_tenant_ref_id, policy_id,
                                              display_name, state, conditions, grant_controls,
                                              session_controls, target_summary, status, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7::jsonb,$8::jsonb,$9::jsonb,'active',$10,$10)
ON CONFLICT (owner_scope_id, cloud_tenant_ref_id, policy_id) DO UPDATE SET
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE cloud_conditional_access_policies.display_name END,
    state = EXCLUDED.state,
    conditions = EXCLUDED.conditions,
    grant_controls = EXCLUDED.grant_controls,
    session_controls = EXCLUDED.session_controls,
    target_summary = EXCLUDED.target_summary,
    status = 'active',
    last_seen = GREATEST(cloud_conditional_access_policies.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, tenantRef, policyID, policy.DisplayName, policy.State,
			jsonObjectString(policy.Conditions), jsonObjectString(policy.GrantControls),
			jsonObjectString(policy.SessionControls), jsonObjectString(policy.TargetSummary),
			snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["conditional_access_policy"]++
	}
	for _, assignment := range snap.RBACAssignments {
		principalID := strings.TrimSpace(assignment.PrincipalID)
		roleDefID := strings.TrimSpace(assignment.RoleDefinitionID)
		if principalID == "" || roleDefID == "" {
			continue
		}
		scope := strings.TrimSpace(assignment.Scope)
		key := strings.TrimSpace(assignment.AssignmentID)
		if key != "" {
			key = "arm:" + key
		} else {
			key = stableStructuredKey("rbac", assignment.SubscriptionID, principalID, roleDefID, scope)
		}
		principalRef := identityRefs[principalID]
		if _, err := p.tx.Exec(`
INSERT INTO cloud_rbac_assignments(owner_scope_id, cloud_tenant_ref_id, assignment_key, assignment_id,
                                  subscription_id, subscription_name, principal_object_id, principal_ref_id,
                                  principal_display, role_definition_id, role_name, scope, status, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'active',$13,$13)
ON CONFLICT (owner_scope_id, cloud_tenant_ref_id, assignment_key) DO UPDATE SET
    assignment_id = EXCLUDED.assignment_id,
    subscription_id = EXCLUDED.subscription_id,
    subscription_name = EXCLUDED.subscription_name,
    principal_object_id = EXCLUDED.principal_object_id,
    principal_ref_id = COALESCE(EXCLUDED.principal_ref_id, cloud_rbac_assignments.principal_ref_id),
    principal_display = CASE WHEN EXCLUDED.principal_display <> '' THEN EXCLUDED.principal_display ELSE cloud_rbac_assignments.principal_display END,
    role_definition_id = EXCLUDED.role_definition_id,
    role_name = EXCLUDED.role_name,
    scope = EXCLUDED.scope,
    status = 'active',
    last_seen = GREATEST(cloud_rbac_assignments.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, tenantRef, key, assignment.AssignmentID, assignment.SubscriptionID,
			assignment.SubscriptionName, principalID, nullableInt64(sql.NullInt64{Int64: principalRef, Valid: principalRef > 0}),
			assignment.PrincipalDisplay, roleDefID, assignment.RoleName, scope, snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["rbac_assignment"]++
	}
	for _, grant := range snap.AppGrants {
		kind := strings.ToLower(strings.TrimSpace(grant.GrantKind))
		if kind != "delegated" && kind != "application" {
			continue
		}
		appRef := int64(0)
		if appID := strings.ToLower(strings.TrimSpace(grant.AppID)); appID != "" {
			appRef = appRefs[appID]
		}
		if appRef == 0 {
			if clientID := strings.ToLower(strings.TrimSpace(grant.ClientID)); clientID != "" {
				appRef = spRefs[clientID]
			}
		}
		key := strings.TrimSpace(grant.GrantID)
		if key != "" {
			key = kind + ":" + key
		} else {
			key = stableStructuredKey(kind, grant.ClientID, grant.ResourceID, grant.PrincipalID, grant.Permission, grant.ConsentType, grant.AppRoleID)
		}
		if _, err := p.tx.Exec(`
INSERT INTO cloud_app_permission_grants(owner_scope_id, cloud_tenant_ref_id, app_ref_id, grant_key,
                                        grant_id, grant_kind, client_id, resource_id, resource_display,
                                        principal_id, principal_type, permission, consent_type,
                                        app_role_id, status, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'active',$15,$15)
ON CONFLICT (owner_scope_id, cloud_tenant_ref_id, grant_key) DO UPDATE SET
    app_ref_id = COALESCE(EXCLUDED.app_ref_id, cloud_app_permission_grants.app_ref_id),
    grant_id = CASE WHEN EXCLUDED.grant_id <> '' THEN EXCLUDED.grant_id ELSE cloud_app_permission_grants.grant_id END,
    client_id = EXCLUDED.client_id,
    resource_id = EXCLUDED.resource_id,
    resource_display = CASE WHEN EXCLUDED.resource_display <> '' THEN EXCLUDED.resource_display ELSE cloud_app_permission_grants.resource_display END,
    principal_id = EXCLUDED.principal_id,
    principal_type = EXCLUDED.principal_type,
    permission = EXCLUDED.permission,
    consent_type = EXCLUDED.consent_type,
    app_role_id = EXCLUDED.app_role_id,
    status = 'active',
    last_seen = GREATEST(cloud_app_permission_grants.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, tenantRef, nullableInt64(sql.NullInt64{Int64: appRef, Valid: appRef > 0}),
			key, grant.GrantID, kind, grant.ClientID, grant.ResourceID, grant.ResourceDisplay,
			grant.PrincipalID, grant.PrincipalType, grant.Permission, grant.ConsentType,
			grant.AppRoleID, snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["app_permission_grant"]++
	}
	for _, config := range snap.FederationConfigs {
		kind := strings.TrimSpace(config.ConfigKind)
		identifier := strings.ToLower(strings.TrimSpace(config.Identifier))
		if kind == "" || identifier == "" {
			continue
		}
		if _, err := p.tx.Exec(`
INSERT INTO cloud_federation_configs(owner_scope_id, cloud_tenant_ref_id, config_kind, identifier,
                                    display_name, enabled, details, status, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,'active',$8,$8)
ON CONFLICT (owner_scope_id, cloud_tenant_ref_id, config_kind, identifier) DO UPDATE SET
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE cloud_federation_configs.display_name END,
    enabled = EXCLUDED.enabled,
    details = EXCLUDED.details,
    status = 'active',
    last_seen = GREATEST(cloud_federation_configs.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, tenantRef, kind, identifier, config.DisplayName, config.Enabled,
			jsonObjectString(config.Details), snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["federation_config"]++
	}
	for _, tenant := range snap.ExternalTenants {
		externalID := strings.TrimSpace(tenant.TenantID)
		if externalID == "" {
			continue
		}
		if _, err := p.tx.Exec(`
INSERT INTO cloud_external_tenants(owner_scope_id, cloud_tenant_ref_id, external_tenant_id,
                                   display_name, default_domain, status, extra, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,'active',$6::jsonb,$7,$7)
ON CONFLICT (owner_scope_id, cloud_tenant_ref_id, external_tenant_id) DO UPDATE SET
    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE cloud_external_tenants.display_name END,
    default_domain = CASE WHEN EXCLUDED.default_domain <> '' THEN EXCLUDED.default_domain ELSE cloud_external_tenants.default_domain END,
    status = 'active',
    extra = cloud_external_tenants.extra || EXCLUDED.extra,
    last_seen = GREATEST(cloud_external_tenants.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, tenantRef, externalID, tenant.DisplayName, tenant.DefaultDomain,
			mergeEvidenceJSON(nil, tenant.Extra), snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["external_tenant"]++
	}
	for _, record := range snap.IntuneRecords {
		managedID := strings.TrimSpace(record.ManagedDeviceID)
		if managedID == "" {
			continue
		}
		deviceRef := deviceRefsByDeviceID[strings.ToLower(strings.TrimSpace(record.AzureADDeviceID))]
		if deviceRef == 0 {
			deviceRef = deviceRefsByObjectID[strings.ToLower(strings.TrimSpace(record.AzureADDeviceID))]
		}
		if _, err := p.tx.Exec(`
INSERT INTO cloud_intune_records(owner_scope_id, cloud_tenant_ref_id, device_ref_id, managed_device_id,
                                 azure_ad_device_id, device_name, owner_type, management_agent,
                                 operating_system, compliance_state, status, details, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'active',$11::jsonb,$12,$12)
ON CONFLICT (owner_scope_id, cloud_tenant_ref_id, managed_device_id) DO UPDATE SET
    device_ref_id = COALESCE(EXCLUDED.device_ref_id, cloud_intune_records.device_ref_id),
    azure_ad_device_id = CASE WHEN EXCLUDED.azure_ad_device_id <> '' THEN EXCLUDED.azure_ad_device_id ELSE cloud_intune_records.azure_ad_device_id END,
    device_name = CASE WHEN EXCLUDED.device_name <> '' THEN EXCLUDED.device_name ELSE cloud_intune_records.device_name END,
    owner_type = EXCLUDED.owner_type,
    management_agent = EXCLUDED.management_agent,
    operating_system = EXCLUDED.operating_system,
    compliance_state = EXCLUDED.compliance_state,
    status = 'active',
    details = EXCLUDED.details,
    last_seen = GREATEST(cloud_intune_records.last_seen, EXCLUDED.last_seen),
    updated_at = now()`,
			p.scopeID, tenantRef, nullableInt64(sql.NullInt64{Int64: deviceRef, Valid: deviceRef > 0}),
			managedID, record.AzureADDeviceID, record.DeviceName, record.OwnerType,
			record.ManagementAgent, record.OperatingSystem, record.ComplianceState,
			jsonObjectString(record.Details), snap.StartedAt); err != nil {
			return err
		}
		p.result.Counts["intune_record"]++
	}

	if snap.Complete {
		checks := []struct {
			capability    string
			tables        []string
			fullResources []string
		}{
			{"entra_pim", []string{"cloud_pim_assignments"}, nil},
			{"entra_conditional_access", []string{"cloud_conditional_access_policies"}, nil},
			{"entra_rbac", []string{"cloud_rbac_assignments"}, nil},
			{"entra_app_grants", []string{"cloud_app_permission_grants"}, []string{"servicePrincipals"}},
			{"entra_federation", []string{"cloud_federation_configs"}, nil},
			{"entra_external_tenants", []string{"cloud_external_tenants"}, []string{"users", "groups", "servicePrincipals"}},
			{"entra_intune", []string{"cloud_intune_records"}, nil},
		}
		for _, check := range checks {
			if !capabilityCollected(snap.Capabilities, check.capability) {
				continue
			}
			full := true
			for _, resource := range check.fullResources {
				if !snap.FullResources[resource] {
					full = false
					break
				}
			}
			if !full {
				continue
			}
			for _, table := range check.tables {
				res, err := p.tx.Exec(`UPDATE `+table+` SET status='stale', updated_at=now()
WHERE owner_scope_id=$1 AND cloud_tenant_ref_id=$2 AND status='active' AND last_seen < $3`,
					p.scopeID, tenantRef, snap.StartedAt)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					p.addStaleCount(int(n))
				}
			}
		}
	}
	return nil
}
