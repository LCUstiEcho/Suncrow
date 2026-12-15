package assetplane

import "time"

const (
	PlaneIntranet = "intranet"
	PlaneCloud    = "cloud"
)

type EntityRef struct {
	Plane   string `json:"plane,omitempty"`
	Kind    string `json:"kind"`
	Key     string `json:"key"`
	KeyKind string `json:"key_kind,omitempty"`
}

type CapabilityResult struct {
	Key       string         `json:"key"`
	State     string         `json:"state"`
	LastError string         `json:"last_error,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
}

type ADForest struct {
	RootDomain string `json:"root_domain"`
	Name       string `json:"name,omitempty"`
	SID        string `json:"sid,omitempty"`
}

type ADDomain struct {
	FQDN             string         `json:"fqdn"`
	NetBIOS          string         `json:"netbios,omitempty"`
	SID              string         `json:"sid,omitempty"`
	ForestRootDomain string         `json:"forest_root_domain,omitempty"`
	IsTrust          bool           `json:"is_trust,omitempty"`
	TrustPartner     string         `json:"trust_partner,omitempty"`
	TrustDirection   string         `json:"trust_direction,omitempty"`
	TrustType        string         `json:"trust_type,omitempty"`
	TrustAttributes  string         `json:"trust_attributes,omitempty"`
	TrustTransitive  bool           `json:"trust_transitive,omitempty"`
	TrustSelective   bool           `json:"trust_selective_auth,omitempty"`
	TrustSIDFilter   bool           `json:"trust_sid_filtering,omitempty"`
	Extra            map[string]any `json:"extra,omitempty"`
}

type ADACLEntry struct {
	ObjectGUID  string   `json:"object_guid,omitempty"`
	ObjectDN    string   `json:"object_dn"`
	ObjectName  string   `json:"object_name,omitempty"`
	ObjectClass string   `json:"object_class,omitempty"`
	TrusteeSID  string   `json:"trustee_sid"`
	TrusteeDN   string   `json:"trustee_dn,omitempty"`
	TrusteeName string   `json:"trustee_name,omitempty"`
	AccessType  string   `json:"access_type"`
	AccessMask  uint32   `json:"access_mask"`
	Rights      []string `json:"rights,omitempty"`
	Inherited   bool     `json:"inherited,omitempty"`
	Inheritance string   `json:"inheritance,omitempty"`
	DomainFQDN  string   `json:"domain_fqdn,omitempty"`
}

type ADCSAuthority struct {
	Key                  string         `json:"key"`
	Name                 string         `json:"name,omitempty"`
	DisplayName          string         `json:"display_name,omitempty"`
	DNSHostName          string         `json:"dns_host_name,omitempty"`
	CertificateTemplates []string       `json:"certificate_templates,omitempty"`
	Flags                int64          `json:"flags,omitempty"`
	DomainFQDN           string         `json:"domain_fqdn,omitempty"`
	Extra                map[string]any `json:"extra,omitempty"`
}

type ADCSTemplate struct {
	Key              string         `json:"key"`
	Name             string         `json:"name,omitempty"`
	DisplayName      string         `json:"display_name,omitempty"`
	SchemaVersion    int64          `json:"schema_version,omitempty"`
	EnrollmentFlags  int64          `json:"enrollment_flags,omitempty"`
	NameFlags        int64          `json:"name_flags,omitempty"`
	RASignature      int64          `json:"ra_signature,omitempty"`
	ExtendedKeyUsage []string       `json:"extended_key_usage,omitempty"`
	Indicators       []string       `json:"indicators,omitempty"`
	DomainFQDN       string         `json:"domain_fqdn,omitempty"`
	Extra            map[string]any `json:"extra,omitempty"`
}

type ADOU struct {
	Key          string         `json:"key"`
	Name         string         `json:"name,omitempty"`
	DN           string         `json:"dn"`
	LinkedGPODNs []string       `json:"linked_gpo_dns,omitempty"`
	GPOOptions   int64          `json:"gpo_options,omitempty"`
	DomainFQDN   string         `json:"domain_fqdn,omitempty"`
	Extra        map[string]any `json:"extra,omitempty"`
}

type ADGPO struct {
	Key         string         `json:"key"`
	DisplayName string         `json:"display_name,omitempty"`
	DN          string         `json:"dn"`
	SYSVolPath  string         `json:"sysvol_path,omitempty"`
	Flags       int64          `json:"flags,omitempty"`
	Version     int64          `json:"version,omitempty"`
	DomainFQDN  string         `json:"domain_fqdn,omitempty"`
	Extra       map[string]any `json:"extra,omitempty"`
}

type ADComputer struct {
	ObjectGUID         string         `json:"object_guid,omitempty"`
	ObjectSID          string         `json:"object_sid,omitempty"`
	SAMAccountName     string         `json:"sam_account_name,omitempty"`
	Hostname           string         `json:"hostname,omitempty"`
	FQDN               string         `json:"fqdn,omitempty"`
	OperatingSystem    string         `json:"operating_system,omitempty"`
	OperatingSystemVer string         `json:"operating_system_version,omitempty"`
	IPAddresses        []string       `json:"ip_addresses,omitempty"`
	MACAddresses       []string       `json:"mac_addresses,omitempty"`
	Roles              []string       `json:"roles,omitempty"`
	IsDomainController bool           `json:"is_domain_controller,omitempty"`
	AccountEnabled     bool           `json:"account_enabled"`
	UAC                int64          `json:"uac,omitempty"`
	Delegation         []string       `json:"delegation,omitempty"`
	SPNs               []string       `json:"spns,omitempty"`
	MemberOfDNs        []string       `json:"member_of_dns,omitempty"`
	DomainFQDN         string         `json:"domain_fqdn,omitempty"`
	Extra              map[string]any `json:"extra,omitempty"`
}

type ADUser struct {
	ObjectGUID     string         `json:"object_guid,omitempty"`
	ObjectSID      string         `json:"object_sid,omitempty"`
	SAMAccountName string         `json:"sam_account_name,omitempty"`
	UPN            string         `json:"upn,omitempty"`
	DisplayName    string         `json:"display_name,omitempty"`
	Email          string         `json:"email,omitempty"`
	Title          string         `json:"title,omitempty"`
	Department     string         `json:"department,omitempty"`
	Subtype        string         `json:"subtype,omitempty"`
	AccountEnabled bool           `json:"account_enabled"`
	UAC            int64          `json:"uac,omitempty"`
	Delegation     []string       `json:"delegation,omitempty"`
	IsAdmin        bool           `json:"is_admin"`
	Roles          []string       `json:"roles,omitempty"`
	MemberOfDNs    []string       `json:"member_of_dns,omitempty"`
	SPNs           []string       `json:"spns,omitempty"`
	GroupNames     []string       `json:"group_names,omitempty"`
	DomainFQDN     string         `json:"domain_fqdn,omitempty"`
	Extra          map[string]any `json:"extra,omitempty"`
}

type ADGroup struct {
	ObjectGUID     string         `json:"object_guid,omitempty"`
	ObjectSID      string         `json:"object_sid,omitempty"`
	SAMAccountName string         `json:"sam_account_name,omitempty"`
	DisplayName    string         `json:"display_name,omitempty"`
	Description    string         `json:"description,omitempty"`
	IsAdmin        bool           `json:"is_admin"`
	MemberDNs      []string       `json:"member_dns,omitempty"`
	DomainFQDN     string         `json:"domain_fqdn,omitempty"`
	Extra          map[string]any `json:"extra,omitempty"`
}

type LocalIdentity struct {
	ObjectSID      string         `json:"object_sid,omitempty"`
	Username       string         `json:"username"`
	DisplayName    string         `json:"display_name,omitempty"`
	Subtype        string         `json:"subtype,omitempty"`
	AccountEnabled *bool          `json:"account_enabled,omitempty"`
	IsAdmin        bool           `json:"is_admin,omitempty"`
	Roles          []string       `json:"roles,omitempty"`
	GroupNames     []string       `json:"group_names,omitempty"`
	Extra          map[string]any `json:"extra,omitempty"`
}

type LocalIdentitySnapshot struct {
	Full         bool               `json:"full"`
	StartedAt    time.Time          `json:"started_at,omitempty"`
	Identities   []LocalIdentity    `json:"identities"`
	Capabilities []CapabilityResult `json:"capabilities,omitempty"`
}

type NATView struct {
	OutsideAddress string         `json:"outside_address,omitempty"`
	OutsidePort    int            `json:"outside_port,omitempty"`
	InsideAddress  string         `json:"inside_address,omitempty"`
	InsidePort     int            `json:"inside_port,omitempty"`
	Transport      string         `json:"transport,omitempty"`
	Protocol       string         `json:"protocol,omitempty"`
	Confidence     float64        `json:"confidence,omitempty"`
	Extra          map[string]any `json:"extra,omitempty"`
}

type NATViewSnapshot struct {
	Full      bool      `json:"full"`
	StartedAt time.Time `json:"started_at,omitempty"`
	Views     []NATView `json:"views"`
}

type DHCPLease struct {
	LeaseID        string         `json:"lease_id,omitempty"`
	IPAddress      string         `json:"ip_address"`
	MACAddress     string         `json:"mac_address,omitempty"`
	Hostname       string         `json:"hostname,omitempty"`
	NetworkScopeID int64          `json:"network_scope_id,omitempty"`
	ValidFrom      *time.Time     `json:"valid_from,omitempty"`
	ValidTo        *time.Time     `json:"valid_to,omitempty"`
	Extra          map[string]any `json:"extra,omitempty"`
}

type DHCPLeaseSnapshot struct {
	Full      bool        `json:"full"`
	StartedAt time.Time   `json:"started_at,omitempty"`
	Leases    []DHCPLease `json:"leases"`
}

type ADSnapshot struct {
	Full            bool               `json:"full"`
	Complete        bool               `json:"complete"`
	StartedAt       time.Time          `json:"started_at"`
	Forest          *ADForest          `json:"forest,omitempty"`
	Domains         []ADDomain         `json:"domains"`
	Computers       []ADComputer       `json:"computers"`
	Users           []ADUser           `json:"users"`
	Groups          []ADGroup          `json:"groups"`
	ACLs            []ADACLEntry       `json:"acl_entries,omitempty"`
	ADCSAuthorities []ADCSAuthority    `json:"adcs_authorities,omitempty"`
	ADCSTemplates   []ADCSTemplate     `json:"adcs_templates,omitempty"`
	OUs             []ADOU             `json:"ous,omitempty"`
	GPOs            []ADGPO            `json:"gpos,omitempty"`
	Capabilities    []CapabilityResult `json:"capabilities,omitempty"`
}

type EntraIdentity struct {
	ObjectID              string         `json:"object_id"`
	IdentityKind          string         `json:"identity_kind"`
	Origin                string         `json:"origin,omitempty"`
	UPN                   string         `json:"upn,omitempty"`
	DisplayName           string         `json:"display_name,omitempty"`
	AccountEnabled        *bool          `json:"account_enabled,omitempty"`
	OnPremisesImmutableID string         `json:"on_premises_immutable_id,omitempty"`
	OnPremisesSID         string         `json:"on_premises_sid,omitempty"`
	Roles                 []string       `json:"roles,omitempty"`
	Groups                []string       `json:"groups,omitempty"`
	GroupIDs              []string       `json:"group_ids,omitempty"`
	PIMState              string         `json:"pim_state,omitempty"`
	ExternalAccess        string         `json:"external_access,omitempty"`
	Extra                 map[string]any `json:"extra,omitempty"`
}

type EntraApp struct {
	AppID                string         `json:"app_id"`
	DisplayName          string         `json:"display_name,omitempty"`
	RegistrationObjectID string         `json:"registration_object_id,omitempty"`
	ServicePrincipalID   string         `json:"service_principal_id,omitempty"`
	HomeTenantID         string         `json:"home_tenant_id,omitempty"`
	AppSubtype           string         `json:"app_sub_type,omitempty"`
	Publisher            string         `json:"publisher,omitempty"`
	Owners               []string       `json:"owners,omitempty"`
	PermissionsSummary   map[string]any `json:"permissions_summary,omitempty"`
	ConsentState         string         `json:"consent_state,omitempty"`
	ExternalTenantCount  int            `json:"external_tenant_count"`
	CredentialStatus     string         `json:"credential_status,omitempty"`
	CredentialExpiresAt  *time.Time     `json:"credential_expires_at,omitempty"`
	RedirectURIs         []string       `json:"redirect_uris,omitempty"`
	Extra                map[string]any `json:"extra,omitempty"`
}

type EntraDevice struct {
	DeviceID         string         `json:"device_id"`
	DisplayName      string         `json:"display_name,omitempty"`
	JoinType         string         `json:"join_type,omitempty"`
	ManagementState  string         `json:"management_state,omitempty"`
	ComplianceState  string         `json:"compliance_state,omitempty"`
	OwnerDisplay     string         `json:"owner_display,omitempty"`
	Hostname         string         `json:"hostname,omitempty"`
	IPAddresses      []string       `json:"ip_addresses,omitempty"`
	OnPremisesSync   bool           `json:"on_premises_sync,omitempty"`
	OnPremisesSID    string         `json:"on_premises_sid,omitempty"`
	AlternativeNames []string       `json:"alternative_names,omitempty"`
	Extra            map[string]any `json:"extra,omitempty"`
}

type EntraPIMAssignment struct {
	PrincipalID      string         `json:"principal_id"`
	PrincipalDisplay string         `json:"principal_display,omitempty"`
	RoleDefinitionID string         `json:"role_definition_id"`
	RoleName         string         `json:"role_name,omitempty"`
	AssignmentType   string         `json:"assignment_type"`
	Scope            string         `json:"scope,omitempty"`
	StartTime        *time.Time     `json:"start_time,omitempty"`
	EndTime          *time.Time     `json:"end_time,omitempty"`
	Extra            map[string]any `json:"extra,omitempty"`
}

type EntraConditionalAccessPolicy struct {
	PolicyID        string         `json:"policy_id"`
	DisplayName     string         `json:"display_name,omitempty"`
	State           string         `json:"state,omitempty"`
	Conditions      map[string]any `json:"conditions,omitempty"`
	GrantControls   map[string]any `json:"grant_controls,omitempty"`
	SessionControls map[string]any `json:"session_controls,omitempty"`
	TargetSummary   map[string]any `json:"target_summary,omitempty"`
}

type EntraRBACAssignment struct {
	AssignmentID     string `json:"assignment_id,omitempty"`
	SubscriptionID   string `json:"subscription_id,omitempty"`
	SubscriptionName string `json:"subscription_name,omitempty"`
	PrincipalID      string `json:"principal_id"`
	PrincipalDisplay string `json:"principal_display,omitempty"`
	RoleDefinitionID string `json:"role_definition_id"`
	RoleName         string `json:"role_name,omitempty"`
	Scope            string `json:"scope,omitempty"`
}

type EntraAppPermissionGrant struct {
	GrantID         string `json:"grant_id,omitempty"`
	GrantKind       string `json:"grant_kind"`
	AppID           string `json:"app_id,omitempty"`
	ClientID        string `json:"client_id,omitempty"`
	ResourceID      string `json:"resource_id,omitempty"`
	ResourceDisplay string `json:"resource_display,omitempty"`
	PrincipalID     string `json:"principal_id,omitempty"`
	PrincipalType   string `json:"principal_type,omitempty"`
	Permission      string `json:"permission,omitempty"`
	ConsentType     string `json:"consent_type,omitempty"`
	AppRoleID       string `json:"app_role_id,omitempty"`
}

type EntraFederationConfig struct {
	ConfigKind  string         `json:"config_kind"`
	Identifier  string         `json:"identifier"`
	DisplayName string         `json:"display_name,omitempty"`
	Enabled     bool           `json:"enabled"`
	Details     map[string]any `json:"details,omitempty"`
}

type EntraExternalTenant struct {
	TenantID      string         `json:"tenant_id"`
	DisplayName   string         `json:"display_name,omitempty"`
	DefaultDomain string         `json:"default_domain,omitempty"`
	Extra         map[string]any `json:"extra,omitempty"`
}

type EntraIntuneRecord struct {
	ManagedDeviceID string         `json:"managed_device_id"`
	AzureADDeviceID string         `json:"azure_ad_device_id,omitempty"`
	DeviceName      string         `json:"device_name,omitempty"`
	OwnerType       string         `json:"owner_type,omitempty"`
	ManagementAgent string         `json:"management_agent,omitempty"`
	OperatingSystem string         `json:"operating_system,omitempty"`
	ComplianceState string         `json:"compliance_state,omitempty"`
	Details         map[string]any `json:"details,omitempty"`
}

type EntraSnapshot struct {
	TenantID                  string                         `json:"tenant_id"`
	DisplayName               string                         `json:"display_name,omitempty"`
	VerifiedDomains           []string                       `json:"verified_domains,omitempty"`
	CloudEnvironment          string                         `json:"cloud_environment,omitempty"`
	Full                      bool                           `json:"full"`
	FullResources             map[string]bool                `json:"full_resources,omitempty"`
	Complete                  bool                           `json:"complete"`
	StartedAt                 time.Time                      `json:"started_at"`
	Identities                []EntraIdentity                `json:"identities"`
	Apps                      []EntraApp                     `json:"apps"`
	Devices                   []EntraDevice                  `json:"devices"`
	PIMAssignments            []EntraPIMAssignment           `json:"pim_assignments,omitempty"`
	ConditionalAccessPolicies []EntraConditionalAccessPolicy `json:"conditional_access_policies,omitempty"`
	RBACAssignments           []EntraRBACAssignment          `json:"rbac_assignments,omitempty"`
	AppGrants                 []EntraAppPermissionGrant      `json:"app_permission_grants,omitempty"`
	FederationConfigs         []EntraFederationConfig        `json:"federation_configs,omitempty"`
	ExternalTenants           []EntraExternalTenant          `json:"external_tenants,omitempty"`
	IntuneRecords             []EntraIntuneRecord            `json:"intune_records,omitempty"`
	Deleted                   []EntityRef                    `json:"deleted,omitempty"`
	Capabilities              []CapabilityResult             `json:"capabilities,omitempty"`
	Cursor                    map[string]any                 `json:"cursor,omitempty"`
}

type SourceRuntime struct {
	ID            int64
	OwnerScopeID  int64
	Plane         string
	SourceKind    string
	SourceKey     string
	Name          string
	Enabled       bool
	Config        map[string]any
	Credentials   map[string]string
	Cursor        map[string]any
	CredentialSet bool
}
