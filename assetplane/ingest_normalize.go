package assetplane

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var allowedIngestKinds = map[string]map[string]bool{
	PlaneExternal: {
		"root_domain": true, "ip": true, "subdomain": true,
		"app": true, "service": true, "endpoint": true,
	},
	PlaneIntranet: {
		"host": true, "ad_domain": true, "identity": true,
		"service": true, "app": true, "endpoint": true,
	},
	PlaneCloud: {
		"aad_tenant": true, "identity_principal": true,
		"app_sp": true, "device": true,
	},
}

var allowedIdentifiers = map[string]map[string]bool{
	"external:root_domain": {"domain": true},
	"external:ip":          {"ip": true, "ip_addresses": true, "mac_addresses": true},
	"external:subdomain":   {"domain": true, "root_domain": true, "record_type": true, "record_value": true},
	"external:app":         {"app_name": true, "bundle_id": true},
	"external:service":     {"url": true, "ip": true, "domain": true, "port": true, "transport": true, "proto": true, "service_name": true},
	"external:endpoint":    {"url": true, "method": true, "ip": true, "domain": true},

	"intranet:host": {
		"fqdn": true, "hostname": true, "ip": true, "ip_addresses": true, "mac_addresses": true,
		"ad_object_guid": true, "ad_sid": true, "ad_domain": true, "domain_fqdn": true,
	},
	"intranet:ad_domain": {"fqdn": true, "domain_sid": true, "forest_root_domain": true},
	"intranet:identity": {
		"identity_source": true, "ad_domain": true, "domain_fqdn": true,
		"object_guid": true, "sid": true, "upn": true, "username": true,
		"host_ref_id": true, "ad_domain_ref_id": true,
	},
	"intranet:service":  {"host_ref_id": true, "port": true, "transport": true, "proto": true, "service_key": true},
	"intranet:app":      {"host_ref_id": true, "service_ref_id": true, "app_key": true, "url": true, "name": true},
	"intranet:endpoint": {"app_ref_id": true, "url": true, "path": true, "method": true, "endpoint_key": true},

	"cloud:aad_tenant":         {"tenant_id": true},
	"cloud:identity_principal": {"tenant_id": true, "object_id": true},
	"cloud:app_sp":             {"tenant_id": true, "app_id": true, "service_principal_id": true, "registration_object_id": true},
	"cloud:device":             {"tenant_id": true, "device_id": true},
}

var allowedFields = map[string]map[string]bool{
	"external:root_domain": {"icp": true},
	"external:ip":          {"bound_domains": true, "open_ports": true},
	"external:subdomain":   {"icp": true, "record_type": true, "record_value": true, "root_domain": true},
	"external:app":         {"app_name": true, "bundle_id": true, "category": true, "description": true, "app_icp": true, "company_id": true},
	"external:service": {
		"url": true, "service_name": true, "product": true, "version": true, "cpe": true,
		"technologies": true, "status_code": true, "content_length": true, "page_title": true,
		"favicon_mmh3": true, "favicon_url": true, "port": true, "ip": true, "domain": true,
		"proto": true,
	},
	"external:endpoint": {"url": true, "method": true, "params": true, "ip": true, "domain": true},

	"intranet:host": {
		"hostname": true, "fqdn": true, "ip_addresses": true, "mac_addresses": true,
		"operating_system": true, "join_state": true, "workgroup_name": true,
		"critical_roles": true, "roles": true, "extra": true, "network_scope_id": true,
	},
	"intranet:ad_domain": {
		"fqdn": true, "netbios": true, "domain_sid": true, "forest_root_domain": true,
		"is_trust": true, "trust_partner": true, "trust_direction": true,
		"trust_type": true, "trust_attributes": true, "extra": true,
	},
	"intranet:identity": {
		"identity_source": true, "username": true, "upn": true, "display_name": true,
		"subtype": true, "account_enabled": true, "is_admin": true, "roles": true,
		"group_names": true, "extra": true, "ad_domain": true, "domain_fqdn": true,
		"host_ref_id": true, "ad_domain_ref_id": true,
	},
	"intranet:service": {
		"service_name": true, "product": true, "version": true, "banner": true,
		"cpe": true, "protocol": true, "sub_type": true, "auth_method": true,
		"extra": true, "host_ref_id": true, "port": true, "transport": true,
	},
	"intranet:app": {
		"name": true, "url": true, "sub_type": true, "tech_stack": true,
		"category": true, "description": true, "technologies": true,
		"favicon_hash": true, "banner": true, "auth_method": true,
		"host_ref_id": true, "service_ref_id": true, "extra": true,
	},
	"intranet:endpoint": {
		"url": true, "path": true, "method": true, "params": true,
		"status_code": true, "content_type": true, "auth_method": true,
		"app_ref_id": true, "extra": true,
	},

	"cloud:aad_tenant": {"display_name": true, "verified_domains": true, "cloud_environment": true, "service_provider": true, "extra": true},
	"cloud:identity_principal": {
		"identity_kind": true, "origin": true, "upn": true, "display_name": true,
		"account_enabled": true, "on_prem_immutable_id": true, "on_prem_sid": true,
		"roles": true, "groups": true, "pim_state": true, "external_access": true, "extra": true,
	},
	"cloud:app_sp": {
		"display_name": true, "home_tenant_id": true, "app_sub_type": true, "publisher": true,
		"owners": true, "permissions_summary": true, "consent_state": true,
		"external_tenant_count": true, "credential_status": true,
		"credential_expires_at": true, "redirect_uris": true, "extra": true,
	},
	"cloud:device": {
		"display_name": true, "join_type": true, "management_state": true,
		"compliance_state": true, "owner_display": true, "hostname": true,
		"ip_addresses": true, "extra": true,
	},
}

// ClaimFieldAllowed reports whether a field can participate in the
// field-level provenance projection for a plane and kind. It covers both
// observed fields and stable identifiers stored by the ingest pipeline.
func ClaimFieldAllowed(plane, kind, field string) bool {
	key := plane + ":" + kind
	field = strings.TrimSpace(field)
	if field == "" || ClaimFieldSkipped(field) {
		return false
	}
	if allowedFields[key][field] || allowedIdentifiers[key][field] {
		return true
	}
	// Ingest normalizes several identifier aliases before storing field claims.
	switch field {
	case "object_guid":
		return allowedIdentifiers[key]["ad_object_guid"] || allowedIdentifiers[key]["object_guid"]
	case "sid":
		return allowedIdentifiers[key]["ad_sid"] || allowedIdentifiers[key]["sid"]
	default:
		return false
	}
}

// ClaimFieldSkipped reports fields that are transport or relationship
// plumbing rather than user-visible asset observations.
func ClaimFieldSkipped(field string) bool {
	switch field {
	case "", "extra", "network_scope_id", "host_ref_id", "service_ref_id", "app_ref_id", "ad_domain_ref_id",
		"company_id", "operating_system_missing", "status":
		return true
	default:
		return false
	}
}

// ValidKindsForPlane lists the ingest kinds supported by a resource plane.
func ValidKindsForPlane(plane string) []string {
	kinds := allowedIngestKinds[plane]
	out := make([]string, 0, len(kinds))
	for kind := range kinds {
		out = append(out, kind)
	}
	sort.Strings(out)
	return out
}

func SupportedKind(plane, kind string) bool {
	return allowedIngestKinds[plane][kind]
}

// NormalizeAndValidateItem validates one item against the plane/kind schema,
// normalizes identifiers/fields/evidence and reports whether it is insufficient
// evidence for a canonical object (candidate).
func NormalizeAndValidateItem(plane string, item *IngestItem) (ItemAssessment, error) {
	var out ItemAssessment
	if item == nil {
		return out, IngestErrorf("invalid_item", "item is required")
	}
	item.Kind = strings.ToLower(strings.TrimSpace(item.Kind))
	if !SupportedKind(plane, item.Kind) {
		return out, IngestErrorf("unsupported_kind", "kind %q is not supported in plane %q", item.Kind, plane)
	}
	if item.Action == "" {
		item.Action = "observe"
	}
	item.Action = strings.ToLower(strings.TrimSpace(item.Action))
	if item.Action != "observe" && item.Action != "delete" {
		return out, IngestErrorf("invalid_action", "action must be observe or delete")
	}
	if item.Confidence != nil && (*item.Confidence < 0 || *item.Confidence > 1) {
		return out, IngestErrorf("invalid_confidence", "confidence must be between 0 and 1")
	}
	if item.TargetRefID < 0 {
		return out, IngestErrorf("invalid_target", "target_ref_id must be positive")
	}
	key := plane + ":" + item.Kind
	if err := validateMapKeys(item.Identifiers, allowedIdentifiers[key], "identifier"); err != nil {
		return out, err
	}
	if err := validateMapKeys(item.Fields, allowedFields[key], "field"); err != nil {
		return out, err
	}
	if err := rejectSensitiveKeys(item.Identifiers, "identifiers"); err != nil {
		return out, err
	}
	if err := rejectSensitiveKeys(item.Fields, "fields"); err != nil {
		return out, err
	}
	if err := rejectSensitiveKeys(item.Evidence, "evidence"); err != nil {
		return out, err
	}

	normalizedIDs, err := normalizeIdentifiers(plane, item.Kind, item.Identifiers)
	if err != nil {
		return out, err
	}
	item.Identifiers = normalizedIDs
	normalizedFields, err := normalizeFields(plane, item.Kind, item.Fields)
	if err != nil {
		return out, err
	}
	item.Fields = normalizedFields
	evidence, warn := sanitizeEvidence(item.Evidence)
	item.Evidence = evidence
	out.Warnings = append(out.Warnings, warn...)

	// Promote identifier values into canonical fields for projection where the
	// object table stores the same business attribute.
	promoteIdentifiersToFields(plane, item)

	assessItem(plane, item, &out)
	return out, nil
}

func validateMapKeys(values map[string]any, allowed map[string]bool, label string) error {
	for k := range values {
		if !allowed[k] {
			return IngestErrorf("unknown_"+label, "unknown %s %q", label, k)
		}
	}
	return nil
}

func rejectSensitiveKeys(value any, path string) error {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if IsSensitiveKey(key) {
				return IngestErrorf("sensitive_field", "sensitive key %q is not accepted", path+"."+key)
			}
			if err := rejectSensitiveKeys(item, path+"."+key); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range v {
			if err := rejectSensitiveKeys(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func normalizeIdentifiers(plane, kind string, in map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(in))
	for key, raw := range in {
		switch key {
		case "ip":
			ip, err := NormalizeIP(anyString(raw))
			if err != nil {
				return nil, IngestErrorf("invalid_ip", "%v", err)
			}
			out[key] = ip
		case "ip_addresses":
			ips, err := NormalizeIPList(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_ip", "%v", err)
			}
			out[key] = ips
		case "mac_addresses":
			macs, err := NormalizeMACList(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_mac", "%v", err)
			}
			out[key] = macs
		case "domain", "fqdn", "hostname", "root_domain", "ad_domain", "domain_fqdn", "forest_root_domain":
			value, err := NormalizeDomain(anyString(raw))
			if err != nil {
				return nil, IngestErrorf("invalid_domain", "%s: %v", key, err)
			}
			out[key] = value
		case "url":
			value, _, err := NormalizeURL(anyString(raw))
			if err != nil {
				return nil, IngestErrorf("invalid_url", "%v", err)
			}
			out[key] = value
		case "ad_object_guid", "object_guid":
			value, err := NormalizeGUID(anyString(raw))
			if err != nil {
				return nil, IngestErrorf("invalid_guid", "%v", err)
			}
			out[key] = value
		case "ad_sid", "sid":
			value, err := NormalizeSID(anyString(raw))
			if err != nil {
				return nil, IngestErrorf("invalid_sid", "%v", err)
			}
			out[key] = value
		case "port":
			port, err := NormalizePort(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_port", "%v", err)
			}
			out[key] = port
		case "transport", "proto":
			out[key] = NormalizeTransport(anyString(raw))
		case "upn":
			value := strings.ToLower(strings.TrimSpace(anyString(raw)))
			if value != "" && (!strings.Contains(value, "@") || strings.ContainsAny(value, " \t\r\n")) {
				return nil, IngestErrorf("invalid_upn", "upn must look like user@domain")
			}
			out[key] = value
		case "tenant_id", "object_id", "app_id", "device_id", "service_principal_id", "registration_object_id":
			value := strings.TrimSpace(anyString(raw))
			if value == "" {
				continue
			}
			if looksGUID(value) {
				norm, err := NormalizeGUID(value)
				if err == nil {
					value = norm
				}
			}
			if len(value) > 256 {
				return nil, IngestErrorf("value_too_long", "%s exceeds 256 characters", key)
			}
			out[key] = value
		case "host_ref_id", "service_ref_id", "app_ref_id", "ad_domain_ref_id":
			ref, err := anyPositiveInt(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_ref", "%s must be a positive integer", key)
			}
			out[key] = ref
		case "method":
			method := strings.ToUpper(strings.TrimSpace(anyString(raw)))
			if method == "" || len(method) > 16 || strings.ContainsAny(method, " \t\r\n") {
				return nil, IngestErrorf("invalid_method", "method is invalid")
			}
			out[key] = method
		case "identity_source":
			value := strings.ToLower(strings.TrimSpace(anyString(raw)))
			if value != "" && value != "ad" && value != "local" {
				return nil, IngestErrorf("invalid_identity_source", "identity_source must be ad or local")
			}
			out[key] = value
		case "username":
			out[key] = strings.TrimSpace(anyString(raw))
		case "service_key", "app_key", "endpoint_key", "record_type", "service_name":
			value := strings.TrimSpace(anyString(raw))
			if len(value) > 512 {
				return nil, IngestErrorf("value_too_long", "%s exceeds 512 characters", key)
			}
			out[key] = value
		default:
			value, err := normalizeScalar(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_value", "%s: %v", key, err)
			}
			out[key] = value
		}
	}
	return out, nil
}

func normalizeFields(plane, kind string, in map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(in))
	for key, raw := range in {
		switch key {
		case "fqdn", "hostname", "domain", "root_domain", "ad_domain", "domain_fqdn", "forest_root_domain",
			"trust_partner", "home_tenant_id", "publisher", "consent_state", "owner_display":
			value := strings.ToLower(strings.TrimSpace(anyString(raw)))
			if value != "" && key != "publisher" && key != "owner_display" && key != "consent_state" {
				if _, err := NormalizeDomain(value); err != nil {
					return nil, IngestErrorf("invalid_domain", "%s: %v", key, err)
				}
			}
			out[key] = value
		case "ip_addresses":
			ips, err := NormalizeIPList(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_ip", "%v", err)
			}
			out[key] = ips
		case "mac_addresses":
			macs, err := NormalizeMACList(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_mac", "%v", err)
			}
			out[key] = macs
		case "url":
			value, _, err := NormalizeURL(anyString(raw))
			if err != nil {
				return nil, IngestErrorf("invalid_url", "%v", err)
			}
			out[key] = value
		case "favicon_url":
			value, _, err := NormalizeURL(anyString(raw))
			if err != nil {
				return nil, IngestErrorf("invalid_url", "favicon_url: %v", err)
			}
			out[key] = value
		case "method":
			method := strings.ToUpper(strings.TrimSpace(anyString(raw)))
			if method == "" {
				out[key] = ""
				continue
			}
			if len(method) > 16 || strings.ContainsAny(method, " \t\r\n") {
				return nil, IngestErrorf("invalid_method", "method is invalid")
			}
			out[key] = method
		case "join_state":
			value := strings.ToLower(strings.TrimSpace(anyString(raw)))
			switch value {
			case "", "ad_domain", "entra_hybrid", "entra_joined", "entra_registered", "workgroup", "standalone", "unknown":
			default:
				return nil, IngestErrorf("invalid_join_state", "unsupported join_state %q", value)
			}
			out[key] = value
		case "identity_kind":
			value := strings.ToLower(strings.TrimSpace(anyString(raw)))
			if value == "" {
				value = "user"
			}
			switch value {
			case "user", "group", "managed_identity":
			default:
				return nil, IngestErrorf("invalid_identity_kind", "identity_kind must be user, group or managed_identity")
			}
			out[key] = value
		case "origin":
			value := strings.ToLower(strings.TrimSpace(anyString(raw)))
			if value == "" {
				value = "cloud"
			}
			switch value {
			case "cloud", "ad_synced", "guest", "external":
			default:
				return nil, IngestErrorf("invalid_origin", "origin is invalid")
			}
			out[key] = value
		case "identity_source":
			value := strings.ToLower(strings.TrimSpace(anyString(raw)))
			if value != "" && value != "ad" && value != "local" {
				return nil, IngestErrorf("invalid_identity_source", "identity_source must be ad or local")
			}
			out[key] = value
		case "port":
			port, err := NormalizePort(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_port", "%v", err)
			}
			out[key] = port
		case "transport", "proto":
			out[key] = NormalizeTransport(anyString(raw))
		case "status_code":
			n, err := anyInt(raw)
			if err != nil || n < 100 || n > 599 {
				return nil, IngestErrorf("invalid_status_code", "status_code must be 100..599")
			}
			out[key] = n
		case "content_length", "external_tenant_count":
			n, err := anyInt(raw)
			if err != nil || n < 0 {
				return nil, IngestErrorf("invalid_number", "%s must be a non-negative integer", key)
			}
			out[key] = n
		case "account_enabled", "is_admin", "is_trust":
			value, ok := raw.(bool)
			if !ok {
				return nil, IngestErrorf("invalid_bool", "%s must be a boolean", key)
			}
			out[key] = value
		case "roles", "critical_roles", "group_names", "groups", "technologies", "tech_stack",
			"bound_domains", "open_ports", "record_value", "verified_domains", "owners",
			"redirect_uris", "cpe", "params", "permissions_summary":
			value, err := normalizeCollection(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_value", "%s: %v", key, err)
			}
			out[key] = value
		case "operating_system", "workgroup_name", "display_name", "username", "upn", "subtype",
			"service_name", "product", "version", "banner", "protocol", "name", "description",
			"category", "content_type", "auth_method", "sub_type", "pim_state", "external_access",
			"management_state", "compliance_state", "join_type", "credential_status",
			"netbios", "domain_sid", "trust_direction", "trust_type", "trust_attributes",
			"favicon_hash", "favicon_mmh3", "page_title", "icp", "app_name", "app_icp",
			"bundle_id", "ip", "service_name_hint":
			value := strings.TrimSpace(anyString(raw))
			if len(value) > MaxFieldStringLen {
				return nil, IngestErrorf("field_too_long", "%s exceeds %d characters", key, MaxFieldStringLen)
			}
			out[key] = RedactSecretPatterns(value, nil)
		case "extra":
			m, ok := raw.(map[string]any)
			if !ok {
				return nil, IngestErrorf("invalid_value", "extra must be an object")
			}
			if err := rejectSensitiveKeys(m, "fields.extra"); err != nil {
				return nil, err
			}
			clean, err := sanitizeMap(m, 0)
			if err != nil {
				return nil, err
			}
			out[key] = clean
		case "credential_expires_at":
			text := strings.TrimSpace(anyString(raw))
			if text == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339, text)
			if err != nil {
				return nil, IngestErrorf("invalid_time", "credential_expires_at must be RFC3339")
			}
			out[key] = t.UTC().Format(time.RFC3339)
		case "network_scope_id", "host_ref_id", "service_ref_id", "app_ref_id", "ad_domain_ref_id", "company_id":
			n, err := anyPositiveInt(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_ref", "%s must be a positive integer", key)
			}
			out[key] = n
		default:
			value, err := normalizeScalar(raw)
			if err != nil {
				return nil, IngestErrorf("invalid_value", "%s: %v", key, err)
			}
			if s, ok := value.(string); ok && len(s) > MaxFieldStringLen {
				return nil, IngestErrorf("field_too_long", "%s exceeds %d characters", key, MaxFieldStringLen)
			}
			out[key] = value
		}
	}
	return out, nil
}

func promoteIdentifiersToFields(plane string, item *IngestItem) {
	add := func(key string, value any) {
		if item.Fields == nil {
			item.Fields = map[string]any{}
		}
		if _, exists := item.Fields[key]; exists {
			return
		}
		switch v := value.(type) {
		case string:
			if strings.TrimSpace(v) == "" {
				return
			}
		case []string:
			if len(v) == 0 {
				return
			}
		}
		item.Fields[key] = value
	}
	id := item.Identifiers
	switch plane {
	case PlaneIntranet:
		if item.Kind == "host" {
			if value, ok := id["fqdn"]; ok {
				add("fqdn", value)
			}
			if value, ok := id["hostname"]; ok {
				add("hostname", value)
			}
			ips := make([]string, 0, 2)
			if value, ok := id["ip"].(string); ok && strings.TrimSpace(value) != "" {
				ips = append(ips, value)
			}
			if values, ok := id["ip_addresses"].([]string); ok {
				ips = append(ips, values...)
			}
			if len(ips) > 0 {
				add("ip_addresses", ips)
			}
			if value, ok := id["mac_addresses"]; ok {
				add("mac_addresses", value)
			}
		}
		if item.Kind == "identity" {
			if value, ok := id["identity_source"]; ok {
				add("identity_source", value)
			}
			if value, ok := id["username"]; ok {
				add("username", value)
			}
			if value, ok := id["upn"]; ok {
				add("upn", value)
			}
			if value, ok := id["host_ref_id"]; ok {
				add("host_ref_id", value)
			}
		}
		if item.Kind == "ad_domain" {
			if value, ok := id["fqdn"]; ok {
				add("fqdn", value)
			}
			if value, ok := id["domain_sid"]; ok {
				add("domain_sid", value)
			}
		}
	case PlaneCloud:
		if item.Kind == "aad_tenant" {
			if value, ok := id["tenant_id"]; ok {
				add("tenant_id", value)
			}
		}
		if item.Kind == "identity_principal" {
			if value, ok := id["object_id"]; ok {
				add("object_id", value)
			}
			if value, ok := id["tenant_id"]; ok {
				add("tenant_id", value)
			}
		}
	}
}

func assessItem(plane string, item *IngestItem, out *ItemAssessment) {
	id := item.Identifiers
	hasString := func(key string) bool {
		value, _ := id[key].(string)
		return strings.TrimSpace(value) != ""
	}
	hasList := func(key string) bool {
		switch v := id[key].(type) {
		case []string:
			return len(v) > 0
		case []any:
			return len(v) > 0
		}
		return false
	}
	setCandidate := func(reason string) {
		out.Candidate = true
		out.CandidateReason = reason
	}
	switch plane {
	case PlaneExternal:
		switch item.Kind {
		case "root_domain", "subdomain":
			if !hasString("domain") {
				setCandidate("missing_domain")
			}
		case "ip":
			if !hasString("ip") && !hasList("ip_addresses") {
				setCandidate("missing_ip")
			}
		case "app":
			if !hasString("app_name") && !hasString("bundle_id") {
				setCandidate("missing_app_identity")
			}
		case "service":
			urlValue, _ := id["url"].(string)
			port, _ := id["port"].(int)
			if urlValue == "" && (port <= 0 || !hasString("service_name")) {
				setCandidate("missing_service_identity")
			}
			if urlValue == "" && !hasString("domain") && !hasString("ip") {
				setCandidate("missing_location")
			}
		case "endpoint":
			if !hasString("url") || !hasString("method") {
				setCandidate("missing_endpoint_identity")
			}
		}
	case PlaneIntranet:
		switch item.Kind {
		case "host":
			stable := hasString("ad_object_guid") || hasString("ad_sid")
			located := hasString("ip") || hasList("ip_addresses")
			named := hasString("fqdn") || hasString("hostname")
			if !stable && !located {
				if !named {
					setCandidate("missing_host_identity")
				} else {
					setCandidate("missing_host_location")
				}
			}
		case "ad_domain":
			if !hasString("fqdn") && !hasString("domain_sid") {
				setCandidate("missing_domain_identity")
			}
		case "identity":
			source, _ := id["identity_source"].(string)
			if source == "" {
				source, _ = item.Fields["identity_source"].(string)
			}
			if source == "local" {
				_, hasHostID := id["host_ref_id"]
				if item.TargetRefID <= 0 && !hasHostID {
					setCandidate("missing_host")
				}
				if !hasString("sid") && !hasString("username") {
					setCandidate("missing_identity_identifier")
				}
			} else {
				domain := hasString("ad_domain") || hasString("domain_fqdn")
				if _, ok := item.Fields["ad_domain"].(string); ok {
					domain = true
				}
				if !domain {
					setCandidate("missing_ad_domain")
				}
				if !hasString("object_guid") && !hasString("sid") && !hasString("upn") && !hasString("username") {
					setCandidate("missing_identity_identifier")
				}
			}
		case "service":
			port, _ := id["port"].(int)
			if port <= 0 {
				if p, ok := item.Fields["port"].(int); ok {
					port = p
				}
			}
			if port <= 0 {
				setCandidate("missing_port")
			}
			_, hasHost := id["host_ref_id"]
			if item.TargetRefID <= 0 && !hasHost {
				setCandidate("missing_host")
			}
		case "app":
			_, hasHost := id["host_ref_id"]
			if item.TargetRefID <= 0 && !hasHost && !hasString("app_key") && !hasString("url") {
				setCandidate("missing_app_identity")
			}
		case "endpoint":
			_, hasApp := id["app_ref_id"]
			if item.TargetRefID <= 0 && !hasApp {
				setCandidate("missing_app")
			}
			if (!hasString("url") && !hasString("path")) || !hasString("method") {
				setCandidate("missing_endpoint_identity")
			}
		}
	case PlaneCloud:
		needTenant := item.Kind != "aad_tenant"
		if needTenant && !hasString("tenant_id") {
			setCandidate("missing_tenant_id")
		}
		switch item.Kind {
		case "aad_tenant":
			if !hasString("tenant_id") {
				setCandidate("missing_tenant_id")
			}
		case "identity_principal":
			if !hasString("object_id") {
				setCandidate("missing_object_id")
			}
		case "app_sp":
			if !hasString("app_id") {
				setCandidate("missing_app_id")
			}
		case "device":
			if !hasString("device_id") {
				setCandidate("missing_device_id")
			}
		}
	}
}

func sanitizeEvidence(in map[string]any) (map[string]any, []string) {
	if len(in) == 0 {
		return map[string]any{}, nil
	}
	var warnings []string
	out, truncated := sanitizeMapLimited(in, 0)
	if truncated {
		warnings = append(warnings, "evidence_truncated")
	}
	raw, _ := json.Marshal(out)
	if len(raw) > MaxEvidenceTotalLen {
		out = map[string]any{"truncated": true}
		warnings = append(warnings, "evidence_truncated")
	}
	return out, warnings
}

func sanitizeMap(in map[string]any, depth int) (map[string]any, error) {
	if depth > 8 {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		if IsSensitiveKey(key) {
			return nil, IngestErrorf("sensitive_field", "sensitive key %q is not accepted", key)
		}
		clean, err := sanitizeValue(value, depth+1)
		if err != nil {
			return nil, err
		}
		out[key] = clean
	}
	return out, nil
}

func sanitizeValue(value any, depth int) (any, error) {
	if depth > 8 {
		return nil, nil
	}
	switch v := value.(type) {
	case map[string]any:
		return sanitizeMap(v, depth)
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			clean, err := sanitizeValue(item, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, clean)
		}
		return out, nil
	case []string:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, truncateEvidenceString(RedactSecretPatterns(item, nil)))
		}
		return out, nil
	case string:
		return truncateEvidenceString(RedactSecretPatterns(v, nil)), nil
	default:
		return v, nil
	}
}

func sanitizeMapLimited(in map[string]any, depth int) (map[string]any, bool) {
	out := make(map[string]any, len(in))
	truncated := false
	for key, raw := range in {
		if IsSensitiveKey(key) {
			truncated = true
			continue
		}
		if depth > 6 {
			truncated = true
			continue
		}
		switch v := raw.(type) {
		case map[string]any:
			m, t := sanitizeMapLimited(v, depth+1)
			truncated = truncated || t
			out[key] = m
		case []any:
			arr := make([]any, 0, len(v))
			for _, item := range v {
				switch iv := item.(type) {
				case map[string]any:
					m, t := sanitizeMapLimited(iv, depth+1)
					truncated = truncated || t
					arr = append(arr, m)
				case string:
					redacted := RedactSecretPatterns(iv, nil)
					s := truncateEvidenceString(redacted)
					if len(redacted) > MaxEvidenceValueLen {
						truncated = true
					}
					arr = append(arr, s)
				default:
					arr = append(arr, iv)
				}
			}
			out[key] = arr
		case string:
			redacted := RedactSecretPatterns(v, nil)
			s := truncateEvidenceString(redacted)
			if len(redacted) > MaxEvidenceValueLen {
				truncated = true
			}
			out[key] = s
		default:
			out[key] = v
		}
	}
	return out, truncated
}

func truncateEvidenceString(value string) string {
	if len(value) <= MaxEvidenceValueLen {
		return value
	}
	return value[:MaxEvidenceValueLen]
}

func anyString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	default:
		return ""
	}
}

func anyPositiveInt(value any) (int64, error) {
	switch v := value.(type) {
	case int:
		if v > 0 {
			return int64(v), nil
		}
	case int64:
		if v > 0 {
			return v, nil
		}
	case float64:
		if v > 0 && v == float64(int64(v)) {
			return int64(v), nil
		}
	case json.Number:
		n, err := v.Int64()
		if err == nil && n > 0 {
			return n, nil
		}
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil && n > 0 {
			return n, nil
		}
	}
	return 0, errors.New("not a positive integer")
}

func anyInt(value any) (int, error) {
	switch v := value.(type) {
	case int:
		return v, nil
	case int64:
		return int(v), nil
	case float64:
		if v == float64(int(v)) {
			return int(v), nil
		}
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return int(n), nil
		}
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err == nil {
			return n, nil
		}
	}
	return 0, errors.New("not an integer")
}

func normalizeScalar(raw any) (any, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case string, bool, float64, int, int64, json.Number:
		return v, nil
	case []any, []string, map[string]any:
		return v, nil
	default:
		return fmt.Sprint(v), nil
	}
}

func normalizeCollection(raw any) (any, error) {
	switch v := raw.(type) {
	case []string:
		return v, nil
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, RedactValue(item))
		}
		return out, nil
	case map[string]any:
		return sanitizeMap(v, 0)
	default:
		return nil, fmt.Errorf("collection must be an array or object")
	}
}

// NormalizeIP canonicalizes one IP address.
func NormalizeIP(raw string) (string, error) {
	text := strings.Trim(strings.TrimSpace(raw), "[]")
	ip := net.ParseIP(text)
	if ip == nil {
		return "", fmt.Errorf("%q is not a valid IP address", raw)
	}
	return ip.String(), nil
}

// NormalizeIPList accepts a string or array of IP strings.
func NormalizeIPList(raw any) ([]string, error) {
	values, err := toStringSlice(raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		ip, err := NormalizeIP(value)
		if err != nil {
			return nil, err
		}
		if !seen[ip] {
			seen[ip] = true
			out = append(out, ip)
		}
	}
	sort.Strings(out)
	return out, nil
}

// NormalizeMAC canonicalizes a MAC address to upper-case colon notation.
func NormalizeMAC(raw string) (string, error) {
	text := strings.ToUpper(strings.TrimSpace(raw))
	text = strings.NewReplacer("-", ":", ".", ":", " ", ":").Replace(text)
	parts := strings.Split(text, ":")
	if len(parts) == 3 && len(parts[0]) == 4 && len(parts[1]) == 4 && len(parts[2]) == 4 {
		text = parts[0] + parts[1] + parts[2]
		parts = nil
	}
	if parts == nil {
		if len(text) != 12 {
			return "", fmt.Errorf("%q is not a valid MAC address", raw)
		}
		for i := 0; i < 12; i += 2 {
			parts = append(parts, text[i:i+2])
		}
	}
	if len(parts) != 6 {
		return "", fmt.Errorf("%q is not a valid MAC address", raw)
	}
	for i, part := range parts {
		if len(part) != 2 {
			return "", fmt.Errorf("%q is not a valid MAC address", raw)
		}
		if _, err := strconv.ParseUint(part, 16, 8); err != nil {
			return "", fmt.Errorf("%q is not a valid MAC address", raw)
		}
		parts[i] = strings.ToUpper(part)
	}
	return strings.Join(parts, ":"), nil
}

func NormalizeMACList(raw any) ([]string, error) {
	values, err := toStringSlice(raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		mac, err := NormalizeMAC(value)
		if err != nil {
			return nil, err
		}
		if !seen[mac] {
			seen[mac] = true
			out = append(out, mac)
		}
	}
	sort.Strings(out)
	return out, nil
}

func toStringSlice(raw any) ([]string, error) {
	switch v := raw.(type) {
	case string:
		value := strings.TrimSpace(v)
		if value == "" {
			return nil, nil
		}
		return []string{value}, nil
	case []string:
		return v, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			text, ok := item.(string)
			if !ok {
				text = anyString(item)
			}
			if strings.TrimSpace(text) != "" {
				out = append(out, strings.TrimSpace(text))
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected a string or array of strings")
	}
}

// NormalizeDomain lower-cases and validates a DNS name.
func NormalizeDomain(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(raw, ".")))
	if value == "" {
		return "", nil
	}
	if len(value) > 253 || strings.ContainsAny(value, " \t\r\n/@:\\") {
		return "", fmt.Errorf("%q is not a valid domain", raw)
	}
	if strings.HasPrefix(value, ".") || strings.Contains(value, "..") {
		return "", fmt.Errorf("%q is not a valid domain", raw)
	}
	for _, label := range strings.Split(value, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", fmt.Errorf("%q is not a valid domain", raw)
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				continue
			}
			return "", fmt.Errorf("%q is not a valid domain", raw)
		}
	}
	return value, nil
}

// NormalizeURL parses an http(s) URL, strips userinfo and sensitive query
// parameters, and returns the canonical URL plus its origin.
func NormalizeURL(raw string) (string, string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", "", nil
	}
	u, err := url.Parse(text)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", fmt.Errorf("invalid http(s) URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", "", fmt.Errorf("invalid URL host")
	}
	port := u.Port()
	if port == "" || (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	authority := host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		authority = "[" + host + "]"
	}
	if port != "" {
		authority = net.JoinHostPort(host, port)
	}
	u.Host = authority
	u.User = nil
	u.Fragment = ""
	u.RawFragment = ""
	query := u.Query()
	for key := range query {
		if IsSensitiveKey(key) || isSensitiveQueryKey(key) {
			query.Del(key)
		}
	}
	u.RawQuery = query.Encode()
	origin := u.Scheme + "://" + u.Host
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), origin, nil
}

func isSensitiveQueryKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, marker := range []string{"signature", "sig", "auth", "session", "sso", "access_key", "secret", "passwd", "pwd"} {
		if lower == marker || strings.HasPrefix(lower, marker+"_") || strings.HasSuffix(lower, "_"+marker) {
			return true
		}
	}
	return false
}

// NormalizeGUID accepts 32-hex or hyphenated GUIDs and returns canonical
// lowercase hyphenated form.
func NormalizeGUID(raw string) (string, error) {
	text := strings.ToLower(strings.Trim(strings.TrimSpace(raw), "{}"))
	hexOnly := strings.ReplaceAll(text, "-", "")
	if len(hexOnly) != 32 {
		return "", fmt.Errorf("%q is not a valid GUID", raw)
	}
	if _, err := hex.DecodeString(hexOnly); err != nil {
		return "", fmt.Errorf("%q is not a valid GUID", raw)
	}
	return hexOnly[0:8] + "-" + hexOnly[8:12] + "-" + hexOnly[12:16] + "-" + hexOnly[16:20] + "-" + hexOnly[20:32], nil
}

func looksGUID(raw string) bool {
	hexOnly := strings.ReplaceAll(strings.Trim(strings.TrimSpace(raw), "{}"), "-", "")
	if len(hexOnly) != 32 {
		return false
	}
	_, err := hex.DecodeString(hexOnly)
	return err == nil
}

// NormalizeSID validates and canonicalizes a Windows security identifier.
func NormalizeSID(raw string) (string, error) {
	text := strings.ToUpper(strings.TrimSpace(raw))
	if text == "" {
		return "", nil
	}
	if !strings.HasPrefix(text, "S-") || len(text) > 256 {
		return "", fmt.Errorf("%q is not a valid SID", raw)
	}
	parts := strings.Split(text, "-")
	if len(parts) < 4 {
		return "", fmt.Errorf("%q is not a valid SID", raw)
	}
	for _, part := range parts[1:] {
		if _, err := strconv.ParseUint(part, 10, 64); err != nil {
			return "", fmt.Errorf("%q is not a valid SID", raw)
		}
	}
	return text, nil
}

func NormalizePort(raw any) (int, error) {
	port, err := anyInt(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("port must be between 1 and 65535")
	}
	return port, nil
}

func NormalizeTransport(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tcp", "http":
		return "tcp"
	case "udp":
		return "udp"
	case "":
		return "tcp"
	default:
		return "other"
	}
}

// CanonicalJSON serializes a value with sorted object keys and stable numbers.
func CanonicalJSON(value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	return json.Marshal(generic)
}

// HashJSON returns the SHA-256 hex digest of the canonical JSON encoding.
func HashJSON(value any) (string, error) {
	raw, err := CanonicalJSON(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// PayloadHash covers the complete normalized request envelope and all items.
func PayloadHash(plane string, companyID, networkScopeID int64, mode string, snapshot *SnapshotRef, onError string, items []IngestItem, relations []IngestRelation, ctx IngestContext) (string, error) {
	payload := map[string]any{
		"plane": plane, "company_id": companyID, "network_scope_id": networkScopeID,
		"mode": mode, "snapshot": snapshot, "on_error": onError,
		"items": items, "relations": relations,
		"source_kind": ctx.SourceKind, "source_id": ctx.SourceID,
		"actor_kind": ctx.ActorKind, "actor_id": ctx.ActorID,
		"task_id": ctx.TaskID, "job_id": ctx.JobID, "run_id": ctx.RunID,
		"method": ctx.Method, "job_network_scope_id": ctx.JobNetworkScopeID,
		"legacy_provenance": ctx.LegacyProvenance,
	}
	return HashJSON(payload)
}

// ItemHash covers the canonical normalized item without its transient client ID.
func ItemHash(plane string, item IngestItem) (string, error) {
	copy := item
	copy.ClientID = ""
	return HashJSON(map[string]any{"plane": plane, "item": copy})
}

// NormalizeBatch applies defaults and validates batch-level constraints.
func NormalizeBatch(batch *IngestBatch) error {
	if batch == nil {
		return IngestErrorf("invalid_batch", "batch is required")
	}
	batch.Plane = strings.ToLower(strings.TrimSpace(batch.Plane))
	if !ValidPlane(batch.Plane) {
		return IngestErrorf("invalid_plane", "plane must be external, intranet or cloud")
	}
	if batch.Mode == "" {
		batch.Mode = ModeObservation
	}
	if len(strings.TrimSpace(batch.IdempotencyKey)) > 256 {
		return IngestErrorf("idempotency_key_too_long", "idempotency_key exceeds 256 characters")
	}
	batch.IdempotencyKey = strings.TrimSpace(batch.IdempotencyKey)
	batch.Mode = strings.ToLower(strings.TrimSpace(batch.Mode))
	if !ValidMode(batch.Mode) {
		return IngestErrorf("invalid_mode", "mode must be observation, delta or full_snapshot")
	}
	if batch.Plane == PlaneExternal && batch.Mode != ModeObservation {
		return IngestErrorf("unsupported_mode", "external compatibility assets only accept observation mode")
	}
	if batch.OnError == "" {
		if batch.Mode == ModeObservation {
			batch.OnError = OnErrorContinue
		} else {
			batch.OnError = OnErrorAbort
		}
	}
	batch.OnError = strings.ToLower(strings.TrimSpace(batch.OnError))
	if !ValidOnError(batch.OnError) {
		return IngestErrorf("invalid_on_error", "on_error must be continue or abort")
	}
	if batch.Mode == ModeFullSnapshot {
		if batch.OnError != OnErrorAbort {
			return IngestErrorf("snapshot_requires_abort", "full_snapshot requires on_error=abort")
		}
		if batch.Snapshot == nil {
			return IngestErrorf("snapshot_required", "full_snapshot requires snapshot metadata")
		}
		snap := batch.Snapshot
		snap.Key = strings.TrimSpace(snap.Key)
		if snap.Key == "" {
			return IngestErrorf("snapshot_key_required", "snapshot.key is required")
		}
		if len(snap.Key) > 256 {
			return IngestErrorf("snapshot_key_too_long", "snapshot.key exceeds 256 characters")
		}
		if snap.ChunkCount <= 0 || snap.ChunkCount > MaxBatchItems {
			return IngestErrorf("invalid_chunk_count", "snapshot.chunk_count is out of range")
		}
		if snap.ChunkIndex < 0 || snap.ChunkIndex >= snap.ChunkCount {
			return IngestErrorf("invalid_chunk_index", "snapshot.chunk_index is out of range")
		}
		if snap.Final && snap.ChunkIndex != snap.ChunkCount-1 {
			return IngestErrorf("invalid_final_chunk", "snapshot.final is only allowed on the last chunk")
		}
		seen := map[string]bool{}
		kinds := make([]string, 0, len(snap.StaleKinds))
		for _, kind := range snap.StaleKinds {
			kind = strings.ToLower(strings.TrimSpace(kind))
			if kind == "" {
				continue
			}
			if !SupportedKind(batch.Plane, kind) {
				return IngestErrorf("invalid_stale_kind", "stale kind %q is not supported in plane %q", kind, batch.Plane)
			}
			if !seen[kind] {
				seen[kind] = true
				kinds = append(kinds, kind)
			}
		}
		sort.Strings(kinds)
		snap.StaleKinds = kinds
	} else if batch.Snapshot != nil {
		return IngestErrorf("snapshot_requires_full_mode", "snapshot metadata is only valid in full_snapshot mode")
	}
	if batch.CompanyID < 0 {
		return IngestErrorf("invalid_company", "company_id must be positive")
	}
	if batch.NetworkScopeID < 0 {
		return IngestErrorf("invalid_network_scope", "network_scope_id must be positive")
	}
	if batch.NetworkScopeID > 0 && batch.Plane != PlaneIntranet {
		return IngestErrorf("invalid_network_scope", "network_scope_id is only valid in the intranet plane")
	}
	if len(batch.Items) > MaxBatchItems {
		return IngestErrorf("batch_too_large", "batch accepts at most %d items", MaxBatchItems)
	}
	if len(batch.Relations) > MaxBatchRelations {
		return IngestErrorf("too_many_relations", "batch accepts at most %d relations", MaxBatchRelations)
	}
	seenClientID := map[string]bool{}
	for i := range batch.Items {
		item := &batch.Items[i]
		item.ClientID = strings.TrimSpace(item.ClientID)
		if len(item.ClientID) > 128 {
			return IngestErrorf("client_id_too_long", "client_id exceeds 128 characters")
		}
		if item.ClientID != "" {
			if seenClientID[item.ClientID] {
				return IngestErrorf("duplicate_client_id", "duplicate client_id %q", item.ClientID)
			}
			seenClientID[item.ClientID] = true
		}
	}
	for i := range batch.Relations {
		rel := &batch.Relations[i]
		if strings.TrimSpace(rel.Kind) == "" {
			return IngestErrorf("invalid_relation", "relation kind is required")
		}
		if rel.FromClientID == "" && rel.FromRefID <= 0 {
			return IngestErrorf("invalid_relation", "relation requires from_client_id or from_ref_id")
		}
		if rel.ToClientID == "" && rel.ToRefID <= 0 {
			return IngestErrorf("invalid_relation", "relation requires to_client_id or to_ref_id")
		}
		if rel.ToClientID != "" && rel.ToRefID > 0 {
			return IngestErrorf("invalid_relation", "relation cannot set both to_client_id and to_ref_id")
		}
		if rel.FromClientID != "" && rel.FromRefID > 0 {
			return IngestErrorf("invalid_relation", "relation cannot set both from_client_id and from_ref_id")
		}
		if rel.FromClientID != "" && !seenClientID[rel.FromClientID] {
			return IngestErrorf("invalid_relation", "unknown from_client_id %q", rel.FromClientID)
		}
		if rel.ToClientID != "" && !seenClientID[rel.ToClientID] {
			return IngestErrorf("invalid_relation", "unknown to_client_id %q", rel.ToClientID)
		}
		if err := rejectSensitiveKeys(rel.Evidence, "relation.evidence"); err != nil {
			return err
		}
		clean, _ := sanitizeEvidence(rel.Evidence)
		rel.Evidence = clean
		rel.Kind = strings.TrimSpace(rel.Kind)
		switch strings.ToLower(strings.TrimSpace(rel.Direction)) {
		case "undirected":
			rel.Direction = "undirected"
		default:
			rel.Direction = "directed"
		}
		switch strings.ToLower(strings.TrimSpace(rel.State)) {
		case "inferred":
			rel.State = RelationStateInferred
		case "candidate":
			rel.State = RelationStateCandidate
		default:
			rel.State = RelationStateObserved
		}
		if rel.Confidence != nil && (*rel.Confidence < 0 || *rel.Confidence > 1) {
			return IngestErrorf("invalid_confidence", "relation confidence must be between 0 and 1")
		}
	}
	return nil
}
