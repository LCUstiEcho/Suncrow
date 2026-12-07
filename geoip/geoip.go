// Package geoip resolves an IP address to an ISO 3166-1 alpha-2 country code
// from an operator-supplied MaxMind-compatible MMDB file.
//
// No database ships with Suncrow: GeoLite2 and DB-IP both require the operator
// to accept their terms. When no file is configured the resolver is nil and
// the country ranking stays disabled instead of guessing from domains or ICP.
package geoip

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/oschwald/maxminddb-golang"
)

// Resolver looks up country codes in an MMDB file.
type Resolver struct {
	reader *maxminddb.Reader
	path   string
}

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

func openFile(path string) (*Resolver, error) {
	reader, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	return &Resolver{reader: reader, path: path}, nil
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
	sort.Slice(candidates, func(i, j int) bool {
		left, right := geoPriority(candidates[i]), geoPriority(candidates[j])
		if left != right {
			return left > right
		}
		return candidates[i] < candidates[j]
	})
	return candidates[0]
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
	return r.path
}

// Close releases the memory-mapped database.
func (r *Resolver) Close() error {
	if r == nil || r.reader == nil {
		return nil
	}
	return r.reader.Close()
}

// CountryCode returns the uppercase ISO code for ip, or "" when the address is
// invalid, private, or absent from the database. City databases work too: the
// country subtree is the same.
func (r *Resolver) CountryCode(ip string) string {
	if r == nil || r.reader == nil {
		return ""
	}
	addr := net.ParseIP(strings.TrimSpace(ip))
	if addr == nil {
		return ""
	}
	var record countryRecord
	if err := r.reader.Lookup(addr, &record); err != nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(record.Country.ISOCode))
}
