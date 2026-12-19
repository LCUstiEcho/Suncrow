package db

import "fmt"

// assetRelationReviewVisibleSQL is the review predicate shared by every
// asset_relations reader. Rejected relations are hidden unless the caller
// explicitly asks for them.
func assetRelationReviewVisibleSQL(relationAlias string, includeRejected bool) string {
	if includeRejected {
		return "TRUE"
	}
	return fmt.Sprintf("%s.review_state <> 'rejected'", relationAlias)
}

// assetRelationEndpointInScopeSQL asserts that refExpr resolves to an
// asset_refs row in the relation's own owner scope. A relation whose endpoint
// lives in another scope (dirty cross-scope data) is treated as invisible.
func assetRelationEndpointInScopeSQL(relationAlias, refExpr string) string {
	return fmt.Sprintf(`EXISTS (
    SELECT 1 FROM asset_refs rel_vis_ref
    WHERE rel_vis_ref.id = %s
      AND rel_vis_ref.owner_scope_id = %s.owner_scope_id
  )`, refExpr, relationAlias)
}

// assetRelationVisibleSQL is the single visibility predicate every reader of
// asset_relations must apply. scopePredicate is the owner-scope predicate on
// relationAlias (built with appendOwnerScopePredicate); counterpartRefExpr
// resolves the other endpoint's ref id from the relation alias.
func assetRelationVisibleSQL(relationAlias, counterpartRefExpr, scopePredicate string, includeRejected bool) string {
	return fmt.Sprintf("(%s) AND %s AND (%s)", scopePredicate,
		assetRelationEndpointInScopeSQL(relationAlias, counterpartRefExpr),
		assetRelationReviewVisibleSQL(relationAlias, includeRejected))
}

// assetRelationPairInScopeSQL asserts both endpoints of a relation belong to
// the relation's own owner scope. Used by aggregate readers that have no
// single "self" endpoint.
func assetRelationPairInScopeSQL(relationAlias string) string {
	return assetRelationEndpointInScopeSQL(relationAlias, relationAlias+".from_ref_id") + " AND " +
		assetRelationEndpointInScopeSQL(relationAlias, relationAlias+".to_ref_id")
}

// assetRelationExistsForRefSQL builds the EXISTS predicate "the item ref has
// at least one visible relation" (optionally restricted to one relation_kind).
// refExpr is the item's ref id, scopeExpr its owner_scope_id column.
func assetRelationExistsForRefSQL(refExpr, scopeExpr, kind string, args *[]any) string {
	kindPred := ""
	if kind != "" {
		*args = append(*args, kind)
		kindPred = fmt.Sprintf(" AND rel.relation_kind = $%d", len(*args))
	}
	return fmt.Sprintf(`EXISTS (
    SELECT 1 FROM asset_relations rel
    WHERE (rel.from_ref_id = %s OR rel.to_ref_id = %s)
      AND rel.owner_scope_id = %s
      AND rel.review_state <> 'rejected'%s
      AND EXISTS (
          SELECT 1 FROM asset_refs rel_other
          WHERE rel_other.id = CASE WHEN rel.from_ref_id = %s THEN rel.to_ref_id ELSE rel.from_ref_id END
            AND rel_other.owner_scope_id = rel.owner_scope_id
      )
  )`, refExpr, refExpr, scopeExpr, kindPred, refExpr)
}
