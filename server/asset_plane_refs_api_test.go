package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetPlaneRefsAPIAndBroadcastLinksPG(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("refs-api-%d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := d.AssetPlanes().ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	var refID int64
	if err := d.QueryRow(`
INSERT INTO asset_refs(owner_scope_id, plane, kind, ref_key, display_name)
VALUES ($1,'intranet','host',$2,'DC01') RETURNING id`,
		scope.ID, fmt.Sprintf("refs-api-host-%d", stamp)).Scan(&refID); err != nil {
		t.Fatal(err)
	}

	task, err := d.CreateTaskWithOptions("refs api task", "test", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	store := d.Exploration(task.ExplorationID)
	intentID, err := store.AddNodeWithAssetRefs(db.KindIntent,
		map[string]any{"summary": "test the internal host"}, 5, "open", "test", nil, []int64{refID})
	if err != nil {
		t.Fatal(err)
	}
	factID, err := store.AddNodeWithAssetRefs(db.KindFact,
		map[string]any{"summary": "internal host is reachable"}, 5, "confirmed", "test", nil, []int64{refID})
	if err != nil {
		t.Fatal(err)
	}
	hintID, err := store.AddNodeWithAssetRefs(db.KindHint,
		map[string]any{"text": "pivot through the internal host"}, 0, "active", "test", nil, []int64{refID})
	if err != nil {
		t.Fatal(err)
	}

	mgr := &Manager{
		pg:     d,
		assets: d.Assets(),
		tasks: map[string]*Task{
			fmt.Sprint(task.ID): {
				ID:    fmt.Sprint(task.ID),
				ExpID: task.ExplorationID,
				Store: store,
			},
		},
	}
	s := &Server{m: mgr, jwtKey: []byte("asset-plane-refs-api-test-key")}
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	bad := get("/api/tasks/" + fmt.Sprint(task.ID) + "/asset-refs")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("missing asset_id/ref_id: %d %s", bad.Code, bad.Body)
	}
	refsResp := get(fmt.Sprintf("/api/tasks/%d/asset-refs?ref_id=%d", task.ID, refID))
	if refsResp.Code != http.StatusOK {
		t.Fatalf("asset-refs: %d %s", refsResp.Code, refsResp.Body)
	}
	var refsBody struct {
		Intents  []CoverageAssetRefDTO `json:"intents"`
		Facts    []CoverageAssetRefDTO `json:"facts"`
		Findings []CoverageAssetRefDTO `json:"findings"`
	}
	if err := json.Unmarshal(refsResp.Body.Bytes(), &refsBody); err != nil {
		t.Fatal(err)
	}
	if len(refsBody.Intents) != 1 || refsBody.Intents[0].ID != intentID ||
		len(refsBody.Facts) != 1 || refsBody.Facts[0].ID != factID {
		t.Fatalf("asset-refs payload = %s", refsResp.Body)
	}

	boardResp := get(fmt.Sprintf("/api/exploration/nodes?task=%d&size=50", task.ID))
	if boardResp.Code != http.StatusOK {
		t.Fatalf("exploration nodes: %d %s", boardResp.Code, boardResp.Body)
	}
	var board struct {
		Items     []TaskNodeDTO            `json:"items"`
		AssetRefs map[string][]AssetRefDTO `json:"asset_refs"`
	}
	if err := json.Unmarshal(boardResp.Body.Bytes(), &board); err != nil {
		t.Fatal(err)
	}
	for _, nodeID := range []int64{intentID, factID, hintID} {
		items := board.AssetRefs[fmt.Sprint(nodeID)]
		if len(items) != 1 || items[0].RefID != fmt.Sprint(refID) ||
			items[0].Plane != db.AssetPlaneIntranet || items[0].Kind != "host" || items[0].Name != "DC01" {
			t.Fatalf("node %d asset_refs = %+v; board=%s", nodeID, items, boardResp.Body)
		}
	}
}
