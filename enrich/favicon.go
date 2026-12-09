package enrich

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/LCUstiEcho/suncrow/intercept"
)

const faviconMaxBytes = 512 << 10

// fetchFavicon resolves the page's declared icon (or /favicon.ico) and returns
// the signed MMH3 hash used by FOFA/httpx plus the icon URL. It is best-effort:
// a missing icon never fails the HTTP probe.
func (e *Engine) fetchFavicon(ctx context.Context, client *http.Client, pageURL string, body []byte) (string, string) {
	for _, candidate := range faviconCandidates(pageURL, body) {
		hash, err := fetchFaviconHash(ctx, client, candidate)
		if err == nil && hash != "" {
			return hash, candidate
		}
	}
	return "", ""
}

func fetchFaviconHash(ctx context.Context, client *http.Client, iconURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, iconURL, nil)
	if err != nil {
		return "", err
	}
	intercept.ApplyAssessmentUserAgent(req)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("favicon status %d", resp.StatusCode)
	}
	contentType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	ext := strings.ToLower(path.Ext(iconURL))
	if strings.Contains(contentType, "svg") || ext == ".svg" {
		return "", fmt.Errorf("svg favicon is not hashable")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, faviconMaxBytes+1))
	if err != nil {
		return "", err
	}
	if len(body) == 0 || len(body) > faviconMaxBytes {
		return "", fmt.Errorf("favicon size invalid")
	}
	hash := int32(murmur3Sum32(body, 0))
	return strconv.FormatInt(int64(hash), 10), nil
}

func faviconCandidates(pageURL string, body []byte) []string {
	base, err := url.Parse(strings.TrimSpace(pageURL))
	if err != nil || base.Host == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		u, err := url.Parse(raw)
		if err != nil {
			return
		}
		if !u.IsAbs() {
			u = base.ResolveReference(u)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return
		}
		clean := u.String()
		if !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	if doc, err := html.Parse(bytes.NewReader(body)); err == nil {
		walkHTML(doc, func(n *html.Node) {
			if n.Type != html.ElementNode || !strings.EqualFold(n.Data, "link") {
				return
			}
			var rel, href string
			for _, attr := range n.Attr {
				switch strings.ToLower(attr.Key) {
				case "rel":
					rel = strings.ToLower(attr.Val)
				case "href":
					href = attr.Val
				}
			}
			if href == "" {
				return
			}
			for _, token := range strings.Fields(rel) {
				if token == "icon" || token == "shortcut" || token == "apple-touch-icon" {
					add(href)
					break
				}
			}
		})
	}
	return out
}

func walkHTML(n *html.Node, fn func(*html.Node)) {
	if n == nil {
		return
	}
	fn(n)
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		walkHTML(child, fn)
	}
}

// murmur3Sum32 is MurmurHash3 x86 32-bit. httpx and FOFA render the result as a
// signed 32-bit decimal, which is what fetchFaviconHash returns.
func murmur3Sum32(data []byte, seed uint32) uint32 {
	const (
		c1 = 0xcc9e2d51
		c2 = 0x1b873593
	)
	h := seed
	nblocks := len(data) / 4
	for i := 0; i < nblocks; i++ {
		k := uint32(data[i*4]) | uint32(data[i*4+1])<<8 | uint32(data[i*4+2])<<16 | uint32(data[i*4+3])<<24
		k *= c1
		k = k<<15 | k>>17
		k *= c2
		h ^= k
		h = h<<13 | h>>19
		h = h*5 + 0xe6546b64
	}
	var k uint32
	tail := data[nblocks*4:]
	switch len(tail) {
	case 3:
		k ^= uint32(tail[2]) << 16
		fallthrough
	case 2:
		k ^= uint32(tail[1]) << 8
		fallthrough
	case 1:
		k ^= uint32(tail[0])
		k *= c1
		k = k<<15 | k>>17
		k *= c2
		h ^= k
	}
	h ^= uint32(len(data))
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return h
}
