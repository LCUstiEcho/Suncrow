package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/notify"
)

// companyChangeMonitor turns persisted risk transitions, collection source
// health regressions and stale asset summaries into deduplicated notification
// events. It only reads data: every state change still happens in its own
// workflow, notifications are a view on top.
type companyChangeMonitor struct {
	s          *Server
	riskCursor int64
	initialized bool
	tick       int
}

func newCompanyChangeMonitor(s *Server) *companyChangeMonitor {
	return &companyChangeMonitor{s: s}
}

func (m *companyChangeMonitor) Run(ctx context.Context) {
	if m.s.m == nil || m.s.m.pg == nil {
		return
	}
	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if !m.initialized {
			m.riskCursor = m.maxRiskEventID(ctx)
			m.initialized = true
		}
		m.scanRiskChanges(ctx)
		if m.tick%6 == 0 {
			m.scanSourceHealth(ctx)
			m.scanStaleAssets(ctx)
		}
		m.tick++
		timer.Reset(5 * time.Minute)
	}
}

func (m *companyChangeMonitor) maxRiskEventID(ctx context.Context) int64 {
	var id int64
	if err := m.s.m.pg.QueryRowContext(ctx, `SELECT COALESCE(max(id),0) FROM risk_intel_match_events`).Scan(&id); err != nil {
		log.Printf("[change-monitor] risk event cursor: %v", err)
	}
	return id
}

func notifyBaseURL(pg *db.DB) string {
	if pg == nil {
		return ""
	}
	return strings.TrimRight(notifyPublicBaseURL(pg), "/")
}

func (m *companyChangeMonitor) scanRiskChanges(ctx context.Context) {
	rows, err := m.s.m.pg.QueryContext(ctx, `
SELECT e.id, e.cve_id, e.asset_ref_id, e.event_kind,
       e.from_triage_state, e.to_triage_state,
       e.from_evidence_level, e.to_evidence_level,
       e.reason, COALESCE(c.name,''),
       COALESCE(NULLIF(r.display_name,''), r.ref_key), r.plane
FROM risk_intel_match_events e
JOIN asset_refs r ON r.id=e.asset_ref_id
LEFT JOIN asset_owner_scopes so ON so.id=r.owner_scope_id
LEFT JOIN companies c ON c.id=so.company_id
WHERE e.id > $1
ORDER BY e.id
LIMIT 200`, m.riskCursor)
	if err != nil {
		log.Printf("[change-monitor] risk events: %v", err)
		return
	}
	defer rows.Close()
	base := notifyBaseURL(m.s.m.pg)
	type event struct {
		id                                    int64
		cve, kind, fromTriage, toTriage       string
		fromEvidence, toEvidence, reason      string
		company, assetName, plane             string
		assetRefID                            int64
	}
	events := []event{}
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.id, &e.cve, &e.assetRefID, &e.kind, &e.fromTriage, &e.toTriage,
			&e.fromEvidence, &e.toEvidence, &e.reason, &e.company, &e.assetName, &e.plane); err != nil {
			log.Printf("[change-monitor] risk event scan: %v", err)
			return
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[change-monitor] risk events rows: %v", err)
		return
	}
	for _, e := range events {
		if e.id > m.riskCursor {
			m.riskCursor = e.id
		}
		headline := ""
		switch e.kind {
		case "evidence":
			from := e.fromEvidence
			if from == "" {
				from = "unknown"
			}
			headline = fmt.Sprintf("%s evidence %s → %s", e.cve, from, e.toEvidence)
		case "triage":
			headline = fmt.Sprintf("%s triage %s → %s", e.cve, e.fromTriage, e.toTriage)
		case "finding_link", "finding_create":
			headline = fmt.Sprintf("%s linked to a finding", e.cve)
		default:
			headline = fmt.Sprintf("%s updated (%s)", e.cve, e.kind)
		}
		if e.assetName != "" {
			headline += " · " + e.assetName
		}
		summary := fmt.Sprintf("Company: %s · Asset: %s · Event: %s", nonEmpty(e.company, "-"), nonEmpty(e.assetName, "-"), e.kind)
		if trimmed := strings.TrimSpace(e.reason); trimmed != "" {
			summary += " · Reason: " + trimmed
		}
		detailURL := base + "/scan/risk-calendar"
		if e.plane == db.AssetPlaneExternal && e.assetRefID > 0 {
			detailURL = fmt.Sprintf("%s/function/assets?plane=external&ref=%d", base, e.assetRefID)
		}
		snap := notify.Snapshot{
			Kind: notify.EventRiskStateChanged, Headline: headline, Summary: summary, DetailURL: detailURL,
			CVEID: e.cve, RiskEventID: e.id, AssetRefID: e.assetRefID,
			FromState: firstNonEmptyString(e.fromTriage, e.fromEvidence),
			ToState:   firstNonEmptyString(e.toTriage, e.toEvidence),
		}
		if _, _, err := m.s.m.pg.AddNotificationEventDeduped(ctx, notify.EventRiskStateChanged, 0, snap,
			fmt.Sprintf("risk-change:%d", e.id)); err != nil {
			log.Printf("[change-monitor] risk notify event=%d: %v", e.id, err)
		}
	}
}

func (m *companyChangeMonitor) scanSourceHealth(ctx context.Context) {
	rows, err := m.s.m.pg.QueryContext(ctx, `
SELECT src.id, src.source_kind, src.plane, COALESCE(NULLIF(src.name,''), src.source_kind),
       COALESCE(src.last_error,''), src.enabled, src.status,
       COALESCE(c.name,''), COALESCE(c.id,0)
FROM asset_plane_sources src
JOIN asset_owner_scopes so ON so.id=src.owner_scope_id
LEFT JOIN companies c ON c.id=so.company_id
WHERE so.company_id IS NOT NULL`)
	if err != nil {
		log.Printf("[change-monitor] source health: %v", err)
		return
	}
	defer rows.Close()
	base := notifyBaseURL(m.s.m.pg)
	day := time.Now().UTC().Format("20060102")
	type source struct {
		id                                    int64
		kind, plane, name, lastError          string
		enabled                               bool
		status, company                      string
		companyID                             int64
	}
	sources := []source{}
	for rows.Next() {
		var item source
		if err := rows.Scan(&item.id, &item.kind, &item.plane, &item.name, &item.lastError,
			&item.enabled, &item.status, &item.company, &item.companyID); err != nil {
			log.Printf("[change-monitor] source scan: %v", err)
			return
		}
		sources = append(sources, item)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[change-monitor] source rows: %v", err)
		return
	}
	for _, item := range sources {
		state := ""
		switch {
		case !item.enabled:
			state = "disabled"
		case item.status == "error" || strings.TrimSpace(item.lastError) != "":
			state = "error"
		}
		if state == "" {
			continue
		}
		headline := fmt.Sprintf("Collection source %s: %s", state, item.name)
		if item.company != "" {
			headline += " · " + item.company
		}
		summary := fmt.Sprintf("Plane: %s · Source kind: %s", item.plane, item.kind)
		if strings.TrimSpace(item.lastError) != "" {
			summary += " · Last error: " + strings.TrimSpace(item.lastError)
		}
		detailURL := base + "/function/assets/gaps?plane=" + item.plane
		snap := notify.Snapshot{
			Kind: notify.EventSourceHealth, Headline: headline, Summary: summary, DetailURL: detailURL,
			SourceID: item.id, SourceKind: item.kind, Plane: item.plane, SourceStat: state,
		}
		signature := sha256.Sum256([]byte(item.lastError))
		dedupe := fmt.Sprintf("source-health:%d:%s:%x:%s", item.id, state, signature[:6], day)
		if _, _, err := m.s.m.pg.AddNotificationEventDeduped(ctx, notify.EventSourceHealth, 0, snap, dedupe); err != nil {
			log.Printf("[change-monitor] source notify id=%d: %v", item.id, err)
		}
	}
}

func (m *companyChangeMonitor) scanStaleAssets(ctx context.Context) {
	rows, err := m.s.m.pg.QueryContext(ctx, `
SELECT so.company_id, COALESCE(c.name,''), r.plane, count(*)
FROM asset_refs r
JOIN asset_owner_scopes so ON so.id=r.owner_scope_id
LEFT JOIN companies c ON c.id=so.company_id
WHERE so.company_id IS NOT NULL
  AND r.archived_at IS NULL AND r.merged_into_ref_id IS NULL
  AND (r.last_seen IS NULL OR r.last_seen < now() - ($1 * interval '1 day'))
GROUP BY so.company_id, c.name, r.plane
HAVING count(*) > 0`, db.AssetFreshnessStaleDays)
	if err != nil {
		log.Printf("[change-monitor] stale assets: %v", err)
		return
	}
	defer rows.Close()
	base := notifyBaseURL(m.s.m.pg)
	day := time.Now().UTC().Format("20060102")
	type row struct {
		companyID       int64
		company, plane  string
		count           int64
	}
	items := []row{}
	for rows.Next() {
		var item row
		if err := rows.Scan(&item.companyID, &item.company, &item.plane, &item.count); err != nil {
			log.Printf("[change-monitor] stale scan: %v", err)
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[change-monitor] stale rows: %v", err)
		return
	}
	for _, item := range items {
		company := item.company
		if company == "" {
			company = fmt.Sprintf("company #%d", item.companyID)
		}
		headline := fmt.Sprintf("%d stale assets in %s (%s)", item.count, company, item.plane)
		summary := fmt.Sprintf("Assets whose last observation is older than %d days.", db.AssetFreshnessStaleDays)
		detailURL := fmt.Sprintf("%s/function/assets?plane=%s&owner_scope=company:%d", base, item.plane, item.companyID)
		snap := notify.Snapshot{
			Kind: notify.EventAssetStale, Headline: headline, Summary: summary, DetailURL: detailURL,
			CompanyName: company, Plane: item.plane, AssetCount: item.count,
		}
		dedupe := fmt.Sprintf("asset-stale:%d:%s:%s", item.companyID, item.plane, day)
		if _, _, err := m.s.m.pg.AddNotificationEventDeduped(ctx, notify.EventAssetStale, 0, snap, dedupe); err != nil {
			log.Printf("[change-monitor] stale notify company=%d: %v", item.companyID, err)
		}
	}
}

func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
