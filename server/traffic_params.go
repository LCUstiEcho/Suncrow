package server

import (
	"encoding/json"
	"fmt"
	"mime"
	"mime/multipart"
	"net/url"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	trafficParamBodyLimit = 64 << 10
	trafficParamMaxCount  = 50
)

func requestCanCarryBody(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// trafficRequestBodyParams extracts form fields or top-level JSON keys from a
// recorded raw HTTP request. It is best-effort: truncated bodies, unsupported
// content types and malformed payloads simply yield no parameters.
func trafficRequestBodyParams(raw string) []map[string]any {
	head, body, ok := splitRawRequest(raw)
	if !ok || strings.TrimSpace(body) == "" {
		return nil
	}
	if len(body) > trafficParamBodyLimit {
		body = body[:trafficParamBodyLimit]
	}
	contentType := rawRequestContentType(head)
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	}
	switch {
	case mediaType == "application/x-www-form-urlencoded":
		return formParams(body)
	case mediaType == "multipart/form-data":
		return multipartParams(body, params["boundary"])
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		return jsonParams(body)
	}
	return nil
}

// splitRawRequest returns the head and body of a request captured by the
// recording proxy. The recorder joins lines with "\n"; legacy on-disk files may
// still use CRLF, so both separators are accepted.
func splitRawRequest(raw string) (head, body string, ok bool) {
	lf := strings.Index(raw, "\n\n")
	crlf := strings.Index(raw, "\r\n\r\n")
	switch {
	case lf < 0 && crlf < 0:
		return raw, "", false
	case crlf >= 0 && (lf < 0 || crlf < lf):
		return raw[:crlf], raw[crlf+4:], true
	default:
		return raw[:lf], raw[lf+2:], true
	}
}

func rawRequestContentType(head string) string {
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		name, value, found := strings.Cut(line, ":")
		if found && strings.EqualFold(strings.TrimSpace(name), "Content-Type") {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func formParams(body string) []map[string]any {
	values, err := url.ParseQuery(body)
	if err != nil && len(values) == 0 {
		return nil
	}
	params := make([]map[string]any, 0, len(values))
	for name, entries := range values {
		if len(params) >= trafficParamMaxCount {
			break
		}
		value := ""
		if len(entries) > 0 {
			value = entries[0]
		}
		params = append(params, paramEntry("form", name, value, "string"))
	}
	return params
}

func jsonParams(body string) []map[string]any {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		return nil
	}
	params := make([]map[string]any, 0, len(decoded))
	for name, value := range decoded {
		if len(params) >= trafficParamMaxCount {
			break
		}
		switch typed := value.(type) {
		case string:
			params = append(params, paramEntry("body", name, typed, "string"))
		case float64, bool:
			params = append(params, paramEntry("body", name, fmt.Sprint(typed), "string"))
		case nil:
			params = append(params, paramEntry("body", name, "", "null"))
		default:
			encoded, err := json.Marshal(typed)
			if err != nil {
				continue
			}
			params = append(params, paramEntry("body", name, string(encoded), "json"))
		}
	}
	return params
}

func multipartParams(body, boundary string) []map[string]any {
	if boundary == "" {
		return nil
	}
	reader := multipart.NewReader(strings.NewReader(body), boundary)
	params := make([]map[string]any, 0, 8)
	for len(params) < trafficParamMaxCount {
		part, err := reader.NextPart()
		if err != nil {
			break
		}
		name := part.FormName()
		if name == "" || part.FileName() != "" {
			_ = part.Close()
			continue
		}
		buf := make([]byte, 512)
		n, _ := part.Read(buf)
		_ = part.Close()
		params = append(params, paramEntry("form", name, string(buf[:n]), "string"))
	}
	return params
}

func paramEntry(location, name, value, valueType string) map[string]any {
	return map[string]any{
		"location": location,
		"name":     name,
		"value":    db.MaskParamValueIfSensitive(name, value),
		"type":     valueType,
	}
}
