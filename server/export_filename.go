package server

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"
)

func exportFilenameSegment(raw string) string {
	var out strings.Builder
	dash := false
	for _, r := range strings.TrimSpace(raw) {
		allowed := unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-' || r == ' '
		if allowed && r != ' ' {
			if r == '-' {
				if dash {
					continue
				}
				dash = true
			} else {
				dash = false
			}
			out.WriteRune(r)
			continue
		}
		if !dash {
			out.WriteByte('-')
			dash = true
		}
	}
	value := strings.Trim(out.String(), "-._")
	runes := []rune(value)
	if len(runes) > 64 {
		value = strings.Trim(string(runes[:64]), "-._")
	}
	return value
}

func exportCompanyLabel(companyID int64, companyName string) string {
	if name := exportFilenameSegment(companyName); name != "" {
		return name
	}
	return fmt.Sprintf("%d", companyID)
}

func asciiExportFilename(name string) string {
	var out strings.Builder
	dash := false
	for _, r := range name {
		allowed := r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-')
		if allowed {
			if r == '-' {
				if dash {
					continue
				}
				dash = true
			} else {
				dash = false
			}
			out.WriteRune(r)
			continue
		}
		if !dash {
			out.WriteByte('-')
			dash = true
		}
	}
	value := strings.Trim(out.String(), "-._")
	if value == "" {
		return "suncrow-export"
	}
	return value
}

func encodeRFC5987(value string) string {
	const allowed = "!#$&+-.^_`|~"
	var out strings.Builder
	for _, b := range []byte(value) {
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
			(b >= '0' && b <= '9') || strings.ContainsRune(allowed, rune(b)) {
			out.WriteByte(b)
			continue
		}
		fmt.Fprintf(&out, "%%%02X", b)
	}
	return out.String()
}

func setExportContentDisposition(w http.ResponseWriter, filename string) {
	fallback := asciiExportFilename(filename)
	encoded := encodeRFC5987(filename)
	if encoded == fallback {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fallback))
		return
	}
	w.Header().Set(
		"Content-Disposition",
		fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", fallback, encoded),
	)
}
