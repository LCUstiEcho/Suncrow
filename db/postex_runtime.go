package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// WebShellSecret is the decrypted runtime bundle. It never crosses the API
// boundary; only the postex transport reads it.
type WebShellSecret struct {
	Password string            `json:"password"`
	Cookies  string            `json:"cookies"`
	Headers  map[string]string `json:"headers"`
}

// Target derives the host and port of a connection URL. The pair is the action
// target and must match the bound asset.
func (c *WebShellConnection) Target() (string, int, error) {
	if c == nil {
		return "", 0, ErrWebShellConnectionNotFound
	}
	t, err := normalizeWebshellTarget(c.URL)
	if err != nil {
		return "", 0, err
	}
	return t.Host, t.Port, nil
}

// WebShellConnectionSecret returns the decrypted secret of one connection.
func (d *DB) WebShellConnectionSecret(ctx context.Context, id int64) (*WebShellSecret, error) {
	var raw string
	err := d.QueryRowContext(ctx, `SELECT secret::text FROM webshell_connections WHERE id=$1`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrWebShellConnectionNotFound
	}
	if err != nil {
		return nil, err
	}
	plain, err := openSecret(colWebshellSecret, raw)
	if err != nil {
		return nil, err
	}
	var out WebShellSecret
	if strings.TrimSpace(plain) == "" || plain == "{}" {
		return &out, nil
	}
	if err := json.Unmarshal([]byte(plain), &out); err != nil {
		return nil, fmt.Errorf("%w: decode secret: %v", ErrAccessSecretInvalid, err)
	}
	if out.Headers == nil {
		out.Headers = map[string]string{}
	}
	return &out, nil
}

// SaveWebShellRuntime persists the cookie jar and, when known, the OS and cwd
// observed by a probe. Only the service calls it, under the connection lock.
func (d *DB) SaveWebShellRuntime(ctx context.Context, id int64, cookies, cwd, targetOS string) error {
	secret, err := d.WebShellConnectionSecret(ctx, id)
	if err != nil {
		return err
	}
	if cookies != "" {
		secret.Cookies = cookies
	}
	raw, err := json.Marshal(secret)
	if err != nil {
		return err
	}
	sealed, err := sealWebshellSecret(raw)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, `
UPDATE webshell_connections
SET secret=$2::jsonb,
    cwd=CASE WHEN $3 <> '' THEN $3 ELSE cwd END,
    target_os=CASE WHEN $4 <> '' THEN $4 ELSE target_os END,
    updated_at=now()
WHERE id=$1`, id, sealed, strings.TrimSpace(cwd), strings.TrimSpace(targetOS))
	return err
}

// MarkWebShellProbe records the outcome of a probe without touching the
// secret. lastError is already redacted by the caller.
func (d *DB) MarkWebShellProbe(ctx context.Context, id int64, status, targetOS, lastError string) error {
	_, err := d.ExecContext(ctx, `
UPDATE webshell_connections
SET status=$2,
    target_os=CASE WHEN $3 <> '' THEN $3 ELSE target_os END,
    last_probe_at=now(),
    last_error=$4,
    updated_at=now()
WHERE id=$1`, id, status, strings.TrimSpace(targetOS), strings.TrimSpace(lastError))
	return err
}

// ParseWebShellCookies turns a Cookie header value into a jar map.
func ParseWebShellCookies(raw string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(raw, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || name == "" {
			continue
		}
		out[name] = value
	}
	return out
}

// FormatWebShellCookies renders a jar map as a Cookie header value.
func FormatWebShellCookies(jar map[string]string) string {
	if len(jar) == 0 {
		return ""
	}
	parts := make([]string, 0, len(jar))
	for name, value := range jar {
		parts = append(parts, name+"="+value)
	}
	return strings.Join(parts, "; ")
}

// CaptureWebShellCookies merges Set-Cookie headers into an existing jar string.
func CaptureWebShellCookies(existing string, headers http.Header) string {
	jar := ParseWebShellCookies(existing)
	for _, line := range headers.Values("Set-Cookie") {
		cookie := (&http.Response{Header: http.Header{"Set-Cookie": []string{line}}}).Cookies()
		for _, c := range cookie {
			if c.MaxAge < 0 {
				delete(jar, c.Name)
				continue
			}
			jar[c.Name] = c.Value
		}
	}
	return FormatWebShellCookies(jar)
}
