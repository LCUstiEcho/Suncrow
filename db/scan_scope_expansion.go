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
SELECT id, type, COALESCE(domain,''), COALESCE(url,''), COALESCE(ip,'')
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
		appIDs     []int64
		rootSeen   int
		subSeen    int
		ipSeen     int
		urlSeen    int
		cidrSeen   int
		resolution = map[string]any{}
	)
	for rows.Next() {
		var assetID int64
		var assetType, domain, url, ip string
		if err := rows.Scan(&assetID, &assetType, &domain, &url, &ip); err != nil {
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
			// resolved through operator/connector mappings below.
			appsOnly++
			appIDs = append(appIDs, assetID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	appTargets := map[int64][]AppNetworkTarget{}
	if len(appIDs) > 0 {
		var err error
		appTargets, err = s.ResolveAppNetworkTargets(appIDs)
		if err != nil {
			return nil, err
		}
	}
	appsMapped := 0
	appTargetCount := 0
	for _, appID := range appIDs {
		targets := appTargets[appID]
		if len(targets) > 0 {
			appsMapped++
		}
		for _, target := range targets {
			switch target.TargetType {
			case "root_domain":
				scope.RootDomains = append(scope.RootDomains, target.Value)
				rootSeen++
			case "subdomain":
				scope.Subdomains = append(scope.Subdomains, target.Value)
				subSeen++
			case "ip":
				scope.IPs = append(scope.IPs, target.Value)
				ipSeen++
			case "cidr":
				scope.CIDRs = append(scope.CIDRs, target.Value)
				cidrSeen++
			case "url":
				scope.URLs = append(scope.URLs, target.Value)
				urlSeen++
			}
			appTargetCount++
		}
	}
	if err := scope.Normalize(); err != nil {
		return nil, fmt.Errorf("resolved company scope: %w", err)
	}
	resolution["company_assets"] = scope.CompanyAssets
	resolution["icps"] = scope.ICPs
	resolution["root_domains"] = rootSeen
	resolution["subdomains"] = subSeen
	resolution["ips"] = ipSeen
	resolution["cidrs"] = cidrSeen
	resolution["urls"] = urlSeen
	resolution["app_assets"] = appsOnly
	resolution["app_assets_mapped"] = appsMapped
	resolution["app_network_targets"] = appTargetCount
	resolution["apps_without_network_targets"] = appsOnly - appsMapped
	return resolution, nil
}
