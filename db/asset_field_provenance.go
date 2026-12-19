package db

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

type AssetFieldProvenanceClaim struct {
	Value      any       `json:"value"`
	SourceKind string    `json:"source_kind"`
	SourceID   string    `json:"source_id,omitempty"`
	Method     string    `json:"method,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
	Confidence float64   `json:"confidence"`
	Policy     string    `json:"policy"`
	Priority   int       `json:"priority"`
	Reason     string    `json:"reason,omitempty"`
}

type AssetFieldProvenanceField struct {
	Field    string                      `json:"field"`
	Policy   string                      `json:"policy"`
	Current  AssetFieldProvenanceClaim   `json:"current"`
	Members  []AssetFieldProvenanceClaim `json:"members,omitempty"`
	Rejected []AssetFieldProvenanceClaim `json:"rejected,omitempty"`
}

type AssetFieldProvenanceMissing struct {
	Field  string `json:"field"`
	Reason string `json:"reason,omitempty"`
}

type AssetFieldProvenance struct {
	Fields  []AssetFieldProvenanceField   `json:"fields"`
	Missing []AssetFieldProvenanceMissing `json:"missing"`
}

func provenanceClaim(row fieldClaimRow, projected any) AssetFieldProvenanceClaim {
	return AssetFieldProvenanceClaim{
		Value:      projected,
		SourceKind: row.SourceKind,
		SourceID:   row.SourceID,
		Method:     row.Method,
		ObservedAt: row.ObservedAt,
		Confidence: row.Confidence,
		Policy:     row.Policy,
		Priority:   row.Priority,
	}
}

func provenanceLoseReason(winner, loser fieldClaimRow) string {
	if winner.Priority != loser.Priority {
		return "lower_priority"
	}
	if winner.Confidence != loser.Confidence {
		return "lower_confidence"
	}
	if !winner.ObservedAt.Equal(loser.ObservedAt) {
		return "older_observed_at"
	}
	return "tie_break_source"
}

func provenancePolicy(rows []fieldClaimRow) string {
	hasSnapshot := false
	hasUnion := false
	for _, row := range rows {
		switch row.Policy {
		case assetplane.PolicySnapshotSet:
			hasSnapshot = true
		case assetplane.PolicySetUnion:
			hasUnion = true
		}
	}
	if hasSnapshot {
		return assetplane.PolicySnapshotSet
	}
	if hasUnion {
		return assetplane.PolicySetUnion
	}
	return rows[0].Policy
}

func sameProvenanceSource(left, right fieldClaimRow) bool {
	return left.SourceKind == right.SourceKind && left.SourceID == right.SourceID
}

// FieldProvenance returns the current projection and superseded claims for a
// visible intranet/cloud asset. The projection deliberately delegates to the
// same comparator and fold functions used by ingest.
func (s *AssetPlaneStore) FieldProvenance(plane string, owner AssetOwnerScope, refID int64) (*AssetFieldProvenance, error) {
	detail, err := s.Detail(plane, owner, refID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
		SELECT field_key, value, field_policy, priority, confidence, source_kind, source_id, method, observed_at
		FROM asset_field_claims
		WHERE asset_ref_id=$1 AND owner_scope_id=$2
		ORDER BY field_key ASC, priority DESC, confidence DESC, observed_at DESC, source_kind ASC, source_id ASC`,
		refID, detail.OwnerScope.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grouped := make(map[string][]fieldClaimRow)
	for rows.Next() {
		var fieldKey string
		var raw []byte
		var row fieldClaimRow
		if err := rows.Scan(&fieldKey, &raw, &row.Policy, &row.Priority, &row.Confidence,
			&row.SourceKind, &row.SourceID, &row.Method, &row.ObservedAt); err != nil {
			return nil, err
		}
		if !assetplane.ClaimFieldAllowed(plane, detail.Item.Kind, fieldKey) {
			continue
		}
		if err := json.Unmarshal(raw, &row.Value); err != nil {
			continue
		}
		grouped[fieldKey] = append(grouped[fieldKey], row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	fieldNames := make([]string, 0, len(grouped))
	for field := range grouped {
		fieldNames = append(fieldNames, field)
	}
	sort.Strings(fieldNames)
	fields := make([]AssetFieldProvenanceField, 0, len(fieldNames))
	for _, field := range fieldNames {
		claimRows := grouped[field]
		sortFieldClaimRows(claimRows)
		policy := provenancePolicy(claimRows)
		projected, winner, ok := projectFieldClaims(policy, claimRows)
		if !ok {
			continue
		}
		entry := AssetFieldProvenanceField{
			Field:   field,
			Policy:  policy,
			Current: provenanceClaim(winner, projected),
		}
		switch policy {
		case assetplane.PolicySetUnion:
			entry.Members = make([]AssetFieldProvenanceClaim, 0, len(claimRows))
			for _, row := range claimRows {
				entry.Members = append(entry.Members, provenanceClaim(row, row.Value))
			}
		case assetplane.PolicySnapshotSet:
			entry.Members = make([]AssetFieldProvenanceClaim, 0, len(claimRows))
			for _, row := range claimRows {
				if row.Policy == assetplane.PolicySnapshotSet && !sameProvenanceSource(row, winner) {
					rejected := provenanceClaim(row, row.Value)
					rejected.Reason = provenanceLoseReason(winner, row)
					entry.Rejected = append(entry.Rejected, rejected)
					continue
				}
				entry.Members = append(entry.Members, provenanceClaim(row, row.Value))
			}
		default:
			for _, row := range claimRows[1:] {
				rejected := provenanceClaim(row, row.Value)
				rejected.Reason = provenanceLoseReason(winner, row)
				entry.Rejected = append(entry.Rejected, rejected)
			}
		}
		fields = append(fields, entry)
	}

	missing := make([]AssetFieldProvenanceMissing, 0, len(detail.Item.MissingFields))
	for _, field := range detail.Item.MissingFields {
		missing = append(missing, AssetFieldProvenanceMissing{Field: field})
	}
	return &AssetFieldProvenance{Fields: fields, Missing: missing}, nil
}
