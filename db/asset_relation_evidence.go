package db

import (
	"encoding/json"
	"fmt"
	"strings"
)

// assetRelationKindWhitelist is the fixed list of relation_kind values the
// product writes today. Filters reject anything else instead of trusting
// caller input.
var assetRelationKindWhitelist = map[string]bool{
	"acl_grant":             true,
	"candidate_synced_from": true,
	"contains":              true,
	"contains_endpoint":     true,
	"contains_host":         true,
	"contains_identity":     true,
	"corresponds_to":        true,
	"domain_config":         true,
	"exposes_service":       true,
	"federates_with":        true,
	"has_domain_controller": true,
	"has_local_identity":    true,
	"hosts_app":             true,
	"member_of":             true,
	"serves_app":            true,
	"synced_from":           true,
	"trusts":                true,
}

// ValidAssetRelationKind reports whether kind may be used as a filter value.
func ValidAssetRelationKind(kind string) bool {
	return assetRelationKindWhitelist[strings.TrimSpace(kind)]
}

// assetRelationEvidenceWhitelist lists the evidence keys the ingest and sync
// pipelines actually write. Anything else in the JSONB payload is dropped
// before it reaches API clients.
var assetRelationEvidenceWhitelist = map[string]bool{
	"access_mask":         true,
	"access_type":         true,
	"attributes":          true,
	"authentication_type": true,
	"config_kind":         true,
	"direction":           true,
	"display_name":        true,
	"domain":              true,
	"domain_fqdn":         true,
	"enabled":             true,
	"federated":           true,
	"group_dn":            true,
	"group_id":            true,
	"host_fqdn":           true,
	"host_key":            true,
	"identifier":          true,
	"inherited":           true,
	"join_type":           true,
	"kind":                true,
	"method":              true,
	"on_prem_sid":         true,
	"on_premises_sync":    true,
	"port":                true,
	"rights":              true,
	"source":              true,
	"subtype":             true,
	"tenant_id":           true,
	"transport":           true,
	"type":                true,
	"upn":                 true,
	"url":                 true,
}

const assetRelationEvidenceMaxRunes = 200

func clipAssetRelationEvidenceText(value string) string {
	runes := []rune(value)
	if len(runes) <= assetRelationEvidenceMaxRunes {
		return value
	}
	return string(runes[:assetRelationEvidenceMaxRunes]) + "…"
}

// sanitizeAssetRelationEvidence keeps only whitelisted evidence keys and
// clips every value to a bounded size. Nested payloads are rendered as a
// clipped text form instead of being returned verbatim.
func sanitizeAssetRelationEvidence(raw []byte) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	out := make(map[string]any)
	for key, value := range payload {
		if !assetRelationEvidenceWhitelist[key] {
			continue
		}
		switch typed := value.(type) {
		case nil:
			continue
		case bool, float64:
			out[key] = typed
		case string:
			out[key] = clipAssetRelationEvidenceText(typed)
		case []any:
			parts := make([]string, 0, len(typed))
			for _, item := range typed {
				parts = append(parts, fmt.Sprint(item))
			}
			out[key] = clipAssetRelationEvidenceText(strings.Join(parts, ", "))
		default:
			encoded, err := json.Marshal(typed)
			if err != nil {
				continue
			}
			out[key] = clipAssetRelationEvidenceText(string(encoded))
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
