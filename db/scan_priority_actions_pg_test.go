package db

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func TestScanWorkRecordsEntryPriorityActions(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	resetScanJobs(t, d)
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureEnginePacks(ScanEngineConfig{Image: "suncrow-scan-engine:test", Digest: "local-dev", AllowUnpinned: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}
	nodes, err := store.ListScanNodes(false)
	if err != nil {
		t.Fatal(err)
	}
	var local *scan.Node
	for i := range nodes {
		if nodes[i].Kind == scan.NodeKindLocal {
			local = &nodes[i]
		}
	}
	if local == nil {
		t.Fatal("local scan node missing")
	}
	instance := "priority-action-instance"
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "test",
	}); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("scan-priority-%d.example.com", suffix)
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name:          "scan-priority-action-test",
		TargetSource:  scan.TargetSourceManual,
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":[%q]}`, root)),
		NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}

	sub := "www." + root
	discovery := firstPendingWork(t, store, job.ID, "subfinder")
	claims, err := store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].WorkItem.ID != discovery.ID {
		t.Fatalf("discovery claim = %+v, want work %d", claims, discovery.ID)
	}
	discovery = claims[0].WorkItem
	subObs, _ := json.Marshal(scan.ObservationPayload{Asset: &ingest.Asset{Type: "subdomain", Domain: sub}})
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: discovery.ID, LeaseEpoch: discovery.LeaseEpoch, NodeInstanceID: instance,
		Engine: "subfinder", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "subdomain", AssetKey: sub, ObservedAt: time.Now().UTC(), Data: subObs, RecordHash: "priority-sub",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	websites := firstPendingWork(t, store, job.ID, "httpx")
	claims, err = store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].WorkItem.ID != websites.ID {
		t.Fatalf("website claim = %+v, want work %d", claims, websites.ID)
	}
	web := claims[0].WorkItem
	webURL := "https://" + sub + "/"
	webObs, _ := json.Marshal(scan.ObservationPayload{
		Asset: &ingest.Asset{Type: "service", URL: webURL, Technologies: []string{"nginx"}},
	})
	webResult, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: web.ID, LeaseEpoch: web.LeaseEpoch, NodeInstanceID: instance,
		Engine: "httpx", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "service", AssetKey: webURL, ObservedAt: time.Now().UTC(), Data: webObs, RecordHash: "priority-web",
			MatchContext: &scan.ObservationMatchContext{URL: webURL},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(webResult.AssetIDs) != 1 {
		t.Fatalf("web asset ids = %v", webResult.AssetIDs)
	}
	assetID := webResult.AssetIDs[0]
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_entry_action_log WHERE asset_id=$1`, assetID)
		_, _ = d.Exec(`DELETE FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID)
	})

	type actionRow struct {
		assetID     int64
		entryKind   string
		entryKey    string
		actionType  string
		result      string
		facts       int
		candidates  int
		evidenceRaw string
	}
	loadActions := func() []actionRow {
		t.Helper()
		rows, err := d.Query(`
SELECT asset_id, entry_kind, entry_key, action_type, result, new_fact_count, new_candidate_count, new_evidence_ids::text
FROM asset_entry_action_log
WHERE action_id LIKE $1
ORDER BY action_log_id`, fmt.Sprintf("scan-job:%d/run:%%", job.ID))
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := []actionRow{}
		for rows.Next() {
			var row actionRow
			if err := rows.Scan(&row.assetID, &row.entryKind, &row.entryKey, &row.actionType, &row.result,
				&row.facts, &row.candidates, &row.evidenceRaw); err != nil {
				t.Fatal(err)
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	wantKey := strings.ToLower(strings.TrimRight(webURL, "/"))
	actions := loadActions()
	var httpAction *actionRow
	for i := range actions {
		if actions[i].actionType == "refresh_http_observation" && actions[i].assetID == assetID {
			httpAction = &actions[i]
			break
		}
	}
	if httpAction == nil {
		t.Fatalf("missing HTTP entry action after httpx result: %+v", actions)
	}
	if httpAction.entryKind != "web_endpoint" || !strings.EqualFold(strings.TrimRight(httpAction.entryKey, "/"), wantKey) {
		t.Fatalf("http action entry = %s/%s, want web_endpoint/%s", httpAction.entryKind, httpAction.entryKey, wantKey)
	}
	if httpAction.result != "success" || httpAction.facts < 1 {
		t.Fatalf("http action result=%s facts=%d, want success with a new fact", httpAction.result, httpAction.facts)
	}
	var queueReasons string
	if err := d.QueryRow(`SELECT array_to_json(reasons)::text FROM asset_score_recompute_queue WHERE asset_id=$1`, assetID).
		Scan(&queueReasons); err != nil {
		t.Fatalf("action log did not enqueue a priority recompute: %v", err)
	}
	if !strings.Contains(queueReasons, "action_new_evidence") {
		t.Fatalf("recompute reasons = %s, want action_new_evidence", queueReasons)
	}

	nuclei := firstPendingWork(t, store, job.ID, "nuclei")
	claims, err = store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].WorkItem.ID != nuclei.ID {
		t.Fatalf("nuclei claim = %+v, want work %d", claims, nuclei.ID)
	}
	candWork := claims[0].WorkItem
	candObs, _ := json.Marshal(map[string]any{
		"candidate": map[string]any{
			"template_id": "priority-test-template", "severity": "high",
			"title": "priority action candidate", "category": "vulnerability",
		},
	})
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: candWork.ID, LeaseEpoch: candWork.LeaseEpoch, NodeInstanceID: instance,
		Engine: "nuclei", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "candidate", AssetKey: webURL, ObservedAt: time.Now().UTC(), Data: candObs, RecordHash: "priority-cand",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	actions = loadActions()
	var findingAction *actionRow
	for i := range actions {
		if actions[i].actionType == "review_finding_evidence" && actions[i].assetID == assetID {
			findingAction = &actions[i]
			break
		}
	}
	if findingAction == nil {
		t.Fatalf("missing finding entry action after nuclei result: %+v", actions)
	}
	if findingAction.entryKind != "web_endpoint" || !strings.EqualFold(strings.TrimRight(findingAction.entryKey, "/"), wantKey) {
		t.Fatalf("finding action entry = %s/%s, want web_endpoint/%s",
			findingAction.entryKind, findingAction.entryKey, wantKey)
	}
	if findingAction.result != "success" || findingAction.candidates != 1 {
		t.Fatalf("finding action result=%s candidates=%d, want success with one candidate",
			findingAction.result, findingAction.candidates)
	}
	var evidence []any
	if err := json.Unmarshal([]byte(findingAction.evidenceRaw), &evidence); err != nil {
		t.Fatalf("evidence ids = %s: %v", findingAction.evidenceRaw, err)
	}
	if len(evidence) != 1 {
		t.Fatalf("finding evidence ids = %s, want the candidate id", findingAction.evidenceRaw)
	}
}
