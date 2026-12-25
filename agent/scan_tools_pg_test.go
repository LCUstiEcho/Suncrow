package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanAgentToolsPG(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	suffix := time.Now().UnixNano()
	root := fmt.Sprintf("ai-scan-%d.example.com", suffix)
	task, err := d.CreateTaskWithOptions("ai scan tools", root, db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_jobs WHERE task_id=$1`, task.ID)
		_ = d.DeleteTask(task.ID)
	})
	if _, err := d.Exec(`DELETE FROM task_scope WHERE task_id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
INSERT INTO task_scope(task_id, kind, domain, source, approved_by_operator)
VALUES ($1,'root_domain',$2,'manual',TRUE)`, task.ID, root); err != nil {
		t.Fatal(err)
	}
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureEnginePacks(db.ScanEngineConfig{Image: "suncrow-scan-engine:test", Digest: "local-dev", AllowUnpinned: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureLocalScanNode(t.TempDir(), 2, nil); err != nil {
		t.Fatal(err)
	}
	tsx := NewToolSet(d.Exploration(task.ExplorationID), "planner")
	tsx.SetTaskID(task.ID)
	tsx.SetAssetStore(d.Assets(), d.Companies())

	create := tsx.createScanJobTool()
	in, _ := json.Marshal(map[string]any{"scope": map[string]any{"root_domains": []string{root}}, "name": "agent one-shot"})
	res, err := create.Call(context.Background(), in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("create_scan_job: %s", res.Flatten())
	}
	var created map[string]any
	if err := json.Unmarshal([]byte(res.Flatten()), &created); err != nil {
		t.Fatal(err)
	}
	jobObj, _ := created["job"].(map[string]any)
	jobID := int64(jobObj["id"].(float64))
	if jobObj["target_source"] != scan.TargetSourceAI || jobObj["origin"] != scan.OriginManual {
		t.Fatalf("created job = %+v", jobObj)
	}
	if tid, _ := jobObj["task_id"].(float64); int64(tid) != task.ID {
		t.Fatalf("task_id = %v, want %d", jobObj["task_id"], task.ID)
	}
	if created["terminal"] != false || created["work_item_count"] == nil {
		t.Fatalf("create summary = %+v", created)
	}

	status := tsx.getScanStatusTool()
	in, _ = json.Marshal(map[string]any{"job_id": jobID})
	res, err = status.Call(context.Background(), in, nil)
	if err != nil || res.IsError {
		t.Fatalf("get_scan_status: %v %s", err, res.Flatten())
	}
	var statusOut map[string]any
	_ = json.Unmarshal([]byte(res.Flatten()), &statusOut)
	if statusOut["terminal"] != false {
		t.Fatalf("fresh job status = %+v", statusOut)
	}
	if steps, _ := statusOut["steps"].([]any); len(steps) != 3 {
		t.Fatalf("steps = %+v", statusOut["steps"])
	}

	results := tsx.listScanResultsTool()
	in, _ = json.Marshal(map[string]any{"job_id": jobID, "limit": 10})
	res, err = results.Call(context.Background(), in, nil)
	if err != nil || res.IsError {
		t.Fatalf("list_scan_results: %v %s", err, res.Flatten())
	}
	var resultsOut map[string]any
	_ = json.Unmarshal([]byte(res.Flatten()), &resultsOut)
	if resultsOut["observations_total"] != 0.0 || resultsOut["candidates_total"] != 0.0 {
		t.Fatalf("empty results = %+v", resultsOut)
	}

	// A job outside this task is not readable through the agent tools.
	other, err := store.CreateScanJob(db.CreateScanJobReq{
		Name: "other task", TargetSource: scan.TargetSourceAI,
		Scope: json.RawMessage(fmt.Sprintf(`{"root_domains":[%q]}`, root)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, other.ID) })
	in, _ = json.Marshal(map[string]any{"job_id": other.ID})
	res, _ = status.Call(context.Background(), in, nil)
	if !res.IsError {
		t.Fatalf("cross-task job readable: %s", res.Flatten())
	}

	// Mark the job terminal and read it twice: exactly one summary fact appears.
	if _, err := d.Exec(`UPDATE scan_jobs SET status='completed', finished_at=now() WHERE id=$1`, jobID); err != nil {
		t.Fatal(err)
	}
	in, _ = json.Marshal(map[string]any{"job_id": jobID})
	for i := 0; i < 2; i++ {
		res, err = status.Call(context.Background(), in, nil)
		if err != nil || res.IsError {
			t.Fatalf("terminal status: %v %s", err, res.Flatten())
		}
	}
	var facts int
	if err := d.QueryRow(`
SELECT count(*) FROM exploration_nodes
WHERE exploration_id=$1 AND kind='fact' AND payload->>'scan_job_id'=$2`,
		task.ExplorationID, fmt.Sprint(jobID)).Scan(&facts); err != nil {
		t.Fatal(err)
	}
	if facts != 1 {
		t.Fatalf("scan summary facts = %d, want 1", facts)
	}
}

func TestListScanProfilesToolPG(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	store := d.Scans()
	if err := store.EnsureBuiltinProfiles(); err != nil {
		t.Fatal(err)
	}
	tsx := NewToolSet(d.Exploration(0), "planner")
	tsx.SetAssetStore(d.Assets(), d.Companies())
	tool := tsx.listScanProfilesTool()
	call := func() []map[string]any {
		t.Helper()
		res, err := tool.Call(context.Background(), json.RawMessage(`{}`), nil)
		if err != nil || res.IsError {
			t.Fatalf("list_scan_profiles: %v %s", err, res.Flatten())
		}
		var out struct {
			Count    int              `json:"count"`
			Profiles []map[string]any `json:"profiles"`
		}
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatal(err)
		}
		if out.Count != len(out.Profiles) {
			t.Fatalf("count=%d, len=%d", out.Count, len(out.Profiles))
		}
		return out.Profiles
	}
	profiles := call()
	byName := map[string]map[string]any{}
	for _, p := range profiles {
		name, _ := p["name"].(string)
		if name == "" {
			t.Fatalf("profile without a name: %+v", p)
		}
		if _, dup := byName[name]; dup {
			t.Fatalf("profile name %q listed more than once", name)
		}
		byName[name] = p
		if id, _ := p["id"].(float64); id <= 0 {
			t.Errorf("profile %q id = %v", name, p["id"])
		}
		if desc, _ := p["description"].(string); desc == "" {
			t.Errorf("profile %q has no description", name)
		}
		if engines, _ := p["engines"].([]any); len(engines) == 0 {
			t.Errorf("profile %q lists no engines", name)
		}
	}
	for _, want := range []string{"web-baseline", "web-full", "web-api", "port-nse"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("built-in profile %q not listed", want)
		}
	}
	if base := byName["web-baseline"]; base["default"] != true {
		t.Errorf("web-baseline default = %v, want true", base["default"])
	}

	// Profiles are versioned rows: only the latest ENABLED version per name is
	// listed, and a profile with every version disabled is hidden entirely.
	all, err := store.ListScanProfiles()
	if err != nil {
		t.Fatal(err)
	}
	var def json.RawMessage
	for _, p := range all {
		if p.Name == "web-baseline" {
			def = p.Definition
			break
		}
	}
	if len(def) == 0 {
		t.Fatal("web-baseline definition not found")
	}
	suffix := time.Now().UnixNano()
	versioned := fmt.Sprintf("agent-list-versioned-%d", suffix)
	disabledName := fmt.Sprintf("agent-list-disabled-%d", suffix)
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_profiles WHERE name IN ($1, $2)`, versioned, disabledName)
	})
	for i, enabled := range []bool{true, true, false} {
		if _, err := store.CreateScanProfile(db.CreateScanProfileReq{
			Name: versioned, Description: fmt.Sprintf("v%d", i+1), Definition: def, Enabled: enabled,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateScanProfile(db.CreateScanProfileReq{
		Name: disabledName, Description: "disabled only", Definition: def, Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}
	hits, gotVersion := 0, 0.0
	disabledListed := false
	for _, p := range call() {
		if p["name"] == versioned {
			hits++
			gotVersion, _ = p["version"].(float64)
		}
		if p["name"] == disabledName {
			disabledListed = true
		}
	}
	if hits != 1 || gotVersion != 2 {
		t.Fatalf("versioned profile hits=%d version=%v, want 1 hit at version 2", hits, gotVersion)
	}
	if disabledListed {
		t.Fatal("fully disabled profile must not be listed")
	}
}
