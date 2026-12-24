package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

// seedRiskValidationScanJob inserts the minimum scan-plane rows needed for a
// POC validation conclusion: job -> step -> work item -> run -> optional
// candidate. It mirrors the shape produced by the real scan pipeline without
// starting nodes or containers.
func seedRiskValidationScanJob(
	t *testing.T, d *DB, status, candidateTemplate, candidateHost string,
) int64 {
	t.Helper()
	stamp := time.Now().UnixNano()
	var jobID int64
	if err := d.QueryRow(`INSERT INTO scan_jobs(name, status) VALUES ($1, $2) RETURNING id`,
		fmt.Sprintf("risk-validation-test-%d", stamp), status).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, jobID) })
	var stepID int64
	if err := d.QueryRow(`INSERT INTO scan_steps(job_id, stage, ordinal) VALUES ($1, 'vulnerability', 1) RETURNING id`,
		jobID).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	workState := "succeeded"
	if status != scan.JobStatusCompleted {
		workState = "failed"
	}
	var workID int64
	if err := d.QueryRow(`
INSERT INTO scan_work_items(job_id, step_id, engine, input_key, state)
VALUES ($1, $2, 'nuclei', 'risk-validation-test', $3) RETURNING id`,
		jobID, stepID, workState).Scan(&workID); err != nil {
		t.Fatal(err)
	}
	var runID int64
	if err := d.QueryRow(`INSERT INTO scan_runs(work_item_id, engine) VALUES ($1, 'nuclei') RETURNING id`,
		workID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if candidateTemplate != "" {
		dedup := fmt.Sprintf("risk-validation-candidate-%d", stamp)
		if _, err := d.Exec(`
INSERT INTO scan_candidates(job_id, run_id, engine, asset_key, template_id, data, fingerprint, dedup_key)
VALUES ($1, $2, 'nuclei', $3, $4, $5::jsonb, $6, $6)`,
			jobID, runID, candidateHost, candidateTemplate,
			fmt.Sprintf(`{"host":%q}`, candidateHost), dedup); err != nil {
			t.Fatal(err)
		}
	}
	return jobID
}

func riskValidationAssetHost(t *testing.T, d *DB, assetID int64) string {
	t.Helper()
	var host string
	if err := d.QueryRow(`SELECT COALESCE(domain, '') FROM assets WHERE id=$1`, assetID).Scan(&host); err != nil {
		t.Fatal(err)
	}
	if host == "" {
		t.Fatal("fixture asset has no domain")
	}
	return host
}

func TestRiskVerificationQueueClaimAndRecovery(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_verify_queue"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	first := newRiskTriageFixture(t, d, "vq1")
	second := newRiskTriageFixture(t, d, "vq2")
	deadline := time.Now().UTC().Add(10 * time.Minute)

	req1, created, err := store.CreateRiskVerificationRequestWithResult(ctx, RiskVerificationRequestInput{
		MatchID: first.matchID, Mode: "detect_only", Deadline: deadline, MaxQueued: 1,
	})
	if err != nil || !created || req1.Status != "queued" {
		t.Fatalf("create first request: %+v created=%v err=%v", req1, created, err)
	}
	if _, _, err := store.CreateRiskVerificationRequestWithResult(ctx, RiskVerificationRequestInput{
		MatchID: second.matchID, Mode: "detect_only", Deadline: deadline, MaxQueued: 1,
	}); !errors.Is(err, ErrRiskVerificationLimit) {
		t.Fatalf("queue limit err=%v, want ErrRiskVerificationLimit", err)
	}

	claimed, err := store.ClaimRiskVerificationRequests(ctx, 1)
	if err != nil || len(claimed) != 1 || claimed[0].ID != req1.ID || claimed[0].Status != "running" {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	running, err := store.CountActiveRiskVerificationRequests(ctx)
	if err != nil || running != 1 {
		t.Fatalf("running count=%d err=%v", running, err)
	}
	queued, err := store.CountQueuedRiskVerificationRequests(ctx)
	if err != nil || queued != 0 {
		t.Fatalf("queued count=%d err=%v", queued, err)
	}

	// Once the first request is running it no longer consumes queue capacity.
	req2, created, err := store.CreateRiskVerificationRequestWithResult(ctx, RiskVerificationRequestInput{
		MatchID: second.matchID, Mode: "detect_only", Deadline: deadline, MaxQueued: 1,
	})
	if err != nil || !created {
		t.Fatalf("create second request: created=%v err=%v", created, err)
	}

	// A row locked by another transaction is skipped, not waited on.
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT id FROM risk_verification_requests WHERE id=$1 FOR UPDATE`, req2.ID); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	skipped, err := store.ClaimRiskVerificationRequests(ctx, 1)
	if err != nil || len(skipped) != 0 {
		_ = tx.Rollback()
		t.Fatalf("claim while locked=%+v err=%v", skipped, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	claimed, err = store.ClaimRiskVerificationRequests(ctx, 1)
	if err != nil || len(claimed) != 1 || claimed[0].ID != req2.ID {
		t.Fatalf("claim after unlock=%+v err=%v", claimed, err)
	}

	// A running row without a task that stays orphaned is requeued.
	if _, err := d.ExecContext(ctx, `
UPDATE risk_verification_requests
SET started_at = now() - interval '2 minutes', task_id = NULL
WHERE id=$1`, req2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `
UPDATE risk_verification_requests SET started_at = now() WHERE id=$1`, req1.ID); err != nil {
		t.Fatal(err)
	}
	recovered, err := store.RequeueOrphanedRiskVerificationRequests(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("requeued=%d err=%v", recovered, err)
	}
	after, err := store.GetRiskVerificationRequest(ctx, req2.ID)
	if err != nil || after.Status != "queued" || after.StartedAt != "" {
		t.Fatalf("recovered request=%+v err=%v", after, err)
	}
}

func TestRiskValidationJobLifecycleAndEvidencePG(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_validation_lifecycle"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	f := newRiskTriageFixture(t, d, "val")
	host := riskValidationAssetHost(t, d, f.assetID)

	job, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: f.matchID, TemplateID: " " + strings.ToLower(f.cveID) + " ",
		Deadline: time.Now().UTC().Add(10 * time.Minute),
	})
	if err != nil || !created || job.Status != "queued" || job.TemplateID != strings.ToUpper(f.cveID) {
		t.Fatalf("create job=%+v created=%v err=%v", job, created, err)
	}
	dup, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: f.matchID, TemplateID: f.cveID,
	})
	if err != nil || created || dup.ID != job.ID {
		t.Fatalf("active job reuse=%+v created=%v err=%v", dup, created, err)
	}
	claimed, err := store.ClaimRiskValidationJobs(ctx, 1)
	if err != nil || len(claimed) != 1 || claimed[0].ID != job.ID || claimed[0].Status != "running" {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	scanJobID := seedRiskValidationScanJob(t, d, scan.JobStatusCompleted, f.cveID, host)
	if err := store.AttachScanJobToRiskValidation(ctx, job.ID, scanJobID, 0); err != nil {
		t.Fatalf("attach scan job: %v", err)
	}
	candidateID, err := store.HasRiskValidationCandidate(ctx, scanJobID, strings.ToLower(f.cveID), []string{strings.ToUpper(host) + ":443"})
	if err != nil || candidateID <= 0 {
		t.Fatalf("candidate=%d err=%v", candidateID, err)
	}
	if other, err := store.HasRiskValidationCandidate(ctx, scanJobID, f.cveID, []string{"other.example"}); err != nil || other != 0 {
		t.Fatalf("candidate for unrelated host=%d err=%v", other, err)
	}
	if other, err := store.HasRiskValidationCandidate(ctx, scanJobID, "CVE-2099-0000", []string{host}); err != nil || other != 0 {
		t.Fatalf("candidate for unrelated template=%d err=%v", other, err)
	}

	before, err := store.GetMatch(ctx, f.matchID)
	if err != nil {
		t.Fatal(err)
	}
	completed, err := store.CompleteRiskValidationJob(ctx, job.ID, "confirmed", "exploited", "template matched")
	if err != nil || completed.Status != "completed" || completed.Result != "confirmed" ||
		completed.ConfirmationLevel != "exploited" {
		t.Fatalf("completed job=%+v err=%v", completed, err)
	}
	if _, err := store.CompleteRiskValidationJob(ctx, job.ID, "not_reproduced", "", "late"); !errors.Is(err, ErrRiskValidationState) {
		t.Fatalf("second complete err=%v", err)
	}
	match1, changed, err := store.ApplyRiskValidationJobEvidence(ctx, job.ID)
	if err != nil || !changed {
		t.Fatalf("apply evidence changed=%v err=%v", changed, err)
	}
	if match1.EvidenceLevel != "confirmed_exploited" || match1.ExploitabilityState != "verified" ||
		match1.TriageState != "pending_review" || match1.Revision != before.Match.Revision+1 {
		t.Fatalf("after apply: evidence=%s exploit=%s triage=%s revision=%d",
			match1.EvidenceLevel, match1.ExploitabilityState, match1.TriageState, match1.Revision)
	}
	match2, changed, err := store.ApplyRiskValidationJobEvidence(ctx, job.ID)
	if err != nil || changed || match2.Revision != match1.Revision {
		t.Fatalf("second apply changed=%v revision=%d err=%v", changed, match2.Revision, err)
	}
	var refKind string
	var refID int64
	var events int
	if err := d.QueryRow(`
SELECT reference_kind, reference_id, COUNT(*) OVER ()
FROM risk_intel_match_events
WHERE match_id=$1 AND event_kind='evidence'
ORDER BY id DESC LIMIT 1`, f.matchID).Scan(&refKind, &refID, &events); err != nil {
		t.Fatal(err)
	}
	if refKind != "scan_candidate" || refID != candidateID || events != 1 {
		t.Fatalf("evidence event kind=%q id=%d events=%d", refKind, refID, events)
	}

	// Cancellation is terminal and never writes evidence.
	next, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: f.matchID, TemplateID: f.cveID, IdempotencyKey: "val-idem",
	})
	if err != nil || !created {
		t.Fatalf("create follow-up job created=%v err=%v", created, err)
	}
	if _, err := store.ClaimRiskValidationJobs(ctx, 1); err != nil {
		t.Fatal(err)
	}
	cancelled, err := store.CancelRiskValidationJob(ctx, next.ID)
	if err != nil || cancelled.Status != "cancelled" || cancelled.ErrorCode != "cancelled_by_user" {
		t.Fatalf("cancelled=%+v err=%v", cancelled, err)
	}
	if _, err := store.CompleteRiskValidationJob(ctx, next.ID, "inconclusive", "", "late"); !errors.Is(err, ErrRiskValidationState) {
		t.Fatalf("late complete after cancel err=%v", err)
	}
	if _, _, err := store.ApplyRiskValidationJobEvidence(ctx, next.ID); !errors.Is(err, ErrRiskValidationState) {
		t.Fatalf("apply after cancel err=%v", err)
	}
	replay, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: f.matchID, TemplateID: f.cveID, IdempotencyKey: "val-idem",
	})
	if err != nil || created || replay.ID != next.ID {
		t.Fatalf("idempotent replay=%+v created=%v err=%v", replay, created, err)
	}
}

func TestRiskValidationNotReproducedInconclusiveAndLimitsPG(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_validation_outcomes"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()

	// Queue limit + deadline expiry.
	first := newRiskTriageFixture(t, d, "vo1")
	second := newRiskTriageFixture(t, d, "vo2")
	expiring, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: first.matchID, TemplateID: first.cveID, MaxQueued: 1,
		Deadline: time.Now().UTC().Add(10 * time.Minute),
	})
	if err != nil || !created {
		t.Fatalf("create expiring job created=%v err=%v", created, err)
	}
	if _, _, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: second.matchID, TemplateID: second.cveID, MaxQueued: 1,
	}); !errors.Is(err, ErrRiskValidationLimit) {
		t.Fatalf("queue limit err=%v, want ErrRiskValidationLimit", err)
	}
	if _, err := store.ClaimRiskValidationJobs(ctx, 1); err != nil {
		t.Fatalf("claim validation: %v", err)
	}
	if _, err := d.ExecContext(ctx, `UPDATE risk_validation_jobs SET deadline_at = now() - interval '1 minute' WHERE id=$1`, expiring.ID); err != nil {
		t.Fatal(err)
	}
	expired, err := store.ExpireRiskValidationJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ref := range expired {
		if ref.ValidationID == expiring.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("expired list missing validation %d: %+v", expiring.ID, expired)
	}
	expiredJob, err := store.GetRiskValidationJob(ctx, expiring.ID)
	if err != nil || expiredJob.Status != "failed" || expiredJob.ErrorCode != "deadline_exceeded" {
		t.Fatalf("expired job=%+v err=%v", expiredJob, err)
	}
	if _, _, err := store.ApplyRiskValidationJobEvidence(ctx, expiring.ID); !errors.Is(err, ErrRiskValidationState) {
		t.Fatalf("apply expired validation err=%v", err)
	}

	// A completed scan job without a matching candidate is not_reproduced.
	completed := newRiskTriageFixture(t, d, "vo3")
	completedJob, _, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: completed.matchID, TemplateID: completed.cveID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimRiskValidationJobs(ctx, 1); err != nil {
		t.Fatal(err)
	}
	scanJobID := seedRiskValidationScanJob(t, d, scan.JobStatusCompleted, "", "")
	if err := store.AttachScanJobToRiskValidation(ctx, completedJob.ID, scanJobID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CompleteRiskValidationJob(ctx, completedJob.ID, "not_reproduced", "", "no candidate"); err != nil {
		t.Fatal(err)
	}
	match, changed, err := store.ApplyRiskValidationJobEvidence(ctx, completedJob.ID)
	if err != nil || !changed {
		t.Fatalf("not_reproduced apply changed=%v err=%v", changed, err)
	}
	if match.ExploitabilityState != "failed" || match.EvidenceLevel != "fingerprint_matched" ||
		match.TriageState != "pending_review" {
		t.Fatalf("not_reproduced match evidence=%s exploit=%s triage=%s",
			match.EvidenceLevel, match.ExploitabilityState, match.TriageState)
	}

	// A failed scan job stays inconclusive and does not downgrade evidence.
	inconclusive := newRiskTriageFixture(t, d, "vo4")
	inconclusiveJob, _, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: inconclusive.matchID, TemplateID: inconclusive.cveID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimRiskValidationJobs(ctx, 1); err != nil {
		t.Fatal(err)
	}
	failedScanID := seedRiskValidationScanJob(t, d, scan.JobStatusFailed, "", "")
	if err := store.AttachScanJobToRiskValidation(ctx, inconclusiveJob.ID, failedScanID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CompleteRiskValidationJob(ctx, inconclusiveJob.ID, "inconclusive", "", "scan failed"); err != nil {
		t.Fatal(err)
	}
	match, changed, err = store.ApplyRiskValidationJobEvidence(ctx, inconclusiveJob.ID)
	if err != nil || !changed {
		t.Fatalf("inconclusive apply changed=%v err=%v", changed, err)
	}
	if match.ExploitabilityState != "inconclusive" || match.EvidenceLevel != "fingerprint_matched" {
		t.Fatalf("inconclusive match evidence=%s exploit=%s", match.EvidenceLevel, match.ExploitabilityState)
	}
	if _, changed, err := store.ApplyRiskValidationJobEvidence(ctx, inconclusiveJob.ID); err != nil || changed {
		t.Fatalf("second inconclusive apply changed=%v err=%v", changed, err)
	}
	if _, err := store.CompleteRiskValidationJob(ctx, inconclusiveJob.ID, "bogus", "", ""); err == nil {
		t.Fatal("invalid result must be rejected")
	}

	// Queue-page decoration picks up in-flight verification state.
	queue, err := store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: completed.companyID})
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Items) != 1 {
		t.Fatalf("queue items=%d", len(queue.Items))
	}
	if queue.Items[0].VerificationKind != "" || queue.Items[0].VerificationStatus != "" {
		t.Fatalf("finished validation must not decorate the row: %+v", queue.Items[0])
	}
	queuedJob, _, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: completed.matchID, TemplateID: completed.cveID, IdempotencyKey: "row-badge",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = strconv.FormatInt(queuedJob.ID, 10)
	queue, err = store.ListQueue(ctx, RiskIntelQueueFilter{CompanyID: completed.companyID})
	if err != nil {
		t.Fatal(err)
	}
	if queue.Items[0].VerificationKind != "poc" || queue.Items[0].VerificationStatus != "queued" {
		t.Fatalf("queue decoration=%+v", queue.Items[0])
	}
}

func TestRiskValidationBatchedClaimSharesOneScanJobPG(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_validation_batch"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.RiskCalendar()
	ctx := context.Background()
	first := newRiskTriageFixture(t, d, "batch-a")
	second := newRiskTriageFixture(t, d, "batch-b")
	secondCVE := fmt.Sprintf("CVE-2098-batch-%d", time.Now().UnixNano())
	if err := store.UpsertRiskCVE(ctx, RiskCVEWrite{
		CVEID: secondCVE, Title: "Synthetic batched issue", Description: "test evidence",
		Vendor: "Synthetic", Product: "Gateway", Severity: "high", CVSS: 8.8,
		KEVAddedAt: time.Now().UTC().Format("2006-01-02"), Source: "test",
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM risk_intel_cves WHERE cve_id=$1`, secondCVE) })
	if err := store.ReplaceRiskCVEMatches(ctx, secondCVE, "test-v1", []RiskIntelMatch{{
		AssetRefID: first.refID, AssetID: first.assetID, CompanyID: first.companyID,
		Reasons: []string{"cpe_exact_version"},
	}}); err != nil {
		t.Fatal(err)
	}
	var secondMatchID int64
	if err := d.QueryRow(`SELECT id FROM risk_intel_matches WHERE cve_id=$1 AND asset_ref_id=$2`,
		secondCVE, first.refID).Scan(&secondMatchID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().UTC().Add(10 * time.Minute)
	j1, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: first.matchID, TemplateID: first.cveID, Deadline: deadline,
	})
	if err != nil || !created {
		t.Fatalf("create j1: created=%v err=%v", created, err)
	}
	j2, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: secondMatchID, TemplateID: secondCVE, Deadline: deadline,
	})
	if err != nil || !created {
		t.Fatalf("create j2: created=%v err=%v", created, err)
	}
	j3, created, err := store.CreateRiskValidationJob(ctx, RiskValidationJobInput{
		MatchID: second.matchID, TemplateID: second.cveID, Deadline: deadline,
	})
	if err != nil || !created {
		t.Fatalf("create j3: created=%v err=%v", created, err)
	}

	claimed, err := store.ClaimRiskValidationJobsByGroup(ctx, 1, 1)
	if err != nil || len(claimed) != 1 || claimed[0].ID != j1.ID {
		t.Fatalf("first batched claim=%+v err=%v", claimed, err)
	}
	claimed, err = store.ClaimRiskValidationJobsByGroup(ctx, 1, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != j3.ID {
		t.Fatalf("claim skips active asset group=%+v err=%v, want j3", claimed, err)
	}
	claimed, err = store.ClaimRiskValidationJobsByGroup(ctx, 1, 10)
	if err != nil || len(claimed) != 0 {
		t.Fatalf("claim while all asset groups are active=%+v err=%v, want none", claimed, err)
	}
	scanJobID := seedRiskValidationScanJob(t, d, scan.JobStatusCompleted, "", "")
	if err := store.AttachScanJobToRiskValidations(ctx, []int64{j1.ID}, scanJobID, 0); err != nil {
		t.Fatalf("attach first scan job: %v", err)
	}
	if _, err := store.CompleteRiskValidationJob(ctx, j1.ID, "confirmed", "exploited", "test"); err != nil {
		t.Fatalf("complete j1: %v", err)
	}
	claimed, err = store.ClaimRiskValidationJobsByGroup(ctx, 1, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != j2.ID {
		t.Fatalf("second batched claim=%+v err=%v", claimed, err)
	}
	if err := store.AttachScanJobToRiskValidations(ctx, []int64{j2.ID, j3.ID}, scanJobID, 0); err != nil {
		t.Fatalf("attach shared scan job: %v", err)
	}
	for _, id := range []int64{j2.ID, j3.ID} {
		job, err := store.GetRiskValidationJob(ctx, id)
		if err != nil || job.ScanJobID == nil || *job.ScanJobID != scanJobID {
			t.Fatalf("job %d scan_job_id=%v err=%v", id, job, err)
		}
	}
	running, err := store.CountRunningRiskValidationJobs(ctx)
	if err != nil || running != 1 {
		t.Fatalf("running scan jobs=%d err=%v, want 1 shared job", running, err)
	}
	active, err := store.CountActiveRiskValidationJobsForScanJob(ctx, scanJobID)
	if err != nil || active != 2 {
		t.Fatalf("active rows for shared job=%d err=%v, want 2", active, err)
	}
	if _, err := store.CancelRiskValidationJob(ctx, j2.ID); err != nil {
		t.Fatal(err)
	}
	active, err = store.CountActiveRiskValidationJobsForScanJob(ctx, scanJobID)
	if err != nil || active != 1 {
		t.Fatalf("active rows for shared job=%d err=%v, want 1", active, err)
	}
	if _, err := store.CancelRiskValidationJob(ctx, j3.ID); err != nil {
		t.Fatal(err)
	}
	active, err = store.CountActiveRiskValidationJobsForScanJob(ctx, scanJobID)
	if err != nil || active != 0 {
		t.Fatalf("active rows for shared job after cancel=%d err=%v, want 0", active, err)
	}
}

func TestRiskValidationScanJobInjectsBatchedTemplatesPG(t *testing.T) {
	d, err := Open(scratchDSN(t, "risk_validation_batch_scan"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	name := fmt.Sprintf("risk-validation-batch-%d", time.Now().UnixNano())
	definition := `{
  "version": 1,
  "stages": [
    {"id":"vulns","stage":"vulnerability","engine":"nuclei","input":"http_url","batch_size":10,"params":{}}
  ]
}`
	var profileID int64
	if err := d.QueryRow(`
INSERT INTO scan_profiles(name, version, description, definition, enabled)
VALUES ($1, 1, 'test', $2::jsonb, true) RETURNING id`, name, definition).Scan(&profileID); err != nil {
		t.Fatal(err)
	}
	options := `{"risk_poc":{"cve_id":"CVE-2021-41773","template_id":"CVE-2021-41773","template_ids":["CVE-2022-22965","cve-2021-41773","CVE-2022-22965"]}}`
	var jobID int64
	if err := d.QueryRow(`
INSERT INTO scan_jobs(name, profile_id, target_source, options)
VALUES ($1, $2, 'risk_match', $3::jsonb) RETURNING id`, name, profileID, options).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, jobID)
		_, _ = d.Exec(`DELETE FROM scan_profiles WHERE id=$1`, profileID)
	})
	tx, err := d.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := ensureScanSteps(tx, &scan.Job{
		ID: jobID, ProfileID: &profileID, TargetSource: scan.TargetSourceRiskMatch,
		Options: json.RawMessage(options),
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := d.QueryRow(`SELECT config FROM scan_steps WHERE job_id=$1 AND config->>'engine'='nuclei'`, jobID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Params struct {
			TemplateIDs []string `json:"template_ids"`
		} `json:"params"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Params.TemplateIDs) != 2 || cfg.Params.TemplateIDs[0] != "CVE-2022-22965" ||
		cfg.Params.TemplateIDs[1] != "CVE-2021-41773" {
		t.Fatalf("template_ids=%v, want deduplicated batched templates", cfg.Params.TemplateIDs)
	}
}
