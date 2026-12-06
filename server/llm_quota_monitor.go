package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/notify"
)

const (
	settingLLMQuotaAlertsEnabled = "llm_quota_alerts_enabled"
	llmQuotaMonitorInterval      = 30 * time.Minute
	llmQuotaMonitorFirstDelay    = 90 * time.Second
	llmQuotaMonitorWorkers       = 2
)

// llmQuotaMonitor periodically checks quota for profiles whose channels opted
// into quota alerts. It never performs chat/connection tests: that keeps the
// background cost to the provider's quota endpoint and avoids consuming tokens.
type llmQuotaMonitor struct {
	s  *Server
	pg *db.DB
}

func newLLMQuotaMonitor(s *Server) *llmQuotaMonitor {
	return &llmQuotaMonitor{s: s, pg: s.m.pg}
}

func (m *llmQuotaMonitor) Run(ctx context.Context) {
	if m.pg == nil {
		return
	}
	first := time.NewTimer(llmQuotaMonitorFirstDelay)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
		m.step(ctx)
	}
	t := time.NewTicker(llmQuotaMonitorInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.step(ctx)
		}
	}
}

func (m *llmQuotaMonitor) step(ctx context.Context) {
	if !m.wanted(ctx) {
		return
	}
	profiles, err := m.s.llmCheckProfiles(m.pg, nil)
	if err != nil {
		log.Printf("[llm-quota] list profiles: %v", err)
		return
	}
	if len(profiles) == 0 {
		return
	}
	records, err := m.pg.LoadLLMProviderChecks(profileIDs(profiles))
	if err != nil {
		log.Printf("[llm-quota] load checks: %v", err)
		return
	}
	previous := make(map[int64]llmProviderCheck, len(records))
	for _, rec := range records {
		var check llmProviderCheck
		if json.Unmarshal(rec.Result, &check) == nil {
			normalizeLLMCheck(&check)
			previous[rec.ProfileID] = check
		}
	}

	jobs := make(chan *db.LLMProfile)
	var wg sync.WaitGroup
	workers := min(llmQuotaMonitorWorkers, len(profiles))
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if ctx.Err() != nil {
					return
				}
				check := previous[p.ID]
				if check.ID == "" {
					check = emptyLLMProviderCheck(p.ID)
				}
				check.ProfileID, check.ID = p.ID, i64s(p.ID)
				check.Quota = m.s.checkLLMQuota(ctx, p)
				m.s.llmQuota.Observe(p.ID, check.Quota)
				normalizeLLMCheck(&check)
				if raw, err := json.Marshal(check); err == nil {
					if err := m.pg.SaveLLMProviderCheck(p.ID, raw); err != nil {
						log.Printf("[llm-quota] persist profile %d: %v", p.ID, err)
					}
				}
				m.emit(ctx, p, check.Quota)
			}
		}()
	}
	for _, p := range profiles {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
}

func (m *llmQuotaMonitor) wanted(ctx context.Context) bool {
	if !m.pg.GetBool(settingNotifyEnabled, true) || !m.pg.GetBool(settingLLMQuotaAlertsEnabled, true) {
		return false
	}
	channels, err := m.pg.ListNotificationChannels(ctx)
	if err != nil {
		return false
	}
	for _, ch := range channels {
		if !ch.IsEnabled() || ch.Mode != db.NotifyModeRealtime {
			continue
		}
		if notify.ParseFilter(ch.Filter).OnQuotaAlert {
			return true
		}
	}
	return false
}

type quotaAlert struct {
	title     string
	summary   string
	dedupeKey string
	window    string
	threshold int
	used      float64
	resetsAt  string
	balance   string
}

func quotaAlertsFor(p *db.LLMProfile, quota llmQuotaCheck) []quotaAlert {
	if p == nil || quota.Status != llmCheckOK {
		return nil
	}
	now := time.Now().UTC()
	var out []quotaAlert
	for _, w := range quota.Windows {
		if w.Unlimited || w.Used < 80 {
			continue
		}
		threshold := 80
		if w.Used >= 90 {
			threshold = 90
		}
		resetKey := now.Format("2006-01-02")
		resetText := ""
		if w.ResetsAt != nil {
			resetKey = w.ResetsAt.UTC().Format(time.RFC3339)
			resetText = " · resets " + w.ResetsAt.Local().Format("2006-01-02 15:04")
		} else if w.Span != "" {
			resetText = " · " + w.Span + " window"
		}
		window := strings.TrimSpace(w.Name)
		if window == "" {
			window = "quota"
		}
		out = append(out, quotaAlert{
			title:     fmt.Sprintf("LLM quota %d%% · %s", threshold, p.Name),
			summary:   fmt.Sprintf("%s window is %.0f%% used%s", window, w.Used, resetText),
			dedupeKey: fmt.Sprintf("llm-quota:%d:%s:%d:%s", p.ID, window, threshold, resetKey),
			window:    window, threshold: threshold, used: w.Used, resetsAt: resetKey,
		})
	}
	// A balance-only account (no percentage windows) is exhausted at zero.
	if len(quota.Windows) == 0 && quota.Balance != nil && quota.Balance.Amount <= 0 {
		day := now.Format("2006-01-02")
		out = append(out, quotaAlert{
			title:   "LLM balance exhausted · " + p.Name,
			summary: "Remaining balance: " + quota.Balance.Display,
			dedupeKey: fmt.Sprintf("llm-balance:%d:%s:%s", p.ID,
				strings.ToUpper(quota.Balance.Currency), day),
			balance: quota.Balance.Display,
		})
	}
	return out
}

func (m *llmQuotaMonitor) emit(ctx context.Context, p *db.LLMProfile, quota llmQuotaCheck) {
	alerts := quotaAlertsFor(p, quota)
	if len(alerts) == 0 {
		return
	}
	base := notifyPublicBaseURL(m.pg)
	detailURL := ""
	if base != "" {
		detailURL = base + "/system/llm"
	}
	for _, alert := range alerts {
		snap := notify.Snapshot{
			Kind:        notify.EventLLMQuotaAlert,
			Headline:    alert.title,
			Summary:     alert.summary,
			DetailURL:   detailURL,
			ProfileName: p.Name,
			Window:      alert.window,
			Threshold:   alert.threshold,
			Used:        alert.used,
			ResetsAt:    alert.resetsAt,
			Balance:     alert.balance,
		}
		id, inserted, err := m.pg.AddNotificationEventDeduped(ctx, notify.EventLLMQuotaAlert, 0, snap, alert.dedupeKey)
		if err != nil {
			log.Printf("[llm-quota] enqueue profile %d: %v", p.ID, err)
			continue
		}
		if inserted {
			log.Printf("[llm-quota] alert queued profile=%d event=%d: %s", p.ID, id, alert.title)
		}
	}
}
