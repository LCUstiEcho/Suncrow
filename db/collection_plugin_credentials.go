package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	ErrCollectionPluginCredentialsMissing = errors.New("collection plugin credentials not configured")
	collectionCredentialNamePattern       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	colCollectionPluginCredential         = secretColumn{"scan_collection_plugin_credentials", "secret", true, ""}
)

func init() {
	secretColumns = append(secretColumns, colCollectionPluginCredential)
}

type CollectionPluginCredential struct {
	PluginID  int64     `json:"plugin_id"`
	Fields    []string  `json:"fields"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func normalizeCollectionCredentialValues(values map[string]string) (map[string]string, error) {
	if len(values) == 0 || len(values) > 16 {
		return nil, fmt.Errorf("%w: credential values must contain 1..16 fields", ErrCollectionPluginInvalid)
	}
	out := make(map[string]string, len(values))
	for name, value := range values {
		name = strings.ToLower(strings.TrimSpace(name))
		if !collectionCredentialNamePattern.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid credential field %q", ErrCollectionPluginInvalid, name)
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > 8192 || strings.ContainsRune(value, 0) || strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("%w: credential field %q has an invalid value", ErrCollectionPluginInvalid, name)
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: at least one non-empty credential value is required", ErrCollectionPluginInvalid)
	}
	return out, nil
}

func collectionCredentialFields(values map[string]string) []string {
	fields := make([]string, 0, len(values))
	for name := range values {
		fields = append(fields, name)
	}
	sort.Strings(fields)
	return fields
}

// SetCollectionPluginCredentials merges non-empty values into the plugin's
// sealed credential object. Existing values not submitted are preserved, so an
// operator can rotate one key without re-entering every secret.
func (s *ScanStore) SetCollectionPluginCredentials(pluginID int64, values map[string]string, updatedBy string) (*CollectionPluginCredential, error) {
	if _, err := s.getCollectionPlugin(pluginID); err != nil {
		return nil, err
	}
	updates, err := normalizeCollectionCredentialValues(values)
	if err != nil {
		return nil, err
	}
	merged := map[string]string{}
	var current string
	err = s.db.QueryRow(`SELECT secret::text FROM scan_collection_plugin_credentials WHERE plugin_id=$1`, pluginID).Scan(&current)
	switch {
	case err == nil:
		plain, err := openSecret(colCollectionPluginCredential, current)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(plain), &merged); err != nil {
			return nil, fmt.Errorf("%w: stored credentials are invalid", ErrCollectionPluginInvalid)
		}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return nil, err
	}
	if merged == nil {
		merged = map[string]string{}
	}
	for name, value := range updates {
		merged[name] = value
	}
	if len(merged) > 16 {
		return nil, fmt.Errorf("%w: a plugin may store at most 16 credential fields", ErrCollectionPluginInvalid)
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	sealed, err := sealSecret(colCollectionPluginCredential, string(raw))
	if err != nil {
		return nil, err
	}
	fieldsRaw, err := json.Marshal(collectionCredentialFields(merged))
	if err != nil {
		return nil, err
	}
	var out CollectionPluginCredential
	if err := s.db.QueryRow(`
INSERT INTO scan_collection_plugin_credentials(plugin_id, fields, secret, updated_by)
VALUES ($1,$2::jsonb,$3::jsonb,$4)
ON CONFLICT (plugin_id) DO UPDATE
SET fields=EXCLUDED.fields, secret=EXCLUDED.secret,
    updated_by=EXCLUDED.updated_by, updated_at=now()
RETURNING plugin_id, fields, updated_by, updated_at`,
		pluginID, fieldsRaw, sealed, strings.TrimSpace(updatedBy)).
		Scan(&out.PluginID, &fieldsRaw, &out.UpdatedBy, &out.UpdatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(fieldsRaw, &out.Fields); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *ScanStore) GetCollectionPluginCredentials(pluginID int64) (*CollectionPluginCredential, error) {
	var out CollectionPluginCredential
	var fieldsRaw []byte
	err := s.db.QueryRow(`
SELECT plugin_id, fields, updated_by, updated_at
FROM scan_collection_plugin_credentials WHERE plugin_id=$1`, pluginID).
		Scan(&out.PluginID, &fieldsRaw, &out.UpdatedBy, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionPluginCredentialsMissing
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(fieldsRaw, &out.Fields); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *ScanStore) revealCollectionPluginCredentials(pluginID int64) (map[string]string, error) {
	var sealed string
	err := s.db.QueryRow(`SELECT secret::text FROM scan_collection_plugin_credentials WHERE plugin_id=$1`, pluginID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionPluginCredentialsMissing
	}
	if err != nil {
		return nil, err
	}
	plain, err := openSecret(colCollectionPluginCredential, sealed)
	if err != nil {
		return nil, err
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(plain), &values); err != nil {
		return nil, fmt.Errorf("%w: stored credentials are invalid", ErrCollectionPluginInvalid)
	}
	return values, nil
}

func (s *ScanStore) DeleteCollectionPluginCredentials(pluginID int64) error {
	res, err := s.db.Exec(`DELETE FROM scan_collection_plugin_credentials WHERE plugin_id=$1`, pluginID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCollectionPluginCredentialsMissing
	}
	return nil
}
