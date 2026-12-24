package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	defaultCompanyRiskLimit = 10
	maxCompanyRiskLimit     = 50
)

type companyRiskTopAsset struct {
	AssetID        int64      `json:"asset_id"`
	Name           string     `json:"name"`
	Type           string     `json:"type"`
	PriorityScore  *float64   `json:"priority_score"`
	PriorityBand   string     `json:"priority_band"`
	EffectiveScore *float64   `json:"effective_score"`
	EffectiveBand  string     `json:"effective_band"`
	ScoreBasis     string     `json:"score_basis"`
	EntryKind      string     `json:"entry_kind"`
	ScoreStatus    string     `json:"score_status"`
	ScoredAt       *time.Time `json:"scored_at,omitempty"`
}

type companyRiskExternal struct {
	Scored      bool                          `json:"scored"`
	Total       int                           `json:"total"`
	TotalScored int                           `json:"total_scored"`
	Bands       db.AssetPriorityBandBreakdown `json:"bands"`
	Top         []companyRiskTopAsset         `json:"top"`
}

type companyRiskGaps struct {
	Scored  bool                   `json:"scored"`
	TopGaps []db.AssetPlaneGapItem `json:"top_gaps"`
}

type companyRiskAssetsResponse struct {
	CompanyID int64               `json:"company_id"`
	External  companyRiskExternal `json:"external"`
	Intranet  companyRiskGaps     `json:"intranet"`
	Cloud     companyRiskGaps     `json:"cloud"`
}

// externalAssetDisplayName mirrors the asset page title fallback chain so the
// company card labels an asset exactly like the list row it links to.
func externalAssetDisplayName(asset *db.Asset) string {
	pick := func(values ...string) string {
		for _, value := range values {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
		return ""
	}
	switch asset.Type {
	case "root_domain", "subdomain":
		return pick(asset.Domain, asset.RootDomain)
	case "ip":
		return pick(asset.IP)
	case "endpoint":
		return pick(asset.URL, asset.Domain)
	case "service":
		return pick(asset.URL, asset.Domain, asset.IP)
	default:
		return pick(asset.AppName, asset.Domain)
	}
}

// companyRiskAssets backs the company detail page's "key assets" and "risk
// composition" cards. Like GET /api/companies/{id} it only checks that the
// company exists: the current architecture has no company-level ACL.
//
// Rating counts and the external top list use the same best-entry score and
// the same order as GET /api/assets?company_id=...&sort=priority, so the
// numbers reconcile with the asset list and its priority_band filter.
func (s *Server) companyRiskAssets(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	cs := s.companyStore()
	if as == nil || cs == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	limit := defaultCompanyRiskLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, convErr := strconv.Atoi(raw)
		if convErr != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = parsed
	}
	if limit > maxCompanyRiskLimit {
		limit = maxCompanyRiskLimit
	}
	company, err := cs.GetCompany(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if company == nil {
		writeErr(w, http.StatusNotFound, "company not found")
		return
	}

	counts, err := as.PriorityBandCounts("", id, false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	assets, err := as.TopPriorityAssets(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	top := make([]companyRiskTopAsset, 0, len(assets))
	for _, asset := range assets {
		if asset == nil || asset.Priority == nil {
			continue
		}
		summary := asset.Priority
		top = append(top, companyRiskTopAsset{
			AssetID:        asset.ID,
			Name:           externalAssetDisplayName(asset),
			Type:           asset.Type,
			PriorityScore:  summary.PriorityScore,
			PriorityBand:   summary.PriorityBand,
			EffectiveScore: summary.EffectiveScore,
			EffectiveBand:  summary.EffectiveBand,
			ScoreBasis:     summary.ScoreBasis,
			EntryKind:      summary.EntryKind,
			ScoreStatus:    summary.ScoreStatus,
			ScoredAt:       summary.ScoredAt,
		})
	}
	resp := companyRiskAssetsResponse{
		CompanyID: id,
		External: companyRiskExternal{
			Scored:      counts.Scored > 0,
			Total:       counts.Total,
			TotalScored: counts.Scored,
			Bands:       counts.Bands,
			Top:         top,
		},
		Intranet: companyRiskGaps{Scored: false, TopGaps: []db.AssetPlaneGapItem{}},
		Cloud:    companyRiskGaps{Scored: false, TopGaps: []db.AssetPlaneGapItem{}},
	}
	if ps := s.assetPlaneStore(); ps != nil {
		scope, scopeErr := ps.ResolveOwnerScope("", id, false)
		switch {
		case scopeErr == nil:
			intranetGaps, gapsErr := ps.TopGapItems(db.AssetPlaneIntranet, scope, limit)
			if gapsErr != nil {
				writeErr(w, http.StatusInternalServerError, gapsErr.Error())
				return
			}
			cloudGaps, gapsErr := ps.TopGapItems(db.AssetPlaneCloud, scope, limit)
			if gapsErr != nil {
				writeErr(w, http.StatusInternalServerError, gapsErr.Error())
				return
			}
			if intranetGaps != nil {
				resp.Intranet.TopGaps = intranetGaps
			}
			if cloudGaps != nil {
				resp.Cloud.TopGaps = cloudGaps
			}
		case errors.Is(scopeErr, db.ErrAssetOwnerScopeNotFound):
			// The company has no intranet/cloud ownership scope yet: both
			// planes simply report no gaps instead of failing the whole card.
		default:
			writeErr(w, http.StatusInternalServerError, scopeErr.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
