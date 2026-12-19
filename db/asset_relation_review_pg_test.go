package db

import (
	"database/sql"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"
)

func insertRelationVisibilityExternal(t *testing.T, d *DB, companyID int64, domain string) (int64, int64) {
	t.Helper()
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_id)
VALUES ('subdomain', $1, $2, $3) RETURNING id`, domain, domain, companyID).Scan(&assetID); err != nil {
		t.Fatalf("insert external asset %s: %v", domain, err)
	}
	var refID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
		t.Fatalf("external ref for %s: %v", domain, err)
	}
	return assetID, refID
}

func insertRelationVisibilityRow(t *testing.T, d *DB, ownerScopeID, fromRef, toRef int64, kind, sourceID, evidence string) int64 {
	t.Helper()
	var relationID int64
	err := d.QueryRow(`
INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, direction,
                            confidence, state, source_kind, source_id, evidence)
VALUES ($1,$2,$3,$4,'directed',0.9,'observed','relation-visibility-test',$5,$6::jsonb)
RETURNING id`, ownerScopeID, fromRef, toRef, kind, sourceID, evidence).Scan(&relationID)
	if err != nil {
		t.Fatalf("insert relation %s/%s: %v", kind, sourceID, err)
	}
	return relationID
}

func rejectRelationVisibilityRow(t *testing.T, d *DB, relationID int64) {
	t.Helper()
	if _, err := d.Exec(`
UPDATE asset_relations
   SET review_state='rejected', reviewed_by='fixture', reviewed_at=now(),
       review_reason='rejected in visibility test', confirmed_at=NULL
 WHERE id=$1`, relationID); err != nil {
		t.Fatalf("reject relation %d: %v", relationID, err)
	}
}

func relationIDsForTest(items []AssetPlaneItem) map[int64]bool {
	out := make(map[int64]bool, len(items))
	for _, item := range items {
		out[item.RefID] = true
	}
	return out
}

func TestAssetRelationVisibilityAndFiltersAcrossPlanes(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_relation_visibility"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	assets := d.Assets()
	companyA, scopeA := mergeTestCompany(t, d, "relation-vis-a")
	companyB, scopeB := mergeTestCompany(t, d, "relation-vis-b")

	_, refA1 := insertRelationVisibilityExternal(t, d, companyA, "a1.relation-vis.test")
	_, refA2 := insertRelationVisibilityExternal(t, d, companyA, "a2.relation-vis.test")
	assetA3, refA3 := insertRelationVisibilityExternal(t, d, companyA, "a3.relation-vis.test")
	_, refB1 := insertRelationVisibilityExternal(t, d, companyB, "secret-b.relation-vis.test")

	validEvidence := `{"direction":"outbound","type":"forest","secret":"must-not-leak","attributes":["x",{"nested":1}]}`
	validRelationID := insertRelationVisibilityRow(t, d, scopeA.ID, refA1, refA2, "trusts", "external-valid", validEvidence)
	insertRelationVisibilityRow(t, d, scopeA.ID, refA1, refB1, "trusts", "external-cross-scope", `{}`)
	rejectedRelationID := insertRelationVisibilityRow(t, d, scopeA.ID, refA1, refA3, "contains", "external-rejected", `{}`)
	rejectRelationVisibilityRow(t, d, rejectedRelationID)

	links, err := assets.AssetLinksForRefScoped(refA1, nil, scopeA, false)
	if err != nil {
		t.Fatalf("scoped links: %v", err)
	}
	if links.Counts.Relations != 1 || len(links.Relations) != 1 {
		t.Fatalf("default links counts=%+v relations=%+v, want only the valid relation", links.Counts, links.Relations)
	}
	relation := links.Relations[0]
	if relation.RelationID != validRelationID || relation.OtherRefID != refA2 || relation.ReviewState != "unreviewed" {
		t.Fatalf("valid link = %+v", relation)
	}
	if _, leaked := relation.Evidence["secret"]; leaked {
		t.Fatalf("non-whitelisted evidence leaked: %v", relation.Evidence)
	}
	if relation.Evidence["direction"] != "outbound" || relation.Evidence["type"] != "forest" {
		t.Fatalf("whitelisted evidence missing: %v", relation.Evidence)
	}
	if text, _ := relation.Evidence["attributes"].(string); !strings.Contains(text, "nested") {
		t.Fatalf("nested evidence should be rendered as clipped text: %#v", relation.Evidence["attributes"])
	}

	withRejected, err := assets.AssetLinksForRefScoped(refA1, nil, scopeA, true)
	if err != nil {
		t.Fatalf("links including rejected: %v", err)
	}
	if withRejected.Counts.Relations != 2 || len(withRejected.Relations) != 2 {
		t.Fatalf("include rejected counts=%+v relations=%+v", withRejected.Counts, withRejected.Relations)
	}
	foundRejected := false
	for _, rel := range withRejected.Relations {
		if rel.OtherRefID == refB1 {
			t.Fatalf("dirty cross-scope relation leaked: %+v", rel)
		}
		if rel.RelationID == rejectedRelationID {
			foundRejected = rel.ReviewState == "rejected" && rel.ReviewReason == "rejected in visibility test"
		}
	}
	if !foundRejected {
		t.Fatalf("rejected relation missing from include_rejected response: %+v", withRejected.Relations)
	}
	unscoped, err := assets.AssetLinksForRef(refA1, nil)
	if err != nil || unscoped.Counts.Relations != 1 || len(unscoped.Relations) != 1 {
		t.Fatalf("unscoped links = %+v, %v; want one visible relation", unscoped, err)
	}

	filtered, err := assets.QueryByCompanySorted(companyA, "subdomain", 50, 0, DefaultAssetSort(),
		AssetListFilter{RelationKind: "trusts"})
	if err != nil {
		t.Fatalf("external relation filter: %v", err)
	}
	if len(filtered) != 2 {
		t.Fatalf("relation_kind=trusts returned %+v, want both visible endpoints", filtered)
	}
	noRelation := false
	withoutRelations, err := assets.QueryByCompanySorted(companyA, "subdomain", 50, 0, DefaultAssetSort(),
		AssetListFilter{HasRelation: &noRelation})
	if err != nil {
		t.Fatalf("external has_relation=false filter: %v", err)
	}
	if len(withoutRelations) != 1 || withoutRelations[0].ID != assetA3 {
		t.Fatalf("has_relation=false returned %+v, want rejected-only asset %d", withoutRelations, assetA3)
	}
	facets, err := assets.FacetCountsScoped("subdomain", companyA, false, 50)
	if err != nil {
		t.Fatalf("external facets: %v", err)
	}
	externalRelationFacet := map[string]int{}
	for _, group := range facets.Groups {
		if group.Key != "relation_kind" {
			continue
		}
		for _, value := range group.Values {
			externalRelationFacet[value.Value] = value.Count
		}
	}
	if externalRelationFacet["trusts"] != 2 || externalRelationFacet["contains"] != 0 || len(externalRelationFacet) != 1 {
		t.Fatalf("external relation facets = %v, want trusts=2 only", externalRelationFacet)
	}

	seen := time.Now().UTC().Add(-time.Hour)
	hostA := insertMergeTestHost(t, d, scopeA.ID, mergeTestHost{Key: "vis-host-a", Hostname: "VIS-A", Seen: seen})
	hostB := insertMergeTestHost(t, d, scopeA.ID, mergeTestHost{Key: "vis-host-b", Hostname: "VIS-B", Seen: seen})
	hostRejected := insertMergeTestHost(t, d, scopeA.ID, mergeTestHost{Key: "vis-host-c", Hostname: "VIS-C", Seen: seen})
	hostOther := insertMergeTestHost(t, d, scopeB.ID, mergeTestHost{Key: "vis-host-other", Hostname: "VIS-OTHER", Seen: seen})
	insertRelationVisibilityRow(t, d, scopeA.ID, hostA, hostB, "corresponds_to", "host-valid", `{}`)
	insertRelationVisibilityRow(t, d, scopeA.ID, hostA, hostOther, "corresponds_to", "host-cross-scope", `{}`)
	hostRejectedRelation := insertRelationVisibilityRow(t, d, scopeA.ID, hostA, hostRejected, "corresponds_to", "host-rejected", `{}`)
	rejectRelationVisibilityRow(t, d, hostRejectedRelation)

	detail, err := store.Detail(AssetPlaneIntranet, scopeA, hostA)
	if err != nil {
		t.Fatalf("host detail: %v", err)
	}
	if len(detail.Relations) != 1 || detail.Relations[0].OtherRefID != hostB {
		t.Fatalf("default detail relations = %+v, want only host B", detail.Relations)
	}
	detailAll, err := store.DetailWithOptions(AssetPlaneIntranet, scopeA, hostA, AssetPlaneDetailOptions{IncludeRejectedRelations: true})
	if err != nil {
		t.Fatalf("host detail including rejected: %v", err)
	}
	if len(detailAll.Relations) != 2 {
		t.Fatalf("detail including rejected = %+v, want valid + rejected", detailAll.Relations)
	}
	for _, rel := range detailAll.Relations {
		if rel.OtherRefID == hostOther {
			t.Fatalf("dirty cross-scope detail relation leaked: %+v", rel)
		}
	}

	overview, err := store.Overview(AssetPlaneIntranet, scopeA)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	relationStats := map[string]int{}
	for _, stat := range overview.RelationStats {
		relationStats[stat.RelationKind] += stat.Count
	}
	if relationStats["trusts"] != 1 || relationStats["corresponds_to"] != 1 ||
		relationStats["contains"] != 0 || len(relationStats) != 2 {
		t.Fatalf("overview relation stats = %v, want only visible external trust + intranet correspondence", relationStats)
	}

	hasRelation := true
	relatedHosts, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scopeA, Type: "host", HasRelation: &hasRelation, Limit: 50,
	})
	if err != nil {
		t.Fatalf("plane has_relation filter: %v", err)
	}
	relatedIDs := relationIDsForTest(relatedHosts.Items)
	if relatedHosts.Total != 2 || !relatedIDs[hostA] || !relatedIDs[hostB] || relatedIDs[hostRejected] {
		t.Fatalf("plane has_relation=true total=%d items=%v, want %d and %d", relatedHosts.Total, relatedIDs, hostA, hostB)
	}
	hasRelation = false
	unrelatedHosts, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scopeA, Type: "host", HasRelation: &hasRelation, Limit: 50,
	})
	if err != nil || unrelatedHosts.Total != 1 || len(unrelatedHosts.Items) != 1 || unrelatedHosts.Items[0].RefID != hostRejected {
		t.Fatalf("plane has_relation=false = %+v, %v; want only %d", unrelatedHosts, err, hostRejected)
	}
	planeFacets, err := store.Facets(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scopeA, Type: "host"})
	if err != nil {
		t.Fatalf("plane facets: %v", err)
	}
	planeRelationFacet := map[string]int{}
	for _, group := range planeFacets {
		if group.Key != "relation_kind" {
			continue
		}
		for _, value := range group.Values {
			planeRelationFacet[value.Value] = value.Count
		}
	}
	if planeRelationFacet["corresponds_to"] != 2 || len(planeRelationFacet) != 1 {
		t.Fatalf("plane relation facets = %v, want corresponds_to=2 only", planeRelationFacet)
	}

	makeDomain := func(scopeID int64, key, fqdn string) int64 {
		refID := assetPlaneTestRef(t, d, scopeID, AssetPlaneIntranet, "ad_domain", key, fqdn)
		if _, err := d.Exec(`INSERT INTO ad_domains(ref_id, owner_scope_id, domain_key, fqdn, netbios)
VALUES ($1,$2,$3,$4,$5)`, refID, scopeID, key, fqdn, key); err != nil {
			t.Fatalf("insert ad domain %s: %v", key, err)
		}
		return refID
	}
	domainA1 := makeDomain(scopeA.ID, "vis-a1.test", "a1.vis.test")
	domainA2 := makeDomain(scopeA.ID, "vis-a2.test", "a2.vis.test")
	domainA3 := makeDomain(scopeA.ID, "vis-a3.test", "a3.vis.test")
	domainB := makeDomain(scopeB.ID, "vis-b.test", "b.vis.test")
	insertRelationVisibilityRow(t, d, scopeA.ID, domainA1, domainA2, "trusts", "domain-valid", `{"direction":"outbound","type":"forest"}`)
	insertRelationVisibilityRow(t, d, scopeA.ID, domainA1, domainB, "trusts", "domain-cross-scope", `{"direction":"outbound"}`)
	domainRejectedRelation := insertRelationVisibilityRow(t, d, scopeA.ID, domainA1, domainA3, "trusts", "domain-rejected", `{"direction":"outbound"}`)
	rejectRelationVisibilityRow(t, d, domainRejectedRelation)

	domainDetail, err := store.Detail(AssetPlaneIntranet, scopeA, domainA1)
	if err != nil {
		t.Fatalf("domain detail: %v", err)
	}
	if domainDetail.Structured == nil || len(domainDetail.Structured.Trusts) != 1 {
		t.Fatalf("structured trusts = %+v, want only valid partner", domainDetail.Structured)
	}
	domainDetailAll, err := store.DetailWithOptions(AssetPlaneIntranet, scopeA, domainA1, AssetPlaneDetailOptions{IncludeRejectedRelations: true})
	if err != nil || domainDetailAll.Structured == nil || len(domainDetailAll.Structured.Trusts) != 1 {
		t.Fatalf("structured trust summaries must stay on accepted relations: %+v, %v", domainDetailAll.Structured, err)
	}
	domainList, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneIntranet, Owner: scopeA, Type: "ad_domain", Limit: 50,
	})
	if err != nil {
		t.Fatalf("list ad domains: %v", err)
	}
	foundDomainSummary := false
	for _, item := range domainList.Items {
		if item.RefID != domainA1 {
			continue
		}
		foundDomainSummary = true
		if count, _ := item.Attrs["trust_count"].(float64); count != 1 {
			t.Fatalf("domain trust_count = %#v, want 1", item.Attrs["trust_count"])
		}
		partners, _ := item.Attrs["trust_partners"].([]any)
		if len(partners) != 1 || partners[0] != "a2.vis.test" {
			t.Fatalf("domain trust_partners = %#v, want only a2.vis.test", item.Attrs["trust_partners"])
		}
	}
	if !foundDomainSummary {
		t.Fatal("domain A1 missing from list")
	}
	if _, err := d.Exec(`UPDATE ad_domains SET status='deleted' WHERE ref_id=$1`, domainA2); err != nil {
		t.Fatal(err)
	}
	domainDetailDeleted, err := store.Detail(AssetPlaneIntranet, scopeA, domainA1)
	if err != nil || (domainDetailDeleted.Structured != nil && len(domainDetailDeleted.Structured.Trusts) != 0) {
		t.Fatalf("deleted trust partner should be hidden: %+v, %v", domainDetailDeleted.Structured, err)
	}

	tenantRef := assetPlaneTestRef(t, d, scopeA.ID, AssetPlaneCloud, "aad_tenant", "tenant-vis", "Tenant Visual")
	if _, err := d.Exec(`INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name, sync_status)
VALUES ($1,$2,'tenant-vis','Tenant Visual','ready')`, tenantRef, scopeA.ID); err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	insertRelationVisibilityRow(t, d, scopeA.ID, tenantRef, domainA1, "federates_with", "tenant-valid", `{}`)
	insertRelationVisibilityRow(t, d, scopeA.ID, tenantRef, domainB, "federates_with", "tenant-cross-scope", `{}`)
	tenantRejectedRelation := insertRelationVisibilityRow(t, d, scopeA.ID, tenantRef, domainA3, "domain_config", "tenant-rejected", `{}`)
	rejectRelationVisibilityRow(t, d, tenantRejectedRelation)
	cloudList, err := store.ListItems(AssetPlaneFilter{
		Plane: AssetPlaneCloud, Owner: scopeA, Type: "aad_tenant", Limit: 50,
	})
	if err != nil {
		t.Fatalf("list cloud tenants: %v", err)
	}
	if len(cloudList.Items) != 1 {
		t.Fatalf("cloud tenants = %+v, want one", cloudList.Items)
	}
	linked, _ := cloudList.Items[0].Attrs["linked_ad_domains"].([]any)
	if len(linked) != 1 || linked[0] != "a1.vis.test" {
		t.Fatalf("linked_ad_domains = %#v, want only a1.vis.test", cloudList.Items[0].Attrs["linked_ad_domains"])
	}
	if count, _ := cloudList.Items[0].Attrs["linked_ad_domain_count"].(float64); count != 1 {
		t.Fatalf("linked_ad_domain_count = %#v, want 1", cloudList.Items[0].Attrs["linked_ad_domain_count"])
	}
}

func TestAssetRelationReviewLifecycle(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_relation_review"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	assets := d.Assets()
	_, scopeA := mergeTestCompany(t, d, "relation-review-a")
	_, scopeB := mergeTestCompany(t, d, "relation-review-b")
	seen := time.Now().UTC().Add(-time.Hour)
	hostA := insertMergeTestHost(t, d, scopeA.ID, mergeTestHost{Key: "review-a", Hostname: "REVIEW-A", Seen: seen})
	hostB := insertMergeTestHost(t, d, scopeA.ID, mergeTestHost{Key: "review-b", Hostname: "REVIEW-B", Seen: seen})
	hostOther := insertMergeTestHost(t, d, scopeB.ID, mergeTestHost{Key: "review-other", Hostname: "REVIEW-OTHER", Seen: seen})
	relationID := insertRelationVisibilityRow(t, d, scopeA.ID, hostA, hostB, "corresponds_to", "review-valid", `{"secret":"hidden"}`)
	dirtyRelationID := insertRelationVisibilityRow(t, d, scopeA.ID, hostA, hostOther, "corresponds_to", "review-dirty", `{}`)

	resolvedScope, err := store.RelationOwnerScope(relationID)
	if err != nil || resolvedScope.ID != scopeA.ID {
		t.Fatalf("relation owner scope = %+v, %v; want scope %d", resolvedScope, err, scopeA.ID)
	}
	if _, err := store.RelationOwnerScope(dirtyRelationID); !errors.Is(err, ErrAssetRelationNotFound) {
		t.Fatalf("dirty relation scope err = %v, want not found", err)
	}
	if _, err := store.ReviewRelation(relationID, scopeA, "maybe", "", "tester"); !errors.Is(err, ErrAssetRelationInvalidDecision) {
		t.Fatalf("invalid decision err = %v", err)
	}
	if _, err := store.ReviewRelation(relationID, scopeA, "reject", "  ", "tester"); !errors.Is(err, ErrAssetRelationReviewReasonRequired) {
		t.Fatalf("reject without reason err = %v", err)
	}
	if _, err := store.ReviewRelation(relationID, scopeA, "confirm", strings.Repeat("x", 501), "tester"); !errors.Is(err, ErrAssetRelationReviewReasonTooLong) {
		t.Fatalf("overlong reason err = %v", err)
	}

	confirmed, err := store.ReviewRelation(relationID, scopeA, "confirm", "verified manually", "alice")
	if err != nil {
		t.Fatalf("confirm relation: %v", err)
	}
	if confirmed.ReviewState != "confirmed" || confirmed.ReviewedBy != "alice" ||
		confirmed.ReviewReason != "verified manually" || confirmed.ReviewedAt == nil || confirmed.ConfirmedAt == nil {
		t.Fatalf("confirmed relation = %+v", confirmed)
	}
	var storedState, storedBy, storedReason string
	var storedReviewedAt, storedConfirmedAt sql.NullTime
	if err := d.QueryRow(`SELECT review_state, reviewed_by, reviewed_at, review_reason, confirmed_at
FROM asset_relations WHERE id=$1`, relationID).Scan(&storedState, &storedBy, &storedReviewedAt, &storedReason, &storedConfirmedAt); err != nil {
		t.Fatal(err)
	}
	if storedState != "confirmed" || storedBy != "alice" || storedReason != "verified manually" ||
		!storedReviewedAt.Valid || !storedConfirmedAt.Valid {
		t.Fatalf("stored review = state=%q by=%q reason=%q reviewed=%v confirmed=%v", storedState, storedBy, storedReason, storedReviewedAt, storedConfirmedAt)
	}
	var auditCount int
	if err := d.QueryRow(`SELECT count(*) FROM asset_scope_audit
WHERE entity_ref_id=$1 AND action='asset_relation_review' AND actor='alice'
  AND detail->>'decision'='confirm' AND detail->>'reason'='verified manually'`, hostA).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("confirm audit rows = %d, want 1", auditCount)
	}

	oldConfirmedAt := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Microsecond)
	if _, err := d.Exec(`UPDATE asset_relations SET confirmed_at=$2 WHERE id=$1`, relationID, oldConfirmedAt); err != nil {
		t.Fatal(err)
	}
	confirmedAgain, err := store.ReviewRelation(relationID, scopeA, "confirm", "confirmed again", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if confirmedAgain.ConfirmedAt == nil || !confirmedAgain.ConfirmedAt.Equal(oldConfirmedAt) {
		t.Fatalf("re-confirm changed confirmed_at: got %v want %v", confirmedAgain.ConfirmedAt, oldConfirmedAt)
	}

	if _, err := store.ReviewRelation(relationID, scopeB, "reject", "wrong scope", "mallory"); !errors.Is(err, ErrAssetRelationNotFound) {
		t.Fatalf("cross-scope review err = %v, want not found", err)
	}
	if _, err := store.ReviewRelation(dirtyRelationID, scopeA, "confirm", "", "mallory"); !errors.Is(err, ErrAssetRelationNotFound) {
		t.Fatalf("dirty relation review err = %v, want not found", err)
	}
	if _, err := store.ReviewRelation(dirtyRelationID, scopeB, "confirm", "", "mallory"); !errors.Is(err, ErrAssetRelationNotFound) {
		t.Fatalf("dirty relation review from other scope err = %v, want not found", err)
	}
	rejected, err := store.ReviewRelation(relationID, scopeA, "reject", "false positive", "bob")
	if err != nil {
		t.Fatalf("reject relation: %v", err)
	}
	if rejected.ReviewState != "rejected" || rejected.ReviewedBy != "bob" ||
		rejected.ReviewReason != "false positive" || rejected.ConfirmedAt != nil {
		t.Fatalf("rejected relation = %+v", rejected)
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_scope_audit
WHERE entity_ref_id=$1 AND action='asset_relation_review' AND actor='bob' AND detail->>'decision'='reject'`, hostA).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("reject audit rows = %d, want 1", auditCount)
	}
	defaultLinks, err := assets.AssetLinksForRefScoped(hostA, nil, scopeA, false)
	if err != nil {
		t.Fatal(err)
	}
	if defaultLinks.Counts.Relations != 0 || len(defaultLinks.Relations) != 0 {
		t.Fatalf("rejected relation visible by default: %+v", defaultLinks)
	}
	allLinks, err := assets.AssetLinksForRefScoped(hostA, nil, scopeA, true)
	if err != nil {
		t.Fatal(err)
	}
	if allLinks.Counts.Relations != 1 || len(allLinks.Relations) != 1 ||
		allLinks.Relations[0].ReviewState != "rejected" || allLinks.Relations[0].ReviewReason != "false positive" {
		t.Fatalf("include rejected links = %+v", allLinks)
	}
	detail, err := store.Detail(AssetPlaneIntranet, scopeA, hostA)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Relations) != 0 {
		t.Fatalf("rejected relation visible in default detail: %+v", detail.Relations)
	}
	detailAll, err := store.DetailWithOptions(AssetPlaneIntranet, scopeA, hostA, AssetPlaneDetailOptions{IncludeRejectedRelations: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(detailAll.Relations) != 1 || detailAll.Relations[0].ReviewState != "rejected" {
		t.Fatalf("include rejected detail = %+v", detailAll.Relations)
	}
}

func TestMergeAssetRelationReviewPriority(t *testing.T) {
	older := sql.NullTime{Time: time.Now().UTC().Add(-time.Hour), Valid: true}
	newer := sql.NullTime{Time: time.Now().UTC(), Valid: true}
	confirmed := assetRelationReviewVerdict{state: "confirmed", by: "alice", at: newer, reason: "confirmed"}
	rejected := assetRelationReviewVerdict{state: "rejected", by: "bob", at: older, reason: "rejected"}
	if got := mergeAssetRelationReview(confirmed, rejected); got != rejected {
		t.Fatalf("rejected should beat confirmed: %+v", got)
	}
	if got := mergeAssetRelationReview(confirmed, assetRelationReviewVerdict{state: "unreviewed"}); got != confirmed {
		t.Fatalf("confirmed should beat unreviewed: %+v", got)
	}
	olderConfirm := assetRelationReviewVerdict{state: "confirmed", by: "old", at: older, reason: "old"}
	if got := mergeAssetRelationReview(olderConfirm, confirmed); got != confirmed {
		t.Fatalf("newer same-state verdict should win: %+v", got)
	}
	if got := mergeAssetRelationReview(assetRelationReviewVerdict{state: "unreviewed"}, assetRelationReviewVerdict{}); got.state != "unreviewed" {
		t.Fatalf("unreviewed merge = %+v", got)
	}
}

func TestAssetRelationReviewMigrationBackfill(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_relation_review_migration"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	_, scope := mergeTestCompany(t, d, "relation-review-migration")
	seen := time.Now().UTC().Add(-time.Hour)
	hostA := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "migration-a", Hostname: "MIG-A", Seen: seen})
	hostB := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "migration-b", Hostname: "MIG-B", Seen: seen})
	if _, err := d.Exec(`DROP INDEX IF EXISTS idx_asset_relations_scope_review`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
ALTER TABLE asset_relations DROP COLUMN IF EXISTS review_state;
ALTER TABLE asset_relations DROP COLUMN IF EXISTS reviewed_by;
ALTER TABLE asset_relations DROP COLUMN IF EXISTS reviewed_at;
ALTER TABLE asset_relations DROP COLUMN IF EXISTS review_reason;`); err != nil {
		t.Fatalf("drop review columns: %v", err)
	}
	var relationID int64
	if err := d.QueryRow(`INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind,
source_kind, source_id, confirmed_at)
VALUES ($1,$2,$3,'corresponds_to','migration-test','one',now()) RETURNING id`,
		scope.ID, hostA, hostB).Scan(&relationID); err != nil {
		t.Fatalf("insert pre-migration relation: %v", err)
	}
	migration, err := fs.ReadFile(migrationsFS(), "0143_asset_relation_review.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := d.Exec(string(migration)); err != nil {
		t.Fatalf("apply 0143 migration: %v", err)
	}
	var reviewState string
	var reviewedBy, reviewReason string
	var reviewedAt, confirmedAt sql.NullTime
	if err := d.QueryRow(`SELECT review_state, reviewed_by, reviewed_at, review_reason, confirmed_at
FROM asset_relations WHERE id=$1`, relationID).Scan(&reviewState, &reviewedBy, &reviewedAt, &reviewReason, &confirmedAt); err != nil {
		t.Fatal(err)
	}
	if reviewState != "confirmed" || reviewedBy != "" || reviewedAt.Valid || reviewReason != "" || !confirmedAt.Valid {
		t.Fatalf("backfilled review = state=%q by=%q reviewed=%v reason=%q confirmed=%v",
			reviewState, reviewedBy, reviewedAt, reviewReason, confirmedAt)
	}
}
