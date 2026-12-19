package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func parityTestCompany(t *testing.T, d *db.DB, label string) (int64, db.AssetOwnerScope) {
	t.Helper()
	id, _, err := d.Companies().UpsertCompany(fmt.Sprintf("%s-%d", label, time.Now().UnixNano()), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(id, true) })
	scope, err := d.AssetPlanes().ResolveOwnerScope("", id, false)
	if err != nil {
		t.Fatal(err)
	}
	return id, scope
}

func refIDsFromPlaneItems(items []db.AssetPlaneItem) []int64 {
	out := make([]int64, 0, len(items))
	for _, item := range items {
		out = append(out, item.RefID)
	}
	return out
}

func assetIDsFromAssets(assets []*db.Asset) []int64 {
	out := make([]int64, 0, len(assets))
	for _, asset := range assets {
		out = append(out, asset.ID)
	}
	return out
}

func TestSearchAssetPlaneUsesSharedNormalizationPG(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	stamp := time.Now().UnixNano()
	now := time.Now().UTC()

	companyA, scopeA := parityTestCompany(t, d, "agent-plane-parity-a")
	companyB, scopeB := parityTestCompany(t, d, "agent-plane-parity-b")
	task, err := d.CreateTaskWithOptions("plane parity", "parity scope", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, company_id, approved_by_operator, source)
VALUES ($1, 'company', $2, true, 'manual')`, task.ID, companyA); err != nil {
		t.Fatal(err)
	}

	insertHost := func(scopeID int64, key, name string, lastSeen time.Time, missing []string, tags []string) int64 {
		t.Helper()
		ref := insertAgentPlaneHost(t, d, scopeID, key, name, `{}`)
		if _, err := d.Exec(`UPDATE intranet_hosts SET last_seen=$2, missing_fields=$3::text[] WHERE ref_id=$1`,
			ref, lastSeen, marshalStringArrayForAgentTest(missing)); err != nil {
			t.Fatalf("update host %s: %v", key, err)
		}
		if _, err := d.Exec(`UPDATE asset_refs SET last_seen=$2, tags=$3::text[] WHERE id=$1`,
			ref, lastSeen, marshalStringArrayForAgentTest(tags)); err != nil {
			t.Fatalf("update ref %s: %v", key, err)
		}
		return ref
	}
	hostStale := insertHost(scopeA.ID, fmt.Sprintf("parity-stale-%d", stamp), "PARITY-STALE", now.Add(-40*24*time.Hour), []string{"fqdn", "os"}, []string{"prod"})
	hostActive := insertHost(scopeA.ID, fmt.Sprintf("parity-active-%d", stamp), "PARITY-ACTIVE", now.Add(-time.Hour), nil, nil)
	hostArchived := insertHost(scopeA.ID, fmt.Sprintf("parity-archived-%d", stamp), "PARITY-ARCHIVED", now, nil, nil)
	hostOther := insertHost(scopeB.ID, fmt.Sprintf("parity-other-%d", stamp), "PARITY-OTHER", now, nil, nil)
	if _, err := d.Exec(`UPDATE asset_refs SET archived_at=now(), archived_by='parity', archive_reason='parity test' WHERE id=$1`, hostArchived); err != nil {
		t.Fatal(err)
	}
	// One visible relation on the stale host and one on the active host.
	if _, err := d.Exec(`
INSERT INTO asset_relations(owner_scope_id, from_ref_id, to_ref_id, relation_kind, direction, confidence, state, source_kind, source_id)
VALUES ($1, $2, $3, 'member_of', 'directed', 0.9, 'observed', 'parity-test', $4)`,
		scopeA.ID, hostStale, hostActive, fmt.Sprintf("parity-rel-%d", stamp)); err != nil {
		t.Fatal(err)
	}

	tools := NewToolSet(nil, "worker")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(d.Assets(), d.Companies())
	store := d.AssetPlanes()

	compare := func(arg string, filter db.AssetPlaneFilter) []int64 {
		t.Helper()
		out := callGuardTool(t, tools.searchAssetPlane(), arg)
		if out.IsError {
			t.Fatalf("search_asset_plane %s failed: %s", arg, out.Flatten())
		}
		var got struct {
			Total int                 `json:"total"`
			Items []db.AssetPlaneItem `json:"items"`
		}
		if err := json.Unmarshal([]byte(out.Flatten()), &got); err != nil {
			t.Fatalf("decode search result: %v (%s)", err, out.Flatten())
		}
		filter.Plane = db.AssetPlaneIntranet
		filter.Owner = scopeA
		want, err := store.ListItems(filter)
		if err != nil {
			t.Fatalf("ListItems(%+v): %v", filter, err)
		}
		gotIDs, wantIDs := refIDsFromPlaneItems(got.Items), refIDsFromPlaneItems(want.Items)
		if fmt.Sprint(gotIDs) != fmt.Sprint(wantIDs) || got.Total != want.Total {
			t.Fatalf("agent %s = %v (total %d), HTTP-equivalent = %v (total %d)", arg, gotIDs, got.Total, wantIDs, want.Total)
		}
		return gotIDs
	}

	baseline := compare(`{"plane":"intranet"}`, db.AssetPlaneFilter{})
	if len(baseline) != 2 {
		t.Fatalf("baseline = %v, want 2 live hosts (archived and other company excluded)", baseline)
	}
	for _, id := range baseline {
		if id == hostArchived || id == hostOther {
			t.Fatalf("baseline leaked archived/out-of-scope host %d: %v", id, baseline)
		}
	}
	compare(`{"plane":"intranet","sort":"last_seen","order":"asc"}`, db.AssetPlaneFilter{Sort: "last_seen", Order: "asc"})
	compare(`{"plane":"intranet","sort":"name","order":"asc"}`, db.AssetPlaneFilter{Sort: "name", Order: "asc"})
	stale := compare(`{"plane":"intranet","freshness":"stale"}`, db.AssetPlaneFilter{Freshness: "stale"})
	if fmt.Sprint(stale) != fmt.Sprint([]int64{hostStale}) {
		t.Fatalf("freshness=stale = %v, want [%d]", stale, hostStale)
	}
	active := compare(`{"plane":"intranet","freshness":"active"}`, db.AssetPlaneFilter{Freshness: "active"})
	if fmt.Sprint(active) != fmt.Sprint([]int64{hostActive}) {
		t.Fatalf("freshness=active = %v, want [%d]", active, hostActive)
	}
	tagged := compare(`{"plane":"intranet","tag":"prod"}`, db.AssetPlaneFilter{Tag: "prod"})
	if fmt.Sprint(tagged) != fmt.Sprint([]int64{hostStale}) {
		t.Fatalf("tag=prod = %v, want [%d]", tagged, hostStale)
	}
	related := compare(`{"plane":"intranet","relation_kind":"member_of"}`, db.AssetPlaneFilter{RelationKind: "member_of"})
	if fmt.Sprint(related) != fmt.Sprint([]int64{hostActive, hostStale}) {
		t.Fatalf("relation_kind=member_of = %v, want [%d %d] (both relation endpoints)", related, hostActive, hostStale)
	}
	withRelation := true
	withRel := compare(`{"plane":"intranet","has_relation":true}`, db.AssetPlaneFilter{HasRelation: &withRelation})
	if fmt.Sprint(withRel) != fmt.Sprint([]int64{hostActive, hostStale}) {
		t.Fatalf("has_relation=true = %v, want [%d %d]", withRel, hostActive, hostStale)
	}
	withoutRelation := false
	noRel := compare(`{"plane":"intranet","has_relation":false}`, db.AssetPlaneFilter{HasRelation: &withoutRelation})
	if len(noRel) != 0 {
		t.Fatalf("has_relation=false = %v, want none", noRel)
	}
	for _, arg := range []string{
		`{"plane":"intranet","sort":"bogus"}`,
		`{"plane":"intranet","order":"sideways"}`,
		`{"plane":"intranet","freshness":"ancient"}`,
		`{"plane":"intranet","relation_kind":"evil_kind"}`,
		fmt.Sprintf(`{"plane":"intranet","tag":"%s"}`, strings.Repeat("t", 80)),
		fmt.Sprintf(`{"plane":"intranet","company_id":%d}`, companyB),
	} {
		out := callGuardTool(t, tools.searchAssetPlane(), arg)
		if !out.IsError {
			t.Fatalf("search_asset_plane %s should have been rejected: %s", arg, out.Flatten())
		}
	}
}

func marshalStringArrayForAgentTest(values []string) string {
	return "{" + strings.Join(values, ",") + "}"
}

func TestListAssetsUsesSharedNormalizationPG(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	stamp := time.Now().UnixNano()
	now := time.Now().UTC()
	marker := fmt.Sprintf("parity-%d", stamp)

	companyA, _ := parityTestCompany(t, d, "agent-asset-parity-a")
	companyB, _ := parityTestCompany(t, d, "agent-asset-parity-b")
	task, err := d.CreateTaskWithOptions("asset parity", "parity scope", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, company_id, approved_by_operator, source)
VALUES ($1, 'company', $2, true, 'manual')`, task.ID, companyA); err != nil {
		t.Fatal(err)
	}

	insertAsset := func(company int64, suffix string, lastSeen time.Time, tags []string) int64 {
		t.Helper()
		var id int64
		if err := d.QueryRow(`INSERT INTO assets(type, domain, root_domain, company_id, last_seen, tags)
VALUES ('subdomain', $1, $1, $2, $3, $4::text[]) RETURNING id`,
			suffix+"."+marker+".test", company, lastSeen, marshalStringArrayForAgentTest(tags)).Scan(&id); err != nil {
			t.Fatalf("insert asset %s: %v", suffix, err)
		}
		return id
	}
	assetStale := insertAsset(companyA, "stale", now.Add(-50*24*time.Hour), []string{"web"})
	assetActive := insertAsset(companyA, "active", now.Add(-time.Hour), nil)
	assetArchived := insertAsset(companyA, "archived", now, []string{"web"})
	if _, err := d.Exec(`UPDATE asset_refs SET archived_at=now(), archived_by='parity', archive_reason='parity test'
WHERE plane='external' AND local_id=$1`, assetArchived); err != nil {
		t.Fatal(err)
	}
	assetOther := insertAsset(companyB, "other", now, nil)
	_ = assetOther

	tools := NewToolSet(nil, "worker")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(d.Assets(), d.Companies())
	dsl := "domain=" + marker

	compare := func(arg string, sort db.AssetSort, filter db.AssetListFilter) []int64 {
		t.Helper()
		out := callGuardTool(t, tools.listAssets(), arg)
		if out.IsError {
			t.Fatalf("list_assets %s failed: %s", arg, out.Flatten())
		}
		var got struct {
			Count  int        `json:"count"`
			Assets []db.Asset `json:"assets"`
		}
		if err := json.Unmarshal([]byte(out.Flatten()), &got); err != nil {
			t.Fatalf("decode list_assets: %v (%s)", err, out.Flatten())
		}
		want, err := d.Assets().QueryDSLInScopeSorted(dsl, "", task.ID, 10, 0, sort, filter)
		if err != nil {
			t.Fatalf("QueryDSLInScopeSorted: %v", err)
		}
		gotIDs, wantIDs := assetIDsFromAssetsPtr(got.Assets), assetIDsFromAssets(want)
		if fmt.Sprint(gotIDs) != fmt.Sprint(wantIDs) || got.Count != len(wantIDs) {
			t.Fatalf("agent %s = %v, HTTP-equivalent = %v", arg, gotIDs, wantIDs)
		}
		return gotIDs
	}

	baselineArg := fmt.Sprintf(`{"dsl":%q,"limit":10}`, dsl)
	baseline := compare(baselineArg, db.DefaultAssetSort(), db.AssetListFilter{})
	if fmt.Sprint(baseline) != fmt.Sprint([]int64{assetActive, assetStale}) {
		t.Fatalf("baseline = %v, want [%d %d] (newest first, archived and other company excluded)", baseline, assetActive, assetStale)
	}
	for _, id := range baseline {
		if id == assetArchived || id == assetOther {
			t.Fatalf("baseline leaked archived/out-of-scope asset %d: %v", id, baseline)
		}
	}
	legacy, err := d.Assets().QueryDSLInScope(dsl, "", task.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(assetIDsFromAssets(legacy)) != fmt.Sprint(baseline) {
		t.Fatalf("default list_assets behavior drifted from QueryDSLInScope: %v vs %v", baseline, assetIDsFromAssets(legacy))
	}
	compare(fmt.Sprintf(`{"dsl":%q,"sort":"last_seen","order":"asc"}`, dsl),
		db.AssetSort{Field: db.AssetSortLastSeen, Desc: false}, db.AssetListFilter{})
	compare(fmt.Sprintf(`{"dsl":%q,"sort":"priority"}`, dsl),
		db.AssetSort{Field: db.AssetSortPriority, Desc: true}, db.AssetListFilter{})
	stale := compare(fmt.Sprintf(`{"dsl":%q,"freshness":"stale"}`, dsl),
		db.DefaultAssetSort(), db.AssetListFilter{Freshness: "stale"})
	if fmt.Sprint(stale) != fmt.Sprint([]int64{assetStale}) {
		t.Fatalf("freshness=stale = %v, want [%d]", stale, assetStale)
	}
	tagged := compare(fmt.Sprintf(`{"dsl":%q,"tag":"web"}`, dsl),
		db.DefaultAssetSort(), db.AssetListFilter{Tag: "web"})
	if fmt.Sprint(tagged) != fmt.Sprint([]int64{assetStale}) {
		t.Fatalf("tag=web = %v, want [%d] (archived tagged asset excluded)", tagged, assetStale)
	}
	scored := true
	scoredOut := compare(fmt.Sprintf(`{"dsl":%q,"scored":true}`, dsl),
		db.DefaultAssetSort(), db.AssetListFilter{Scored: &scored})
	if len(scoredOut) != 0 {
		t.Fatalf("scored=true = %v, want none without stored scores", scoredOut)
	}
	compare(fmt.Sprintf(`{"dsl":%q,"priority_band":"high"}`, dsl),
		db.DefaultAssetSort(), db.AssetListFilter{PriorityBand: "high"})

	for _, tc := range []struct {
		arg  string
		want string
	}{
		{`{"limit":10}`, "dsl must not be empty"},
		{fmt.Sprintf(`{"dsl":%q,"sort":"priority","order":"asc"}`, dsl), "invalid_order"},
		{fmt.Sprintf(`{"dsl":%q,"sort":"bogus"}`, dsl), "invalid_sort"},
		{fmt.Sprintf(`{"dsl":%q,"priority_band":"urgent"}`, dsl), "invalid_priority_band"},
		{fmt.Sprintf(`{"dsl":%q,"freshness":"ancient"}`, dsl), "invalid_freshness"},
		{fmt.Sprintf(`{"dsl":%q,"tag":"%s"}`, dsl, strings.Repeat("t", 80)), "invalid_tag"},
	} {
		out := callGuardTool(t, tools.listAssets(), tc.arg)
		if !out.IsError || !strings.Contains(out.Flatten(), tc.want) {
			t.Fatalf("list_assets %s = %s, want error containing %q", tc.arg, out.Flatten(), tc.want)
		}
	}
}

func assetIDsFromAssetsPtr(assets []db.Asset) []int64 {
	out := make([]int64, 0, len(assets))
	for _, asset := range assets {
		out = append(out, asset.ID)
	}
	return out
}
