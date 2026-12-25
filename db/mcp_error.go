package db

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	mcpTextURLRe      = regexp.MustCompile(`(?i)\b(?:https?|wss?)://[^\s"'<>]+`)
	mcpTextSecretRe   = regexp.MustCompile(`(?i)\b(token|api[_-]?key|apikey|key|secret|password|passwd|sig|signature|auth|authorization|access[_-]?token|session|sid)=([^&\s"'<>]+)`)
	mcpTextMaxRunes   = 240
	mcpTextMaxURLRune = 120
)

// SanitizeMCPConnectError turns a stored/raw MCP connect error into bounded
// text safe to store and show: URL credentials, query/fragment (a common place
// for tokens) and credential-looking key=value pairs are redacted, control
// characters become spaces, and the result is capped. The text is still
// untrusted third-party content; callers must not treat it as instructions.
func SanitizeMCPConnectError(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "connect failed"
	}
	s = mcpTextURLRe.ReplaceAllStringFunc(s, redactMCPURL)
	s = mcpTextSecretRe.ReplaceAllString(s, "${1}=[redacted]")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > mcpTextMaxRunes {
		s = string(r[:mcpTextMaxRunes]) + "…"
	}
	return s
}

// redactMCPURL keeps scheme, host and path of a URL found in an error string,
// dropping userinfo, query and fragment. Unparseable URLs are fully hidden.
func redactMCPURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "[redacted-url]"
	}
	out := u.Scheme + "://" + u.Host + u.EscapedPath()
	if r := []rune(out); len(r) > mcpTextMaxURLRune {
		out = string(r[:mcpTextMaxURLRune]) + "…"
	}
	return out
}
