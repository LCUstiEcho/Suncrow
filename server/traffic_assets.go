package server

import (
	"net/http"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	trafficAssetImportDefaultHosts = 500
	trafficAssetImportMaxHosts     = 2000
	trafficAssetImportServicesEach = 50
	trafficAssetImportBodyReads    = 10
)

// POST /api/traffic/assets/import
//
// Imports captured hosts and HTTP exchanges into the asset library. When the
// body omits hosts every captured host is imported (bounded). The operator
// explicitly picks the company; traffic capture has no scope resolution of its
// own.
func (s *Server) importTrafficAssets(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, http.StatusServiceUnavailable, "traffic store is not available")
		return
	}
	var body struct {
		CompanyID        int64    `json:"company_id"`
		Hosts            []string `json:"hosts"`
		IncludeServices  *bool    `json:"include_services"`
		IncludeEndpoints *bool    `json:"include_endpoints"`
		MaxHosts         int      `json:"max_hosts"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	if body.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "company_id is required")
		return
	}
	includeServices := true
	if body.IncludeServices != nil {
		includeServices = *body.IncludeServices
	}
	includeEndpoints := true
	if body.IncludeEndpoints != nil {
		includeEndpoints = *body.IncludeEndpoints
	}
	maxHosts := body.MaxHosts
	if maxHosts <= 0 {
		maxHosts = trafficAssetImportDefaultHosts
	}
	if maxHosts > trafficAssetImportMaxHosts {
		maxHosts = trafficAssetImportMaxHosts
	}

	hosts := body.Hosts
	if len(hosts) == 0 {
		recorded, err := tr.Hosts()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, h := range recorded {
			hosts = append(hosts, h.Host)
		}
	}
	if len(hosts) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"result": &db.ImportTrafficAssetsResult{AssetIDs: []int64{}}})
		return
	}
	truncated := false
	if len(hosts) > maxHosts {
		hosts = hosts[:maxHosts]
		truncated = true
	}

	importHosts := make([]db.TrafficAssetHost, 0, len(hosts))
	for _, raw := range hosts {
		host := strings.TrimSpace(raw)
		if host == "" {
			continue
		}
		item := db.TrafficAssetHost{Host: host}
		if includeServices || includeEndpoints {
			rows, err := tr.Search(host, 0, trafficAssetImportServicesEach)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			seen := map[string]bool{}
			bodyReads := 0
			for _, row := range rows {
				if row.URL == "" {
					continue
				}
				method := strings.ToUpper(strings.TrimSpace(row.Method))
				if method == "" {
					method = "GET"
				}
				key := method + " " + row.URL
				if seen[key] {
					continue
				}
				seen[key] = true
				svc := db.TrafficAssetService{
					URL:        row.URL,
					Method:     method,
					StatusCode: row.Status,
				}
				if includeEndpoints && bodyReads < trafficAssetImportBodyReads && requestCanCarryBody(method) {
					bodyReads++
					if reqRaw, _, getErr := tr.Get(row.ID); getErr == nil {
						svc.Params = trafficRequestBodyParams(reqRaw)
					}
				}
				item.Services = append(item.Services, svc)
			}
		}
		importHosts = append(importHosts, item)
	}

	result, err := s.m.pg.ImportTrafficAssets(r.Context(), db.ImportTrafficAssetsReq{
		CompanyID:        body.CompanyID,
		Hosts:            importHosts,
		OmitServices:     !includeServices,
		IncludeEndpoints: includeEndpoints,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result, "truncated": truncated})
}
