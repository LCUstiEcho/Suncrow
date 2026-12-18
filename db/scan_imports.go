package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/assetplane"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

var (
	// ErrScanImportNotFound is returned for an unknown import id.
	ErrScanImportNotFound = errors.New("scan import not found")
	// ErrScanImportParse marks a file that could not be parsed.
	ErrScanImportParse = errors.New("scan import parse failed")
	// ErrScanImportValidation marks an invalid import request.
	ErrScanImportValidation = errors.New("invalid scan import")
	// ErrScanImportPlaneUnsupported marks a resource plane that scanner output
	// cannot create (cloud structured objects come from connectors/tools).
	ErrScanImportUnsupportedPlane = errors.New("unsupported scan import plane")
	// ErrScanImportProcessing is returned when another request is currently
	// importing the same file identity.
	ErrScanImportProcessing = errors.New("scan import is already processing")
)

// ScanImport is one audited external scanner import.
type ScanImport struct {
	ID                int64             `json:"id"`
	CompanyID         *int64            `json:"company_id,omitempty"`
	TaskID            *int64            `json:"task_id,omitempty"`
	SourceKind        string            `json:"source_kind"`
	Format            string            `json:"format"`
	Filename          string            `json:"filename"`
	ContentType       string            `json:"content_type"`
	SizeBytes         int64             `json:"size_bytes"`
	SHA256            string            `json:"sha256"`
	Status            string            `json:"status"`
	AssetsCount       int               `json:"assets_count"`
	ObservationsCount int               `json:"observations_count"`
	CandidatesCount   int               `json:"candidates_count"`
	FactsCount        int               `json:"facts_count"`
	SkippedCount      int               `json:"skipped_count"`
	Error             string            `json:"error"`
	CreatedBy         string            `json:"created_by"`
	CreatedAt         time.Time         `json:"created_at"`
	FinishedAt        *time.Time        `json:"finished_at,omitempty"`
	AssetPlane        string            `json:"asset_plane"`
	NetworkScopeID    *int64            `json:"network_scope_id,omitempty"`
	Ingest            *ScanImportIngest `json:"ingest,omitempty"`
}

// ScanImportIngest summarizes the unified ingest batches that materialized one
// scanner file. Counts mirror IngestResult.Counts and never contain raw input.
type ScanImportIngest struct {
	Batches        int            `json:"batches"`
	Counts         map[string]int `json:"counts"`
	CandidateCount int            `json:"candidate_count"`
	RejectedCount  int            `json:"rejected_count"`
	ConflictCount  int            `json:"conflict_count,omitempty"`
}

// ScanImportItem is one normalized observation or scanner hint kept for audit.
// Candidate items never create findings automatically.
type ScanImportItem struct {
	ID          int64           `json:"id"`
	ImportID    int64           `json:"import_id"`
	AssetID     *int64          `json:"asset_id,omitempty"`
	AssetRefID  *int64          `json:"asset_ref_id,omitempty"`
	Ordinal     int             `json:"ordinal"`
	Kind        string          `json:"kind"`
	AssetKey    string          `json:"asset_key"`
	RecordHash  string          `json:"record_hash"`
	IsCandidate bool            `json:"is_candidate"`
	Data        json.RawMessage `json:"data"`
	CreatedAt   time.Time       `json:"created_at"`
}

// ImportScanOutputReq is one external scanner output file.
type ImportScanOutputReq struct {
	CompanyID      int64
	TaskID         int64
	Format         string
	Filename       string
	ContentType    string
	Content        []byte
	CreatedBy      string
	AssetPlane     string
	NetworkScopeID int64
	IdempotencyKey string
}

const (
	scanImportStatusProcessing = "processing"
	scanImportStatusCompleted  = "completed"
	scanImportStatusPartial    = "partial"
	scanImportStatusFailed     = "failed"
)

// ImportScanOutput parses and imports one scanner file atomically. Re-importing
// the same bytes for the same company/task returns the original completed or
// partial import; a failed import is claimed and retried in place.
func (s *ScanStore) ImportScanOutput(req ImportScanOutputReq) (*ScanImport, bool, error) {
	format := strings.TrimSpace(req.Format)
	if !ingest.ValidFormat(format) {
		return nil, false, fmt.Errorf("%w: unsupported format %q", ErrScanImportValidation, format)
	}
	if len(req.Content) == 0 {
		return nil, false, fmt.Errorf("%w: file is empty", ErrScanImportValidation)
	}
	plane := strings.ToLower(strings.TrimSpace(req.AssetPlane))
	if plane == "" {
		plane = assetplane.PlaneExternal
	}
	if plane != assetplane.PlaneExternal && plane != assetplane.PlaneIntranet {
		return nil, false, fmt.Errorf("%w: asset_plane %q is not supported for scanner output", ErrScanImportUnsupportedPlane, plane)
	}
	if req.NetworkScopeID < 0 {
		return nil, false, fmt.Errorf("%w: network_scope_id must be positive", ErrScanImportValidation)
	}
	if plane == assetplane.PlaneExternal && req.NetworkScopeID > 0 {
		return nil, false, fmt.Errorf("%w: network_scope_id is only valid for intranet imports", ErrScanImportValidation)
	}
	companyID, taskID, err := s.resolveScanImportTarget(req.CompanyID, req.TaskID)
	if err != nil {
		return nil, false, err
	}
	if plane == assetplane.PlaneIntranet {
		if companyID <= 0 {
			return nil, false, fmt.Errorf("%w: company_id is required for intranet imports", ErrScanImportValidation)
		}
		if taskID > 0 {
			var taskCompany sql.NullInt64
			if err := s.db.QueryRow(`SELECT company_id FROM tasks WHERE id=$1`, taskID).Scan(&taskCompany); err != nil {
				return nil, false, err
			}
			if taskCompany.Valid && taskCompany.Int64 != companyID {
				return nil, false, fmt.Errorf("%w: task does not belong to the selected company", ErrScanImportValidation)
			}
		}
	}
	if req.NetworkScopeID > 0 {
		var ok bool
		if err := s.db.QueryRow(`
SELECT EXISTS(
    SELECT 1 FROM network_scopes ns
    JOIN asset_owner_scopes aos ON aos.id = ns.owner_scope_id
    WHERE ns.id=$1 AND ns.status <> 'archived'
      AND aos.kind='company' AND aos.company_id=$2
)`, req.NetworkScopeID, companyID).Scan(&ok); err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, fmt.Errorf("%w: network_scope_id is not in the selected company", ErrScanImportValidation)
		}
	}
	sum := sha256.Sum256(req.Content)
	sha := hex.EncodeToString(sum[:])
	filename := sanitizeArtifactName(req.Filename)
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if idempotencyKey == "" {
		idempotencyKey = fmt.Sprintf("scan-import:%s:%d:%d:%s:%d", sha, companyID, taskID, plane, req.NetworkScopeID)
	}
	var (
		importID int64
		existing *ScanImport
	)
	for attempt := 0; attempt < 3 && importID == 0 && existing == nil; attempt++ {
		importID, existing, err = s.claimScanImport(sha, companyID, taskID, plane, req.NetworkScopeID,
			format, filename, strings.TrimSpace(req.ContentType), len(req.Content),
			strings.TrimSpace(req.CreatedBy), idempotencyKey)
		if err != nil {
			return nil, false, err
		}
	}
	if existing != nil {
		return existing, true, nil
	}
	if importID == 0 {
		return nil, false, ErrScanImportProcessing
	}
	// A failed attempt can leave audit rows from already-committed chunks.
	// Rebuild them deterministically on the retry so counts stay accurate.
	if _, err := s.db.Exec(`DELETE FROM scan_import_items WHERE import_id=$1`, importID); err != nil {
		s.failScanImport(importID, "scan_import_write_failed")
		return nil, false, errors.New("scan import bookkeeping failed")
	}

	result, err := ingest.Parse(format, bytes.NewReader(req.Content))
	if err != nil {
		s.failScanImport(importID, "scan_import_parse_failed")
		item, _ := s.GetScanImport(importID)
		return item, false, fmt.Errorf("%w: scanner output could not be parsed", ErrScanImportParse)
	}
	if err := s.applyScanImport(importID, companyID, taskID, plane, req.NetworkScopeID, idempotencyKey, format, filename, sha, strings.TrimSpace(req.CreatedBy), result); err != nil {
		s.failScanImport(importID, scanImportFailureCode(err))
		item, _ := s.GetScanImport(importID)
		if _, ok := err.(*assetplane.IngestError); ok {
			return item, false, err
		}
		return item, false, errors.New("scan import failed")
	}
	item, err := s.GetScanImport(importID)
	if err != nil {
		return nil, false, err
	}
	return item, false, nil
}

// claimScanImport returns either a claimed processing import id or an existing
// completed/partial import (duplicate upload). A concurrent processing import
// returns ErrScanImportProcessing; races that change status return zeros so
// the caller can re-read the row.
func (s *ScanStore) claimScanImport(
	sha string, companyID, taskID int64, plane string, networkScopeID int64,
	format, filename, contentType string, sizeBytes int, createdBy, idempotencyKey string,
) (int64, *ScanImport, error) {
	existing, err := s.scanImportByFile(sha, companyID, taskID, plane, networkScopeID)
	if errors.Is(err, ErrScanImportNotFound) {
		var id int64
		err = s.db.QueryRow(`
INSERT INTO scan_imports(
    company_id, task_id, source_kind, format, filename, content_type,
    size_bytes, sha256, status, created_by, asset_plane, network_scope_id,
    idempotency_key
) VALUES (
    NULLIF($1,0), NULLIF($2,0), 'import', $3, $4, $5, $6, $7, $8, $9,
    $10, NULLIF($11,0), $12
)
ON CONFLICT DO NOTHING
RETURNING id`,
			companyID, taskID, format, filename, contentType, sizeBytes, sha,
			scanImportStatusProcessing, createdBy, plane, networkScopeID, idempotencyKey,
		).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil, nil
		}
		if err != nil {
			return 0, nil, err
		}
		return id, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	switch existing.Status {
	case scanImportStatusCompleted, scanImportStatusPartial:
		return 0, existing, nil
	case scanImportStatusProcessing:
		return 0, nil, ErrScanImportProcessing
	case scanImportStatusFailed:
		var id int64
		err := s.db.QueryRow(`
UPDATE scan_imports
SET status=$2, error='', finished_at=NULL, assets_count=0, observations_count=0,
    candidates_count=0, facts_count=0, skipped_count=0, ingest_summary='{}'::jsonb,
    format=$3, filename=$4, content_type=$5, size_bytes=$6, created_by=$7,
    idempotency_key=$8
WHERE id=$1 AND status=$9
RETURNING id`,
			existing.ID, scanImportStatusProcessing, format, filename, contentType,
			sizeBytes, createdBy, idempotencyKey, scanImportStatusFailed,
		).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil, nil
		}
		if err != nil {
			return 0, nil, err
		}
		return id, nil, nil
	default:
		return 0, nil, nil
	}
}

func (s *ScanStore) resolveScanImportTarget(companyID, taskID int64) (int64, int64, error) {
	if companyID < 0 || taskID < 0 {
		return 0, 0, fmt.Errorf("%w: company_id and task_id must be positive", ErrScanImportValidation)
	}
	if taskID > 0 {
		var taskCompany sql.NullInt64
		err := s.db.QueryRow(`SELECT company_id FROM tasks WHERE id=$1 AND deleted_at IS NULL`, taskID).Scan(&taskCompany)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, fmt.Errorf("%w: task not found", ErrScanImportValidation)
		}
		if err != nil {
			return 0, 0, err
		}
		approved, err := s.db.TaskCompanyIDs(taskID)
		if err != nil {
			return 0, 0, err
		}
		if len(approved) > 0 {
			if companyID == 0 {
				if len(approved) != 1 {
					return 0, 0, fmt.Errorf("%w: company_id is required when the task covers multiple companies", ErrScanImportValidation)
				}
				companyID = approved[0]
			} else if !ingestContainsInt64(approved, companyID) {
				return 0, 0, fmt.Errorf("%w: task does not belong to the selected company", ErrScanImportValidation)
			}
		} else if taskCompany.Valid {
			if companyID == 0 {
				companyID = taskCompany.Int64
			} else if companyID != taskCompany.Int64 {
				return 0, 0, fmt.Errorf("%w: task does not belong to the selected company", ErrScanImportValidation)
			}
		}
	}
	if companyID > 0 {
		var exists bool
		if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1)`, companyID).Scan(&exists); err != nil {
			return 0, 0, err
		}
		if !exists {
			return 0, 0, fmt.Errorf("%w: company not found", ErrScanImportValidation)
		}
	}
	if companyID == 0 && taskID == 0 {
		return 0, 0, fmt.Errorf("%w: company_id or task_id is required", ErrScanImportValidation)
	}
	return companyID, taskID, nil
}

// ResolveImportTarget validates and normalizes the company/task target of a
// scan import before any write. It is safe to call from HTTP authorization.
func (s *ScanStore) ResolveImportTarget(companyID, taskID int64) (int64, int64, error) {
	return s.resolveScanImportTarget(companyID, taskID)
}

func ingestContainsInt64(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func insertScanImportItem(tx *sql.Tx, importID, assetID, assetRefID int64, ordinal int, kind, key string, data []byte, candidate bool, observedAt time.Time) (bool, error) {
	hash := scanImportItemHash(kind, key, data, ordinal)
	res, err := tx.Exec(`
INSERT INTO scan_import_items(
    import_id, asset_id, asset_ref_id, ordinal, kind, asset_key, record_hash, is_candidate, data, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10)
ON CONFLICT (import_id, record_hash) DO NOTHING`,
		importID,
		nullableInt64(sql.NullInt64{Int64: assetID, Valid: assetID > 0}),
		nullableInt64(sql.NullInt64{Int64: assetRefID, Valid: assetRefID > 0}),
		ordinal, kind, key, hash, candidate, rawJSONOrObject(data), observedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func scanImportItemHash(kind, key string, data []byte, ordinal int) string {
	h := sha256.New()
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(key))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(data)
	_, _ = fmt.Fprintf(h, "\x00%d", ordinal)
	return hex.EncodeToString(h.Sum(nil))
}

func scanImportAssetKey(a ingest.Asset) string {
	if u, _ := ingest.URL(a.URL); u != "" {
		return u
	}
	if domain := strings.ToLower(strings.TrimSpace(a.Domain)); domain != "" {
		return domain
	}
	if ip := strings.TrimSpace(a.IP); ip != "" {
		return ip
	}
	if a.AppName != "" {
		return "app:" + a.AppName
	}
	if a.BundleID != "" {
		return "app:" + a.BundleID
	}
	return ""
}

func assignScanImportCompany(tx *sql.Tx, assetID, companyID int64) error {
	var existing sql.NullInt64
	var source string
	if err := tx.QueryRow(`SELECT company_id, company_source FROM assets WHERE id=$1 FOR UPDATE`, assetID).
		Scan(&existing, &source); err != nil {
		return err
	}
	if source == "explicit" && existing.Valid && existing.Int64 != companyID {
		return errors.New("asset is explicitly assigned to another company")
	}
	_, err := tx.Exec(`UPDATE assets SET company_id=$2, company_source='explicit' WHERE id=$1`, assetID, companyID)
	return err
}

func (s *ScanStore) failScanImport(importID int64, code string) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 128 {
		code = "scan_import_failed"
	}
	_, _ = s.db.Exec(`
UPDATE scan_imports
SET status='failed', error=$2, finished_at=now()
WHERE id=$1`, importID, code)
}

// scanImportFailureCode keeps only stable machine codes in scan_imports.error;
// raw parser, SQL or request content must never be persisted there.
func scanImportFailureCode(err error) string {
	if err == nil {
		return "scan_import_failed"
	}
	var ie *assetplane.IngestError
	if errors.As(err, &ie) && ie.Code != "" && len(ie.Code) <= 80 {
		return "ingest_" + ie.Code
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "scan_import_canceled"
	}
	return "scan_import_write_failed"
}

func (s *ScanStore) scanImportByFile(sha string, companyID, taskID int64, plane string, networkScopeID int64) (*ScanImport, error) {
	return scanImportRow(s.db.QueryRow(scanImportSelect+`
WHERE sha256=$1 AND COALESCE(company_id,0)=$2 AND COALESCE(task_id,0)=$3
  AND asset_plane=$4 AND COALESCE(network_scope_id,0)=$5
  AND source_kind='import'
ORDER BY id DESC LIMIT 1`, sha, companyID, taskID, plane, networkScopeID))
}

const scanImportSelect = `
SELECT id, company_id, task_id, source_kind, format, filename, content_type,
       size_bytes, sha256, status, assets_count, observations_count,
       candidates_count, facts_count, skipped_count, error, created_by,
       created_at, finished_at, asset_plane, network_scope_id, ingest_summary
FROM scan_imports `

func scanImportRow(sc interface{ Scan(...any) error }) (*ScanImport, error) {
	var (
		item              ScanImport
		companyID, taskID sql.NullInt64
		finished          sql.NullTime
		networkScopeID    sql.NullInt64
		ingestSummary     []byte
	)
	if err := sc.Scan(
		&item.ID, &companyID, &taskID, &item.SourceKind, &item.Format,
		&item.Filename, &item.ContentType, &item.SizeBytes, &item.SHA256,
		&item.Status, &item.AssetsCount, &item.ObservationsCount,
		&item.CandidatesCount, &item.FactsCount, &item.SkippedCount,
		&item.Error, &item.CreatedBy, &item.CreatedAt, &finished,
		&item.AssetPlane, &networkScopeID, &ingestSummary,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrScanImportNotFound
		}
		return nil, err
	}
	if companyID.Valid {
		item.CompanyID = &companyID.Int64
	}
	if taskID.Valid {
		item.TaskID = &taskID.Int64
	}
	if finished.Valid {
		item.FinishedAt = &finished.Time
	}
	if networkScopeID.Valid {
		item.NetworkScopeID = &networkScopeID.Int64
	}
	if len(ingestSummary) > 2 {
		var summary ScanImportIngest
		if err := json.Unmarshal(ingestSummary, &summary); err == nil {
			item.Ingest = &summary
		}
	}
	return &item, nil
}

// GetScanImport returns one import record.
func (s *ScanStore) GetScanImport(id int64) (*ScanImport, error) {
	return scanImportRow(s.db.QueryRow(scanImportSelect+`WHERE id=$1`, id))
}

// ListScanImports returns imports newest first. A positive companyID selects
// that company; unassignedOnly selects company_id IS NULL rows explicitly;
// otherwise only real company rows are returned (unassigned is not a company
// and never becomes visible implicitly through an all-companies listing).
func (s *ScanStore) ListScanImports(companyID int64, unassignedOnly bool, limit, offset int) ([]ScanImport, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := " WHERE company_id IS NOT NULL"
	args := []any{limit, offset}
	if companyID > 0 {
		where = " WHERE company_id=$3"
		args = append(args, companyID)
	} else if unassignedOnly {
		where = " WHERE company_id IS NULL"
	}
	rows, err := s.db.Query(scanImportSelect+where+` ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []ScanImport{}
	for rows.Next() {
		item, err := scanImportRow(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var total int
	if companyID > 0 {
		err = s.db.QueryRow(`SELECT count(*) FROM scan_imports WHERE company_id=$1`, companyID).Scan(&total)
	} else if unassignedOnly {
		err = s.db.QueryRow(`SELECT count(*) FROM scan_imports WHERE company_id IS NULL`).Scan(&total)
	} else {
		err = s.db.QueryRow(`SELECT count(*) FROM scan_imports WHERE company_id IS NOT NULL`).Scan(&total)
	}
	return out, total, err
}

// ListScanImportItems returns normalized records for one import.
func (s *ScanStore) ListScanImportItems(importID int64, limit, offset int) ([]ScanImportItem, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.Query(`
SELECT id, import_id, asset_id, asset_ref_id, ordinal, kind, asset_key, record_hash,
       is_candidate, data, created_at
FROM scan_import_items
WHERE import_id=$1
ORDER BY ordinal, id
LIMIT $2 OFFSET $3`, importID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []ScanImportItem{}
	for rows.Next() {
		var item ScanImportItem
		var assetID, assetRefID sql.NullInt64
		if err := rows.Scan(&item.ID, &item.ImportID, &assetID, &assetRefID, &item.Ordinal,
			&item.Kind, &item.AssetKey, &item.RecordHash, &item.IsCandidate,
			&item.Data, &item.CreatedAt); err != nil {
			return nil, 0, err
		}
		if assetID.Valid {
			item.AssetID = &assetID.Int64
		}
		if assetRefID.Valid {
			item.AssetRefID = &assetRefID.Int64
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var total int
	if err := s.db.QueryRow(`SELECT count(*) FROM scan_import_items WHERE import_id=$1`, importID).Scan(&total); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}
