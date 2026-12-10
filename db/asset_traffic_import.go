package db

import (
	"context"
	"fmt"
	"net"
	"strings"
)

// TrafficAssetService is one HTTP exchange observed by the recording proxy.
type TrafficAssetService struct {
	URL        string
	StatusCode int
}

// TrafficAssetHost is one distinct host captured by the recording proxy,
// together with the HTTP services seen for it. Host may carry a port
// ("example.com:8443"); the importer strips it for DNS/IP identity and keeps
// the full URL for the service asset.
type TrafficAssetHost struct {
	Host     string
	Services []TrafficAssetService
}

// ImportTrafficAssetsReq is one operator-initiated import from the traffic
// store into the asset library.
type ImportTrafficAssetsReq struct {
	CompanyID int64
	TaskID    int64
	Hosts     []TrafficAssetHost
}

// ImportTrafficAssetsResult summarizes one traffic import.
type ImportTrafficAssetsResult struct {
	Hosts    int   `json:"hosts"`
	Services int   `json:"services"`
	Skipped  int   `json:"skipped"`
	AssetIDs []int64 `json:"asset_ids"`
}

// ImportTrafficAssets turns captured hosts and HTTP exchanges into first-class
// assets. The operator explicitly picked the company, so attribution is
// explicit rather than scope-resolved; an existing explicit attribution from
// another source is never overwritten.
func (d *DB) ImportTrafficAssets(ctx context.Context, req ImportTrafficAssetsReq) (*ImportTrafficAssetsResult, error) {
	if req.CompanyID <= 0 {
		return nil, fmt.Errorf("company_id is required")
	}
	if _, err := d.Companies().GetCompany(req.CompanyID); err != nil {
		return nil, err
	}
	res := &ImportTrafficAssetsResult{AssetIDs: []int64{}}
	if len(req.Hosts) == 0 {
		return res, nil
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	as := &AssetStore{
		db:      d,
		company: d.Companies(),
		tx:      tx,
		source: &AssetProvenanceInput{
			SourceKind: AssetSourceTraffic,
			SourceRef:  "traffic:capture",
			Engine:     "mitmproxy",
			Confidence: "observed",
		},
	}
	seen := map[int64]bool{}
	addAsset := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			res.AssetIDs = append(res.AssetIDs, id)
		}
	}

	for _, h := range req.Hosts {
		host := strings.TrimSpace(h.Host)
		if host == "" {
			res.Skipped++
			continue
		}
		hostname := host
		if name, _, splitErr := net.SplitHostPort(host); splitErr == nil {
			hostname = name
		}
		hostname = strings.Trim(hostname, "[]")

		var hostID int64
		if ip := net.ParseIP(hostname); ip != nil {
			if IsFakeResolverIP(hostname) || ValidateAssetIP(hostname) != nil {
				res.Skipped++
				continue
			}
			hostID, err = as.UpsertIP(UpsertIPReq{IP: hostname, TaskID: req.TaskID})
		} else {
			if _, normErr := NormalizeAssetDomain(hostname); normErr != nil {
				res.Skipped++
				continue
			}
			root, _ := RootDomain(hostname)
			if root == "" {
				root = hostname
			}
			if _, err = as.UpsertRootDomain(UpsertRootDomainReq{Domain: root, TaskID: req.TaskID}); err != nil {
				return nil, err
			}
			hostID, err = as.UpsertSubdomain(UpsertSubdomainReq{Domain: hostname, TaskID: req.TaskID})
		}
		if err != nil {
			return nil, err
		}
		if hostID > 0 {
			res.Hosts++
			addAsset(hostID)
		}

		for _, svc := range h.Services {
			rawURL := strings.TrimSpace(svc.URL)
			if rawURL == "" {
				continue
			}
			if _, normErr := NormalizeAssetURL(rawURL); normErr != nil {
				res.Skipped++
				continue
			}
			var status *int
			if svc.StatusCode > 0 {
				v := svc.StatusCode
				status = &v
			}
			serviceID, svcErr := as.UpsertHTTPService(UpsertHTTPServiceReq{
				URL:        rawURL,
				StatusCode: status,
				TaskID:     req.TaskID,
			})
			if svcErr != nil {
				return nil, svcErr
			}
			if serviceID > 0 {
				res.Services++
				addAsset(serviceID)
			}
		}
	}

	for _, id := range res.AssetIDs {
		if _, err := tx.Exec(`
UPDATE assets
   SET company_id = $1, company_source = 'explicit'
 WHERE id = $2
   AND (company_id IS NULL OR company_source <> 'explicit')`, req.CompanyID, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}
