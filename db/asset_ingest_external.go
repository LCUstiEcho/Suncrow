package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
)

// legacyProvenanceKind maps the unified source vocabulary onto the legacy
// asset_provenance CHECK vocabulary. The numeric source priority still follows
// the unified provenance (agent=60, scan=80, manual=100, ...).
func legacyProvenanceKind(sourceKind string) string {
	switch strings.ToLower(strings.TrimSpace(sourceKind)) {
	case AssetSourceManual, "operator_correction", "correction":
		return AssetSourceManual
	case AssetSourceAgent, "ai", "llm":
		return AssetSourceAgent
	case AssetSourceScan, "scan_worker", "internal_scan", "external_scan":
		return AssetSourceScan
	case AssetSourceTraffic:
		return AssetSourceTraffic
	case AssetSourceFOFA:
		return AssetSourceFOFA
	case AssetSourceHunter:
		return AssetSourceHunter
	case AssetSourceAppStore:
		return AssetSourceAppStore
	case AssetSourceICP:
		return AssetSourceICP
	case AssetSourceScopeSentry:
		return AssetSourceScopeSentry
	case AssetSourceCT:
		return AssetSourceCT
	case AssetSourcePassiveDNS:
		return AssetSourcePassiveDNS
	case AssetSourceSystem:
		return AssetSourceSystem
	case AssetSourceLegacy:
		return AssetSourceLegacy
	case AssetSourceCollector:
		return AssetSourceCollector
	default:
		return AssetSourceImport
	}
}

func legacyProvenanceFromContext(inCtx assetplane.IngestContext, batchKey string) AssetProvenanceInput {
	if inCtx.LegacyProvenance != nil {
		src := inCtx.LegacyProvenance
		out := AssetProvenanceInput{
			SourceKind:       strings.TrimSpace(src.SourceKind),
			SourceRef:        strings.TrimSpace(src.SourceRef),
			Engine:           src.Engine,
			ExternalID:       src.ExternalID,
			Confidence:       src.Confidence,
			SourceObservedAt: src.SourceObservedAt,
		}
		if out.SourceKind == "" {
			out.SourceKind = AssetSourceImport
		}
		if out.SourceRef == "" {
			out.SourceRef = strings.TrimSpace(inCtx.SourceID)
		}
		if src.Metadata != nil {
			out.Metadata = make(map[string]any, len(src.Metadata))
			for k, v := range src.Metadata {
				out.Metadata[k] = v
			}
		}
		return out
	}
	meta := map[string]any{
		"ingest_source_kind": inCtx.SourceKind,
	}
	if strings.TrimSpace(batchKey) != "" {
		meta["ingest_batch"] = batchKey
	}
	return AssetProvenanceInput{
		SourceKind: legacyProvenanceKind(inCtx.SourceKind),
		SourceRef:  strings.TrimSpace(inCtx.SourceID),
		Engine:     strings.TrimSpace(inCtx.Method),
		Metadata:   meta,
	}
}

func confidenceCapForPriority(priority int) float64 {
	switch {
	case priority >= 85:
		return 1.0
	case priority >= 80:
		return 0.95
	case priority >= 60:
		return 0.85
	default:
		return 0.75
	}
}

func stringsFromAnyValue(value any) []string {
	switch v := value.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return []string{v}
	default:
		return nil
	}
}

func mapString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func portServicesFromAny(value any) []PortService {
	var out []PortService
	switch list := value.(type) {
	case []any:
		for _, raw := range list {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			port := int(intFromAny(m["port"]))
			if port <= 0 {
				continue
			}
			out = append(out, PortService{
				Port:     port,
				Protocol: mapString(m, "protocol", "proto"),
				Service:  mapString(m, "service", "service_name"),
			})
		}
	case []PortService:
		return value.([]PortService)
	}
	return out
}

func paramsFromAny(value any) []map[string]any {
	switch list := value.(type) {
	case []any:
		out := make([]map[string]any, 0, len(list))
		for _, raw := range list {
			if m, ok := raw.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case []map[string]any:
		return list
	default:
		return nil
	}
}

func externalInterceptCandidates(item assetplane.IngestItem) (domains, ips, urls []string) {
	add := func(dst *[]string, raw string) {
		if s := strings.TrimSpace(raw); s != "" {
			*dst = append(*dst, s)
		}
	}
	domain := mapString(item.Identifiers, "domain")
	ip := mapString(item.Identifiers, "ip")
	urlVal := mapString(item.Identifiers, "url")
	add(&domains, domain)
	for _, d := range stringsFromAnyValue(item.Fields["bound_domains"]) {
		add(&domains, d)
	}
	add(&ips, ip)
	if list := stringsFromAnyValue(item.Identifiers["ip_addresses"]); len(list) > 0 {
		for _, v := range list {
			add(&ips, v)
		}
	}
	add(&urls, urlVal)
	if urlVal != "" {
		if host := urlHostname(urlVal); host != "" {
			if canonical, ok := CanonicalInterceptIP(host); ok {
				add(&ips, canonical)
			} else {
				add(&domains, host)
			}
		}
	}
	return
}

func urlHostname(raw string) string {
	clean, origin, err := assetplane.NormalizeURL(raw)
	if err != nil {
		return ""
	}
	if origin == "" {
		origin = clean
	}
	origin = strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://")
	if i := strings.IndexAny(origin, ":/"); i >= 0 {
		origin = origin[:i]
	}
	return origin
}

func externalItemDomain(item assetplane.IngestItem) string {
	if v := mapString(item.Identifiers, "domain"); v != "" {
		return v
	}
	if v := mapString(item.Fields, "domain"); v != "" {
		return v
	}
	return ""
}

func externalItemIP(item assetplane.IngestItem) string {
	if v := mapString(item.Identifiers, "ip"); v != "" {
		return v
	}
	if v := mapString(item.Fields, "ip"); v != "" {
		return v
	}
	if list := stringsFromAnyValue(item.Identifiers["ip_addresses"]); len(list) > 0 {
		return list[0]
	}
	return ""
}

func legacyAuthForBatch(batch assetplane.IngestBatch, index int) []map[string]any {
	if index < 0 || index >= len(batch.LegacyAuth) {
		return nil
	}
	return batch.LegacyAuth[index]
}

func externalRefIDTx(tx *sql.Tx, assetID int64, kind string) (int64, error) {
	var refID int64
	err := tx.QueryRow(`
SELECT id FROM asset_refs
WHERE plane='external' AND kind=$2 AND local_id=$1
ORDER BY id LIMIT 1`, assetID, kind).Scan(&refID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return refID, err
}

func (svc *AssetIngestService) ingestExternalBatch(ctx context.Context, inCtx assetplane.IngestContext, batch assetplane.IngestBatch, now time.Time, dryRun bool) (*assetplane.IngestResult, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		result, err := func() (*assetplane.IngestResult, error) {
			tx, err := svc.db.BeginTx(ctx, nil)
			if err != nil {
				return nil, err
			}
			defer tx.Rollback() //nolint:errcheck
			result, err := svc.ingestExternalBatchTx(ctx, tx, inCtx, batch, now, dryRun)
			if err != nil {
				return nil, err
			}
			if !dryRun {
				if err := tx.Commit(); err != nil {
					return nil, err
				}
			}
			return result, nil
		}()
		if err == nil {
			return result, nil
		}
		if !isRetryableIngestErr(err) {
			return nil, err
		}
		lastErr = err
	}
	if isUniqueIngestErr(lastErr) {
		return nil, assetplane.IngestErrorf("conflict", "concurrent asset ingest batch conflict; retry")
	}
	return nil, assetplane.IngestErrorf("retry_exhausted", "asset write contention persisted after retry")
}

// IngestLegacyExternalTx runs the external compatibility adapter inside a
// caller-owned transaction. Scan import uses it so the unified batch,
// enrichment, company attribution and audit rows commit atomically.
func (svc *AssetIngestService) IngestLegacyExternalTx(ctx context.Context, tx *sql.Tx, inCtx assetplane.IngestContext, in assetplane.IngestBatch) (*assetplane.IngestResult, error) {
	if svc == nil || svc.db == nil || tx == nil {
		return nil, assetplane.IngestErrorf("unavailable", "asset ingest transaction is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	in.Plane = assetplane.PlaneExternal
	if in.Mode == "" {
		in.Mode = assetplane.ModeObservation
	}
	if in.OnError == "" {
		in.OnError = assetplane.OnErrorContinue
	}
	inCtx, batch, now, dryRun, err := svc.normalizeIngestInput(inCtx, in)
	if err != nil {
		return nil, err
	}
	return svc.ingestExternalBatchTx(ctx, tx, inCtx, batch, now, dryRun)
}

func (svc *AssetIngestService) ingestExternalBatchTx(ctx context.Context, tx *sql.Tx, inCtx assetplane.IngestContext, batch assetplane.IngestBatch, now time.Time, dryRun bool) (*assetplane.IngestResult, error) {
	if batch.Mode != assetplane.ModeObservation {
		return nil, assetplane.IngestErrorf("unsupported_mode", "external compatibility assets only accept observation mode")
	}

	if err := lockCompanyScopeMutation(tx); err != nil {
		return nil, err
	}
	companyID, ownerScopeID, err := svc.resolveIngestScopeTx(tx, inCtx, &batch)
	if err != nil {
		return nil, err
	}
	env := &ingestTxEnv{
		svc: svc, tx: tx, ctx: ctx, inCtx: inCtx, batch: batch,
		ownerScopeID: ownerScopeID, companyID: companyID, plane: assetplane.PlaneExternal,
		sourceKind: inCtx.SourceKind, sourceID: inCtx.SourceID, method: inCtx.Method,
		actorKind: strings.TrimSpace(inCtx.ActorKind), actorID: strings.TrimSpace(inCtx.ActorID),
		priority:      assetplane.SourcePriority(inCtx.SourceKind),
		confidenceCap: assetplane.SourceConfidenceCap(inCtx.SourceKind),
		now:           now, dryRun: dryRun, refByClient: map[string]int64{},
	}
	env.p = &planeIngestTx{
		tx: tx, scopeID: ownerScopeID, plane: assetplane.PlaneExternal,
		sourceKind: env.sourceKind, sourceID: env.sourceID, seenAt: now,
		result: newEmptyApplyResult(), evidenceSet: map[int64]bool{},
	}

	payloadHash, err := assetplane.PayloadHash(batch.Plane, companyID, 0, batch.Mode, batch.Snapshot, batch.OnError, batch.Items, batch.Relations, inCtx)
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

	var batchID int64
	if !dryRun {
		if err := tx.QueryRowContext(ctx, `
INSERT INTO asset_ingest_batches(
    owner_scope_id, plane, source_kind, source_id, actor_kind, actor_id,
    task_id, job_id, run_id, snapshot_id, chunk_index, snapshot_final,
    mode, idempotency_key, payload_sha256, on_error, item_count, status, started_at
) VALUES (
    $1,'external',$2,$3,$4,$5,$6,$7,$8,NULL,-1,FALSE,
    $9,$10,$11,$12,$13,'processing',$14
) RETURNING id`,
			ownerScopeID, env.sourceKind, env.sourceID, env.actorKind, env.actorID,
			nullPositive(inCtx.TaskID), nullPositive(inCtx.JobID), nullPositive(inCtx.RunID),
			batch.Mode, batch.IdempotencyKey, payloadHash, batch.OnError, len(batch.Items), now,
		).Scan(&batchID); err != nil {
			if isUniqueIngestErr(err) {
				return nil, assetplane.IngestErrorf("conflict", "concurrent asset ingest batch conflict; retry")
			}
			return nil, err
		}
	}

	blockRules, err := svc.assets.ListAssetInterceptRules()
	if err != nil {
		return nil, assetplane.IngestErrorf("intercept_unavailable", "asset intercept rules are unavailable")
	}
	var allowRules []AssetInterceptRule
	if inCtx.TaskID > 0 {
		block, allow, err := svc.assets.TaskInterceptRulesSplit(inCtx.TaskID)
		if err != nil {
			return nil, assetplane.IngestErrorf("intercept_unavailable", "task intercept rules are unavailable")
		}
		blockRules = append(blockRules, block...)
		allowRules = allow
	}

	provenance := legacyProvenanceFromContext(inCtx, batch.IdempotencyKey)
	if priority, ok := assetSourcePriorities[provenance.SourceKind]; ok {
		env.priority = priority
		env.confidenceCap = confidenceCapForPriority(priority)
	}
	prepared, err := prepareIngestItems(batch, inCtx, env)
	if err != nil {
		return nil, err
	}
	scopedAssets := &AssetStore{
		db: svc.db, company: svc.assets.company, tx: tx, source: &provenance,
	}

	result := &assetplane.IngestResult{
		BatchID: batchID, Plane: assetplane.PlaneExternal,
		Counts: map[string]int{}, Items: make([]assetplane.IngestItemResult, 0, len(prepared)),
	}
	var txStart time.Time
	if err := tx.QueryRowContext(ctx, `SELECT now()`).Scan(&txStart); err != nil {
		return nil, err
	}
	rejectedCount := 0
	seenRefs := map[int64]bool{}

	for _, prep := range prepared {
		itemResult := assetplane.IngestItemResult{
			Index: prep.index, ClientID: prep.item.ClientID, Kind: prep.item.Kind,
			Warnings: append([]string{}, prep.assessment.Warnings...),
		}
		if prep.rejected {
			itemResult.Status = assetplane.StatusRejected
			itemResult.Warnings = append(itemResult.Warnings, prep.rejectError)
			rejectedCount++
			if batch.OnError == assetplane.OnErrorAbort {
				return nil, assetplane.IngestErrorf("item_rejected", "item %d rejected: %s", prep.index, prep.rejectError)
			}
			result.Items = append(result.Items, itemResult)
			result.Counts[itemResult.Status]++
			if !dryRun {
				if err := insertIngestItemRecordTx(tx, batchID, prep.index, prep.itemHash, batch.Plane, prep.item.Kind, itemResult); err != nil {
					return nil, err
				}
			}
			continue
		}

		domains, ips, urls := externalInterceptCandidates(prep.item)
		if decision := EvaluateAssetGate(blockRules, allowRules, domains, ips, urls); !decision.Allowed {
			itemResult.Status = assetplane.StatusRejected
			itemResult.Warnings = append(itemResult.Warnings, "asset_intercepted")
			rejectedCount++
			if batch.OnError == assetplane.OnErrorAbort {
				return nil, assetplane.IngestErrorf("asset_intercepted", "asset was blocked by intercept rules")
			}
			result.Items = append(result.Items, itemResult)
			result.Counts[itemResult.Status]++
			if !dryRun {
				if err := insertIngestItemRecordTx(tx, batchID, prep.index, prep.itemHash, batch.Plane, prep.item.Kind, itemResult); err != nil {
					return nil, err
				}
			}
			continue
		}

		if prep.assessment.Candidate {
			if dryRun {
				itemResult.Status = assetplane.StatusCandidate
				itemResult.Warnings = append(itemResult.Warnings, prep.assessment.CandidateReason)
			} else {
				cid, err := svc.upsertCandidateTx(env, prep, "candidate:"+prep.assessment.CandidateReason,
					map[string]any{"identifiers": prep.item.Identifiers, "fields": prep.item.Fields, "kind": prep.item.Kind},
					prep.item.Evidence, prep.assessment.CandidateReason)
				if err != nil {
					return nil, err
				}
				itemResult.Status = assetplane.StatusCandidate
				itemResult.CandidateID = cid
				itemResult.Warnings = append(itemResult.Warnings, prep.assessment.CandidateReason)
			}
			result.Items = append(result.Items, itemResult)
			result.Counts[itemResult.Status]++
			if !dryRun {
				if err := insertIngestItemRecordTx(tx, batchID, prep.index, prep.itemHash, batch.Plane, prep.item.Kind, itemResult); err != nil {
					return nil, err
				}
			}
			continue
		}

		if dryRun {
			itemResult.Status = assetplane.StatusCreated
		} else {
			savepoint := fmt.Sprintf("ingest_external_item_%d", prep.index)
			if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
				return nil, err
			}
			writeItem := func() (assetplane.IngestItemResult, error) {
				assetID, status, err := svc.upsertLegacyExternalItemTx(tx, env, scopedAssets, prep, txStart)
				if err != nil {
					return itemResult, err
				}
				if assetID <= 0 {
					itemResult.Status = assetplane.StatusUnchanged
					return itemResult, nil
				}
				refID, err := externalRefIDTx(tx, assetID, prep.item.Kind)
				if err != nil {
					return itemResult, err
				}
				if refID <= 0 {
					// Legacy assets normally get asset_refs from a trigger; create
					// the adapter row defensively if a test database skipped it.
					refID, _, err = svc.upsertPlaneRefTx(env, prep.item.Kind, "asset:"+fmt.Sprint(assetID),
						displayNameFromItem(&prep.item), prep.observedAt, now, assetplane.StrengthCorroborated)
					if err != nil {
						return itemResult, err
					}
					if _, err := tx.Exec(`UPDATE asset_refs SET local_id=$2 WHERE id=$1 AND local_id IS NULL`, refID, assetID); err != nil {
						return itemResult, err
					}
				}
				itemResult.Status = status
				itemResult.RefID = refID
				if prep.item.ClientID != "" {
					env.refByClient[prep.item.ClientID] = refID
				}
				if seenRefs[refID] {
					itemResult.Status = assetplane.StatusUpdated
				}
				seenRefs[refID] = true
				return itemResult, nil
			}
			itemResult, err = writeItem()
			if err != nil {
				if rbErr := rollbackToSavepoint(ctx, tx, savepoint); rbErr != nil {
					return nil, errors.Join(err, rbErr)
				}
				var ie *assetplane.IngestError
				if errors.As(err, &ie) && batch.OnError == assetplane.OnErrorContinue {
					itemResult.Status = assetplane.StatusRejected
					itemResult.Warnings = append(itemResult.Warnings, ie.Code)
					rejectedCount++
				} else {
					return nil, err
				}
			} else if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
				return nil, err
			}
		}
		if itemResult.Status == "" {
			itemResult.Status = assetplane.StatusCreated
		}
		result.Items = append(result.Items, itemResult)
		result.Counts[itemResult.Status]++
		if !dryRun {
			if err := insertIngestItemRecordTx(tx, batchID, prep.index, prep.itemHash, batch.Plane, prep.item.Kind, itemResult); err != nil {
				return nil, err
			}
		}
	}

	if !dryRun {
		if err := svc.applyIngestRelationsTx(env, prepared, result); err != nil {
			var ie *assetplane.IngestError
			if errors.As(err, &ie) {
				if batch.OnError == assetplane.OnErrorAbort {
					return nil, ie
				}
				result.Warnings = append(result.Warnings, ie.Code)
			} else {
				return nil, err
			}
		}
	}

	status := "completed"
	if rejectedCount > 0 {
		if rejectedCount == len(result.Items) {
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
		})
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE asset_ingest_batches
SET status=$2, summary=$3::jsonb, result=$4::jsonb, committed_at=now(), finished_at=now(), error=''
WHERE id=$1`, batchID, status, string(summaryJSON), string(resultJSON)); err != nil {
			return nil, err
		}
	}
	svc.logIngestSummary(env, result)
	return result, nil
}

func nullPositive(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}

func (svc *AssetIngestService) upsertLegacyExternalItemTx(
	tx *sql.Tx, env *ingestTxEnv, assets *AssetStore,
	prep preparedIngestItem, txStart time.Time,
) (int64, string, error) {
	item := prep.item
	fields := item.Fields
	ids := item.Identifiers
	taskID := env.inCtx.TaskID
	var assetID int64
	var err error

	switch item.Kind {
	case "root_domain":
		assetID, err = assets.UpsertRootDomain(UpsertRootDomainReq{
			Domain: mapString(ids, "domain"),
			ICP:    mapString(fields, "icp"),
			TaskID: taskID,
		})
	case "ip":
		assetID, err = assets.UpsertIP(UpsertIPReq{
			IP:           externalItemIP(item),
			BoundDomains: stringsFromAnyValue(fields["bound_domains"]),
			OpenPorts:    portServicesFromAny(fields["open_ports"]),
			TaskID:       taskID,
		})
	case "subdomain":
		assetID, err = assets.UpsertSubdomain(UpsertSubdomainReq{
			Domain:      mapString(ids, "domain"),
			RecordType:  mapString(ids, "record_type"),
			RecordValue: stringsFromAnyValue(ids["record_value"]),
			ICP:         mapString(fields, "icp"),
			TaskID:      taskID,
		})
	case "app":
		var companyPtr *int64
		if n := intFromAny(fields["company_id"]); n > 0 {
			companyPtr = &n
		}
		assetID, err = assets.UpsertApp(UpsertAppReq{
			Name:        mapString(ids, "app_name"),
			BundleID:    mapString(ids, "bundle_id"),
			Category:    mapString(fields, "category"),
			Description: mapString(fields, "description"),
			ICP:         mapString(fields, "app_icp"),
			CompanyID:   companyPtr,
			TaskID:      taskID,
		})
	case "service":
		rawURL := mapString(ids, "url")
		if rawURL == "" {
			rawURL = mapString(fields, "url")
		}
		if rawURL != "" {
			req := UpsertHTTPServiceReq{
				URL:          rawURL,
				Technologies: stringsFromAnyValue(fields["technologies"]),
				PageTitle:    mapString(fields, "page_title"),
				FaviconMMH3:  mapString(fields, "favicon_mmh3"),
				FaviconURL:   mapString(fields, "favicon_url"),
				Product:      mapString(fields, "product"),
				Version:      mapString(fields, "version"),
				CPE:          stringsFromAnyValue(fields["cpe"]),
				IP:           firstNonEmpty(externalItemIP(item), mapString(fields, "ip")),
				Auth:         legacyAuthForBatch(env.batch, prep.index),
				TaskID:       taskID,
			}
			if v, ok := fields["status_code"]; ok {
				n := int(intFromAny(v))
				req.StatusCode = &n
			}
			if v, ok := fields["content_length"]; ok {
				n := intFromAny(v)
				req.ContentLength = &n
			}
			assetID, err = assets.UpsertHTTPService(req)
		} else {
			port := int(intFromAny(ids["port"]))
			if port == 0 {
				port = int(intFromAny(fields["port"]))
			}
			serviceName := firstNonEmpty(mapString(ids, "service_name"), mapString(fields, "service_name"))
			assetID, err = assets.UpsertOtherService(UpsertOtherServiceReq{
				Domain:      firstNonEmpty(mapString(ids, "domain"), mapString(fields, "domain")),
				IP:          firstNonEmpty(mapString(ids, "ip"), mapString(fields, "ip")),
				Port:        port,
				ServiceName: serviceName,
				Product:     mapString(fields, "product"),
				Version:     mapString(fields, "version"),
				CPE:         stringsFromAnyValue(fields["cpe"]),
				Auth:        legacyAuthForBatch(env.batch, prep.index),
				TaskID:      taskID,
			})
		}
	case "endpoint":
		assetID, err = assets.UpsertEndpoint(UpsertEndpointReq{
			URL:    mapString(ids, "url"),
			Method: mapString(ids, "method"),
			Params: paramsFromAny(fields["params"]),
			IP:     externalItemIP(item),
			TaskID: taskID,
		})
	default:
		return 0, "", assetplane.IngestErrorf("unsupported_kind", "kind is not supported")
	}

	if err != nil {
		var ie *assetplane.IngestError
		if errors.As(err, &ie) {
			return 0, "", err
		}
		if isDBError(err) {
			return 0, "", err
		}
		return 0, "", assetplane.IngestErrorf("write_failed", "external asset write failed")
	}
	if assetID <= 0 {
		return 0, assetplane.StatusUnchanged, nil
	}
	forcedCompanyID := int64(0)
	if env.inCtx.RestrictByCompanies && env.companyID > 0 {
		forcedCompanyID = env.companyID
	}
	if item.Kind == "app" {
		if explicit := intFromAny(fields["company_id"]); explicit > 0 {
			if env.inCtx.RestrictByCompanies && !ingestAllowedCompany(env.inCtx.AllowedCompanies, explicit) {
				return 0, "", assetplane.IngestErrorf("forbidden_company", "company_id is outside the approved task scope")
			}
			forcedCompanyID = explicit
		}
	}
	if forcedCompanyID > 0 {
		if err := enforceExternalAssetCompanyTx(tx, assetID, forcedCompanyID); err != nil {
			return 0, "", err
		}
	}
	status := assetplane.StatusUpdated
	var createdAt time.Time
	if err := tx.QueryRow(`SELECT created_at FROM assets WHERE id=$1`, assetID).Scan(&createdAt); err == nil {
		if !createdAt.Before(txStart) {
			status = assetplane.StatusCreated
		}
	}
	return assetID, status, nil
}

func ingestAllowedCompany(allowed []int64, companyID int64) bool {
	for _, id := range allowed {
		if id == companyID {
			return true
		}
	}
	return false
}

// enforceExternalAssetCompanyTx pins an asset written by a restricted AI task
// to an approved company. Scope-attributed ownership may be replaced, but an
// explicit owner of another company is never hijacked.
func enforceExternalAssetCompanyTx(tx *sql.Tx, assetID, companyID int64) error {
	if assetID <= 0 || companyID <= 0 {
		return nil
	}
	var current sql.NullInt64
	var source sql.NullString
	if err := tx.QueryRow(`SELECT company_id, company_source FROM assets WHERE id=$1`, assetID).
		Scan(&current, &source); err != nil {
		return err
	}
	if current.Valid && current.Int64 == companyID {
		return nil
	}
	if current.Valid && strings.EqualFold(strings.TrimSpace(source.String), "explicit") {
		return assetplane.IngestErrorf("forbidden_company", "asset is explicitly owned by another company")
	}
	_, err := tx.Exec(`UPDATE assets SET company_id=$2, company_source='explicit' WHERE id=$1`, assetID, companyID)
	return err
}

// IngestLegacyExternal is the compatibility entry point for external producers.
// It preserves the legacy six asset kinds, automatic company attribution,
// intercept rules and webhook outbox semantics while recording batch audit data.
func (svc *AssetIngestService) IngestLegacyExternal(ctx context.Context, inCtx assetplane.IngestContext, batch assetplane.IngestBatch) (*assetplane.IngestResult, error) {
	batch.Plane = assetplane.PlaneExternal
	if batch.Mode == "" {
		batch.Mode = assetplane.ModeObservation
	}
	if batch.OnError == "" {
		batch.OnError = assetplane.OnErrorContinue
	}
	return svc.Ingest(ctx, inCtx, batch)
}

// ExternalAssetIDForRef resolves the legacy assets.id behind an external
// asset_refs.id returned by the compatibility ingest service.
func (svc *AssetIngestService) ExternalAssetIDForRef(ctx context.Context, refID int64) (int64, error) {
	if svc == nil || svc.db == nil || refID <= 0 {
		return 0, assetplane.IngestErrorf("item_not_found", "external asset ref was not found")
	}
	var id sql.NullInt64
	if err := svc.db.QueryRowContext(ctx, `SELECT local_id FROM asset_refs WHERE id=$1 AND plane='external'`, refID).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, assetplane.IngestErrorf("item_not_found", "external asset ref was not found")
		}
		return 0, err
	}
	if !id.Valid || id.Int64 <= 0 {
		return 0, assetplane.IngestErrorf("item_not_found", "external asset ref was not found")
	}
	return id.Int64, nil
}

func (svc *AssetIngestService) correctLegacyExternalTx(tx *sql.Tx, env *ingestTxEnv, prep preparedIngestItem) (assetplane.IngestItemResult, error) {
	var assetID int64
	if err := tx.QueryRow(`SELECT COALESCE(local_id, 0) FROM asset_refs WHERE id=$1 AND owner_scope_id=$2 AND plane='external'`,
		prep.item.TargetRefID, env.ownerScopeID).Scan(&assetID); err != nil {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("item_not_found", "external asset was not found")
	}
	if assetID <= 0 {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("item_not_found", "external asset was not found")
	}
	sets := []string{}
	args := []any{assetID}
	add := func(column string, value any) {
		args = append(args, value)
		sets = append(sets, column+" = $"+ingestItoa(len(args)))
	}
	fields := prep.item.Fields
	switch prep.item.Kind {
	case "root_domain":
		if v, ok := fields["icp"]; ok {
			add("icp", asStringValue(v))
		}
	case "subdomain":
		if v, ok := fields["icp"]; ok {
			add("icp", asStringValue(v))
		}
		if v, ok := fields["record_type"]; ok {
			add("record_type", strings.ToUpper(asStringValue(v)))
		}
		if v, ok := fields["record_value"]; ok {
			add("record_value", stringsFromAnyValue(v))
		}
	case "ip":
		if v, ok := fields["bound_domains"]; ok {
			add("bound_domains", stringsFromAnyValue(v))
		}
		if v, ok := fields["open_ports"]; ok {
			if raw, err := marshalPortServices(portServicesFromAny(v)); err == nil {
				add("open_ports", raw)
			}
		}
	case "app":
		if v, ok := fields["app_name"]; ok {
			add("app_name", asStringValue(v))
		}
		if v, ok := fields["bundle_id"]; ok {
			add("bundle_id", asStringValue(v))
		}
		if v, ok := fields["category"]; ok {
			add("category", asStringValue(v))
		}
		if v, ok := fields["description"]; ok {
			add("app_description", asStringValue(v))
		}
		if v, ok := fields["app_icp"]; ok {
			add("app_icp", asStringValue(v))
		}
	case "service":
		if v, ok := fields["page_title"]; ok {
			add("page_title", asStringValue(v))
		}
		if v, ok := fields["status_code"]; ok {
			add("status_code", int(intFromAny(v)))
		}
		if v, ok := fields["content_length"]; ok {
			add("content_length", intFromAny(v))
		}
		if v, ok := fields["technologies"]; ok {
			add("technologies", stringsFromAnyValue(v))
		}
		if v, ok := fields["favicon_mmh3"]; ok {
			add("favicon_mmh3", asStringValue(v))
		}
		if v, ok := fields["favicon_url"]; ok {
			add("favicon_url", asStringValue(v))
		}
		if v, ok := fields["product"]; ok {
			add("service_product", asStringValue(v))
		}
		if v, ok := fields["version"]; ok {
			add("service_version", asStringValue(v))
		}
		if v, ok := fields["cpe"]; ok {
			add("service_cpe", stringsFromAnyValue(v))
		}
	case "endpoint":
		if v, ok := fields["params"]; ok {
			if raw, err := marshalJSONBArray(paramsFromAny(v)); err == nil {
				add("params", raw)
			}
		}
	default:
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("unsupported_kind", "kind does not support corrections")
	}
	if len(sets) == 0 {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("empty_correction", "no correctable fields were provided")
	}
	sets = append(sets, "updated_at = now()", "last_seen = GREATEST(last_seen, now())")
	query := `UPDATE assets SET ` + strings.Join(sets, ", ") + ` WHERE id = $1`
	res, err := tx.Exec(query, args...)
	if err != nil {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("write_failed", "external asset correction failed")
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return assetplane.IngestItemResult{}, assetplane.IngestErrorf("item_not_found", "asset item was not found")
	}
	return assetplane.IngestItemResult{Kind: prep.item.Kind, Status: assetplane.StatusUpdated, RefID: prep.item.TargetRefID}, nil
}
