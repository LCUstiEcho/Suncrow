package server

import (
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

// Favicons live on the scanned hosts, but the console CSP keeps img-src on this
// origin (agent and target text must not be able to beacon out through images).
// This endpoint re-reads a favicon server-side and serves it from our origin so
// the console can show real product icons without widening the CSP.
//
// The URL is caller-controlled, so fetching goes through the same dial-time
// address guard as model endpoints: only public addresses, every redirect
// re-validated, no environment proxy.
const (
	maxFaviconBytes = 256 << 10
	faviconTimeout  = 8 * time.Second
)

func (s *Server) assetFavicon(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeErr(w, http.StatusBadRequest, "url required")
		return
	}
	// Reuse the model URL guard's address rules. Fake-IP DNS (Clash/Mihomo) is
	// common on operator workstations; a domain resolving to 198.18.0.0/15 is
	// routed by the host's transparent proxy, so allow that HTTPS case here.
	// IP-literal URLs stay blocked, and the address is re-checked at dial time.
	guard := &modelURLGuard{s: s, trustFakeIP: true}
	u, err := guard.validateURL(r.Context(), raw, "favicon")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "favicon URL is not allowed")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid favicon URL")
		return
	}
	req.Header.Set("Accept", "image/*")
	req.Header.Set("User-Agent", "Suncrow-Favicon/1.0")

	client := &http.Client{
		Timeout:       faviconTimeout,
		Transport:     s.modelTransport(guard, nil),
		CheckRedirect: guard.CheckRedirect,
	}
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, http.StatusNotFound, "favicon unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeErr(w, http.StatusNotFound, "favicon unavailable")
		return
	}
	contentType, ok := faviconContentType(resp.Header.Get("Content-Type"))
	if !ok {
		writeErr(w, http.StatusNotFound, "favicon unavailable")
		return
	}
	if resp.ContentLength > maxFaviconBytes {
		writeErr(w, http.StatusNotFound, "favicon too large")
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFaviconBytes+1))
	if err != nil || len(body) == 0 || len(body) > maxFaviconBytes {
		writeErr(w, http.StatusNotFound, "favicon unavailable")
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(body)
}

// faviconContentType accepts raster icons only. SVG is deliberately excluded:
// it can carry script, and this endpoint is same-origin, so opening one
// directly would run that script in the console's origin.
func faviconContentType(raw string) (string, bool) {
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", false
	}
	mediaType = strings.ToLower(mediaType)
	if mediaType == "image/svg+xml" || !strings.HasPrefix(mediaType, "image/") {
		return "", false
	}
	return mediaType, true
}
