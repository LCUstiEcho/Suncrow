package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/edge"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func TestScanExecutionLeaseAndObservations(t *testing.T) {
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
	tmp := t.TempDir()
	token, err := store.EnsureLocalScanNode(tmp, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token == "" {
		t.Fatal("local node token is empty")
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
		t.Fatal("local node missing")
	}
	instance := "test-instance-1"
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
	local, err = store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if local.Status != scan.NodeStatusOnline {
		t.Fatalf("node status = %q", local.Status)
	}

	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("scan-%d.example.com", suffix)
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name:          "scan-execution-test",
		TargetSource:  scan.TargetSourceManual,
		Scope:         json.RawMessage(fmt.Sprintf(`{"root_domains":[%q]}`, root)),
		NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	job, err = store.StartScanJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != scan.JobStatusQueued && job.Status != scan.JobStatusRunning {
		t.Fatalf("started job status = %q", job.Status)
	}

	discovery := firstPendingWork(t, store, job.ID, "subfinder")
	claims, err := store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].WorkItem.ID != discovery.ID {
		t.Fatalf("claims = %+v, want work %d", claims, discovery.ID)
	}
	if claims[0].EnginePack == nil || claims[0].WorkItem.LeaseEpoch != discovery.LeaseEpoch+1 {
		t.Fatalf("claim did not include engine/epoch: %+v", claims[0])
	}
	discovery = claims[0].WorkItem

	sub := "www." + root
	obs, _ := json.Marshal(scan.ObservationPayload{Asset: &ingest.Asset{Type: "subdomain", Domain: sub}})
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: discovery.ID, LeaseEpoch: discovery.LeaseEpoch, NodeInstanceID: instance,
		Engine: "subfinder", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "subdomain", AssetKey: sub, ObservedAt: time.Now().UTC(), Data: obs, RecordHash: "hash-sub",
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
		t.Fatalf("website claim = %+v", claims)
	}
	web := claims[0].WorkItem
	webURL := "https://" + sub + "/"
	edgeEvidence := edge.Evidence{
		Provider: "Cloudflare", WAFProvider: "Cloudflare", Challenge: true,
		ChallengeKind: "Cloudflare managed challenge", AnycastLikely: true,
		Signals: []string{"header:cf-mitigated", "anycast:cf-ray"},
	}
	webObs, _ := json.Marshal(scan.ObservationPayload{
		Asset: &ingest.Asset{
			Type: "service", URL: webURL, Technologies: []string{"nginx"},
		},
		WebServer: "nginx", CDNName: "test-cdn", JARM: "test-jarm",
		EdgeEvidence: &edgeEvidence, Tags: []string{"edge:cloudflare", "waf-challenge"},
	})
	webResult, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: web.ID, LeaseEpoch: web.LeaseEpoch, NodeInstanceID: instance,
		Engine: "httpx", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "service", AssetKey: webURL, ObservedAt: time.Now().UTC(), Data: webObs, RecordHash: "hash-web",
			MatchContext: &scan.ObservationMatchContext{
				URL:             webURL,
				ResponseHeaders: map[string][]string{"Server": {"YAMAHA RTX1200"}},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(webResult.AssetIDs) != 1 {
		t.Fatalf("web asset ids = %v", webResult.AssetIDs)
	}
	var technologies string
	if err := d.QueryRow(`SELECT array_to_json(technologies)::text FROM assets WHERE id=$1`,
		webResult.AssetIDs[0]).Scan(&technologies); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(technologies, "YAMAHA-RTX1200") {
		t.Fatalf("technologies = %s, want YAMAHA-RTX1200", technologies)
	}
	var leaked bool
	if err := d.QueryRow(`SELECT EXISTS(
SELECT 1 FROM scan_observations WHERE job_id=$1 AND data::text LIKE '%YAMAHA%')`, job.ID).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked {
		t.Fatal("transient match context was written to observation history")
	}
	nuclei := firstPendingWork(t, store, job.ID, "nuclei")
	claims, err = store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].WorkItem.ID != nuclei.ID {
		t.Fatalf("nuclei claim = %+v", claims)
	}
	cand := claims[0].WorkItem
	candObs, _ := json.Marshal(map[string]any{
		"candidate": map[string]any{"template_id": "test-template", "severity": "high", "title": "test candidate", "category": "vulnerability"},
	})
	if _, err := store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: cand.ID, LeaseEpoch: cand.LeaseEpoch, NodeInstanceID: instance,
		Engine: "nuclei", Status: scan.RunStatusSucceeded,
		Observations: []scan.ScanObservation{{
			Kind: "candidate", AssetKey: webURL, ObservedAt: time.Now().UTC(), Data: candObs, RecordHash: "hash-cand",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	job, err = store.GetScanJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != scan.JobStatusCompleted {
		t.Fatalf("job status = %q, want completed", job.Status)
	}
	var finishEvents int
	if err := d.QueryRow(`SELECT count(*) FROM notification_events
WHERE kind='scan_job_finished' AND snapshot->>'job_id'=$1`, fmt.Sprint(job.ID)).Scan(&finishEvents); err != nil {
		t.Fatal(err)
	}
	if finishEvents != 1 {
		t.Fatalf("scan_job_finished events for job %d = %d, want 1", job.ID, finishEvents)
	}
	candidates, err := store.ListScanJobCandidates(job.ID, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].Title != "test candidate" {
		t.Fatalf("candidates = %+v", candidates)
	}
	observations, total, err := store.ListScanJobObservations(job.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(observations) != 3 {
		t.Fatalf("observations total=%d len=%d", total, len(observations))
	}
	filtered, filteredTotal, err := store.ListScanJobObservationsFiltered(job.ID, ScanObservationFilter{
		Kind: "service", Engine: "httpx", Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if filteredTotal != 1 || len(filtered) != 1 || filtered[0]["engine"] != "httpx" {
		t.Fatalf("filtered observations total=%d rows=%+v", filteredTotal, filtered)
	}
	multiEngine, multiTotal, err := store.ListScanJobObservationsFiltered(job.ID, ScanObservationFilter{
		Engine: "nuclei,httpx", Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if multiTotal != 2 || len(multiEngine) != 2 {
		t.Fatalf("multi-engine observations total=%d rows=%+v", multiTotal, multiEngine)
	}
	categorized, categoryTotal, err := store.ListScanJobObservationsFiltered(job.ID, ScanObservationFilter{
		Kind: "candidate", Category: "vulnerability", Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if categoryTotal != 1 || len(categorized) != 1 || categorized[0]["kind"] != "candidate" {
		t.Fatalf("category observations total=%d rows=%+v", categoryTotal, categorized)
	}
	matched, matchedTotal, err := store.ListScanJobObservationsFiltered(job.ID, ScanObservationFilter{
		Query: "test candidate", Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if matchedTotal != 1 || len(matched) != 1 || matched[0]["kind"] != "candidate" {
		t.Fatalf("query observations total=%d rows=%+v", matchedTotal, matched)
	}
	highestID, ok := observations[0]["id"].(int64)
	if !ok {
		t.Fatalf("observation id type = %T", observations[0]["id"])
	}
	after, afterTotal, err := store.ListScanJobObservationsFiltered(job.ID, ScanObservationFilter{
		SinceID: highestID, Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if afterTotal != 0 || len(after) != 0 {
		t.Fatalf("since_id observations total=%d rows=%+v", afterTotal, after)
	}
	var (
		webServer string
		cdnName   string
		jarm      string
		firstSeen time.Time
		extraRaw  []byte
		tagsRaw   []byte
	)
	if err := d.QueryRow(`SELECT web_server, cdn_name, jarm, first_seen, extra, array_to_json(tags)::text FROM assets WHERE url=$1 OR url=$2`,
		webURL, strings.TrimSuffix(webURL, "/")).
		Scan(&webServer, &cdnName, &jarm, &firstSeen, &extraRaw, &tagsRaw); err != nil {
		t.Fatal(err)
	}
	if webServer != "nginx" || cdnName != "test-cdn" || jarm != "test-jarm" || firstSeen.IsZero() {
		t.Fatalf("enrichment = %q %q %q %v", webServer, cdnName, jarm, firstSeen)
	}
	var extra map[string]any
	if err := json.Unmarshal(extraRaw, &extra); err != nil {
		t.Fatal(err)
	}
	if _, ok := extra["edge"].(map[string]any); !ok {
		t.Fatalf("edge evidence missing from asset extra: %s", extraRaw)
	}
	var tags []string
	if err := json.Unmarshal(tagsRaw, &tags); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tags, "edge:cloudflare") || !slices.Contains(tags, "waf-challenge") {
		t.Fatalf("tags = %v", tags)
	}
}

func TestScanClaimEgressPolicy(t *testing.T) {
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
		t.Fatal("local node missing")
	}
	node, err := store.UpdateScanNodeLabels(local.ID, json.RawMessage(`{"egress":"proxy-a","region":"hk"}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if got := scan.NodeEgressLabel(node.Labels); got != "proxy-a" {
		t.Fatalf("node egress = %q", got)
	}
	instance := "egress-instance"
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{
		InstanceID: instance, Status: scan.NodeStatusOnline, Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
	node, err = store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	root := fmt.Sprintf("egress-%d.example.com", time.Now().UnixNano())
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "scan-egress-test", TargetSource: scan.TargetSourceManual,
		Scope: json.RawMessage(fmt.Sprintf(`{"root_domains":[%q]}`, root)), NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	claims, err := store.ClaimScanWorkWithPolicy(node, instance, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].EgressLabel != "proxy-a" {
		t.Fatalf("claims = %+v", claims)
	}
	var runLabel string
	if err := d.QueryRow(`SELECT egress_label FROM scan_runs WHERE work_item_id=$1 ORDER BY id DESC LIMIT 1`, claims[0].WorkItem.ID).Scan(&runLabel); err != nil {
		t.Fatal(err)
	}
	if runLabel != "proxy-a" {
		t.Fatalf("run egress_label = %q", runLabel)
	}
	if _, err := store.UpdateScanNodeLabels(local.ID, json.RawMessage(`{}`), "test"); err != nil {
		t.Fatal(err)
	}
	node, err = store.GetScanNode(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimScanWorkWithPolicy(node, instance, 1, true); !errors.Is(err, ErrScanNodeEgressRequired) {
		t.Fatalf("direct claim err = %v, want ErrScanNodeEgressRequired", err)
	}
}

func firstPendingWork(t *testing.T, store *ScanStore, jobID int64, engine string) scan.WorkItem {
	t.Helper()
	items, err := store.ListScanJobWorkItems(jobID)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Engine == engine && it.State == scan.WorkItemStatusPending {
			return it
		}
	}
	t.Fatalf("no pending %s work item", engine)
	return scan.WorkItem{}
}

func TestScanResultRejectsStaleLease(t *testing.T) {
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
	nodes, _ := store.ListScanNodes(false)
	var local *scan.Node
	for i := range nodes {
		if nodes[i].Kind == scan.NodeKindLocal {
			local = &nodes[i]
		}
	}
	instance := "stale-instance"
	if _, err := store.HeartbeatScanNode(local.ID, scan.NodeHeartbeatRequest{InstanceID: instance, Status: scan.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	local, _ = store.GetScanNode(local.ID)
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "stale-test", TargetSource: scan.TargetSourceManual,
		Scope: json.RawMessage(`{"root_domains":["stale.example.com"]}`), NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	if _, err := store.StartScanJob(job.ID); err != nil {
		t.Fatal(err)
	}
	claims, err := store.ClaimScanWork(local, instance, 1)
	if err != nil {
		t.Fatal(err)
	}
	item := claims[0].WorkItem
	_, err = store.CompleteScanWorkForNode(local.ID, scan.ScanResultBatch{
		WorkItemID: item.ID, LeaseEpoch: item.LeaseEpoch + 1, NodeInstanceID: instance,
		Engine: item.Engine, Status: scan.RunStatusSucceeded,
	})
	if !errors.Is(err, ErrScanLeaseStale) {
		t.Fatalf("stale result err = %v", err)
	}
}

func TestStartScanJobWithNoMatchingTargetsFails(t *testing.T) {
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
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}
	// web-baseline starts from the root_domain discovery stage; a subdomain-only
	// scope leaves every stage without candidates.
	job, err := store.CreateScanJob(CreateScanJobReq{
		Name: "no-targets-test", TargetSource: scan.TargetSourceManual,
		Scope: json.RawMessage(`{"subdomains":["only-sub.example.com"]}`), NodePlacement: scan.NodePlacementLocalOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, job.ID) })
	started, err := store.StartScanJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.Status != scan.JobStatusFailed {
		t.Fatalf("started job status = %q, want %q (a job with no scan targets must not stick in queued)",
			started.Status, scan.JobStatusFailed)
	}
	if started.Error == "" {
		t.Fatal("failed job should explain that no scan targets matched")
	}
}
