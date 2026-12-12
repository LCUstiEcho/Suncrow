package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

var (
	ErrContentSourceInvalid = errors.New("invalid scan content source")
	ErrContentSourceMissing = errors.New("scan content source not found")
)

type ScanContentSource struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	IndexURL      string     `json:"index_url"`
	PublicKey     string     `json:"public_key"`
	AllowHTTP     bool       `json:"allow_http"`
	Enabled       bool       `json:"enabled"`
	EntryCount    int64      `json:"entry_count"`
	ImportedCount int64      `json:"imported_count"`
	FailedCount   int64      `json:"failed_count"`
	LastSyncedAt  *time.Time `json:"last_synced_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	CreatedBy     string     `json:"created_by,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type ScanContentSourceEntry struct {
	ID             int64      `json:"id"`
	SourceID       int64      `json:"source_id"`
	Slug           string     `json:"slug"`
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	Version        string     `json:"version"`
	PackageURL     string     `json:"package_url"`
	PackageSHA256  string     `json:"package_sha256"`
	SizeBytes      int64      `json:"size_bytes"`
	License        string     `json:"license"`
	SourceURL      string     `json:"source_url,omitempty"`
	Description    string     `json:"description,omitempty"`
	Status         string     `json:"status"`
	ContentCreated int        `json:"content_created"`
	ContentSkipped int        `json:"content_skipped"`
	ContentFailed  int        `json:"content_failed"`
	Error          string     `json:"error,omitempty"`
	FetchedAt      time.Time  `json:"fetched_at"`
	ImportedAt     *time.Time `json:"imported_at,omitempty"`
}

type ScanContentSourceSyncSummary struct {
	SourceID int64 `json:"source_id"`
	Entries  int   `json:"entries"`
	Imported int   `json:"imported"`
	Skipped  int   `json:"skipped"`
	Failed   int   `json:"failed"`
	Created  int   `json:"created"`
}

const scanContentSourceColumns = `
id, name, index_url, public_key, allow_http, enabled, last_synced_at,
last_error, created_by, created_at, updated_at`

type scanContentSourceScanner interface {
	Scan(dest ...any) error
}

func scanContentSourceRow(row scanContentSourceScanner) (*ScanContentSource, error) {
	var out ScanContentSource
	var synced sql.NullTime
	if err := row.Scan(&out.ID, &out.Name, &out.IndexURL, &out.PublicKey,
		&out.AllowHTTP, &out.Enabled, &synced, &out.LastError,
		&out.CreatedBy, &out.CreatedAt, &out.UpdatedAt); err != nil {
		return nil, err
	}
	if synced.Valid {
		out.LastSyncedAt = &synced.Time
	}
	return &out, nil
}

func validateScanContentSource(name, indexURL, publicKey string, allowHTTP bool) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return fmt.Errorf("%w: name is required and must be at most 120 bytes", ErrContentSourceInvalid)
	}
	if err := scan.ValidateContentSourceURL(strings.TrimSpace(indexURL), allowHTTP); err != nil {
		return fmt.Errorf("%w: index_url: %v", ErrContentSourceInvalid, err)
	}
	if _, err := scan.DecodeContentSourcePublicKey(publicKey); err != nil {
		return fmt.Errorf("%w: %v", ErrContentSourceInvalid, err)
	}
	return nil
}

func (s *ScanStore) ListScanContentSources() ([]ScanContentSource, error) {
	rows, err := s.db.Query(`
SELECT ` + scanContentSourceColumns + `,
    (SELECT count(*) FROM scan_content_source_entries e WHERE e.source_id=s.id),
    (SELECT count(*) FROM scan_content_source_entries e WHERE e.source_id=s.id AND e.status IN ('imported','skipped')),
    (SELECT count(*) FROM scan_content_source_entries e WHERE e.source_id=s.id AND e.status='failed')
FROM scan_content_sources s
ORDER BY enabled DESC, name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScanContentSource{}
	for rows.Next() {
		var item ScanContentSource
		var synced sql.NullTime
		if err := rows.Scan(&item.ID, &item.Name, &item.IndexURL, &item.PublicKey,
			&item.AllowHTTP, &item.Enabled, &synced, &item.LastError,
			&item.CreatedBy, &item.CreatedAt, &item.UpdatedAt,
			&item.EntryCount, &item.ImportedCount, &item.FailedCount); err != nil {
			return nil, err
		}
		if synced.Valid {
			item.LastSyncedAt = &synced.Time
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *ScanStore) GetScanContentSource(id int64) (*ScanContentSource, error) {
	item, err := scanContentSourceRow(s.db.QueryRow(`
SELECT `+scanContentSourceColumns+` FROM scan_content_sources WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrContentSourceMissing
	}
	if err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`
SELECT count(*),
       count(*) FILTER (WHERE status IN ('imported','skipped')),
       count(*) FILTER (WHERE status='failed')
FROM scan_content_source_entries WHERE source_id=$1`, id).
		Scan(&item.EntryCount, &item.ImportedCount, &item.FailedCount); err != nil {
		return nil, err
	}
	return item, nil
}

func (s *ScanStore) CreateScanContentSource(name, indexURL, publicKey string, allowHTTP, enabled bool, createdBy string) (*ScanContentSource, error) {
	if err := validateScanContentSource(name, indexURL, publicKey, allowHTTP); err != nil {
		return nil, err
	}
	item, err := scanContentSourceRow(s.db.QueryRow(`
INSERT INTO scan_content_sources(name, index_url, public_key, allow_http, enabled, created_by)
VALUES ($1,$2,$3,$4,$5,$6)
RETURNING `+scanContentSourceColumns,
		strings.TrimSpace(name), strings.TrimSpace(indexURL), strings.TrimSpace(publicKey),
		allowHTTP, enabled, strings.TrimSpace(createdBy)))
	if isUniqueViolation(err) {
		return nil, fmt.Errorf("%w: index URL already exists", ErrContentSourceInvalid)
	}
	return item, err
}

func (s *ScanStore) UpdateScanContentSource(id int64, name, indexURL, publicKey string, allowHTTP, enabled bool) (*ScanContentSource, error) {
	if err := validateScanContentSource(name, indexURL, publicKey, allowHTTP); err != nil {
		return nil, err
	}
	item, err := scanContentSourceRow(s.db.QueryRow(`
UPDATE scan_content_sources
SET name=$2, index_url=$3, public_key=$4, allow_http=$5, enabled=$6, updated_at=now()
WHERE id=$1
RETURNING `+scanContentSourceColumns,
		id, strings.TrimSpace(name), strings.TrimSpace(indexURL), strings.TrimSpace(publicKey),
		allowHTTP, enabled))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrContentSourceMissing
	}
	if isUniqueViolation(err) {
		return nil, fmt.Errorf("%w: index URL already exists", ErrContentSourceInvalid)
	}
	if err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`
SELECT count(*),
       count(*) FILTER (WHERE status IN ('imported','skipped')),
       count(*) FILTER (WHERE status='failed')
FROM scan_content_source_entries WHERE source_id=$1`, id).
		Scan(&item.EntryCount, &item.ImportedCount, &item.FailedCount); err != nil {
		return nil, err
	}
	return item, nil
}

func (s *ScanStore) DeleteScanContentSource(id int64) error {
	res, err := s.db.Exec(`DELETE FROM scan_content_sources WHERE id=$1`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrContentSourceMissing
	}
	return nil
}

func (s *ScanStore) RecordScanContentSourceEntry(entry ScanContentSourceEntry) error {
	importedAt := any(nil)
	if entry.Status != "failed" {
		importedAt = time.Now()
	}
	_, err := s.db.Exec(`
INSERT INTO scan_content_source_entries(
    source_id, slug, name, kind, version, package_url, package_sha256,
    size_bytes, license, source_url, description, status,
    content_created, content_skipped, content_failed, error, imported_at
) VALUES (
    $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17
)
ON CONFLICT (source_id, slug, version) DO UPDATE SET
    name=EXCLUDED.name,
    kind=EXCLUDED.kind,
    package_url=EXCLUDED.package_url,
    package_sha256=EXCLUDED.package_sha256,
    size_bytes=EXCLUDED.size_bytes,
    license=EXCLUDED.license,
    source_url=EXCLUDED.source_url,
    description=EXCLUDED.description,
    status=EXCLUDED.status,
    content_created=EXCLUDED.content_created,
    content_skipped=EXCLUDED.content_skipped,
    content_failed=EXCLUDED.content_failed,
    error=EXCLUDED.error,
    fetched_at=now(),
    imported_at=EXCLUDED.imported_at`,
		entry.SourceID, entry.Slug, entry.Name, entry.Kind, entry.Version,
		entry.PackageURL, entry.PackageSHA256, entry.SizeBytes, entry.License,
		entry.SourceURL, entry.Description, entry.Status, entry.ContentCreated,
		entry.ContentSkipped, entry.ContentFailed, entry.Error, importedAt)
	return err
}

func (s *ScanStore) GetScanContentSourceEntry(sourceID int64, slug, version string) (*ScanContentSourceEntry, error) {
	var item ScanContentSourceEntry
	var imported sql.NullTime
	err := s.db.QueryRow(`
SELECT id, source_id, slug, name, kind, version, package_url, package_sha256,
       size_bytes, license, source_url, description, status,
       content_created, content_skipped, content_failed, error, fetched_at, imported_at
FROM scan_content_source_entries
WHERE source_id=$1 AND slug=$2 AND version=$3`, sourceID, slug, version).
		Scan(&item.ID, &item.SourceID, &item.Slug, &item.Name, &item.Kind, &item.Version,
			&item.PackageURL, &item.PackageSHA256, &item.SizeBytes, &item.License,
			&item.SourceURL, &item.Description, &item.Status, &item.ContentCreated,
			&item.ContentSkipped, &item.ContentFailed, &item.Error, &item.FetchedAt, &imported)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if imported.Valid {
		item.ImportedAt = &imported.Time
	}
	return &item, nil
}

func (s *ScanStore) ListScanContentSourceEntries(sourceID int64) ([]ScanContentSourceEntry, error) {
	rows, err := s.db.Query(`
SELECT id, source_id, slug, name, kind, version, package_url, package_sha256,
       size_bytes, license, source_url, description, status,
       content_created, content_skipped, content_failed, error, fetched_at, imported_at
FROM scan_content_source_entries
WHERE source_id=$1
ORDER BY slug, version`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScanContentSourceEntry{}
	for rows.Next() {
		var item ScanContentSourceEntry
		var imported sql.NullTime
		if err := rows.Scan(&item.ID, &item.SourceID, &item.Slug, &item.Name, &item.Kind,
			&item.Version, &item.PackageURL, &item.PackageSHA256, &item.SizeBytes,
			&item.License, &item.SourceURL, &item.Description, &item.Status,
			&item.ContentCreated, &item.ContentSkipped, &item.ContentFailed,
			&item.Error, &item.FetchedAt, &imported); err != nil {
			return nil, err
		}
		if imported.Valid {
			item.ImportedAt = &imported.Time
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *ScanStore) TouchScanContentSourceSync(id int64, lastError string) error {
	_, err := s.db.Exec(`
UPDATE scan_content_sources
SET last_synced_at=now(), last_error=$2, updated_at=now()
WHERE id=$1`, id, strings.TrimSpace(lastError))
	return err
}
