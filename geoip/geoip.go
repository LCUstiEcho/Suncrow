// Package geoip resolves an IP address to an ISO 3166-1 alpha-2 country code
// from an operator-supplied MaxMind-compatible MMDB file.
//
// No database ships with Suncrow: GeoLite2 and DB-IP both require the operator
// to accept their terms. When no file is configured the resolver is nil and
// the country ranking stays disabled instead of guessing from domains or ICP.
package geoip

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang"
)

// Resolver looks up country codes in an MMDB file.
type Resolver struct {
	mu       sync.RWMutex
	reader   *maxminddb.Reader
	path     string
	openedAt time.Time
}

// Manifest is written next to the database by the updater. It is advisory:
// a missing or unreadable manifest never disables the database itself.
type Manifest struct {
	Source    string    `json:"source"`
	Edition   string    `json:"edition,omitempty"`
	URL       string    `json:"url,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	FetchedAt time.Time `json:"fetched_at"`
	CheckedAt time.Time `json:"checked_at"`
	License   string    `json:"license,omitempty"`
}

// Status describes the configured database for the settings UI.
type Status struct {
	Configured  bool      `json:"configured"`
	Path        string    `json:"path,omitempty"`
	Source      string    `json:"source,omitempty"`
	Edition     string    `json:"edition,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
	SizeBytes   int64     `json:"size_bytes"`
	License     string    `json:"license,omitempty"`
	ManifestOK  bool      `json:"manifest_ok"`
	EnvOverride bool      `json:"env_override"`
}

const manifestName = "geoip.json"

type countryRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

// Open returns the configured resolver, or (nil, nil) when no GeoIP database
// is available. SUNCROW_GEOIP_DB wins; otherwise <dataDir>/geoip/*.mmdb is
// scanned, preferring country databases over city databases.
func Open(dataDir string) (*Resolver, error) {
	if configured := strings.TrimSpace(os.Getenv("SUNCROW_GEOIP_DB")); configured != "" {
		resolver, err := openFile(configured)
		if err != nil {
			return nil, fmt.Errorf("SUNCROW_GEOIP_DB: %w", err)
		}
		return resolver, nil
	}
	path := detectPath(dataDir)
	if path == "" {
		return nil, nil
	}
	return openFile(path)
}

// OpenPath opens one explicit database. It is used after an update writes a
// new file before swapping the live resolver.
func OpenPath(path string) (*Resolver, error) {
	return openFile(strings.TrimSpace(path))
}

func openFile(path string) (*Resolver, error) {
	reader, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	return &Resolver{reader: reader, path: path, openedAt: time.Now()}, nil
}

func detectPath(dataDir string) string {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return ""
	}
	dir := filepath.Join(dataDir, "geoip")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var candidates []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".mmdb") {
			continue
		}
		candidates = append(candidates, filepath.Join(dir, entry.Name()))
	}
	if len(candidates) == 0 {
		return ""
	}
	preferred := ""
	if m, ok := ReadManifest(dataDir); ok && strings.TrimSpace(m.Source) != "" {
		preferred = DataDirPath(dataDir, m.Source)
	}
	sort.Slice(candidates, func(i, j int) bool {
		left, right := geoPriority(candidates[i]), geoPriority(candidates[j])
		if left != right {
			return left > right
		}
		// The manifest names the source the updater manages; it wins over a
		// leftover file from a previous provider.
		if preferred != "" {
			if candidates[i] == preferred {
				return true
			}
			if candidates[j] == preferred {
				return false
			}
		}
		// Otherwise prefer the newest database: a freshly downloaded DB-IP
		// file should beat an old hand-placed GeoLite2 one.
		leftInfo, leftErr := os.Stat(candidates[i])
		rightInfo, rightErr := os.Stat(candidates[j])
		if leftErr == nil && rightErr == nil && !leftInfo.ModTime().Equal(rightInfo.ModTime()) {
			return leftInfo.ModTime().After(rightInfo.ModTime())
		}
		return strings.ToLower(candidates[i]) < strings.ToLower(candidates[j])
	})
	return candidates[0]
}

// DetectPath returns the database Open would pick for dataDir, or "" when
// none is installed. When SUNCROW_GEOIP_DB is set it is returned first.
func DetectPath(dataDir string) string {
	if configured := strings.TrimSpace(os.Getenv("SUNCROW_GEOIP_DB")); configured != "" {
		return configured
	}
	return detectPath(dataDir)
}

// DataDirPath is the updater's stable destination under <dataDir>/geoip.
func DataDirPath(dataDir, source string) string {
	name := "dbip-country-lite.mmdb"
	if strings.EqualFold(strings.TrimSpace(source), "maxmind") {
		name = "GeoLite2-Country.mmdb"
	}
	return filepath.Join(strings.TrimSpace(dataDir), "geoip", name)
}

func geoPriority(path string) int {
	name := strings.ToLower(filepath.Base(path))
	switch {
	case strings.Contains(name, "country"):
		return 3
	case strings.Contains(name, "city"):
		return 2
	default:
		return 1
	}
}

// Path returns the MMDB file backing the resolver.
func (r *Resolver) Path() string {
	if r == nil {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.path
}

// Close releases the memory-mapped database.
func (r *Resolver) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reader == nil {
		return nil
	}
	err := r.reader.Close()
	r.reader = nil
	return err
}

// Reload reopens the current path and atomically swaps the reader.
func (r *Resolver) Reload() error {
	return r.ReloadPath("")
}

// ReloadPath reopens path and atomically swaps the reader. An empty path
// reopens the current file. A failure leaves the previous database serving
// lookups. This is how the updater switches from one source file to another
// (for example GeoLite2 to DB-IP) without a restart.
func (r *Resolver) ReloadPath(path string) error {
	if r == nil {
		return fmt.Errorf("geoip: no resolver")
	}
	path = strings.TrimSpace(path)
	r.mu.Lock()
	defer r.mu.Unlock()
	if path == "" {
		path = r.path
	}
	if path == "" {
		return fmt.Errorf("geoip: no database path")
	}
	reader, err := maxminddb.Open(path)
	if err != nil {
		return err
	}
	old := r.reader
	r.reader = reader
	r.path = path
	r.openedAt = time.Now()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// OpenedAt returns when the current reader was opened.
func (r *Resolver) OpenedAt() time.Time {
	if r == nil {
		return time.Time{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.openedAt
}

// ChangedSince reports whether path was modified after the reader opened.
func (r *Resolver) ChangedSinceOpen(path string) bool {
	if r == nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.ModTime().After(r.OpenedAt())
}

// CountryCode returns the uppercase ISO code for ip, or "" when the address is
// invalid, private, or absent from the database. City databases work too: the
// country subtree is the same.
func (r *Resolver) CountryCode(ip string) string {
	if r == nil {
		return ""
	}
	addr := net.ParseIP(strings.TrimSpace(ip))
	if addr == nil {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.reader == nil {
		return ""
	}
	var record countryRecord
	if err := r.reader.Lookup(addr, &record); err != nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(record.Country.ISOCode))
}

// ReadManifest reads <dataDir>/geoip/geoip.json. ok is false when the file is
// absent or invalid; the database can still be used.
func ReadManifest(dataDir string) (Manifest, bool) {
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(dataDir), "geoip", manifestName))
	if err != nil {
		return Manifest{}, false
	}
	var m Manifest
	if json.Unmarshal(raw, &m) != nil {
		return Manifest{}, false
	}
	return m, true
}

// WriteManifest atomically replaces the manifest.
func WriteManifest(dataDir string, m Manifest) error {
	dir := filepath.Join(strings.TrimSpace(dataDir), "geoip")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".geoip-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(dir, manifestName))
}

// StatusForPath builds the UI status from one database path.
func StatusForPath(dataDir, path string) Status {
	st := Status{Path: path, EnvOverride: strings.TrimSpace(os.Getenv("SUNCROW_GEOIP_DB")) != ""}
	if strings.TrimSpace(path) == "" {
		return st
	}
	if info, err := os.Stat(path); err == nil {
		st.Configured = true
		st.SizeBytes = info.Size()
		if st.UpdatedAt.IsZero() {
			st.UpdatedAt = info.ModTime()
		}
	}
	m, ok := ReadManifest(dataDir)
	if ok {
		st.ManifestOK = true
		st.Source = m.Source
		st.Edition = m.Edition
		st.License = m.License
		if !m.FetchedAt.IsZero() {
			st.UpdatedAt = m.FetchedAt
		}
	}
	return st
}
