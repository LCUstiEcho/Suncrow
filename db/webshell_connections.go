package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrWebShellConnectionInvalid  = errors.New("invalid WebShell connection")
	ErrWebShellConnectionNotFound = errors.New("WebShell connection not found")
	ErrTaskEgressDisabled         = errors.New("task egress is disabled")
)

const webshellSecretMaxBytes = 64 << 10

var webshellSensitiveQueryKeys = map[string]bool{
	"pass": true, "pwd": true, "password": true, "token": true,
	"key": true, "secret": true, "api_key": true, "apikey": true,
	"auth": true, "authorization": true,
}

// WebShellConnection is the masked panel view. URL query values and the
// secret bundle are never returned.
type WebShellConnection struct {
	ID                int64      `json:"id"`
	CompanyID         int64      `json:"company_id"`
	CompanyName       string     `json:"company_name,omitempty"`
	AssetID           *int64     `json:"asset_id,omitempty"`
	AssetLabel        string     `json:"asset_label,omitempty"`
	Transport         string     `json:"transport"`
	Name              string     `json:"name"`
	URL               string     `json:"url"`
	ShellType         string     `json:"shell_type"`
	AuthParam         string     `json:"auth_param"`
	CmdParam          string     `json:"cmd_param"`
	SecretSet         bool       `json:"secret_set"`
	Encoding          string     `json:"encoding"`
	TargetOS          string     `json:"target_os"`
	CWD               string     `json:"cwd"`
	TLSMode           string     `json:"tls_mode"`
	TLSFingerprint    string     `json:"tls_fingerprint,omitempty"`
	AllowUnlistedPort bool       `json:"allow_unlisted_port"`
	Status            string     `json:"status"`
	LastError         string     `json:"last_error"`
	LastProbeAt       *time.Time `json:"last_probe_at,omitempty"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	RevokedBy         string     `json:"revoked_by,omitempty"`
	CreatedBy         string     `json:"created_by"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type WebShellConnectionInput struct {
	CompanyID         int64
	AssetID           int64
	Transport         string
	Name              string
	URL               string
	ShellType         string
	AuthParam         string
	CmdParam          string
	Secret            json.RawMessage
	Encoding          string
	TargetOS          string
	CWD               string
	TLSMode           string
	TLSFingerprint    string
	AllowUnlistedPort bool
}

type WebShellConnectionUpdate struct {
	AssetID           *int64
	Transport         *string
	Name              *string
	URL               *string
	ShellType         *string
	AuthParam         *string
	CmdParam          *string
	Secret            json.RawMessage
	Encoding          *string
	TargetOS          *string
	CWD               *string
	TLSMode           *string
	TLSFingerprint    *string
	AllowUnlistedPort *bool
}

type WebShellConnectionFilter struct {
	ID        int64
	CompanyID int64
	Status    string
	Query     string
}

type webshellTarget struct {
	URL  string
	Host string
	Port int
}

func normalizeWebshellTarget(raw string) (webshellTarget, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 {
		return webshellTarget{}, fmt.Errorf("%w: URL is required", ErrWebShellConnectionInvalid)
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return webshellTarget{}, fmt.Errorf("%w: URL contains control characters", ErrWebShellConnectionInvalid)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return webshellTarget{}, fmt.Errorf("%w: %v", ErrWebShellConnectionInvalid, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return webshellTarget{}, fmt.Errorf("%w: URL scheme must be http or https", ErrWebShellConnectionInvalid)
	}
	if u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return webshellTarget{}, fmt.Errorf("%w: URL must have a host and no userinfo/fragment", ErrWebShellConnectionInvalid)
	}
	for key := range u.Query() {
		if webshellSensitiveQueryKeys[strings.ToLower(key)] {
			return webshellTarget{}, fmt.Errorf("%w: secret query parameter %q is not allowed; use the secret field", ErrWebShellConnectionInvalid, key)
		}
	}
	port := 0
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return webshellTarget{}, fmt.Errorf("%w: invalid port", ErrWebShellConnectionInvalid)
		}
		port = n
	} else if scheme == "https" {
		port = 443
	} else {
		port = 80
	}
	return webshellTarget{URL: raw, Host: normalizeTargetHost(u.Hostname()), Port: port}, nil
}

func normalizeWebshellName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 128 {
		return "", fmt.Errorf("%w: name is required and must be <= 128 bytes", ErrWebShellConnectionInvalid)
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("%w: name contains control characters", ErrWebShellConnectionInvalid)
	}
	return name, nil
}

func normalizeWebshellChoice(field, value string, allowed ...string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", fmt.Errorf("%w: %s is required", ErrWebShellConnectionInvalid, field)
	}
	for _, v := range allowed {
		if value == v {
			return value, nil
		}
	}
	return "", fmt.Errorf("%w: invalid %s", ErrWebShellConnectionInvalid, field)
}

func normalizeWebshellTLS(rawURL, mode, fingerprint string) (string, string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "verify"
	}
	if u, err := url.Parse(rawURL); err == nil && strings.EqualFold(u.Scheme, "http") {
		if mode != "verify" {
			return "", "", fmt.Errorf("%w: TLS mode does not apply to http URLs", ErrWebShellConnectionInvalid)
		}
		return "verify", "", nil
	}
	if mode != "verify" && mode != "pinned" && mode != "insecure" {
		return "", "", fmt.Errorf("%w: tls_mode must be verify, pinned or insecure", ErrWebShellConnectionInvalid)
	}
	fingerprint = strings.TrimSpace(fingerprint)
	if mode == "pinned" && fingerprint == "" {
		return "", "", fmt.Errorf("%w: pinned TLS requires a fingerprint", ErrWebShellConnectionInvalid)
	}
	if mode == "insecure" {
		fingerprint = ""
	}
	if len(fingerprint) > 512 {
		return "", "", fmt.Errorf("%w: tls fingerprint is too long", ErrWebShellConnectionInvalid)
	}
	return mode, fingerprint, nil
}

func sealWebshellSecret(raw json.RawMessage) (string, error) {
	clean, err := normalizeAccessSecret(raw, webshellSecretMaxBytes)
	if err != nil {
		return "", err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(clean, &obj); err != nil {
		return "", fmt.Errorf("%w: %v", ErrWebShellConnectionInvalid, err)
	}
	if headers, ok := obj["headers"]; ok {
		var h map[string]string
		if err := json.Unmarshal(headers, &h); err != nil {
			return "", fmt.Errorf("%w: headers must be an object of string values", ErrWebShellConnectionInvalid)
		}
		for name, value := range h {
			if strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) ||
				strings.ContainsFunc(value, func(r rune) bool { return r == '\r' || r == '\n' || r == 0 }) {
				return "", fmt.Errorf("%w: header contains control characters", ErrWebShellConnectionInvalid)
			}
		}
	}
	if cookies, ok := obj["cookies"]; ok {
		var value string
		if err := json.Unmarshal(cookies, &value); err == nil && strings.ContainsAny(value, "\r\n\x00") {
			return "", fmt.Errorf("%w: cookies contain control characters", ErrWebShellConnectionInvalid)
		}
	}
	return sealSecret(colWebshellSecret, string(clean))
}

func (d *DB) ListWebShellConnections(ctx context.Context, f WebShellConnectionFilter) ([]*WebShellConnection, error) {
	args := []any{}
	where := []string{"1=1"}
	if f.ID > 0 {
		args = append(args, f.ID)
		where = append(where, fmt.Sprintf("w.id=$%d", len(args)))
	}
	if f.CompanyID > 0 {
		args = append(args, f.CompanyID)
		where = append(where, fmt.Sprintf("w.company_id=$%d", len(args)))
	}
	switch strings.TrimSpace(f.Status) {
	case "":
	case "unverified", "online", "offline", "revoked":
		args = append(args, strings.TrimSpace(f.Status))
		where = append(where, fmt.Sprintf("w.status=$%d", len(args)))
	default:
		return nil, fmt.Errorf("%w: unknown status filter", ErrWebShellConnectionInvalid)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+strings.ToLower(q)+"%")
		where = append(where, fmt.Sprintf(`(lower(w.name) LIKE $%d OR lower(w.url) LIKE $%d)`, len(args), len(args)))
	}
	rows, err := d.QueryContext(ctx, `
SELECT w.id, w.company_id, COALESCE(c.name,''), w.asset_id,
       COALESCE(NULLIF(a.domain,''), NULLIF(a.ip,''), NULLIF(a.url,''), NULLIF(a.app_name,''), ''),
       w.transport, w.name, w.url, w.shell_type, w.auth_param, w.cmd_param,
       w.secret <> '{}'::jsonb, w.encoding, w.target_os, w.cwd,
       w.tls_mode, w.tls_fingerprint, w.allow_unlisted_port,
       w.status, w.last_error, w.last_probe_at, w.last_used_at,
       w.revoked_at, w.revoked_by, w.created_by, w.created_at, w.updated_at
FROM webshell_connections w
LEFT JOIN companies c ON c.id=w.company_id
LEFT JOIN assets a ON a.id=w.asset_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY w.company_id, lower(w.name), w.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*WebShellConnection{}
	for rows.Next() {
		item, err := scanWebShellConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanWebShellConnection(rows *sql.Rows) (*WebShellConnection, error) {
	var c WebShellConnection
	var assetID sql.NullInt64
	var assetLabel string
	var probe, used, revoked sql.NullTime
	if err := rows.Scan(
		&c.ID, &c.CompanyID, &c.CompanyName, &assetID, &assetLabel,
		&c.Transport, &c.Name, &c.URL, &c.ShellType, &c.AuthParam, &c.CmdParam,
		&c.SecretSet, &c.Encoding, &c.TargetOS, &c.CWD,
		&c.TLSMode, &c.TLSFingerprint, &c.AllowUnlistedPort,
		&c.Status, &c.LastError, &probe, &used,
		&revoked, &c.RevokedBy, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if assetID.Valid {
		id := assetID.Int64
		c.AssetID = &id
		c.AssetLabel = assetLabel
	}
	if probe.Valid {
		t := probe.Time
		c.LastProbeAt = &t
	}
	if used.Valid {
		t := used.Time
		c.LastUsedAt = &t
	}
	if revoked.Valid {
		t := revoked.Time
		c.RevokedAt = &t
	}
	return &c, nil
}

func (d *DB) GetWebShellConnection(ctx context.Context, id int64) (*WebShellConnection, error) {
	if id <= 0 {
		return nil, ErrWebShellConnectionNotFound
	}
	list, err := d.ListWebShellConnections(ctx, WebShellConnectionFilter{ID: id})
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		if item.ID == id {
			return item, nil
		}
	}
	return nil, ErrWebShellConnectionNotFound
}

func (d *DB) CreateWebShellConnection(ctx context.Context, in WebShellConnectionInput, actor string, taskEgressEnabled bool) (*WebShellConnection, error) {
	if in.CompanyID <= 0 {
		return nil, fmt.Errorf("%w: company_id is required", ErrWebShellConnectionInvalid)
	}
	name, err := normalizeWebshellName(in.Name)
	if err != nil {
		return nil, err
	}
	target, err := normalizeWebshellTarget(in.URL)
	if err != nil {
		return nil, err
	}
	transport, err := normalizeWebshellChoice("transport", in.Transport, "direct", "task_egress")
	if err != nil {
		return nil, err
	}
	if transport == "task_egress" && !taskEgressEnabled {
		return nil, ErrTaskEgressDisabled
	}
	shellType, err := normalizeWebshellChoice("shell_type", in.ShellType, "php", "asp", "aspx", "jsp", "custom")
	if err != nil {
		return nil, err
	}
	encoding, err := normalizeWebshellChoice("encoding", defaultString(in.Encoding, "auto"), "auto", "utf-8", "gbk", "gb18030")
	if err != nil {
		return nil, err
	}
	targetOS, err := normalizeWebshellChoice("target_os", defaultString(in.TargetOS, "auto"), "auto", "linux", "windows")
	if err != nil {
		return nil, err
	}
	tlsMode, fingerprint, err := normalizeWebshellTLS(target.URL, in.TLSMode, in.TLSFingerprint)
	if err != nil {
		return nil, err
	}
	if err := d.validateConnectionAsset(ctx, in.CompanyID, in.AssetID, target, in.AllowUnlistedPort); err != nil {
		return nil, err
	}
	secret, err := sealWebshellSecret(in.Secret)
	if err != nil {
		return nil, err
	}
	authParam := defaultString(in.AuthParam, "pass")
	cmdParam := defaultString(in.CmdParam, "cmd")
	if !validFormParamName(authParam) || !validFormParamName(cmdParam) {
		return nil, fmt.Errorf("%w: auth_param/cmd_param must be valid form field names", ErrWebShellConnectionInvalid)
	}
	var asset any
	if in.AssetID > 0 {
		asset = in.AssetID
	}
	var id int64
	err = d.QueryRowContext(ctx, `
INSERT INTO webshell_connections
    (company_id, asset_id, transport, name, url, shell_type, auth_param, cmd_param,
     secret, encoding, target_os, cwd, tls_mode, tls_fingerprint,
     allow_unlisted_port, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12,$13,$14,$15,$16)
RETURNING id`, in.CompanyID, asset, transport, name, target.URL, shellType,
		authParam, cmdParam, secret, encoding, targetOS, strings.TrimSpace(in.CWD),
		tlsMode, fingerprint, in.AllowUnlistedPort, strings.TrimSpace(actor)).Scan(&id)
	if isUniqueViolation(err) {
		return nil, fmt.Errorf("%w: a connection with this name already exists in the company", ErrWebShellConnectionInvalid)
	}
	if err != nil {
		return nil, err
	}
	return d.GetWebShellConnection(ctx, id)
}

func validFormParamName(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for i, r := range value {
		if i == 0 {
			if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
				return false
			}
			continue
		}
		if !(r == '_' || r == '.' || r == '-' ||
			r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
			return false
		}
	}
	return true
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func (d *DB) validateConnectionAsset(ctx context.Context, companyID, assetID int64, target webshellTarget, allowUnlisted bool) error {
	if assetID <= 0 {
		return nil
	}
	owner, err := d.AssetCompany(assetID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: asset %d does not exist", ErrWebShellConnectionInvalid, assetID)
		}
		return err
	}
	if owner != companyID {
		return fmt.Errorf("%w: asset belongs to company %d, not %d", ErrWebShellConnectionInvalid, owner, companyID)
	}
	ok, err := d.AssetMatchesTarget(assetID, target.Host, target.Port, allowUnlisted)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s:%d does not belong to asset %d", ErrAccessTargetMismatch, target.Host, target.Port, assetID)
	}
	return nil
}

func (d *DB) UpdateWebShellConnection(ctx context.Context, id int64, in WebShellConnectionUpdate, taskEgressEnabled bool) (*WebShellConnection, error) {
	current, err := d.GetWebShellConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status == "revoked" {
		return nil, fmt.Errorf("%w: connection is revoked", ErrWebShellConnectionInvalid)
	}
	assetID := int64(0)
	if current.AssetID != nil {
		assetID = *current.AssetID
	}
	if in.AssetID != nil {
		assetID = *in.AssetID
	}
	name := current.Name
	if in.Name != nil {
		if name, err = normalizeWebshellName(*in.Name); err != nil {
			return nil, err
		}
	}
	rawURL := current.URL
	if in.URL != nil {
		rawURL = *in.URL
	}
	target, err := normalizeWebshellTarget(rawURL)
	if err != nil {
		return nil, err
	}
	transport := current.Transport
	transportChanged := in.Transport != nil && *in.Transport != current.Transport
	if in.Transport != nil {
		transport = *in.Transport
	}
	transport, err = normalizeWebshellChoice("transport", transport, "direct", "task_egress")
	if err != nil {
		return nil, err
	}
	if transport == "task_egress" && !taskEgressEnabled && (current.Transport != "task_egress" || transportChanged) {
		return nil, ErrTaskEgressDisabled
	}
	shellType := current.ShellType
	if in.ShellType != nil {
		shellType, err = normalizeWebshellChoice("shell_type", *in.ShellType, "php", "asp", "aspx", "jsp", "custom")
		if err != nil {
			return nil, err
		}
	}
	encoding := current.Encoding
	if in.Encoding != nil {
		encoding, err = normalizeWebshellChoice("encoding", *in.Encoding, "auto", "utf-8", "gbk", "gb18030")
		if err != nil {
			return nil, err
		}
	}
	targetOS := current.TargetOS
	if in.TargetOS != nil {
		targetOS, err = normalizeWebshellChoice("target_os", *in.TargetOS, "auto", "linux", "windows")
		if err != nil {
			return nil, err
		}
	}
	tlsMode := current.TLSMode
	if in.TLSMode != nil {
		tlsMode = *in.TLSMode
	}
	fingerprint := current.TLSFingerprint
	if in.TLSFingerprint != nil {
		fingerprint = *in.TLSFingerprint
	}
	if tlsMode, fingerprint, err = normalizeWebshellTLS(target.URL, tlsMode, fingerprint); err != nil {
		return nil, err
	}
	allowUnlisted := current.AllowUnlistedPort
	if in.AllowUnlistedPort != nil {
		allowUnlisted = *in.AllowUnlistedPort
	}
	if err := d.validateConnectionAsset(ctx, current.CompanyID, assetID, target, allowUnlisted); err != nil {
		return nil, err
	}
	authParam := current.AuthParam
	if in.AuthParam != nil {
		authParam = *in.AuthParam
	}
	cmdParam := current.CmdParam
	if in.CmdParam != nil {
		cmdParam = *in.CmdParam
	}
	if !validFormParamName(authParam) || !validFormParamName(cmdParam) {
		return nil, fmt.Errorf("%w: auth_param/cmd_param must be valid form field names", ErrWebShellConnectionInvalid)
	}
	cwd := current.CWD
	if in.CWD != nil {
		cwd = strings.TrimSpace(*in.CWD)
	}
	var secret any
	if len(in.Secret) > 0 {
		if secret, err = sealWebshellSecret(in.Secret); err != nil {
			return nil, err
		}
	}
	materialChanged := rawURL != current.URL || assetID != int64OrZero(current.AssetID) ||
		transport != current.Transport || tlsMode != current.TLSMode ||
		fingerprint != current.TLSFingerprint || allowUnlisted != current.AllowUnlistedPort
	var asset any
	if assetID > 0 {
		asset = assetID
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
UPDATE webshell_connections
SET asset_id=$2, transport=$3, name=$4, url=$5, shell_type=$6,
    auth_param=$7, cmd_param=$8, secret=COALESCE($9::jsonb, secret),
    encoding=$10, target_os=$11, cwd=$12, tls_mode=$13, tls_fingerprint=$14,
    allow_unlisted_port=$15,
    status=CASE WHEN $16 THEN 'unverified' ELSE status END,
    last_error=CASE WHEN $16 THEN '' ELSE last_error END
WHERE id=$1`, id, asset, transport, name, target.URL, shellType,
		authParam, cmdParam, secret, encoding, targetOS, cwd, tlsMode, fingerprint,
		allowUnlisted, materialChanged)
	if isUniqueViolation(err) {
		return nil, fmt.Errorf("%w: a connection with this name already exists in the company", ErrWebShellConnectionInvalid)
	}
	if err != nil {
		return nil, err
	}
	if materialChanged {
		if _, err := tx.ExecContext(ctx, `
UPDATE postex_sessions SET status='closed', closed_at=now()
WHERE webshell_connection_id=$1 AND status NOT IN ('closed','killed')`, id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE postex_actions a SET status='denied', finished_at=now(), error='WebShell connection changed'
FROM postex_sessions s
WHERE a.session_id=s.id AND s.webshell_connection_id=$1
  AND a.status IN ('awaiting_approval','queued','dispatching')`, id); err != nil {
			return nil, err
		}
		if err := denyPendingApprovalsForScopeTx(ctx, tx, "connection", id, "WebShell connection changed"); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetWebShellConnection(ctx, id)
}

func int64OrZero(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func (d *DB) RevokeWebShellConnection(ctx context.Context, id int64, actor string) (*WebShellConnection, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	tag, err := tx.ExecContext(ctx, `
UPDATE webshell_connections
SET status='revoked', revoked_at=now(), revoked_by=$2
WHERE id=$1 AND status<>'revoked'`, id, strings.TrimSpace(actor))
	if err != nil {
		return nil, err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		if _, err := d.GetWebShellConnection(ctx, id); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: connection is already revoked", ErrWebShellConnectionInvalid)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE postex_sessions SET status='closed', closed_at=now()
WHERE webshell_connection_id=$1 AND status NOT IN ('closed','killed')`, id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE postex_actions a SET status='denied', finished_at=now(), error='WebShell connection revoked'
FROM postex_sessions s
WHERE a.session_id=s.id AND s.webshell_connection_id=$1
  AND a.status IN ('awaiting_approval','queued','dispatching')`, id); err != nil {
		return nil, err
	}
	if err := denyPendingApprovalsForScopeTx(ctx, tx, "connection", id, "WebShell connection revoked"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetWebShellConnection(ctx, id)
}
