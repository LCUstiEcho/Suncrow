package db

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAssetTagNormalizationRules(t *testing.T) {
	got, err := NormalizeAssetTagList([]string{" staging ", "Admin", "admin", "", "web"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if !slices.Equal(got, []string{"staging", "Admin", "web"}) {
		t.Fatalf("normalized = %v", got)
	}
	if _, err := NormalizeAssetTagList([]string{strings.Repeat("x", 33)}); !errors.Is(err, ErrInvalidAssetTags) {
		t.Fatalf("over-long tag err = %v, want invalid_tags", err)
	}
	many := make([]string, 0, 21)
	for i := 0; i < 21; i++ {
		many = append(many, fmt.Sprintf("t%d", i))
	}
	if _, err := NormalizeAssetTagList(many); !errors.Is(err, ErrInvalidAssetTags) {
		t.Fatalf("21 tags err = %v, want invalid_tags", err)
	}
	if _, err := ValidateAssetTagFilter(strings.Repeat("y", 33)); !errors.Is(err, ErrInvalidAssetTag) {
		t.Fatalf("filter tag err = %v, want invalid_tag", err)
	}

	legacyLong := strings.Repeat("L", 40)
	legacy := []string{legacyLong, "keep", "Old"}
	next, err := ApplyAssetTagChanges(legacy, []string{"new", "NEW", "keep"}, []string{"old"})
	if err != nil {
		t.Fatalf("apply on legacy: %v", err)
	}
	if !slices.Equal(next, []string{legacyLong, "keep", "new"}) {
		t.Fatalf("legacy add/remove = %v", next)
	}
	next, err = ApplyAssetTagChanges(legacy, nil, []string{legacyLong, "OLD"})
	if err != nil {
		t.Fatalf("apply removing legacy: %v", err)
	}
	if !slices.Equal(next, []string{"keep"}) {
		t.Fatalf("legacy removal = %v", next)
	}
	full := make([]string, 20)
	for i := range full {
		full[i] = fmt.Sprintf("f%d", i)
	}
	if _, err := ApplyAssetTagChanges(full, []string{"extra"}, nil); !errors.Is(err, ErrInvalidAssetTags) {
		t.Fatalf("21st tag err = %v, want invalid_tags", err)
	}
	if out, err := ApplyAssetTagChanges(full, []string{"extra"}, []string{"f0"}); err != nil || len(out) != 20 {
		t.Fatalf("swap at cap = %v, %v", out, err)
	}
}

func TestAssetPlaneRefTagsWriteFilterAndFacets(t *testing.T) {
	d, err := Open(scratchDSN(t, "plane_tags"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Plane Tags %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	hostKey := fmt.Sprintf("tag-host-%d", stamp)
	hostRef := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", hostKey, "TAG-HOST")
	if _, err := d.Exec(`
		INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, ip_addresses, join_state)
		VALUES ($1,$2,$3,'TAG-HOST',$4::text[],'workgroup')`,
		hostRef, scope.ID, hostKey, marshalStringArray([]string{"10.91.0.7"})); err != nil {
		t.Fatal(err)
	}
	tags, err := store.ChangeRefTags(AssetPlaneIntranet, scope, hostRef, []string{"Web", "web", " exposed "}, nil, "alice")
	if err != nil || !slices.Equal(tags, []string{"Web", "exposed"}) {
		t.Fatalf("first change = %v, %v", tags, err)
	}
	tags, err = store.ChangeRefTags(AssetPlaneIntranet, scope, hostRef, []string{"crown"}, []string{"web"}, "bob")
	if err != nil || !slices.Equal(tags, []string{"exposed", "crown"}) {
		t.Fatalf("second change = %v, %v", tags, err)
	}
	var audits int
	if err := d.QueryRow(`SELECT count(*) FROM asset_scope_audit WHERE entity_ref_id=$1 AND action='asset_plane_tags'`, hostRef).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatalf("audit rows = %d, want 2", audits)
	}
	var actor string
	if err := d.QueryRow(`SELECT actor FROM asset_scope_audit WHERE entity_ref_id=$1 AND action='asset_plane_tags' ORDER BY id DESC LIMIT 1`, hostRef).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	if actor != "bob" {
		t.Fatalf("latest audit actor = %q", actor)
	}
	long := make([]string, 0, 21)
	for i := 0; i < 21; i++ {
		long = append(long, fmt.Sprintf("many%d", i))
	}
	if _, err := store.ChangeRefTags(AssetPlaneIntranet, scope, hostRef, long, nil, "alice"); !errors.Is(err, ErrInvalidAssetTags) {
		t.Fatalf("over-cap err = %v, want invalid_tags", err)
	}

	list, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Tag: "crown"})
	if err != nil {
		t.Fatalf("list by tag: %v", err)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].RefID != hostRef || !slices.Equal(list.Items[0].Tags, []string{"exposed", "crown"}) {
		t.Fatalf("tagged list = total %d items %+v", list.Total, list.Items)
	}
	empty, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Tag: "absent"})
	if err != nil || empty.Total != 0 {
		t.Fatalf("absent tag list = %d, %v", empty.Total, err)
	}
	if _, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Tag: strings.Repeat("z", 33)}); !errors.Is(err, ErrInvalidAssetTag) {
		t.Fatalf("long filter tag err = %v, want invalid_tag", err)
	}
	groups, err := store.Facets(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope})
	if err != nil {
		t.Fatalf("facets: %v", err)
	}
	foundTagGroup := false
	for _, group := range groups {
		if group.Key != "tag" {
			continue
		}
		foundTagGroup = true
		counts := map[string]int{}
		for _, value := range group.Values {
			counts[value.Value] = value.Count
		}
		if counts["crown"] != 1 || counts["exposed"] != 1 {
			t.Fatalf("tag facet counts = %v", counts)
		}
	}
	if !foundTagGroup {
		t.Fatalf("facets missing tag group: %+v", groups)
	}
}

func TestExternalAssetTagsChangeAuditAndFilter(t *testing.T) {
	d, err := Open(scratchDSN(t, "external_tags"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	as := d.Assets()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("External Tags %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	rootDomain := fmt.Sprintf("ext-tags-%d.test", stamp)
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, root_domain, domain, company_id) VALUES ('subdomain', $1, $2, $3) RETURNING id`,
		rootDomain, "h."+rootDomain, companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID)
		_, _ = d.Companies().DeleteCompanyWithAssets(companyID, true)
	})
	var refID int64
	if err := d.QueryRow(`SELECT id FROM asset_refs WHERE plane='external' AND local_id=$1`, assetID).Scan(&refID); err != nil {
		t.Fatal(err)
	}
	updated, err := as.ChangeAssetTags(assetID, []string{"Web", "web", "Probe"}, []string{"nothing"}, "alice")
	if err != nil || !slices.Equal(updated.Tags, []string{"Web", "Probe"}) {
		t.Fatalf("change tags = %v, %v", updated.Tags, err)
	}
	updated, err = as.ChangeAssetTags(assetID, []string{"probe"}, []string{"web"}, "bob")
	if err != nil || !slices.Equal(updated.Tags, []string{"Probe"}) {
		t.Fatalf("second change = %v, %v", updated.Tags, err)
	}
	var audits int
	if err := d.QueryRow(`SELECT count(*) FROM asset_scope_audit WHERE entity_ref_id=$1 AND action='asset_tags'`, refID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatalf("asset_tags audit rows = %d, want 2", audits)
	}
	rows, err := as.QueryByTypeSorted("subdomain", 50, 0, DefaultAssetSort(), AssetListFilter{Tag: "Probe"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.ID == assetID {
			found = true
		}
	}
	if !found {
		t.Fatalf("tag filter did not return asset %d", assetID)
	}
	other, err := as.QueryByTypeSorted("subdomain", 50, 0, DefaultAssetSort(), AssetListFilter{Tag: "Probe-other"})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range other {
		if row.ID == assetID {
			t.Fatalf("non-matching tag returned asset %d", assetID)
		}
	}
	tooMany := make([]string, 0, 21)
	for i := 0; i < 21; i++ {
		tooMany = append(tooMany, fmt.Sprintf("x%d", i))
	}
	if _, err := as.UpdateAssetTags(assetID, tooMany, "alice"); !errors.Is(err, ErrInvalidAssetTags) {
		t.Fatalf("replacement over cap err = %v, want invalid_tags", err)
	}
	replaced, err := as.UpdateAssetTags(assetID, []string{" Staging ", "staging"}, "carol")
	if err != nil || !slices.Equal(replaced.Tags, []string{"Staging"}) {
		t.Fatalf("replacement = %v, %v", replaced.Tags, err)
	}
	var carolAudits int
	if err := d.QueryRow(`SELECT count(*) FROM asset_scope_audit WHERE entity_ref_id=$1 AND action='asset_tags' AND actor='carol'`, refID).Scan(&carolAudits); err != nil {
		t.Fatal(err)
	}
	if carolAudits != 1 {
		t.Fatalf("carol audit rows = %d, want 1", carolAudits)
	}
}
