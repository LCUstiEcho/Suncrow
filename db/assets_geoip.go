package db

import (
	"context"
	"database/sql"
	"strings"
)

// CountryResolver maps an IP literal to an ISO 3166-1 alpha-2 country code.
// geoip.Resolver implements it; tests can inject a fake.
type CountryResolver interface {
	CountryCode(ip string) string
}

// SetCountryResolver attaches or replaces the optional GeoIP database. Readers
// hold a read lock only for the interface load; the resolver itself is safe for
// concurrent lookups and reloads.
func (d *DB) SetCountryResolver(resolver CountryResolver) {
	if d != nil {
		d.countryResolverMu.Lock()
		d.countryResolver = resolver
		d.countryResolverMu.Unlock()
	}
}

// CountryResolver returns the attached resolver, or nil when GeoIP is off.
func (d *DB) CountryResolver() CountryResolver {
	if d == nil {
		return nil
	}
	d.countryResolverMu.RLock()
	defer d.countryResolverMu.RUnlock()
	return d.countryResolver
}

// GeoIPConfigured reports whether a country database is attached.
func (d *DB) GeoIPConfigured() bool {
	return d != nil && d.CountryResolver() != nil
}

func (s *AssetStore) lookupCountryCode(ip string) string {
	if s == nil || s.db == nil {
		return ""
	}
	resolver := s.db.CountryResolver()
	if resolver == nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(resolver.CountryCode(ip)))
}

// setCountryCode enriches one asset from its IP. It is best-effort: a lookup
// miss or an update failure never fails the asset upsert itself.
func (s *AssetStore) setCountryCode(id int64, ip string) {
	if id <= 0 || strings.TrimSpace(ip) == "" {
		return
	}
	code := s.lookupCountryCode(ip)
	if code == "" {
		return
	}
	// IS DISTINCT FROM also repairs a stale code when a service/subdomain
	// upsert moved the asset to a different IP; matching rows take no write.
	query := `UPDATE assets SET country_code=$1 WHERE id=$2 AND country_code IS DISTINCT FROM $1`
	var err error
	if s.tx != nil {
		_, err = s.tx.Exec(query, code, id)
	} else {
		_, err = s.db.Exec(query, code, id)
	}
	_ = err
}

// BackfillCountryCodes enriches existing assets that still have an empty
// country_code. It is safe to call on every start and is a no-op when GeoIP is
// not configured. Results are grouped by country so the update count stays
// bounded by the number of countries, not the number of assets.
func (s *AssetStore) BackfillCountryCodes(ctx context.Context) (int64, error) {
	if s == nil || s.db == nil || !s.db.GeoIPConfigured() {
		return 0, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT ip
FROM assets
WHERE COALESCE(country_code,'') = ''
  AND ip IS NOT NULL
  AND ip <> ''`)
	if err != nil {
		return 0, err
	}
	byCountry := map[string][]string{}
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if code := s.lookupCountryCode(ip); code != "" {
			byCountry[code] = append(byCountry[code], ip)
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var updated int64
	for code, ips := range byCountry {
		for start := 0; start < len(ips); start += 1000 {
			end := start + 1000
			if end > len(ips) {
				end = len(ips)
			}
			res, err := s.db.ExecContext(ctx, `
UPDATE assets
SET country_code=$1
WHERE COALESCE(country_code,'') = ''
  AND ip = ANY($2::text[])`, code, marshalStringArray(ips[start:end]))
			if err != nil {
				return updated, err
			}
			n, _ := res.RowsAffected()
			updated += n
		}
	}
	return updated, nil
}

// RefreshCountryCodes recalculates country codes for every asset that has an
// IP. Unlike BackfillCountryCodes it also replaces a stale code after the MMDB
// is updated. Updates are grouped by code so the number of statements is
// bounded by the number of countries.
func (s *AssetStore) RefreshCountryCodes(ctx context.Context) (int64, error) {
	if s == nil || s.db == nil || !s.db.GeoIPConfigured() {
		return 0, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT ip
FROM assets
WHERE ip IS NOT NULL AND ip <> ''`)
	if err != nil {
		return 0, err
	}
	byCountry := map[string][]string{}
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if code := s.lookupCountryCode(ip); code != "" {
			byCountry[code] = append(byCountry[code], ip)
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var updated int64
	for code, ips := range byCountry {
		for start := 0; start < len(ips); start += 1000 {
			end := start + 1000
			if end > len(ips) {
				end = len(ips)
			}
			res, err := s.db.ExecContext(ctx, `
UPDATE assets
SET country_code=$1
WHERE country_code IS DISTINCT FROM $1
  AND ip = ANY($2::text[])`, code, marshalStringArray(ips[start:end]))
			if err != nil {
				return updated, err
			}
			n, _ := res.RowsAffected()
			updated += n
		}
	}
	return updated, nil
}

// CountryCoverage summarizes how many assets can participate in the country
// ranking. It is cheap enough for the settings card.
func (s *AssetStore) CountryCoverage(ctx context.Context) (total, withIP, withCountry int64, err error) {
	if s == nil || s.db == nil {
		return 0, 0, 0, nil
	}
	row := s.db.QueryRowContext(ctx, `
SELECT count(*),
       count(*) FILTER (WHERE ip IS NOT NULL AND ip <> ''),
       count(*) FILTER (WHERE country_code <> '')
FROM assets
WHERE COALESCE(quality,'ok') = 'ok'`)
	err = row.Scan(&total, &withIP, &withCountry)
	if err == sql.ErrNoRows {
		return 0, 0, 0, nil
	}
	return total, withIP, withCountry, err
}
