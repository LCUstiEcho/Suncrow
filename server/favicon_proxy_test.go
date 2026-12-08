package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// faviconTestServer points the guarded transport at a local httptest server
// while the URL still looks like a public host, so the handler path (not the
// test plumbing) decides what is fetched.
func faviconTestServer(t *testing.T, h http.Handler) (*Server, *httptest.Server) {
	t.Helper()
	target := httptest.NewServer(h)
	t.Cleanup(target.Close)
	s := &Server{
		modelLookupIP: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		modelDialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, target.Listener.Addr().String())
		},
	}
	return s, target
}

func faviconRequest(rawURL string) *http.Request {
	return httptest.NewRequest(http.MethodGet, "/api/assets/favicon?url="+url.QueryEscape(rawURL), nil)
}

func TestAssetFaviconServesImage(t *testing.T) {
	s, _ := faviconTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nfakepng"))
	}))
	res := httptest.NewRecorder()
	s.assetFavicon(res, faviconRequest("http://icons.test/favicon.png"))

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", res.Code, res.Body.String())
	}
	if got := res.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("content-type = %q, want image/png", got)
	}
	if got := res.Header().Get("Cache-Control"); !strings.Contains(got, "max-age=86400") {
		t.Errorf("cache-control = %q, want a one-day cache", got)
	}
	if got := res.Body.String(); got != "\x89PNG\r\n\x1a\nfakepng" {
		t.Errorf("body = %q", got)
	}
}

func TestAssetFaviconRejectsNonImageAndSVG(t *testing.T) {
	for name, contentType := range map[string]string{
		"html": "text/html; charset=utf-8",
		"svg":  "image/svg+xml",
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := faviconTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", contentType)
				_, _ = w.Write([]byte("<html>not an icon</html>"))
			}))
			res := httptest.NewRecorder()
			s.assetFavicon(res, faviconRequest("http://icons.test/favicon"))
			if res.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404", res.Code)
			}
		})
	}
}

func TestAssetFaviconRejectsOversize(t *testing.T) {
	s, _ := faviconTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(make([]byte, maxFaviconBytes+1))
	}))
	res := httptest.NewRecorder()
	s.assetFavicon(res, faviconRequest("http://icons.test/huge.png"))
	if res.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.Code)
	}
}

func TestAssetFaviconRejectsPrivateTargets(t *testing.T) {
	var hits atomic.Int32
	s, _ := faviconTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	}))
	for _, raw := range []string{
		"http://127.0.0.1/favicon.ico",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
	} {
		res := httptest.NewRecorder()
		s.assetFavicon(res, faviconRequest(raw))
		if res.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", raw, res.Code)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("blocked targets were fetched %d times", hits.Load())
	}
}

func TestAssetFaviconRejectsRedirectToPrivateTarget(t *testing.T) {
	s, _ := faviconTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/favicon.ico", http.StatusFound)
	}))
	res := httptest.NewRecorder()
	s.assetFavicon(res, faviconRequest("http://icons.test/redirect"))
	if res.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.Code)
	}
}

// Clash/Mihomo fake-IP DNS is common on operator hosts. A domain may resolve
// to 198.18.0.0/15 over HTTPS, but a literal fake-IP address must never be
// usable as a target.
func TestFaviconGuardAllowsFakeIPDomainOnly(t *testing.T) {
	s := &Server{
		modelLookupIP: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("198.18.0.76")}, nil
		},
	}
	guard := &modelURLGuard{s: s, trustFakeIP: true}
	if _, err := guard.validateURL(context.Background(), "https://icons.test/favicon.ico", "favicon"); err != nil {
		t.Errorf("fake-IP domain rejected: %v", err)
	}
	if _, err := guard.validateURL(context.Background(), "https://198.18.0.76/favicon.ico", "favicon"); err == nil {
		t.Error("fake-IP literal was allowed")
	}
}
