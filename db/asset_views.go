package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrAssetViewNotFound     = errors.New("asset view not found")
	ErrAssetViewInvalidPlane = errors.New("invalid_plane")
	ErrAssetViewInvalidName  = errors.New("invalid_name")
	ErrAssetViewInvalidQuery = errors.New("invalid_query_json")
	ErrAssetViewNameConflict = errors.New("view_name_conflict")
	ErrAssetViewLimit        = errors.New("view_limit_reached")
)

const (
	maxAssetViewNameRunes = 40
	maxAssetViewsPerPlane = 30
)

var assetViewQueryKeys = map[string]map[string]bool{
	AssetPlaneExternal: {
		"dsl": true, "type": true, "sort": true, "order": true,
		"priority_band": true, "scored": true, "tag": true, "quality": true,
		"freshness": true, "relation_kind": true, "has_relation": true,
		"visible_columns": true,
	},
	AssetPlaneIntranet: {
		"type": true, "sort": true, "order": true, "tag": true, "q": true,
		"join_state": true, "domain": true, "facet_a": true, "facet_b": true,
		"source": true, "missing": true, "operating_system": true,
		"workgroup_name": true, "hostname": true, "fqdn": true,
		"missing_fields": true, "ip": true, "visible_columns": true,
		"freshness": true, "relation_kind": true, "has_relation": true,
	},
	AssetPlaneCloud: {
		"type": true, "sort": true, "order": true, "tag": true, "q": true,
		"join_state": true, "domain": true, "facet_a": true, "facet_b": true,
		"source": true, "missing": true, "tenant_id": true,
		"service_provider": true, "cloud_environment": true, "sync_status": true,
		"freshness": true, "relation_kind": true, "has_relation": true,
		"visible_columns": true,
	},
}

var externalAssetViewColumns = []string{
	"domain", "priority", "icp", "company", "last_seen",
	"ip", "c_segment", "ports", "bound_domains",
	"root_domain", "record_type", "record_value",
	"app", "category", "preview", "service", "status", "fingerprint",
	"method", "url", "params",
}

var intranetAssetViewColumns = []string{
	"asset", "thumbnail", "kind", "roles", "join", "domain", "scope",
	"identitySummary", "services", "summary", "lastSeen", "secondary", "forest",
	"domainControllers", "trusts", "authServices", "source", "identitySubtype",
	"identityAnchor", "rolesGroups", "related", "serviceSubtype", "protocolPort",
	"host", "productVersion", "url", "hostService", "techStack", "authMethod",
	"path", "method", "app",
}

var cloudAssetViewColumns = []string{
	"asset", "thumbnail", "kind", "roles", "join", "domain", "scope",
	"identitySummary", "services", "summary", "lastSeen", "lastSync", "secondary",
	"forest", "domainControllers", "trusts", "authServices", "source",
	"identitySubtype", "identityAnchor", "rolesGroups", "related", "serviceSubtype",
	"protocolPort", "host", "productVersion", "url", "hostService", "techStack",
	"authMethod", "path", "method", "app", "tenant", "verifiedDomains",
	"linkedAdDomains", "counts", "subtype", "originSync", "externalAccess",
	"permissions", "credential", "joinType", "management", "linkedHosts",
}

type AssetSavedView struct {
	ID        int64          `json:"id"`
	Plane     string         `json:"plane"`
	Name      string         `json:"name"`
	QueryJSON map[string]any `json:"query_json"`
	IsDefault bool           `json:"is_default"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type AssetSavedViewInput struct {
	Plane     string
	Name      string
	QueryJSON map[string]any
	IsDefault bool
}

type AssetSavedViewPatch struct {
	Name      *string
	QueryJSON *map[string]any
	IsDefault *bool
}

func validAssetViewPlane(plane string) bool {
	_, ok := assetViewQueryKeys[plane]
	return ok
}

func assetViewColumnSet(plane string) map[string]bool {
	var columns []string
	switch plane {
	case AssetPlaneExternal:
		columns = externalAssetViewColumns
	case AssetPlaneIntranet:
		columns = intranetAssetViewColumns
	case AssetPlaneCloud:
		columns = cloudAssetViewColumns
	default:
		return nil
	}
	out := make(map[string]bool, len(columns))
	for _, column := range columns {
		out[column] = true
	}
	return out
}

func normalizeAssetViewName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxAssetViewNameRunes || strings.ContainsAny(name, "\r\n\x00") {
		return "", ErrAssetViewInvalidName
	}
	return name, nil
}

func validateAssetViewString(plane, key, value string) error {
	if key == "visible_columns" {
		return ErrAssetViewInvalidQuery
	}
	if utf8.RuneCountInString(value) > 4096 {
		return ErrAssetViewInvalidQuery
	}
	switch key {
	case "type":
		if value == "" || value == "all" || value == "overview" {
			return nil
		}
		switch plane {
		case AssetPlaneExternal:
			switch value {
			case "root_domain", "ip", "subdomain", "app", "service", "endpoint":
				return nil
			}
		case AssetPlaneIntranet:
			if _, err := NormalizeAssetPlaneKind(plane, value); err == nil {
				return nil
			}
		case AssetPlaneCloud:
			if _, err := NormalizeAssetPlaneKind(plane, value); err == nil {
				return nil
			}
		}
		return ErrAssetViewInvalidQuery
	case "sort":
		switch plane {
		case AssetPlaneExternal:
			switch value {
			case "", "priority", "last_seen", "created_at", "updated_at":
			default:
				return ErrAssetViewInvalidQuery
			}
		default:
			switch value {
			case "", "last_seen", "name", "missing":
			default:
				return ErrAssetViewInvalidQuery
			}
		}
	case "order":
		if value != "" && value != "asc" && value != "desc" {
			return ErrAssetViewInvalidQuery
		}
	case "priority_band":
		if value != "" && !ValidAssetPriorityBand(value) {
			return ErrAssetViewInvalidQuery
		}
	case "scored":
		if value != "" && value != "true" && value != "false" {
			return ErrAssetViewInvalidQuery
		}
	case "has_relation":
		if value != "" && value != "true" && value != "false" {
			return ErrAssetViewInvalidQuery
		}
	case "freshness":
		if value != "" && value != string(AssetFreshnessActive) &&
			value != string(AssetFreshnessAging) && value != string(AssetFreshnessStale) {
			return ErrAssetViewInvalidQuery
		}
	case "relation_kind":
		if value != "" && !ValidAssetRelationKind(value) {
			return ErrAssetViewInvalidQuery
		}
	case "quality":
		if value != "" && value != AssetQualityOK && value != AssetQualitySuspicious {
			return ErrAssetViewInvalidQuery
		}
	case "tag":
		if _, err := ValidateAssetTagFilter(value); err != nil {
			return ErrAssetViewInvalidQuery
		}
	case "q":
		if utf8.RuneCountInString(value) > assetPlaneSearchMaxRunes {
			return ErrAssetViewInvalidQuery
		}
	case "sync_status":
		if value != "" {
			switch value {
			case "ready", "syncing", "stale", "error", "configured_not_synced", "deleted":
			default:
				return ErrAssetViewInvalidQuery
			}
		}
	case "join_state":
		if plane == AssetPlaneIntranet && value != "" {
			switch value {
			case "ad_domain", "entra_hybrid", "entra_joined", "entra_registered", "workgroup", "standalone", "unknown":
			default:
				return ErrAssetViewInvalidQuery
			}
		}
	}
	return nil
}

// ValidateAssetViewQuery enforces the per-plane key and value whitelist. The
// returned map is a canonical copy suitable for JSON persistence.
func ValidateAssetViewQuery(plane string, raw map[string]any) (map[string]any, error) {
	if !validAssetViewPlane(plane) {
		return nil, ErrAssetViewInvalidPlane
	}
	if raw == nil {
		raw = map[string]any{}
	}
	if len(raw) > len(assetViewQueryKeys[plane]) {
		return nil, ErrAssetViewInvalidQuery
	}
	out := make(map[string]any, len(raw))
	for key, value := range raw {
		if !assetViewQueryKeys[plane][key] {
			return nil, ErrAssetViewInvalidQuery
		}
		if key == "visible_columns" {
			columns, ok := value.([]any)
			if !ok || len(columns) == 0 {
				// encoding/json gives []any; callers may already have []string.
				if typed, typedOK := value.([]string); typedOK {
					columns = make([]any, len(typed))
					for i := range typed {
						columns[i] = typed[i]
					}
				} else {
					return nil, ErrAssetViewInvalidQuery
				}
			}
			allowed := assetViewColumnSet(plane)
			normalized := make([]string, 0, len(columns))
			seen := make(map[string]bool, len(columns))
			for _, entry := range columns {
				column, ok := entry.(string)
				if !ok || !allowed[column] || seen[column] {
					return nil, ErrAssetViewInvalidQuery
				}
				seen[column] = true
				normalized = append(normalized, column)
			}
			if len(normalized) == 0 {
				return nil, ErrAssetViewInvalidQuery
			}
			out[key] = normalized
			continue
		}
		switch typed := value.(type) {
		case string:
			if err := validateAssetViewString(plane, key, strings.TrimSpace(typed)); err != nil {
				return nil, err
			}
			out[key] = typed
		case bool:
			if key != "scored" && key != "missing" && key != "has_relation" {
				return nil, ErrAssetViewInvalidQuery
			}
			out[key] = typed
		default:
			return nil, ErrAssetViewInvalidQuery
		}
	}
	sortValue, _ := out["sort"].(string)
	orderValue, _ := out["order"].(string)
	if plane == AssetPlaneExternal {
		if _, err := ParseAssetSort(sortValue, orderValue); err != nil {
			return nil, ErrAssetViewInvalidQuery
		}
	} else if _, _, err := NormalizeAssetPlaneSort(sortValue, orderValue); err != nil {
		return nil, ErrAssetViewInvalidQuery
	}
	return out, nil
}

func encodeAssetViewQuery(plane string, query map[string]any) ([]byte, error) {
	normalized, err := ValidateAssetViewQuery(plane, query)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return nil, ErrAssetViewInvalidQuery
	}
	return raw, nil
}

func decodeAssetViewQuery(raw []byte) map[string]any {
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func scanAssetSavedView(scanner interface{ Scan(...any) error }) (*AssetSavedView, error) {
	var view AssetSavedView
	var raw []byte
	if err := scanner.Scan(&view.ID, &view.Plane, &view.Name, &raw, &view.IsDefault, &view.CreatedAt, &view.UpdatedAt); err != nil {
		return nil, err
	}
	view.QueryJSON = decodeAssetViewQuery(raw)
	return &view, nil
}

func lockAssetViewUser(tx *sql.Tx, userID int64) error {
	var id int64
	err := tx.QueryRow(`SELECT id FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAssetViewNotFound
	}
	return err
}

func mapAssetViewWriteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "asset_saved_views_user_id_plane_name_key":
			return ErrAssetViewNameConflict
		case "uq_asset_saved_views_default":
			return ErrAssetViewNameConflict
		}
	}
	return err
}

// ListAssetSavedViews returns only the caller's views for one plane.
func (d *DB) ListAssetSavedViews(userID int64, plane string) ([]AssetSavedView, error) {
	if !validAssetViewPlane(plane) {
		return nil, ErrAssetViewInvalidPlane
	}
	rows, err := d.Query(`
		SELECT id, plane, name, query_json, is_default, created_at, updated_at
		FROM asset_saved_views
		WHERE user_id=$1 AND plane=$2
		ORDER BY is_default DESC, updated_at DESC, id DESC`, userID, plane)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := make([]AssetSavedView, 0)
	for rows.Next() {
		view, err := scanAssetSavedView(rows)
		if err != nil {
			return nil, err
		}
		views = append(views, *view)
	}
	return views, rows.Err()
}

// CreateAssetSavedView inserts one personal view, optionally replacing the
// caller's previous default within the same transaction.
func (d *DB) CreateAssetSavedView(userID int64, input AssetSavedViewInput) (*AssetSavedView, error) {
	if !validAssetViewPlane(input.Plane) {
		return nil, ErrAssetViewInvalidPlane
	}
	name, err := normalizeAssetViewName(input.Name)
	if err != nil {
		return nil, err
	}
	query, err := encodeAssetViewQuery(input.Plane, input.QueryJSON)
	if err != nil {
		return nil, err
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockAssetViewUser(tx, userID); err != nil {
		return nil, err
	}
	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM asset_saved_views WHERE user_id=$1 AND plane=$2`, userID, input.Plane).Scan(&count); err != nil {
		return nil, err
	}
	if count >= maxAssetViewsPerPlane {
		return nil, ErrAssetViewLimit
	}
	if input.IsDefault {
		if _, err := tx.Exec(`UPDATE asset_saved_views SET is_default=FALSE, updated_at=now() WHERE user_id=$1 AND plane=$2 AND is_default`, userID, input.Plane); err != nil {
			return nil, err
		}
	}
	view, err := scanAssetSavedView(tx.QueryRow(`
		INSERT INTO asset_saved_views(user_id, plane, name, query_json, is_default)
		VALUES ($1,$2,$3,$4::jsonb,$5)
		RETURNING id, plane, name, query_json, is_default, created_at, updated_at`,
		userID, input.Plane, name, string(query), input.IsDefault))
	if err != nil {
		return nil, mapAssetViewWriteError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return view, nil
}

// UpdateAssetSavedView patches only name, query_json and is_default. Plane and
// ownership are intentionally immutable and other users' rows look absent.
func (d *DB) UpdateAssetSavedView(userID, viewID int64, patch AssetSavedViewPatch) (*AssetSavedView, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockAssetViewUser(tx, userID); err != nil {
		return nil, err
	}
	current, err := scanAssetSavedView(tx.QueryRow(`
		SELECT id, plane, name, query_json, is_default, created_at, updated_at
		FROM asset_saved_views
		WHERE id=$1 AND user_id=$2
		FOR UPDATE`, viewID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetViewNotFound
	}
	if err != nil {
		return nil, err
	}
	name := current.Name
	if patch.Name != nil {
		name, err = normalizeAssetViewName(*patch.Name)
		if err != nil {
			return nil, err
		}
	}
	query := current.QueryJSON
	if patch.QueryJSON != nil {
		query = *patch.QueryJSON
	}
	encoded, err := encodeAssetViewQuery(current.Plane, query)
	if err != nil {
		return nil, err
	}
	isDefault := current.IsDefault
	if patch.IsDefault != nil {
		isDefault = *patch.IsDefault
	}
	if isDefault && !current.IsDefault {
		if _, err := tx.Exec(`UPDATE asset_saved_views SET is_default=FALSE, updated_at=now() WHERE user_id=$1 AND plane=$2 AND id<>$3 AND is_default`,
			userID, current.Plane, viewID); err != nil {
			return nil, err
		}
	}
	updated, err := scanAssetSavedView(tx.QueryRow(`
		UPDATE asset_saved_views
		SET name=$3, query_json=$4::jsonb, is_default=$5, updated_at=now()
		WHERE id=$1 AND user_id=$2
		RETURNING id, plane, name, query_json, is_default, created_at, updated_at`,
		viewID, userID, name, string(encoded), isDefault))
	if err != nil {
		return nil, mapAssetViewWriteError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

// DeleteAssetSavedView removes one personal view. Missing and foreign rows are
// deliberately indistinguishable to avoid leaking another user's view ids.
func (d *DB) DeleteAssetSavedView(userID, viewID int64) error {
	result, err := d.Exec(`DELETE FROM asset_saved_views WHERE id=$1 AND user_id=$2`, viewID, userID)
	if err != nil {
		return fmt.Errorf("delete asset view: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrAssetViewNotFound
	}
	return nil
}
