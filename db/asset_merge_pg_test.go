package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func mergeTestCompany(t *testing.T, d *DB, label string) (int64, AssetOwnerScope) {
	t.Helper()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("%s-%d", label, time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	return companyID, scope
}

type mergeTestHost struct {
	Key      string
	Hostname string
	OS       string
	WG       string
	IPs      []string
	Roles    []string
	Seen     time.Time
}

func insertMergeTestHost(t *testing.T, d *DB, scopeID int64, h mergeTestHost) int64 {
	t.Helper()
	ref := assetPlaneTestRef(t, d, scopeID, AssetPlaneIntranet, "host", h.Key, h.Hostname)
	if !h.Seen.IsZero() {
		// Production ingest keeps the registry timestamps in lockstep with the
		// object row; freshness and archive suggestions read asset_refs.last_seen.
		if _, err := d.Exec(`UPDATE asset_refs SET first_seen=$2, last_seen=$2 WHERE id=$1`, ref, h.Seen); err != nil {
			t.Fatalf("sync ref timestamps for %s: %v", h.Key, err)
		}
	}
	if _, err := d.Exec(`
INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, fqdn, operating_system, workgroup_name,
                           join_state, ip_addresses, mac_addresses, critical_roles, missing_fields, first_seen, last_seen)
VALUES ($1,$2,$3,$4,$4,$5,$6,'workgroup',$7::text[],'{}'::text[],$8::text[],'{fqdn}',$9,$9)`,
		ref, scopeID, h.Key, h.Hostname, h.OS, h.WG, marshalStringArray(h.IPs), marshalStringArray(h.Roles), h.Seen); err != nil {
		t.Fatalf("insert host %s: %v", h.Key, err)
	}
	return ref
}

func TestAssetMergeRegistryMatchesLiveGraph(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_merge_registry"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	all, closure, tables, err := discoverAssetMergeGraph(context.Background(), tx)
	if err != nil {
		t.Fatal(err)
	}
	if len(closure) == 0 {
		t.Fatal("expected a non-empty FK closure from asset_refs")
	}
	if err := validateAssetMergeRegistry(all, closure, tables); err != nil {
		t.Fatalf("live graph does not match registry: %v", err)
	}
	// Every closure table must have an explicit handler.
	for _, table := range tables {
		if table == "asset_refs" {
			continue
		}
		if _, ok := assetMergeRegistry[table]; !ok {
			t.Fatalf("closure table %q missing from registry", table)
		}
	}
	// An unknown table reachable from asset_refs must fail closed.
	fakeAll := append(append([]assetMergeEdge{}, all...), assetMergeEdge{
		Table: "zz_unknown_merge_table", Column: "asset_ref_id", RefTable: "asset_refs", RefColumn: "id",
	})
	fakeClosure := append(append([]assetMergeEdge{}, closure...), assetMergeEdge{
		Table: "zz_unknown_merge_table", Column: "asset_ref_id", RefTable: "asset_refs", RefColumn: "id",
	})
	err = validateAssetMergeRegistry(fakeAll, fakeClosure, append(tables, "zz_unknown_merge_table"))
	if !errors.Is(err, ErrAssetMergeUnsupportedTable) || !strings.Contains(err.Error(), "zz_unknown_merge_table") {
		t.Fatalf("unknown table validation err = %v, want unsupported_table", err)
	}
}

func TestAssetMergeRebindsRiskReviewRows(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_merge_risk_review"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	companyID, scope := mergeTestCompany(t, d, "merge-risk-review")
	cveID := fmt.Sprintf("CVE-2099-merge-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, cveID) })

	src := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", "risk-merge-src", "RISK-MERGE-SRC")
	tgt := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", "risk-merge-tgt", "RISK-MERGE-TGT")
	store := d.RiskCalendar()
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: cveID, Title: "Synthetic asset merge risk row", Description: "test",
		Vendor: "Synthetic", Product: "Gateway", Severity: "high", CVSS: 8.8, Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	var matchID int64
	if err := d.QueryRow(`
INSERT INTO risk_intel_matches(cve_id, asset_ref_id, active, match_reasons, matcher_version)
VALUES ($1,$2,TRUE,ARRAY['cpe_exact_version'],'test-v1')
RETURNING id`, cveID, src).Scan(&matchID); err != nil {
		t.Fatal(err)
	}
	var suggestionID int64
	if err := d.QueryRow(`
INSERT INTO risk_review_suggestions
    (match_id, cve_id, asset_ref_id, match_revision, facts_digest, source, rule_id,
     ruleset_version, verdict, confidence, recommended_action, reason_code, reason)
VALUES ($1,$2,$3,1,'merge-test','rule','exact_version_cpe','test-v1',
        'likely_affected','medium','verify','exact_version_cpe','merge test')
RETURNING id`, matchID, cveID, src).Scan(&suggestionID); err != nil {
		t.Fatal(err)
	}
	var requestID int64
	if err := d.QueryRow(`
INSERT INTO risk_verification_requests
    (match_id, asset_ref_id, company_id, suggestion_id, mode, checks)
VALUES ($1,$2,$3,$4,'detect_only','["http_fingerprint"]'::jsonb)
RETURNING id`, matchID, src, companyID, suggestionID).Scan(&requestID); err != nil {
		t.Fatal(err)
	}

	report, err := d.AssetPlanes().Merge(ctx, AssetPlaneIntranet, scope, AssetMergeRequest{
		SourceRefID: src, TargetRefID: tgt, Reason: "verify risk review rows follow the asset merge",
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Target.RefID != tgt {
		t.Fatalf("merge target=%d want %d", report.Target.RefID, tgt)
	}
	var gotMatchRef, gotSuggestionRef, gotRequestRef int64
	if err := d.QueryRow(`SELECT asset_ref_id FROM risk_intel_matches WHERE id=$1`, matchID).Scan(&gotMatchRef); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT asset_ref_id FROM risk_review_suggestions WHERE id=$1`, suggestionID).Scan(&gotSuggestionRef); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT asset_ref_id FROM risk_verification_requests WHERE id=$1`, requestID).Scan(&gotRequestRef); err != nil {
		t.Fatal(err)
	}
	if gotMatchRef != tgt || gotSuggestionRef != tgt || gotRequestRef != tgt {
		t.Fatalf("merged refs match=%d suggestion=%d request=%d want=%d", gotMatchRef, gotSuggestionRef, gotRequestRef, tgt)
	}
}

func TestAssetMergeDetectPreviewAndMergeHost(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_merge_host"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	store := d.AssetPlanes()
	_, scope := mergeTestCompany(t, d, "merge-host")
	_, otherScope := mergeTestCompany(t, d, "merge-host-other")

	base := time.Now().UTC().Truncate(time.Second)
	src := insertMergeTestHost(t, d, scope.ID, mergeTestHost{
		Key: "merge-src", Hostname: "SRC-HOST", OS: "Windows Server 2019", WG: "WORKGROUP",
		IPs: []string{"10.0.0.5", "10.0.0.6"}, Roles: []string{"member", "dc"}, Seen: base.Add(-2 * time.Hour),
	})
	tgt := insertMergeTestHost(t, d, scope.ID, mergeTestHost{
		Key: "merge-tgt", Hostname: "TGT-HOST", OS: "Windows Server 2016", WG: "",
		IPs: []string{"10.0.0.5"}, Roles: []string{"member"}, Seen: base,
	})
	third := insertMergeTestHost(t, d, scope.ID, mergeTestHost{
		Key: "merge-third", Hostname: "THIRD-HOST", OS: "Linux", IPs: []string{"10.0.0.9"}, Seen: base,
	})
	foreign := insertMergeTestHost(t, d, otherScope.ID, mergeTestHost{
		Key: "merge-foreign", Hostname: "FOREIGN-HOST", OS: "Linux", Seen: base,
	})

	// Shared IP feeds the duplicate-suspect rule.
	for _, pair := range []struct {
		ref int64
		ip  string
	}{{src, "10.0.0.5"}, {tgt, "10.0.0.5"}} {
		if _, err := d.Exec(`INSERT INTO intranet_host_addresses(owner_scope_id, host_ref_id, ip_address) VALUES ($1,$2,$3::inet)`,
			scope.ID, pair.ref, pair.ip); err != nil {
			t.Fatal(err)
		}
	}
	// Duplicate-suspect candidate detection.
	if _, err := store.DetectDuplicateSuspects(ctx, AssetPlaneIntranet, scope.ID); err != nil {
		t.Fatal(err)
	}
	var candID int64
	var candKey, candPayload string
	if err := d.QueryRow(`
SELECT id, candidate_key, payload::text FROM asset_candidates
WHERE owner_scope_id=$1 AND plane='intranet' AND state='pending'
  AND candidate_key LIKE 'candidate:duplicate_suspect:intranet_host_shared_ip:%'
ORDER BY id DESC LIMIT 1`, scope.ID).Scan(&candID, &candKey, &candPayload); err != nil {
		t.Fatalf("duplicate suspect candidate missing: %v", err)
	}
	if !strings.Contains(candPayload, fmt.Sprintf(`"ref_a": "%d"`, src)) &&
		!strings.Contains(candPayload, fmt.Sprintf(`"ref_a": "%d"`, tgt)) {
		t.Fatalf("candidate payload = %s, want ref_a/ref_b", candPayload)
	}
	if strings.Contains(candPayload, `"rule"`) == false {
		t.Fatalf("candidate payload missing rule: %s", candPayload)
	}

	// Observations: one conflicting key (merged) and one source-only key (moved).
	if _, err := d.Exec(`
INSERT INTO asset_observations(owner_scope_id, asset_ref_id, source_kind, source_id, method, confidence, first_seen, last_seen, evidence)
VALUES
 ($1,$2,'smb','1','observed',0.6,$3,$4,'{"a":"src"}'::jsonb),
 ($1,$2,'nmap','2','snapshot',0.8,$4,$4,'{"n":"src"}'::jsonb),
 ($1,$5,'smb','1','observed',0.9,$6,$4,'{"a":"tgt","b":"tgt"}'::jsonb)`,
		scope.ID, src, base.Add(-2*time.Hour), base.Add(-time.Hour), tgt, base.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Relations: self-loop after rewrite, duplicate of an existing target relation, and a rewritten inbound relation.
	if _, err := d.Exec(`
INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, source_kind, source_id, confidence, evidence)
VALUES
 ($1,$2,$3,'trusts','smb','1',0.5,'{"r":"self"}'::jsonb),
 ($1,$2,$4,'trusts','smb','1',0.7,'{"r":"dup"}'::jsonb),
 ($1,$3,$4,'trusts','smb','1',0.9,'{"r":"tgt"}'::jsonb),
 ($1,$4,$2,'can_reach','nmap','2',0.8,'{}'::jsonb)`,
		scope.ID, src, tgt, third); err != nil {
		t.Fatal(err)
	}
	// Identifiers: the scope-wide unique index prevents an active stable
	// duplicate, so both of these are distinct and must move to the target.
	if _, err := d.Exec(`
INSERT INTO asset_identifiers(owner_scope_id, asset_ref_id, plane, kind, namespace, scope_key, value_key, strength, status)
VALUES
 ($1,$2,'intranet','host','mac','','aa:bb:cc','stable','active'),
 ($1,$3,'intranet','host','mac','','dd:ee:ff','stable','active'),
 ($1,$2,'intranet','host','hostname','','src-only-host','stable','active')`,
		scope.ID, src, tgt); err != nil {
		t.Fatal(err)
	}
	// Field claims: scalar winner from source, set_union folding.
	if _, err := d.Exec(`
INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id, method, priority, field_policy, confidence, value, observed_at)
VALUES
 ($1,$2,'operating_system','smb','s1','observed',70,'scalar',0.9,'"Windows Server 2019 (claim)"'::jsonb,$4),
 ($1,$3,'operating_system','nmap','t1','observed',40,'scalar',0.6,'"Windows Server 2016 (claim)"'::jsonb,$4),
 ($1,$2,'critical_roles','smb','s1','observed',50,'set_union',0.9,'["member","dc"]'::jsonb,$4),
 ($1,$3,'critical_roles','nmap','t1','observed',50,'set_union',0.8,'["web"]'::jsonb,$4)`,
		scope.ID, src, tgt, base); err != nil {
		t.Fatal(err)
	}
	// Entry scores: same (entry_kind, entry_key) - the higher score wins.
	if _, err := d.Exec(`
INSERT INTO asset_entry_scores(asset_ref_id, entry_kind, entry_key, priority_score, priority_band, confidence, profile_completeness, model_version, profile_model_version)
VALUES ($1,'asset','src-entry',80,'high',70,80,'v1','v1'), ($2,'asset','src-entry',50,'normal',60,80,'v1','v1')`,
		src, tgt); err != nil {
		t.Fatal(err)
	}
	// Finding and task links.
	var findingID int64
	if err := d.QueryRow(`INSERT INTO findings(vulnclass,name,severity,summary,status) VALUES('xss','Merge finding','high','summary','confirmed') RETURNING id`).Scan(&findingID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM findings WHERE id=$1`, findingID) })
	if _, err := d.Exec(`
INSERT INTO finding_asset_refs(finding_id, asset_ref_id) VALUES ($1,$2), ($1,$3)`, findingID, src, tgt); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTask("merge-test", "merge-test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO task_asset_refs(task_id, asset_ref_id, role) VALUES ($1,$2,'target'), ($1,$2,'related'), ($1,$3,'target')`,
		task.ID, src, tgt); err != nil {
		t.Fatal(err)
	}

	// Preview must not write.
	preview, err := store.MergePreview(ctx, AssetPlaneIntranet, scope, src, tgt)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !preview.DryRun || preview.Target.RefID != tgt || preview.Target.RefID != preview.RequestedTargetRefID {
		t.Fatalf("preview = %+v", preview)
	}
	var mergedAfterPreview bool
	if err := d.QueryRow(`SELECT merged_into_ref_id IS NOT NULL FROM asset_refs WHERE id=$1`, src).Scan(&mergedAfterPreview); err != nil {
		t.Fatal(err)
	}
	if mergedAfterPreview {
		t.Fatal("preview changed merged_into_ref_id")
	}
	var obsCountBefore int
	if err := d.QueryRow(`SELECT count(*) FROM asset_observations WHERE asset_ref_id=$1`, src).Scan(&obsCountBefore); err != nil {
		t.Fatal(err)
	}
	if obsCountBefore != 2 {
		t.Fatalf("preview moved observations: source rows = %d, want 2", obsCountBefore)
	}
	if len(preview.Tables) == 0 {
		t.Fatalf("preview tables empty: %+v", preview)
	}
	var hasConflict bool
	for _, table := range preview.Tables {
		for _, c := range table.Conflicts {
			if c.Field == "fqdn" || c.Field == "hostname" || c.Field == "operating_system" {
				hasConflict = true
			}
		}
	}
	if !hasConflict {
		t.Fatalf("preview did not report object field conflicts: %+v", preview.Tables)
	}

	// Validation errors.
	if _, err := store.Merge(ctx, AssetPlaneIntranet, scope, AssetMergeRequest{SourceRefID: src, TargetRefID: tgt}); !errors.Is(err, ErrAssetMergeReasonRequired) {
		t.Fatalf("missing reason err = %v, want reason_required", err)
	}
	if _, err := store.MergePreview(ctx, AssetPlaneIntranet, scope, tgt, tgt); !errors.Is(err, ErrAssetMergeSameRef) {
		t.Fatalf("same ref err = %v, want same_ref", err)
	}
	if _, err := store.MergePreview(ctx, AssetPlaneIntranet, scope, src, foreign); !errors.Is(err, ErrAssetPlaneNotFound) {
		t.Fatalf("cross-scope err = %v, want not found", err)
	}

	report, err := store.Merge(ctx, AssetPlaneIntranet, scope, AssetMergeRequest{
		SourceRefID: src, TargetRefID: tgt,
		FieldChoices: map[string]string{"fqdn": "source"},
		Reason:       "same host reported twice",
		Actor:        "tester",
	})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if report.DryRun || report.Target.RefID != tgt || report.Source.RefID != src {
		t.Fatalf("merge report = %+v", report)
	}

	// Source is marked, never deleted.
	var mergedInto int64
	var mergedBy string
	if err := d.QueryRow(`SELECT merged_into_ref_id, merged_by FROM asset_refs WHERE id=$1`, src).Scan(&mergedInto, &mergedBy); err != nil {
		t.Fatal(err)
	}
	if mergedInto != tgt || mergedBy != "tester" {
		t.Fatalf("source marker = (%d, %q), want (%d, tester)", mergedInto, mergedBy, tgt)
	}
	// Audit row.
	var auditCount int
	if err := d.QueryRow(`SELECT count(*) FROM asset_scope_audit WHERE action='asset_merge' AND entity_ref_id=$1 AND actor='tester'`, tgt).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("asset_merge audit rows = %d, want 1", auditCount)
	}
	// Lists, counts and overview exclude the merged ref; detail redirects.
	list, err := store.ListItems(AssetPlaneFilter{Plane: AssetPlaneIntranet, Owner: scope, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range list.Items {
		if item.RefID == src {
			t.Fatalf("merged ref %d still listed", src)
		}
	}
	if list.Total != 2 {
		t.Fatalf("list total = %d, want 2 (target + third)", list.Total)
	}
	overview, err := store.Overview(AssetPlaneIntranet, scope)
	if err != nil {
		t.Fatal(err)
	}
	if overview.Counts["host"] != 2 {
		t.Fatalf("overview host count = %d, want 2", overview.Counts["host"])
	}
	detail, err := store.Detail(AssetPlaneIntranet, scope, src)
	if err != nil {
		t.Fatalf("detail of merged ref: %v", err)
	}
	if detail.MergedFromRefID != src || detail.Item.RefID != tgt {
		t.Fatalf("redirected detail = from %d item %d, want from %d item %d", detail.MergedFromRefID, detail.Item.RefID, src, tgt)
	}

	// Object merge: union roles, fill missing workgroup, choice-driven fqdn, claim reprojection.
	var hostOS, hostWG, hostFQDN, roles string
	if err := d.QueryRow(`
SELECT operating_system, workgroup_name, fqdn, array_to_string(critical_roles, ',')
FROM intranet_hosts WHERE ref_id=$1`, tgt).Scan(&hostOS, &hostWG, &hostFQDN, &roles); err != nil {
		t.Fatal(err)
	}
	if hostOS != "Windows Server 2019 (claim)" {
		t.Fatalf("operating_system = %q, want claim winner", hostOS)
	}
	if hostWG != "WORKGROUP" {
		t.Fatalf("workgroup_name = %q, want filled from source", hostWG)
	}
	if hostFQDN != "SRC-HOST" {
		t.Fatalf("fqdn = %q, want source value from field_choices", hostFQDN)
	}
	if roles != "dc,member,web" {
		t.Fatalf("critical_roles = %q, want set_union dc,member,web", roles)
	}
	var srcHostRows int
	if err := d.QueryRow(`SELECT count(*) FROM intranet_hosts WHERE ref_id=$1`, src).Scan(&srcHostRows); err != nil {
		t.Fatal(err)
	}
	if srcHostRows != 0 {
		t.Fatalf("source object row remains: %d", srcHostRows)
	}

	// Observations merged onto target.
	var obsOnTarget int
	if err := d.QueryRow(`SELECT count(*) FROM asset_observations WHERE asset_ref_id=$1`, tgt).Scan(&obsOnTarget); err != nil {
		t.Fatal(err)
	}
	if obsOnTarget != 2 {
		t.Fatalf("target observations = %d, want 2 (merged smb + moved nmap)", obsOnTarget)
	}
	var obsConfidence float64
	var obsFirst, obsLast time.Time
	var obsEvidence string
	if err := d.QueryRow(`SELECT confidence, first_seen, last_seen, evidence::text FROM asset_observations WHERE asset_ref_id=$1 AND source_kind='smb'`, tgt).
		Scan(&obsConfidence, &obsFirst, &obsLast, &obsEvidence); err != nil {
		t.Fatal(err)
	}
	if obsConfidence != 0.9 || !obsFirst.Equal(base.Add(-3*time.Hour)) || !obsLast.Equal(base.Add(-time.Hour)) {
		t.Fatalf("merged observation = conf %v first %v last %v", obsConfidence, obsFirst, obsLast)
	}
	if !strings.Contains(obsEvidence, `"a": "tgt"`) || !strings.Contains(obsEvidence, `"b": "tgt"`) {
		t.Fatalf("merged observation evidence = %s, want target precedence", obsEvidence)
	}
	// Relations: self loop deleted, duplicate merged, inbound rewritten.
	var relCount int
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE from_ref_id=$1 OR to_ref_id=$1`, src).Scan(&relCount); err != nil {
		t.Fatal(err)
	}
	if relCount != 0 {
		t.Fatalf("relations still reference merged ref: %d", relCount)
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE from_ref_id=$1 AND to_ref_id=$1`, tgt).Scan(&relCount); err != nil {
		t.Fatal(err)
	}
	if relCount != 0 {
		t.Fatalf("self-loop relation survived: %d", relCount)
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE from_ref_id=$1 AND to_ref_id=$2 AND relation_kind='trusts'`, tgt, third).Scan(&relCount); err != nil {
		t.Fatal(err)
	}
	if relCount != 1 {
		t.Fatalf("duplicate trust relations = %d, want 1 merged row", relCount)
	}
	var trustConfidence float64
	if err := d.QueryRow(`SELECT confidence FROM asset_relations WHERE from_ref_id=$1 AND to_ref_id=$2 AND relation_kind='trusts'`, tgt, third).Scan(&trustConfidence); err != nil {
		t.Fatal(err)
	}
	if trustConfidence != 0.9 {
		t.Fatalf("merged trust relation confidence = %v, want 0.9", trustConfidence)
	}
	var inbound int
	if err := d.QueryRow(`SELECT count(*) FROM asset_relations WHERE from_ref_id=$1 AND to_ref_id=$2 AND relation_kind='can_reach'`, third, tgt).Scan(&inbound); err != nil {
		t.Fatal(err)
	}
	if inbound != 1 {
		t.Fatalf("inbound relation was not rewritten: %d", inbound)
	}
	// Identifiers: both source identifiers moved to the target.
	var movedIdent, sourceIdents int
	if err := d.QueryRow(`SELECT count(*) FROM asset_identifiers WHERE asset_ref_id=$1 AND status='active'`, tgt).Scan(&movedIdent); err != nil {
		t.Fatal(err)
	}
	if movedIdent != 3 {
		t.Fatalf("target identifiers = %d, want 3 (1 existing + 2 moved)", movedIdent)
	}
	if err := d.QueryRow(`SELECT count(*) FROM asset_identifiers WHERE asset_ref_id=$1`, src).Scan(&sourceIdents); err != nil {
		t.Fatal(err)
	}
	if sourceIdents != 0 {
		t.Fatalf("source identifiers remaining = %d, want 0", sourceIdents)
	}
	// Claims: losing target claim deleted, reprojection applied (checked via hostOS).
	var remainingClaims int
	if err := d.QueryRow(`SELECT count(*) FROM asset_field_claims WHERE asset_ref_id=$1`, src).Scan(&remainingClaims); err != nil {
		t.Fatal(err)
	}
	if remainingClaims != 0 {
		t.Fatalf("source claims remaining = %d, want 0", remainingClaims)
	}
	// Entry scores: higher score row wins on target.
	var scoreValue float64
	var scoreStatus string
	if err := d.QueryRow(`SELECT priority_score, score_status FROM asset_entry_scores WHERE asset_ref_id=$1 AND entry_kind='asset' AND entry_key='src-entry'`, tgt).
		Scan(&scoreValue, &scoreStatus); err != nil {
		t.Fatalf("merged entry score: %v", err)
	}
	if scoreValue != 80 {
		t.Fatalf("entry score = %v, want 80", scoreValue)
	}
	// 0121's invalidation trigger marks scores stale when the ref row is
	// touched; the handler itself marks them recompute_pending.
	if scoreStatus != "recompute_pending" && scoreStatus != "stale" {
		t.Fatalf("entry score status = %q, want stale or recompute_pending", scoreStatus)
	}
	// Finding and task links collapse onto target; task keeps both roles.
	var findingLinks, taskLinks int
	if err := d.QueryRow(`SELECT count(*) FROM finding_asset_refs WHERE finding_id=$1 AND asset_ref_id=$2`, findingID, tgt).Scan(&findingLinks); err != nil {
		t.Fatal(err)
	}
	if findingLinks != 1 {
		t.Fatalf("finding link = %d, want 1", findingLinks)
	}
	if err := d.QueryRow(`SELECT count(*) FROM task_asset_refs WHERE task_id=$1 AND asset_ref_id=$2`, task.ID, tgt).Scan(&taskLinks); err != nil {
		t.Fatal(err)
	}
	if taskLinks != 2 {
		t.Fatalf("task link roles = %d, want 2 (target + related)", taskLinks)
	}
	// Pending duplicate-suspect candidate is superseded by the merge.
	var candState string
	if err := d.QueryRow(`SELECT state FROM asset_candidates WHERE id=$1`, candID).Scan(&candState); err != nil {
		t.Fatal(err)
	}
	if candState != "superseded" {
		t.Fatalf("duplicate suspect candidate state = %q, want superseded", candState)
	}

	// Merging again is refused; kind mismatch is refused.
	if _, err := store.Merge(ctx, AssetPlaneIntranet, scope, AssetMergeRequest{SourceRefID: src, TargetRefID: tgt, Reason: "again", Actor: "tester"}); !errors.Is(err, ErrAssetMergeSourceMerged) {
		t.Fatalf("second merge err = %v, want source_already_merged", err)
	}
	if _, err := store.MergePreview(ctx, AssetPlaneIntranet, scope, tgt, src); !errors.Is(err, ErrAssetMergeCycle) {
		t.Fatalf("cycle err = %v, want target_cycle", err)
	}
	otherKind := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "ad_domain", "merge-domain", "corp.local")
	if _, err := d.Exec(`INSERT INTO ad_domains(ref_id, owner_scope_id, domain_key, fqdn, netbios, status) VALUES ($1,$2,'merge-domain','corp.local','CORP','active')`, otherKind, scope.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MergePreview(ctx, AssetPlaneIntranet, scope, third, otherKind); !errors.Is(err, ErrAssetMergeKindMismatch) {
		t.Fatalf("kind mismatch err = %v, want kind_mismatch", err)
	}
}

func TestAssetMergeTargetChainResolvesToRoot(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_merge_chain"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	store := d.AssetPlanes()
	_, scope := mergeTestCompany(t, d, "merge-chain")
	base := time.Now().UTC().Truncate(time.Second)
	a := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "chain-a", Hostname: "A", OS: "Linux", Seen: base})
	b := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "chain-b", Hostname: "B", OS: "Linux", Seen: base})
	c := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "chain-c", Hostname: "C", OS: "Linux", Seen: base})
	if _, err := store.Merge(ctx, AssetPlaneIntranet, scope, AssetMergeRequest{SourceRefID: b, TargetRefID: c, Reason: "fold b into c", Actor: "tester"}); err != nil {
		t.Fatal(err)
	}
	report, err := store.Merge(ctx, AssetPlaneIntranet, scope, AssetMergeRequest{SourceRefID: a, TargetRefID: b, Reason: "fold a into b's root", Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	if !report.ChainResolved || report.RequestedTargetRefID != c || report.RawTargetRefID != b {
		t.Fatalf("chain report = %+v, want resolved to %d", report, c)
	}
	var mergedInto int64
	if err := d.QueryRow(`SELECT merged_into_ref_id FROM asset_refs WHERE id=$1`, a).Scan(&mergedInto); err != nil {
		t.Fatal(err)
	}
	if mergedInto != c {
		t.Fatalf("a merged_into = %d, want %d", mergedInto, c)
	}
}

func TestAssetMergeCloudTenantCascadesIdentities(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_merge_cloud_cascade"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	store := d.AssetPlanes()
	_, scope := mergeTestCompany(t, d, "merge-cloud")
	base := time.Now().UTC().Truncate(time.Second)
	insertTenant := func(key, tenantID string) int64 {
		ref := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "aad_tenant", key, key)
		if _, err := d.Exec(`INSERT INTO cloud_tenants(ref_id, owner_scope_id, tenant_id, display_name, verified_domains, cloud_environment, service_provider, sync_status, first_seen, last_seen)
VALUES ($1,$2,$3,$4,'{}'::text[],'global','microsoft','ready',$5,$5)`, ref, scope.ID, tenantID, key, base); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	insertIdentity := func(tenantRef int64, key, objectID, upn string) int64 {
		ref := assetPlaneTestRef(t, d, scope.ID, AssetPlaneCloud, "identity_principal", key, key)
		if _, err := d.Exec(`INSERT INTO cloud_identities(ref_id, owner_scope_id, cloud_tenant_ref_id, object_id, identity_kind, origin, upn, display_name, status, first_seen, last_seen)
VALUES ($1,$2,$3,$4,'user','cloud',$5,$6,'active',$7,$7)`, ref, scope.ID, tenantRef, objectID, upn, key, base); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	t1 := insertTenant("cloud-tenant-1", "tenant-1")
	t2 := insertTenant("cloud-tenant-2", "tenant-2")
	i1 := insertIdentity(t1, "cloud-id-1", "object-shared", "shared@example.test")
	i2 := insertIdentity(t2, "cloud-id-2", "object-shared", "shared@example.test")
	if _, err := store.DetectDuplicateSuspects(ctx, AssetPlaneCloud, scope.ID); err != nil {
		t.Fatal(err)
	}
	var suspects int
	if err := d.QueryRow(`SELECT count(*) FROM asset_candidates WHERE owner_scope_id=$1 AND plane='cloud' AND state='pending' AND candidate_key LIKE 'candidate:duplicate_suspect:cloud_object_shared_external_id:%'`, scope.ID).Scan(&suspects); err != nil {
		t.Fatal(err)
	}
	if suspects == 0 {
		t.Fatal("cloud duplicate-suspect candidate was not written")
	}
	report, err := store.Merge(ctx, AssetPlaneCloud, scope, AssetMergeRequest{SourceRefID: t2, TargetRefID: t1, Reason: "same tenant", Actor: "tester"})
	if err != nil {
		t.Fatalf("merge tenants: %v", err)
	}
	var i2Into int64
	if err := d.QueryRow(`SELECT merged_into_ref_id FROM asset_refs WHERE id=$1`, i2).Scan(&i2Into); err != nil {
		t.Fatal(err)
	}
	if i2Into != i1 {
		t.Fatalf("identity cascade: i2 merged_into = %d, want %d", i2Into, i1)
	}
	var tenantRows, identityRows int
	if err := d.QueryRow(`SELECT count(*) FROM cloud_tenants WHERE ref_id=$1`, t2).Scan(&tenantRows); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM cloud_identities WHERE cloud_tenant_ref_id=$1`, t1).Scan(&identityRows); err != nil {
		t.Fatal(err)
	}
	if tenantRows != 0 || identityRows != 1 {
		t.Fatalf("after tenant merge: source tenant rows=%d, identities under target=%d", tenantRows, identityRows)
	}
	found := false
	for _, ref := range report.MergedRefs {
		if ref == i2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("merged refs = %v, want cascaded identity %d", report.MergedRefs, i2)
	}
}

func TestAssetMergeFailsClosedOnUnregisteredTable(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_merge_failclosed"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	store := d.AssetPlanes()
	_, scope := mergeTestCompany(t, d, "merge-failclosed")
	base := time.Now().UTC().Truncate(time.Second)
	a := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "fc-a", Hostname: "FC-A", OS: "Linux", Seen: base})
	b := insertMergeTestHost(t, d, scope.ID, mergeTestHost{Key: "fc-b", Hostname: "FC-B", OS: "Linux", Seen: base})
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS zz_merge_probe(id BIGSERIAL PRIMARY KEY, asset_ref_id BIGINT REFERENCES asset_refs(id) ON DELETE CASCADE)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DROP TABLE IF EXISTS zz_merge_probe`) })
	if _, err := d.Exec(`INSERT INTO zz_merge_probe(asset_ref_id) VALUES ($1)`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MergePreview(ctx, AssetPlaneIntranet, scope, a, b); !errors.Is(err, ErrAssetMergeUnsupportedTable) {
		t.Fatalf("preview with unknown table err = %v, want unsupported_table", err)
	}
	if _, err := store.Merge(ctx, AssetPlaneIntranet, scope, AssetMergeRequest{SourceRefID: a, TargetRefID: b, Reason: "should fail", Actor: "tester"}); !errors.Is(err, ErrAssetMergeUnsupportedTable) {
		t.Fatalf("merge with unknown table err = %v, want unsupported_table", err)
	}
	var still int64
	if err := d.QueryRow(`SELECT merged_into_ref_id FROM asset_refs WHERE id=$1`, a).Scan(&still); err == nil {
		t.Fatalf("merge wrote merged_into_ref_id=%d despite unsupported table", still)
	}
}
