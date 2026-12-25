package db

import (
	"fmt"
	"testing"
	"time"
)

// Risk-verification tasks are scoped by their verification requests, not by
// the company's asset inventory. Fanning the company's assets into task_ids
// on every verification dispatch rewrote 1000+ entry arrays under row locks
// long enough to stall and deadlock unrelated writers, so only the company
// task_scope link should be recorded.
func TestRiskVerifyTaskSkipsCompanyAssetFanOut(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })

	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Risk Verify Company %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupExec(t, d, `DELETE FROM companies WHERE id=$1`, companyID) })

	domain := fmt.Sprintf("risk-verify-fanout-%d.example.test", suffix)
	var assetID int64
	if err := d.QueryRow(`
INSERT INTO assets(type, domain, root_domain, company_id, company_source)
VALUES ('root_domain',$1,$1,$2,'explicit')
RETURNING id`, domain, companyID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := d.Assets().DeleteByIDs([]int64{assetID})
		cleanupErr(t, "company asset", err)
	})

	verifyTask, err := d.CreateTaskWithOptions("risk verify", "verify one asset", TaskCreateOptions{
		TaskMode: TaskModeRiskVerify, CompanyIDs: []int64{companyID},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "risk verify task", d.DeleteTask(verifyTask.ID)) })

	var linked bool
	if err := d.QueryRow(`SELECT $1=ANY(task_ids) FROM assets WHERE id=$2`, verifyTask.ID, assetID).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked {
		t.Fatal("risk_verify task was fanned out to the whole company asset inventory")
	}
	var links int
	if err := d.QueryRow(`SELECT count(*) FROM task_asset_links WHERE task_id=$1`, verifyTask.ID).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if links != 0 {
		t.Fatalf("risk_verify task_asset_links=%d want 0", links)
	}
	var companyScopes int
	if err := d.QueryRow(`SELECT count(*) FROM task_scope WHERE task_id=$1 AND kind='company' AND company_id=$2`, verifyTask.ID, companyID).Scan(&companyScopes); err != nil {
		t.Fatal(err)
	}
	if companyScopes != 1 {
		t.Fatalf("risk_verify company task_scope rows=%d want 1", companyScopes)
	}

	goalTask, err := d.CreateTaskWithOptions("goal task", "use company scope", TaskCreateOptions{
		CompanyIDs: []int64{companyID},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupErr(t, "goal task", d.DeleteTask(goalTask.ID)) })
	if err := d.QueryRow(`SELECT $1=ANY(task_ids) FROM assets WHERE id=$2`, goalTask.ID, assetID).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if !linked {
		t.Fatal("goal task no longer fans out to the company's assets")
	}
}
