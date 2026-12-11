package db

import (
	"errors"
	"fmt"

	"github.com/LCUstiEcho/suncrow/scan"
)

const maxCompanyScopeTargets = 5000

// expandScopeFromAssets turns the scope selectors company_assets/icps into
// concrete network targets from the company's current asset inventory. The
// caller still runs the normal authorized-scope check afterwards, so an asset
// that sits outside the approved company scope cannot be smuggled into a job.
func (s *ScanStore) expandScopeFromAssets(companyID int64, scope *scan.Scope) (map[string]any, error) {
	if scope == nil || (!scope.CompanyAssets && len(scope.ICPs) == 0) {
		return nil, nil
	}
	if companyID <= 0 {
		return nil, errors.New("company_id is required when scope selects company assets or ICPs")
	}
	if err := scope.Normalize(); err != nil {
		return nil, err
	}
	query := `
SELECT type, COALESCE(domain,''), COALESCE(url,''), COALESCE(ip,'')
FROM assets
WHERE company_id=$1`
	args := []any{companyID}
	if len(scope.ICPs) > 0 {
		query += `
  AND (
    regexp_replace(lower(COALESCE(icp,'')), '[[:space:]]', '', 'g') = ANY($2::text[])
    OR regexp_replace(lower(COALESCE(app_icp,'')), '[[:space:]]', '', 'g') = ANY($2::text[])
  )`
		args = append(args, marshalStringArray(scope.ICPs))
	}
	query += ` ORDER BY id LIMIT 5001`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var (
		rowsSeen   int
		appsOnly   int
		rootSeen   int
		subSeen    int
		ipSeen     int
		urlSeen    int
		resolution = map[string]any{}
	)
	for rows.Next() {
		var assetType, domain, url, ip string
		if err := rows.Scan(&assetType, &domain, &url, &ip); err != nil {
			return nil, err
		}
		rowsSeen++
		if rowsSeen > maxCompanyScopeTargets {
			return nil, fmt.Errorf("company asset selection resolves to more than %d assets; narrow it with ICP or explicit targets", maxCompanyScopeTargets)
		}
		switch assetType {
		case "root_domain":
			if domain != "" {
				scope.RootDomains = append(scope.RootDomains, domain)
				rootSeen++
			}
		case "subdomain":
			if domain != "" {
				scope.Subdomains = append(scope.Subdomains, domain)
				subSeen++
			}
		case "service":
			if url != "" {
				scope.URLs = append(scope.URLs, url)
				urlSeen++
			} else if domain != "" {
				scope.Subdomains = append(scope.Subdomains, domain)
				subSeen++
			}
		case "ip":
			if ip != "" {
				scope.IPs = append(scope.IPs, ip)
				ipSeen++
			}
		case "app":
			// App rows carry store metadata, not a network target. They are
			// counted so the operator can see why they added no work item.
			appsOnly++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := scope.Normalize(); err != nil {
		return nil, fmt.Errorf("resolved company scope: %w", err)
	}
	resolution["company_assets"] = scope.CompanyAssets
	resolution["icps"] = scope.ICPs
	resolution["root_domains"] = rootSeen
	resolution["subdomains"] = subSeen
	resolution["ips"] = ipSeen
	resolution["urls"] = urlSeen
	resolution["apps_without_network_targets"] = appsOnly
	return resolution, nil
}
