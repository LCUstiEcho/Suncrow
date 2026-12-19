package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

type IngestBatchFilter struct {
	OwnerScopeID int64
	AllCompanies bool
	Plane        string
	SourceKind   string
	Status       string
	Limit        int
	Offset       int
}

type IngestBatchSummary struct {
	ID             int64           `json:"id"`
	OwnerScopeID   int64           `json:"owner_scope_id"`
	Plane          string          `json:"plane"`
	SourceKind     string          `json:"source_kind"`
	SourceID       string          `json:"source_id"`
	ActorKind      string          `json:"actor_kind,omitempty"`
	ActorID        string          `json:"actor_id,omitempty"`
	TaskID         *int64          `json:"task_id,omitempty"`
	JobID          *int64          `json:"job_id,omitempty"`
	RunID          *int64          `json:"run_id,omitempty"`
	SnapshotID     *int64          `json:"snapshot_id,omitempty"`
	ChunkIndex     *int            `json:"chunk_index,omitempty"`
	SnapshotFinal  bool            `json:"snapshot_final,omitempty"`
	Mode           string          `json:"mode"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
	OnError        string          `json:"on_error"`
	ItemCount      int             `json:"item_count"`
	Status         string          `json:"status"`
	Summary        json.RawMessage `json:"summary,omitempty"`
	Result         json.RawMessage `json:"result,omitempty"`
	Error          string          `json:"error,omitempty"`
	StartedAt      time.Time       `json:"started_at"`
	CommittedAt    *time.Time      `json:"committed_at,omitempty"`
	FinishedAt     *time.Time      `json:"finished_at,omitempty"`
}

type IngestItemRecord struct {
	ID          int64           `json:"id"`
	BatchID     int64           `json:"batch_id"`
	Ordinal     int             `json:"ordinal"`
	ItemHash    string          `json:"item_hash"`
	Plane       string          `json:"plane"`
	Kind        string          `json:"kind"`
	Outcome     string          `json:"outcome"`
	AssetRefID  *int64          `json:"asset_ref_id,omitempty"`
	CandidateID *int64          `json:"candidate_id,omitempty"`
	Warnings    json.RawMessage `json:"warnings"`
	CreatedAt   time.Time       `json:"created_at"`
}

type AssetCandidateFilter struct {
	OwnerScopeID int64
	AllCompanies bool
	Plane        string
	Kind         string
	State        string
	SourceKind   string
	Limit        int
	Offset       int
}

type AssetCandidate struct {
	ID               int64           `json:"id"`
	OwnerScopeID     int64           `json:"owner_scope_id"`
	Plane            string          `json:"plane"`
	Kind             string          `json:"kind"`
	CandidateKey     string          `json:"candidate_key"`
	Payload          json.RawMessage `json:"payload"`
	Evidence         json.RawMessage `json:"evidence"`
	Confidence       float64         `json:"confidence"`
	SourceKind       string          `json:"source_kind"`
	SourceID         string          `json:"source_id"`
	State            string          `json:"state"`
	ResolvedRefID    *int64          `json:"resolved_ref_id,omitempty"`
	ResolutionReason string          `json:"resolution_reason,omitempty"`
	ResolvedBy       string          `json:"resolved_by,omitempty"`
	ResolvedAt       *time.Time      `json:"resolved_at,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

func normalizePage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func scanIngestBatch(row interface{ Scan(...any) error }, withResult bool) (IngestBatchSummary, error) {
	var b IngestBatchSummary
	var summary, result []byte
	var taskID, jobID, runID, snapshotID sql.NullInt64
	var chunkIndex sql.NullInt32
	var committed, finished sql.NullTime
	cols := []any{
		&b.ID, &b.OwnerScopeID, &b.Plane, &b.SourceKind, &b.SourceID,
		&b.ActorKind, &b.ActorID, &taskID, &jobID, &runID, &snapshotID,
		&chunkIndex, &b.SnapshotFinal, &b.Mode, &b.IdempotencyKey, &b.OnError,
		&b.ItemCount, &b.Status, &summary, &b.Error, &b.StartedAt, &committed, &finished,
	}
	if withResult {
		cols = append(cols, &result)
	}
	if err := row.Scan(cols...); err != nil {
		return b, err
	}
	if taskID.Valid {
		b.TaskID = &taskID.Int64
	}
	if jobID.Valid {
		b.JobID = &jobID.Int64
	}
	if runID.Valid {
		b.RunID = &runID.Int64
	}
	if snapshotID.Valid {
		b.SnapshotID = &snapshotID.Int64
	}
	if chunkIndex.Valid {
		v := int(chunkIndex.Int32)
		b.ChunkIndex = &v
	}
	if committed.Valid {
		t := committed.Time
		b.CommittedAt = &t
	}
	if finished.Valid {
		t := finished.Time
		b.FinishedAt = &t
	}
	if len(summary) > 0 {
		b.Summary = append(json.RawMessage(nil), summary...)
	}
	if withResult && len(result) > 0 {
		b.Result = append(json.RawMessage(nil), result...)
	}
	return b, nil
}

func (svc *AssetIngestService) ListIngestBatches(ctx context.Context, filter IngestBatchFilter) ([]IngestBatchSummary, int, error) {
	if filter.OwnerScopeID <= 0 && !filter.AllCompanies {
		return nil, 0, assetplane.IngestErrorf("owner_company_required", "owner scope is required")
	}
	limit, offset := normalizePage(filter.Limit, filter.Offset)
	where := []string{}
	args := []any{}
	if filter.AllCompanies {
		where = append(where, "owner_scope_id IN (SELECT id FROM asset_owner_scopes WHERE kind='company')")
	} else {
		args = append(args, filter.OwnerScopeID)
		where = append(where, "owner_scope_id = $1")
	}
	add := func(cond string, value any) {
		args = append(args, value)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+ingestItoa(len(args))))
	}
	if filter.Plane != "" {
		add("plane = ?", filter.Plane)
	}
	if filter.SourceKind != "" {
		add("source_kind = ?", filter.SourceKind)
	}
	if filter.Status != "" {
		add("status = ?", filter.Status)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := svc.db.QueryRowContext(ctx, `SELECT count(*) FROM asset_ingest_batches WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := svc.db.QueryContext(ctx, `
SELECT id, owner_scope_id, plane, source_kind, source_id, actor_kind, actor_id,
       task_id, job_id, run_id, snapshot_id, chunk_index, snapshot_final, mode,
       idempotency_key, on_error, item_count, status, summary, error, started_at,
       committed_at, finished_at
FROM asset_ingest_batches
WHERE `+clause+`
ORDER BY started_at DESC, id DESC
LIMIT $`+ingestItoa(len(args)+1)+` OFFSET $`+ingestItoa(len(args)+2), queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]IngestBatchSummary, 0)
	for rows.Next() {
		b, err := scanIngestBatch(rows, false)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, b)
	}
	return out, total, rows.Err()
}

func (svc *AssetIngestService) GetIngestBatch(ctx context.Context, ownerScopeID int64, plane string, id int64) (*IngestBatchSummary, error) {
	if ownerScopeID <= 0 {
		return nil, assetplane.IngestErrorf("owner_company_required", "owner scope is required")
	}
	row := svc.db.QueryRowContext(ctx, `
SELECT id, owner_scope_id, plane, source_kind, source_id, actor_kind, actor_id,
       task_id, job_id, run_id, snapshot_id, chunk_index, snapshot_final, mode,
       idempotency_key, on_error, item_count, status, summary, error, started_at,
       committed_at, finished_at, result
FROM asset_ingest_batches
WHERE id=$1 AND owner_scope_id=$2 AND ($3='' OR plane=$3)`, id, ownerScopeID, plane)
	b, err := scanIngestBatch(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, assetplane.IngestErrorf("batch_not_found", "batch was not found")
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (svc *AssetIngestService) ListIngestBatchItems(ctx context.Context, ownerScopeID int64, plane string, batchID int64, limit, offset int) ([]IngestItemRecord, int, error) {
	if ownerScopeID <= 0 {
		return nil, 0, assetplane.IngestErrorf("owner_company_required", "owner scope is required")
	}
	limit, offset = normalizePage(limit, offset)
	var exists bool
	if err := svc.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM asset_ingest_batches WHERE id=$1 AND owner_scope_id=$2 AND ($3='' OR plane=$3))`,
		batchID, ownerScopeID, plane).Scan(&exists); err != nil {
		return nil, 0, err
	}
	if !exists {
		return nil, 0, assetplane.IngestErrorf("batch_not_found", "batch was not found")
	}
	var total int
	if err := svc.db.QueryRowContext(ctx, `SELECT count(*) FROM asset_ingest_items WHERE batch_id=$1`, batchID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := svc.db.QueryContext(ctx, `
SELECT id, batch_id, ordinal, item_hash, plane, kind, outcome, asset_ref_id, candidate_id, warnings, created_at
FROM asset_ingest_items
WHERE batch_id=$1
ORDER BY ordinal
LIMIT $2 OFFSET $3`, batchID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]IngestItemRecord, 0)
	for rows.Next() {
		var r IngestItemRecord
		var refID, candidateID sql.NullInt64
		var warnings []byte
		if err := rows.Scan(&r.ID, &r.BatchID, &r.Ordinal, &r.ItemHash, &r.Plane, &r.Kind, &r.Outcome,
			&refID, &candidateID, &warnings, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		if refID.Valid {
			r.AssetRefID = &refID.Int64
		}
		if candidateID.Valid {
			r.CandidateID = &candidateID.Int64
		}
		r.Warnings = append(json.RawMessage(nil), warnings...)
		out = append(out, r)
	}
	return out, total, rows.Err()
}

func (svc *AssetIngestService) ListCandidates(ctx context.Context, filter AssetCandidateFilter) ([]AssetCandidate, int, error) {
	if filter.OwnerScopeID <= 0 && !filter.AllCompanies {
		return nil, 0, assetplane.IngestErrorf("owner_company_required", "owner scope is required")
	}
	limit, offset := normalizePage(filter.Limit, filter.Offset)
	where := []string{}
	args := []any{}
	if filter.AllCompanies {
		where = append(where, "owner_scope_id IN (SELECT id FROM asset_owner_scopes WHERE kind='company')")
	} else {
		args = append(args, filter.OwnerScopeID)
		where = append(where, "owner_scope_id = $1")
	}
	add := func(cond string, value any) {
		args = append(args, value)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+ingestItoa(len(args))))
	}
	if filter.Plane != "" {
		add("plane = ?", filter.Plane)
	}
	if filter.Kind != "" {
		add("kind = ?", filter.Kind)
	}
	if filter.State != "" {
		add("state = ?", filter.State)
	}
	if filter.SourceKind != "" {
		add("source_kind = ?", filter.SourceKind)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := svc.db.QueryRowContext(ctx, `SELECT count(*) FROM asset_candidates WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := svc.db.QueryContext(ctx, `
SELECT id, owner_scope_id, plane, kind, candidate_key, payload, evidence, confidence,
       source_kind, source_id, state, resolved_ref_id, resolution_reason, resolved_by, resolved_at,
       created_at, updated_at
FROM asset_candidates
WHERE `+clause+`
ORDER BY updated_at DESC, id DESC
LIMIT $`+ingestItoa(len(args)+1)+` OFFSET $`+ingestItoa(len(args)+2), queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]AssetCandidate, 0)
	for rows.Next() {
		var c AssetCandidate
		var payload, evidence []byte
		var resolved sql.NullInt64
		var resolvedAt sql.NullTime
		if err := rows.Scan(&c.ID, &c.OwnerScopeID, &c.Plane, &c.Kind, &c.CandidateKey, &payload, &evidence,
			&c.Confidence, &c.SourceKind, &c.SourceID, &c.State, &resolved, &c.ResolutionReason, &c.ResolvedBy, &resolvedAt,
			&c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, 0, err
		}
		c.Payload = append(json.RawMessage(nil), payload...)
		c.Evidence = append(json.RawMessage(nil), evidence...)
		if resolved.Valid {
			c.ResolvedRefID = &resolved.Int64
		}
		c.ResolvedAt = nullTimePtr(resolvedAt)
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// ResolveCandidate applies an explicit operator decision to a pending
// candidate: promote, merge into an existing object, or reject.
// reason is trimmed and stored on the candidate row and in the audit detail.
func (svc *AssetIngestService) ResolveCandidate(ctx context.Context, ownerScopeID int64, plane string, candidateID int64, action string, targetRefID int64, actor, reason string) (*AssetCandidate, *assetplane.IngestItemResult, error) {
	if ownerScopeID <= 0 {
		return nil, nil, assetplane.IngestErrorf("owner_company_required", "owner scope is required")
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 500 {
		return nil, nil, assetplane.IngestErrorf("reason_too_long", "reason must be at most 500 characters")
	}
	action = strings.ToLower(strings.TrimSpace(action))
	plane = strings.ToLower(strings.TrimSpace(plane))
	if action != "promote" && action != "merge" && action != "reject" {
		return nil, nil, assetplane.IngestErrorf("invalid_action", "action must be promote, merge or reject")
	}
	if !assetplane.ValidPlane(plane) {
		return nil, nil, assetplane.IngestErrorf("invalid_plane", "plane is invalid")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	row := tx.QueryRowContext(ctx, `
SELECT id, owner_scope_id, plane, kind, candidate_key, payload, evidence, confidence,
       source_kind, source_id, state, resolved_ref_id, resolution_reason, resolved_by, resolved_at,
       created_at, updated_at
FROM asset_candidates
WHERE id=$1 AND owner_scope_id=$2 AND plane=$3
FOR UPDATE`, candidateID, ownerScopeID, plane)
	var cand AssetCandidate
	var payload, evidence []byte
	var resolved sql.NullInt64
	var resolvedAt sql.NullTime
	err = row.Scan(&cand.ID, &cand.OwnerScopeID, &cand.Plane, &cand.Kind, &cand.CandidateKey,
		&payload, &evidence, &cand.Confidence, &cand.SourceKind, &cand.SourceID, &cand.State,
		&resolved, &cand.ResolutionReason, &cand.ResolvedBy, &resolvedAt, &cand.CreatedAt, &cand.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, assetplane.IngestErrorf("candidate_not_found", "candidate was not found")
	}
	if err != nil {
		return nil, nil, err
	}
	cand.Payload = payload
	cand.Evidence = evidence
	cand.ResolvedAt = nullTimePtr(resolvedAt)
	now := svc.nowUTC()
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "operator"
	}
	if cand.State != "pending" {
		// Idempotent replay of the same operator decision.
		switch {
		case action == "reject" && cand.State == "rejected":
			return &cand, nil, nil
		case action == "merge" && cand.State == "merged" && cand.ResolvedRefID != nil && *cand.ResolvedRefID == targetRefID:
			return &cand, nil, nil
		case action == "promote" && cand.State == "promoted" && cand.ResolvedRefID != nil:
			return &cand, &assetplane.IngestItemResult{
				Kind: cand.Kind, Status: assetplane.StatusUnchanged, RefID: *cand.ResolvedRefID,
			}, nil
		default:
			return nil, nil, assetplane.IngestErrorf("candidate_not_pending", "candidate is %s", cand.State)
		}
	}
	var detail map[string]any
	switch action {
	case "reject":
		if _, err := tx.ExecContext(ctx, `UPDATE asset_candidates SET state='rejected', updated_at=$2, resolution_reason=$3, resolved_by=$4, resolved_at=$2 WHERE id=$1`, candidateID, now, reason, actor); err != nil {
			return nil, nil, err
		}
		cand.State = "rejected"
		cand.UpdatedAt = now
		cand.ResolutionReason = reason
		cand.ResolvedBy = actor
		cand.ResolvedAt = &now
		detail = map[string]any{"candidate_id": candidateID, "kind": cand.Kind, "action": "reject", "reason": reason}
		if err := insertIngestAuditTx(tx, 0, ownerScopeID, ownerScopeID, actor, "candidate_reject", detail); err != nil {
			return nil, nil, err
		}
	case "merge":
		if targetRefID <= 0 {
			return nil, nil, assetplane.IngestErrorf("target_required", "merge requires target_ref_id")
		}
		if err := validateScopedRefTx(tx, ownerScopeID, plane, cand.Kind, targetRefID); err != nil {
			return nil, nil, assetplane.IngestErrorf("invalid_target", "target reference is not accessible")
		}
		_, ids, fields := decodeCandidatePayload(cand.Payload)
		evidence := decodeIngestJSONMap(cand.Evidence)
		sourceKind, sourceID := candidateSource(cand)
		item := assetplane.IngestItem{
			Kind: cand.Kind, TargetRefID: targetRefID,
			Identifiers: ids, Fields: fields, Evidence: evidence,
		}
		if plane == assetplane.PlaneExternal {
			if len(fields) == 0 {
				return nil, nil, assetplane.IngestErrorf("candidate_not_mergable", "candidate has no fields to merge into the target")
			}
			prep, err := prepareCandidateItem(plane, item, cand, now)
			if err != nil {
				return nil, nil, err
			}
			env := svc.candidateEnv(ctx, tx, ownerScopeID, plane, sourceKind, sourceID, actor, "candidate_merge", now)
			if _, err := svc.correctLegacyExternalTx(tx, env, prep); err != nil {
				return nil, nil, err
			}
		} else {
			env := svc.candidateEnv(ctx, tx, ownerScopeID, plane, sourceKind, sourceID, actor, "candidate_merge", now)
			prep, err := prepareCandidateItem(plane, item, cand, now)
			if err != nil {
				return nil, nil, err
			}
			prep.assessment.Candidate = false
			prep.assessment.CandidateReason = ""
			env.p.seenAt = now
			res, err := svc.applyIngestItemTx(env, prep, assetplane.IngestItemResult{Kind: cand.Kind})
			if err != nil {
				var ie *assetplane.IngestError
				if errors.As(err, &ie) {
					return nil, nil, err
				}
				return nil, nil, err
			}
			if res.Status == assetplane.StatusCandidate || res.Status == assetplane.StatusConflict {
				return nil, nil, assetplane.IngestErrorf("candidate_not_mergable", "candidate evidence conflicts with the target object")
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE asset_candidates SET state='merged', resolved_ref_id=$2, updated_at=$3, resolution_reason=$4, resolved_by=$5, resolved_at=$3 WHERE id=$1`, candidateID, targetRefID, now, reason, actor); err != nil {
			return nil, nil, err
		}
		cand.State = "merged"
		cand.ResolvedRefID = &targetRefID
		cand.UpdatedAt = now
		cand.ResolutionReason = reason
		cand.ResolvedBy = actor
		cand.ResolvedAt = &now
		detail = map[string]any{"candidate_id": candidateID, "target_ref_id": targetRefID, "kind": cand.Kind, "action": "merge", "reason": reason}
		if err := insertIngestAuditTx(tx, targetRefID, ownerScopeID, ownerScopeID, actor, "candidate_merge", detail); err != nil {
			return nil, nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
		return &cand, nil, nil
	case "promote":
		if plane == assetplane.PlaneExternal {
			_, ids, fields := decodeCandidatePayload(cand.Payload)
			evidence := decodeIngestJSONMap(cand.Evidence)
			item := assetplane.IngestItem{Kind: cand.Kind, Identifiers: ids, Fields: fields, Evidence: evidence}
			assessment, nerr := assetplane.NormalizeAndValidateItem(plane, &item)
			if nerr != nil {
				return nil, nil, assetplane.IngestErrorf("candidate_not_promotable", "candidate evidence cannot be promoted: %s", ingestErrorCode(nerr))
			}
			if assessment.Candidate {
				return nil, nil, assetplane.IngestErrorf("candidate_not_promotable", "candidate still lacks minimum identifying evidence: %s", assessment.CandidateReason)
			}
			companyID, err := candidateCompanyIDTx(tx, ownerScopeID)
			if err != nil {
				return nil, nil, err
			}
			sourceKind, sourceID := candidateSource(cand)
			inCtx := assetplane.IngestContext{
				SourceKind: sourceKind, SourceID: sourceID,
				ActorKind: "operator", ActorID: actor,
				Method: "candidate_promote", Now: now,
			}
			batch := assetplane.IngestBatch{
				Plane: assetplane.PlaneExternal, CompanyID: companyID,
				Mode: assetplane.ModeObservation, OnError: assetplane.OnErrorAbort,
				Items: []assetplane.IngestItem{item},
			}
			res, err := svc.ingestExternalBatchTx(ctx, tx, inCtx, batch, now, false)
			if err != nil {
				return nil, nil, err
			}
			if len(res.Items) != 1 || res.Items[0].RefID <= 0 {
				return nil, nil, assetplane.IngestErrorf("candidate_not_promotable", "candidate did not resolve to a canonical object")
			}
			result := res.Items[0]
			if _, err := tx.ExecContext(ctx, `UPDATE asset_candidates SET state='promoted', resolved_ref_id=$2, updated_at=$3, resolution_reason=$4, resolved_by=$5, resolved_at=$3 WHERE id=$1`, candidateID, result.RefID, now, reason, actor); err != nil {
				return nil, nil, err
			}
			cand.State = "promoted"
			cand.ResolvedRefID = &result.RefID
			cand.UpdatedAt = now
			cand.ResolutionReason = reason
			cand.ResolvedBy = actor
			cand.ResolvedAt = &now
			detail = map[string]any{"candidate_id": candidateID, "ref_id": result.RefID, "kind": cand.Kind, "action": "promote", "reason": reason}
			if err := insertIngestAuditTx(tx, result.RefID, ownerScopeID, ownerScopeID, actor, "candidate_promote", detail); err != nil {
				return nil, nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, nil, err
			}
			return &cand, &result, nil
		}
		_, ids, fields := decodeCandidatePayload(cand.Payload)
		evidence := decodeIngestJSONMap(cand.Evidence)
		item := assetplane.IngestItem{
			Kind: cand.Kind, Identifiers: ids, Fields: fields, Evidence: evidence,
		}
		assessment, nerr := assetplane.NormalizeAndValidateItem(plane, &item)
		if nerr != nil {
			var ie *assetplane.IngestError
			if errors.As(nerr, &ie) {
				return nil, nil, assetplane.IngestErrorf("candidate_not_promotable", "candidate evidence cannot be promoted: %s", ie.Code)
			}
			return nil, nil, assetplane.IngestErrorf("candidate_not_promotable", "candidate evidence cannot be promoted")
		}
		if assessment.Candidate {
			return nil, nil, assetplane.IngestErrorf("candidate_not_promotable", "candidate still lacks minimum identifying evidence: %s", assessment.CandidateReason)
		}
		sourceKind, sourceID := candidateSource(cand)
		env := svc.candidateEnv(ctx, tx, ownerScopeID, plane, sourceKind, sourceID, actor, "candidate_promote", now)
		prep, err := prepareCandidateItem(plane, item, cand, now)
		if err != nil {
			return nil, nil, err
		}
		prep.assessment = assessment
		env.p.seenAt = now
		result, err := svc.applyIngestItemTx(env, prep, assetplane.IngestItemResult{Index: 0, Kind: item.Kind})
		if err != nil {
			return nil, nil, err
		}
		if result.Status == assetplane.StatusCandidate || result.Status == assetplane.StatusConflict || result.RefID <= 0 {
			return nil, nil, assetplane.IngestErrorf("candidate_not_promotable", "candidate did not resolve to a canonical object")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE asset_candidates SET state='promoted', resolved_ref_id=$2, updated_at=$3, resolution_reason=$4, resolved_by=$5, resolved_at=$3 WHERE id=$1`, candidateID, result.RefID, now, reason, actor); err != nil {
			return nil, nil, err
		}
		cand.State = "promoted"
		cand.ResolvedRefID = &result.RefID
		cand.UpdatedAt = now
		cand.ResolutionReason = reason
		cand.ResolvedBy = actor
		cand.ResolvedAt = &now
		detail = map[string]any{"candidate_id": candidateID, "ref_id": result.RefID, "kind": cand.Kind, "action": "promote", "reason": reason}
		if err := insertIngestAuditTx(tx, result.RefID, ownerScopeID, ownerScopeID, actor, "candidate_promote", detail); err != nil {
			return nil, nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
		return &cand, &result, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return &cand, nil, nil
}

func candidateSource(cand AssetCandidate) (string, string) {
	sourceKind := strings.TrimSpace(cand.SourceKind)
	if sourceKind == "" {
		sourceKind = "operator_import"
	}
	sourceID := strings.TrimSpace(cand.SourceID)
	if sourceID == "" {
		sourceID = "candidate:" + ingestItoa64(cand.ID)
	}
	return sourceKind, sourceID
}

func prepareCandidateItem(plane string, item assetplane.IngestItem, cand AssetCandidate, now time.Time) (preparedIngestItem, error) {
	assessment, err := assetplane.NormalizeAndValidateItem(plane, &item)
	if err != nil {
		return preparedIngestItem{}, assetplane.IngestErrorf("candidate_not_promotable", "candidate evidence cannot be normalized: %s", ingestErrorCode(err))
	}
	conf := cand.Confidence
	if conf <= 0 || conf > 1 {
		conf = 0.5
	}
	prep := preparedIngestItem{
		item: item, assessment: assessment, observedAt: now, confidence: conf,
	}
	hash, err := assetplane.ItemHash(plane, item)
	if err == nil {
		prep.itemHash = hash
	}
	return prep, nil
}

func (svc *AssetIngestService) candidateEnv(ctx context.Context, tx *sql.Tx, ownerScopeID int64, plane, sourceKind, sourceID, actor, method string, now time.Time) *ingestTxEnv {
	if strings.TrimSpace(sourceKind) == "" {
		sourceKind = "operator_import"
	}
	if strings.TrimSpace(sourceID) == "" {
		sourceID = "candidate"
	}
	priority := assetplane.SourcePriority(sourceKind)
	env := &ingestTxEnv{
		svc: svc, tx: tx, ctx: ctx,
		inCtx: assetplane.IngestContext{
			SourceKind: sourceKind, SourceID: sourceID,
			ActorKind: "operator", ActorID: actor, Method: method, Now: now,
		},
		ownerScopeID: ownerScopeID, plane: plane,
		sourceKind: sourceKind, sourceID: sourceID, method: method,
		actorKind: "operator", actorID: actor, priority: priority,
		confidenceCap: assetplane.SourceConfidenceCap(sourceKind),
		now:           now, refByClient: map[string]int64{},
	}
	env.p = &planeIngestTx{
		tx: tx, scopeID: ownerScopeID, plane: plane, sourceKind: sourceKind,
		sourceID: sourceID, seenAt: now, result: newEmptyApplyResult(),
		evidenceSet: map[int64]bool{},
	}
	return env
}

func candidateCompanyIDTx(tx *sql.Tx, ownerScopeID int64) (int64, error) {
	var companyID sql.NullInt64
	err := tx.QueryRow(`SELECT company_id FROM asset_owner_scopes WHERE id=$1`, ownerScopeID).Scan(&companyID)
	if err != nil {
		return 0, err
	}
	if companyID.Valid {
		return companyID.Int64, nil
	}
	return 0, nil
}

func decodeCandidatePayload(raw []byte) (map[string]any, map[string]any, map[string]any) {
	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	ids, _ := payload["identifiers"].(map[string]any)
	fields, _ := payload["fields"].(map[string]any)
	if ids == nil {
		ids = map[string]any{}
	}
	if fields == nil {
		fields = map[string]any{}
	}
	return payload, ids, fields
}

func decodeIngestJSONMap(raw []byte) map[string]any {
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func insertIngestAuditTx(tx *sql.Tx, entityRefID, fromScopeID, toScopeID int64, actor, action string, detail map[string]any) error {
	raw, _ := json.Marshal(detail)
	var entity any
	if entityRefID > 0 {
		entity = entityRefID
	}
	var to any
	if toScopeID > 0 {
		to = toScopeID
	}
	_, err := tx.Exec(`
INSERT INTO asset_scope_audit(entity_ref_id, action, from_owner_scope_id, to_owner_scope_id, actor, detail)
VALUES ($1,$2,$3,$4,$5,$6::jsonb)`, entity, action, fromScopeID, to, actor, string(raw))
	return err
}

// CorrectItem applies an explicit operator correction. Manual claims win over
// automated sources and the change is recorded in the audit trail.
func (svc *AssetIngestService) CorrectItem(ctx context.Context, ownerScopeID int64, plane string, refID int64, fields, evidence map[string]any, actor, reason string) (*assetplane.IngestItemResult, error) {
	if ownerScopeID <= 0 {
		return nil, assetplane.IngestErrorf("owner_company_required", "owner scope is required")
	}
	if refID <= 0 {
		return nil, assetplane.IngestErrorf("invalid_reference", "ref id is required")
	}
	if len(fields) == 0 {
		return nil, assetplane.IngestErrorf("empty_correction", "at least one field is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := svc.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var kind string
	if err := tx.QueryRow(`SELECT kind FROM asset_refs WHERE id=$1 AND owner_scope_id=$2 AND plane=$3`,
		refID, ownerScopeID, plane).Scan(&kind); errors.Is(err, sql.ErrNoRows) {
		return nil, assetplane.IngestErrorf("item_not_found", "asset item was not found")
	} else if err != nil {
		return nil, err
	}
	if table := ingestPlaneTables[plane][kind]; table != "" {
		statusColumn := planeStatusColumn(table)
		var active bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM `+table+` WHERE ref_id=$1 AND owner_scope_id=$2 AND `+statusColumn+` <> 'deleted')`,
			refID, ownerScopeID).Scan(&active); err != nil {
			return nil, err
		}
		if !active {
			return nil, assetplane.IngestErrorf("item_not_found", "asset item was not found")
		}
	}
	item := assetplane.IngestItem{
		Kind: kind, TargetRefID: refID, Identifiers: map[string]any{},
		Fields: fields, Evidence: evidence, Action: "observe",
	}
	assessment, err := assetplane.NormalizeAndValidateItem(plane, &item)
	if err != nil {
		var ie *assetplane.IngestError
		if errors.As(err, &ie) {
			return nil, assetplane.IngestErrorf("invalid_correction", "%s", ie.Code)
		}
		return nil, assetplane.IngestErrorf("invalid_correction", "correction fields are invalid")
	}
	// A correction targets an existing canonical object; it is never a
	// candidate creation, regardless of which fields the operator supplies.
	assessment.Candidate = false
	assessment.CandidateReason = ""
	now := svc.nowUTC()
	env := &ingestTxEnv{
		svc: svc, tx: tx, ctx: ctx,
		inCtx:        assetplane.IngestContext{SourceKind: "manual", SourceID: "correction", ActorKind: "operator", ActorID: actor, Method: "correction", Now: now},
		ownerScopeID: ownerScopeID, plane: plane, sourceKind: "manual", sourceID: "correction",
		method: "correction", actorKind: "operator", actorID: actor, priority: assetplane.SourcePriority("manual"),
		confidenceCap: 1.0, now: now, refByClient: map[string]int64{},
	}
	env.p = &planeIngestTx{
		tx: tx, scopeID: ownerScopeID, plane: plane, sourceKind: "manual",
		sourceID: "correction", seenAt: now, result: newEmptyApplyResult(),
		evidenceSet: map[int64]bool{},
	}
	prep := preparedIngestItem{
		index: 0, item: item, assessment: assessment, observedAt: now, confidence: 1.0,
	}
	var result assetplane.IngestItemResult
	if plane == assetplane.PlaneExternal {
		result, err = svc.correctLegacyExternalTx(tx, env, prep)
	} else {
		result, err = svc.applyIngestItemTx(env, prep, assetplane.IngestItemResult{Kind: kind})
	}
	if err != nil {
		return nil, err
	}
	if result.Status == assetplane.StatusCandidate || result.Status == assetplane.StatusConflict {
		return nil, assetplane.IngestErrorf("correction_rejected", "correction could not be applied")
	}
	detail := map[string]any{"fields": sortedStringKeys(fields), "reason": strings.TrimSpace(reason)}
	if err := insertIngestAuditTx(tx, refID, ownerScopeID, ownerScopeID, actor, "manual_correction", detail); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	result.RefID = refID
	return &result, nil
}

func ingestItoa(n int) string { return ingestItoa64(int64(n)) }

func ingestItoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
