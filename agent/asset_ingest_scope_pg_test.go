package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
)

func newAgentScopeTestCompany(t *testing.T, d *db.DB, label string) int64 {
	t.Helper()
	name := fmt.Sprintf("%s %d", label, time.Now().UnixNano())
	id, _, err := d.Companies().UpsertCompany(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(id, true) })
	return id
}

func newAgentScopeTestTask(t *testing.T, d *db.DB, label string, companyIDs ...int64) *db.Task {
	t.Helper()
	task, err := d.CreateTaskWithOptions(
		fmt.Sprintf("%s %d", label, time.Now().UnixNano()), "goal", db.TaskCreateOptions{CompanyIDs: companyIDs})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	return task
}

func newAgentScopeTestToolSet(t *testing.T, d *db.DB, task *db.Task) *ToolSet {
	t.Helper()
	ts := NewToolSet(d.Exploration(task.ExplorationID), "worker-1")
	ts.SetTaskID(task.ID)
	ts.SetAssetStore(d.Assets(), d.Companies())
	return ts
}

func callInsertAssetsRaw(t *testing.T, ts *ToolSet, payload any) (map[string]any, actool.Result) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ts.insertAssets().Call(context.Background(), raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if !res.IsError {
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatalf("unmarshal insert_assets result: %v raw=%s", err, res.Flatten())
		}
	}
	return out, res
}

func insertAssetsErrorCount(out map[string]any) int {
	if out == nil {
		return 0
	}
	errs, _ := out["errors"].([]any)
	return len(errs)
}

func countRows(t *testing.T, d *db.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count query: %v", err)
	}
	return n
}

// TestInsertAssetsCompanyScopePG pins the operator-approved company boundary of
// the external insert_assets compatibility tool: a single approved company is
// injected, multiple approved companies require an explicit in-scope company_id,
// explicit out-of-scope ids are refused, and a task without approved companies
// keeps the legacy external unassigned path while still refusing explicit ids.
func TestInsertAssetsCompanyScopePG(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	stamp := fmt.Sprintf("%d", time.Now().UnixNano())

	companyA := newAgentScopeTestCompany(t, d, "Insert Scope A")
	companyB := newAgentScopeTestCompany(t, d, "Insert Scope B")
	single := newAgentScopeTestTask(t, d, "insert-scope-single", companyA)
	multi := newAgentScopeTestTask(t, d, "insert-scope-multi", companyA, companyB)
	unscoped := newAgentScopeTestTask(t, d, "insert-scope-none")

	assetCompany := func(domain string) (int64, string) {
		t.Helper()
		var companyID int64
		var source string
		if err := d.QueryRow(`
SELECT COALESCE(company_id, 0), COALESCE(company_source, '')
FROM assets WHERE type='root_domain' AND domain=$1`, domain).Scan(&companyID, &source); err != nil {
			t.Fatalf("query asset company for %s: %v", domain, err)
		}
		return companyID, source
	}

	t.Run("single approved company is injected", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, single)
		domain := "single-" + stamp + ".test"
		out, res := callInsertAssetsRaw(t, ts, map[string]any{
			"assets": []any{map[string]any{"type": "root_domain", "domain": domain}},
		})
		if res.IsError || insertAssetsErrorCount(out) != 0 {
			t.Fatalf("insert_assets with one approved company: %s", res.Flatten())
		}
		if id, source := assetCompany(domain); id != companyA || source != "explicit" {
			t.Fatalf("single-company asset owner = %d/%q, want %d/explicit", id, source, companyA)
		}
		if n := countRows(t, d, `SELECT count(*) FROM asset_ingest_batches WHERE task_id=$1 AND plane='external'`,
			single.ID); n == 0 {
			t.Fatal("insert_assets batch audit row was not recorded for the task")
		}
	})

	t.Run("multiple approved companies require explicit company_id", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, multi)
		domain := "multi-missing-" + stamp + ".test"
		_, res := callInsertAssetsRaw(t, ts, map[string]any{
			"assets": []any{map[string]any{"type": "root_domain", "domain": domain}},
		})
		if !res.IsError || !strings.Contains(res.Flatten(), "company_id is required when multiple companies are approved") {
			t.Fatalf("missing company_id on multi-company task: isError=%v out=%s", res.IsError, res.Flatten())
		}
		if n := countRows(t, d, `SELECT count(*) FROM assets WHERE type='root_domain' AND domain=$1`, domain); n != 0 {
			t.Fatalf("asset created without company scope: %d", n)
		}

		target := "multi-explicit-" + stamp + ".test"
		out, res := callInsertAssetsRaw(t, ts, map[string]any{
			"company_id": companyB,
			"assets":     []any{map[string]any{"type": "root_domain", "domain": target}},
		})
		if res.IsError || insertAssetsErrorCount(out) != 0 {
			t.Fatalf("explicit in-scope company_id: %s", res.Flatten())
		}
		if id, _ := assetCompany(target); id != companyB {
			t.Fatalf("multi-company asset owner = %d, want %d", id, companyB)
		}

		_, res = callInsertAssetsRaw(t, ts, map[string]any{
			"company_id": companyB + 1000000,
			"assets":     []any{map[string]any{"type": "root_domain", "domain": "multi-other-" + stamp + ".test"}},
		})
		if !res.IsError || !strings.Contains(res.Flatten(), "outside the authorized company scope") {
			t.Fatalf("out-of-scope company_id: isError=%v out=%s", res.IsError, res.Flatten())
		}
	})

	t.Run("cross-company request is refused", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, single)
		domain := "cross-" + stamp + ".test"
		_, res := callInsertAssetsRaw(t, ts, map[string]any{
			"company_id": companyB,
			"assets":     []any{map[string]any{"type": "root_domain", "domain": domain}},
		})
		if !res.IsError || !strings.Contains(res.Flatten(), "outside the authorized company scope") {
			t.Fatalf("cross-company insert: isError=%v out=%s", res.IsError, res.Flatten())
		}
		if n := countRows(t, d, `SELECT count(*) FROM assets WHERE type='root_domain' AND domain=$1`, domain); n != 0 {
			t.Fatalf("cross-company asset was created: %d", n)
		}
	})

	t.Run("no approved company keeps external legacy behavior", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, unscoped)
		legacy := "legacy-" + stamp + ".test"
		t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE type='root_domain' AND domain=$1`, legacy) })
		out, res := callInsertAssetsRaw(t, ts, map[string]any{
			"assets": []any{map[string]any{"type": "root_domain", "domain": legacy}},
		})
		if res.IsError || insertAssetsErrorCount(out) != 0 {
			t.Fatalf("legacy external insert: %s", res.Flatten())
		}
		if id, _ := assetCompany(legacy); id != 0 {
			t.Fatalf("legacy unassigned asset owner = %d, want 0", id)
		}

		_, res = callInsertAssetsRaw(t, ts, map[string]any{
			"company_id": companyA,
			"assets":     []any{map[string]any{"type": "root_domain", "domain": "no-scope-" + stamp + ".test"}},
		})
		if !res.IsError || !strings.Contains(res.Flatten(), "outside the authorized company scope") {
			t.Fatalf("explicit company_id without approved scope: isError=%v out=%s", res.IsError, res.Flatten())
		}

		appName := "AppNoScope" + stamp
		t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE type='app' AND app_name=$1`, appName) })
		out, res = callInsertAssetsRaw(t, ts, map[string]any{
			"assets": []any{map[string]any{"type": "app", "app_name": appName, "company_id": companyA}},
		})
		if res.IsError || insertAssetsErrorCount(out) != 1 {
			t.Fatalf("app with explicit company_id without approved scope: isError=%v out=%s", res.IsError, res.Flatten())
		}
		if n := countRows(t, d, `SELECT count(*) FROM assets WHERE type='app' AND app_name=$1`, appName); n != 0 {
			t.Fatalf("unauthorized app was created: %d", n)
		}
	})

	t.Run("app explicit company is authorized against the task scope", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, single)
		okName := "AppOK" + stamp
		badName := "AppBad" + stamp
		t.Cleanup(func() {
			_, _ = d.Exec(`DELETE FROM assets WHERE type='app' AND app_name IN ($1,$2)`, okName, badName)
		})
		out, res := callInsertAssetsRaw(t, ts, map[string]any{
			"assets": []any{map[string]any{"type": "app", "app_name": okName, "company_id": companyA}},
		})
		if res.IsError || insertAssetsErrorCount(out) != 0 {
			t.Fatalf("authorized app insert: %s", res.Flatten())
		}
		if n := countRows(t, d, `SELECT count(*) FROM assets WHERE type='app' AND app_name=$1 AND company_id=$2`,
			okName, companyA); n != 1 {
			t.Fatalf("authorized app owner not pinned: %d", n)
		}
		out, res = callInsertAssetsRaw(t, ts, map[string]any{
			"assets": []any{map[string]any{"type": "app", "app_name": badName, "company_id": companyB}},
		})
		if res.IsError || insertAssetsErrorCount(out) != 1 {
			t.Fatalf("unauthorized app insert: isError=%v out=%s", res.IsError, res.Flatten())
		}
		if n := countRows(t, d, `SELECT count(*) FROM assets WHERE type='app' AND app_name=$1`, badName); n != 0 {
			t.Fatalf("unauthorized app was created: %d", n)
		}
	})
}

type ingestAssetObservationsOutput struct {
	BatchID  int64          `json:"batch_id"`
	Plane    string         `json:"plane"`
	Counts   map[string]int `json:"counts"`
	Replayed bool           `json:"replayed"`
	Items    []struct {
		Index       int      `json:"index"`
		ClientID    string   `json:"client_id"`
		Kind        string   `json:"kind"`
		Status      string   `json:"status"`
		RefID       int64    `json:"ref_id"`
		CandidateID int64    `json:"candidate_id"`
		Replayed    bool     `json:"replayed"`
		Warnings    []string `json:"warnings"`
	} `json:"items"`
}

func callIngestAssetObservations(t *testing.T, ts *ToolSet, payload any, toolUseID string) (ingestAssetObservationsOutput, actool.Result) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ts.ingestAssetObservations().Call(
		context.Background(), raw, &actool.ToolContext{ToolUseID: toolUseID})
	if err != nil {
		t.Fatal(err)
	}
	var out ingestAssetObservationsOutput
	if !res.IsError {
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatalf("unmarshal ingest_asset_observations result: %v raw=%s", err, res.Flatten())
		}
	}
	return out, res
}

// TestIngestAssetObservationsToolPG drives the AI-facing unified write tool
// through a real task and database: intranet host creation and replay,
// multi-company authorization, external compatibility, cloud object/candidate
// outcomes and schema/secret rejection.
func TestIngestAssetObservationsToolPG(t *testing.T) {
	d := testDB(t)
	t.Cleanup(func() { _ = d.Close() })
	stamp := fmt.Sprintf("%d", time.Now().UnixNano())

	companyA := newAgentScopeTestCompany(t, d, "Observe Scope A")
	companyB := newAgentScopeTestCompany(t, d, "Observe Scope B")
	single := newAgentScopeTestTask(t, d, "observe-single", companyA)
	multi := newAgentScopeTestTask(t, d, "observe-multi", companyA, companyB)

	owner, err := d.AssetPlanes().ResolveOwnerScope("", companyA, false)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := d.AssetPlanes().SaveNetworkScope(owner, 0, db.NetworkScopeInput{
		Name: "Observe LAN " + stamp, CIDRs: []string{"10.88.0.0/24"}, Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("intranet host write and idempotent replay", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, single)
		input := map[string]any{
			"plane":            "intranet",
			"network_scope_id": ns.ID,
			"items": []any{map[string]any{
				"client_id":   "h1",
				"kind":        "host",
				"identifiers": map[string]any{"ip": "10.88.0.12", "hostname": "web01", "fqdn": "web01.corp.local"},
				"fields":      map[string]any{"hostname": "web01", "fqdn": "web01.corp.local", "operating_system": "Linux"},
			}},
		}
		out, res := callIngestAssetObservations(t, ts, input, "tool-host-1-"+stamp)
		if res.IsError {
			t.Fatalf("intranet host ingest: %s", res.Flatten())
		}
		if out.Replayed || out.Counts["created"] != 1 || len(out.Items) != 1 ||
			out.Items[0].Status != "created" || out.Items[0].RefID <= 0 {
			t.Fatalf("unexpected intranet host result: %+v", out)
		}
		refID := out.Items[0].RefID
		if n := countRows(t, d, `SELECT count(*) FROM asset_refs WHERE id=$1 AND plane='intranet' AND kind='host'`, refID); n != 1 {
			t.Fatalf("host asset ref missing: %d", n)
		}
		if n := countRows(t, d, `SELECT count(*) FROM intranet_hosts WHERE owner_scope_id=$1 AND hostname='web01'`, owner.ID); n != 1 {
			t.Fatalf("intranet host rows = %d, want 1", n)
		}

		replay, res := callIngestAssetObservations(t, ts, input, "tool-host-1-"+stamp)
		if res.IsError {
			t.Fatalf("intranet host replay: %s", res.Flatten())
		}
		if !replay.Replayed || replay.BatchID != out.BatchID || len(replay.Items) != 1 || replay.Items[0].RefID != refID {
			t.Fatalf("unexpected replay result: %+v (first batch %d)", replay, out.BatchID)
		}
		if n := countRows(t, d, `SELECT count(*) FROM intranet_hosts WHERE owner_scope_id=$1 AND hostname='web01'`, owner.ID); n != 1 {
			t.Fatalf("replay created a duplicate host: %d", n)
		}
		if n := countRows(t, d, `SELECT count(*) FROM asset_ingest_batches WHERE task_id=$1 AND plane='intranet'`, single.ID); n != 1 {
			t.Fatalf("replay recorded a second batch: %d", n)
		}
	})

	t.Run("multi-company scope is enforced", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, multi)
		input := map[string]any{
			"plane": "external",
			"items": []any{map[string]any{
				"kind":        "root_domain",
				"identifiers": map[string]any{"domain": "observe-multi-" + stamp + ".test"},
			}},
		}
		_, res := callIngestAssetObservations(t, ts, input, "tool-multi-missing-"+stamp)
		if !res.IsError || !strings.Contains(res.Flatten(), "multiple companies are authorized") {
			t.Fatalf("missing company_id: isError=%v out=%s", res.IsError, res.Flatten())
		}

		domain := "observe-multi-ok-" + stamp + ".test"
		input["company_id"] = companyB
		input["items"] = []any{map[string]any{
			"kind":        "root_domain",
			"identifiers": map[string]any{"domain": domain},
		}}
		out, res := callIngestAssetObservations(t, ts, input, "tool-multi-ok-"+stamp)
		if res.IsError || out.Counts["created"] != 1 {
			t.Fatalf("explicit company ingest: isError=%v out=%s", res.IsError, res.Flatten())
		}
		if n := countRows(t, d, `SELECT count(*) FROM assets WHERE type='root_domain' AND domain=$1 AND company_id=$2`,
			domain, companyB); n != 1 {
			t.Fatalf("multi-company external asset owner mismatch: %d", n)
		}
	})

	t.Run("cross-company request is refused without creating data", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, single)
		tenant := "tenant-cross-" + stamp
		_, res := callIngestAssetObservations(t, ts, map[string]any{
			"plane":      "cloud",
			"company_id": companyB,
			"items": []any{map[string]any{
				"kind":        "aad_tenant",
				"identifiers": map[string]any{"tenant_id": tenant},
				"fields":      map[string]any{"display_name": "Cross Tenant"},
			}},
		}, "tool-cross-"+stamp)
		if !res.IsError || !strings.Contains(res.Flatten(), "outside the authorized company scope") {
			t.Fatalf("cross-company cloud ingest: isError=%v out=%s", res.IsError, res.Flatten())
		}
		if n := countRows(t, d, `SELECT count(*) FROM asset_identifiers WHERE value_key=$1`, tenant); n != 0 {
			t.Fatalf("cross-company identifier was persisted: %d", n)
		}
	})

	t.Run("cloud object and weak-evidence candidate", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, single)
		tenant := "tenant-ok-" + stamp
		out, res := callIngestAssetObservations(t, ts, map[string]any{
			"plane": "cloud",
			"items": []any{map[string]any{
				"client_id":   "t1",
				"kind":        "aad_tenant",
				"identifiers": map[string]any{"tenant_id": tenant},
				"fields":      map[string]any{"display_name": "Observed Tenant"},
			}},
		}, "tool-cloud-tenant-"+stamp)
		if res.IsError || out.Counts["created"] != 1 || out.Items[0].RefID <= 0 {
			t.Fatalf("cloud tenant ingest: isError=%v out=%s", res.IsError, res.Flatten())
		}

		candidate, res := callIngestAssetObservations(t, ts, map[string]any{
			"plane": "cloud",
			"items": []any{map[string]any{
				"client_id":   "p1",
				"kind":        "identity_principal",
				"identifiers": map[string]any{"tenant_id": tenant},
				"fields":      map[string]any{"upn": "alice@observe.test", "display_name": "Alice"},
			}},
		}, "tool-cloud-candidate-"+stamp)
		if res.IsError {
			t.Fatalf("cloud candidate ingest: %s", res.Flatten())
		}
		if candidate.Counts["candidate"] != 1 || len(candidate.Items) != 1 ||
			candidate.Items[0].Status != "candidate" || candidate.Items[0].CandidateID <= 0 ||
			candidate.Items[0].RefID != 0 {
			t.Fatalf("weak cloud identity did not stay a candidate: %+v", candidate)
		}
		if n := countRows(t, d, `SELECT count(*) FROM asset_candidates WHERE id=$1 AND state='pending'`,
			candidate.Items[0].CandidateID); n != 1 {
			t.Fatalf("candidate row missing: %d", n)
		}
	})

	t.Run("sensitive fields and deletes are refused", func(t *testing.T) {
		ts := newAgentScopeTestToolSet(t, d, single)
		out, res := callIngestAssetObservations(t, ts, map[string]any{
			"plane": "external",
			"items": []any{map[string]any{
				"kind":        "root_domain",
				"identifiers": map[string]any{"domain": "observe-secret-" + stamp + ".test"},
				"fields":      map[string]any{"icp": "x", "password": "hunter2"},
			}},
		}, "tool-secret-"+stamp)
		if res.IsError {
			t.Fatalf("sensitive field should be item-rejected, got tool error: %s", res.Flatten())
		}
		if out.Counts["rejected"] != 1 || len(out.Items) != 1 || out.Items[0].Status != "rejected" {
			t.Fatalf("sensitive field not rejected: %+v", out)
		}
		if n := countRows(t, d, `SELECT count(*) FROM assets WHERE type='root_domain' AND domain=$1`,
			"observe-secret-"+stamp+".test"); n != 0 {
			t.Fatalf("sensitive item created an asset: %d", n)
		}

		_, res = callIngestAssetObservations(t, ts, map[string]any{
			"plane": "external",
			"items": []any{map[string]any{
				"kind":        "root_domain",
				"action":      "delete",
				"identifiers": map[string]any{"domain": "observe-delete-" + stamp + ".test"},
			}},
		}, "tool-delete-"+stamp)
		if !res.IsError || !strings.Contains(res.Flatten(), "cannot delete assets") {
			t.Fatalf("delete action should be refused: isError=%v out=%s", res.IsError, res.Flatten())
		}
	})
}
