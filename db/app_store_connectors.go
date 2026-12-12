package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	AppStorePlatformIOS         = "ios"
	AppStorePlatformAndroid     = "android"
	AppStorePlatformMiniprogram = "miniprogram"
	AppStorePlatformHarmony     = "harmony"
)

var ErrAppStoreConnectorNotFound = errors.New("app store connector not found")

// AppStoreConnector is the public, non-secret view of one authorized app-store
// endpoint. Credentials are write-only and never returned by the API.
type AppStoreConnector struct {
	ID                   int64           `json:"id"`
	Platform             string          `json:"platform"`
	Name                 string          `json:"name"`
	BaseURL              string          `json:"base_url"`
	Enabled              bool            `json:"enabled"`
	Priority             int             `json:"priority"`
	Configured           bool            `json:"configured"`
	CredentialConfigured bool            `json:"credential_configured"`
	LastTestAt           *time.Time      `json:"last_test_at,omitempty"`
	LastTestOK           bool            `json:"last_test_ok"`
	LastError            string          `json:"last_error"`
	LastInfo             json.RawMessage `json:"last_info,omitempty"`
	CreatedBy            string          `json:"created_by,omitempty"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
}

// AppStoreConnectorInput updates one connector. An empty APIKey keeps the
// stored credential, so editing the base URL does not require re-entering it.
type AppStoreConnectorInput struct {
	Platform  string
	Name      string
	BaseURL   string
	APIKey    string
	Enabled   bool
	Priority  int
	UpdatedBy string
}

type AppStoreConnectorCredential struct {
	ID       int64
	Platform string
	Name     string
	BaseURL  string
	APIKey   string
	Enabled  bool
}

type AppStoreConnectorStore struct {
	db *DB
}

func (d *DB) AppStoreConnectors() *AppStoreConnectorStore {
	return &AppStoreConnectorStore{db: d}
}

func NormalizeAppStorePlatform(platform string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case AppStorePlatformIOS, "apple":
		return AppStorePlatformIOS, nil
	case AppStorePlatformAndroid:
		return AppStorePlatformAndroid, nil
	case AppStorePlatformMiniprogram, "mini_program", "wechat":
		return AppStorePlatformMiniprogram, nil
	case AppStorePlatformHarmony, "harmonyos":
		return AppStorePlatformHarmony, nil
	default:
		return "", fmt.Errorf("unsupported app store platform %q", platform)
	}
}

func appStorePlatformLabel(platform string) string {
	switch platform {
	case AppStorePlatformIOS:
		return "iOS"
	case AppStorePlatformAndroid:
		return "Android"
	case AppStorePlatformMiniprogram:
		return "Mini program"
	case AppStorePlatformHarmony:
		return "HarmonyOS"
	default:
		return platform
	}
}

func (s *AppStoreConnectorStore) List(platform string) ([]AppStoreConnector, error) {
	args := []any{}
	where := ""
	if strings.TrimSpace(platform) != "" {
		normalized, err := NormalizeAppStorePlatform(platform)
		if err != nil {
			return nil, err
		}
		where = " WHERE platform=$1"
		args = append(args, normalized)
	}
	rows, err := s.db.Query(`
SELECT id, platform, name, base_url, enabled, priority,
       (credential <> '') AS credential_configured,
       last_test_at, last_test_ok, last_error, last_info,
       created_by, created_at, updated_at
FROM app_store_connectors`+where+`
ORDER BY platform, priority DESC, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []AppStoreConnector{}
	for rows.Next() {
		var item AppStoreConnector
		var lastTest sql.NullTime
		var lastInfo []byte
		if err := rows.Scan(
			&item.ID, &item.Platform, &item.Name, &item.BaseURL, &item.Enabled,
			&item.Priority, &item.CredentialConfigured, &lastTest,
			&item.LastTestOK, &item.LastError, &lastInfo, &item.CreatedBy,
			&item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if lastTest.Valid {
			value := lastTest.Time
			item.LastTestAt = &value
		}
		if len(lastInfo) > 0 && string(lastInfo) != "{}" {
			item.LastInfo = json.RawMessage(lastInfo)
		}
		item.Configured = strings.TrimSpace(item.BaseURL) != ""
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *AppStoreConnectorStore) Get(id int64) (*AppStoreConnector, error) {
	if id <= 0 {
		return nil, ErrAppStoreConnectorNotFound
	}
	var item AppStoreConnector
	var lastTest sql.NullTime
	var lastInfo []byte
	err := s.db.QueryRow(`
SELECT id, platform, name, base_url, enabled, priority,
       (credential <> '') AS credential_configured,
       last_test_at, last_test_ok, last_error, last_info,
       created_by, created_at, updated_at
FROM app_store_connectors WHERE id=$1`, id).Scan(
		&item.ID, &item.Platform, &item.Name, &item.BaseURL, &item.Enabled,
		&item.Priority, &item.CredentialConfigured, &lastTest,
		&item.LastTestOK, &item.LastError, &lastInfo, &item.CreatedBy,
		&item.CreatedAt, &item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAppStoreConnectorNotFound
	}
	if err != nil {
		return nil, err
	}
	if lastTest.Valid {
		value := lastTest.Time
		item.LastTestAt = &value
	}
	if len(lastInfo) > 0 && string(lastInfo) != "{}" {
		item.LastInfo = json.RawMessage(lastInfo)
	}
	item.Configured = strings.TrimSpace(item.BaseURL) != ""
	return &item, nil
}

func (s *AppStoreConnectorStore) Save(id int64, in AppStoreConnectorInput) (*AppStoreConnector, error) {
	platform, err := NormalizeAppStorePlatform(in.Platform)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAssetSourceValidation, err)
	}
	name := SanitizeAssetText(in.Name, 120)
	if name == "" {
		name = appStorePlatformLabel(platform)
	}
	baseURL, err := normalizeAppStoreConnectorURL(in.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAssetSourceValidation, err)
	}
	apiKey := strings.TrimSpace(in.APIKey)
	if len(apiKey) > 4096 {
		return nil, fmt.Errorf("%w: API key is too long", ErrAssetSourceValidation)
	}

	var existing string
	if id > 0 {
		err := s.db.QueryRow(`SELECT credential FROM app_store_connectors WHERE id=$1`, id).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAppStoreConnectorNotFound
		}
		if err != nil {
			return nil, err
		}
	}
	if apiKey == "" {
		apiKey, err = openAppStoreConnectorKey(existing)
		if err != nil {
			return nil, err
		}
	}
	sealed := ""
	if apiKey != "" {
		raw, err := json.Marshal(assetSourceCredential{APIKey: apiKey})
		if err != nil {
			return nil, err
		}
		sealed, err = sealSecret(colAppStoreConnectorCredential, string(raw))
		if err != nil {
			return nil, err
		}
	}

	if id > 0 {
		_, err = s.db.Exec(`
UPDATE app_store_connectors SET
    platform=$2, name=$3, base_url=$4, credential=$5, enabled=$6,
    priority=$7, updated_at=now()
WHERE id=$1`, id, platform, name, baseURL, sealed, in.Enabled, in.Priority)
		if err != nil {
			return nil, err
		}
		return s.Get(id)
	}

	var newID int64
	err = s.db.QueryRow(`
INSERT INTO app_store_connectors(
    platform, name, base_url, credential, enabled, priority, created_by
)
VALUES ($1,$2,$3,$4,$5,$6,$7)
RETURNING id`, platform, name, baseURL, sealed, in.Enabled, in.Priority,
		SanitizeAssetText(in.UpdatedBy, 120)).Scan(&newID)
	if err != nil {
		return nil, err
	}
	return s.Get(newID)
}

func (s *AppStoreConnectorStore) Delete(id int64) error {
	if id <= 0 {
		return ErrAppStoreConnectorNotFound
	}
	result, err := s.db.Exec(`DELETE FROM app_store_connectors WHERE id=$1`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return ErrAppStoreConnectorNotFound
	}
	return err
}

// Credential returns the decrypted endpoint values for a server-side call.
func (s *AppStoreConnectorStore) Credential(id int64) (*AppStoreConnectorCredential, error) {
	if id <= 0 {
		return nil, ErrAppStoreConnectorNotFound
	}
	var (
		item     AppStoreConnectorCredential
		platform string
		sealed   string
	)
	err := s.db.QueryRow(`
SELECT id, platform, name, base_url, credential, enabled
FROM app_store_connectors WHERE id=$1`, id).Scan(
		&item.ID, &platform, &item.Name, &item.BaseURL, &sealed, &item.Enabled,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAppStoreConnectorNotFound
	}
	if err != nil {
		return nil, err
	}
	item.Platform = platform
	item.APIKey, err = openAppStoreConnectorKey(sealed)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// Pick returns the highest-priority enabled connector for a platform.
func (s *AppStoreConnectorStore) Pick(platform string) (*AppStoreConnectorCredential, error) {
	normalized, err := NormalizeAppStorePlatform(platform)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.db.QueryRow(`
SELECT id FROM app_store_connectors
WHERE platform=$1 AND enabled AND base_url <> ''
ORDER BY priority DESC, id
LIMIT 1`, normalized).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAppStoreConnectorNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.Credential(id)
}

func (s *AppStoreConnectorStore) SetTestResult(id int64, ok bool, message string, info map[string]any) error {
	if id <= 0 {
		return ErrAppStoreConnectorNotFound
	}
	raw := map[string]any{}
	if info != nil {
		raw = info
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	result, err := s.db.Exec(`
UPDATE app_store_connectors SET
    last_test_at=now(), last_test_ok=$2, last_error=$3, last_info=$4::jsonb,
    updated_at=now()
WHERE id=$1`, id, ok, strings.TrimSpace(message), string(encoded))
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return ErrAppStoreConnectorNotFound
	}
	return err
}

func normalizeAppStoreConnectorURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("base URL is required")
	}
	u, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("invalid base URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("base URL must use http or https")
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("base URL must include a host")
	}
	if u.User != nil {
		return "", fmt.Errorf("base URL must not contain credentials")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func openAppStoreConnectorKey(sealed string) (string, error) {
	if strings.TrimSpace(sealed) == "" {
		return "", nil
	}
	plain, err := openSecret(colAppStoreConnectorCredential, sealed)
	if err != nil {
		return "", err
	}
	var cred assetSourceCredential
	if err := json.Unmarshal([]byte(plain), &cred); err != nil {
		return "", fmt.Errorf("parse app store connector credential: %w", err)
	}
	return strings.TrimSpace(cred.APIKey), nil
}
