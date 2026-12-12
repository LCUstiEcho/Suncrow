package ingest

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/scan/edge"
)

// fingerprintxResult mirrors the JSON emitted by fingerprintx v1.1.x. The
// older v1.0 output used "service" instead of "protocol" and stored the
// version inside metadata, so both shapes are accepted.
type fingerprintxResult struct {
	Host      string          `json:"host"`
	IP        string          `json:"ip"`
	Port      int             `json:"port"`
	Protocol  string          `json:"protocol"`
	Service   string          `json:"service"`
	Transport string          `json:"transport"`
	TLS       bool            `json:"tls"`
	Version   string          `json:"version"`
	Metadata  json.RawMessage `json:"metadata"`
}

func (s *Result) addFingerprintx(line []byte) {
	if s.full() {
		return
	}
	var r fingerprintxResult
	if json.Unmarshal(line, &r) != nil {
		s.Skipped++
		return
	}
	protocol := token(strings.ToLower(firstNonEmpty(r.Protocol, r.Service)))
	if protocol == "" || protocol == "unknown" || r.Port <= 0 || r.Port > 65535 {
		s.Skipped++
		return
	}
	ip := Host(r.IP)
	host := Host(r.Host)
	if ip == "" {
		ip = Host(r.Host)
	}
	if ip == "" {
		s.Skipped++
		return
	}
	transport := strings.ToLower(strings.TrimSpace(r.Transport))
	if transport != "udp" {
		transport = "tcp"
	}
	meta := map[string]any{}
	if len(r.Metadata) > 0 {
		_ = json.Unmarshal(r.Metadata, &meta)
	}

	product, version := splitProductVersion(firstNonEmpty(
		fingerprintText(r.Version), fxString(meta, "version")))
	serverProduct, serverVersion := splitProductVersion(fxResponseHeader(meta, "Server"))
	if product == "" {
		product = serverProduct
	}
	if version == "" {
		version = serverVersion
	}
	if product == "" {
		product = fingerprintText(fxString(meta, "product"))
	}
	technologies := fingerprintList(fxStrings(meta, "technologies"))
	cpes := fingerprintList(fxStrings(meta, "cpes"))
	if len(cpes) == 0 {
		cpes = fingerprintList(fxStrings(meta, "cpe"))
	}
	statusCode := fxInt(meta, "statusCode")

	s.Events++
	s.Ports++
	s.hosts[ip] = true
	if host != "" && net.ParseIP(host) == nil {
		s.hosts[host] = true
	}

	base := Asset{
		Type: "service", IP: ip, Port: r.Port, Proto: transport,
		ServiceName: protocol, ServiceProduct: product, ServiceVersion: version, ServiceCPE: cpes,
		Technologies: technologies, WebServer: fxResponseHeader(meta, "Server"),
	}
	base.ApplyMatchInputs(fxHeaderValues(meta), "")
	edgeEvidence := edge.Inspect(base.ResponseHeaders, technologies, "", statusCode)
	applyEdgeEvidence(&base, edgeEvidence)
	if statusCode > 0 {
		base.StatusCode = &statusCode
	}
	scheme := ""
	switch protocol {
	case "http":
		scheme = "http"
	case "https", "http2":
		scheme = "https"
	}
	if scheme != "" {
		targetHost := host
		if targetHost == "" {
			targetHost = ip
		}
		rawURL := scheme + "://" + net.JoinHostPort(targetHost, strconv.Itoa(r.Port))
		if u, _ := URL(rawURL); u != "" {
			base.URL = u
			s.urls[u] = true
			s.note("urls", u)
		}
	} else if host != "" && net.ParseIP(host) == nil {
		base.Domain = host
	}
	s.Assets = append(s.Assets, base)
	s.Assets = append(s.Assets, Asset{
		Type: "ip", IP: ip,
		OpenPorts: []PortService{{Port: r.Port, Protocol: transport, Service: protocol}},
	})

	portLabel := net.JoinHostPort(firstNonEmpty(host, ip), strconv.Itoa(r.Port))
	s.note("ports", portLabel+" "+protocol)
	s.note("services", portLabel+" "+protocol+" "+firstNonEmpty(product, version))
	detail := map[string]any{
		"host": host, "ip": ip, "port": r.Port, "protocol": protocol,
		"transport": transport, "tls": r.TLS, "product": product, "version": version,
		"status": fxString(meta, "status"), "status_code": statusCode,
		"technologies": technologies, "cpes": cpes, "edge": edgeEvidence,
	}
	label := protocol
	if version != "" {
		label += " " + version
	} else if product != "" {
		label += " " + product
	}
	s.fact("fingerprintx: "+portLabel+" identified "+label, detail)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// splitProductVersion separates strings such as "nginx/1.25.3" or
// "SimpleHTTP/0.6 Python/3.10.6" into a product and version. A bare numeric
// value is a version, a bare word is a product.
func splitProductVersion(raw string) (product, version string) {
	raw = fingerprintText(raw)
	if raw == "" {
		return "", ""
	}
	if i := strings.Index(raw, "/"); i > 0 {
		return fingerprintText(raw[:i]), fingerprintText(raw[i+1:])
	}
	if raw[0] >= '0' && raw[0] <= '9' {
		return "", raw
	}
	return raw, ""
}

func fxString(meta map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := meta[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func fxStrings(meta map[string]any, keys ...string) []string {
	var out []string
	for _, key := range keys {
		switch value := meta[key].(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				out = append(out, value)
			}
		case []any:
			for _, item := range value {
				if text, ok := item.(string); ok {
					out = append(out, text)
				}
			}
		case []string:
			out = append(out, value...)
		}
	}
	return out
}

func fxInt(meta map[string]any, keys ...string) int {
	for _, key := range keys {
		switch value := meta[key].(type) {
		case float64:
			return int(value)
		case int:
			return value
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				return n
			}
		}
	}
	return 0
}

// fxResponseHeader returns the first value of an HTTP response header.
func fxResponseHeader(meta map[string]any, name string) string {
	headers, ok := meta["responseHeaders"].(map[string]any)
	if !ok {
		return ""
	}
	for key, value := range headers {
		if !strings.EqualFold(key, name) {
			continue
		}
		switch values := value.(type) {
		case []any:
			if len(values) > 0 {
				if text, ok := values[0].(string); ok {
					return text
				}
			}
		case string:
			return values
		}
	}
	return ""
}

func fxHeaderValues(meta map[string]any) map[string][]string {
	headers, ok := meta["responseHeaders"].(map[string]any)
	if !ok || len(headers) == 0 {
		return nil
	}
	out := make(map[string][]string, len(headers))
	for key, value := range headers {
		switch values := value.(type) {
		case []any:
			for _, item := range values {
				if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
					out[key] = append(out[key], strings.TrimSpace(text))
				}
			}
		case []string:
			out[key] = append(out[key], values...)
		case string:
			if text := strings.TrimSpace(values); text != "" {
				out[key] = append(out[key], text)
			}
		}
	}
	return out
}
