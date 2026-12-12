package db

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

var (
	// ErrScanImportNotFound is returned for an unknown import id.
	ErrScanImportNotFound = errors.New("scan import not found")
	// ErrScanImportParse marks a file that could not be parsed.
	ErrScanImportParse = errors.New("scan import parse failed")
	// ErrScanImportValidation marks an invalid import request.
	ErrScanImportValidation = errors.New("invalid scan import")
)

// ScanImport is one audited external scanner import.
type ScanImport struct {
	ID                int64      `json:"id"`
	CompanyID         *int64     `json:"company_id,omitempty"`
	TaskID            *int64     `json:"task_id,omitempty"`
	SourceKind        string     `json:"source_kind"`
	Format            string     `json:"format"`
	Filename          string     `json:"filename"`
	ContentType       string     `json:"content_type"`
	SizeBytes         int64      `json:"size_bytes"`
	SHA256            string     `json:"sha256"`
	Status            string     `json:"status"`
	AssetsCount       int        `json:"assets_count"`
	ObservationsCount int        `json:"observations_count"`
	CandidatesCount   int        `json:"candidates_count"`
	FactsCount        int        `json:"facts_count"`
	SkippedCount      int        `json:"skipped_count"`
	Error             string     `json:"error"`
	CreatedBy         string     `json:"created_by"`
	CreatedAt         time.Time  `json:"created_at"`
	FinishedAt        *time.Time `json:"finished_at,omitempty"`
}

// ScanImportItem is one normalized observation or scanner hint kept for audit.
// Candidate items never create findings automatically.
type ScanImportItem struct {
	ID          int64           `json:"id"`
	ImportID    int64           `json:"import_id"`
	AssetID     *int64          `json:"asset_id,omitempty"`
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
	CompanyID   int64
	TaskID      int64
	Format      string
	Filename    string
	ContentType string
	Content     []byte
	CreatedBy   string
}

const (
	scanImportStatusProcessing = "processing"
	scanImportStatusCompleted  = "completed"
	scanImportStatusPartial    = "partial"
	scanImportStatusFailed     = "failed"
)

// ImportScanOutput parses and imports one scanner file atomically. Re-importing
// the same bytes for the same company/task returns the original import.
func (s *ScanStore) ImportScanOutput(req ImportScanOutputReq) (*ScanImport, bool, error) {
	format := strings.TrimSpace(req.Format)
	if !ingest.ValidFormat(format) {
		return nil, false, fmt.Errorf("%w: unsupported format %q", ErrScanImportValidation, format)
	}
	if len(req.Content) == 0 {
		return nil, false, fmt.Errorf("%w: file is empty", ErrScanImportValidation)
	}
	companyID, taskID, err := s.resolveScanImportTarget(req.CompanyID, req.TaskID)
	if err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256(req.Content)
	sha := hex.EncodeToString(sum[:])
	if existing, err := s.scanImportByFile(sha, companyID, taskID); err == nil {
		return existing, true, nil
	} else if !errors.Is(err, ErrScanImportNotFound) {
		return nil, false, err
	}

	filename := sanitizeArtifactName(req.Filename)
	var importID int64
	err = s.db.QueryRow(`
INSERT INTO scan_imports(
    company_id, task_id, source_kind, format, filename, content_type,
    size_bytes, sha256, status, created_by
) VALUES (
    NULLIF($1,0), NULLIF($2,0), 'import', $3, $4, $5, $6, $7, $8, $9
)
ON CONFLICT DO NOTHING
RETURNING id`,
		companyID, taskID, format, filename, strings.TrimSpace(req.ContentType),
		len(req.Content), sha, scanImportStatusProcessing, strings.TrimSpace(req.CreatedBy),
	).Scan(&importID)
	if errors.Is(err, sql.ErrNoRows) {
		existing, getErr := s.scanImportByFile(sha, companyID, taskID)
		if getErr != nil {
			return nil, false, getErr
		}
		return existing, true, nil
	}
	if err != nil {
		return nil, false, err
	}

	result, err := ingest.Parse(format, bytes.NewReader(req.Content))
	if err != nil {
		s.failScanImport(importID, fmt.Errorf("%w: %v", ErrScanImportParse, err))
		item, _ := s.GetScanImport(importID)
		return item, false, fmt.Errorf("%w: %v", ErrScanImportParse, err)
	}
	if err := s.applyScanImport(importID, companyID, taskID, format, filename, sha, result); err != nil {
		s.failScanImport(importID, err)
		item, _ := s.GetScanImport(importID)
		return item, false, err
	}
	item, err := s.GetScanImport(importID)
	if err != nil {
		return nil, false, err
	}
	return item, false, nil
}

func (s *ScanStore) resolveScanImportTarget(companyID, taskID int64) (int64, int64, error) {
	if companyID < 0 || taskID < 0 {
		return 0, 0, fmt.Errorf("%w: company_id and task_id must be positive", ErrScanImportValidation)
	}
	if taskID > 0 {
		var taskCompany sql.NullInt64
		err := s.db.QueryRow(`SELECT company_id FROM tasks WHERE id=$1`, taskID).Scan(&taskCompany)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, fmt.Errorf("%w: task not found", ErrScanImportValidation)
		}
		if err != nil {
			return 0, 0, err
		}
		if companyID == 0 && taskCompany.Valid {
			companyID = taskCompany.Int64
		}
		if companyID > 0 && taskCompany.Valid && companyID != taskCompany.Int64 {
			return 0, 0, fmt.Errorf("%w: task does not belong to the selected company", ErrScanImportValidation)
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

func (s *ScanStore) applyScanImport(importID, companyID, taskID int64, format, filename, sha string, result *ingest.Result) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	now := time.Now().UTC()
	as := &AssetStore{
		db:      s.db,
		company: s.db.Companies(),
		tx:      tx,
		source: &AssetProvenanceInput{
			SourceKind: AssetSourceImport,
			SourceRef:  fmt.Sprintf("scan_import:%d", importID),
			Engine:     format,
			Metadata: map[string]any{
				"import_id": importID, "format": format, "filename": filename, "sha256": sha,
			},
		},
	}
	assetIDs := map[int64]bool{}
	observations, candidates, facts := 0, 0, 0
	for i, asset := range result.Assets {
		a := asset
		assetID, err := upsertObservationAsset(as, taskID, &a)
		if err != nil {
			return fmt.Errorf("asset %d: %w", i, err)
		}
		key := scanImportAssetKey(a)
		if assetID == 0 || key == "" {
			continue
		}
		if companyID > 0 {
			if err := assignScanImportCompany(tx, assetID, companyID); err != nil {
				return fmt.Errorf("asset %d company: %w", i, err)
			}
		}
		metadata := map[string]any(nil)
		if a.EdgeEvidence != nil {
			metadata = map[string]any{"edge": a.EdgeEvidence}
		}
		if err := as.UpdateAssetEnrichment(assetID, AssetEnrichment{
			WebServer:            a.WebServer,
			CDNName:              a.CDNName,
			JARM:                 a.JARM,
			Tags:                 a.Tags,
			TLS:                  a.TLS,
			ResponseBodyHash:     a.ResponseBodyHash,
			ScreenshotArtifactID: a.ScreenshotArtifactID,
			Metadata:             metadata,
		}); err != nil {
			return fmt.Errorf("asset %d enrichment: %w", i, err)
		}
		payload := scan.ObservationPayload{
			Asset: &a, WebServer: a.WebServer, CDNName: a.CDNName, JARM: a.JARM,
			Tags: a.Tags, EdgeEvidence: a.EdgeEvidence, TLS: a.TLS, ResponseBodyHash: a.ResponseBodyHash,
			ScreenshotArtifactID: a.ScreenshotArtifactID,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		inserted, err := insertScanImportItem(tx, importID, assetID, i, "asset", key, raw, false, now)
		if err != nil {
			return err
		}
		if inserted {
			observations++
			assetIDs[assetID] = true
		}
	}
	ordinal := len(result.Assets)
	for _, candidate := range result.Candidates {
		raw, err := json.Marshal(candidate)
		if err != nil {
			return err
		}
		inserted, err := insertScanImportItem(tx, importID, 0, ordinal, "candidate",
			candidate.AssetKey, raw, true, now)
		ordinal++
		if err != nil {
			return err
		}
		if inserted {
			candidates++
			observations++
		}
	}
	for _, fact := range result.Facts {
		raw, err := json.Marshal(fact)
		if err != nil {
			return err
		}
		inserted, err := insertScanImportItem(tx, importID, 0, ordinal, "fact", "", raw, false, now)
		ordinal++
		if err != nil {
			return err
		}
		if inserted {
			facts++
			observations++
		}
	}
	status := scanImportStatusCompleted
	if result.Truncated || result.OverCap > 0 {
		status = scanImportStatusPartial
	}
	if _, err := tx.Exec(`
UPDATE scan_imports
SET status=$1, assets_count=$2, observations_count=$3, candidates_count=$4,
    facts_count=$5, skipped_count=$6, error='', finished_at=now()
WHERE id=$7`,
		status, len(assetIDs), observations, candidates, facts, result.Skipped, importID); err != nil {
		return err
	}
	return tx.Commit()
}

func insertScanImportItem(tx *sql.Tx, importID, assetID int64, ordinal int, kind, key string, data []byte, candidate bool, observedAt time.Time) (bool, error) {
	hash := scanImportItemHash(kind, key, data, ordinal)
	res, err := tx.Exec(`
INSERT INTO scan_import_items(
    import_id, asset_id, ordinal, kind, asset_key, record_hash, is_candidate, data, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9)
ON CONFLICT (import_id, record_hash) DO NOTHING`,
		importID, nullableInt64(sql.NullInt64{Int64: assetID, Valid: assetID > 0}), ordinal,
		kind, key, hash, candidate, rawJSONOrObject(data), observedAt)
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

func (s *ScanStore) failScanImport(importID int64, importErr error) {
	message := strings.TrimSpace(importErr.Error())
	if len(message) > 2000 {
		message = message[:2000]
	}
	_, _ = s.db.Exec(`
UPDATE scan_imports
SET status='failed', error=$2, finished_at=now()
WHERE id=$1`, importID, message)
}

func (s *ScanStore) scanImportByFile(sha string, companyID, taskID int64) (*ScanImport, error) {
	return scanImportRow(s.db.QueryRow(scanImportSelect+`
WHERE sha256=$1 AND COALESCE(company_id,0)=$2 AND COALESCE(task_id,0)=$3
  AND source_kind='import'
ORDER BY id DESC LIMIT 1`, sha, companyID, taskID))
}

const scanImportSelect = `
SELECT id, company_id, task_id, source_kind, format, filename, content_type,
       size_bytes, sha256, status, assets_count, observations_count,
       candidates_count, facts_count, skipped_count, error, created_by,
       created_at, finished_at
FROM scan_imports `

func scanImportRow(sc interface{ Scan(...any) error }) (*ScanImport, error) {
	var (
		item              ScanImport
		companyID, taskID sql.NullInt64
		finished          sql.NullTime
	)
	if err := sc.Scan(
		&item.ID, &companyID, &taskID, &item.SourceKind, &item.Format,
		&item.Filename, &item.ContentType, &item.SizeBytes, &item.SHA256,
		&item.Status, &item.AssetsCount, &item.ObservationsCount,
		&item.CandidatesCount, &item.FactsCount, &item.SkippedCount,
		&item.Error, &item.CreatedBy, &item.CreatedAt, &finished,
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
	return &item, nil
}

// GetScanImport returns one import record.
func (s *ScanStore) GetScanImport(id int64) (*ScanImport, error) {
	return scanImportRow(s.db.QueryRow(scanImportSelect+`WHERE id=$1`, id))
}

// ListScanImports returns imports newest first, optionally scoped to a company.
func (s *ScanStore) ListScanImports(companyID int64, limit, offset int) ([]ScanImport, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ""
	args := []any{limit, offset}
	if companyID > 0 {
		where = " WHERE company_id=$3"
		args = append(args, companyID)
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
	} else {
		err = s.db.QueryRow(`SELECT count(*) FROM scan_imports`).Scan(&total)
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
SELECT id, import_id, asset_id, ordinal, kind, asset_key, record_hash,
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
		var assetID sql.NullInt64
		if err := rows.Scan(&item.ID, &item.ImportID, &assetID, &item.Ordinal,
			&item.Kind, &item.AssetKey, &item.RecordHash, &item.IsCandidate,
			&item.Data, &item.CreatedAt); err != nil {
			return nil, 0, err
		}
		if assetID.Valid {
			item.AssetID = &assetID.Int64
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
