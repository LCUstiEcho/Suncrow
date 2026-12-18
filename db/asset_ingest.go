package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/jackc/pgx/v5/pgconn"
)

// AssetIngestService is the single write entry point for asset observations.
// Resource-plane tables stay physically separate; this service owns context
// resolution, authorization, idempotency, identity matching, candidates,
// field claims, snapshot lifecycle and batch audit.
type AssetIngestService struct {
	db     *DB
	assets *AssetStore
	clock  func() time.Time
}

// AssetIngest returns the unified asset ingest service.
func (d *DB) AssetIngest() *AssetIngestService {
	return &AssetIngestService{db: d, assets: d.Assets()}
}

func (svc *AssetIngestService) nowUTC() time.Time {
	if svc != nil && svc.clock != nil {
		return svc.clock().UTC()
	}
	return time.Now().UTC()
}

// AssetIngest returns the unified ingest service bound to this store's DB.
func (s *AssetStore) AssetIngest() *AssetIngestService {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.AssetIngest()
}

type ingestTxEnv struct {
	svc           *AssetIngestService
	tx            *sql.Tx
	ctx           context.Context
	inCtx         assetplane.IngestContext
	batch         assetplane.IngestBatch
	ownerScopeID  int64
	companyID     int64
	plane         string
	sourceKind    string
	sourceID      string
	method        string
	actorKind     string
	actorID       string
	priority      int
	confidenceCap float64
	now           time.Time
	dryRun        bool
	p             *planeIngestTx
	refByClient   map[string]int64
	snapshotID    int64
	snapshotStart time.Time
	chunkIndex    int
	chunkFinal    bool
}

type preparedIngestItem struct {
	index       int
	item        assetplane.IngestItem
	assessment  assetplane.ItemAssessment
	observedAt  time.Time
	confidence  float64
	itemHash    string
	rejected    bool
	rejectError string
}

func cloneIngestBatch(in assetplane.IngestBatch) (assetplane.IngestBatch, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return assetplane.IngestBatch{}, err
	}
	var out assetplane.IngestBatch
	if err := json.Unmarshal(raw, &out); err != nil {
		return assetplane.IngestBatch{}, err
	}
	out.LegacyAuth = in.LegacyAuth
	return out, nil
}

type snapshotLifecycleError struct {
	snapshotID int64
	expire     bool
	dryRun     bool
	err        *assetplane.IngestError
}

func (e *snapshotLifecycleError) Error() string {
	if e == nil || e.err == nil {
		return "snapshot lifecycle error"
	}
	return e.err.Error()
}

func (e *snapshotLifecycleError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func (svc *AssetIngestService) normalizeIngestInput(inCtx assetplane.IngestContext, in assetplane.IngestBatch) (assetplane.IngestContext, assetplane.IngestBatch, time.Time, bool, error) {
	batch, err := cloneIngestBatch(in)
	if err != nil {
		return inCtx, assetplane.IngestBatch{}, time.Time{}, false, assetplane.IngestErrorf("invalid_batch", "batch could not be decoded")
	}
	if err := assetplane.NormalizeBatch(&batch); err != nil {
		return inCtx, assetplane.IngestBatch{}, time.Time{}, false, err
	}
	now := inCtx.Now
	if now.IsZero() {
		now = svc.nowUTC()
	} else {
		now = now.UTC()
	}
	inCtx.Now = now
	inCtx.SourceKind = strings.TrimSpace(inCtx.SourceKind)
	inCtx.SourceID = strings.TrimSpace(inCtx.SourceID)
	inCtx.Method = strings.TrimSpace(inCtx.Method)
	if inCtx.Method == "" {
		inCtx.Method = "observe"
	}
	if len(inCtx.Method) > 64 || strings.ContainsAny(inCtx.Method, " \t\r\n") {
		return inCtx, assetplane.IngestBatch{}, time.Time{}, false, assetplane.IngestErrorf("invalid_context", "method is invalid")
	}
	if inCtx.SourceKind == "" {
		inCtx.SourceKind = "api"
	}
	if len(inCtx.SourceKind) > 64 || len(inCtx.SourceID) > 256 {
		return inCtx, assetplane.IngestBatch{}, time.Time{}, false, assetplane.IngestErrorf("invalid_context", "source identity is too long")
	}
	dryRun := batch.DryRun || inCtx.DryRun
	if batch.Plane == assetplane.PlaneExternal && batch.Mode != assetplane.ModeObservation {
		return inCtx, assetplane.IngestBatch{}, time.Time{}, false, assetplane.IngestErrorf("unsupported_mode", "external compatibility assets only accept observation mode")
	}
	if batch.Mode == assetplane.ModeFullSnapshot && batch.Snapshot != nil {
		start := now
		if batch.Snapshot.StartedAt != nil && !batch.Snapshot.StartedAt.IsZero() {
			start = batch.Snapshot.StartedAt.UTC()
		}
		if start.After(now.Add(assetplane.MaxFutureSkew)) {
			return inCtx, assetplane.IngestBatch{}, time.Time{}, false, assetplane.IngestErrorf("future_snapshot_time", "snapshot.started_at is too far in the future")
		}
	}
	return inCtx, batch, now, dryRun, nil
}

func isRetryableIngestErr(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case "23505", "40001", "40P01":
		return true
	default:
		return false
	}
}

func isUniqueIngestErr(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isDBError(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr)
}

// Ingest executes one validated ingest batch atomically.
func (svc *AssetIngestService) Ingest(ctx context.Context, inCtx assetplane.IngestContext, in assetplane.IngestBatch) (*assetplane.IngestResult, error) {
	if svc == nil || svc.db == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest service is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	inCtx, batch, now, dryRun, err := svc.normalizeIngestInput(inCtx, in)
	if err != nil {
		return nil, err
	}

	if batch.Plane == assetplane.PlaneExternal {
		return svc.ingestExternalBatch(ctx, inCtx, batch, now, dryRun)
	}

	var lastRetryErr error
	for attempt := 0; attempt < 2; attempt++ {
		result, err := svc.ingestTx(ctx, inCtx, batch, now, dryRun)
		if err == nil {
			return result, nil
		}
		var lifecycleErr *snapshotLifecycleError
		if errors.As(err, &lifecycleErr) {
			if lifecycleErr.expire && !lifecycleErr.dryRun {
				_, _ = svc.db.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET status='expired', completed_at=now()
WHERE id=$1 AND status='open'`, lifecycleErr.snapshotID)
			}
			err = lifecycleErr.err
		}
		if !isRetryableIngestErr(err) {
			return nil, err
		}
		lastRetryErr = err
	}
	if isUniqueIngestErr(lastRetryErr) {
		return nil, assetplane.IngestErrorf("conflict", "concurrent asset write conflict; retry the batch")
	}
	return nil, assetplane.IngestErrorf("retry_exhausted", "asset write contention persisted after retry")
}

func (svc *AssetIngestService) ingestTx(ctx context.Context, inCtx assetplane.IngestContext, batch assetplane.IngestBatch, now time.Time, dryRun bool) (*assetplane.IngestResult, error) {
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if dryRun {
		defer tx.Rollback() //nolint:errcheck
	} else {
		defer tx.Rollback() //nolint:errcheck
	}

	companyID, ownerScopeID, err := svc.resolveIngestScopeTx(tx, inCtx, &batch)
	if err != nil {
		return nil, err
	}

	env := &ingestTxEnv{
		svc: svc, tx: tx, ctx: ctx, inCtx: inCtx, batch: batch,
		ownerScopeID: ownerScopeID, companyID: companyID, plane: batch.Plane,
		sourceKind: inCtx.SourceKind, sourceID: inCtx.SourceID, method: inCtx.Method,
		actorKind: strings.TrimSpace(inCtx.ActorKind), actorID: strings.TrimSpace(inCtx.ActorID),
		priority:      assetplane.SourcePriority(inCtx.SourceKind),
		confidenceCap: assetplane.SourceConfidenceCap(inCtx.SourceKind),
		now:           now, dryRun: dryRun, refByClient: map[string]int64{},
	}
	env.p = &planeIngestTx{
		tx: tx, scopeID: ownerScopeID, plane: batch.Plane,
		sourceKind: env.sourceKind, sourceID: env.sourceID, seenAt: now,
		result: newEmptyApplyResult(), evidenceSet: map[int64]bool{},
	}

	payloadHash, err := assetplane.PayloadHash(batch.Plane, companyID, batch.NetworkScopeID, batch.Mode, batch.Snapshot, batch.OnError, batch.Items, batch.Relations, inCtx)
	if err != nil {
		return nil, assetplane.IngestErrorf("invalid_batch", "batch payload could not be hashed")
	}
	if !dryRun && batch.IdempotencyKey != "" {
		if existing, err := svc.replayBatchTxWithSource(tx, ownerScopeID, batch, env.sourceKind, env.sourceID, payloadHash); err != nil {
			return nil, err
		} else if existing != nil {
			return existing, nil
		}
	}
	if !dryRun && batch.Mode == assetplane.ModeFullSnapshot && batch.Snapshot != nil {
		if err := lockIngestSnapshotSourceTx(tx, ownerScopeID, env.plane, env.sourceKind, env.sourceID); err != nil {
			return nil, err
		}
	}
	snapshotID, snapshotStart, err := svc.ensureSnapshotChunkTx(tx, env)
	if err != nil {
		return nil, err
	}
	env.snapshotID = snapshotID
	env.snapshotStart = snapshotStart
	if batch.Snapshot != nil {
		env.chunkIndex = batch.Snapshot.ChunkIndex
		env.chunkFinal = batch.Snapshot.Final
	}

	var batchID int64
	if dryRun {
		batchID = 0
	} else {
		err := tx.QueryRowContext(ctx, `
INSERT INTO asset_ingest_batches(
    owner_scope_id, plane, source_kind, source_id, actor_kind, actor_id,
    task_id, job_id, run_id, snapshot_id, chunk_index, snapshot_final,
    mode, idempotency_key, payload_sha256, on_error, item_count, status, started_at
) VALUES (
    $1,$2,$3,$4,$5,$6,
    NULLIF($7,0), NULLIF($8,0), NULLIF($9,0), NULLIF($10,0), NULLIF($11,-1), $12,
    $13,$14,$15,$16,$17,'processing',$18
) RETURNING id`,
			ownerScopeID, batch.Plane, env.sourceKind, env.sourceID, env.actorKind, env.actorID,
			inCtx.TaskID, inCtx.JobID, inCtx.RunID, snapshotID, chunkIndexValue(batch), env.chunkFinal && batch.Mode == assetplane.ModeFullSnapshot,
			batch.Mode, batch.IdempotencyKey, payloadHash, batch.OnError, len(batch.Items), now,
		).Scan(&batchID)
		if err != nil {
			return nil, err
		}
	}

	prepared, err := prepareIngestItems(batch, inCtx, env)
	if err != nil {
		return nil, err
	}

	result := &assetplane.IngestResult{
		BatchID: batchID, SnapshotID: snapshotID, Plane: batch.Plane,
		Counts: map[string]int{}, Items: make([]assetplane.IngestItemResult, 0, len(batch.Items)),
	}
	if batch.Mode == assetplane.ModeFullSnapshot && batch.Snapshot != nil {
		result.Warnings = append(result.Warnings, "snapshot_started_at:"+env.snapshotStart.Format(time.RFC3339))
	}

	rejectedCount := 0
	for _, prep := range prepared {
		var itemResult assetplane.IngestItemResult
		itemResult.Index = prep.index
		itemResult.ClientID = prep.item.ClientID
		itemResult.Kind = prep.item.Kind
		itemResult.Warnings = append(itemResult.Warnings, prep.assessment.Warnings...)

		if prep.rejected {
			itemResult.Status = assetplane.StatusRejected
			itemResult.Warnings = append(itemResult.Warnings, prep.rejectError)
			if batch.OnError == assetplane.OnErrorAbort {
				return nil, assetplane.IngestErrorf("item_rejected", "item %d rejected: %s", prep.index, prep.rejectError)
			}
		} else {
			// Snapshot observations count as seen at or after the snapshot cutoff.
			seenAt := prep.observedAt
			if batch.Mode == assetplane.ModeFullSnapshot && seenAt.Before(env.snapshotStart) {
				seenAt = env.snapshotStart
			}
			env.p.seenAt = seenAt
			savepoint := fmt.Sprintf("ingest_item_%d", prep.index)
			if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
				return nil, err
			}
			itemResult, err = svc.applyIngestItemTx(env, prep, itemResult)
			if err != nil {
				if rbErr := rollbackToSavepoint(ctx, tx, savepoint); rbErr != nil {
					return nil, errors.Join(err, rbErr)
				}
				var ie *assetplane.IngestError
				if errors.As(err, &ie) && batch.OnError == assetplane.OnErrorContinue {
					itemResult.Status = assetplane.StatusRejected
					itemResult.Warnings = append(itemResult.Warnings, ie.Code)
				} else {
					return nil, err
				}
			} else if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
				return nil, err
			}
		}

		if itemResult.Status == "" {
			itemResult.Status = assetplane.StatusRejected
		}
		if itemResult.Status == assetplane.StatusRejected {
			rejectedCount++
		}
		if itemResult.RefID > 0 && prep.item.ClientID != "" &&
			itemResult.Status != assetplane.StatusCandidate && itemResult.Status != assetplane.StatusConflict {
			env.refByClient[prep.item.ClientID] = itemResult.RefID
		}
		if dryRun && itemResult.Status == assetplane.StatusCreated {
			itemResult.RefID = 0
		}
		if dryRun && itemResult.CandidateID > 0 {
			itemResult.CandidateID = 0
		}
		if !dryRun {
			if err := insertIngestItemRecordTx(tx, batchID, prep.index, prep.itemHash, batch.Plane, prep.item.Kind, itemResult); err != nil {
				return nil, err
			}
		}
		result.Counts[itemResult.Status]++
		result.Items = append(result.Items, itemResult)
	}

	if err := svc.applyIngestRelationsTx(env, prepared, result); err != nil {
		var ie *assetplane.IngestError
		if errors.As(err, &ie) && batch.OnError == assetplane.OnErrorContinue {
			result.Warnings = append(result.Warnings, ie.Code)
		} else {
			return nil, err
		}
	}

	if batch.Mode == assetplane.ModeFullSnapshot && snapshotID > 0 && !dryRun {
		if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_snapshots
SET accepted_chunks = accepted_chunks + 1
WHERE id = $1`, snapshotID); err != nil {
			return nil, err
		}
	}

	status := "completed"
	if rejectedCount > 0 {
		if len(result.Items) == rejectedCount {
			status = "failed"
		} else {
			status = "partial"
		}
	}
	if !dryRun {
		resultJSON, err := json.Marshal(result)
		if err != nil {
			return nil, err
		}
		summaryJSON, err := json.Marshal(map[string]any{
			"counts": result.Counts, "rejected": rejectedCount, "warnings": result.Warnings,
			"snapshot_id": snapshotID,
		})
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_batches
SET status = $2, summary = $3::jsonb, result = $4::jsonb,
    committed_at = now(), finished_at = now(), error = ''
WHERE id = $1`, batchID, status, string(summaryJSON), string(resultJSON)); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}

	if !dryRun && batch.Mode == assetplane.ModeFullSnapshot && snapshotID > 0 {
		if err := svc.maybeAutoFinalizeSnapshot(ctx, inCtx, batch.Plane, snapshotID, env.ownerScopeID, batch.Snapshot); err != nil {
			result.Warnings = append(result.Warnings, "snapshot_finalize_failed")
		}
	}
	svc.logIngestSummary(env, result)
	return result, nil
}

func rollbackToSavepoint(ctx context.Context, tx *sql.Tx, name string) error {
	if tx == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+name)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT "+name)
	return err
}

func chunkIndexValue(batch assetplane.IngestBatch) int {
	if batch.Mode == assetplane.ModeFullSnapshot && batch.Snapshot != nil {
		return batch.Snapshot.ChunkIndex
	}
	return -1
}

func prepareIngestItems(batch assetplane.IngestBatch, inCtx assetplane.IngestContext, env *ingestTxEnv) ([]preparedIngestItem, error) {
	out := make([]preparedIngestItem, 0, len(batch.Items))
	now := inCtx.Now
	for i := range batch.Items {
		item := batch.Items[i]
		prep := preparedIngestItem{index: i, item: item}
		assessment, err := assetplane.NormalizeAndValidateItem(batch.Plane, &prep.item)
		if err != nil {
			if batch.OnError == assetplane.OnErrorAbort {
				return nil, err
			}
			prep.rejected = true
			prep.rejectError = ingestErrorCode(err)
			hash, _ := assetplane.ItemHash(batch.Plane, item)
			prep.itemHash = hash
			out = append(out, prep)
			continue
		}
		prep.assessment = assessment
		if prep.item.TargetRefID > 0 && prep.assessment.Candidate {
			prep.assessment.Candidate = false
			prep.assessment.CandidateReason = ""
		}
		prep.observedAt = now
		if prep.item.ObservedAt != nil && !prep.item.ObservedAt.IsZero() {
			prep.observedAt = prep.item.ObservedAt.UTC()
			if prep.observedAt.After(now.Add(assetplane.MaxFutureSkew)) {
				if batch.OnError == assetplane.OnErrorAbort {
					return nil, assetplane.IngestErrorf("future_observed_at", "observed_at is too far in the future")
				}
				prep.rejected = true
				prep.rejectError = "future_observed_at"
				hash, _ := assetplane.ItemHash(batch.Plane, prep.item)
				prep.itemHash = hash
				out = append(out, prep)
				continue
			}
			if prep.observedAt.After(env.now) {
				prep.observedAt = env.now
			}
		}
		conf := 0.8
		if prep.item.Confidence != nil {
			conf = *prep.item.Confidence
		}
		if conf > env.confidenceCap {
			conf = env.confidenceCap
			prep.assessment.Warnings = append(prep.assessment.Warnings, "confidence_capped")
		}
		prep.confidence = conf
		if prep.item.Action == "delete" && env.priority < 80 {
			prep.rejected = true
			prep.rejectError = "delete_forbidden"
			hash, _ := assetplane.ItemHash(batch.Plane, prep.item)
			prep.itemHash = hash
			out = append(out, prep)
			continue
		}
		if prep.item.Action == "delete" {
			if batch.Plane == assetplane.PlaneExternal {
				prep.rejected = true
				prep.rejectError = "delete_unsupported"
				hash, _ := assetplane.ItemHash(batch.Plane, prep.item)
				prep.itemHash = hash
				out = append(out, prep)
				continue
			}
			if len(prep.item.Evidence) == 0 {
				prep.rejected = true
				prep.rejectError = "delete_evidence_required"
				hash, _ := assetplane.ItemHash(batch.Plane, prep.item)
				prep.itemHash = hash
				out = append(out, prep)
				continue
			}
		}
		if prep.assessment.Candidate && batch.Plane == assetplane.PlaneIntranet &&
			prep.item.Kind == "host" && prep.assessment.CandidateReason == "missing_host_location" &&
			(batch.NetworkScopeID > 0 || (inCtx.JobNetworkScopeID != nil && *inCtx.JobNetworkScopeID > 0)) {
			prep.assessment.Candidate = false
			prep.assessment.CandidateReason = ""
		}
		hash, hashErr := assetplane.ItemHash(batch.Plane, prep.item)
		if hashErr != nil {
			return nil, assetplane.IngestErrorf("invalid_item", "item could not be hashed")
		}
		prep.itemHash = hash
		out = append(out, prep)
	}
	return out, nil
}

func ingestErrorCode(err error) string {
	var ie *assetplane.IngestError
	if errors.As(err, &ie) && ie.Code != "" {
		return ie.Code
	}
	return "rejected"
}

func insertIngestItemRecordTx(tx *sql.Tx, batchID int64, ordinal int, itemHash, plane, kind string, r assetplane.IngestItemResult) error {
	warnings, err := json.Marshal(r.Warnings)
	if err != nil {
		warnings = []byte("[]")
	}
	_, err = tx.Exec(`
INSERT INTO asset_ingest_items(batch_id, ordinal, item_hash, plane, kind, outcome, asset_ref_id, candidate_id, warnings)
VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,0),NULLIF($8,0),$9::jsonb)`,
		batchID, ordinal, itemHash, plane, kind, r.Status, r.RefID, r.CandidateID, string(warnings))
	return err
}

func (svc *AssetIngestService) replayBatchTxWithSource(tx *sql.Tx, ownerScopeID int64, batch assetplane.IngestBatch, sourceKind, sourceID, payloadHash string) (*assetplane.IngestResult, error) {
	var id int64
	var existingHash string
	var resultRaw []byte
	err := tx.QueryRow(`
SELECT id, payload_sha256, result
FROM asset_ingest_batches
WHERE owner_scope_id=$1 AND plane=$2 AND source_kind=$3 AND source_id=$4
  AND idempotency_key=$5 AND idempotency_key <> ''`,
		ownerScopeID, batch.Plane, sourceKind, sourceID, batch.IdempotencyKey).Scan(&id, &existingHash, &resultRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if existingHash != payloadHash {
		return nil, assetplane.IngestErrorf("idempotency_key_reused", "idempotency key was already used with a different payload")
	}
	var out assetplane.IngestResult
	if err := json.Unmarshal(resultRaw, &out); err != nil {
		return nil, assetplane.IngestErrorf("replay_unavailable", "stored batch result could not be replayed")
	}
	out.Replayed = true
	return &out, nil
}

func (svc *AssetIngestService) resolveIngestScopeTx(tx *sql.Tx, inCtx assetplane.IngestContext, batch *assetplane.IngestBatch) (companyID, ownerScopeID int64, err error) {
	companyID = batch.CompanyID
	if inCtx.RestrictByCompanies {
		allowed := map[int64]bool{}
		for _, id := range inCtx.AllowedCompanies {
			if id > 0 {
				allowed[id] = true
			}
		}
		if companyID > 0 {
			if !allowed[companyID] {
				return 0, 0, assetplane.IngestErrorf("forbidden_company", "company is outside the approved task scope")
			}
		} else if len(allowed) == 1 {
			for id := range allowed {
				companyID = id
			}
		} else if len(allowed) == 0 {
			return 0, 0, assetplane.IngestErrorf("company_required", "no approved company is available in this task")
		} else {
			return 0, 0, assetplane.IngestErrorf("company_required", "company_id is required when multiple companies are approved")
		}
	}
	if batch.Plane == assetplane.PlaneIntranet || batch.Plane == assetplane.PlaneCloud {
		if companyID <= 0 {
			return 0, 0, assetplane.IngestErrorf("owner_company_required", "intranet and cloud ingests require a real company")
		}
	}
	if companyID > 0 {
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1)`, companyID).Scan(&exists); err != nil {
			return 0, 0, err
		}
		if !exists {
			return 0, 0, assetplane.IngestErrorf("company_not_found", "company was not found")
		}
		err := tx.QueryRow(`
SELECT id FROM asset_owner_scopes WHERE kind='company' AND company_id=$1`, companyID).Scan(&ownerScopeID)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRow(`
INSERT INTO asset_owner_scopes(kind, company_id) VALUES ('company',$1)
ON CONFLICT (company_id) WHERE kind='company' DO UPDATE SET updated_at=now()
RETURNING id`, companyID).Scan(&ownerScopeID)
		}
		if err != nil {
			return 0, 0, err
		}
		batch.CompanyID = companyID
		return companyID, ownerScopeID, nil
	}
	if batch.Plane != assetplane.PlaneExternal {
		return 0, 0, assetplane.IngestErrorf("owner_company_required", "a real company is required")
	}
	err = tx.QueryRow(`SELECT id FROM asset_owner_scopes WHERE kind='unassigned' LIMIT 1`).Scan(&ownerScopeID)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(`INSERT INTO asset_owner_scopes(kind) VALUES ('unassigned') RETURNING id`).Scan(&ownerScopeID)
	}
	if err != nil {
		return 0, 0, err
	}
	return 0, ownerScopeID, nil
}

func (svc *AssetIngestService) applyIngestItemTx(env *ingestTxEnv, prep preparedIngestItem, base assetplane.IngestItemResult) (assetplane.IngestItemResult, error) {
	if prep.assessment.Candidate {
		id, err := svc.upsertCandidateTx(env, prep, "candidate:"+prep.assessment.CandidateReason,
			map[string]any{"identifiers": prep.item.Identifiers, "fields": prep.item.Fields}, prep.item.Evidence,
			prep.assessment.CandidateReason)
		if err != nil {
			return base, err
		}
		base.Status = assetplane.StatusCandidate
		base.CandidateID = id
		base.Warnings = append(base.Warnings, prep.assessment.CandidateReason)
		return base, nil
	}
	var result assetplane.IngestItemResult
	var err error
	switch env.plane {
	case assetplane.PlaneIntranet:
		result, err = svc.applyIntranetItemTx(env, prep)
	case assetplane.PlaneCloud:
		result, err = svc.applyCloudItemTx(env, prep)
	default:
		err = assetplane.IngestErrorf("unsupported_plane", "plane is not supported")
	}
	if err != nil {
		return base, err
	}
	result.Index = base.Index
	result.ClientID = base.ClientID
	result.Kind = base.Kind
	result.Warnings = append(base.Warnings, result.Warnings...)
	return result, nil
}

func (svc *AssetIngestService) upsertCandidateTx(env *ingestTxEnv, prep preparedIngestItem, key string, payload, evidence map[string]any, reason string) (int64, error) {
	keyHash, err := assetplane.HashJSON(payload)
	if err != nil {
		keyHash = "unhashable"
	}
	candidateKey := strings.TrimSpace(key) + ":" + keyHash
	payloadRaw, _ := json.Marshal(payload)
	evidenceRaw, _ := json.Marshal(evidence)
	if env.dryRun {
		var id int64
		err := env.tx.QueryRow(`
SELECT id FROM asset_candidates
WHERE owner_scope_id=$1 AND plane=$2 AND kind=$3 AND candidate_key=$4 AND source_kind=$5 AND source_id=$6`,
			env.ownerScopeID, env.plane, prep.item.Kind, candidateKey, env.sourceKind, env.sourceID).Scan(&id)
		if err == nil {
			return id, nil
		}
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	var id int64
	err = env.tx.QueryRowContext(env.ctx, `
INSERT INTO asset_candidates(owner_scope_id, plane, kind, candidate_key, payload, evidence, confidence,
                             source_kind, source_id, state)
VALUES ($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7,$8,$9,'pending')
ON CONFLICT (owner_scope_id, plane, kind, candidate_key, source_kind, source_id) DO UPDATE SET
    payload = EXCLUDED.payload,
    evidence = asset_candidates.evidence || EXCLUDED.evidence,
    confidence = GREATEST(asset_candidates.confidence, EXCLUDED.confidence),
    updated_at = now()
RETURNING id`, env.ownerScopeID, env.plane, prep.item.Kind, candidateKey, string(payloadRaw), string(evidenceRaw),
		prep.confidence, env.sourceKind, env.sourceID).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (svc *AssetIngestService) applyIngestRelationsTx(env *ingestTxEnv, prepared []preparedIngestItem, result *assetplane.IngestResult) error {
	if len(env.batch.Relations) == 0 {
		return nil
	}
	indexByClient := map[string]preparedIngestItem{}
	for _, prep := range prepared {
		if prep.item.ClientID != "" {
			indexByClient[prep.item.ClientID] = prep
		}
	}
	resolve := func(clientID string, refID int64) (int64, error) {
		if clientID != "" {
			id := env.refByClient[clientID]
			if id <= 0 {
				return 0, assetplane.IngestErrorf("relation_unresolved", "relation endpoint %q did not resolve to an asset", clientID)
			}
			return id, nil
		}
		if refID <= 0 {
			return 0, assetplane.IngestErrorf("invalid_relation", "relation endpoint is required")
		}
		var owner int64
		var plane string
		err := env.tx.QueryRow(`SELECT owner_scope_id, plane FROM asset_refs WHERE id=$1`, refID).Scan(&owner, &plane)
		if errors.Is(err, sql.ErrNoRows) || owner != env.ownerScopeID {
			return 0, assetplane.IngestErrorf("invalid_relation_endpoint", "relation endpoint is not accessible")
		}
		if err != nil {
			return 0, err
		}
		_ = plane
		return refID, nil
	}
	for i := range env.batch.Relations {
		rel := env.batch.Relations[i]
		fromRef, err := resolve(rel.FromClientID, rel.FromRefID)
		if err != nil {
			if env.batch.OnError == assetplane.OnErrorAbort {
				return err
			}
			result.Warnings = append(result.Warnings, "relation_rejected:"+ingestErrorCode(err))
			continue
		}
		toRef, err := resolve(rel.ToClientID, rel.ToRefID)
		if err != nil {
			if env.batch.OnError == assetplane.OnErrorAbort {
				return err
			}
			result.Warnings = append(result.Warnings, "relation_rejected:"+ingestErrorCode(err))
			continue
		}
		if fromRef == toRef {
			continue
		}
		conf := 0.8
		if rel.Confidence != nil {
			conf = *rel.Confidence
		}
		if conf > env.confidenceCap {
			conf = env.confidenceCap
		}
		savepoint := fmt.Sprintf("ingest_relation_%d", i)
		if _, err := env.tx.ExecContext(env.ctx, "SAVEPOINT "+savepoint); err != nil {
			return err
		}
		if err := env.p.relateAs(fromRef, toRef, rel.Kind, rel.Direction, conf, rel.State, rel.Evidence, env.sourceKind, env.sourceID); err != nil {
			if rbErr := rollbackToSavepoint(env.ctx, env.tx, savepoint); rbErr != nil {
				return errors.Join(err, rbErr)
			}
			return err
		}
		if _, err := env.tx.ExecContext(env.ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
			return err
		}
	}
	return nil
}

func (svc *AssetIngestService) ensureSnapshotChunkTx(tx *sql.Tx, env *ingestTxEnv) (int64, time.Time, error) {
	if env.batch.Mode != assetplane.ModeFullSnapshot || env.batch.Snapshot == nil {
		return 0, time.Time{}, nil
	}
	snap := env.batch.Snapshot
	var startedAt time.Time
	if snap.StartedAt != nil && !snap.StartedAt.IsZero() {
		startedAt = snap.StartedAt.UTC().Truncate(time.Microsecond)
	}
	var id int64
	var status, existingHash string
	var chunkCount int
	var staleText string
	var existingStart time.Time
	var createdAt time.Time
	err := tx.QueryRowContext(env.ctx, `
SELECT id, status, chunk_count, COALESCE(array_to_json(stale_kinds)::text,'[]'), manifest_hash, started_at, created_at
FROM asset_ingest_snapshots
WHERE owner_scope_id=$1 AND plane=$2 AND source_kind=$3 AND source_id=$4 AND snapshot_key=$5
FOR UPDATE`,
		env.ownerScopeID, env.plane, env.sourceKind, env.sourceID, snap.Key,
	).Scan(&id, &status, &chunkCount, &staleText, &existingHash, &existingStart, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		if env.dryRun {
			if startedAt.IsZero() {
				startedAt = env.now.UTC().Truncate(time.Microsecond)
			}
			return 0, startedAt, nil
		}
		if startedAt.IsZero() {
			startedAt = env.now.UTC().Truncate(time.Microsecond)
		}
		manifestHash, err := snapshotManifestHash(env.ownerScopeID, env.plane, env.sourceKind, env.sourceID,
			snap.Key, startedAt, snap.ChunkCount, snap.StaleKinds)
		if err != nil {
			return 0, time.Time{}, assetplane.IngestErrorf("invalid_snapshot", "snapshot manifest could not be hashed")
		}
		staleRaw := marshalStringArray(normalizedStaleKinds(snap.StaleKinds))
		err = tx.QueryRowContext(env.ctx, `
INSERT INTO asset_ingest_snapshots(owner_scope_id, plane, source_kind, source_id, snapshot_key,
                                   started_at, chunk_count, stale_kinds, manifest_hash, status)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8::text[],$9,'open')
ON CONFLICT (owner_scope_id, plane, source_kind, source_id, snapshot_key) DO NOTHING
RETURNING id`,
			env.ownerScopeID, env.plane, env.sourceKind, env.sourceID, snap.Key,
			startedAt, snap.ChunkCount, staleRaw, manifestHash).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, time.Time{}, assetplane.IngestErrorf("snapshot_conflict", "snapshot was created concurrently; retry")
		}
		if err != nil {
			return 0, time.Time{}, err
		}
		return id, startedAt, nil
	}
	if err != nil {
		return 0, time.Time{}, err
	}
	if status == "open" && env.now.Sub(createdAt) > assetplane.SnapshotTTL {
		expired := assetplane.IngestErrorf("snapshot_expired", "snapshot exceeded its TTL; start a new snapshot")
		return 0, time.Time{}, &snapshotLifecycleError{
			snapshotID: id, expire: true, dryRun: env.dryRun, err: expired,
		}
	}
	if status != "open" {
		return 0, time.Time{}, assetplane.IngestErrorf("snapshot_not_open", "snapshot is %s and no longer accepts chunks", status)
	}
	sameStart := startedAt.IsZero() ||
		existingStart.UTC().Truncate(time.Microsecond).Equal(startedAt.UTC().Truncate(time.Microsecond))
	manifestHash, herr := snapshotManifestHash(env.ownerScopeID, env.plane, env.sourceKind, env.sourceID,
		snap.Key, existingStart, snap.ChunkCount, snap.StaleKinds)
	if herr != nil {
		return 0, time.Time{}, assetplane.IngestErrorf("invalid_snapshot", "snapshot manifest could not be hashed")
	}
	var existingKinds []string
	_ = json.Unmarshal([]byte(staleText), &existingKinds)
	if chunkCount != snap.ChunkCount || existingHash != manifestHash || !sameStart ||
		!equalStringSets(existingKinds, snap.StaleKinds) {
		return 0, time.Time{}, assetplane.IngestErrorf("snapshot_manifest_mismatch", "chunk metadata differs from the snapshot manifest")
	}
	if !env.dryRun {
		var chunkExists bool
		if err := tx.QueryRowContext(env.ctx, `
SELECT EXISTS(SELECT 1 FROM asset_ingest_batches WHERE snapshot_id=$1 AND chunk_index=$2)`,
			id, snap.ChunkIndex).Scan(&chunkExists); err != nil {
			return 0, time.Time{}, err
		}
		if chunkExists {
			return 0, time.Time{}, assetplane.IngestErrorf("snapshot_chunk_exists", "snapshot chunk %d was already submitted", snap.ChunkIndex)
		}
	}
	return id, existingStart, nil
}

func (svc *AssetIngestService) backfillScopeTx(tx *sql.Tx, ownerScopeID int64, plane string) error {
	return svc.backfillIdentifiersAndClaimsTx(tx, ownerScopeID, plane)
}

func (svc *AssetIngestService) logIngestSummary(env *ingestTxEnv, result *assetplane.IngestResult) {
	if result == nil {
		return
	}
	// Operational metrics only: never include evidence, company names or
	// source payloads. Keeping the summary structured makes it safe to ship
	// through standard log aggregation.
	sourceKind := ""
	if env != nil {
		sourceKind = env.sourceKind
	}
	attrs := []any{
		"batch_id", result.BatchID,
		"plane", result.Plane,
		"source_kind", sourceKind,
		"counts", result.Counts,
		"warnings_count", len(result.Warnings),
	}
	if result.SnapshotID > 0 {
		attrs = append(attrs, "snapshot_id", result.SnapshotID)
	}
	ctx := context.Background()
	if env != nil && env.ctx != nil {
		ctx = env.ctx
	}
	slog.InfoContext(ctx, "asset ingest batch processed", attrs...)
}

func sortedStringKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func toFloat64Any(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

var _ = fmt.Sprintf
