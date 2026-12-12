package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/collector"
)

var (
	ErrCollectionPluginInvalid = errors.New("invalid collection plugin")
	ErrCollectionPluginMissing = errors.New("collection plugin not found")
	ErrCollectionPluginKey     = errors.New("collection plugin signing key not found")
)

type CollectionPluginKey struct {
	KeyID     string    `json:"key_id"`
	Label     string    `json:"label"`
	PublicKey string    `json:"public_key"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type CollectionPlugin struct {
	ID             int64           `json:"id"`
	Slug           string          `json:"slug"`
	Version        string          `json:"version"`
	Name           string          `json:"name"`
	Kind           string          `json:"kind"`
	Description    string          `json:"description,omitempty"`
	License        string          `json:"license,omitempty"`
	SourceURL      string          `json:"source_url,omitempty"`
	Manifest       json.RawMessage `json:"manifest"`
	ManifestSHA256 string          `json:"manifest_sha256"`
	KeyID          string          `json:"key_id,omitempty"`
	Signature      string          `json:"signature,omitempty"`
	Trust          string          `json:"trust"`
	Enabled        bool            `json:"enabled"`
	Origin         string          `json:"origin,omitempty"`
	SourceID       *int64          `json:"source_id,omitempty"`
	CatalogID      *int64          `json:"catalog_id,omitempty"`
	RevokedAt      *time.Time      `json:"revoked_at,omitempty"`
	RevokedReason  string          `json:"revoked_reason,omitempty"`
	CreatedBy      string          `json:"created_by,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

type CollectionPluginRunResult struct {
	Plugin   CollectionPlugin `json:"plugin"`
	RunID    int64            `json:"run_id,omitempty"`
	DryRun   bool             `json:"dry_run"`
	Targets  int              `json:"targets"`
	Imported int              `json:"imported"`
	Skipped  int              `json:"skipped"`
	Rows     []collector.Row  `json:"rows,omitempty"`
	AssetIDs []int64          `json:"asset_ids,omitempty"`
	Errors   []string         `json:"errors,omitempty"`
}

type CollectionPluginRun struct {
	ID         int64           `json:"id"`
	PluginID   int64           `json:"plugin_id"`
	CompanyID  *int64          `json:"company_id,omitempty"`
	Status     string          `json:"status"`
	Targets    int             `json:"targets"`
	Imported   int             `json:"imported"`
	Skipped    int             `json:"skipped"`
	Error      string          `json:"error,omitempty"`
	Stats      json.RawMessage `json:"stats"`
	CreatedBy  string          `json:"created_by,omitempty"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
}

func (s *ScanStore) RegisterCollectionPluginKey(keyID, label, publicKey, createdBy string) (*CollectionPluginKey, error) {
	keyID = strings.TrimSpace(keyID)
	publicKey = strings.TrimSpace(publicKey)
	if keyID == "" || len(keyID) > 64 || publicKey == "" || len(publicKey) > 512 {
		return nil, fmt.Errorf("%w: key_id and public_key are required", ErrCollectionPluginInvalid)
	}
	var out CollectionPluginKey
	if err := s.db.QueryRow(`
INSERT INTO scan_collection_plugin_keys(key_id, label, public_key, created_by)
VALUES ($1,$2,$3,$4)
ON CONFLICT (key_id) DO UPDATE
SET label=EXCLUDED.label, public_key=EXCLUDED.public_key
RETURNING key_id, label, public_key, created_by, created_at`,
		keyID, strings.TrimSpace(label), publicKey, strings.TrimSpace(createdBy)).
		Scan(&out.KeyID, &out.Label, &out.PublicKey, &out.CreatedBy, &out.CreatedAt); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *ScanStore) ListCollectionPluginKeys() ([]CollectionPluginKey, error) {
	rows, err := s.db.Query(`
SELECT key_id, label, public_key, created_by, created_at
FROM scan_collection_plugin_keys ORDER BY key_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionPluginKey{}
	for rows.Next() {
		var key CollectionPluginKey
		if err := rows.Scan(&key.KeyID, &key.Label, &key.PublicKey, &key.CreatedBy, &key.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

func (s *ScanStore) ImportCollectionPlugin(manifest collector.Manifest, signature, keyID string, acknowledgeUnsigned bool, createdBy string) (*CollectionPlugin, error) {
	return s.importCollectionPlugin(context.Background(), manifest, signature, keyID,
		acknowledgeUnsigned, "manual", nil, nil, createdBy, true)
}

func (s *ScanStore) importCollectionPlugin(ctx context.Context, manifest collector.Manifest, signature, keyID string, acknowledgeUnsigned bool, origin string, sourceID, catalogID *int64, createdBy string, autoEnable bool) (*CollectionPlugin, error) {
	manifest.Normalize()
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	digest, err := manifest.SHA256()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	signature = strings.TrimSpace(signature)
	keyID = strings.TrimSpace(keyID)
	trust := "unsigned"
	enabled := false
	if signature != "" {
		if keyID == "" {
			return nil, fmt.Errorf("%w: key_id is required when a signature is supplied", ErrCollectionPluginInvalid)
		}
		var publicKey string
		err := s.db.QueryRow(`SELECT public_key FROM scan_collection_plugin_keys WHERE key_id=$1`, keyID).Scan(&publicKey)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrCollectionPluginKey
		}
		if err != nil {
			return nil, err
		}
		if err := collector.Verify(manifest, signature, publicKey); err != nil {
			return nil, err
		}
		trust = "signed"
		enabled = autoEnable
	} else if !acknowledgeUnsigned {
		return nil, fmt.Errorf("%w: unsigned plugins must be explicitly acknowledged", ErrCollectionPluginInvalid)
	}
	revoked, err := s.CollectionPluginRevoked(ctx, manifest.Slug, manifest.Version, digest)
	if err != nil {
		return nil, err
	}
	if revoked {
		return nil, ErrCollectionPluginRevoked
	}
	if origin == "" {
		origin = "manual"
	}
	var out CollectionPlugin
	var outSourceID, outCatalogID sql.NullInt64
	var revokedAt sql.NullTime
	err = s.db.QueryRow(`
INSERT INTO scan_collection_plugins(
    slug, version, name, kind, description, license, source_url, manifest,
    manifest_sha256, key_id, signature, trust, enabled, origin, source_id, catalog_id, created_by
) VALUES ($1,$2,$3,'http_json',$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12,$13,$14,$15,$16)
ON CONFLICT (slug, version) DO UPDATE
SET name=EXCLUDED.name, description=EXCLUDED.description, license=EXCLUDED.license,
    source_url=EXCLUDED.source_url, manifest=EXCLUDED.manifest,
    manifest_sha256=EXCLUDED.manifest_sha256, key_id=EXCLUDED.key_id,
    signature=EXCLUDED.signature, trust=EXCLUDED.trust,
    enabled=scan_collection_plugins.enabled OR EXCLUDED.enabled,
    origin=EXCLUDED.origin,
    source_id=COALESCE(EXCLUDED.source_id, scan_collection_plugins.source_id),
    catalog_id=COALESCE(EXCLUDED.catalog_id, scan_collection_plugins.catalog_id),
    updated_at=now()
RETURNING id, slug, version, name, kind, description, license, source_url,
          manifest, manifest_sha256, key_id, signature, trust, enabled,
          origin, source_id, catalog_id, revoked_at, revoked_reason,
          created_by, created_at, updated_at`,
		manifest.Slug, manifest.Version, manifest.Name, manifest.Description,
		manifest.License, manifest.SourceURL, raw, digest, keyID, signature,
		trust, enabled, origin, sourceID, catalogID, strings.TrimSpace(createdBy)).
		Scan(&out.ID, &out.Slug, &out.Version, &out.Name, &out.Kind, &out.Description,
			&out.License, &out.SourceURL, &out.Manifest, &out.ManifestSHA256,
			&out.KeyID, &out.Signature, &out.Trust, &out.Enabled,
			&out.Origin, &outSourceID, &outCatalogID, &revokedAt, &out.RevokedReason,
			&out.CreatedBy, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if outSourceID.Valid {
		out.SourceID = &outSourceID.Int64
	}
	if outCatalogID.Valid {
		out.CatalogID = &outCatalogID.Int64
	}
	if revokedAt.Valid {
		out.RevokedAt = &revokedAt.Time
	}
	return &out, nil
}

func (s *ScanStore) ListCollectionPlugins() ([]CollectionPlugin, error) {
	rows, err := s.db.Query(`
SELECT id, slug, version, name, kind, description, license, source_url,
       manifest, manifest_sha256, key_id, signature, trust, enabled,
       origin, source_id, catalog_id, revoked_at, revoked_reason,
       created_by, created_at, updated_at
FROM scan_collection_plugins ORDER BY enabled DESC, slug, version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionPlugin{}
	for rows.Next() {
		var p CollectionPlugin
		var sourceID, catalogID sql.NullInt64
		var revokedAt sql.NullTime
		if err := rows.Scan(&p.ID, &p.Slug, &p.Version, &p.Name, &p.Kind,
			&p.Description, &p.License, &p.SourceURL, &p.Manifest, &p.ManifestSHA256,
			&p.KeyID, &p.Signature, &p.Trust, &p.Enabled, &p.Origin,
			&sourceID, &catalogID, &revokedAt, &p.RevokedReason,
			&p.CreatedBy, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		if sourceID.Valid {
			p.SourceID = &sourceID.Int64
		}
		if catalogID.Valid {
			p.CatalogID = &catalogID.Int64
		}
		if revokedAt.Valid {
			p.RevokedAt = &revokedAt.Time
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *ScanStore) ListCollectionPluginRuns(pluginID int64, limit int) ([]CollectionPluginRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(`
SELECT id, plugin_id, company_id, status, targets, imported, skipped, error,
       stats, created_by, started_at, finished_at
FROM scan_collection_plugin_runs
WHERE plugin_id=$1
ORDER BY started_at DESC LIMIT $2`, pluginID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CollectionPluginRun{}
	for rows.Next() {
		var run CollectionPluginRun
		var companyID sql.NullInt64
		var finished sql.NullTime
		if err := rows.Scan(&run.ID, &run.PluginID, &companyID, &run.Status,
			&run.Targets, &run.Imported, &run.Skipped, &run.Error, &run.Stats,
			&run.CreatedBy, &run.StartedAt, &finished); err != nil {
			return nil, err
		}
		if companyID.Valid {
			run.CompanyID = &companyID.Int64
		}
		if finished.Valid {
			run.FinishedAt = &finished.Time
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

func (s *ScanStore) getCollectionPlugin(id int64) (*CollectionPlugin, error) {
	var p CollectionPlugin
	var sourceID, catalogID sql.NullInt64
	var revokedAt sql.NullTime
	err := s.db.QueryRow(`
SELECT id, slug, version, name, kind, description, license, source_url,
       manifest, manifest_sha256, key_id, signature, trust, enabled,
       origin, source_id, catalog_id, revoked_at, revoked_reason,
       created_by, created_at, updated_at
FROM scan_collection_plugins WHERE id=$1`, id).
		Scan(&p.ID, &p.Slug, &p.Version, &p.Name, &p.Kind, &p.Description,
			&p.License, &p.SourceURL, &p.Manifest, &p.ManifestSHA256,
			&p.KeyID, &p.Signature, &p.Trust, &p.Enabled, &p.Origin,
			&sourceID, &catalogID, &revokedAt, &p.RevokedReason,
			&p.CreatedBy, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionPluginMissing
	}
	if err != nil {
		return nil, err
	}
	if sourceID.Valid {
		p.SourceID = &sourceID.Int64
	}
	if catalogID.Valid {
		p.CatalogID = &catalogID.Int64
	}
	if revokedAt.Valid {
		p.RevokedAt = &revokedAt.Time
	}
	return &p, nil
}

func (s *ScanStore) SetCollectionPluginEnabled(id int64, enabled bool) (*CollectionPlugin, error) {
	return s.SetCollectionPluginEnabledBy(id, enabled, "")
}

// SetCollectionPluginEnabledBy switches the active version of one collector
// slug. Enabling a version disables every other enabled version of the same
// slug, which makes rollback a single explicit enable operation.
func (s *ScanStore) SetCollectionPluginEnabledBy(id int64, enabled bool, actor string) (*CollectionPlugin, error) {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var slug, version, manifestSHA256 string
	var revokedAt sql.NullTime
	var revokedReason string
	err = tx.QueryRowContext(ctx, `
SELECT slug, version, manifest_sha256, revoked_at, revoked_reason
FROM scan_collection_plugins WHERE id=$1 FOR UPDATE`, id).
		Scan(&slug, &version, &manifestSHA256, &revokedAt, &revokedReason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionPluginMissing
	}
	if err != nil {
		return nil, err
	}
	revoked, err := collectionPluginRevokedTx(ctx, tx, slug, version, manifestSHA256)
	if err != nil {
		return nil, err
	}
	if revoked || revokedAt.Valid || strings.TrimSpace(revokedReason) != "" {
		return nil, ErrCollectionPluginRevoked
	}
	if enabled {
		if _, err := tx.ExecContext(ctx, `
UPDATE scan_collection_plugins
SET enabled=false, updated_at=now()
WHERE slug=$1 AND id<>$2 AND enabled`, slug, id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE scan_collection_plugins SET enabled=$2, updated_at=now() WHERE id=$1`, id, enabled); err != nil {
		return nil, err
	}
	if err := recordCollectionPluginAuditTx(ctx, tx, "enable", id, 0, 0, slug, version, actor,
		map[string]any{"enabled": enabled}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getCollectionPlugin(id)
}

// RunCollectionPlugin executes one enabled plugin for explicit targets. Dry
// runs validate/fetch without writing assets and may be used on disabled
// plugins so an operator can inspect the result before enabling it.
func (s *ScanStore) RunCollectionPlugin(ctx context.Context, pluginID, companyID int64, targets []string, dryRun bool, createdBy string) (*CollectionPluginRunResult, error) {
	plugin, err := s.getCollectionPlugin(pluginID)
	if err != nil {
		return nil, err
	}
	revoked, err := s.CollectionPluginRevoked(ctx, plugin.Slug, plugin.Version, plugin.ManifestSHA256)
	if err != nil {
		return nil, err
	}
	if revoked || plugin.RevokedAt != nil || strings.TrimSpace(plugin.RevokedReason) != "" {
		return nil, fmt.Errorf("%w: %s@%s", ErrCollectionPluginRevoked, plugin.Slug, plugin.Version)
	}
	if !dryRun && !plugin.Enabled {
		return nil, fmt.Errorf("%w: plugin is disabled", ErrCollectionPluginInvalid)
	}
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company_id is required", ErrCollectionPluginInvalid)
	}
	var exists bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1)`, companyID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("company not found")
	}
	var manifest collector.Manifest
	if err := json.Unmarshal(plugin.Manifest, &manifest); err != nil {
		return nil, fmt.Errorf("%w: stored manifest is invalid: %v", ErrCollectionPluginInvalid, err)
	}
	manifest.Normalize()
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	if err := s.verifyStoredCollectionPlugin(plugin, manifest); err != nil {
		return nil, err
	}
	var pluginCredentials map[string]string
	if len(manifest.Action.CredentialHeaders) > 0 {
		pluginCredentials, err = s.revealCollectionPluginCredentials(pluginID)
		if errors.Is(err, ErrCollectionPluginCredentialsMissing) {
			return nil, fmt.Errorf("%w: configure credentials before running this plugin", ErrCollectionPluginCredentialsMissing)
		}
		if err != nil {
			return nil, err
		}
		for _, credential := range manifest.Action.CredentialHeaders {
			if strings.TrimSpace(pluginCredentials[credential.Secret]) == "" {
				return nil, fmt.Errorf("%w: credential field %q is missing", ErrCollectionPluginCredentialsMissing, credential.Secret)
			}
		}
	}
	cleaned := make([]string, 0, len(targets))
	seen := map[string]bool{}
	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		cleaned = append(cleaned, target)
		if len(cleaned) >= manifest.Limits.MaxTargetsPerRun {
			break
		}
	}
	if len(cleaned) == 0 {
		return nil, fmt.Errorf("%w: at least one target is required", ErrCollectionPluginInvalid)
	}
	var runID int64
	if !dryRun {
		if err := s.db.QueryRow(`
INSERT INTO scan_collection_plugin_runs(plugin_id, company_id, status, targets, created_by)
VALUES ($1,$2,'running',$3,$4) RETURNING id`,
			pluginID, companyID, len(cleaned), strings.TrimSpace(createdBy)).Scan(&runID); err != nil {
			return nil, err
		}
	}
	result := &CollectionPluginRunResult{
		Plugin: *plugin, RunID: runID, DryRun: dryRun, Targets: len(cleaned),
	}
	fail := func(err error) (*CollectionPluginRunResult, error) {
		result.Errors = append(result.Errors, err.Error())
		if !dryRun {
			_, _ = s.db.Exec(`
UPDATE scan_collection_plugin_runs
SET status='failed', error=$2, imported=$3, skipped=$4, finished_at=now()
WHERE id=$1`, runID, err.Error(), result.Imported, result.Skipped)
		}
		return result, err
	}
	interval := time.Minute / time.Duration(maxInt(manifest.Egress.MaxRequestsPerMinute, 1))
	rowsByTarget := make([][]collector.Row, 0, len(cleaned))
	fetched := 0
	for i, target := range cleaned {
		if i > 0 && interval > 0 {
			select {
			case <-ctx.Done():
				return fail(ctx.Err())
			case <-time.After(interval):
			}
		}
		rows, err := manifest.FetchWithSecrets(ctx, target, &http.Client{}, pluginCredentials)
		if err != nil {
			result.Skipped++
			if len(result.Errors) < 20 {
				result.Errors = append(result.Errors, target+": "+err.Error())
			}
			continue
		}
		fetched++
		rowsByTarget = append(rowsByTarget, rows)
	}
	if dryRun {
		for _, rows := range rowsByTarget {
			result.Rows = append(result.Rows, rows...)
		}
		if result.Skipped == len(cleaned) {
			return fail(errors.New("all collector requests failed"))
		}
		return result, nil
	}
	if err := s.applyCollectionRows(plugin, manifest, companyID, rowsByTarget, result); err != nil {
		return fail(err)
	}
	status := "succeeded"
	if result.Skipped > 0 {
		status = "partial"
	}
	stats, _ := json.Marshal(map[string]any{
		"calls": fetched, "assets": len(result.AssetIDs), "rows": len(result.Rows),
	})
	if _, err := s.db.Exec(`
UPDATE scan_collection_plugin_runs
SET status=$2, imported=$3, skipped=$4, error=$5, stats=$6::jsonb, finished_at=now()
WHERE id=$1`, runID, status, result.Imported, result.Skipped,
		strings.Join(result.Errors, "; "), stats); err != nil {
		return result, err
	}
	return result, nil
}

func (s *ScanStore) verifyStoredCollectionPlugin(plugin *CollectionPlugin, manifest collector.Manifest) error {
	digest, err := manifest.SHA256()
	if err != nil {
		return err
	}
	if digest != plugin.ManifestSHA256 {
		return fmt.Errorf("%w: stored manifest digest does not match", ErrCollectionPluginInvalid)
	}
	switch plugin.Trust {
	case "unsigned":
		return nil
	case "signed":
		if plugin.KeyID == "" || plugin.Signature == "" {
			return fmt.Errorf("%w: signed plugin is missing signature metadata", ErrCollectionPluginInvalid)
		}
		var publicKey string
		err := s.db.QueryRow(`SELECT public_key FROM scan_collection_plugin_keys WHERE key_id=$1`, plugin.KeyID).Scan(&publicKey)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrCollectionPluginKey
		}
		if err != nil {
			return err
		}
		return collector.Verify(manifest, plugin.Signature, publicKey)
	case "builtin":
		return nil
	default:
		return fmt.Errorf("%w: unknown trust level %q", ErrCollectionPluginInvalid, plugin.Trust)
	}
}

func (s *ScanStore) applyCollectionRows(plugin *CollectionPlugin, manifest collector.Manifest, companyID int64, groups [][]collector.Row, result *CollectionPluginRunResult) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	as := &AssetStore{
		db:      s.db,
		company: s.db.Companies(),
		tx:      tx,
		source: &AssetProvenanceInput{
			SourceKind: AssetSourceCollector,
			SourceRef:  fmt.Sprintf("collector:%s@%s", plugin.Slug, plugin.Version),
			Engine:     plugin.Slug,
			Metadata:   map[string]any{"plugin_id": plugin.ID, "manifest_sha256": plugin.ManifestSHA256},
		},
	}
	for _, rows := range groups {
		for _, row := range rows {
			result.Rows = append(result.Rows, row)
			assetID, err := upsertCollectorRow(as, tx, row, companyID)
			if err != nil {
				result.Skipped++
				if len(result.Errors) < 20 {
					result.Errors = append(result.Errors, err.Error())
				}
				continue
			}
			if assetID == 0 {
				result.Skipped++
				continue
			}
			ok, err := assignAssetCompanyExplicit(tx, assetID, companyID)
			if err != nil || !ok {
				result.Skipped++
				if err != nil && len(result.Errors) < 20 {
					result.Errors = append(result.Errors, err.Error())
				}
				continue
			}
			result.Imported++
			result.AssetIDs = append(result.AssetIDs, assetID)
		}
	}
	return tx.Commit()
}

func upsertCollectorRow(as *AssetStore, tx *sql.Tx, row collector.Row, companyID int64) (int64, error) {
	typ := strings.ToLower(strings.TrimSpace(row["type"]))
	domain := strings.ToLower(strings.TrimSpace(row["domain"]))
	ip := strings.TrimSpace(row["ip"])
	rawURL := strings.TrimSpace(row["url"])
	if typ == "" {
		switch {
		case rawURL != "":
			typ = "service"
		case ip != "":
			typ = "ip"
		case row["app_name"] != "" || row["bundle_id"] != "":
			typ = "app"
		case domain != "":
			if root, _ := RootDomain(domain); root == domain {
				typ = "root_domain"
			} else {
				typ = "subdomain"
			}
		}
	}
	switch typ {
	case "root_domain":
		return as.UpsertRootDomain(UpsertRootDomainReq{Domain: domain, ICP: row["icp"]})
	case "subdomain":
		var records []string
		if ip != "" {
			records = []string{ip}
		}
		return as.UpsertSubdomain(UpsertSubdomainReq{
			Domain: domain, RecordType: "A", RecordValue: records, ICP: row["icp"],
		})
	case "ip":
		if net.ParseIP(ip) == nil {
			return 0, fmt.Errorf("collector row has invalid ip %q", ip)
		}
		var domains []string
		if domain != "" {
			domains = []string{domain}
		}
		return as.UpsertIP(UpsertIPReq{IP: ip, BoundDomains: domains})
	case "service":
		return as.UpsertHTTPService(UpsertHTTPServiceReq{URL: rawURL, IP: ip, PageTitle: row["description"]})
	case "endpoint":
		return as.UpsertEndpoint(UpsertEndpointReq{URL: rawURL, IP: ip})
	case "app":
		extra := map[string]any{}
		for _, key := range []string{"developer", "version", "icon_url", "store_url", "platform"} {
			if value := strings.TrimSpace(row[key]); value != "" {
				extra[key] = value
			}
		}
		return as.UpsertApp(UpsertAppReq{
			Name: row["app_name"], BundleID: row["bundle_id"], Category: row["category"],
			Description: row["description"], ICP: row["icp"], CompanyID: &companyID, Extra: extra,
		})
	}
	return 0, fmt.Errorf("collector row has unsupported type %q", typ)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
