package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

const scanImportBatchSize = 500

type scanImportRun struct {
	store          *ScanStore
	db             *DB
	audit          bool
	importID       int64
	companyID      int64
	taskID         int64
	networkScopeID int64
	plane          string
	format         string
	filename       string
	sha            string
	createdBy      string
	idempotencyKey string
	now            time.Time
	callerCtx      *assetplane.IngestContext

	ordinal      int
	assetKeys    map[string]bool
	collected    []assetplane.IngestItemResult
	observations int
	candidates   int
	facts        int
	summary      ScanImportIngest
}

func (r *scanImportRun) nextOrdinal() int {
	n := r.ordinal
	r.ordinal++
	return n
}

func (r *scanImportRun) noteAsset(assetID, refID int64) {
	if r.assetKeys == nil {
		r.assetKeys = map[string]bool{}
	}
	switch {
	case assetID > 0:
		r.assetKeys[fmt.Sprintf("asset:%d", assetID)] = true
	case refID > 0:
		r.assetKeys[fmt.Sprintf("ref:%d", refID)] = true
	}
}

func (r *scanImportRun) assetCount() int {
	return len(r.assetKeys)
}

// batchIdempotencyKey must stay stable for the lifetime of one audit import.
// A failed import is retried in place, so the caller-supplied request
// Idempotency-Key (or a later request that omits it) must not create new
// batches and replay side effects.
func (r *scanImportRun) batchIdempotencyKey(phase string, chunk int) string {
	if r.importID > 0 {
		return fmt.Sprintf("scan-import:%d:%s:%d:%s", r.importID, phase, chunk, r.sha)
	}
	return fmt.Sprintf("%s:%s:%d", r.idempotencyKey, phase, chunk)
}

func (r *scanImportRun) actorID() string {
	if strings.TrimSpace(r.createdBy) != "" {
		return strings.TrimSpace(r.createdBy)
	}
	return "scan-import"
}

func (r *scanImportRun) ingestContext() assetplane.IngestContext {
	if r.callerCtx != nil {
		ctx := *r.callerCtx
		if strings.TrimSpace(ctx.SourceKind) == "" {
			ctx.SourceKind = "operator_import"
		}
		if strings.TrimSpace(ctx.SourceID) == "" {
			ctx.SourceID = fmt.Sprintf("scan_import:%d", r.importID)
		}
		if strings.TrimSpace(ctx.Method) == "" {
			ctx.Method = "scan_import"
		}
		if ctx.Now.IsZero() {
			ctx.Now = r.now
		}
		return ctx
	}
	sourceID := fmt.Sprintf("scan_import:%d", r.importID)
	meta := map[string]any{"import_id": r.importID}
	if strings.TrimSpace(r.format) != "" {
		meta["format"] = r.format
	}
	if strings.TrimSpace(r.filename) != "" {
		meta["filename"] = r.filename
	}
	if strings.TrimSpace(r.sha) != "" {
		meta["sha256"] = r.sha
	}
	return assetplane.IngestContext{
		SourceKind: "operator_import",
		SourceID:   sourceID,
		ActorKind:  "operator",
		ActorID:    r.actorID(),
		TaskID:     r.taskID,
		Method:     "scan_import",
		Now:        r.now,
		LegacyProvenance: &assetplane.LegacyProvenance{
			SourceKind: AssetSourceImport,
			SourceRef:  sourceID,
			Engine:     strings.TrimSpace(r.format),
			Metadata:   meta,
		},
	}
}

func (r *scanImportRun) mergeCounts(counts map[string]int) {
	if r.summary.Counts == nil {
		r.summary.Counts = map[string]int{}
	}
	for status, count := range counts {
		r.summary.Counts[status] += count
		switch status {
		case assetplane.StatusCandidate:
			r.summary.CandidateCount += count
		case assetplane.StatusRejected:
			r.summary.RejectedCount += count
		case assetplane.StatusConflict:
			r.summary.ConflictCount += count
		}
	}
}

func (r *scanImportRun) recordBatchResult(result *assetplane.IngestResult) {
	if result == nil {
		return
	}
	r.summary.Batches++
	r.mergeCounts(result.Counts)
}

func redactedAuditJSON(value any) []byte {
	clean := assetplane.RedactJSONValue(value)
	raw, err := json.Marshal(clean)
	if err != nil || len(raw) == 0 {
		return []byte("{}")
	}
	return raw
}

type scanAuditRow struct {
	assetID    int64
	assetRefID int64
	kind       string
	key        string
	data       []byte
	candidate  bool
	ordinal    int
	ordinalSet bool
}

func (r *scanImportRun) insertAuditRows(rows []scanAuditRow) error {
	if !r.audit {
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for i := range rows {
		row := rows[i]
		ordinal := row.ordinal
		if !row.ordinalSet {
			ordinal = r.nextOrdinal()
		}
		inserted, err := insertScanImportItem(tx, r.importID, row.assetID, row.assetRefID, ordinal,
			row.kind, row.key, row.data, row.candidate, r.now)
		if err != nil {
			return err
		}
		if inserted {
			r.observations++
			r.noteAsset(row.assetID, row.assetRefID)
		}
	}
	return tx.Commit()
}

func (r *scanImportRun) persistIngestSummary() {
	if !r.audit || r.store == nil {
		return
	}
	raw, err := json.Marshal(r.summary)
	if err != nil {
		raw = []byte(`{}`)
	}
	_, _ = r.db.Exec(`UPDATE scan_imports SET ingest_summary=$2::jsonb WHERE id=$1`, r.importID, string(raw))
}

func (s *ScanStore) applyScanImport(importID, companyID, taskID int64, plane string, networkScopeID int64,
	idempotencyKey, format, filename, sha, createdBy string, result *ingest.Result) error {
	run := &scanImportRun{
		store: s, db: s.db, audit: true, importID: importID, companyID: companyID, taskID: taskID,
		networkScopeID: networkScopeID, plane: plane, format: format, filename: filename,
		sha: sha, createdBy: createdBy, idempotencyKey: idempotencyKey,
		now: time.Now().UTC(), assetKeys: map[string]bool{},
	}
	var err error
	switch plane {
	case assetplane.PlaneIntranet:
		err = run.applyIntranet(result)
	default:
		err = run.applyExternal(result)
	}
	if err != nil {
		run.persistIngestSummary()
		return err
	}

	parserCandidates := 0
	for _, candidate := range result.Candidates {
		row := scanAuditRow{
			kind: "candidate", key: candidate.AssetKey,
			data:      redactedAuditJSON(candidate),
			candidate: true,
		}
		if err := run.insertAuditRows([]scanAuditRow{row}); err != nil {
			return err
		}
		parserCandidates++
	}
	for _, fact := range result.Facts {
		row := scanAuditRow{
			kind: "fact", key: "",
			data: redactedAuditJSON(fact),
		}
		if err := run.insertAuditRows([]scanAuditRow{row}); err != nil {
			return err
		}
		run.facts++
	}

	status := scanImportStatusCompleted
	if result.Truncated || result.OverCap > 0 || run.summary.RejectedCount > 0 {
		status = scanImportStatusPartial
	}
	summaryRaw, err := json.Marshal(run.summary)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
UPDATE scan_imports
SET status=$1, assets_count=$2, observations_count=$3, candidates_count=$4,
    facts_count=$5, skipped_count=$6, error='', ingest_summary=$7::jsonb, finished_at=now()
WHERE id=$8`,
		status, run.assetCount(), run.observations, parserCandidates, run.facts,
		result.Skipped, string(summaryRaw), importID)
	return err
}

// ---------------------------------------------------------------------------
// External compatibility path
// ---------------------------------------------------------------------------

type externalScanMapping struct {
	source  ingest.Asset
	item    assetplane.IngestItem
	ordinal int
}

func (r *scanImportRun) applyExternal(result *ingest.Result) error {
	mapped := make([]externalScanMapping, 0, len(result.Assets))
	var rejectedRows []scanAuditRow
	for _, a := range result.Assets {
		asset := a
		ordinal := r.nextOrdinal()
		item, err := externalIngestItemFromScan(asset)
		if err != nil {
			rejectedRows = append(rejectedRows, scanAuditRow{
				kind: externalScanAssetKind(asset), key: scanImportAssetKey(asset),
				data: redactedAuditJSON(scanObservationPayload(asset)), candidate: true,
				ordinal: ordinal, ordinalSet: true,
			})
			continue
		}
		mapped = append(mapped, externalScanMapping{source: asset, item: item, ordinal: ordinal})
	}
	if len(rejectedRows) > 0 {
		// Keep rejected records in the audit trail before processing the
		// accepted chunks. The unified service never sees an unparsable item.
		if err := r.insertAuditRows(rejectedRows); err != nil {
			return err
		}
		run := r
		run.summary.RejectedCount += len(rejectedRows)
		if run.summary.Counts == nil {
			run.summary.Counts = map[string]int{}
		}
		run.summary.Counts[assetplane.StatusRejected] += len(rejectedRows)
	}
	if len(mapped) == 0 {
		return nil
	}
	svc := r.db.AssetIngest()
	ctx := context.Background()
	inCtx := r.ingestContext()
	for start := 0; start < len(mapped); start += scanImportBatchSize {
		end := start + scanImportBatchSize
		if end > len(mapped) {
			end = len(mapped)
		}
		chunk := mapped[start:end]
		items := make([]assetplane.IngestItem, 0, len(chunk))
		for _, entry := range chunk {
			item := entry.item
			item.ClientID = fmt.Sprintf("scan:%d", entry.ordinal)
			items = append(items, item)
		}
		batch := assetplane.IngestBatch{
			Plane:          assetplane.PlaneExternal,
			CompanyID:      r.companyID,
			Mode:           assetplane.ModeObservation,
			IdempotencyKey: r.batchIdempotencyKey("external", start/scanImportBatchSize),
			OnError:        assetplane.OnErrorContinue,
			Items:          items,
		}
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		batchResult, err := svc.IngestLegacyExternalTx(ctx, tx, inCtx, batch)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		if !r.audit {
			for _, item := range batchResult.Items {
				item.Index = start + item.Index
				if batchResult.Replayed {
					item.Replayed = true
				}
				r.collected = append(r.collected, item)
			}
		}
		if r.audit {
			// A replayed batch already committed its enrichment and company
			// attribution. Rebuild audit rows only; never repeat side effects.
			if err := r.materializeExternalChunkTx(tx, batchResult, chunk, !batchResult.Replayed); err != nil {
				_ = tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		r.recordBatchResult(batchResult)
		r.persistIngestSummary()
	}
	return nil
}

func (r *scanImportRun) materializeExternalChunkTx(tx *sql.Tx, result *assetplane.IngestResult, chunk []externalScanMapping, applySideEffects bool) error {
	if len(result.Items) == 0 {
		return nil
	}
	as := &AssetStore{
		db: r.db, company: r.db.Companies(), tx: tx,
		source: &AssetProvenanceInput{
			SourceKind: AssetSourceImport,
			SourceRef:  fmt.Sprintf("scan_import:%d", r.importID),
			Engine:     r.format,
		},
	}
	rows := make([]scanAuditRow, 0, len(result.Items))
	for _, itemResult := range result.Items {
		if itemResult.Index < 0 || itemResult.Index >= len(chunk) {
			continue
		}
		entry := chunk[itemResult.Index]
		row := scanAuditRow{
			kind:       externalScanAssetKind(entry.source),
			key:        scanImportAssetKey(entry.source),
			assetRefID: itemResult.RefID,
			data:       redactedAuditJSON(scanObservationPayload(entry.source)),
			candidate:  itemResult.Status == assetplane.StatusCandidate || itemResult.Status == assetplane.StatusConflict,
			ordinal:    entry.ordinal, ordinalSet: true,
		}
		if itemResult.RefID > 0 {
			var assetID sql.NullInt64
			if err := tx.QueryRow(`SELECT local_id FROM asset_refs WHERE id=$1 AND plane='external'`, itemResult.RefID).Scan(&assetID); err != nil {
				return err
			}
			if assetID.Valid && assetID.Int64 > 0 {
				assetIDVal := assetID.Int64
				row.assetID = assetIDVal
				if applySideEffects && r.companyID > 0 {
					if err := assignScanImportCompany(tx, assetIDVal, r.companyID); err != nil {
						return err
					}
				}
				if applySideEffects {
					a := entry.source
					metadata := map[string]any(nil)
					if a.EdgeEvidence != nil {
						metadata = map[string]any{"edge": a.EdgeEvidence}
					}
					if err := as.UpdateAssetEnrichment(assetIDVal, AssetEnrichment{
						WebServer: a.WebServer, CDNName: a.CDNName, JARM: a.JARM,
						Tags: a.Tags, TLS: a.TLS, ResponseBodyHash: a.ResponseBodyHash,
						ScreenshotArtifactID: a.ScreenshotArtifactID, Metadata: metadata,
					}); err != nil {
						return err
					}
					if a.Type == "service" && a.Port > 0 {
						proto := strings.ToLower(strings.TrimSpace(a.Proto))
						if proto == "" {
							proto = "tcp"
						}
						if err := as.UpsertAssetService(AssetServiceDetail{
							AssetID: assetIDVal, IP: a.IP, Port: a.Port, Protocol: proto,
							ServiceName: a.ServiceName, Product: a.ServiceProduct,
							Version: a.ServiceVersion, CPE: a.ServiceCPE,
							Source: sanitizeCollectionSource(AssetSourceImport, AssetSourceLegacy),
						}); err != nil {
							return err
						}
					}
				}
			}
		}
		rows = append(rows, row)
	}
	if len(rows) > 0 {
		for i := range rows {
			row := rows[i]
			ordinal := row.ordinal
			if !row.ordinalSet {
				ordinal = r.nextOrdinal()
			}
			inserted, err := insertScanImportItem(tx, r.importID, row.assetID, row.assetRefID, ordinal,
				row.kind, row.key, row.data, row.candidate, r.now)
			if err != nil {
				return err
			}
			if inserted {
				r.observations++
				r.noteAsset(row.assetID, row.assetRefID)
			}
		}
	}
	return nil
}

func scanObservationPayload(a ingest.Asset) scan.ObservationPayload {
	return scan.ObservationPayload{
		Asset: &a, WebServer: a.WebServer, CDNName: a.CDNName, JARM: a.JARM,
		Tags: a.Tags, EdgeEvidence: a.EdgeEvidence, TLS: a.TLS,
		ResponseBodyHash: a.ResponseBodyHash, ScreenshotArtifactID: a.ScreenshotArtifactID,
	}
}

func externalScanAssetKind(a ingest.Asset) string {
	switch strings.TrimSpace(a.Type) {
	case "root_domain", "subdomain", "ip", "app", "service", "endpoint":
		return strings.TrimSpace(a.Type)
	default:
		return "asset"
	}
}

func externalIngestItemFromScan(a ingest.Asset) (assetplane.IngestItem, error) {
	ids := map[string]any{}
	fields := map[string]any{}
	item := assetplane.IngestItem{Kind: strings.TrimSpace(a.Type)}
	addString := func(dst map[string]any, key, value string) {
		if v := strings.TrimSpace(value); v != "" {
			dst[key] = v
		}
	}
	addStrings := func(dst map[string]any, key string, values []string) {
		if len(values) > 0 {
			dst[key] = values
		}
	}
	switch item.Kind {
	case "root_domain":
		addString(ids, "domain", a.Domain)
		addString(fields, "icp", a.ICP)
	case "subdomain":
		addString(ids, "domain", a.Domain)
		addString(ids, "record_type", a.RecordType)
		addStrings(ids, "record_value", a.RecordValue)
		addString(fields, "icp", a.ICP)
	case "ip":
		addString(ids, "ip", a.IP)
		addStrings(fields, "bound_domains", a.BoundDomains)
		if len(a.OpenPorts) > 0 {
			ports := make([]any, 0, len(a.OpenPorts))
			for _, p := range a.OpenPorts {
				entry := map[string]any{"port": p.Port}
				if p.Protocol != "" {
					entry["protocol"] = p.Protocol
				}
				if p.Service != "" {
					entry["service"] = p.Service
				}
				ports = append(ports, entry)
			}
			fields["open_ports"] = ports
		}
	case "app":
		addString(ids, "app_name", a.AppName)
		addString(ids, "bundle_id", a.BundleID)
		addString(fields, "category", a.Category)
		addString(fields, "description", a.Description)
		addString(fields, "app_icp", a.AppICP)
	case "service":
		if strings.TrimSpace(a.URL) != "" {
			addString(ids, "url", a.URL)
			addServiceLocationIdentifiers(ids, a.URL, a.IP)
			addStrings(fields, "technologies", a.Technologies)
			if a.StatusCode != nil {
				fields["status_code"] = *a.StatusCode
			}
			if a.ContentLength != nil {
				fields["content_length"] = *a.ContentLength
			}
			addString(fields, "page_title", a.PageTitle)
			addString(fields, "favicon_mmh3", a.FaviconMMH3)
			addString(fields, "favicon_url", a.FaviconURL)
			addString(fields, "service_name", a.ServiceName)
			addString(fields, "product", a.ServiceProduct)
			addString(fields, "version", a.ServiceVersion)
			addStrings(fields, "cpe", a.ServiceCPE)
			if a.Port > 0 {
				fields["port"] = a.Port
			}
			addString(fields, "proto", a.Proto)
		} else if strings.TrimSpace(a.ServiceName) == "" && strings.TrimSpace(a.IP) != "" && a.Port > 0 {
			// Port-only observations used to be stored on the IP row.
			item.Kind = "ip"
			addString(ids, "ip", a.IP)
			port := map[string]any{"port": a.Port}
			if a.Proto != "" {
				port["protocol"] = a.Proto
			}
			fields["open_ports"] = []any{port}
		} else {
			addString(ids, "service_name", a.ServiceName)
			addString(ids, "ip", a.IP)
			addString(ids, "domain", a.Domain)
			if a.Port > 0 {
				ids["port"] = a.Port
			}
			addString(ids, "proto", a.Proto)
			addString(fields, "product", a.ServiceProduct)
			addString(fields, "version", a.ServiceVersion)
			addStrings(fields, "cpe", a.ServiceCPE)
		}
	case "endpoint":
		addString(ids, "url", a.URL)
		addString(ids, "method", a.Method)
		addString(ids, "ip", a.IP)
		addString(ids, "domain", a.Domain)
		if len(a.Params) > 0 {
			params := make([]any, 0, len(a.Params))
			for _, p := range a.Params {
				params = append(params, p)
			}
			fields["params"] = params
		}
	default:
		return item, fmt.Errorf("unsupported scan asset type %q", a.Type)
	}
	item.Identifiers = ids
	item.Fields = fields
	return item, nil
}

func addServiceLocationIdentifiers(ids map[string]any, rawURL, fallbackIP string) {
	if ip := validScanIP(fallbackIP); ip != "" {
		ids["ip"] = ip
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return
	}
	if ip := net.ParseIP(host); ip != nil {
		ids["ip"] = ip.String()
		return
	}
	if _, ok := ids["domain"]; !ok {
		if _, err := assetplane.NormalizeDomain(host); err == nil {
			ids["domain"] = host
		}
	}
}

func validScanIP(raw string) string {
	ip := net.ParseIP(strings.Trim(strings.TrimSpace(raw), "[]"))
	if ip == nil {
		return ""
	}
	return ip.String()
}

// ---------------------------------------------------------------------------
// Intranet path: host -> app -> service/endpoint
// ---------------------------------------------------------------------------

type intranetHostAgg struct {
	ip        string
	hostname  string
	fqdn      string
	adDomain  string
	os        string
	joinState string
	workgroup string
	macs      []string
}

type intranetAppAgg struct {
	key      string
	url      string
	name     string
	hostIP   string
	techs    []string
	favicon  string
	banner   string
	category string
	descr    string
}

type intranetServicePlan struct {
	ip          string
	port        int
	proto       string
	serviceName string
	product     string
	version     string
	banner      string
	cpe         []string
}

type intranetEndpointPlan struct {
	url         string
	method      string
	params      []map[string]any
	statusCode  *int
	contentType string
}

type intranetRejected struct {
	kind    string
	key     string
	data    map[string]any
	ordinal int
}

func (r *scanImportRun) applyIntranet(result *ingest.Result) error {
	hosts := map[string]*intranetHostAgg{}
	apps := map[string]*intranetAppAgg{}
	var services []intranetServicePlan
	var endpoints []intranetEndpointPlan
	var rejected []intranetRejected

	ensureHost := func(ip string) *intranetHostAgg {
		agg := hosts[ip]
		if agg == nil {
			agg = &intranetHostAgg{ip: ip}
			hosts[ip] = agg
		}
		return agg
	}
	mergeHost := func(ip string, a ingest.Asset) {
		if ip == "" {
			return
		}
		agg := ensureHost(ip)
		if agg.hostname == "" && len(a.Hostnames) > 0 {
			agg.hostname = strings.TrimSpace(a.Hostnames[0])
		}
		if agg.fqdn == "" {
			for _, h := range a.Hostnames {
				if strings.Contains(strings.TrimSpace(h), ".") {
					agg.fqdn = strings.TrimSpace(h)
					break
				}
			}
		}
		if agg.adDomain == "" {
			agg.adDomain = strings.TrimSpace(a.ADDomain)
		}
		if agg.os == "" {
			agg.os = strings.TrimSpace(a.OperatingSystem)
		}
		if agg.joinState == "" {
			agg.joinState = scanImportJoinState(a.JoinState)
		}
		if agg.workgroup == "" {
			agg.workgroup = strings.TrimSpace(a.Workgroup)
		}
		for _, mac := range a.MACAddresses {
			if mac = strings.TrimSpace(mac); mac != "" {
				agg.macs = append(agg.macs, mac)
			}
		}
	}

	for _, a := range result.Assets {
		asset := a
		ordinal := r.nextOrdinal()
		ip := validScanIP(asset.IP)
		switch strings.TrimSpace(asset.Type) {
		case "ip":
			if ip == "" {
				rejected = append(rejected, intranetRejected{"host", scanImportAssetKey(asset), intranetAuditData(asset), ordinal})
				continue
			}
			mergeHost(ip, asset)
			for _, p := range asset.OpenPorts {
				if p.Port <= 0 || p.Port > 65535 {
					continue
				}
				services = append(services, intranetServicePlan{
					ip: ip, port: p.Port, proto: p.Protocol, serviceName: p.Service,
				})
			}
		case "service":
			if ip != "" {
				mergeHost(ip, asset)
			}
			rawURL := strings.TrimSpace(asset.URL)
			if rawURL != "" {
				key := scanURLOriginKey(rawURL)
				if key == "" {
					key = "url:" + rawURL
				}
				agg := apps[key]
				if agg == nil {
					agg = &intranetAppAgg{key: key, url: rawURL, hostIP: ip}
					apps[key] = agg
				}
				if agg.name == "" {
					agg.name = firstNonEmpty(asset.ServiceName, asset.PageTitle, scanImportURLHost(rawURL))
				}
				if agg.favicon == "" {
					agg.favicon = strings.TrimSpace(asset.FaviconMMH3)
				}
				if agg.banner == "" {
					agg.banner = strings.TrimSpace(firstNonEmpty(asset.WebServer, asset.PageTitle))
				}
				agg.techs = append(agg.techs, asset.Technologies...)
				if agg.hostIP == "" {
					agg.hostIP = ip
				}
			}
			if ip != "" && asset.Port > 0 {
				name := strings.TrimSpace(asset.ServiceName)
				if name == "" && rawURL != "" {
					name = scanURLScheme(rawURL)
				}
				services = append(services, intranetServicePlan{
					ip: ip, port: asset.Port, proto: asset.Proto, serviceName: name,
					product: asset.ServiceProduct, version: asset.ServiceVersion,
					banner: firstNonEmpty(asset.PageTitle, asset.WebServer), cpe: asset.ServiceCPE,
				})
			}
			if ip == "" && rawURL == "" {
				rejected = append(rejected, intranetRejected{"service", scanImportAssetKey(asset), intranetAuditData(asset), ordinal})
			}
		case "endpoint":
			rawURL := strings.TrimSpace(asset.URL)
			method := strings.ToUpper(strings.TrimSpace(asset.Method))
			if rawURL == "" || method == "" {
				rejected = append(rejected, intranetRejected{"endpoint", scanImportAssetKey(asset), intranetAuditData(asset), ordinal})
				continue
			}
			key := scanURLOriginKey(rawURL)
			if key == "" {
				key = "url:" + rawURL
			}
			if apps[key] == nil {
				apps[key] = &intranetAppAgg{
					key: key, url: key, name: firstNonEmpty(scanImportURLHost(rawURL), "endpoint"),
					hostIP: ip,
				}
			} else if apps[key].hostIP == "" {
				apps[key].hostIP = ip
			}
			if ip != "" {
				mergeHost(ip, asset)
			}
			endpoints = append(endpoints, intranetEndpointPlan{
				url: rawURL, method: method, params: asset.Params,
				statusCode: asset.StatusCode, contentType: asset.ContentType,
			})
		case "app":
			name := strings.TrimSpace(firstNonEmpty(asset.AppName, asset.BundleID))
			key := "name:" + name
			if strings.TrimSpace(asset.URL) != "" {
				key = scanURLOriginKey(asset.URL)
				if key == "" {
					key = "url:" + asset.URL
				}
			}
			if name == "" && strings.TrimSpace(asset.URL) == "" {
				rejected = append(rejected, intranetRejected{"app", scanImportAssetKey(asset), intranetAuditData(asset), ordinal})
				continue
			}
			if ip != "" {
				mergeHost(ip, asset)
			}
			agg := apps[key]
			if agg == nil {
				agg = &intranetAppAgg{key: key, url: strings.TrimSpace(asset.URL), name: name, hostIP: ip}
				apps[key] = agg
			}
			if agg.name == "" {
				agg.name = name
			}
			if agg.category == "" {
				agg.category = strings.TrimSpace(asset.Category)
			}
			if agg.descr == "" {
				agg.descr = strings.TrimSpace(asset.Description)
			}
			agg.techs = append(agg.techs, asset.Technologies...)
		case "root_domain", "subdomain":
			rejected = append(rejected, intranetRejected{"ad_domain", scanImportAssetKey(asset), intranetAuditData(asset), ordinal})
		default:
			rejected = append(rejected, intranetRejected{"asset", scanImportAssetKey(asset), intranetAuditData(asset), ordinal})
		}
	}

	if len(rejected) > 0 {
		rows := make([]scanAuditRow, 0, len(rejected))
		for _, rej := range rejected {
			rows = append(rows, scanAuditRow{
				kind: rej.kind, key: rej.key, data: redactedAuditJSON(rej.data),
				candidate: true, ordinal: rej.ordinal, ordinalSet: true,
			})
		}
		if err := r.insertAuditRows(rows); err != nil {
			return err
		}
		r.summary.RejectedCount += len(rows)
		if r.summary.Counts == nil {
			r.summary.Counts = map[string]int{}
		}
		r.summary.Counts[assetplane.StatusRejected] += len(rows)
	}

	// Phase A: hosts.
	hostIPs := make([]string, 0, len(hosts))
	for ip := range hosts {
		hostIPs = append(hostIPs, ip)
	}
	sort.Strings(hostIPs)
	hostItems := make([]assetplane.IngestItem, 0, len(hostIPs))
	for _, ip := range hostIPs {
		agg := hosts[ip]
		ids := map[string]any{"ip": ip}
		if agg.hostname != "" {
			ids["hostname"] = agg.hostname
		}
		if agg.fqdn != "" {
			ids["fqdn"] = agg.fqdn
		}
		if agg.adDomain != "" {
			ids["ad_domain"] = agg.adDomain
		}
		if len(agg.macs) > 0 {
			ids["mac_addresses"] = agg.macs
		}
		fields := map[string]any{}
		if agg.hostname != "" {
			fields["hostname"] = agg.hostname
		}
		if agg.fqdn != "" {
			fields["fqdn"] = agg.fqdn
		}
		if agg.os != "" {
			fields["operating_system"] = agg.os
		}
		join := agg.joinState
		if join == "" && agg.adDomain != "" {
			join = "ad_domain"
		}
		if join != "" {
			fields["join_state"] = join
		}
		if agg.workgroup != "" {
			fields["workgroup_name"] = agg.workgroup
		}
		hostItems = append(hostItems, assetplane.IngestItem{
			ClientID: "host:" + ip, Kind: "host", Identifiers: ids, Fields: fields,
		})
	}
	hostRefs := map[string]int64{}
	hostResults, err := r.runIntranetBatches("host", hostItems, false)
	if err != nil {
		return err
	}
	{
		rows := make([]scanAuditRow, 0, len(hostResults))
		for _, res := range hostResults {
			ip := strings.TrimPrefix(res.ClientID, "host:")
			if res.RefID > 0 {
				hostRefs[ip] = res.RefID
			}
			rows = append(rows, scanAuditRow{
				kind: "host", key: ip, assetRefID: res.RefID,
				candidate: res.Status == assetplane.StatusCandidate || res.Status == assetplane.StatusConflict,
				data:      redactedAuditJSON(intranetHostAudit(hosts[ip])),
			})
		}
		if err := r.insertAuditRows(rows); err != nil {
			return err
		}
	}

	// Phase B: apps.
	appKeys := make([]string, 0, len(apps))
	for key := range apps {
		appKeys = append(appKeys, key)
	}
	sort.Strings(appKeys)
	appItems := make([]assetplane.IngestItem, 0, len(appKeys))
	for _, key := range appKeys {
		agg := apps[key]
		ids := map[string]any{}
		if agg.url != "" {
			ids["url"] = agg.url
		} else if agg.name != "" {
			ids["app_key"] = agg.name
		}
		if ref := hostRefs[agg.hostIP]; ref > 0 {
			ids["host_ref_id"] = ref
		}
		if len(ids) == 0 {
			continue
		}
		fields := map[string]any{}
		if agg.name != "" {
			fields["name"] = agg.name
		}
		if len(agg.techs) > 0 {
			fields["tech_stack"] = dedupeStrings(agg.techs)
		}
		if agg.favicon != "" {
			fields["favicon_hash"] = agg.favicon
		}
		if agg.banner != "" {
			fields["banner"] = agg.banner
		}
		if agg.category != "" {
			fields["category"] = agg.category
		}
		if agg.descr != "" {
			fields["description"] = agg.descr
		}
		appItems = append(appItems, assetplane.IngestItem{
			ClientID: "app:" + key, Kind: "app", Identifiers: ids, Fields: fields,
		})
	}
	appRefs := map[string]int64{}
	appResults, err := r.runIntranetBatches("app", appItems, false)
	if err != nil {
		return err
	}
	{
		rows := make([]scanAuditRow, 0, len(appResults))
		for _, res := range appResults {
			key := strings.TrimPrefix(res.ClientID, "app:")
			if res.RefID > 0 {
				appRefs[key] = res.RefID
			}
			agg := apps[key]
			data := map[string]any{}
			if agg != nil {
				data = map[string]any{"url": agg.url, "name": agg.name, "tech_stack": agg.techs}
			}
			rows = append(rows, scanAuditRow{
				kind: "app", key: key, assetRefID: res.RefID,
				candidate: res.Status == assetplane.StatusCandidate || res.Status == assetplane.StatusConflict,
				data:      redactedAuditJSON(data),
			})
		}
		if err := r.insertAuditRows(rows); err != nil {
			return err
		}
	}

	// Phase C: services and endpoints.
	sort.SliceStable(services, func(i, j int) bool {
		if services[i].ip != services[j].ip {
			return services[i].ip < services[j].ip
		}
		if services[i].port != services[j].port {
			return services[i].port < services[j].port
		}
		return services[i].serviceName < services[j].serviceName
	})
	serviceItems := make([]assetplane.IngestItem, 0, len(services))
	serviceIndex := map[string]int{}
	for _, svc := range services {
		hostRef := hostRefs[svc.ip]
		if hostRef <= 0 || svc.port <= 0 || svc.port > 65535 {
			continue
		}
		ids := map[string]any{
			"host_ref_id": hostRef, "port": svc.port,
		}
		proto := strings.ToLower(strings.TrimSpace(svc.proto))
		if proto != "" {
			ids["transport"] = proto
		}
		fields := map[string]any{}
		if svc.serviceName != "" {
			fields["service_name"] = svc.serviceName
		}
		if svc.product != "" {
			fields["product"] = svc.product
		}
		if svc.version != "" {
			fields["version"] = svc.version
		}
		if svc.banner != "" {
			fields["banner"] = svc.banner
		}
		if proto != "" {
			fields["protocol"] = proto
		}
		if len(svc.cpe) > 0 {
			fields["cpe"] = svc.cpe
		}
		clientKey := fmt.Sprintf("service:%s:%d:%s", svc.ip, svc.port, svc.serviceName)
		if idx, ok := serviceIndex[clientKey]; ok {
			for k, v := range fields {
				serviceItems[idx].Fields[k] = v
			}
			continue
		}
		serviceIndex[clientKey] = len(serviceItems)
		serviceItems = append(serviceItems, assetplane.IngestItem{
			ClientID: clientKey, Kind: "service", Identifiers: ids, Fields: fields,
		})
	}
	endpointItems := make([]assetplane.IngestItem, 0, len(endpoints))
	endpointIndex := map[string]int{}
	for _, ep := range endpoints {
		origin := scanURLOriginKey(ep.url)
		appRef := appRefs[origin]
		if appRef <= 0 {
			if err := r.insertAuditRows([]scanAuditRow{{
				kind: "endpoint", key: ep.url, candidate: true,
				data: redactedAuditJSON(map[string]any{"url": ep.url, "method": ep.method}),
			}}); err != nil {
				return err
			}
			continue
		}
		ids := map[string]any{"app_ref_id": appRef, "url": ep.url, "method": ep.method}
		fields := map[string]any{}
		if ep.params != nil {
			params := make([]any, 0, len(ep.params))
			for _, p := range ep.params {
				params = append(params, p)
			}
			fields["params"] = params
		}
		if ep.statusCode != nil {
			fields["status_code"] = *ep.statusCode
		}
		if ep.contentType != "" {
			fields["content_type"] = ep.contentType
		}
		clientKey := "endpoint:" + ep.method + ":" + ep.url
		if idx, ok := endpointIndex[clientKey]; ok {
			for k, v := range fields {
				endpointItems[idx].Fields[k] = v
			}
			continue
		}
		endpointIndex[clientKey] = len(endpointItems)
		endpointItems = append(endpointItems, assetplane.IngestItem{
			ClientID: clientKey, Kind: "endpoint",
			Identifiers: ids, Fields: fields,
		})
	}
	combined := append(serviceItems, endpointItems...)
	if len(combined) > 0 {
		results, err := r.runIntranetBatches("object", combined, false)
		if err != nil {
			return err
		}
		rows := make([]scanAuditRow, 0, len(results))
		for _, res := range results {
			rows = append(rows, scanAuditRow{
				kind: res.Kind, key: res.ClientID, assetRefID: res.RefID,
				candidate: res.Status == assetplane.StatusCandidate || res.Status == assetplane.StatusConflict,
				data:      redactedAuditJSON(map[string]any{"client_id": res.ClientID, "kind": res.Kind}),
			})
		}
		if err := r.insertAuditRows(rows); err != nil {
			return err
		}
	}
	return nil
}

func (r *scanImportRun) runIntranetBatches(phase string, items []assetplane.IngestItem, external bool) ([]assetplane.IngestItemResult, error) {
	if len(items) == 0 {
		return nil, nil
	}
	svc := r.db.AssetIngest()
	ctx := context.Background()
	out := make([]assetplane.IngestItemResult, 0, len(items))
	for start := 0; start < len(items); start += scanImportBatchSize {
		end := start + scanImportBatchSize
		if end > len(items) {
			end = len(items)
		}
		batch := assetplane.IngestBatch{
			Plane:          assetplane.PlaneIntranet,
			CompanyID:      r.companyID,
			NetworkScopeID: r.networkScopeID,
			Mode:           assetplane.ModeObservation,
			IdempotencyKey: r.batchIdempotencyKey(phase, start/scanImportBatchSize),
			OnError:        assetplane.OnErrorContinue,
			Items:          items[start:end],
		}
		result, err := svc.Ingest(ctx, r.ingestContext(), batch)
		if err != nil {
			return nil, err
		}
		r.recordBatchResult(result)
		for _, item := range result.Items {
			item.Index += start
			if result.Replayed {
				item.Replayed = true
			}
			out = append(out, item)
			if !r.audit {
				r.collected = append(r.collected, item)
			}
		}
		r.persistIngestSummary()
	}
	return out, nil
}

// IngestScanAssets runs parser output through the unified ingest service for
// AI scan tools. It does not write scan_imports audit rows; callers that need
// file-import auditing use ImportScanOutput. The idempotency prefix must be
// stable for the same file, company, plane and network scope.
func (svc *AssetIngestService) IngestScanAssets(
	ctx context.Context, inCtx assetplane.IngestContext, plane string, companyID, scopeID int64,
	idempotencyKey string, assets []ingest.Asset,
) (map[string]int, []assetplane.IngestItemResult, error) {
	plane = strings.ToLower(strings.TrimSpace(plane))
	if plane == "" {
		plane = assetplane.PlaneExternal
	}
	if plane != assetplane.PlaneExternal && plane != assetplane.PlaneIntranet {
		return nil, nil, assetplane.IngestErrorf("unsupported_plane", "scanner output only supports external or intranet")
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = fmt.Sprintf("scan-tool:%d:%d", svc.nowUTC().UnixNano(), companyID)
	}
	callerCtx := inCtx
	if callerCtx.Now.IsZero() {
		callerCtx.Now = svc.nowUTC()
	}
	run := &scanImportRun{
		db: svc.db, audit: false, companyID: companyID, taskID: inCtx.TaskID,
		networkScopeID: scopeID, plane: plane, idempotencyKey: strings.TrimSpace(idempotencyKey),
		now: callerCtx.Now, assetKeys: map[string]bool{}, callerCtx: &callerCtx,
	}
	result := &ingest.Result{Assets: assets}
	var err error
	switch plane {
	case assetplane.PlaneIntranet:
		err = run.applyIntranet(result)
	default:
		err = run.applyExternal(result)
	}
	if err != nil {
		return run.summary.Counts, run.collected, err
	}
	return run.summary.Counts, run.collected, nil
}

func intranetHostAudit(agg *intranetHostAgg) map[string]any {
	if agg == nil {
		return map[string]any{}
	}
	return map[string]any{
		"ip": agg.ip, "hostname": agg.hostname, "fqdn": agg.fqdn,
		"ad_domain": agg.adDomain, "operating_system": agg.os,
		"join_state": agg.joinState, "workgroup_name": agg.workgroup,
		"mac_addresses": dedupeStrings(agg.macs),
	}
}

func intranetAuditData(a ingest.Asset) map[string]any {
	return map[string]any{
		"type": a.Type, "domain": a.Domain, "ip": a.IP, "hostnames": a.Hostnames,
		"url": a.URL, "method": a.Method,
	}
}

func scanImportJoinState(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "", "ad_domain", "entra_hybrid", "entra_joined", "entra_registered", "workgroup", "standalone", "unknown":
		return value
	default:
		return ""
	}
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, value := range in {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func scanURLOriginKey(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	if !strings.Contains(text, "://") {
		text = "http://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.ToLower(u.Host)
	return scheme + "://" + host
}

func scanImportURLHost(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	if !strings.Contains(text, "://") {
		text = "http://" + text
	}
	u, err := url.Parse(text)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func scanURLScheme(raw string) string {
	text := strings.TrimSpace(raw)
	if u, err := url.Parse(text); err == nil && u.Scheme != "" {
		return strings.ToLower(u.Scheme)
	}
	return ""
}
