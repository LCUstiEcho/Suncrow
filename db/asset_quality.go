package db

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Asset quality is a gate for data reported by agents and scanners. A value is
// "ok" unless a migration or a future review marks it suspicious; list queries
// hide suspicious rows by default while findings can still resolve their labels.
const (
	AssetQualityOK         = "ok"
	AssetQualitySuspicious = "suspicious"
)

var placeholderAssetValues = map[string]struct{}{
	"-":             {},
	"—":             {},
	"n/a":           {},
	"na":            {},
	"none":          {},
	"null":          {},
	"nil":           {},
	"undefined":     {},
	"unknown":       {},
	"not available": {},
	"placeholder":   {},
	"tbd":           {},
	"待定":            {},
	"暂无":            {},
	"无":             {},
	"未知":            {},
}

var httpMethodRE = regexp.MustCompile(`^[A-Z][A-Z0-9-]{1,15}$`)

func isPlaceholderAssetValue(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.Trim(s, " \t\r\n.:;")
	_, ok := placeholderAssetValues[s]
	return ok
}

// SanitizeAssetText makes free-text asset metadata safe and bounded before it
// reaches the table. Empty and obvious placeholder values become empty strings
// so the UI can render a consistent dash instead of "N/A" or "unknown".
func SanitizeAssetText(raw string, maxRunes int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || isPlaceholderAssetValue(raw) {
		return ""
	}
	var b strings.Builder
	lastSpace := false
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			lastSpace = true
			continue
		}
		lastSpace = false
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if maxRunes <= 0 {
		return clean
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

// SanitizeAssetStringList trims, removes placeholders, de-duplicates and caps a
// list. Technologies, bound domains and similar fields are display metadata, not
// identifiers, so silently dropping junk here is safer than surfacing it.
func SanitizeAssetStringList(items []string, maxItems, maxRunes int) []string {
	if maxItems <= 0 {
		return nil
	}
	out := make([]string, 0, min(len(items), maxItems))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		value := SanitizeAssetText(item, maxRunes)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

// NormalizeAssetDomain validates and normalizes a hostname reported as an asset
// domain. It accepts internal single-label names, but refuses URLs, prose,
// whitespace, paths and control characters that agents often mistake for a host.
func NormalizeAssetDomain(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("domain is required")
	}
	if isPlaceholderAssetValue(raw) {
		return "", fmt.Errorf("invalid domain %q: placeholder value", raw)
	}
	if strings.Contains(raw, "://") {
		return "", fmt.Errorf("invalid domain %q: use a hostname, not a URL", raw)
	}
	domain := DomainKey(raw)
	if domain == "" {
		return "", fmt.Errorf("domain is required")
	}
	if len(domain) > 253 {
		return "", fmt.Errorf("invalid domain %q: exceeds 253 characters", raw)
	}
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", fmt.Errorf("invalid domain %q: empty label", raw)
	}
	if ip := net.ParseIP(domain); ip != nil {
		return ip.String(), nil
	}
	for _, r := range domain {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("invalid domain %q: whitespace is not allowed", raw)
		}
		if r < 0x80 && !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.') {
			return "", fmt.Errorf("invalid domain %q: unsupported character %q", raw, r)
		}
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("invalid domain %q: bad label length", raw)
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", fmt.Errorf("invalid domain %q: a label cannot start or end with '-'", raw)
		}
	}
	return domain, nil
}

// NormalizeAssetURL accepts only absolute HTTP(S) URLs with a host. It refuses
// javascript:, file:, data:, browser pseudo-URLs and placeholder hosts before
// they become service or endpoint rows.
func NormalizeAssetURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("url is required")
	}
	if isPlaceholderAssetValue(raw) {
		return "", fmt.Errorf("invalid url %q: placeholder value", raw)
	}
	if len(raw) > 4096 {
		return "", fmt.Errorf("invalid url: exceeds 4096 characters")
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("invalid url: whitespace is not allowed")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("invalid url %q: scheme must be http or https", raw)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("invalid url %q: missing host", raw)
	}
	if net.ParseIP(host) == nil {
		if _, err := NormalizeAssetDomain(host); err != nil {
			return "", fmt.Errorf("invalid url host: %w", err)
		}
	}
	if p := u.Port(); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return "", fmt.Errorf("invalid url %q: bad port", raw)
		}
	}
	return normalizeURL(raw), nil
}

// NormalizeHTTPMethod normalizes an endpoint method and rejects placeholder or
// prose values. Custom token methods such as M-SEARCH remain valid.
func NormalizeHTTPMethod(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("method is required")
	}
	if isPlaceholderAssetValue(raw) {
		return "", fmt.Errorf("invalid method %q: placeholder value", raw)
	}
	method := strings.ToUpper(raw)
	if !httpMethodRE.MatchString(method) {
		return "", fmt.Errorf("invalid method %q: expected an HTTP method token", raw)
	}
	return method, nil
}

// SanitizeBoundDomains validates each value and drops invalid entries. They are
// secondary metadata on an IP row, so one bad domain should not reject the IP.
func SanitizeBoundDomains(items []string) []string {
	out := make([]string, 0, min(len(items), 100))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		domain, err := NormalizeAssetDomain(item)
		if err != nil {
			continue
		}
		if _, ok := seen[domain]; ok {
			continue
		}
		seen[domain] = struct{}{}
		out = append(out, domain)
		if len(out) >= 100 {
			break
		}
	}
	return out
}

// SanitizePortServices drops invalid ports and placeholders while preserving the
// first service name seen for each (port, protocol) pair.
func SanitizePortServices(items []PortService) []PortService {
	out := make([]PortService, 0, min(len(items), 256))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.Port < 1 || item.Port > 65535 {
			continue
		}
		protocol := strings.ToLower(strings.TrimSpace(item.Protocol))
		if protocol != "udp" {
			protocol = "tcp"
		}
		key := fmt.Sprintf("%d/%s", item.Port, protocol)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, PortService{
			Port:     item.Port,
			Protocol: protocol,
			Service:  SanitizeAssetText(item.Service, 64),
		})
		if len(out) >= 256 {
			break
		}
	}
	return out
}

// CapAssetRecords bounds an append-merged JSONB array without rewriting values.
// Credentials and parameter values must survive byte-for-byte; the cap is only
// there to stop an agent from making a single row unrenderable.
func CapAssetRecords(items []map[string]any, maxItems int) []map[string]any {
	if maxItems <= 0 || len(items) <= maxItems {
		return items
	}
	return items[:maxItems]
}

// ValidateAssetStatusCode keeps obviously impossible response codes out of the
// service list. A nil status remains valid because scanners may not observe one.
func ValidateAssetStatusCode(code *int) error {
	if code == nil {
		return nil
	}
	if *code < 100 || *code > 599 {
		return fmt.Errorf("invalid status_code %d: expected 100-599", *code)
	}
	return nil
}

// ValidateAssetContentLength rejects negative body sizes reported by broken
// parsers.
func ValidateAssetContentLength(length *int64) error {
	if length != nil && *length < 0 {
		return fmt.Errorf("invalid content_length %d: must be >= 0", *length)
	}
	return nil
}
