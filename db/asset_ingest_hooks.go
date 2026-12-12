package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrAssetIngestHookInvalid = errors.New("invalid asset ingest hook")
	ErrAssetIngestHookMissing = errors.New("asset ingest hook not found")
)

var assetIngestTypes = map[string]bool{
	"root_domain": true,
	"subdomain":   true,
	"ip":          true,
	"app":         true,
	"service":     true,
	"endpoint":    true,
}

// AssetIngestHook is the operator-facing view of a webhook hook. Secrets and
// header values are never returned; only presence flags are exposed.
type AssetIngestHook struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Enabled       bool       `json:"enabled"`
	URL           string     `json:"url"`
	HasSecret     bool       `json:"has_secret"`
	HasHeaders    bool       `json:"has_headers"`
	AssetTypes    []string   `json:"asset_types"`
	CompanyIDs    []int64    `json:"company_ids"`
	TimeoutMS     int        `json:"timeout_ms"`
	MaxAttempts   int        `json:"max_attempts"`
	CreatedBy     string     `json:"created_by,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	LastErrorAt   *time.Time `json:"last_error_at,omitempty"`
	Pending       int        `json:"pending"`
	Delivered     int        `json:"delivered"`
	Failed        int        `json:"failed"`
}

// AssetIngestHookConfig is the dispatch-time view, including decrypted values.
type AssetIngestHookConfig struct {
	ID          int64
	Name        string
	URL         string
	Secret      string
	Headers     map[string]string
	TimeoutMS   int
	MaxAttempts int
}

// AssetIngestHookUpdate is a partial update. Nil fields keep the current value.
type AssetIngestHookUpdate struct {
	Name        *string
	Enabled     *bool
	URL         *string
	Secret      *string
	Headers     *map[string]string
	AssetTypes  *[]string
	CompanyIDs  *[]int64
	TimeoutMS   *int
	MaxAttempts *int
}

type AssetIngestDelivery struct {
	ID             int64      `json:"id"`
	EventID        int64      `json:"event_id"`
	HookID         int64      `json:"hook_id"`
	State          string     `json:"state"`
	Attempts       int        `json:"attempts"`
	NextAttemptAt  time.Time  `json:"next_attempt_at"`
	LastError      string     `json:"last_error,omitempty"`
	ResponseStatus *int       `json:"response_status,omitempty"`
	DeliveredAt    *time.Time `json:"delivered_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	AssetType      string     `json:"asset_type"`
	AssetKey       string     `json:"asset_key"`
}

type ClaimedAssetIngestDelivery struct {
	ID          int64
	EventID     int64
	HookID      int64
	Attempts    int
	AssetType   string
	Payload     []byte
	Name        string
	URL         string
	Secret      string
	Headers     map[string]string
	TimeoutMS   int
	MaxAttempts int
	Enabled     bool
}

// AssetIngestStore owns hook configuration and the durable event/delivery
// tables. It is shared by the asset write path and the server dispatcher.
type AssetIngestStore struct{ db *DB }

func (d *DB) AssetIngestHooks() *AssetIngestStore { return &AssetIngestStore{db: d} }

func normalizeAssetIngestAssetTypes(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		value := strings.TrimSpace(strings.ToLower(raw))
		if value == "" {
			continue
		}
		if !assetIngestTypes[value] {
			return nil, fmt.Errorf("%w: unsupported asset type %q", ErrAssetIngestHookInvalid, value)
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out, nil
}

func normalizeAssetIngestCompanyIDs(in []int64) ([]int64, error) {
	out := make([]int64, 0, len(in))
	seen := map[int64]bool{}
	for _, id := range in {
		if id <= 0 {
			return nil, fmt.Errorf("%w: company ids must be positive", ErrAssetIngestHookInvalid)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func validAssetIngestHeaderName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}
	return true
}

func normalizeAssetIngestHeaders(in map[string]string) (map[string]string, error) {
	if len(in) > 32 {
		return nil, fmt.Errorf("%w: at most 32 headers are allowed", ErrAssetIngestHookInvalid)
	}
	out := make(map[string]string, len(in))
	for rawName, rawValue := range in {
		name := strings.TrimSpace(rawName)
		value := strings.TrimSpace(rawValue)
		if !validAssetIngestHeaderName(name) {
			return nil, fmt.Errorf("%w: invalid header name %q", ErrAssetIngestHookInvalid, rawName)
		}
		switch strings.ToLower(name) {
		case "host", "content-length", "connection", "transfer-encoding", "upgrade":
			return nil, fmt.Errorf("%w: header %q is managed by Suncrow", ErrAssetIngestHookInvalid, name)
		}
		if len(value) > 1024 || strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("%w: invalid value for header %q", ErrAssetIngestHookInvalid, name)
		}
		out[name] = value
	}
	return out, nil
}

func validateAssetIngestHook(name, rawURL, secret string, headers map[string]string, assetTypes []string, companyIDs []int64, timeoutMS, maxAttempts int) (string, string, map[string]string, []string, []int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", "", nil, nil, nil, fmt.Errorf("%w: name is required (max 100 characters)", ErrAssetIngestHookInvalid)
	}
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", "", nil, nil, nil, fmt.Errorf("%w: url must be an absolute http(s) URL without credentials", ErrAssetIngestHookInvalid)
	}
	if len(rawURL) > 2048 {
		return "", "", nil, nil, nil, fmt.Errorf("%w: url is too long", ErrAssetIngestHookInvalid)
	}
	secret = strings.TrimSpace(secret)
	if len(secret) > 512 {
		return "", "", nil, nil, nil, fmt.Errorf("%w: secret is too long", ErrAssetIngestHookInvalid)
	}
	headers, err = normalizeAssetIngestHeaders(headers)
	if err != nil {
		return "", "", nil, nil, nil, err
	}
	assetTypes, err = normalizeAssetIngestAssetTypes(assetTypes)
	if err != nil {
		return "", "", nil, nil, nil, err
	}
	companyIDs, err = normalizeAssetIngestCompanyIDs(companyIDs)
	if err != nil {
		return "", "", nil, nil, nil, err
	}
	if timeoutMS == 0 {
		timeoutMS = 10000
	}
	if timeoutMS < 1000 || timeoutMS > 60000 {
		return "", "", nil, nil, nil, fmt.Errorf("%w: timeout_ms must be between 1000 and 60000", ErrAssetIngestHookInvalid)
	}
	if maxAttempts == 0 {
		maxAttempts = 5
	}
	if maxAttempts < 1 || maxAttempts > 20 {
		return "", "", nil, nil, nil, fmt.Errorf("%w: max_attempts must be between 1 and 20", ErrAssetIngestHookInvalid)
	}
	return name, rawURL, headers, assetTypes, companyIDs, nil
}

func (s *AssetIngestStore) CreateHook(name, rawURL, secret string, headers map[string]string, assetTypes []string, companyIDs []int64, timeoutMS, maxAttempts int, enabled bool, createdBy string) (*AssetIngestHook, error) {
	secret = strings.TrimSpace(secret)
	name, rawURL, headers, assetTypes, companyIDs, err := validateAssetIngestHook(name, rawURL, secret, headers, assetTypes, companyIDs, timeoutMS, maxAttempts)
	if err != nil {
		return nil, err
	}
	if timeoutMS == 0 {
		timeoutMS = 10000
	}
	if maxAttempts == 0 {
		maxAttempts = 5
	}
	sealedSecret, err := sealSecret(colAssetIngestHookSecret, secret)
	if err != nil {
		return nil, err
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return nil, err
	}
	sealedHeaders, err := sealSecret(colAssetIngestHookHeaders, string(headersJSON))
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.db.QueryRow(`
INSERT INTO asset_ingest_hooks(name,enabled,url,secret,headers,asset_types,company_ids,timeout_ms,max_attempts,created_by)
VALUES($1,$2,$3,$4,$5::jsonb,$6::text[],$7::bigint[],$8,$9,$10)
RETURNING id`,
		name, enabled, rawURL, sealedSecret, sealedHeaders,
		marshalStringArray(assetTypes), marshalInt64Array(companyIDs), timeoutMS, maxAttempts, strings.TrimSpace(createdBy)).
		Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "uq_asset_ingest_hooks_name") {
			return nil, fmt.Errorf("%w: a hook with this name already exists", ErrAssetIngestHookInvalid)
		}
		return nil, err
	}
	return s.GetHook(id)
}

func (s *AssetIngestStore) UpdateHook(id int64, upd AssetIngestHookUpdate) (*AssetIngestHook, error) {
	var (
		name        string
		enabled     bool
		rawURL      string
		sealedSec   string
		sealedHead  string
		typesRaw    []byte
		idsRaw      []byte
		assetTypes  []string
		companyIDs  []int64
		timeoutMS   int
		maxAttempts int
	)
	err := s.db.QueryRow(`
SELECT name,enabled,url,secret,headers,asset_types,company_ids,timeout_ms,max_attempts
FROM asset_ingest_hooks WHERE id=$1`, id).
		Scan(&name, &enabled, &rawURL, &sealedSec, &sealedHead, &typesRaw, &idsRaw, &timeoutMS, &maxAttempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetIngestHookMissing
	}
	if err != nil {
		return nil, err
	}
	if len(typesRaw) > 0 {
		assetTypes = parsePGTextArray(string(typesRaw))
	}
	if len(idsRaw) > 0 {
		companyIDs = parsePGInt64Array(string(idsRaw))
	}
	secret, err := openSecret(colAssetIngestHookSecret, sealedSec)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{}
	plainHeaders, err := openSecret(colAssetIngestHookHeaders, sealedHead)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(plainHeaders) != "" {
		if err := json.Unmarshal([]byte(plainHeaders), &headers); err != nil {
			return nil, fmt.Errorf("%w: stored headers are unreadable", ErrAssetIngestHookInvalid)
		}
	}
	if upd.Name != nil {
		name = *upd.Name
	}
	if upd.Enabled != nil {
		enabled = *upd.Enabled
	}
	if upd.URL != nil {
		rawURL = *upd.URL
	}
	if upd.Secret != nil {
		secret = strings.TrimSpace(*upd.Secret)
	}
	if upd.Headers != nil {
		headers = *upd.Headers
	}
	if upd.AssetTypes != nil {
		assetTypes = *upd.AssetTypes
	}
	if upd.CompanyIDs != nil {
		companyIDs = *upd.CompanyIDs
	}
	if upd.TimeoutMS != nil {
		timeoutMS = *upd.TimeoutMS
	}
	if upd.MaxAttempts != nil {
		maxAttempts = *upd.MaxAttempts
	}
	name, rawURL, headers, assetTypes, companyIDs, err = validateAssetIngestHook(name, rawURL, secret, headers, assetTypes, companyIDs, timeoutMS, maxAttempts)
	if err != nil {
		return nil, err
	}
	sealedSecret, err := sealSecret(colAssetIngestHookSecret, secret)
	if err != nil {
		return nil, err
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return nil, err
	}
	sealedHeaders, err := sealSecret(colAssetIngestHookHeaders, string(headersJSON))
	if err != nil {
		return nil, err
	}
	_, err = s.db.Exec(`
UPDATE asset_ingest_hooks SET
    name=$2, enabled=$3, url=$4, secret=$5, headers=$6::jsonb,
    asset_types=$7::text[], company_ids=$8::bigint[],
    timeout_ms=$9, max_attempts=$10
WHERE id=$1`,
		id, name, enabled, rawURL, sealedSecret, sealedHeaders,
		marshalStringArray(assetTypes), marshalInt64Array(companyIDs), timeoutMS, maxAttempts)
	if err != nil {
		if strings.Contains(err.Error(), "uq_asset_ingest_hooks_name") {
			return nil, fmt.Errorf("%w: a hook with this name already exists", ErrAssetIngestHookInvalid)
		}
		return nil, err
	}
	return s.GetHook(id)
}

func (s *AssetIngestStore) SetHookEnabled(id int64, enabled bool) (*AssetIngestHook, error) {
	res, err := s.db.Exec(`UPDATE asset_ingest_hooks SET enabled=$2 WHERE id=$1`, id, enabled)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrAssetIngestHookMissing
	}
	return s.GetHook(id)
}

func (s *AssetIngestStore) DeleteHook(id int64) error {
	res, err := s.db.Exec(`DELETE FROM asset_ingest_hooks WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAssetIngestHookMissing
	}
	return nil
}

const assetIngestHookCols = `h.id,h.name,h.enabled,h.url,
       (h.secret <> '') AS has_secret,
       (h.headers <> '{}'::jsonb) AS has_headers,
       h.asset_types,h.company_ids,h.timeout_ms,h.max_attempts,
       h.created_by,h.created_at,h.updated_at,h.last_success_at,h.last_error,h.last_error_at,
       (SELECT count(*) FROM asset_ingest_deliveries d WHERE d.hook_id=h.id AND d.state IN ('pending','sending')),
       (SELECT count(*) FROM asset_ingest_deliveries d WHERE d.hook_id=h.id AND d.state='delivered'),
       (SELECT count(*) FROM asset_ingest_deliveries d WHERE d.hook_id=h.id AND d.state='failed')`

func scanAssetIngestHook(sc interface{ Scan(...any) error }) (*AssetIngestHook, error) {
	var (
		out         AssetIngestHook
		typesRaw    []byte
		idsRaw      []byte
		lastSuccess sql.NullTime
		lastErrAt   sql.NullTime
	)
	err := sc.Scan(&out.ID, &out.Name, &out.Enabled, &out.URL, &out.HasSecret, &out.HasHeaders,
		&typesRaw, &idsRaw, &out.TimeoutMS, &out.MaxAttempts,
		&out.CreatedBy, &out.CreatedAt, &out.UpdatedAt, &lastSuccess, &out.LastError, &lastErrAt,
		&out.Pending, &out.Delivered, &out.Failed)
	if err != nil {
		return nil, err
	}
	if lastSuccess.Valid {
		out.LastSuccessAt = &lastSuccess.Time
	}
	if lastErrAt.Valid {
		out.LastErrorAt = &lastErrAt.Time
	}
	if out.AssetTypes == nil {
		out.AssetTypes = []string{}
	}
	if out.CompanyIDs == nil {
		out.CompanyIDs = []int64{}
	}
	if len(typesRaw) > 0 {
		out.AssetTypes = parsePGTextArray(string(typesRaw))
	}
	if len(idsRaw) > 0 {
		out.CompanyIDs = parsePGInt64Array(string(idsRaw))
	}
	return &out, nil
}

func (s *AssetIngestStore) ListHooks() ([]*AssetIngestHook, error) {
	rows, err := s.db.Query(`SELECT ` + assetIngestHookCols + ` FROM asset_ingest_hooks h ORDER BY h.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AssetIngestHook{}
	for rows.Next() {
		hook, err := scanAssetIngestHook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, hook)
	}
	return out, rows.Err()
}

func (s *AssetIngestStore) GetHook(id int64) (*AssetIngestHook, error) {
	hook, err := scanAssetIngestHook(s.db.QueryRow(`SELECT `+assetIngestHookCols+` FROM asset_ingest_hooks h WHERE h.id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetIngestHookMissing
	}
	return hook, err
}

// GetHookConfig returns the decrypted dispatch configuration for one hook.
func (s *AssetIngestStore) GetHookConfig(id int64) (*AssetIngestHookConfig, error) {
	var (
		out        AssetIngestHookConfig
		sealedSec  string
		sealedHead string
	)
	err := s.db.QueryRow(`
SELECT id,name,url,secret,headers,timeout_ms,max_attempts
FROM asset_ingest_hooks WHERE id=$1`, id).
		Scan(&out.ID, &out.Name, &out.URL, &sealedSec, &sealedHead, &out.TimeoutMS, &out.MaxAttempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetIngestHookMissing
	}
	if err != nil {
		return nil, err
	}
	out.Secret, err = openSecret(colAssetIngestHookSecret, sealedSec)
	if err != nil {
		return nil, err
	}
	out.Headers, err = openAssetIngestHeaders(sealedHead)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func openAssetIngestHeaders(sealed string) (map[string]string, error) {
	plain, err := openSecret(colAssetIngestHookHeaders, sealed)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if strings.TrimSpace(plain) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(plain), &out); err != nil {
		return nil, fmt.Errorf("%w: stored headers are unreadable", ErrAssetIngestHookInvalid)
	}
	return out, nil
}

// EnqueueTx records one durable event for a newly inserted asset. Hook
// bookkeeping is best-effort: a savepoint isolates any failure so the asset
// write can still commit.
func (s *AssetIngestStore) EnqueueTx(tx *sql.Tx, assetID int64) bool {
	if s == nil || s.db == nil || tx == nil || assetID <= 0 {
		return false
	}
	ctx := context.Background()
	if _, err := tx.ExecContext(ctx, `SAVEPOINT asset_ingest_event`); err != nil {
		slog.Error("[asset-ingest] create savepoint", "asset", assetID, "err", err)
		return false
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO asset_ingest_events(asset_id,asset_type,company_id,payload)
SELECT id,type,company_id,jsonb_build_object(
    'id', id,
    'type', type,
    'company_id', company_id,
    'domain', domain,
    'root_domain', root_domain,
    'ip', ip,
    'port', port,
    'url', url,
    'method', method,
    'service_type', service_type,
    'service_name', service_name,
    'bundle_id', bundle_id,
    'app_name', app_name,
    'category', category,
    'record_type', record_type,
    'record_value', record_value,
    'status_code', status_code,
    'page_title', page_title,
    'technologies', technologies,
    'first_seen', first_seen,
    'last_seen', last_seen
)
FROM assets WHERE id=$1
ON CONFLICT (asset_id) DO NOTHING`, assetID)
	if err != nil {
		slog.Error("[asset-ingest] enqueue event (asset write unaffected)", "asset", assetID, "err", err)
		if _, rbErr := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT asset_ingest_event`); rbErr != nil {
			slog.Error("[asset-ingest] rollback savepoint", "asset", assetID, "err", rbErr)
		}
		return false
	}
	if _, err := tx.ExecContext(ctx, `RELEASE SAVEPOINT asset_ingest_event`); err != nil {
		slog.Error("[asset-ingest] release savepoint", "asset", assetID, "err", err)
	}
	return true
}

// Fanout marks pending events as dispatched and creates one delivery per
// matching enabled hook.
func (s *AssetIngestStore) Fanout(ctx context.Context, limit int) (events, deliveries int, err error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	err = s.db.QueryRowContext(ctx, `
WITH pending AS (
    SELECT id, asset_type, company_id
    FROM asset_ingest_events
    WHERE NOT fanned_out
    ORDER BY id
    LIMIT $1
    FOR UPDATE SKIP LOCKED
), matched AS (
    INSERT INTO asset_ingest_deliveries(event_id,hook_id)
    SELECT p.id,h.id
    FROM pending p
    JOIN asset_ingest_hooks h ON h.enabled
      AND (cardinality(h.asset_types)=0 OR p.asset_type = ANY(h.asset_types))
      AND (cardinality(h.company_ids)=0 OR (p.company_id IS NOT NULL AND p.company_id = ANY(h.company_ids)))
    ON CONFLICT (event_id,hook_id) DO NOTHING
    RETURNING event_id
), marked AS (
    UPDATE asset_ingest_events e SET fanned_out=true
    FROM pending p WHERE e.id=p.id
    RETURNING e.id
)
SELECT (SELECT count(*) FROM marked), (SELECT count(*) FROM matched)`, limit).Scan(&events, &deliveries)
	return events, deliveries, err
}

// ClaimDue moves due deliveries to the sending lease state and returns the
// payload plus hook configuration needed for one HTTP attempt.
func (s *AssetIngestStore) ClaimDue(ctx context.Context, limit int) ([]ClaimedAssetIngestDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
WITH due AS (
    SELECT id
    FROM asset_ingest_deliveries
    WHERE state IN ('pending','sending') AND next_attempt_at <= now()
    ORDER BY next_attempt_at, id
    LIMIT $1
    FOR UPDATE SKIP LOCKED
), claimed AS (
    UPDATE asset_ingest_deliveries d
    SET state='sending',
        attempts=d.attempts+1,
        next_attempt_at=now() + interval '120 seconds'
    FROM due WHERE d.id=due.id
    RETURNING d.id,d.event_id,d.hook_id,d.attempts
)
SELECT c.id,c.event_id,c.hook_id,c.attempts,e.asset_type,e.payload,
       h.name,h.url,h.secret,h.headers,h.timeout_ms,h.max_attempts,h.enabled
FROM claimed c
JOIN asset_ingest_events e ON e.id=c.event_id
JOIN asset_ingest_hooks h ON h.id=c.hook_id
ORDER BY c.id`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ClaimedAssetIngestDelivery{}
	for rows.Next() {
		var (
			item       ClaimedAssetIngestDelivery
			headersRaw []byte
		)
		if err := rows.Scan(&item.ID, &item.EventID, &item.HookID, &item.Attempts, &item.AssetType, &item.Payload,
			&item.Name, &item.URL, &item.Secret, &headersRaw, &item.TimeoutMS, &item.MaxAttempts, &item.Enabled); err != nil {
			return nil, err
		}
		item.Secret, err = openSecret(colAssetIngestHookSecret, item.Secret)
		if err != nil {
			return nil, err
		}
		item.Headers, err = openAssetIngestHeaders(string(headersRaw))
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// FinishDelivery records one attempt outcome. A failed attempt is rescheduled
// with exponential backoff until max_attempts is reached.
func (s *AssetIngestStore) FinishDelivery(ctx context.Context, id int64, success bool, responseStatus int, errMsg string, maxAttempts int) error {
	if success {
		if _, err := s.db.ExecContext(ctx, `
UPDATE asset_ingest_deliveries
SET state='delivered', delivered_at=now(), last_error='', response_status=NULLIF($2,0)
WHERE id=$1`, id, responseStatus); err != nil {
			return err
		}
		_, err := s.db.ExecContext(ctx, `
UPDATE asset_ingest_hooks h SET last_success_at=now(), last_error='', last_error_at=NULL
FROM asset_ingest_deliveries d WHERE d.id=$1 AND d.hook_id=h.id`, id)
		return err
	}
	var attempts int
	if err := s.db.QueryRowContext(ctx, `SELECT attempts FROM asset_ingest_deliveries WHERE id=$1`, id).Scan(&attempts); err != nil {
		return err
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	state := "pending"
	if attempts >= maxAttempts {
		state = "failed"
	}
	backoff := time.Duration(30*(1<<min(attempts-1, 6))) * time.Second
	if backoff > 30*time.Minute {
		backoff = 30 * time.Minute
	}
	if _, err := s.db.ExecContext(ctx, `
UPDATE asset_ingest_deliveries
SET state=$2, last_error=$3, response_status=NULLIF($4,0),
    next_attempt_at=now() + make_interval(secs => $5)
WHERE id=$1`, id, state, truncateRunes(errMsg, 2000), responseStatus, backoff.Seconds()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE asset_ingest_hooks h SET last_error=$2, last_error_at=now()
FROM asset_ingest_deliveries d WHERE d.id=$1 AND d.hook_id=h.id`, id, truncateRunes(errMsg, 2000))
	return err
}

func (s *AssetIngestStore) MarkDeliveryFailed(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE asset_ingest_deliveries SET state='failed', last_error=$2 WHERE id=$1`, id, truncateRunes(reason, 2000))
	return err
}

func (s *AssetIngestStore) ListDeliveries(hookID int64, limit int) ([]AssetIngestDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(`
SELECT d.id,d.event_id,d.hook_id,d.state,d.attempts,d.next_attempt_at,d.last_error,
       d.response_status,d.delivered_at,d.created_at,e.asset_type,
       COALESCE(e.payload->>'domain', e.payload->>'ip', e.payload->>'url',
                e.payload->>'bundle_id', e.payload->>'app_name', '')
FROM asset_ingest_deliveries d
JOIN asset_ingest_events e ON e.id=d.event_id
WHERE d.hook_id=$1
ORDER BY d.id DESC
LIMIT $2`, hookID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetIngestDelivery{}
	for rows.Next() {
		var (
			item       AssetIngestDelivery
			status     sql.NullInt64
			delivered  sql.NullTime
			lastErr    string
			nextAt     time.Time
			createdAt  time.Time
			assetType  string
			assetKey   string
			deliveryID int64
			eventID    int64
			hookIDVal  int64
			state      string
			attempts   int
		)
		if err := rows.Scan(&deliveryID, &eventID, &hookIDVal, &state, &attempts, &nextAt, &lastErr,
			&status, &delivered, &createdAt, &assetType, &assetKey); err != nil {
			return nil, err
		}
		item = AssetIngestDelivery{
			ID: deliveryID, EventID: eventID, HookID: hookIDVal, State: state, Attempts: attempts,
			NextAttemptAt: nextAt, LastError: lastErr, CreatedAt: createdAt,
			AssetType: assetType, AssetKey: assetKey,
		}
		if status.Valid {
			n := int(status.Int64)
			item.ResponseStatus = &n
		}
		if delivered.Valid {
			item.DeliveredAt = &delivered.Time
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Retention deletes old events (and their deliveries via cascade).
func (s *AssetIngestStore) Retention(ctx context.Context, days int) error {
	if days <= 0 {
		days = 30
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM asset_ingest_events WHERE created_at < now() - make_interval(days => $1)`, days)
	return err
}

func marshalInt64Array(values []int64) string {
	if len(values) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, fmt.Sprintf("%d", value))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// parsePGTextArray parses PostgreSQL's text[] literal. The pgx database/sql
// driver returns array columns as "{a,b}", not a JSON array.
func parsePGTextArray(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return []string{}
	}
	if strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}") {
		raw = raw[1 : len(raw)-1]
	}
	if raw == "" {
		return []string{}
	}
	out := []string{}
	var current strings.Builder
	quoted := false
	escaped := false
	for _, r := range raw {
		switch {
		case escaped:
			current.WriteRune(r)
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			out = append(out, strings.TrimSpace(current.String()))
			current.Reset()
		default:
			current.WriteRune(r)
		}
	}
	out = append(out, strings.TrimSpace(current.String()))
	return out
}

func parsePGInt64Array(raw string) []int64 {
	values := parsePGTextArray(raw)
	out := make([]int64, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		n, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			out = append(out, n)
		}
	}
	return out
}
