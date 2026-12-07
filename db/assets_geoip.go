package db

import (
	"context"
	"strings"
)

// CountryResolver maps an IP literal to an ISO 3166-1 alpha-2 country code.
// geoip.Resolver implements it; tests can inject a fake.
type CountryResolver interface {
	CountryCode(ip string) string
}

// SetCountryResolver attaches the optional GeoIP database. It is set once at
// startup, before any request or ingest goroutine can observe it.
func (d *DB) SetCountryResolver(resolver CountryResolver) {
	if d != nil {
		d.countryResolver = resolver
	}
}

// CountryResolver returns the attached resolver, or nil when GeoIP is off.
func (d *DB) CountryResolver() CountryResolver {
	if d == nil {
		return nil
	}
	return d.countryResolver
}

// GeoIPConfigured reports whether a country database is attached.
func (d *DB) GeoIPConfigured() bool {
	return d != nil && d.countryResolver != nil
}

func (s *AssetStore) lookupCountryCode(ip string) string {
	if s == nil || s.db == nil || s.db.countryResolver == nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(s.db.countryResolver.CountryCode(ip)))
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
