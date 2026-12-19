package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/db"
)

const maxAssetIngestBody = 8 << 20

func (s *Server) assetIngestService() *db.AssetIngestService {
	if s.m == nil || s.m.pg == nil {
		return nil
	}
	return s.m.pg.AssetIngest()
}

func parseIngestPage(limitRaw, offsetRaw string) (int, int, error) {
	limit := 0
	offset := 0
	if raw := strings.TrimSpace(limitRaw); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return 0, 0, errors.New("limit must be a non-negative integer")
		}
		limit = value
	}
	if raw := strings.TrimSpace(offsetRaw); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return 0, 0, errors.New("offset must be a non-negative integer")
		}
		offset = value
	}
	return limit, offset, nil
}

// concreteIngestScope resolves the request owner scope for operations that
// address one record by id. Global "all companies" is only valid for list
// endpoints; intranet/cloud records additionally require a real company.
func (s *Server) concreteIngestScope(w http.ResponseWriter, r *http.Request, plane string) (db.AssetOwnerScope, bool) {
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return db.AssetOwnerScope{}, false
	}
	if scope.Kind == "all" {
		writeIngestError(w, assetplane.IngestErrorf("owner_company_required", "specify company_id or unassigned for this operation"))
		return db.AssetOwnerScope{}, false
	}
	if scope.Kind != "company" && plane != assetplane.PlaneExternal {
		writeIngestError(w, assetplane.IngestErrorf("owner_company_required", "%s operations require a real company", plane))
		return db.AssetOwnerScope{}, false
	}
	return scope, true
}

func ingestActor(r *http.Request) string {
	if p := principalFromContext(r); p != nil && p.User != nil {
		if p.User.Username != "" {
			return p.User.Username
		}
		return strconv.FormatInt(p.User.ID, 10)
	}
	return "operator"
}

func writeIngestError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal_error"
	message := "asset ingest request failed"
	var ie *assetplane.IngestError
	if errors.As(err, &ie) {
		code = ie.Code
		message = ie.Message
		if message == "" {
			message = code
		}
		switch code {
		case "batch_not_found", "snapshot_not_found", "candidate_not_found", "item_not_found":
			status = http.StatusNotFound
		case "forbidden_company":
			status = http.StatusForbidden
		case "idempotency_key_reused", "snapshot_conflict", "conflict", "snapshot_manifest_mismatch",
			"identity_conflict", "snapshot_closed", "candidate_not_pending", "correction_rejected",
			"snapshot_not_open", "snapshot_chunk_exists", "tenant_scope_mismatch":
			status = http.StatusConflict
		case "batch_too_large", "too_many_relations", "field_too_long", "value_too_long", "client_id_too_long":
			status = http.StatusRequestEntityTooLarge
		case "reason_required", "reason_too_long", "batch_merge_unsupported", "ids_required":
			status = http.StatusBadRequest
		case "snapshot_incomplete", "snapshot_requires_abort", "snapshot_requires_full_mode", "snapshot_required",
			"invalid_snapshot", "invalid_chunk_count", "invalid_chunk_index", "invalid_final_chunk",
			"invalid_stale_kind", "duplicate_client_id", "invalid_batch", "invalid_item", "unsupported_kind",
			"unsupported_plane", "unsupported_mode", "sensitive_field", "owner_company_required", "company_required",
			"invalid_correction", "empty_correction", "candidate_not_promotable", "candidate_not_mergable",
			"item_rejected", "asset_intercepted", "asset_intercept_unavailable", "item_intercepted",
			"invalid_relation", "invalid_relation_endpoint", "relation_unresolved":
			status = http.StatusUnprocessableEntity
		case "snapshot_expired", "replay_unavailable", "retry_exhausted", "write_failed", "intercept_unavailable":
			status = http.StatusConflict
		case "unavailable":
			status = http.StatusServiceUnavailable
		default:
			if strings.HasPrefix(code, "invalid_") || strings.HasPrefix(code, "missing_") ||
				strings.HasPrefix(code, "unknown_") || strings.HasPrefix(code, "future_") ||
				code == "company_not_found" || code == "invalid_network_scope" || code == "invalid_reference" ||
				code == "invalid_action" || code == "target_required" || code == "delete_forbidden" ||
				code == "delete_evidence_required" || code == "delete_unsupported" || code == "invalid_plane" ||
				code == "invalid_context" || code == "invalid_mode" || code == "invalid_on_error" {
				status = http.StatusBadRequest
			}
		}
	} else {
		slog.Error("[asset-ingest] unexpected error", "error_code_only", true)
	}
	writeJSON(w, status, map[string]any{"error": code, "message": message})
}

func ingestErrorParts(err error) (string, string) {
	var ie *assetplane.IngestError
	if errors.As(err, &ie) {
		code := ie.Code
		message := ie.Message
		if message == "" {
			message = code
		}
		return code, message
	}
	return "internal_error", "asset ingest request failed"
}

func randomIdempotencyKey() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "auto-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return "auto-" + hex.EncodeToString(buf[:])
}

func (s *Server) ingestOperatorContext(r *http.Request, allowed []int64, restrict bool) assetplane.IngestContext {
	actor := ingestActor(r)
	return assetplane.IngestContext{
		SourceKind:          "operator",
		SourceID:            "principal:" + actor,
		ActorKind:           "operator",
		ActorID:             actor,
		Method:              "api_ingest",
		Now:                 time.Now().UTC(),
		AllowedCompanies:    allowed,
		RestrictByCompanies: restrict,
	}
}

// POST /api/asset-planes/{plane}/ingest
func (s *Server) assetIngestBatch(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAssetIngestBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var batch assetplane.IngestBatch
	if err := dec.Decode(&batch); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErr(w, http.StatusRequestEntityTooLarge, "request body is too large")
			return
		}
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := ensureSingleJSONValue(dec); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	plane = strings.ToLower(strings.TrimSpace(batch.Plane))
	if plane == "" {
		plane = strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	}
	if !assetplane.ValidPlane(plane) || plane != strings.ToLower(strings.TrimSpace(r.PathValue("plane"))) {
		writeErr(w, http.StatusBadRequest, "plane path and body must match")
		return
	}
	batch.Plane = plane

	if batch.CompanyID < 0 {
		writeErr(w, http.StatusBadRequest, "company_id must be a positive integer")
		return
	}
	rawScope, queryCompanyID, unassigned, err := parseOwnerScopeQuery(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if queryCompanyID > 0 && batch.CompanyID > 0 && queryCompanyID != batch.CompanyID {
		writeErr(w, http.StatusBadRequest, "company_id in query and body must match")
		return
	}
	if batch.CompanyID == 0 && queryCompanyID > 0 {
		batch.CompanyID = queryCompanyID
	}
	if unassigned && plane != assetplane.PlaneExternal {
		writeErr(w, http.StatusBadRequest, "owner_company_required")
		return
	}
	scope, err := s.assetPlaneStore().ResolveOwnerScope(rawScope, batch.CompanyID, unassigned)
	if err != nil {
		if errors.Is(err, db.ErrAssetOwnerScopeNotFound) {
			writeErr(w, http.StatusBadRequest, "company_not_found")
		} else {
			writeErr(w, http.StatusBadRequest, "invalid owner scope")
		}
		return
	}
	if !authorizeAssetPlaneScope(s.requestPrincipal(r), scope) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return
	}
	if scope.Kind == "all" {
		writeIngestError(w, assetplane.IngestErrorf("owner_company_required", "specify company_id or unassigned for ingest"))
		return
	}
	if scope.Kind == "company" {
		if scope.CompanyID == nil {
			writeErr(w, http.StatusBadRequest, "company_not_found")
			return
		}
		batch.CompanyID = *scope.CompanyID
	} else if plane != assetplane.PlaneExternal {
		writeErr(w, http.StatusBadRequest, "owner_company_required")
		return
	}
	if plane == assetplane.PlaneExternal && scope.Kind == "unassigned" {
		batch.CompanyID = 0
	}

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	generated := false
	if idempotencyKey == "" {
		idempotencyKey = strings.TrimSpace(batch.IdempotencyKey)
	}
	if idempotencyKey == "" {
		idempotencyKey = randomIdempotencyKey()
		generated = true
	}
	batch.IdempotencyKey = idempotencyKey
	restrictScope := false
	var allowedCompanies []int64
	if scope.Kind == "company" && scope.CompanyID != nil {
		restrictScope = true
		allowedCompanies = []int64{*scope.CompanyID}
	}
	inCtx := s.ingestOperatorContext(r, allowedCompanies, restrictScope)
	result, err := svc.Ingest(r.Context(), inCtx, batch)
	if err != nil {
		writeIngestError(w, err)
		return
	}
	status := http.StatusCreated
	if result.Replayed || batch.DryRun || generated {
		status = http.StatusOK
	}
	var payload map[string]any
	raw, _ := json.Marshal(result)
	_ = json.Unmarshal(raw, &payload)
	if generated {
		payload["idempotency_key_generated"] = true
	}
	writeJSON(w, status, assetplane.RedactJSONValue(payload))
}

func ensureSingleJSONValue(dec *json.Decoder) error {
	var extra any
	err := dec.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("multiple JSON values")
	}
	return err
}

// GET /api/asset-planes/{plane}/ingest/batches
func (s *Server) listAssetIngestBatches(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, offset, err := parseIngestPage(q.Get("limit"), q.Get("offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ownerScopeID := scope.ID
	if scope.Kind == "all" {
		ownerScopeID = 0
	}
	batches, total, err := svc.ListIngestBatches(r.Context(), db.IngestBatchFilter{
		OwnerScopeID: ownerScopeID, AllCompanies: scope.Kind == "all",
		Plane: plane, SourceKind: strings.TrimSpace(q.Get("source_kind")),
		Status: strings.TrimSpace(q.Get("status")), Limit: limit, Offset: offset,
	})
	if err != nil {
		writeIngestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(map[string]any{
		"batches": batches, "count": len(batches), "total": total,
	}))
}

// GET /api/asset-planes/{plane}/ingest/batches/{id}
func (s *Server) getAssetIngestBatch(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.concreteIngestScope(w, r, plane)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	batch, err := svc.GetIngestBatch(r.Context(), scope.ID, plane, id)
	if err != nil {
		writeIngestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(map[string]any{"batch": batch}))
}

// GET /api/asset-planes/{plane}/ingest/batches/{id}/items
func (s *Server) listAssetIngestBatchItems(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.concreteIngestScope(w, r, plane)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid batch id")
		return
	}
	q := r.URL.Query()
	limit, offset, err := parseIngestPage(q.Get("limit"), q.Get("offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	items, total, err := svc.ListIngestBatchItems(r.Context(), scope.ID, plane, id, limit, offset)
	if err != nil {
		writeIngestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(map[string]any{
		"items": items, "count": len(items), "total": total,
	}))
}

// POST /api/asset-planes/{plane}/ingest/snapshots/{id}/finalize
func (s *Server) finalizeAssetIngestSnapshot(w http.ResponseWriter, r *http.Request) {
	s.handleSnapshotLifecycle(w, r, true)
}

// POST /api/asset-planes/{plane}/ingest/snapshots/{id}/abort
func (s *Server) abortAssetIngestSnapshot(w http.ResponseWriter, r *http.Request) {
	s.handleSnapshotLifecycle(w, r, false)
}

func (s *Server) handleSnapshotLifecycle(w http.ResponseWriter, r *http.Request, finalize bool) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.concreteIngestScope(w, r, plane)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid snapshot id")
		return
	}
	var out map[string]any
	if finalize {
		out, err = svc.FinalizeSnapshot(r.Context(), scope.ID, id, plane)
	} else {
		out, err = svc.AbortSnapshot(r.Context(), scope.ID, id, plane)
	}
	if err != nil {
		writeIngestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(out))
}

// GET /api/asset-planes/{plane}/candidates
func (s *Server) listAssetCandidates(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.ownerScopeForRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, offset, err := parseIngestPage(q.Get("limit"), q.Get("offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ownerScopeID := scope.ID
	if scope.Kind == "all" {
		ownerScopeID = 0
	}
	// Duplicate-suspect candidates are derived from the current asset state;
	// refresh them for concrete intranet / cloud scopes before listing.
	stateFilter := strings.TrimSpace(q.Get("state"))
	if ownerScopeID > 0 && (plane == db.AssetPlaneIntranet || plane == db.AssetPlaneCloud) &&
		(stateFilter == "" || stateFilter == "pending") {
		if store := s.assetPlaneStore(); store != nil {
			if _, err := store.DetectDuplicateSuspects(r.Context(), plane, ownerScopeID); err != nil {
				writeIngestError(w, err)
				return
			}
		}
	}
	items, total, err := svc.ListCandidates(r.Context(), db.AssetCandidateFilter{
		OwnerScopeID: ownerScopeID, AllCompanies: scope.Kind == "all",
		Plane: plane, Kind: strings.TrimSpace(q.Get("kind")),
		State: stateFilter, SourceKind: strings.TrimSpace(q.Get("source_kind")),
		Limit: limit, Offset: offset,
	})
	if err != nil {
		writeIngestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(map[string]any{
		"candidates": items, "count": len(items), "total": total,
	}))
}

// POST /api/asset-planes/{plane}/candidates/{id}/resolve
func (s *Server) resolveAssetCandidate(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.concreteIngestScope(w, r, plane)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid candidate id")
		return
	}
	var req struct {
		Action      string `json:"action"`
		TargetRefID int64  `json:"target_ref_id"`
		Reason      string `json:"reason"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.EqualFold(strings.TrimSpace(req.Action), "reject") && strings.TrimSpace(req.Reason) == "" {
		writeErr(w, http.StatusBadRequest, "reason_required")
		return
	}
	cand, result, err := svc.ResolveCandidate(r.Context(), scope.ID, plane, id, req.Action, req.TargetRefID, s.approver(r), req.Reason)
	if err != nil {
		writeIngestError(w, err)
		return
	}
	out := map[string]any{"candidate": cand}
	if result != nil {
		out["result"] = result
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(out))
}

// POST /api/asset-planes/{plane}/candidates/resolve-batch
func (s *Server) resolveAssetCandidatesBatch(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.concreteIngestScope(w, r, plane)
	if !ok {
		return
	}
	var req struct {
		Action string  `json:"action"`
		IDs    []int64 `json:"ids"`
		Reason string  `json:"reason"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	reason := strings.TrimSpace(req.Reason)
	switch action {
	case "reject", "promote":
	case "merge":
		writeErr(w, http.StatusBadRequest, "batch_merge_unsupported")
		return
	default:
		writeErr(w, http.StatusBadRequest, "invalid_action")
		return
	}
	if action == "reject" && reason == "" {
		writeErr(w, http.StatusBadRequest, "reason_required")
		return
	}
	if len([]rune(reason)) > 500 {
		writeErr(w, http.StatusBadRequest, "reason_too_long")
		return
	}
	seen := make(map[int64]bool, len(req.IDs))
	ids := make([]int64, 0, len(req.IDs))
	for _, id := range req.IDs {
		if id <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid candidate id")
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		writeErr(w, http.StatusBadRequest, "ids_required")
		return
	}
	if len(ids) > 100 {
		writeErr(w, http.StatusRequestEntityTooLarge, "batch_too_large")
		return
	}
	type batchItemResult struct {
		ID            int64  `json:"id"`
		OK            bool   `json:"ok"`
		State         string `json:"state,omitempty"`
		ResolvedRefID *int64 `json:"resolved_ref_id,omitempty"`
		ErrorCode     string `json:"error_code,omitempty"`
		Error         string `json:"error,omitempty"`
	}
	actor := s.approver(r)
	results := make([]batchItemResult, 0, len(ids))
	succeeded, failed := 0, 0
	for _, id := range ids {
		cand, _, err := svc.ResolveCandidate(r.Context(), scope.ID, plane, id, action, 0, actor, reason)
		if err != nil {
			code, message := ingestErrorParts(err)
			results = append(results, batchItemResult{ID: id, OK: false, ErrorCode: code, Error: message})
			failed++
			continue
		}
		item := batchItemResult{ID: id, OK: true}
		if cand != nil {
			item.State = cand.State
			item.ResolvedRefID = cand.ResolvedRefID
		}
		results = append(results, item)
		succeeded++
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(map[string]any{
		"results": results, "succeeded": succeeded, "failed": failed,
	}))
}

// POST /api/asset-planes/{plane}/items/{refId}/corrections
func (s *Server) correctAssetItem(w http.ResponseWriter, r *http.Request) {
	svc := s.assetIngestService()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	plane := strings.ToLower(strings.TrimSpace(r.PathValue("plane")))
	if !assetplane.ValidPlane(plane) {
		writeErr(w, http.StatusBadRequest, "invalid asset plane")
		return
	}
	scope, ok := s.concreteIngestScope(w, r, plane)
	if !ok {
		return
	}
	refID, err := strconv.ParseInt(r.PathValue("refId"), 10, 64)
	if err != nil || refID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid ref id")
		return
	}
	var req struct {
		Fields   map[string]any `json:"fields"`
		Evidence map[string]any `json:"evidence"`
		Reason   string         `json:"reason"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := svc.CorrectItem(r.Context(), scope.ID, plane, refID, req.Fields, req.Evidence, s.approver(r), req.Reason)
	if err != nil {
		writeIngestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assetplane.RedactJSONValue(map[string]any{"result": result}))
}
