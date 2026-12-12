package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan/icp"
)

// GET /api/asset-sources/icp/status
func (s *Server) icpStatus(w http.ResponseWriter, _ *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	cfg, err := store.GetConfig(db.AssetSourceICPKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// PUT /api/asset-sources/icp/config
func (s *Server) icpConfig(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body struct {
		Enabled bool   `json:"enabled"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	current, err := store.GetConfig(db.AssetSourceICPKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	cfg, err := store.SaveConfig(db.AssetSourceICPKey, db.AssetSourceConfigInput{
		Enabled:         body.Enabled,
		BaseURL:         body.BaseURL,
		APIKey:          body.APIKey,
		CacheEnabled:    current.CacheEnabled,
		CacheTTLSeconds: current.CacheTTLSeconds,
		UpdatedBy:       s.approver(r),
	})
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// POST /api/asset-sources/icp/test
func (s *Server) icpTest(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	_, key, endpoint, err := store.Credentials(db.AssetSourceICPKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	if strings.TrimSpace(endpoint) == "" {
		writeErr(w, http.StatusBadRequest, icp.ErrNotConfigured.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rec, err := (icp.Client{Endpoint: endpoint, APIKey: key, NoCache: true}).Lookup(ctx, "example.com")
	if err != nil {
		_ = store.SetTestResult(db.AssetSourceICPKey, false, err.Error(), nil)
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = store.SetTestResult(db.AssetSourceICPKey, true, "", map[string]any{"domain": rec.Domain, "icp": rec.ICP})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "domain": rec.Domain, "icp": rec.ICP})
}

type icpLookupRow struct {
	Domain  string `json:"domain"`
	ICP     string `json:"icp,omitempty"`
	Company string `json:"company,omitempty"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
}

// POST /api/asset-sources/icp/lookup enriches root-domain assets. Domains may
// be supplied explicitly; otherwise the selected company's root domains are
// used (up to 50 per run).
func (s *Server) icpLookup(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	if s.m == nil || s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		CompanyID int64    `json:"company_id"`
		Domains   []string `json:"domains"`
		Import    bool     `json:"import"`
		Overwrite bool     `json:"overwrite"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	if body.CompanyID <= 0 {
		writeErr(w, http.StatusBadRequest, "company_id is required")
		return
	}
	_, key, endpoint, err := store.Credentials(db.AssetSourceICPKey)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	if strings.TrimSpace(endpoint) == "" {
		writeErr(w, http.StatusBadRequest, icp.ErrNotConfigured.Error())
		return
	}
	domains, err := s.icpDomains(body.CompanyID, body.Domains)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(domains) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"items": []icpLookupRow{}, "updated": 0})
		return
	}
	client := icp.Client{Endpoint: endpoint, APIKey: key, MinInterval: 500 * time.Millisecond}
	rows := make([]icpLookupRow, 0, len(domains))
	updated := 0
	for i, domain := range domains {
		if i > 0 {
			select {
			case <-r.Context().Done():
				writeErr(w, http.StatusRequestTimeout, r.Context().Err().Error())
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		rec, lookupErr := client.Lookup(ctx, domain)
		cancel()
		if lookupErr != nil {
			row := icpLookupRow{Domain: domain, Status: "error", Error: lookupErr.Error()}
			if errors.Is(lookupErr, icp.ErrNoRecord) {
				row.Status = "missing"
				row.Error = ""
			}
			rows = append(rows, row)
			continue
		}
		row := icpLookupRow{Domain: rec.Domain, ICP: rec.ICP, Company: rec.Company, Status: "found"}
		if body.Import {
			applied, err := s.applyICPRecord(body.CompanyID, rec, body.Overwrite)
			if err != nil {
				row.Status = "error"
				row.Error = err.Error()
			} else if applied {
				updated++
			}
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows, "updated": updated})
}

// POST /api/asset-sources/icp/import imports manual ICP records. This works
// without a provider and is useful for filings obtained from a spreadsheet.
func (s *Server) icpImport(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		CompanyID int64        `json:"company_id"`
		Overwrite bool         `json:"overwrite"`
		Records   []icp.Record `json:"records"`
	}
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	if body.CompanyID <= 0 || len(body.Records) == 0 {
		writeErr(w, http.StatusBadRequest, "company_id and records are required")
		return
	}
	if len(body.Records) > 500 {
		writeErr(w, http.StatusBadRequest, "at most 500 ICP records per import")
		return
	}
	updated, skipped := 0, 0
	for _, rec := range body.Records {
		rec.Domain = strings.TrimSpace(strings.ToLower(rec.Domain))
		rec.ICP = strings.TrimSpace(rec.ICP)
		if rec.Domain == "" || rec.ICP == "" {
			skipped++
			continue
		}
		applied, err := s.applyICPRecord(body.CompanyID, rec, body.Overwrite)
		if err != nil || !applied {
			skipped++
			continue
		}
		updated++
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated, "skipped": skipped})
}

func (s *Server) icpDomains(companyID int64, explicit []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(explicit))
	add := func(raw string) {
		domain := strings.TrimSpace(strings.ToLower(strings.TrimSuffix(raw, ".")))
		if domain == "" || seen[domain] || len(out) >= 50 {
			return
		}
		seen[domain] = true
		out = append(out, domain)
	}
	for _, domain := range explicit {
		add(domain)
	}
	if len(out) > 0 {
		return out, nil
	}
	rows, err := s.m.pg.Query(`
SELECT DISTINCT COALESCE(NULLIF(root_domain,''), domain)
FROM assets
WHERE company_id=$1 AND type='root_domain'
  AND COALESCE(quality,'ok')='ok'
  AND COALESCE(NULLIF(root_domain,''), domain) <> ''
ORDER BY 1
LIMIT 50`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var domain string
		if err := rows.Scan(&domain); err != nil {
			return nil, err
		}
		add(domain)
	}
	return out, rows.Err()
}

func (s *Server) applyICPRecord(companyID int64, rec icp.Record, overwrite bool) (bool, error) {
	domain := strings.TrimSpace(strings.ToLower(rec.Domain))
	if domain == "" || strings.TrimSpace(rec.ICP) == "" {
		return false, errors.New("domain and icp are required")
	}
	query := `
UPDATE assets
SET icp=$2
WHERE company_id=$1 AND type='root_domain'
  AND COALESCE(NULLIF(root_domain,''), domain)=$3
  AND (COALESCE(icp,'')='' OR $4::boolean)`
	res, err := s.m.pg.Exec(query, companyID, strings.TrimSpace(rec.ICP), domain, overwrite)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}
