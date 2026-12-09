package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/fofa"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrAssetSourceQuota marks a query rejected because every enabled FOFA
// account has exhausted its configured monthly budget.
var ErrAssetSourceQuota = errors.New("asset source quota exhausted")

// AssetSourceAccount is a FOFA account. The API key is never exposed; callers
// only see whether a credential is configured.
type AssetSourceAccount struct {
	ID                  int64           `json:"id"`
	Source              string          `json:"source"`
	Label               string          `json:"label"`
	Email               string          `json:"email,omitempty"`
	Enabled             bool            `json:"enabled"`
	Priority            int             `json:"priority"`
	MonthlyQueryBudget  int             `json:"monthly_query_budget"`
	MonthlyFPointBudget float64         `json:"monthly_fpoint_budget"`
	Configured          bool            `json:"configured"`
	LastUsedAt          *time.Time      `json:"last_used_at,omitempty"`
	LastTestAt          *time.Time      `json:"last_test_at,omitempty"`
	LastTestOK          bool            `json:"last_test_ok"`
	LastError           string          `json:"last_error"`
	LastInfo            json.RawMessage `json:"last_info,omitempty"`
	MonthQueries        int             `json:"month_queries"`
	MonthFPoints        float64         `json:"month_fpoints"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

// AssetSourceAccountInput creates or updates one account. An empty APIKey on
// update preserves the existing sealed credential.
type AssetSourceAccountInput struct {
	Label               string
	Email               string
	APIKey              string
	Enabled             bool
	Priority            int
	MonthlyQueryBudget  int
	MonthlyFPointBudget float64
}

// AssetSourceCredentials is the decrypted working set for one FOFA request.
// It is intentionally server-only and has no JSON tags.
type AssetSourceCredentials struct {
	Account AssetSourceAccount
	Email   string
	APIKey  string
	BaseURL string
}

// AssetSourceCacheEntry is one cached FOFA page. Raw is retained so the same
// audit file can be written when a cache hit is replayed as a run.
type AssetSourceCacheEntry struct {
	Items          []fofa.Item
	Total          int
	Fields         []string
	DroppedFields  []string
	ConsumedFPoint float64
	Raw            json.RawMessage
	ExpiresAt      time.Time
}

type assetSourceCachePayload struct {
	Items          []fofa.Item     `json:"items"`
	Total          int             `json:"total"`
	Fields         []string        `json:"fields,omitempty"`
	DroppedFields  []string        `json:"dropped_fields,omitempty"`
	ConsumedFPoint float64         `json:"consumed_fpoint"`
	Raw            json.RawMessage `json:"raw,omitempty"`
}

// AssetSourceRefreshPlan is a scheduled FOFA query that creates a preview run
// and, when authorized, imports its rows into the target company.
type AssetSourceRefreshPlan struct {
	ID               int64      `json:"id"`
	Source           string     `json:"source"`
	CompanyID        int64      `json:"company_id"`
	QueryID          *int64     `json:"query_id,omitempty"`
	Name             string     `json:"name"`
	Query            string     `json:"query"`
	Fields           string     `json:"fields"`
	Full             bool       `json:"full"`
	Page             int        `json:"page"`
	Pages            int        `json:"pages"`
	Size             int        `json:"size"`
	IntervalMinutes  int        `json:"interval_minutes"`
	AutoImport       bool       `json:"auto_import"`
	Authorized       bool       `json:"authorized"`
	AuthorizedBy     string     `json:"authorized_by"`
	Enabled          bool       `json:"enabled"`
	NextRunAt        time.Time  `json:"next_run_at"`
	LastRunAt        *time.Time `json:"last_run_at,omitempty"`
	LastRunID        *int64     `json:"last_run_id,omitempty"`
	LastStatus       string     `json:"last_status"`
	LastError        string     `json:"last_error"`
	LastDiffID       *int64     `json:"last_diff_id,omitempty"`
	LastDiffBaseline bool       `json:"last_diff_baseline"`
	LastAddedCount   int        `json:"last_added_count"`
	LastRemovedCount int        `json:"last_removed_count"`
	LastChangedCount int        `json:"last_changed_count"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// AssetSourceRefreshPlanInput creates or updates a refresh plan.
type AssetSourceRefreshPlanInput struct {
	CompanyID       int64
	QueryID         int64
	Name            string
	Query           string
	Fields          string
	Full            bool
	Page            int
	Pages           int
	Size            int
	IntervalMinutes int
	AutoImport      bool
	Authorized      bool
	Enabled         bool
	NextRunAt       time.Time
	CreatedBy       string
}

// EnsureLegacyAccount migrates the single credential used before multi-account
// support into the account table. It is idempotent and safe on every startup.
func (s *AssetSourceStore) EnsureLegacyAccount() error {
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM asset_source_accounts WHERE source=$1`, AssetSourceFOFAKey).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	var sealed, email string
	err := s.db.QueryRow(`SELECT credential FROM asset_source_configs WHERE source=$1`, AssetSourceFOFAKey).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	cred, err := openAssetSourceCredential(sealed)
	if err != nil {
		return err
	}
	if strings.TrimSpace(cred.APIKey) == "" {
		return nil
	}
	email = strings.TrimSpace(cred.Email)
	label := "Default"
	if email != "" {
		label = email
	}
	_, err = s.db.Exec(`
INSERT INTO asset_source_accounts(source, label, email, credential, enabled)
VALUES ('fofa', $1, $2, $3, true)
ON CONFLICT DO NOTHING`, label, email, sealed)
	return err
}

// ListAccounts returns all FOFA accounts with this month's usage.
func (s *AssetSourceStore) ListAccounts() ([]AssetSourceAccount, error) {
	rows, err := s.db.Query(`
SELECT a.id, a.source, a.label, a.email, a.enabled,
       a.priority, a.monthly_query_budget, a.monthly_fpoint_budget,
       a.credential <> '' AS configured, a.last_used_at, a.last_test_at,
       a.last_test_ok, a.last_error, a.last_info,
       COALESCE(u.queries, 0), COALESCE(u.fpoints, 0),
       a.created_at, a.updated_at
FROM asset_source_accounts a
LEFT JOIN asset_source_account_usage u
  ON u.account_id=a.id AND u.period_month=date_trunc('month', now() AT TIME ZONE 'UTC')::date
WHERE a.source=$1
ORDER BY a.enabled DESC, a.priority DESC, a.id`, AssetSourceFOFAKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetSourceAccount{}
	for rows.Next() {
		item, err := scanAssetSourceAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

const assetSourceAccountSelect = `
SELECT a.id, a.source, a.label, a.email, a.enabled,
       a.priority, a.monthly_query_budget, a.monthly_fpoint_budget,
       a.credential <> '' AS configured, a.last_used_at, a.last_test_at,
       a.last_test_ok, a.last_error, a.last_info,
       COALESCE(u.queries, 0), COALESCE(u.fpoints, 0),
       a.created_at, a.updated_at
FROM asset_source_accounts a
LEFT JOIN asset_source_account_usage u
  ON u.account_id=a.id AND u.period_month=date_trunc('month', now() AT TIME ZONE 'UTC')::date
`

func scanAssetSourceAccount(sc interface{ Scan(...any) error }) (*AssetSourceAccount, error) {
	var (
		item     AssetSourceAccount
		lastUsed sql.NullTime
		lastTest sql.NullTime
		lastInfo []byte
	)
	if err := sc.Scan(&item.ID, &item.Source, &item.Label, &item.Email, &item.Enabled,
		&item.Priority, &item.MonthlyQueryBudget, &item.MonthlyFPointBudget,
		&item.Configured, &lastUsed, &lastTest, &item.LastTestOK, &item.LastError,
		&lastInfo, &item.MonthQueries, &item.MonthFPoints, &item.CreatedAt, &item.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetSourceNotFound
		}
		return nil, err
	}
	if lastUsed.Valid {
		item.LastUsedAt = &lastUsed.Time
	}
	if lastTest.Valid {
		item.LastTestAt = &lastTest.Time
	}
	if len(lastInfo) > 0 && string(lastInfo) != "{}" {
		item.LastInfo = json.RawMessage(lastInfo)
	}
	return &item, nil
}

func (s *AssetSourceStore) GetAccount(id int64) (*AssetSourceAccount, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: invalid account id", ErrAssetSourceValidation)
	}
	return scanAssetSourceAccount(s.db.QueryRow(assetSourceAccountSelect+`WHERE a.id=$1 AND a.source=$2`, id, AssetSourceFOFAKey))
}

// SaveAccount creates an account when id is zero, otherwise replaces the
// editable fields. An empty API key keeps the existing key on update.
func (s *AssetSourceStore) SaveAccount(id int64, in AssetSourceAccountInput) (*AssetSourceAccount, error) {
	in.Label = strings.TrimSpace(in.Label)
	in.Email = strings.TrimSpace(in.Email)
	if len(in.Label) > 128 {
		in.Label = in.Label[:128]
	}
	if len(in.Email) > 255 {
		in.Email = in.Email[:255]
	}
	if in.MonthlyQueryBudget < 0 || in.MonthlyFPointBudget < 0 {
		return nil, fmt.Errorf("%w: account budgets must not be negative", ErrAssetSourceValidation)
	}
	var existing string
	if id > 0 {
		err := s.db.QueryRow(`SELECT credential FROM asset_source_accounts WHERE id=$1 AND source=$2`, id, AssetSourceFOFAKey).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetSourceNotFound
		}
		if err != nil {
			return nil, err
		}
	}
	cred, err := openAssetSourceCredential(existing)
	if err != nil {
		return nil, err
	}
	cred.Email = in.Email
	if key := strings.TrimSpace(in.APIKey); key != "" {
		cred.APIKey = key
	}
	if strings.TrimSpace(cred.APIKey) == "" {
		return nil, fmt.Errorf("%w: FOFA API key is required for a new account", ErrAssetSourceValidation)
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return nil, err
	}
	sealed, err := sealSecret(colAssetSourceCredential, string(raw))
	if err != nil {
		return nil, err
	}
	if in.Label == "" {
		in.Label = in.Email
		if in.Label == "" {
			in.Label = "FOFA account"
		}
	}
	if id == 0 {
		err = s.db.QueryRow(`
INSERT INTO asset_source_accounts(
    source, label, email, credential, enabled, priority,
    monthly_query_budget, monthly_fpoint_budget
) VALUES ('fofa', $1, $2, $3, $4, $5, $6, $7)
RETURNING id`, in.Label, in.Email, sealed, in.Enabled, in.Priority,
			in.MonthlyQueryBudget, in.MonthlyFPointBudget).Scan(&id)
		if err == nil {
			// A deployment that never opened the legacy connection card has no
			// config row yet. Creating the first account should make the source
			// usable without a second, non-obvious "save settings" step.
			_, _ = s.db.Exec(`INSERT INTO asset_source_configs(source, enabled) VALUES ('fofa', true)
ON CONFLICT (source) DO NOTHING`)
		}
	} else {
		var res sql.Result
		res, err = s.db.Exec(`
UPDATE asset_source_accounts SET
    label=$2, email=$3, credential=$4, enabled=$5, priority=$6,
    monthly_query_budget=$7, monthly_fpoint_budget=$8, updated_at=now()
WHERE id=$1 AND source='fofa'`, id, in.Label, in.Email, sealed, in.Enabled,
			in.Priority, in.MonthlyQueryBudget, in.MonthlyFPointBudget)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrAssetSourceNotFound
			}
		}
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, fmt.Errorf("%w: an account with this email already exists", ErrAssetSourceConflict)
		}
		return nil, err
	}
	return s.GetAccount(id)
}

func (s *AssetSourceStore) DeleteAccount(id int64) error {
	if id <= 0 {
		return fmt.Errorf("%w: invalid account id", ErrAssetSourceValidation)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(`DELETE FROM asset_source_accounts WHERE id=$1 AND source='fofa'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAssetSourceNotFound
	}
	var remaining int
	if err := tx.QueryRow(`SELECT count(*) FROM asset_source_accounts WHERE source='fofa'`).Scan(&remaining); err != nil {
		return err
	}
	if remaining == 0 {
		// Drop the legacy single-key credential too, otherwise the next
		// EnsureLegacyAccount call would resurrect the account the operator
		// just deleted.
		if _, err := tx.Exec(`UPDATE asset_source_configs SET credential='', updated_at=now() WHERE source='fofa'`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *AssetSourceStore) SetAccountTestResult(id int64, ok bool, testErr string, info any) error {
	if id <= 0 {
		return fmt.Errorf("%w: invalid account id", ErrAssetSourceValidation)
	}
	if len(testErr) > 1000 {
		testErr = testErr[:1000]
	}
	var raw []byte
	if ok && info != nil {
		var err error
		raw, err = json.Marshal(info)
		if err != nil {
			return err
		}
	}
	res, err := s.db.Exec(`
UPDATE asset_source_accounts
SET last_test_at=now(), last_test_ok=$2, last_error=$3, updated_at=now(),
    last_info=CASE WHEN $4::jsonb IS NULL THEN last_info ELSE $4::jsonb END
WHERE id=$1 AND source='fofa'`, id, ok, testErr, nullJSON(raw))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAssetSourceNotFound
	}
	return nil
}

// CredentialsForAccount decrypts one account without consuming its monthly
// query budget. It is used by the explicit connection-test endpoint.
func (s *AssetSourceStore) CredentialsForAccount(id int64) (email, apiKey, baseURL string, err error) {
	if id <= 0 {
		return "", "", "", fmt.Errorf("%w: invalid account id", ErrAssetSourceValidation)
	}
	var sealed string
	err = s.db.QueryRow(`
SELECT a.credential, COALESCE(c.base_url, '')
FROM asset_source_accounts a
LEFT JOIN asset_source_configs c ON c.source=a.source
WHERE a.id=$1 AND a.source=$2`, id, AssetSourceFOFAKey).Scan(&sealed, &baseURL)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", ErrAssetSourceNotFound
	}
	if err != nil {
		return "", "", "", err
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = fofa.DefaultBaseURL
	}
	cred, err := openAssetSourceCredential(sealed)
	if err != nil {
		return "", "", "", err
	}
	return cred.Email, cred.APIKey, baseURL, nil
}

// ReserveFOFAAccountQuery atomically assigns one API query to an enabled
// account with remaining budget. The selection is priority-first and then
// least-recently-used, which gives predictable failover for multiple accounts.
func (s *AssetSourceStore) ReserveFOFAAccountQuery(now time.Time) (*AssetSourceCredentials, error) {
	var baseURL string
	err := s.db.QueryRow(`SELECT base_url FROM asset_source_configs WHERE source=$1`, AssetSourceFOFAKey).Scan(&baseURL)
	if errors.Is(err, sql.ErrNoRows) {
		baseURL = fofa.DefaultBaseURL
	} else if err != nil {
		return nil, err
	}
	period := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`
SELECT id, label, email, credential, priority, monthly_query_budget, monthly_fpoint_budget
FROM asset_source_accounts
WHERE source='fofa' AND enabled AND credential <> ''
ORDER BY priority DESC, last_used_at NULLS FIRST, id
FOR UPDATE`)
	if err != nil {
		return nil, err
	}
	type accountRow struct {
		account AssetSourceAccount
		sealed  string
	}
	var candidates []accountRow
	for rows.Next() {
		var row accountRow
		if err := rows.Scan(&row.account.ID, &row.account.Label, &row.account.Email, &row.sealed,
			&row.account.Priority, &row.account.MonthlyQueryBudget, &row.account.MonthlyFPointBudget); err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, row := range candidates {
		account := row.account
		account.Source = AssetSourceFOFAKey
		var usedQueries int
		var usedPoints float64
		err := tx.QueryRow(`
SELECT queries, fpoints FROM asset_source_account_usage
WHERE account_id=$1 AND period_month=$2`, account.ID, period).
			Scan(&usedQueries, &usedPoints)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if account.MonthlyQueryBudget > 0 && usedQueries >= account.MonthlyQueryBudget {
			continue
		}
		if account.MonthlyFPointBudget > 0 && usedPoints >= account.MonthlyFPointBudget {
			continue
		}
		cred, err := openAssetSourceCredential(row.sealed)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(cred.APIKey) == "" {
			continue
		}
		if _, err := tx.Exec(`
INSERT INTO asset_source_account_usage(account_id, period_month, queries, fpoints)
VALUES ($1, $2, 1, 0)
ON CONFLICT (account_id, period_month) DO UPDATE SET
    queries=asset_source_account_usage.queries+1, updated_at=now()`,
			account.ID, period); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE asset_source_accounts SET last_used_at=now() WHERE id=$1`, account.ID); err != nil {
			return nil, err
		}
		account.MonthQueries = usedQueries + 1
		account.MonthFPoints = usedPoints
		account.Configured = true
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &AssetSourceCredentials{
			Account: account, Email: cred.Email, APIKey: cred.APIKey, BaseURL: baseURL,
		}, nil
	}
	return nil, ErrAssetSourceQuota
}

func (s *AssetSourceStore) RecordFOFAFPointUsage(accountID int64, fpoints float64, now time.Time) error {
	if accountID <= 0 || fpoints <= 0 {
		return nil
	}
	period := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	_, err := s.db.Exec(`
INSERT INTO asset_source_account_usage(account_id, period_month, queries, fpoints)
VALUES ($1, $2, 0, $3)
ON CONFLICT (account_id, period_month) DO UPDATE SET
    fpoints=asset_source_account_usage.fpoints+$3, updated_at=now()`,
		accountID, period, fpoints)
	return err
}

func (s *AssetSourceStore) LinkRunAccount(runID, accountID int64) error {
	if runID <= 0 || accountID <= 0 {
		return nil
	}
	_, err := s.db.Exec(`UPDATE asset_source_runs SET account_id=$2 WHERE id=$1`, runID, accountID)
	return err
}

// FOFACacheKey returns a stable key for one FOFA page request.
func FOFACacheKey(query string, fields []string, page, size int, full bool) string {
	key := strings.Join([]string{
		"fofa", strings.TrimSpace(query), strings.Join(fields, ","),
		strconv.Itoa(page), strconv.Itoa(size), strconv.FormatBool(full),
	}, "\x00")
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *AssetSourceStore) GetFOFACache(key string, now time.Time) (*AssetSourceCacheEntry, error) {
	if strings.TrimSpace(key) == "" {
		return nil, nil
	}
	var payload []byte
	var expires time.Time
	err := s.db.QueryRow(`
UPDATE asset_source_query_cache
SET hits=hits+1, last_hit_at=now()
WHERE cache_key=$1 AND expires_at > $2
RETURNING payload, expires_at`, key, now).Scan(&payload, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var body assetSourceCachePayload
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, fmt.Errorf("decode asset source cache: %w", err)
	}
	return &AssetSourceCacheEntry{
		Items: body.Items, Total: body.Total, Fields: body.Fields,
		DroppedFields: body.DroppedFields, ConsumedFPoint: body.ConsumedFPoint,
		Raw: body.Raw, ExpiresAt: expires,
	}, nil
}

func (s *AssetSourceStore) PutFOFACache(key string, entry AssetSourceCacheEntry, ttl time.Duration, now time.Time) error {
	if strings.TrimSpace(key) == "" || ttl <= 0 {
		return nil
	}
	payload, err := json.Marshal(assetSourceCachePayload{
		Items: entry.Items, Total: entry.Total, Fields: entry.Fields,
		DroppedFields: entry.DroppedFields, ConsumedFPoint: entry.ConsumedFPoint,
		Raw: entry.Raw,
	})
	if err != nil {
		return err
	}
	expires := now.Add(ttl)
	_, err = s.db.Exec(`
INSERT INTO asset_source_query_cache(cache_key, source, payload, expires_at)
VALUES ($1, 'fofa', $2::jsonb, $3)
ON CONFLICT (cache_key) DO UPDATE SET
    payload=$2::jsonb, expires_at=$3, hits=0, last_hit_at=NULL`,
		key, string(payload), expires)
	return err
}

func (s *AssetSourceStore) DeleteExpiredFOFACache(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM asset_source_query_cache WHERE expires_at <= $1`, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func validateRefreshPlan(in AssetSourceRefreshPlanInput) (AssetSourceRefreshPlanInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Query = strings.TrimSpace(in.Query)
	if in.CompanyID <= 0 {
		return in, fmt.Errorf("%w: company_id is required", ErrAssetSourceValidation)
	}
	if in.Query == "" {
		return in, fmt.Errorf("%w: query is required", ErrAssetSourceValidation)
	}
	if len(in.Query) > 2048 {
		return in, fmt.Errorf("%w: query exceeds 2048 bytes", ErrAssetSourceValidation)
	}
	if len(in.Name) > 128 {
		in.Name = in.Name[:128]
	}
	fields, err := fofa.NormalizeFields(splitCSV(in.Fields))
	if err != nil {
		return in, fmt.Errorf("%w: %v", ErrAssetSourceValidation, err)
	}
	in.Fields = strings.Join(fields, ",")
	if in.Page == 0 {
		in.Page = 1
	}
	if in.Pages == 0 {
		in.Pages = 1
	}
	if in.Size == 0 {
		in.Size = 100
	}
	if in.Page < 1 || in.Page > 100 {
		return in, fmt.Errorf("%w: page must be between 1 and 100", ErrAssetSourceValidation)
	}
	if in.Pages < 1 || in.Pages > 20 {
		return in, fmt.Errorf("%w: pages must be between 1 and 20", ErrAssetSourceValidation)
	}
	if in.Size < 1 || in.Size > 200 {
		return in, fmt.Errorf("%w: size must be between 1 and 200", ErrAssetSourceValidation)
	}
	if in.IntervalMinutes == 0 {
		in.IntervalMinutes = 360
	}
	if in.IntervalMinutes < 5 || in.IntervalMinutes > 43200 {
		return in, fmt.Errorf("%w: interval_minutes must be between 5 and 43200", ErrAssetSourceValidation)
	}
	if in.AutoImport && !in.Authorized {
		return in, fmt.Errorf("%w: scheduled auto-import requires authorization", ErrAssetSourceValidation)
	}
	return in, nil
}

func (s *AssetSourceStore) createRefreshPlan(in AssetSourceRefreshPlanInput) (*AssetSourceRefreshPlan, error) {
	if err := s.requireCompany(in.CompanyID); err != nil {
		return nil, err
	}
	if in.QueryID > 0 {
		saved, err := s.GetQuery(in.QueryID)
		if err != nil {
			return nil, err
		}
		if saved.CompanyID != nil && *saved.CompanyID != in.CompanyID {
			return nil, fmt.Errorf("%w: saved query belongs to another company", ErrAssetSourceConflict)
		}
	}
	if in.NextRunAt.IsZero() {
		in.NextRunAt = time.Now().Add(time.Duration(in.IntervalMinutes) * time.Minute)
	}
	var id int64
	err := s.db.QueryRow(`
INSERT INTO asset_source_refresh_plans(
    source, company_id, query_id, name, query, fields, is_full, page, pages, size,
    interval_minutes, auto_import, authorized, authorized_by, enabled, next_run_at, created_by
) VALUES ('fofa', $1, NULLIF($2,0), $3, $4, $5, $6, $7, $8, $9, $10,
          $11, $12, $13, $14, $15, $16)
RETURNING id`,
		in.CompanyID, in.QueryID, in.Name, in.Query, in.Fields, in.Full, in.Page,
		in.Pages, in.Size, in.IntervalMinutes, in.AutoImport, in.Authorized,
		strings.TrimSpace(in.CreatedBy), in.Enabled, in.NextRunAt, strings.TrimSpace(in.CreatedBy)).Scan(&id)
	if err != nil {
		return nil, err
	}
	return s.GetRefreshPlan(id)
}

func (s *AssetSourceStore) CreateRefreshPlan(in AssetSourceRefreshPlanInput) (*AssetSourceRefreshPlan, error) {
	in, err := validateRefreshPlan(in)
	if err != nil {
		return nil, err
	}
	return s.createRefreshPlan(in)
}

func (s *AssetSourceStore) UpdateRefreshPlan(id int64, in AssetSourceRefreshPlanInput) (*AssetSourceRefreshPlan, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: invalid refresh plan id", ErrAssetSourceValidation)
	}
	in, err := validateRefreshPlan(in)
	if err != nil {
		return nil, err
	}
	if err := s.requireCompany(in.CompanyID); err != nil {
		return nil, err
	}
	if in.QueryID > 0 {
		saved, err := s.GetQuery(in.QueryID)
		if err != nil {
			return nil, err
		}
		if saved.CompanyID != nil && *saved.CompanyID != in.CompanyID {
			return nil, fmt.Errorf("%w: saved query belongs to another company", ErrAssetSourceConflict)
		}
	}
	if in.NextRunAt.IsZero() {
		in.NextRunAt = time.Now()
	}
	var nextRun any
	if !in.NextRunAt.IsZero() {
		nextRun = in.NextRunAt
	}
	res, err := s.db.Exec(`
UPDATE asset_source_refresh_plans SET
    company_id=$2, query_id=NULLIF($3,0), name=$4, query=$5, fields=$6,
    is_full=$7, page=$8, pages=$9, size=$10, interval_minutes=$11,
    auto_import=$12, authorized=$13, enabled=$14,
    next_run_at=COALESCE($15::timestamptz, next_run_at),
    authorized_by=CASE WHEN $13 THEN COALESCE(NULLIF(authorized_by,''), $16) ELSE '' END,
    updated_at=now()
WHERE id=$1`,
		id, in.CompanyID, in.QueryID, in.Name, in.Query, in.Fields, in.Full,
		in.Page, in.Pages, in.Size, in.IntervalMinutes, in.AutoImport,
		in.Authorized, in.Enabled, nextRun, strings.TrimSpace(in.CreatedBy))
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrAssetSourceNotFound
	}
	return s.GetRefreshPlan(id)
}

func (s *AssetSourceStore) DeleteRefreshPlan(id int64) error {
	res, err := s.db.Exec(`DELETE FROM asset_source_refresh_plans WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAssetSourceNotFound
	}
	return nil
}

func (s *AssetSourceStore) SetRefreshPlanEnabled(id int64, enabled bool) error {
	res, err := s.db.Exec(`
UPDATE asset_source_refresh_plans SET enabled=$2, updated_at=now(),
    next_run_at=CASE WHEN $2 THEN now() + make_interval(mins => interval_minutes) ELSE next_run_at END
WHERE id=$1`, id, enabled)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAssetSourceNotFound
	}
	return nil
}

const assetSourceRefreshPlanSelect = `
SELECT id, source, company_id, query_id, name, query, fields, is_full,
       page, pages, size, interval_minutes, auto_import, authorized,
       authorized_by, enabled, next_run_at, last_run_at, last_run_id,
       last_status, last_error, last_diff_id, last_diff_baseline,
       last_added_count, last_removed_count, last_changed_count,
       created_by, created_at, updated_at
FROM asset_source_refresh_plans `

func scanAssetSourceRefreshPlan(sc interface{ Scan(...any) error }) (*AssetSourceRefreshPlan, error) {
	var (
		item               AssetSourceRefreshPlan
		queryID, lastRunID sql.NullInt64
		lastDiffID         sql.NullInt64
		lastRunAt          sql.NullTime
	)
	if err := sc.Scan(&item.ID, &item.Source, &item.CompanyID, &queryID, &item.Name,
		&item.Query, &item.Fields, &item.Full, &item.Page, &item.Pages, &item.Size,
		&item.IntervalMinutes, &item.AutoImport, &item.Authorized, &item.AuthorizedBy,
		&item.Enabled, &item.NextRunAt, &lastRunAt, &lastRunID, &item.LastStatus,
		&item.LastError, &lastDiffID, &item.LastDiffBaseline, &item.LastAddedCount,
		&item.LastRemovedCount, &item.LastChangedCount, &item.CreatedBy,
		&item.CreatedAt, &item.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetSourceNotFound
		}
		return nil, err
	}
	if queryID.Valid {
		item.QueryID = &queryID.Int64
	}
	if lastRunID.Valid {
		item.LastRunID = &lastRunID.Int64
	}
	if lastRunAt.Valid {
		item.LastRunAt = &lastRunAt.Time
	}
	if lastDiffID.Valid {
		item.LastDiffID = &lastDiffID.Int64
	}
	return &item, nil
}

func (s *AssetSourceStore) GetRefreshPlan(id int64) (*AssetSourceRefreshPlan, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: invalid refresh plan id", ErrAssetSourceValidation)
	}
	return scanAssetSourceRefreshPlan(s.db.QueryRow(assetSourceRefreshPlanSelect+`WHERE id=$1`, id))
}

func (s *AssetSourceStore) ListRefreshPlans(companyID int64, limit int) ([]AssetSourceRefreshPlan, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := assetSourceRefreshPlanSelect
	args := []any{}
	if companyID > 0 {
		query += `WHERE company_id=$1 `
		args = append(args, companyID)
	}
	query += `ORDER BY enabled DESC, next_run_at, id LIMIT ` + strconv.Itoa(limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetSourceRefreshPlan{}
	for rows.Next() {
		item, err := scanAssetSourceRefreshPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// ClaimDueRefreshPlans atomically advances due plans so two control-plane
// workers cannot run the same schedule slot.
func (s *AssetSourceStore) ClaimDueRefreshPlans(now time.Time, limit int) ([]AssetSourceRefreshPlan, error) {
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	rows, err := s.db.Query(`
WITH due AS (
    SELECT id FROM asset_source_refresh_plans
    WHERE enabled AND next_run_at <= $1
    ORDER BY next_run_at, id
    LIMIT $2
    FOR UPDATE SKIP LOCKED
)
UPDATE asset_source_refresh_plans p
SET last_run_at=now(), last_status='running', last_error='',
    next_run_at=now() + make_interval(mins => p.interval_minutes),
    updated_at=now()
FROM due
WHERE p.id=due.id
RETURNING p.id, p.source, p.company_id, p.query_id, p.name, p.query, p.fields,
          p.is_full, p.page, p.pages, p.size, p.interval_minutes, p.auto_import,
          p.authorized, p.authorized_by, p.enabled, p.next_run_at, p.last_run_at,
          p.last_run_id, p.last_status, p.last_error, p.last_diff_id,
          p.last_diff_baseline, p.last_added_count, p.last_removed_count,
          p.last_changed_count, p.created_by, p.created_at, p.updated_at`,
		now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetSourceRefreshPlan{}
	for rows.Next() {
		item, err := scanAssetSourceRefreshPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

func (s *AssetSourceStore) FinishRefreshPlan(id, runID int64, status, planErr string) error {
	if len(planErr) > 2000 {
		planErr = planErr[:2000]
	}
	_, err := s.db.Exec(`
UPDATE asset_source_refresh_plans
SET last_run_id=NULLIF($2,0), last_status=$3, last_error=$4,
    next_run_at=now() + make_interval(mins => interval_minutes), updated_at=now()
WHERE id=$1`, id, runID, status, planErr)
	return err
}
