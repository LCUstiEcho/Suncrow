package assetplane

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var (
	sensitiveAssignmentRE = regexp.MustCompile(`(?i)\b(client_secret|client_assertion|client_assertion_type|access_token|refresh_token|id_token|password|passwd|pwd|secret|token|private_key)\b(\s*[:=]\s*)([^&\s,;"'}]+)`)
	bearerTokenRE         = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._~+/=-]+`)
	pemPrivateKeyRE       = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
)

// RedactSecretPatterns removes credential values and common secret-bearing
// patterns without imposing a length limit. Callers that need to preserve a
// larger payload (for example MCP strings with their own truncation contract)
// should use this helper and truncate themselves.
func RedactSecretPatterns(message string, credentials map[string]string) string {
	if message == "" {
		return ""
	}
	values := make([]string, 0, len(credentials)*2)
	for _, raw := range credentials {
		value := strings.TrimSpace(raw)
		if len(value) < 3 {
			continue
		}
		values = append(values, value)
		if escaped := url.QueryEscape(value); escaped != value && len(escaped) >= 3 {
			values = append(values, escaped)
		}
	}
	sort.Slice(values, func(i, j int) bool {
		return len(values[i]) > len(values[j])
	})
	for _, value := range values {
		message = strings.ReplaceAll(message, value, "[redacted]")
	}
	message = pemPrivateKeyRE.ReplaceAllString(message, "[redacted private key]")
	message = bearerTokenRE.ReplaceAllString(message, "${1}[redacted]")
	message = sensitiveAssignmentRE.ReplaceAllString(message, "${1}${2}[redacted]")
	return message
}

// RedactSecrets removes credential values and common secret-bearing patterns
// from user-visible errors and stored run summaries.
func RedactSecrets(message string, credentials map[string]string) string {
	message = RedactSecretPatterns(message, credentials)
	if len(message) > 2000 {
		message = message[:2000]
	}
	return message
}

// IsSensitiveKey reports whether a map key commonly names a credential or
// secret-bearing field.
func IsSensitiveKey(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	key = strings.ReplaceAll(key, "-", "_")
	switch key {
	case "password", "passwd", "pass", "secret", "secrets",
		"token", "tokens", "access_token", "refresh_token", "id_token",
		"api_key", "apikey", "api_secret", "client_secret",
		"credential", "credentials", "authorization", "cookie", "set_cookie",
		"private_key", "session_key", "session_id", "sessionid", "evidence",
		"hash", "password_hash", "nt_hash", "lm_hash", "ntlm_hash", "ntlm",
		"ticket", "tickets", "tgt", "tgs", "ccache", "kerberos_ticket",
		"credential_blob", "cached_credential", "cached_credentials":
		return true
	}
	return strings.HasSuffix(key, "_password") || strings.HasSuffix(key, "_secret") ||
		strings.HasSuffix(key, "_token") || strings.HasSuffix(key, "_credential") ||
		strings.HasSuffix(key, "_credentials") || strings.Contains(key, "private_key")
}

// RedactValue recursively removes credential-like keys and scrubs secret
// patterns from strings in API and AI-facing values.
func RedactValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if IsSensitiveKey(key) {
				continue
			}
			out[key] = RedactValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = RedactValue(item)
		}
		return out
	case string:
		return RedactSecretPatterns(v, nil)
	default:
		return value
	}
}

// RedactJSONValue converts typed values through JSON before applying the
// recursive redaction rules, so HTTP/MCP responses never expose raw secrets.
func RedactJSONValue(value any) any {
	raw, err := json.Marshal(value)
	if err != nil {
		return value
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return value
	}
	return RedactValue(generic)
}
