package db

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// TrafficAssetService is one HTTP exchange observed by the recording proxy.
type TrafficAssetService struct {
	URL        string
	Method     string
	StatusCode int
	// Params carries the non-query parameters extracted from the request body
	// (form fields or top-level JSON keys). Query parameters are derived from
	// URL by the importer so every caller gets the same normalization.
	Params []map[string]any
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
	CompanyID        int64
	TaskID           int64
	Hosts            []TrafficAssetHost
	OmitServices     bool
	IncludeEndpoints bool
}

// ImportTrafficAssetsResult summarizes one traffic import.
type ImportTrafficAssetsResult struct {
	Hosts      int     `json:"hosts"`
	Services   int     `json:"services"`
	Endpoints  int     `json:"endpoints"`
	Parameters int     `json:"parameters"`
	Skipped    int     `json:"skipped"`
	AssetIDs   []int64 `json:"asset_ids"`
}

var sensitiveParamName = regexp.MustCompile(`(?i)(pass(word|wd)?|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth|session|cookie|csrf|xsrf|signature|credential)`)

// MaskParamValueIfSensitive keeps observed parameter values useful without
// copying credentials or session material into the asset library.
func MaskParamValueIfSensitive(name, value string) string {
	if sensitiveParamName.MatchString(name) {
		return "***"
	}
	value = strings.TrimSpace(value)
	if len(value) > 512 {
		value = value[:512]
	}
	return value
}

// TrafficEndpointURL turns a captured URL into the canonical endpoint key:
// high-cardinality path segments become placeholders and the query string is
// dropped because its parameter names are stored in the params array instead.
func TrafficEndpointURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	host := strings.ToLower(u.Host)
	if host == "" {
		return "", fmt.Errorf("url has no host")
	}
	return scheme + "://" + host + TemplatePath(u.EscapedPath()), nil
}

// trafficQueryParams returns the URL query parameters in a deterministic order.
func trafficQueryParams(raw string) []map[string]any {
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	query := u.Query()
	if len(query) == 0 {
		return nil
	}
	names := make([]string, 0, len(query))
	for name := range query {
		names = append(names, name)
	}
	sort.Strings(names)
	params := make([]map[string]any, 0, len(names))
	for _, name := range names {
		value := ""
		if values := query[name]; len(values) > 0 {
			value = values[0]
		}
		params = append(params, map[string]any{
			"location": "query",
			"name":     name,
			"value":    MaskParamValueIfSensitive(name, value),
			"type":     "string",
		})
	}
	return params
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
	endpointSeen := map[int64]bool{}
	paramSeen := map[string]bool{}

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
			if !req.OmitServices {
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
			if !req.IncludeEndpoints {
				continue
			}
			endpointURL, epErr := TrafficEndpointURL(rawURL)
			if epErr != nil {
				res.Skipped++
				continue
			}
			method := strings.TrimSpace(svc.Method)
			if method == "" {
				method = "GET"
			}
			params := trafficQueryParams(rawURL)
			params = append(params, svc.Params...)
			endpointID, epErr := as.UpsertEndpoint(UpsertEndpointReq{
				URL:    endpointURL,
				Method: method,
				Params: params,
				TaskID: req.TaskID,
			})
			if epErr != nil {
				return nil, epErr
			}
			if endpointID > 0 {
				if !endpointSeen[endpointID] {
					endpointSeen[endpointID] = true
					res.Endpoints++
				}
				addAsset(endpointID)
			}
			for _, param := range params {
				location, _ := param["location"].(string)
				name, _ := param["name"].(string)
				key := fmt.Sprintf("%d|%s|%s", endpointID, location, name)
				if name != "" && !paramSeen[key] {
					paramSeen[key] = true
					res.Parameters++
				}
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
