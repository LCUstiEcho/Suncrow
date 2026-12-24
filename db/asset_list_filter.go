package db

import (
	"fmt"
	"strings"
)

// AssetPriorityBands are the priority bands stored in asset_entry_scores.
func ValidAssetPriorityBand(band string) bool {
	switch band {
	case "critical", "high", "normal", "low", "insufficient_data":
		return true
	default:
		return false
	}
}

// AssetListFilter carries the orthogonal filters added on top of the
// historical external list branches (type / company / task / unassigned /
// quality / dsl). The zero value means "no extra filtering".
type AssetListFilter struct {
	PriorityBand string
	Scored       *bool
	Tag          string
	// Archived selects only archived (true) or only live (false / nil) external
	// assets. Archive state lives on asset_refs (0142).
	Archived  *bool
	Freshness string
	// RelationKind restricts to external assets that have at least one visible
	// cross-plane relation of the given kind. HasRelation selects items with
	// (true) or without (false) any visible relation.
	RelationKind string
	HasRelation  *bool
}

func (f AssetListFilter) Validate() error {
	if f.PriorityBand != "" && !ValidAssetPriorityBand(f.PriorityBand) {
		return fmt.Errorf("invalid_priority_band")
	}
	if _, err := ValidateAssetTagFilter(f.Tag); err != nil {
		return err
	}
	if _, err := ParseAssetFreshness(f.Freshness); err != nil {
		return err
	}
	if kind := strings.TrimSpace(f.RelationKind); kind != "" && !ValidAssetRelationKind(kind) {
		return fmt.Errorf("invalid_relation_kind")
	}
	return nil
}

func (f AssetListFilter) needsPriority() bool {
	return f.PriorityBand != "" || f.Scored != nil
}

func firstAssetListFilter(filters []AssetListFilter) AssetListFilter {
	if len(filters) > 0 {
		return filters[0]
	}
	return AssetListFilter{}
}

// assetPriorityLateralSQL selects the asset's best entry by effective score.
// Feedback and the inspection-only cap are applied in SQL, so list sorting,
// band filters, sidebar counts and company Top lists cannot drift apart.
var assetPriorityLateralSQL = ` LEFT JOIN LATERAL (
    SELECT es.score_id, es.priority_score, es.priority_band, es.score_status,
           COALESCE(es.score_basis,'') AS score_basis,
           es.evidence_updated_at, es.scored_at,
           ` + priorityEffectiveScoreSQL("es.priority_score", "COALESCE(es.score_basis,'')", "fb") + ` AS effective_score,
           ` + priorityEffectiveBandSQL("es.priority_score", "COALESCE(es.score_basis,'')", "fb") + ` AS effective_band
    FROM asset_entry_scores es
    JOIN asset_refs ar ON ar.id = es.asset_ref_id AND ar.plane = 'external'
    ` + priorityActiveFeedbackLateralSQL + `
    WHERE ar.local_id = assets.id
    ORDER BY (` + priorityEffectiveScoreSQL("es.priority_score", "COALESCE(es.score_basis,'')", "fb") + ` IS NULL) ASC,
             ` + priorityEffectiveScoreSQL("es.priority_score", "COALESCE(es.score_basis,'')", "fb") + ` DESC NULLS LAST,
             CASE WHEN es.score_basis='risk_backed' THEN 0 ELSE 1 END ASC,
             (CASE WHEN es.evidence_updated_at IS NULL OR es.evidence_updated_at < now() - interval '30 days' THEN 'stale' ELSE es.score_status END = 'stale') ASC,
             es.scored_at DESC, es.score_id DESC
    LIMIT 1
) pri ON TRUE`

// assetPriorityJoin returns the LATERAL fragment only when the query needs the
// `pri` alias (priority sort or a priority filter), so ordinary lists keep
// their original query plan.
func assetPriorityJoin(sort AssetSort, f AssetListFilter) string {
	if f.needsPriority() || sort.Field == AssetSortPriority {
		return assetPriorityLateralSQL
	}
	return ""
}

// appendWhere appends the filter predicates to a WHERE fragment (or to a
// query that ends with its WHERE clause) and records the bind values.
func (f AssetListFilter) appendWhere(where string, args *[]any) string {
	if f.PriorityBand != "" {
		*args = append(*args, f.PriorityBand)
		where += fmt.Sprintf(" AND pri.effective_band = $%d", len(*args))
	}
	if f.Scored != nil {
		if *f.Scored {
			where += " AND pri.score_id IS NOT NULL"
		} else {
			where += " AND pri.score_id IS NULL"
		}
	}
	if tag := strings.TrimSpace(f.Tag); tag != "" {
		*args = append(*args, tag)
		where += fmt.Sprintf(" AND assets.tags @> ARRAY[$%d]::text[]", len(*args))
	}
	if f.Archived != nil && *f.Archived {
		where += " AND " + assetArchivedPredicateSQL("assets")
	} else {
		where += " AND NOT " + assetArchivedPredicateSQL("assets")
	}
	if f.Freshness != "" {
		*args = append(*args, f.Freshness)
		where += fmt.Sprintf(" AND %s = $%d", assetFreshnessCaseSQL("assets.last_seen"), len(*args))
	}
	if strings.TrimSpace(f.RelationKind) != "" || f.HasRelation != nil {
		pred := f.externalRelationPredicateSQL(args)
		if f.HasRelation != nil && !*f.HasRelation {
			where += " AND NOT " + pred
		} else {
			where += " AND " + pred
		}
	}
	return where
}

// externalRelationPredicateSQL selects external assets whose mirrored ref has
// at least one visible relation (optionally of one kind). It reuses the shared
// relation visibility predicate so cross-scope or rejected relations never
// surface here.
func (f AssetListFilter) externalRelationPredicateSQL(args *[]any) string {
	kind := strings.TrimSpace(f.RelationKind)
	exists := assetRelationExistsForRefSQL("er.id", "er.owner_scope_id", kind, args)
	return fmt.Sprintf(
		"EXISTS (SELECT 1 FROM asset_refs er WHERE er.plane = 'external' AND er.local_id = assets.id AND %s)",
		exists)
}

// assetArchivedPredicateSQL matches external assets whose mirrored ref is
// archived (0142). Archive state is stored once on asset_refs so external and
// resource planes share it.
func assetArchivedPredicateSQL(alias string) string {
	return fmt.Sprintf(
		"EXISTS (SELECT 1 FROM asset_refs ar_arch WHERE ar_arch.plane = 'external' AND ar_arch.local_id = %s.id AND ar_arch.archived_at IS NOT NULL)",
		alias)
}
