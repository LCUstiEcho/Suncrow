package server

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	riskReviewDefaultBatchSize    = 4
	riskReviewMaxBatchSize        = 20
	riskReviewDefaultDailyLimit   = 200
	riskReviewDefaultSweepTick    = 10 * time.Minute
	riskReviewVerifyDefaultWindow = 30 * time.Minute
	riskReviewVerifyDefaultQueue  = 200
	riskReviewSweepStartupDelay   = 20 * time.Second
	riskReviewWorkerTick          = 5 * time.Second
	riskReviewReaperTick          = 30 * time.Second
	riskReviewRunLease            = 3 * time.Minute
)

const (
	settingRiskAIReviewEnabled   = "risk_ai_review_enabled"
	settingRiskAIRefreshOutdated = "risk_ai_refresh_outdated"
	settingRiskRuleAutoApply     = "risk_rule_auto_apply"
	settingRiskVerifyEnabled     = "risk_verify_enabled"
	settingRiskVerifyAuto        = "risk_verify_auto"
	settingRiskPOCEnabled        = "risk_poc_enabled"
	settingRiskAIDailyLimit      = "risk_ai_daily_limit"
)

// riskReviewSweepWake nudges the leader's sweep loop. It is best-effort: the
// periodic tick still covers a missed wake-up or a leader hand-off.
var riskReviewSweepWake = make(chan struct{}, 1)

func wakeRiskReviewSweep() {
	select {
	case riskReviewSweepWake <- struct{}{}:
	default:
	}
}

func riskEnvTrue(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func riskEnvInt(key string, fallback, min, max int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	if min > 0 && value < min {
		value = min
	}
	if max > 0 && value > max {
		value = max
	}
	return value
}

func riskEnvDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

type riskReviewConfig struct {
	aiEnabled        bool
	aiProfileID      int64
	batchSize        int
	dailyLimit       int
	language         string
	sendIdentifiers  bool
	companies        map[int64]bool
	sweepInterval    time.Duration
	ruleAutoApply    bool
	refreshOutdated  bool
	verifyEnabled    bool
	verifyAuto       bool
	verifyMaxRunning int
	verifyMaxQueued  int
	pocEnabled       bool
	pocMaxRunning    int
	verifyDeadline   time.Duration
}

func loadRiskReviewConfig() riskReviewConfig {
	cfg := riskReviewConfig{
		aiEnabled:        riskEnvTrue("SUNCROW_RISK_AI_REVIEW"),
		batchSize:        riskEnvInt("SUNCROW_RISK_AI_BATCH_SIZE", riskReviewDefaultBatchSize, 1, riskReviewMaxBatchSize),
		dailyLimit:       riskEnvInt("SUNCROW_RISK_AI_DAILY_CALL_LIMIT", riskReviewDefaultDailyLimit, 1, 100000),
		language:         strings.TrimSpace(os.Getenv("SUNCROW_RISK_AI_LANGUAGE")),
		sendIdentifiers:  riskEnvTrue("SUNCROW_RISK_AI_SEND_ASSET_IDENTIFIERS"),
		sweepInterval:    riskEnvDuration("SUNCROW_RISK_REVIEW_SWEEP_INTERVAL", riskReviewDefaultSweepTick),
		ruleAutoApply:    riskEnvTrue("SUNCROW_RISK_RULE_AUTO_APPLY"),
		refreshOutdated:  riskEnvTrue("SUNCROW_RISK_AI_REFRESH_OUTDATED"),
		verifyEnabled:    riskEnvTrue("SUNCROW_RISK_VERIFY"),
		verifyAuto:       riskEnvTrue("SUNCROW_RISK_VERIFY_AUTO"),
		verifyMaxRunning: riskEnvInt("SUNCROW_RISK_VERIFY_MAX_CONCURRENT", 1, 1, 100),
		verifyMaxQueued:  riskEnvInt("SUNCROW_RISK_VERIFY_MAX_QUEUE", riskReviewVerifyDefaultQueue, 1, 10000),
		pocEnabled:       riskEnvTrue("SUNCROW_RISK_POC"),
		pocMaxRunning:    riskEnvInt("SUNCROW_RISK_POC_MAX_CONCURRENT", 1, 1, 100),
		verifyDeadline:   riskEnvDuration("SUNCROW_RISK_VERIFY_DEADLINE", riskReviewVerifyDefaultWindow),
		companies:        map[int64]bool{},
	}
	if cfg.language == "" {
		cfg.language = "zh-CN"
	}
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_RISK_AI_PROFILE_ID")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			cfg.aiProfileID = v
		}
	}
	for _, part := range strings.Split(strings.TrimSpace(os.Getenv("SUNCROW_RISK_AI_COMPANIES")), ",") {
		if v, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && v > 0 {
			cfg.companies[v] = true
		}
	}
	return cfg
}

// loadRiskReviewConfig overlays operator-visible database settings on top of
// the environment defaults. Unset keys keep the environment value, so existing
// deployments and tests continue to work unchanged.
func (s *Server) loadRiskReviewConfig() riskReviewConfig {
	cfg := loadRiskReviewConfig()
	if s == nil || s.m == nil {
		return cfg
	}
	pg := s.m.PG()
	if pg == nil {
		return cfg
	}
	cfg.aiEnabled = pg.GetBool(settingRiskAIReviewEnabled, cfg.aiEnabled)
	cfg.refreshOutdated = pg.GetBool(settingRiskAIRefreshOutdated, cfg.refreshOutdated)
	cfg.ruleAutoApply = pg.GetBool(settingRiskRuleAutoApply, cfg.ruleAutoApply)
	cfg.verifyEnabled = pg.GetBool(settingRiskVerifyEnabled, cfg.verifyEnabled)
	cfg.verifyAuto = pg.GetBool(settingRiskVerifyAuto, cfg.verifyAuto)
	cfg.pocEnabled = pg.GetBool(settingRiskPOCEnabled, cfg.pocEnabled)
	if raw, ok, err := pg.GetSetting(settingRiskAIDailyLimit); err == nil && ok {
		if value, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && value > 0 && value <= 100000 {
			cfg.dailyLimit = value
		}
	}
	if !cfg.verifyEnabled {
		cfg.verifyAuto = false
	}
	return cfg
}

func (c riskReviewConfig) companyAllowed(companyID int64) bool {
	if !c.aiEnabled {
		return false
	}
	if len(c.companies) == 0 {
		return true
	}
	return c.companies[companyID]
}

// riskReviewSweeper refreshes fact digests, generates deterministic rule
// suggestions, applies the whitelisted rule auto-close/reopen and enqueues AI
// runs. It is registered as a singleton role so only the leader runs it.
type riskReviewSweeper struct {
	s        *Server
	interval time.Duration
}

func newRiskReviewSweeper(s *Server) *riskReviewSweeper {
	return &riskReviewSweeper{s: s, interval: s.loadRiskReviewConfig().sweepInterval}
}

func (r *riskReviewSweeper) Run(ctx context.Context) {
	if r.s == nil || r.s.m == nil || r.s.m.PG() == nil {
		return
	}
	timer := time.NewTimer(riskReviewSweepStartupDelay)
	defer timer.Stop()
	var lastRetention time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-riskReviewSweepWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		if err := r.s.runRiskReviewSweep(ctx); err != nil {
			log.Printf("[risk-review] sweep: %v", err)
		}
		if lastRetention.IsZero() || time.Since(lastRetention) >= 24*time.Hour {
			lastRetention = time.Now()
			if result, err := r.s.m.PG().RiskCalendar().CleanupRiskReviewRetention(ctx, time.Now().UTC()); err != nil {
				log.Printf("[risk-review] retention cleanup: %v", err)
			} else if result.SupersededSuggestions+result.Runs+result.Verifications+result.DailyUsage > 0 {
				log.Printf("[risk-review] retention cleanup removed superseded=%d runs=%d verifications=%d usage=%d",
					result.SupersededSuggestions, result.Runs, result.Verifications, result.DailyUsage)
			}
		}
		timer.Reset(r.interval)
	}
}

func riskRuleAutoCloseEligible(rule *riskRuleSuggestion) bool {
	if rule == nil || rule.Verdict != "already_covered" {
		return false
	}
	return rule.RuleID == "linked_finding_resolved" || rule.RuleID == "linked_finding_open"
}

func (s *Server) runRiskReviewSweep(ctx context.Context) error {
	pg := s.m.PG()
	if pg == nil {
		return nil
	}
	cfg := s.loadRiskReviewConfig()
	store := pg.RiskCalendar()
	afterID := int64(0)
	aiCandidates := map[int64][]int64{}
	aiCandidateTotal := 0
	const maxAutoCandidates = 400
	for {
		ids, err := store.ListActiveRiskReviewMatchIDs(ctx, afterID, 200)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		afterID = ids[len(ids)-1]
		factsList, err := store.RiskReviewFacts(ctx, ids)
		if err != nil {
			return err
		}
		activeRule, err := store.ActiveRiskReviewRuleSuggestions(ctx, ids)
		if err != nil {
			return err
		}
		latestAI := map[int64]map[string]string{}
		outdatedAI := map[int64]bool{}
		if cfg.companyAllowed(0) || len(cfg.companies) > 0 {
			if latestAI, err = store.LatestRiskReviewDigests(ctx, ids); err != nil {
				return err
			}
			if cfg.refreshOutdated {
				if outdatedAI, err = store.ActiveRiskReviewOutdatedAIMatches(ctx, ids); err != nil {
					return err
				}
			}
		}
		for _, facts := range factsList {
			digest := facts.Digest()
			if digest == "" {
				continue
			}
			if digest != facts.StoredDigest {
				if err := store.UpdateRiskReviewFactsSnapshot(ctx, facts.MatchID, digest); err != nil {
					return err
				}
				facts.StoredDigest = digest
			}
			rule := evaluateRiskReviewRules(facts)
			if cfg.ruleAutoApply && facts.TriageSource == "rule" && facts.TriageState == "closed" {
				stillApplies := riskRuleAutoCloseEligible(rule)
				if _, err := store.ReopenRiskReviewRuleAutoClose(ctx, facts.MatchID, stillApplies, digest); err != nil {
					return err
				}
			}
			if rule != nil {
				existing, hasExisting := activeRule[facts.MatchID]
				unchanged := hasExisting && existing.FactsDigest == digest && existing.RuleID == rule.RuleID &&
					existing.RulesetVersion == db.RiskReviewRulesetVersion
				var saved *db.RiskReviewSuggestion
				if !unchanged {
					saved, err = store.SaveRiskReviewSuggestion(ctx, riskRuleSuggestionInput(facts, digest, rule))
					if err != nil {
						return err
					}
				} else {
					value := existing
					saved = &value
				}
				if cfg.ruleAutoApply && riskRuleAutoCloseEligible(rule) && saved != nil {
					if _, err := store.ApplyRiskReviewRuleAutoClose(ctx, facts.MatchID, saved.ID, rule.RuleID, digest); err != nil {
						return err
					}
				}
			}
			if cfg.aiEnabled && aiCandidateTotal < maxAutoCandidates && cfg.companyAllowed(facts.CompanyID) {
				latest := ""
				if m := latestAI[facts.MatchID]; m != nil {
					latest = m[db.RiskReviewSourceAI]
				}
				needsAI := latest != digest
				if !needsAI && cfg.refreshOutdated && outdatedAI[facts.MatchID] {
					needsAI = true
				}
				if needsAI {
					aiCandidates[facts.CompanyID] = append(aiCandidates[facts.CompanyID], facts.MatchID)
					aiCandidateTotal++
				}
			}
		}
		if len(ids) < 200 {
			break
		}
	}
	if aiCandidateTotal > 0 {
		used, err := store.RiskReviewDailyCallsUsed(ctx)
		if err != nil {
			return err
		}
		gateReason := ""
		if used < cfg.dailyLimit {
			gateReason, err = store.RiskReviewAutoRunGate(ctx, time.Now().UTC().Add(-cfg.sweepInterval))
			if err != nil {
				return err
			}
		}
		if used < cfg.dailyLimit && gateReason == "" {
			for companyID, ids := range aiCandidates {
				for start := 0; start < len(ids); start += db.RiskReviewMaxIDsPerRun {
					end := start + db.RiskReviewMaxIDsPerRun
					if end > len(ids) {
						end = len(ids)
					}
					_, err := store.CreateRiskReviewRun(ctx, db.RiskReviewRunInput{
						CompanyID: companyID, Trigger: "auto", Mode: "ids", MatchIDs: ids[start:end],
						Language: cfg.language, RulesetVersion: db.RiskReviewRulesetVersion,
						PromptVersion: db.RiskReviewPromptVersion, Limit: len(ids[start:end]),
					})
					if err != nil {
						return err
					}
				}
			}
		}
	}
	if cfg.verifyEnabled && cfg.verifyAuto {
		if err := s.runRiskAutoVerifications(ctx, cfg); err != nil {
			return err
		}
	}
	return nil
}
