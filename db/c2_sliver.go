package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

var (
	ErrC2ProviderInvalid  = errors.New("invalid C2 provider")
	ErrC2ProviderNotFound = errors.New("C2 provider not found")
	ErrC2ProviderDisabled = errors.New("C2 provider is disabled")
	ErrC2ProviderEnabled  = errors.New("C2 provider is not disabled")
)

// C2Provider is the masked panel view of one external Sliver server. The
// credential bundle is never included.
type C2Provider struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	CompanyID      int64      `json:"company_id"`
	CompanyName    string     `json:"company_name,omitempty"`
	Endpoint       string     `json:"endpoint"`
	CredentialSet  bool       `json:"credential_set"`
	TLSMode        string     `json:"tls_mode"`
	TLSFingerprint string     `json:"tls_fingerprint,omitempty"`
	Status         string     `json:"status"`
	LastError      string     `json:"last_error"`
	Version        string     `json:"version"`
	LastCheckedAt  *time.Time `json:"last_checked_at,omitempty"`
	LastSyncedAt   *time.Time `json:"last_synced_at,omitempty"`
	SessionCount   int64      `json:"session_count"`
	CreatedBy      string     `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type C2ProviderInput struct {
	Name           string
	CompanyID      int64
	Endpoint       string
	TLSMode        string
	TLSFingerprint string
	Credential     json.RawMessage
}

type C2ProviderUpdate struct {
	Name           *string
	Endpoint       *string
	TLSMode        *string
	TLSFingerprint *string
	Credential     json.RawMessage
}

type C2ProviderFilter struct {
	ID        int64
	CompanyID int64
	Status    string
	Query     string
}

func normalizeC2Endpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return "", fmt.Errorf("%w: endpoint is required", ErrC2ProviderInvalid)
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("%w: endpoint contains control characters", ErrC2ProviderInvalid)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrC2ProviderInvalid, err)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: endpoint must not carry userinfo, query or fragment", ErrC2ProviderInvalid)
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "grpc+tls":
		if u.Hostname() == "" || u.Port() == "" {
			return "", fmt.Errorf("%w: endpoint must be scheme://host:port", ErrC2ProviderInvalid)
		}
		if u.Path != "" && u.Path != "/" {
			return "", fmt.Errorf("%w: endpoint path is not allowed", ErrC2ProviderInvalid)
		}
	case "unix":
		if u.Host != "" || !strings.HasPrefix(u.Path, "/") {
			return "", fmt.Errorf("%w: unix endpoint must be unix:///absolute/path", ErrC2ProviderInvalid)
		}
	default:
		return "", fmt.Errorf("%w: scheme must be https, grpc+tls or unix", ErrC2ProviderInvalid)
	}
	return raw, nil
}

func normalizeC2ProviderName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 128 {
		return "", fmt.Errorf("%w: name is required and must be <= 128 bytes", ErrC2ProviderInvalid)
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("%w: name contains control characters", ErrC2ProviderInvalid)
	}
	return name, nil
}

func normalizeC2TLS(mode, fingerprint string) (string, string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "verify"
	}
	if mode != "verify" && mode != "pinned" {
		return "", "", fmt.Errorf("%w: tls_mode must be verify or pinned", ErrC2ProviderInvalid)
	}
	fingerprint = strings.TrimSpace(fingerprint)
	if mode == "pinned" && fingerprint == "" {
		return "", "", fmt.Errorf("%w: pinned TLS requires a fingerprint", ErrC2ProviderInvalid)
	}
	if len(fingerprint) > 512 {
		return "", "", fmt.Errorf("%w: tls fingerprint is too long", ErrC2ProviderInvalid)
	}
	return mode, fingerprint, nil
}

func sealC2Credential(raw json.RawMessage) (string, error) {
	clean, err := normalizeAccessSecret(raw, 256<<10)
	if err != nil {
		return "", err
	}
	if string(clean) != "{}" {
		var credential C2Credential
		if err := json.Unmarshal(clean, &credential); err != nil {
			return "", fmt.Errorf("%w: credential must be a JSON object", ErrC2ProviderInvalid)
		}
		if strings.TrimSpace(credential.Cert) == "" ||
			strings.TrimSpace(credential.Key) == "" ||
			strings.TrimSpace(credential.CA) == "" ||
			strings.TrimSpace(credential.Token) == "" {
			return "", fmt.Errorf("%w: credential requires cert, key, ca and operator token", ErrC2ProviderInvalid)
		}
	}
	return sealSecret(colC2Credential, string(clean))
}

func (d *DB) ListC2Providers(ctx context.Context, f C2ProviderFilter) ([]*C2Provider, error) {
	args := []any{}
	where := []string{"1=1"}
	if f.ID > 0 {
		args = append(args, f.ID)
		where = append(where, fmt.Sprintf("p.id=$%d", len(args)))
	}
	if f.CompanyID > 0 {
		args = append(args, f.CompanyID)
		where = append(where, fmt.Sprintf("p.company_id=$%d", len(args)))
	}
	switch strings.TrimSpace(f.Status) {
	case "":
	case "unknown", "healthy", "degraded", "disabled":
		args = append(args, strings.TrimSpace(f.Status))
		where = append(where, fmt.Sprintf("p.status=$%d", len(args)))
	default:
		return nil, fmt.Errorf("%w: unknown status filter", ErrC2ProviderInvalid)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+strings.ToLower(q)+"%")
		where = append(where, fmt.Sprintf(`(lower(p.name) LIKE $%d OR lower(p.endpoint) LIKE $%d)`, len(args), len(args)))
	}
	rows, err := d.QueryContext(ctx, `
SELECT p.id, p.name, p.kind, p.company_id, COALESCE(c.name,''), p.endpoint,
       p.credential <> '{}'::jsonb, p.tls_mode, p.tls_fingerprint,
       p.status, p.last_error, p.version, p.last_checked_at, p.last_synced_at,
       (SELECT count(*) FROM postex_sessions s WHERE s.c2_provider_id=p.id),
       p.created_by, p.created_at, p.updated_at
FROM c2_providers p
LEFT JOIN companies c ON c.id=p.company_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY p.company_id, lower(p.name), p.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*C2Provider{}
	for rows.Next() {
		p, err := scanC2Provider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanC2Provider(rows *sql.Rows) (*C2Provider, error) {
	var p C2Provider
	var checked, synced sql.NullTime
	if err := rows.Scan(
		&p.ID, &p.Name, &p.Kind, &p.CompanyID, &p.CompanyName, &p.Endpoint,
		&p.CredentialSet, &p.TLSMode, &p.TLSFingerprint,
		&p.Status, &p.LastError, &p.Version, &checked, &synced,
		&p.SessionCount, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if checked.Valid {
		t := checked.Time
		p.LastCheckedAt = &t
	}
	if synced.Valid {
		t := synced.Time
		p.LastSyncedAt = &t
	}
	return &p, nil
}

func (d *DB) GetC2Provider(ctx context.Context, id int64) (*C2Provider, error) {
	if id <= 0 {
		return nil, ErrC2ProviderNotFound
	}
	list, err := d.ListC2Providers(ctx, C2ProviderFilter{ID: id})
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, ErrC2ProviderNotFound
}

func (d *DB) CreateC2Provider(ctx context.Context, in C2ProviderInput, actor string) (*C2Provider, error) {
	if in.CompanyID <= 0 {
		return nil, fmt.Errorf("%w: company_id is required", ErrC2ProviderInvalid)
	}
	name, err := normalizeC2ProviderName(in.Name)
	if err != nil {
		return nil, err
	}
	endpoint, err := normalizeC2Endpoint(in.Endpoint)
	if err != nil {
		return nil, err
	}
	tlsMode, fingerprint, err := normalizeC2TLS(in.TLSMode, in.TLSFingerprint)
	if err != nil {
		return nil, err
	}
	credential, err := sealC2Credential(in.Credential)
	if err != nil {
		return nil, err
	}
	var id int64
	err = d.QueryRowContext(ctx, `
INSERT INTO c2_providers
    (name, kind, company_id, endpoint, credential, tls_mode, tls_fingerprint, created_by)
VALUES ($1,'sliver',$2,$3,$4::jsonb,$5,$6,$7)
RETURNING id`, name, in.CompanyID, endpoint, credential, tlsMode, fingerprint, strings.TrimSpace(actor)).Scan(&id)
	if isUniqueViolation(err) {
		return nil, fmt.Errorf("%w: a C2 server with this name already exists in the company", ErrC2ProviderInvalid)
	}
	if err != nil {
		return nil, err
	}
	return d.GetC2Provider(ctx, id)
}

func (d *DB) UpdateC2Provider(ctx context.Context, id int64, in C2ProviderUpdate) (*C2Provider, error) {
	current, err := d.GetC2Provider(ctx, id)
	if err != nil {
		return nil, err
	}
	name := current.Name
	if in.Name != nil {
		if name, err = normalizeC2ProviderName(*in.Name); err != nil {
			return nil, err
		}
	}
	endpoint := current.Endpoint
	if in.Endpoint != nil {
		if endpoint, err = normalizeC2Endpoint(*in.Endpoint); err != nil {
			return nil, err
		}
	}
	tlsMode := current.TLSMode
	fingerprint := current.TLSFingerprint
	if in.TLSMode != nil {
		tlsMode = *in.TLSMode
	}
	if in.TLSFingerprint != nil {
		fingerprint = *in.TLSFingerprint
	}
	if tlsMode, fingerprint, err = normalizeC2TLS(tlsMode, fingerprint); err != nil {
		return nil, err
	}
	var credential any
	if len(in.Credential) > 0 {
		if credential, err = sealC2Credential(in.Credential); err != nil {
			return nil, err
		}
	}
	trustChanged := endpoint != current.Endpoint || tlsMode != current.TLSMode ||
		fingerprint != current.TLSFingerprint || credential != nil
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	tag, err := tx.ExecContext(ctx, `
UPDATE c2_providers
SET name=$2, endpoint=$3, tls_mode=$4, tls_fingerprint=$5,
    credential=COALESCE($6::jsonb, credential),
    status=CASE WHEN $7::boolean AND status<>'disabled' THEN 'degraded' ELSE status END,
    last_error=CASE WHEN $7::boolean AND status<>'disabled' THEN '' ELSE last_error END
WHERE id=$1`, id, name, endpoint, tlsMode, fingerprint, credential, trustChanged)
	if isUniqueViolation(err) {
		return nil, fmt.Errorf("%w: a C2 server with this name already exists in the company", ErrC2ProviderInvalid)
	}
	if err != nil {
		return nil, err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		return nil, ErrC2ProviderNotFound
	}
	if trustChanged {
		if _, err := tx.ExecContext(ctx, `
UPDATE postex_sessions SET status='offline'
WHERE c2_provider_id=$1 AND status IN ('active','idle','stale')`, id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE postex_actions a SET status='denied', finished_at=now(), error='provider configuration changed'
FROM postex_sessions s
WHERE a.session_id=s.id AND s.c2_provider_id=$1
  AND a.status IN ('awaiting_approval','queued','dispatching')`, id); err != nil {
			return nil, err
		}
		if err := denyPendingApprovalsForScopeTx(ctx, tx, "provider", id, "provider configuration changed"); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetC2Provider(ctx, id)
}

func (d *DB) DisableC2Provider(ctx context.Context, id int64) (*C2Provider, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	tag, err := tx.ExecContext(ctx, `UPDATE c2_providers SET status='disabled' WHERE id=$1`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		return nil, ErrC2ProviderNotFound
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE postex_sessions SET status='offline'
WHERE c2_provider_id=$1 AND status IN ('active','idle','stale')`, id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE postex_actions a SET status='denied', finished_at=now(), error='C2 provider disabled'
FROM postex_sessions s
WHERE a.session_id=s.id AND s.c2_provider_id=$1
  AND a.status IN ('awaiting_approval','queued','dispatching')`, id); err != nil {
		return nil, err
	}
	if err := denyPendingApprovalsForScopeTx(ctx, tx, "provider", id, "C2 provider disabled"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetC2Provider(ctx, id)
}

func (d *DB) EnableC2Provider(ctx context.Context, id int64) (*C2Provider, error) {
	tag, err := d.ExecContext(ctx, `
UPDATE c2_providers SET status='unknown'
WHERE id=$1 AND status='disabled'`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		if _, err := d.GetC2Provider(ctx, id); err != nil {
			return nil, err
		}
		return nil, ErrC2ProviderEnabled
	}
	return d.GetC2Provider(ctx, id)
}

// SetC2ProviderHealth writes the result of an adapter Test/Sync. It is used by
// the Sliver adapter phase and kept here so the storage contract is stable.
func (d *DB) SetC2ProviderHealth(ctx context.Context, id int64, status, version, lastError string) error {
	if status != "healthy" && status != "degraded" && status != "unknown" {
		return fmt.Errorf("%w: invalid health status", ErrC2ProviderInvalid)
	}
	_, err := d.ExecContext(ctx, `
UPDATE c2_providers
SET status=$2, version=$3, last_error=$4, last_checked_at=now()
WHERE id=$1`, id, status, strings.TrimSpace(version), strings.TrimSpace(lastError))
	return err
}
