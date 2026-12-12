package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan/fofa"
)

type fofaExecutionInput struct {
	QueryID       int64
	CompanyID     int64
	Query         string
	Fields        []string
	Full          bool
	Page          int
	Pages         int
	Size          int
	AutoImport    bool
	Authorized    bool
	CreatedBy     string
	Origin        string
	RefreshPlanID int64
}

type fofaExecutionResult struct {
	Run           *db.AssetSourceRun
	Items         []db.AssetSourceRunItem
	Stored        int
	Total         int
	PagesFetched  int
	CachedPages   int
	APIQueries    int
	Truncated     bool
	Fields        []string
	DroppedFields []string
	Import        *db.ImportAssetSourceRunResult
	Diff          *db.AssetSourceRunDiff
}

const fofaSyncMaxRows = 5000

// executeFofaRun is the single FOFA query path used by manual preview, manual
// sync and scheduled refresh. It persists a run before making any outbound
// request, so quota failures and upstream errors remain auditable.
func (s *Server) executeFofaRun(ctx context.Context, store *db.AssetSourceStore, in fofaExecutionInput) (*fofaExecutionResult, error) {
	if in.Page <= 0 {
		in.Page = 1
	}
	if in.Pages <= 0 {
		in.Pages = 1
	}
	if in.Size <= 0 {
		in.Size = 100
	}
	cfg, err := store.GetConfig(db.AssetSourceFOFAKey)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || !cfg.Configured {
		return nil, fmt.Errorf("FOFA asset source is disabled or not configured")
	}
	fields, err := fofa.NormalizeFields(in.Fields)
	if err != nil {
		return nil, err
	}
	run, err := store.CreateRun(db.CreateAssetSourceRunReq{
		QueryID: in.QueryID, CompanyID: in.CompanyID, Query: in.Query,
		Fields: fields, Full: in.Full, Page: in.Page, Size: in.Size,
		CreatedBy: in.CreatedBy, Origin: in.Origin, RefreshPlanID: in.RefreshPlanID,
	})
	if err != nil {
		return nil, err
	}
	result := &fofaExecutionResult{Run: run, Fields: append([]string(nil), fields...)}
	fail := func(cause error) (*fofaExecutionResult, error) {
		_ = store.FailRun(run.ID, cause)
		if refreshed, getErr := store.GetRun(run.ID); getErr == nil {
			result.Run = refreshed
		}
		return result, cause
	}
	if err := store.EnsureLegacyAccount(); err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	var (
		all          []fofa.Item
		rawPages     [][]byte
		dropped      []string
		effective    = append([]string(nil), fields...)
		total        int
		consumed     float64
		apiQueries   int
		cachedPages  int
		fetchedPages int
		truncated    bool
		accountID    int64
	)
	seen := map[string]bool{}
	cacheTTL := time.Duration(cfg.CacheTTLSeconds) * time.Second
	now := time.Now()
	for offset := 0; offset < in.Pages; offset++ {
		page := in.Page + offset
		if page > 100 {
			truncated = true
			break
		}
		fetchedPages++
		pageResult := (*fofa.Result)(nil)
		cacheKey := db.FOFACacheKey(in.Query, effective, page, in.Size, in.Full)
		if cfg.CacheEnabled && cacheTTL > 0 {
			cached, cacheErr := store.GetFOFACache(cacheKey, now)
			if cacheErr != nil {
				log.Printf("[fofa] read cache run=%d page=%d: %v", run.ID, page, cacheErr)
			} else if cached != nil {
				pageResult = &fofa.Result{
					Total: cached.Total, Items: cached.Items, Fields: cached.Fields,
					DroppedFields: cached.DroppedFields, ConsumedFPoint: cached.ConsumedFPoint,
					Raw: cached.Raw,
				}
				cachedPages++
			}
		}
		if pageResult == nil {
			creds, reserveErr := store.ReserveFOFAAccountQuery(now)
			if reserveErr != nil {
				if errors.Is(reserveErr, db.ErrAssetSourceQuota) {
					return fail(fmt.Errorf("%w: configure another FOFA account or raise the monthly budget", reserveErr))
				}
				return fail(reserveErr)
			}
			if accountID == 0 {
				accountID = creds.Account.ID
			}
			client := fofa.Client{
				BaseURL:     creds.BaseURL,
				Email:       creds.Email,
				APIKey:      creds.APIKey,
				MinInterval: 1100 * time.Millisecond,
			}
			pageResult, err = client.Search(ctx, in.Query, effective, page, in.Size, in.Full)
			if err != nil {
				return fail(err)
			}
			apiQueries++
			if pageResult.ConsumedFPoint > 0 {
				_ = store.RecordFOFAFPointUsage(accountID, pageResult.ConsumedFPoint, time.Now())
			}
			if len(pageResult.Fields) > 0 {
				effective = append([]string(nil), pageResult.Fields...)
			}
			for _, field := range pageResult.DroppedFields {
				if !containsString(dropped, field) {
					dropped = append(dropped, field)
				}
			}
			if cfg.CacheEnabled && cacheTTL > 0 {
				if cacheErr := store.PutFOFACache(cacheKey, db.AssetSourceCacheEntry{
					Items: pageResult.Items, Total: pageResult.Total, Fields: pageResult.Fields,
					DroppedFields: pageResult.DroppedFields, ConsumedFPoint: pageResult.ConsumedFPoint,
					Raw: pageResult.Raw,
				}, cacheTTL, now); cacheErr != nil {
					log.Printf("[fofa] write cache run=%d page=%d: %v", run.ID, page, cacheErr)
				}
			}
		}
		if len(pageResult.Fields) > 0 {
			effective = append([]string(nil), pageResult.Fields...)
		}
		total = pageResult.Total
		consumed += pageResult.ConsumedFPoint
		if len(pageResult.Raw) > 0 {
			rawPages = append(rawPages, pageResult.Raw)
		}
		for _, item := range pageResult.Items {
			if item.ExternalID != "" {
				if seen[item.ExternalID] {
					continue
				}
				seen[item.ExternalID] = true
			}
			all = append(all, item)
		}
		if len(pageResult.Items) < in.Size || len(all) >= fofaSyncMaxRows {
			if len(all) >= fofaSyncMaxRows && offset+1 < in.Pages {
				truncated = true
			}
			break
		}
		if offset+1 < in.Pages {
			if err := sleepBetweenFofaPages(ctx); err != nil {
				return fail(err)
			}
		}
	}
	if len(effective) > 0 {
		_ = store.UpdateRunFields(run.ID, effective)
	}
	rawURI := ""
	if raw := joinFofaRawPages(rawPages); len(raw) > 0 {
		if saved, saveErr := s.saveFofaRaw(run.ID, raw); saveErr == nil {
			rawURI = saved
		}
	}
	if err := store.InsertRunItemsFrom(run.ID, 0, all); err != nil {
		return fail(err)
	}
	if err := store.FinishRunWithStats(run.ID, total, len(all), consumed, rawURI, apiQueries, cachedPages); err != nil {
		return fail(err)
	}
	if err := store.LinkRunAccount(run.ID, accountID); err != nil {
		log.Printf("[fofa] link run=%d account=%d: %v", run.ID, accountID, err)
	}
	var importResult *db.ImportAssetSourceRunResult
	if in.AutoImport && len(all) > 0 {
		if !in.Authorized {
			return fail(fmt.Errorf("%w: operator authorization confirmation is required for auto import", db.ErrAssetSourceValidation))
		}
		importResult, err = store.ImportRun(db.ImportAssetSourceRunReq{
			RunID: run.ID, CompanyID: in.CompanyID, ConfirmAuthorized: true,
			CreatedBy: in.CreatedBy,
		})
		if err != nil {
			return fail(err)
		}
	}
	run, err = store.GetRun(run.ID)
	if err != nil {
		return fail(err)
	}
	items, stored, err := store.ListRunItems(run.ID, 200, 0)
	if err != nil {
		return fail(err)
	}
	if in.RefreshPlanID > 0 {
		diff, diffErr := store.CreateRefreshPlanDiff(in.RefreshPlanID, run.ID)
		if diffErr != nil {
			log.Printf("[fofa] diff run=%d plan=%d: %v", run.ID, in.RefreshPlanID, diffErr)
		} else {
			result.Diff = diff
		}
	}
	result.Run = run
	result.Items = items
	result.Stored = stored
	result.Total = total
	result.PagesFetched = fetchedPages
	result.CachedPages = cachedPages
	result.APIQueries = apiQueries
	result.Truncated = truncated
	result.Fields = effective
	result.DroppedFields = dropped
	result.Import = importResult
	return result, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (s *Server) listFofaAccounts(w http.ResponseWriter, _ *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	if err := store.EnsureLegacyAccount(); err != nil {
		log.Printf("[fofa] migrate legacy account: %v", err)
	}
	items, err := store.ListAccounts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": items, "count": len(items)})
}

type fofaAccountBody struct {
	Label               string  `json:"label"`
	Email               string  `json:"email"`
	APIKey              string  `json:"api_key"`
	Enabled             bool    `json:"enabled"`
	Priority            int     `json:"priority"`
	MonthlyQueryBudget  int     `json:"monthly_query_budget"`
	MonthlyFPointBudget float64 `json:"monthly_fpoint_budget"`
}

func (b fofaAccountBody) input() db.AssetSourceAccountInput {
	return db.AssetSourceAccountInput{
		Label: b.Label, Email: b.Email, APIKey: b.APIKey, Enabled: b.Enabled,
		Priority: b.Priority, MonthlyQueryBudget: b.MonthlyQueryBudget,
		MonthlyFPointBudget: b.MonthlyFPointBudget,
	}
}

func (s *Server) createFofaAccount(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body fofaAccountBody
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	item, err := store.SaveAccount(0, body.input())
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"account": item})
}

func (s *Server) updateFofaAccount(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA account id")
	if !ok {
		return
	}
	var body fofaAccountBody
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	item, err := store.SaveAccount(id, body.input())
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": item})
}

func (s *Server) deleteFofaAccount(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA account id")
	if !ok {
		return
	}
	if err := store.DeleteAccount(id); err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) testFofaAccount(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA account id")
	if !ok {
		return
	}
	email, key, base, err := store.CredentialsForAccount(id)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	client := fofa.Client{
		BaseURL: base, Email: email, APIKey: key,
		MinInterval: 1100 * time.Millisecond, NoCache: true,
	}
	info, err := client.Info(ctx)
	if err != nil {
		_ = store.SetAccountTestResult(id, false, err.Error(), nil)
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = store.SetAccountTestResult(id, true, "", info)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "info": info})
}

func (s *Server) listFofaRefreshPlans(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	companyID, err := optionalPositiveInt64(r.URL.Query(), "company_id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListRefreshPlans(companyID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": items, "count": len(items)})
}

type fofaRefreshPlanBody struct {
	CompanyID       int64    `json:"company_id"`
	QueryID         int64    `json:"query_id"`
	Name            string   `json:"name"`
	Query           string   `json:"query"`
	Fields          []string `json:"fields"`
	Full            bool     `json:"full"`
	Page            int      `json:"page"`
	Pages           int      `json:"pages"`
	Size            int      `json:"size"`
	IntervalMinutes int      `json:"interval_minutes"`
	AutoImport      bool     `json:"auto_import"`
	Authorized      bool     `json:"authorized"`
	Enabled         bool     `json:"enabled"`
	NextRunAt       string   `json:"next_run_at"`
}

func (b fofaRefreshPlanBody) input(createdBy string) db.AssetSourceRefreshPlanInput {
	in := db.AssetSourceRefreshPlanInput{
		CompanyID: b.CompanyID, QueryID: b.QueryID, Name: b.Name, Query: b.Query,
		Fields: strings.Join(b.Fields, ","), Full: b.Full, Page: b.Page,
		Pages: b.Pages, Size: b.Size, IntervalMinutes: b.IntervalMinutes,
		AutoImport: b.AutoImport, Authorized: b.Authorized, Enabled: b.Enabled,
		CreatedBy: createdBy,
	}
	if raw := strings.TrimSpace(b.NextRunAt); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			in.NextRunAt = t
		}
	}
	return in
}

func (s *Server) createFofaRefreshPlan(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	var body fofaRefreshPlanBody
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	item, err := store.CreateRefreshPlan(body.input(s.approver(r)))
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"plan": item})
}

func (s *Server) updateFofaRefreshPlan(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA refresh plan id")
	if !ok {
		return
	}
	var body fofaRefreshPlanBody
	if !decodeAssetSourceBody(w, r, &body) {
		return
	}
	item, err := store.UpdateRefreshPlan(id, body.input(s.approver(r)))
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": item})
}

func (s *Server) deleteFofaRefreshPlan(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA refresh plan id")
	if !ok {
		return
	}
	if err := store.DeleteRefreshPlan(id); err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) setFofaRefreshPlanEnabled(w http.ResponseWriter, r *http.Request, enabled bool) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA refresh plan id")
	if !ok {
		return
	}
	if err := store.SetRefreshPlanEnabled(id, enabled); err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	item, err := store.GetRefreshPlan(id)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": item})
}

func (s *Server) pauseFofaRefreshPlan(w http.ResponseWriter, r *http.Request) {
	s.setFofaRefreshPlanEnabled(w, r, false)
}

func (s *Server) resumeFofaRefreshPlan(w http.ResponseWriter, r *http.Request) {
	s.setFofaRefreshPlanEnabled(w, r, true)
}

func (s *Server) runFofaRefreshPlanNow(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA refresh plan id")
	if !ok {
		return
	}
	plan, err := store.GetRefreshPlan(id)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	queryID := int64(0)
	if plan.QueryID != nil {
		queryID = *plan.QueryID
	}
	run, err := s.executeFofaRun(r.Context(), store, fofaExecutionInput{
		QueryID: queryID, CompanyID: plan.CompanyID, Query: plan.Query,
		Fields: splitCSVFofa(plan.Fields), Full: plan.Full, Page: plan.Page,
		Pages: plan.Pages, Size: plan.Size, AutoImport: plan.AutoImport,
		Authorized: plan.Authorized, CreatedBy: s.approver(r),
		Origin: "scheduled-manual", RefreshPlanID: plan.ID,
	})
	if err != nil {
		_ = store.FinishRefreshPlan(plan.ID, 0, "failed", err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "run": run})
		return
	}
	_ = store.FinishRefreshPlan(plan.ID, run.Run.ID, "succeeded", "")
	writeJSON(w, http.StatusOK, map[string]any{
		"run": run.Run, "items": run.Items, "count": len(run.Items),
		"stored": run.Stored, "total": run.Total, "pages_fetched": run.PagesFetched,
		"cached_pages": run.CachedPages, "api_queries": run.APIQueries,
		"fields": run.Fields, "dropped_fields": run.DroppedFields,
		"truncated": run.Truncated, "import": run.Import, "diff": run.Diff,
	})
}

func (s *Server) clearFofaCache(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	deleted, err := store.DeleteExpiredFOFACache(time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) getFofaRunDiff(w http.ResponseWriter, r *http.Request) {
	store := s.assetSources(w)
	if store == nil {
		return
	}
	id, ok := assetSourceID(w, r, "invalid FOFA diff id")
	if !ok {
		return
	}
	diff, err := store.GetRunDiff(id)
	if err != nil {
		writeAssetSourceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diff": diff})
}

func splitCSVFofa(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := []string{}
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
