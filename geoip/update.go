package geoip

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang"
)

const (
	SourceDBIP    = "dbip"
	SourceMaxMind = "maxmind"
	maxDownload   = 256 << 20
)

// UpdateOptions selects the provider and license. MaxMind needs a license
// key; DB-IP Lite is keyless and is the default.
type UpdateOptions struct {
	DataDir        string
	Source         string
	MaxMindLicense string
	Force          bool
	HTTPClient     *http.Client
	Now            time.Time
}

// UpdateResult describes one successful check. Updated is false when the
// downloaded database is byte-identical to the installed one.
type UpdateResult struct {
	Source    string    `json:"source"`
	Edition   string    `json:"edition"`
	Path      string    `json:"path"`
	SHA256    string    `json:"sha256"`
	SizeBytes int64     `json:"size_bytes"`
	Updated   bool      `json:"updated"`
	FetchedAt time.Time `json:"fetched_at"`
	CheckedAt time.Time `json:"checked_at"`
}

// NormalizeSource maps empty to the keyless default and rejects typos.
func NormalizeSource(source string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "", SourceDBIP, "dbip-lite", "db-ip lite", "db-ip":
		return SourceDBIP, nil
	case SourceMaxMind, "geolite2", "geolite2-country":
		return SourceMaxMind, nil
	default:
		return "", fmt.Errorf("geoip: unsupported source %q (use dbip or maxmind)", source)
	}
}

// NeedsUpdate reports whether the installed database is missing or older than
// maxAge. A malformed manifest falls back to the file modification time.
func NeedsUpdate(dataDir, source string, maxAge time.Duration) bool {
	path := DataDirPath(dataDir, source)
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return true
	}
	if maxAge <= 0 {
		return false
	}
	// CheckedAt is the last successful provider check, while FetchedAt is when
	// the installed bytes first arrived. DB-IP only publishes monthly, so using
	// FetchedAt would re-download the same file every interval once it is older
	// than maxAge. A recent successful check means the data is current.
	updated := info.ModTime()
	if m, ok := ReadManifest(dataDir); ok {
		if !m.CheckedAt.IsZero() {
			updated = m.CheckedAt
		} else if !m.FetchedAt.IsZero() {
			updated = m.FetchedAt
		}
	}
	return time.Since(updated) >= maxAge
}

// Update downloads, validates and atomically installs a country database.
// The previous file stays in place whenever any step fails.
func Update(ctx context.Context, opts UpdateOptions) (*UpdateResult, error) {
	source, err := NormalizeSource(opts.Source)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errors.New("geoip: data directory is required")
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 4 * time.Minute}
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	var (
		downloadURL string
		edition     string
		license     string
		body        io.ReadCloser
	)
	switch source {
	case SourceDBIP:
		downloadURL, body, err = fetchDBIP(ctx, opts.HTTPClient, now)
		edition = "DB-IP Lite Country"
		license = "CC BY 4.0"
	case SourceMaxMind:
		key := strings.TrimSpace(opts.MaxMindLicense)
		if key == "" {
			return nil, errors.New("geoip: MaxMind license key is required")
		}
		downloadURL, body, err = fetchMaxMind(ctx, opts.HTTPClient, key, now)
		edition = "GeoLite2 Country"
		license = "GeoLite2 EULA"
	}
	if err != nil {
		return nil, err
	}
	defer body.Close()

	dir := filepath.Join(strings.TrimSpace(opts.DataDir), "geoip")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".geoip-*.mmdb")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(body, maxDownload+1))
	if err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("geoip: download: %w", err)
	}
	if written > maxDownload {
		_ = tmp.Close()
		return nil, fmt.Errorf("geoip: download exceeds %d bytes", maxDownload)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := validateMMDB(tmpName); err != nil {
		return nil, fmt.Errorf("geoip: downloaded database is not usable: %w", err)
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	dest := DataDirPath(opts.DataDir, source)
	oldSum := fileSHA256(dest)
	updated := opts.Force || oldSum != sum
	if updated {
		if err := replaceFile(tmpName, dest); err != nil {
			return nil, err
		}
	}
	m := Manifest{
		Source: source, Edition: edition, URL: downloadURL, SHA256: sum,
		FetchedAt: now, CheckedAt: now, License: license,
	}
	if !updated {
		if old, ok := ReadManifest(opts.DataDir); ok {
			m.FetchedAt = old.FetchedAt
			if !old.FetchedAt.IsZero() {
				m.FetchedAt = old.FetchedAt
			}
		}
	}
	if err := WriteManifest(opts.DataDir, m); err != nil {
		return nil, err
	}
	info, _ := os.Stat(dest)
	size := written
	if info != nil {
		size = info.Size()
	}
	return &UpdateResult{
		Source: source, Edition: edition, Path: dest, SHA256: sum, SizeBytes: size,
		Updated: updated, FetchedAt: m.FetchedAt, CheckedAt: now,
	}, nil
}

func fetchDBIP(ctx context.Context, client *http.Client, now time.Time) (string, io.ReadCloser, error) {
	var lastErr error
	for offset := 0; offset < 2; offset++ {
		month := now.AddDate(0, -offset, 0).Format("2006-01")
		u := "https://download.db-ip.com/free/dbip-country-lite-" + month + ".mmdb.gz"
		raw, status, err := get(ctx, client, u)
		if err != nil {
			lastErr = err
			continue
		}
		if status != http.StatusOK {
			_ = raw.Close()
			lastErr = fmt.Errorf("HTTP %d", status)
			continue
		}
		gz, err := gzip.NewReader(raw)
		if err != nil {
			_ = raw.Close()
			lastErr = err
			continue
		}
		return u, &gzipReadCloser{Reader: gz, raw: raw}, nil
	}
	return "", nil, fmt.Errorf("geoip: DB-IP download failed: %w", lastErr)
}

func fetchMaxMind(ctx context.Context, client *http.Client, key string, now time.Time) (string, io.ReadCloser, error) {
	q := url.Values{}
	q.Set("edition_id", "GeoLite2-Country")
	q.Set("license_key", key)
	q.Set("suffix", "tar.gz")
	u := "https://download.maxmind.com/app/geoip_download?" + q.Encode()
	// The manifest is readable by the panel and operators; never persist the
	// license key inside the URL.
	manifestURL := "https://download.maxmind.com/app/geoip_download?edition_id=GeoLite2-Country&suffix=tar.gz"
	raw, status, err := get(ctx, client, u)
	if err != nil {
		return "", nil, err
	}
	if status != http.StatusOK {
		_ = raw.Close()
		return "", nil, fmt.Errorf("geoip: MaxMind download returned HTTP %d", status)
	}
	gz, err := gzip.NewReader(raw)
	if err != nil {
		_ = raw.Close()
		return "", nil, err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = raw.Close()
			return "", nil, err
		}
		if hdr.Typeflag == tar.TypeReg && strings.HasSuffix(strings.ToLower(hdr.Name), ".mmdb") {
			return manifestURL, &gzipReadCloser{Reader: io.NopCloser(tr), raw: &compoundCloser{gz: gz, raw: raw}}, nil
		}
	}
	_ = raw.Close()
	return "", nil, errors.New("geoip: MaxMind archive contains no .mmdb")
}

func get(ctx context.Context, client *http.Client, rawURL string) (io.ReadCloser, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "Suncrow-GeoIP-Updater/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	return resp.Body, resp.StatusCode, nil
}

func validateMMDB(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() < 1024 {
		return fmt.Errorf("file is only %d bytes", info.Size())
	}
	reader, err := maxminddb.Open(path)
	if err != nil {
		return err
	}
	return reader.Close()
}

func fileSHA256(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func replaceFile(src, dest string) error {
	if err := os.Rename(src, dest); err == nil {
		return nil
	}
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(src, dest)
}

type gzipReadCloser struct {
	io.Reader
	raw io.Closer
}

func (g *gzipReadCloser) Close() error {
	if c, ok := g.Reader.(io.Closer); ok {
		_ = c.Close()
	}
	return g.raw.Close()
}

type compoundCloser struct {
	gz  io.Closer
	raw io.Closer
}

func (c *compoundCloser) Close() error {
	_ = c.gz.Close()
	return c.raw.Close()
}
