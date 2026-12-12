package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/collector"
)

var (
	ErrCollectionPluginSourceInvalid   = errors.New("invalid collection plugin source")
	ErrCollectionPluginSourceMissing   = errors.New("collection plugin source not found")
	ErrCollectionPluginCatalogMissing  = errors.New("collection plugin catalog entry not found")
	ErrCollectionPluginCatalogConflict = errors.New("collection plugin catalog conflict")
	ErrCollectionPluginRevoked         = errors.New("collection plugin version is revoked")
)

const (
	collectionRegistryMaxBytes                 = 4 << 20
	CollectionPluginDefaultSyncIntervalMinutes = 360
	collectionPluginMinSyncIntervalMin         = 15
	collectionPluginMaxSyncIntervalMin         = 10080
)

type CollectionPluginSource struct {
	ID                  int64      `json:"id"`
	Name                string     `json:"name"`
	IndexURL            string     `json:"index_url"`
	RevocationURL       string     `json:"revocation_url,omitempty"`
	RequireSignature    bool       `json:"require_signature"`
	AutoApprove         bool       `json:"auto_approve"`
	AllowHTTP           bool       `json:"allow_http"`
	Enabled             bool       `json:"enabled"`
	SyncIntervalMinutes int        `json:"sync_interval_minutes"`
	NextSyncAt          *time.Time `json:"next_sync_at,omitempty"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	LastAttemptAt       *time.Time `json:"last_attempt_at,omitempty"`
	LastStatus          string     `json:"last_status,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
	CreatedBy           string     `json:"created_by,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type CollectionPluginCatalogEntry struct {
	ID                int64           `json:"id"`
	SourceID          int64           `json:"source_id"`
	SourceName        string          `json:"source_name,omitempty"`
	Slug              string          `json:"slug"`
	Version           string          `json:"version"`
	Name              string          `json:"name"`
	Description       string          `json:"description,omitempty"`
	License           string          `json:"license,omitempty"`
	Manifest          json.RawMessage `json:"manifest"`
	ManifestSHA256    string          `json:"manifest_sha256"`
	KeyID             string          `json:"key_id,omitempty"`
	Signature         string          `json:"signature,omitempty"`
	Trust             string          `json:"trust"`
	Status            string          `json:"status"`
	ReviewNote        string          `json:"review_note,omitempty"`
	ReviewedBy        string          `json:"reviewed_by,omitempty"`
	ReviewedAt        *time.Time      `json:"reviewed_at,omitempty"`
	InstalledPluginID *int64          `json:"installed_plugin_id,omitempty"`
	FetchedAt         time.Time       `json:"fetched_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

type CollectionPluginSyncSummary struct {
	SourceID   int64 `json:"source_id"`
	Entries    int   `json:"entries"`
	Added      int   `json:"added"`
	Updated    int   `json:"updated"`
	Pending    int   `json:"pending"`
	Approved   int   `json:"approved"`
	Skipped    int   `json:"skipped"`
	EnvelopeOK bool  `json:"envelope_verified"`
}

type CollectionPluginRevocation struct {
	ID             int64     `json:"id"`
	Slug           string    `json:"slug"`
	Version        string    `json:"version,omitempty"`
	ManifestSHA256 string    `json:"manifest_sha256,omitempty"`
	Reason         string    `json:"reason"`
	Severity       string    `json:"severity"`
	SourceID       *int64    `json:"source_id,omitempty"`
	SourceKind     string    `json:"source_kind"`
	KeyID          string    `json:"key_id,omitempty"`
	Signature      string    `json:"signature,omitempty"`
	Active         bool      `json:"active"`
	CreatedBy      string    `json:"created_by,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type CollectionPluginRevocationSyncSummary struct {
	SourceID    int64 `json:"source_id"`
	Revocations int   `json:"revocations"`
	Added       int   `json:"added"`
	Updated     int   `json:"updated"`
	Disabled    int64 `json:"disabled"`
}

type CollectionPluginSourceScheduledSync struct {
	SourceID    int64                                  `json:"source_id"`
	Index       *CollectionPluginSyncSummary           `json:"index,omitempty"`
	Revocations *CollectionPluginRevocationSyncSummary `json:"revocations,omitempty"`
}

const collectionPluginSourceColumns = `
id, name, index_url, revocation_url, require_signature, auto_approve, allow_http,
enabled, sync_interval_minutes, next_sync_at, last_synced_at, last_attempt_at,
last_status, last_error, created_by, created_at, updated_at`

type collectionPluginSourceScanner interface {
	Scan(dest ...any) error
}

func scanCollectionPluginSource(row collectionPluginSourceScanner) (*CollectionPluginSource, error) {
	var source CollectionPluginSource
	var nextSync, synced, attempted sql.NullTime
	if err := row.Scan(
		&source.ID, &source.Name, &source.IndexURL, &source.RevocationURL,
		&source.RequireSignature, &source.AutoApprove, &source.AllowHTTP,
		&source.Enabled, &source.SyncIntervalMinutes, &nextSync, &synced, &attempted,
		&source.LastStatus, &source.LastError, &source.CreatedBy,
		&source.CreatedAt, &source.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if nextSync.Valid {
		source.NextSyncAt = &nextSync.Time
	}
	if synced.Valid {
		source.LastSyncedAt = &synced.Time
	}
	if attempted.Valid {
		source.LastAttemptAt = &attempted.Time
	}
	return &source, nil
}

func (s *ScanStore) ListCollectionPluginSources() ([]CollectionPluginSource, error) {
	rows, err := s.db.Query(`SELECT ` + collectionPluginSourceColumns + `
FROM scan_collection_plugin_sources ORDER BY enabled DESC, name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionPluginSource{}
	for rows.Next() {
		source, err := scanCollectionPluginSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *source)
	}
	return out, rows.Err()
}

func (s *ScanStore) getCollectionPluginSource(id int64) (*CollectionPluginSource, error) {
	source, err := scanCollectionPluginSource(s.db.QueryRow(`
SELECT `+collectionPluginSourceColumns+`
FROM scan_collection_plugin_sources WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionPluginSourceMissing
	}
	if err != nil {
		return nil, err
	}
	return source, nil
}

func (s *ScanStore) CreateCollectionPluginSource(name, indexURL, revocationURL string, requireSignature, autoApprove, allowHTTP, enabled bool, syncIntervalMinutes int, createdBy string) (*CollectionPluginSource, error) {
	name = strings.TrimSpace(name)
	indexURL = strings.TrimSpace(indexURL)
	revocationURL = strings.TrimSpace(revocationURL)
	if name == "" || len(name) > 120 {
		return nil, fmt.Errorf("%w: name is required and must be at most 120 bytes", ErrCollectionPluginSourceInvalid)
	}
	syncIntervalMinutes, err := validateCollectionPluginSyncInterval(syncIntervalMinutes)
	if err != nil {
		return nil, err
	}
	if err := validateCollectionSourceURL(indexURL, allowHTTP); err != nil {
		return nil, err
	}
	if revocationURL != "" {
		if err := validateCollectionSourceURL(revocationURL, allowHTTP); err != nil {
			return nil, fmt.Errorf("revocation URL: %w", err)
		}
	}
	out, err := scanCollectionPluginSource(s.db.QueryRow(`
INSERT INTO scan_collection_plugin_sources(
    name, index_url, revocation_url, require_signature, auto_approve, allow_http,
    enabled, sync_interval_minutes, next_sync_at, created_by
) VALUES (
    $1,$2,$3,$4,$5,$6,$7,$8,
    CASE WHEN $7 AND $8 > 0 THEN now() + make_interval(mins => $8) END,
    $9
)
RETURNING `+collectionPluginSourceColumns,
		name, indexURL, revocationURL, requireSignature, autoApprove, allowHTTP, enabled,
		syncIntervalMinutes, strings.TrimSpace(createdBy)))
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *ScanStore) UpdateCollectionPluginSource(id int64, name, indexURL, revocationURL string, requireSignature, autoApprove, allowHTTP, enabled bool, syncIntervalMinutes int) (*CollectionPluginSource, error) {
	name = strings.TrimSpace(name)
	indexURL = strings.TrimSpace(indexURL)
	revocationURL = strings.TrimSpace(revocationURL)
	if name == "" || len(name) > 120 {
		return nil, fmt.Errorf("%w: name is required and must be at most 120 bytes", ErrCollectionPluginSourceInvalid)
	}
	syncIntervalMinutes, err := validateCollectionPluginSyncInterval(syncIntervalMinutes)
	if err != nil {
		return nil, err
	}
	if err := validateCollectionSourceURL(indexURL, allowHTTP); err != nil {
		return nil, err
	}
	if revocationURL != "" {
		if err := validateCollectionSourceURL(revocationURL, allowHTTP); err != nil {
			return nil, fmt.Errorf("revocation URL: %w", err)
		}
	}
	out, err := scanCollectionPluginSource(s.db.QueryRow(`
UPDATE scan_collection_plugin_sources
SET name=$2, index_url=$3, revocation_url=$4, require_signature=$5,
    auto_approve=$6, allow_http=$7, enabled=$8, sync_interval_minutes=$9,
    next_sync_at=CASE
        WHEN NOT $8 OR $9 = 0 THEN NULL
        WHEN NOT enabled OR sync_interval_minutes IS DISTINCT FROM $9 OR next_sync_at IS NULL
            THEN now() + make_interval(mins => $9)
        ELSE next_sync_at
    END,
    updated_at=now()
WHERE id=$1
RETURNING `+collectionPluginSourceColumns,
		id, name, indexURL, revocationURL, requireSignature, autoApprove, allowHTTP, enabled,
		syncIntervalMinutes))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionPluginSourceMissing
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *ScanStore) DeleteCollectionPluginSource(id int64) error {
	res, err := s.db.Exec(`DELETE FROM scan_collection_plugin_sources WHERE id=$1`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrCollectionPluginSourceMissing
	}
	return nil
}

func validateCollectionSourceURL(raw string, allowHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("%w: a valid URL without userinfo is required", ErrCollectionPluginSourceInvalid)
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return fmt.Errorf("%w: registry URLs must use https unless allow_http is enabled", ErrCollectionPluginSourceInvalid)
	}
	return nil
}

func validateCollectionPluginSyncInterval(minutes int) (int, error) {
	if minutes == 0 {
		return 0, nil
	}
	if minutes < collectionPluginMinSyncIntervalMin || minutes > collectionPluginMaxSyncIntervalMin {
		return 0, fmt.Errorf(
			"%w: sync_interval_minutes must be 0 or between %d and %d",
			ErrCollectionPluginSourceInvalid,
			collectionPluginMinSyncIntervalMin,
			collectionPluginMaxSyncIntervalMin,
		)
	}
	return minutes, nil
}

// ClaimDueCollectionPluginSources advances each due source before its network
// work starts. The row lock prevents two control planes from claiming the same
// schedule slot even during a leader hand-off.
func (s *ScanStore) ClaimDueCollectionPluginSources(now time.Time, limit int) ([]CollectionPluginSource, error) {
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	rows, err := s.db.Query(`
WITH due AS (
    SELECT id FROM scan_collection_plugin_sources
    WHERE enabled AND sync_interval_minutes > 0
      AND next_sync_at IS NOT NULL AND next_sync_at <= $1
    ORDER BY next_sync_at, id
    LIMIT $2
    FOR UPDATE SKIP LOCKED
)
UPDATE scan_collection_plugin_sources p
SET next_sync_at=now() + make_interval(mins => p.sync_interval_minutes),
    last_attempt_at=now(), updated_at=now()
FROM due
WHERE p.id=due.id
RETURNING p.id, p.name, p.index_url, p.revocation_url, p.require_signature,
          p.auto_approve, p.allow_http, p.enabled, p.sync_interval_minutes,
          p.next_sync_at, p.last_synced_at, p.last_attempt_at, p.last_status,
          p.last_error, p.created_by, p.created_at, p.updated_at`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionPluginSource{}
	for rows.Next() {
		source, err := scanCollectionPluginSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *source)
	}
	return out, rows.Err()
}

// SyncScheduledCollectionPluginSource refreshes both the plugin index and its
// revocation document in one scheduled attempt.
func (s *ScanStore) SyncScheduledCollectionPluginSource(ctx context.Context, id int64, actor string) (*CollectionPluginSourceScheduledSync, error) {
	source, err := s.getCollectionPluginSource(id)
	if err != nil {
		return nil, err
	}
	if !source.Enabled {
		return nil, fmt.Errorf("%w: source is disabled", ErrCollectionPluginSourceInvalid)
	}
	out := &CollectionPluginSourceScheduledSync{SourceID: source.ID}
	var syncErr error
	out.Index, err = s.syncCollectionPluginIndex(ctx, source, actor)
	if err != nil {
		syncErr = errors.Join(syncErr, fmt.Errorf("sync index: %w", err))
	}
	if strings.TrimSpace(source.RevocationURL) != "" {
		out.Revocations, err = s.syncCollectionPluginRevocations(ctx, source, actor)
		if err != nil {
			syncErr = errors.Join(syncErr, fmt.Errorf("sync revocations: %w", err))
		}
	}
	if syncErr != nil {
		s.recordCollectionPluginSyncFailure(source.ID, syncErr)
		return out, syncErr
	}
	return out, nil
}

func (s *ScanStore) SyncCollectionPluginSource(ctx context.Context, id int64, actor string) (*CollectionPluginSyncSummary, error) {
	source, err := s.getCollectionPluginSource(id)
	if err != nil {
		return nil, err
	}
	if !source.Enabled {
		return nil, fmt.Errorf("%w: source is disabled", ErrCollectionPluginSourceInvalid)
	}
	summary, err := s.syncCollectionPluginIndex(ctx, source, actor)
	if err != nil {
		s.recordCollectionPluginSyncFailure(source.ID, err)
		return nil, err
	}
	return summary, nil
}

func (s *ScanStore) recordCollectionPluginSyncFailure(id int64, cause error) {
	if cause == nil {
		return
	}
	message := cause.Error()
	if len(message) > 2000 {
		message = message[:2000]
	}
	_, _ = s.db.Exec(`
UPDATE scan_collection_plugin_sources
SET last_error=$2, last_status='failed', last_attempt_at=now(), updated_at=now()
WHERE id=$1`, id, message)
}

type preparedCatalogEntry struct {
	entry  collector.IndexEntry
	digest string
	trust  string
}

func (s *ScanStore) syncCollectionPluginIndex(ctx context.Context, source *CollectionPluginSource, actor string) (*CollectionPluginSyncSummary, error) {
	raw, err := fetchCollectionRegistryDocument(ctx, source.IndexURL, source.AllowHTTP)
	if err != nil {
		return nil, err
	}
	var doc collector.IndexDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%w: decode index: %v", collector.ErrInvalidIndex, err)
	}
	if err := doc.Validate(); err != nil {
		return nil, err
	}
	envelopeVerified := false
	if doc.Signature != "" || source.RequireSignature {
		if doc.Signature == "" || doc.KeyID == "" {
			return nil, fmt.Errorf("%w: index signature and key_id are required", collector.ErrInvalidIndex)
		}
		publicKey, err := s.collectionPluginPublicKey(doc.KeyID)
		if err != nil {
			return nil, err
		}
		if err := doc.Verify(publicKey); err != nil {
			return nil, err
		}
		envelopeVerified = true
	}
	prepared := make([]preparedCatalogEntry, 0, len(doc.Entries))
	for _, entry := range doc.Entries {
		entry.Manifest.Normalize()
		if err := entry.Manifest.Validate(); err != nil {
			return nil, err
		}
		digest, err := entry.Manifest.SHA256()
		if err != nil {
			return nil, err
		}
		trust := "unsigned"
		if entry.Signature != "" {
			if entry.KeyID == "" {
				return nil, fmt.Errorf("%w: entry %s@%s has a signature but no key_id", collector.ErrInvalidIndex, entry.Manifest.Slug, entry.Manifest.Version)
			}
			publicKey, err := s.collectionPluginPublicKey(entry.KeyID)
			if err != nil {
				return nil, err
			}
			if err := collector.Verify(entry.Manifest, entry.Signature, publicKey); err != nil {
				return nil, fmt.Errorf("entry %s@%s: %w", entry.Manifest.Slug, entry.Manifest.Version, err)
			}
			trust = "signed"
		} else if source.RequireSignature {
			return nil, fmt.Errorf("%w: entry %s@%s is not signed", collector.ErrInvalidIndex, entry.Manifest.Slug, entry.Manifest.Version)
		}
		prepared = append(prepared, preparedCatalogEntry{entry: entry, digest: digest, trust: trust})
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	summary := &CollectionPluginSyncSummary{SourceID: source.ID, Entries: len(prepared), EnvelopeOK: envelopeVerified}
	for _, item := range prepared {
		manifestRaw, err := json.Marshal(item.entry.Manifest)
		if err != nil {
			return nil, err
		}
		var existingID int64
		var existingDigest string
		err = tx.QueryRow(`
SELECT id, manifest_sha256 FROM scan_collection_plugin_catalog
WHERE slug=$1 AND version=$2 FOR UPDATE`,
			item.entry.Manifest.Slug, item.entry.Manifest.Version).Scan(&existingID, &existingDigest)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			status := "pending"
			if source.AutoApprove && item.trust == "signed" && envelopeVerified {
				status = "approved"
				summary.Approved++
			} else {
				summary.Pending++
			}
			if _, err := tx.Exec(`
INSERT INTO scan_collection_plugin_catalog(
    source_id, slug, version, name, description, license, manifest, manifest_sha256,
    key_id, signature, trust, status
) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12)`,
				source.ID, item.entry.Manifest.Slug, item.entry.Manifest.Version,
				item.entry.Manifest.Name, item.entry.Manifest.Description, item.entry.Manifest.License,
				manifestRaw, item.digest, strings.TrimSpace(item.entry.KeyID),
				strings.TrimSpace(item.entry.Signature), item.trust, status); err != nil {
				return nil, err
			}
			summary.Added++
		case err != nil:
			return nil, err
		case existingDigest != item.digest:
			return nil, fmt.Errorf("%w: %s@%s already exists with a different manifest digest", ErrCollectionPluginCatalogConflict, item.entry.Manifest.Slug, item.entry.Manifest.Version)
		default:
			if _, err := tx.Exec(`
UPDATE scan_collection_plugin_catalog
SET name=$2, description=$3, license=$4, manifest=$5::jsonb, key_id=$6,
    signature=$7, trust=$8, fetched_at=now(), updated_at=now()
WHERE id=$1`,
				existingID, item.entry.Manifest.Name, item.entry.Manifest.Description,
				item.entry.Manifest.License, manifestRaw, strings.TrimSpace(item.entry.KeyID),
				strings.TrimSpace(item.entry.Signature), item.trust); err != nil {
				return nil, err
			}
			summary.Updated++
		}
	}
	if _, err := tx.Exec(`
UPDATE scan_collection_plugin_sources
SET last_synced_at=now(), last_attempt_at=now(), last_status='success', last_error='',
    next_sync_at=CASE
        WHEN enabled AND sync_interval_minutes > 0
            THEN now() + make_interval(mins => sync_interval_minutes)
        ELSE NULL
    END,
    updated_at=now()
WHERE id=$1`, source.ID); err != nil {
		return nil, err
	}
	if err := recordCollectionPluginAuditTx(ctx, tx, "source_sync", 0, 0, source.ID, "", "", actor, summary); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return summary, nil
}

func (s *ScanStore) ListCollectionPluginCatalog(sourceID int64, status string) ([]CollectionPluginCatalogEntry, error) {
	status = strings.TrimSpace(status)
	args := []any{}
	where := []string{"1=1"}
	if sourceID > 0 {
		args = append(args, sourceID)
		where = append(where, fmt.Sprintf("c.source_id=$%d", len(args)))
	}
	if status != "" {
		switch status {
		case "pending", "approved", "rejected", "installed":
		default:
			return nil, fmt.Errorf("%w: invalid status", ErrCollectionPluginCatalogMissing)
		}
		args = append(args, status)
		where = append(where, fmt.Sprintf("c.status=$%d", len(args)))
	}
	rows, err := s.db.Query(`
SELECT c.id, c.source_id, s.name, c.slug, c.version, c.name, c.description, c.license,
       c.manifest, c.manifest_sha256, c.key_id, c.signature, c.trust, c.status,
       c.review_note, c.reviewed_by, c.reviewed_at, c.installed_plugin_id,
       c.fetched_at, c.updated_at
FROM scan_collection_plugin_catalog c
JOIN scan_collection_plugin_sources s ON s.id=c.source_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY CASE c.status WHEN 'pending' THEN 0 WHEN 'approved' THEN 1 ELSE 2 END,
         c.slug, c.version DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionPluginCatalogEntry{}
	for rows.Next() {
		var entry CollectionPluginCatalogEntry
		var reviewed sql.NullTime
		var installed sql.NullInt64
		if err := rows.Scan(&entry.ID, &entry.SourceID, &entry.SourceName, &entry.Slug,
			&entry.Version, &entry.Name, &entry.Description, &entry.License, &entry.Manifest,
			&entry.ManifestSHA256, &entry.KeyID, &entry.Signature, &entry.Trust, &entry.Status,
			&entry.ReviewNote, &entry.ReviewedBy, &reviewed, &installed,
			&entry.FetchedAt, &entry.UpdatedAt); err != nil {
			return nil, err
		}
		if reviewed.Valid {
			entry.ReviewedAt = &reviewed.Time
		}
		if installed.Valid {
			entry.InstalledPluginID = &installed.Int64
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (s *ScanStore) getCollectionPluginCatalogEntry(id int64) (*CollectionPluginCatalogEntry, error) {
	var entry CollectionPluginCatalogEntry
	var reviewed sql.NullTime
	var installed sql.NullInt64
	err := s.db.QueryRow(`
SELECT c.id, c.source_id, s.name, c.slug, c.version, c.name, c.description, c.license,
       c.manifest, c.manifest_sha256, c.key_id, c.signature, c.trust, c.status,
       c.review_note, c.reviewed_by, c.reviewed_at, c.installed_plugin_id,
       c.fetched_at, c.updated_at
FROM scan_collection_plugin_catalog c
JOIN scan_collection_plugin_sources s ON s.id=c.source_id
WHERE c.id=$1`, id).Scan(&entry.ID, &entry.SourceID, &entry.SourceName, &entry.Slug,
		&entry.Version, &entry.Name, &entry.Description, &entry.License, &entry.Manifest,
		&entry.ManifestSHA256, &entry.KeyID, &entry.Signature, &entry.Trust, &entry.Status,
		&entry.ReviewNote, &entry.ReviewedBy, &reviewed, &installed,
		&entry.FetchedAt, &entry.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionPluginCatalogMissing
	}
	if err != nil {
		return nil, err
	}
	if reviewed.Valid {
		entry.ReviewedAt = &reviewed.Time
	}
	if installed.Valid {
		entry.InstalledPluginID = &installed.Int64
	}
	return &entry, nil
}

func (s *ScanStore) ReviewCollectionPluginCatalogEntry(ctx context.Context, id int64, approve bool, note, actor string) (*CollectionPluginCatalogEntry, error) {
	entry, err := s.getCollectionPluginCatalogEntry(id)
	if err != nil {
		return nil, err
	}
	if entry.Status == "installed" {
		return nil, fmt.Errorf("%w: installed plugins must be revoked instead of re-reviewed", ErrCollectionPluginCatalogConflict)
	}
	status := "rejected"
	action := "catalog_reject"
	if approve {
		status = "approved"
		action = "catalog_approve"
	}
	if _, err := s.db.Exec(`
UPDATE scan_collection_plugin_catalog
SET status=$2, review_note=$3, reviewed_by=$4, reviewed_at=now(), updated_at=now()
WHERE id=$1`, id, status, strings.TrimSpace(note), strings.TrimSpace(actor)); err != nil {
		return nil, err
	}
	if err := s.recordCollectionPluginAudit(ctx, action, 0, id, entry.SourceID, entry.Slug, entry.Version, actor, map[string]any{"note": note}); err != nil {
		return nil, err
	}
	return s.getCollectionPluginCatalogEntry(id)
}

func (s *ScanStore) InstallCollectionPluginCatalogEntry(ctx context.Context, id int64, enable bool, actor string) (*CollectionPlugin, error) {
	entry, err := s.getCollectionPluginCatalogEntry(id)
	if err != nil {
		return nil, err
	}
	if entry.Status != "approved" && entry.Status != "installed" {
		return nil, fmt.Errorf("%w: catalog entry must be approved before installation", ErrCollectionPluginCatalogConflict)
	}
	var manifest collector.Manifest
	if err := json.Unmarshal(entry.Manifest, &manifest); err != nil {
		return nil, fmt.Errorf("%w: stored manifest is invalid", collector.ErrInvalidManifest)
	}
	manifest.Normalize()
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	digest, err := manifest.SHA256()
	if err != nil {
		return nil, err
	}
	if digest != entry.ManifestSHA256 {
		return nil, fmt.Errorf("%w: catalog manifest digest does not match", ErrCollectionPluginCatalogConflict)
	}
	if entry.Trust == "signed" {
		publicKey, err := s.collectionPluginPublicKey(entry.KeyID)
		if err != nil {
			return nil, err
		}
		if err := collector.Verify(manifest, entry.Signature, publicKey); err != nil {
			return nil, err
		}
	}
	if revoked, err := s.CollectionPluginRevoked(ctx, entry.Slug, entry.Version, entry.ManifestSHA256); err != nil {
		return nil, err
	} else if revoked {
		return nil, ErrCollectionPluginRevoked
	}
	sourceID := entry.SourceID
	plugin, err := s.importCollectionPlugin(ctx, manifest, entry.Signature, entry.KeyID,
		entry.Trust == "unsigned", "registry", &sourceID, &entry.ID, actor, false)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`
UPDATE scan_collection_plugin_catalog
SET status='installed', installed_plugin_id=$2, updated_at=now()
WHERE id=$1`, id, plugin.ID); err != nil {
		return nil, err
	}
	if enable {
		plugin, err = s.SetCollectionPluginEnabledBy(plugin.ID, true, actor)
		if err != nil {
			return nil, err
		}
	}
	if err := s.recordCollectionPluginAudit(ctx, "catalog_install", plugin.ID, id, entry.SourceID,
		entry.Slug, entry.Version, actor, map[string]any{"enabled": enable}); err != nil {
		return nil, err
	}
	return plugin, nil
}

func (s *ScanStore) SyncCollectionPluginRevocations(ctx context.Context, sourceID int64, actor string) (*CollectionPluginRevocationSyncSummary, error) {
	source, err := s.getCollectionPluginSource(sourceID)
	if err != nil {
		return nil, err
	}
	if !source.Enabled {
		return nil, fmt.Errorf("%w: source is disabled", ErrCollectionPluginSourceInvalid)
	}
	summary, err := s.syncCollectionPluginRevocations(ctx, source, actor)
	if err != nil {
		s.recordCollectionPluginSyncFailure(source.ID, err)
		return nil, err
	}
	return summary, nil
}

func (s *ScanStore) syncCollectionPluginRevocations(ctx context.Context, source *CollectionPluginSource, actor string) (*CollectionPluginRevocationSyncSummary, error) {
	if strings.TrimSpace(source.RevocationURL) == "" {
		return &CollectionPluginRevocationSyncSummary{SourceID: source.ID}, nil
	}
	raw, err := fetchCollectionRegistryDocument(ctx, source.RevocationURL, source.AllowHTTP)
	if err != nil {
		return nil, err
	}
	var doc collector.RevocationDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%w: decode revocations: %v", collector.ErrInvalidRevocation, err)
	}
	if err := doc.Validate(); err != nil {
		return nil, err
	}
	if doc.Signature != "" || source.RequireSignature {
		if doc.Signature == "" || doc.KeyID == "" {
			return nil, fmt.Errorf("%w: revocation signature and key_id are required", collector.ErrInvalidRevocation)
		}
		publicKey, err := s.collectionPluginPublicKey(doc.KeyID)
		if err != nil {
			return nil, err
		}
		if err := doc.Verify(publicKey); err != nil {
			return nil, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	summary := &CollectionPluginRevocationSyncSummary{SourceID: source.ID, Revocations: len(doc.Revocations)}
	for _, revocation := range doc.Revocations {
		var existed bool
		if err := tx.QueryRow(`
SELECT EXISTS(
    SELECT 1 FROM scan_collection_plugin_revocations
    WHERE slug=$1 AND version=$2 AND manifest_sha256=$3
)`, revocation.Slug, revocation.Version, revocation.ManifestSHA256).Scan(&existed); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`
INSERT INTO scan_collection_plugin_revocations(
    slug, version, manifest_sha256, reason, severity, source_id, source_kind,
    key_id, signature, active
) VALUES ($1,$2,$3,$4,$5,$6,'registry',$7,$8,true)
ON CONFLICT (slug, version, manifest_sha256) DO UPDATE
SET reason=EXCLUDED.reason, severity=EXCLUDED.severity, source_id=EXCLUDED.source_id,
    key_id=EXCLUDED.key_id, signature=EXCLUDED.signature, active=true`,
			revocation.Slug, revocation.Version, revocation.ManifestSHA256, revocation.Reason,
			revocation.Severity, source.ID, doc.KeyID, doc.Signature); err != nil {
			return nil, err
		}
		if existed {
			summary.Updated++
		} else {
			summary.Added++
		}
	}
	disabled, err := disableRevokedCollectionPluginsTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	summary.Disabled = disabled
	if _, err := tx.Exec(`
UPDATE scan_collection_plugin_sources
SET last_error='', last_status='success', last_attempt_at=now(), updated_at=now()
WHERE id=$1`, source.ID); err != nil {
		return nil, err
	}
	if err := recordCollectionPluginAuditTx(ctx, tx, "revocation_sync", 0, 0, source.ID, "", "", actor, summary); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return summary, nil
}

func (s *ScanStore) ListCollectionPluginRevocations(limit int) ([]CollectionPluginRevocation, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`
SELECT id, slug, version, manifest_sha256, reason, severity, source_id, source_kind,
       key_id, signature, active, created_by, created_at
FROM scan_collection_plugin_revocations
ORDER BY active DESC, created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionPluginRevocation{}
	for rows.Next() {
		var item CollectionPluginRevocation
		var sourceID sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Slug, &item.Version, &item.ManifestSHA256,
			&item.Reason, &item.Severity, &sourceID, &item.SourceKind, &item.KeyID,
			&item.Signature, &item.Active, &item.CreatedBy, &item.CreatedAt); err != nil {
			return nil, err
		}
		if sourceID.Valid {
			item.SourceID = &sourceID.Int64
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *ScanStore) RevokeCollectionPlugin(ctx context.Context, slug, version, manifestSHA256, reason, severity, actor string) (*CollectionPluginRevocation, int64, error) {
	doc := collector.RevocationDocument{
		Schema: collector.RevocationSchema,
		Revocations: []collector.Revocation{{
			Slug: slug, Version: version, ManifestSHA256: manifestSHA256,
			Reason: reason, Severity: severity,
		}},
	}
	if err := doc.Validate(); err != nil {
		return nil, 0, err
	}
	r := doc.Revocations[0]
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	var out CollectionPluginRevocation
	var sourceID sql.NullInt64
	if err := tx.QueryRow(`
INSERT INTO scan_collection_plugin_revocations(
    slug, version, manifest_sha256, reason, severity, source_kind, created_by
) VALUES ($1,$2,$3,$4,$5,'local',$6)
ON CONFLICT (slug, version, manifest_sha256) DO UPDATE
SET reason=EXCLUDED.reason, severity=EXCLUDED.severity, active=true,
    created_by=EXCLUDED.created_by, created_at=now()
RETURNING id, slug, version, manifest_sha256, reason, severity, source_id, source_kind,
          key_id, signature, active, created_by, created_at`,
		r.Slug, r.Version, r.ManifestSHA256, r.Reason, r.Severity, strings.TrimSpace(actor)).
		Scan(&out.ID, &out.Slug, &out.Version, &out.ManifestSHA256, &out.Reason, &out.Severity,
			&sourceID, &out.SourceKind, &out.KeyID, &out.Signature, &out.Active, &out.CreatedBy, &out.CreatedAt); err != nil {
		return nil, 0, err
	}
	if sourceID.Valid {
		out.SourceID = &sourceID.Int64
	}
	disabled, err := disableRevokedCollectionPluginsTx(ctx, tx)
	if err != nil {
		return nil, 0, err
	}
	if err := recordCollectionPluginAuditTx(ctx, tx, "revoke", 0, 0, 0, r.Slug, r.Version, actor,
		map[string]any{"reason": r.Reason, "severity": r.Severity, "disabled": disabled}); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	return &out, disabled, nil
}

func (s *ScanStore) CollectionPluginRevoked(ctx context.Context, slug, version, manifestSHA256 string) (bool, error) {
	return collectionPluginRevokedQuery(ctx, s.db, slug, version, manifestSHA256)
}

func collectionPluginRevokedTx(ctx context.Context, tx *sql.Tx, slug, version, manifestSHA256 string) (bool, error) {
	return collectionPluginRevokedQuery(ctx, tx, slug, version, manifestSHA256)
}

func collectionPluginRevokedQuery(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, slug, version, manifestSHA256 string) (bool, error) {
	var revoked bool
	err := q.QueryRowContext(ctx, `
SELECT EXISTS(
    SELECT 1 FROM scan_collection_plugin_revocations
    WHERE active AND slug=$1
      AND (version='' OR version=$2)
      AND (manifest_sha256='' OR manifest_sha256=$3)
)`, slug, version, manifestSHA256).Scan(&revoked)
	return revoked, err
}

func disableRevokedCollectionPluginsTx(ctx context.Context, tx *sql.Tx) (int64, error) {
	res, err := tx.ExecContext(ctx, `
WITH matches AS (
    SELECT DISTINCT ON (p.id) p.id, r.reason
    FROM scan_collection_plugins p
    JOIN scan_collection_plugin_revocations r
      ON r.active AND r.slug=p.slug
     AND (r.version='' OR r.version=p.version)
     AND (r.manifest_sha256='' OR r.manifest_sha256=p.manifest_sha256)
    ORDER BY p.id,
             CASE r.severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 ELSE 1 END DESC,
             r.created_at DESC
)
UPDATE scan_collection_plugins p
SET enabled=false,
    revoked_at=COALESCE(p.revoked_at, now()),
    revoked_reason=m.reason,
    updated_at=now()
FROM matches m
WHERE p.id=m.id AND (p.enabled OR p.revoked_reason<>m.reason)`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *ScanStore) collectionPluginPublicKey(keyID string) (string, error) {
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return "", ErrCollectionPluginKey
	}
	var publicKey string
	err := s.db.QueryRow(`SELECT public_key FROM scan_collection_plugin_keys WHERE key_id=$1`, keyID).Scan(&publicKey)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrCollectionPluginKey
	}
	return publicKey, err
}

func (s *ScanStore) recordCollectionPluginAudit(ctx context.Context, action string, pluginID, catalogID, sourceID int64, slug, version, actor string, detail any) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := recordCollectionPluginAuditTx(ctx, tx, action, pluginID, catalogID, sourceID, slug, version, actor, detail); err != nil {
		return err
	}
	return tx.Commit()
}

func recordCollectionPluginAuditTx(ctx context.Context, tx *sql.Tx, action string, pluginID, catalogID, sourceID int64, slug, version, actor string, detail any) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, `
INSERT INTO scan_collection_plugin_audit(action, plugin_id, catalog_id, source_id, slug, version, actor, detail)
VALUES ($1,NULLIF($2,0),NULLIF($3,0),NULLIF($4,0),$5,$6,$7,$8::jsonb)`,
		action, pluginID, catalogID, sourceID, slug, version, strings.TrimSpace(actor), raw)
	return err
}

func fetchCollectionRegistryDocument(ctx context.Context, rawURL string, allowHTTP bool) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid URL", ErrCollectionPluginSourceInvalid)
	}
	if err := validateCollectionSourceURL(u.String(), allowHTTP); err != nil {
		return nil, err
	}
	client := newCollectionRegistryHTTPClient(allowHTTP)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Suncrow collector registry/1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("registry returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, collectionRegistryMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > collectionRegistryMaxBytes {
		return nil, fmt.Errorf("registry document exceeds %d bytes", collectionRegistryMaxBytes)
	}
	return body, nil
}

func newCollectionRegistryHTTPClient(allowHTTP bool) *http.Client {
	allowLocal := strings.EqualFold(strings.TrimSpace(os.Getenv("SUNCROW_COLLECTOR_REGISTRY_ALLOW_LOCAL")), "1")
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, candidate := range ips {
				if !collectionRegistryIPAllowed(candidate.IP, allowLocal) {
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, fmt.Errorf("registry host %q does not resolve to an allowed address", host)
		},
	}
	return &http.Client{
		Timeout:   45 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("registry stopped after 3 redirects")
			}
			return validateCollectionSourceURL(req.URL.String(), allowHTTP)
		},
	}
}

func collectionRegistryIPAllowed(ip net.IP, allowLocal bool) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip.Equal(net.ParseIP("100.100.100.200")) || ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return false
	}
	if ip.IsLoopback() {
		return allowLocal
	}
	return true
}
