package scan

import (
	"bytes"
	"strings"
)

// NormalizeWordlist returns scanner-ready newline-delimited entries. It strips
// a UTF-8 BOM, trims each line, drops blank and comment lines, and removes
// duplicates while preserving order. FFUF otherwise treats a leading "#" as a
// path and DNS tools can turn comments into bogus labels.
func NormalizeWordlist(body []byte) []byte {
	body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	seen := map[string]bool{}
	out := make([]string, 0, bytes.Count(body, []byte{'\n'})+1)
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	if len(out) == 0 {
		return nil
	}
	return []byte(strings.Join(out, "\n") + "\n")
}
