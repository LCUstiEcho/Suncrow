package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// C2Credential is the operator mTLS bundle and per-RPC token sent to the local
// Sliver adapter. It is decrypted in panel memory only and never written back
// by the adapter.
type C2Credential struct {
	Cert  string `json:"cert"`
	Key   string `json:"key"`
	CA    string `json:"ca"`
	Token string `json:"token"`
}

// C2ProviderCredential decrypts the sealed credential column. The provider
// row itself is never returned with the credential material.
func (d *DB) C2ProviderCredential(ctx context.Context, id int64) (*C2Credential, error) {
	if id <= 0 {
		return nil, ErrC2ProviderNotFound
	}
	var raw string
	err := d.QueryRowContext(ctx, `SELECT credential::text FROM c2_providers WHERE id=$1`, id).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, ErrC2ProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	if raw == "" || raw == "{}" {
		return nil, fmt.Errorf("%w: credential is not configured", ErrC2ProviderInvalid)
	}
	plain, err := openSecret(colC2Credential, raw)
	if err != nil {
		return nil, err
	}
	var cred C2Credential
	if err := json.Unmarshal([]byte(plain), &cred); err != nil {
		return nil, fmt.Errorf("%w: credential is not valid JSON", ErrC2ProviderInvalid)
	}
	if strings.TrimSpace(cred.Cert) == "" || strings.TrimSpace(cred.Key) == "" || strings.TrimSpace(cred.CA) == "" {
		return nil, fmt.Errorf("%w: credential requires cert, key and ca", ErrC2ProviderInvalid)
	}
	return &cred, nil
}

// C2SessionSnapshot is one session/beacon reported by the Sliver adapter.
// RemoteAddress and ProxyURL are display-only: they can be pivot or WireGuard
// addresses and never become target_host.
type C2SessionSnapshot struct {
	ExternalID    string `json:"external_id"`
	SessionKind   string `json:"session_kind"` // interactive | beacon
	SliverName    string `json:"sliver_name"`
	Hostname      string `json:"hostname"`
	InternalIP    string `json:"internal_ip,omitempty"`
	ExternalIP    string `json:"external_ip,omitempty"`
	Username      string `json:"username"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	PID           int    `json:"pid"`
	ProcessName   string `json:"process_name"`
	Transport     string `json:"transport"`
	RemoteAddress string `json:"remote_address"`
	ActiveC2      string `json:"active_c2"`
	ProxyURL      string `json:"proxy_url"`
	Version       string `json:"version"`
	Integrity     string `json:"integrity"`
	PeerID        string `json:"peer_id"`
	IsAdmin       bool   `json:"is_admin"`
	IsDead        bool   `json:"is_dead"`
	FirstContact  int64  `json:"first_contact"`
	LastCheckin   int64  `json:"last_checkin"`
	NextCheckin   int64  `json:"next_checkin"`
	Interval      int64  `json:"interval"`
	Jitter        int64  `json:"jitter"`
	URL           string `json:"url,omitempty"`
}

type C2SyncSummary struct {
	Seen           int    `json:"seen"`
	Inserted       int    `json:"inserted"`
	Updated        int    `json:"updated"`
	Reopened       int    `json:"reopened"`
	Changed        int    `json:"target_changed"`
	Closed         int    `json:"closed"`
	KilledHit      int    `json:"killed_hit"`
	ListenersSeen  int    `json:"listeners_seen"`
	ListenersStale int    `json:"listeners_stale"`
	ListenerError  string `json:"listener_error,omitempty"`
}

type c2ExistingSession struct {
	id                 int64
	targetHost         string
	targetHostSource   string
	status             string
	attributionStatus  string
	attributionMethod  string
	attributionNote    string
	attributedBy       string
	attributedByUserID *int64
	attributionRev     int64
}

// c2TargetSource derives a fail-closed authorization target. Provider
// hostnames must be dotted names (or IP literals); short names are useful for
// display only. Trusted IPs are considered only when the provider supplied
// them explicitly, never from a pivot/WireGuard RemoteAddress.
func c2TargetSource(hostname, internalIP, externalIP string) (string, string) {
	host := normalizeTargetHost(hostname)
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			return host, "internal_ip"
		}
		return host, "external_ip"
	}
	if usableC2Hostname(host) {
		return host, "hostname"
	}
	for _, candidate := range []struct {
		value  string
		source string
	}{
		{internalIP, "internal_ip"},
		{externalIP, "external_ip"},
	} {
		ip := net.ParseIP(strings.TrimSpace(candidate.value))
		if ip != nil {
			return ip.String(), candidate.source
		}
	}
	return "", ""
}

func usableC2Hostname(host string) bool {
	if host == "" || !strings.Contains(host, ".") || len(host) > 253 {
		return false
	}
	if strings.ContainsAny(host, " /\\@?#[]:") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
				return false
			}
		}
	}
	return true
}

// redactC2ProxyURL keeps only scheme/host for display. Userinfo, path and
// query can carry credentials or pivot details, so they are dropped.
func redactC2ProxyURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", true
	}
	return u.Scheme + "://" + u.Host, true
}

// SyncC2ProviderSessions applies one healthy provider snapshot. It is
// idempotent and serialized per provider so two panel instances cannot emit
// duplicate reopen/target-changed audit rows.
func (d *DB) SyncC2ProviderSessions(ctx context.Context, providerID, companyID int64, sessions []C2SessionSnapshot) (*C2SyncSummary, error) {
	if providerID <= 0 || companyID <= 0 {
		return nil, fmt.Errorf("%w: provider and company are required", ErrC2ProviderInvalid)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, fmt.Sprintf("c2-sync:%d", providerID)); err != nil {
		return nil, err
	}

	marker := fmt.Sprintf("%d-%d", providerID, time.Now().UnixNano())
	summary := &C2SyncSummary{}
	seen := map[string]bool{}
	for _, snap := range sessions {
		externalID := strings.TrimSpace(snap.ExternalID)
		kind := strings.TrimSpace(snap.SessionKind)
		if externalID == "" || (kind != "interactive" && kind != "beacon") {
			continue
		}
		key := kind + "\x00" + externalID
		if seen[key] {
			continue
		}
		seen[key] = true
		summary.Seen++

		var existing c2ExistingSession
		var uid sql.NullInt64
		err := tx.QueryRowContext(ctx, `
SELECT id, COALESCE(target_host,''), target_host_source, status, attribution_status, attribution_method,
       attribution_note, attributed_by, attributed_by_user_id, attribution_revision
FROM postex_sessions
WHERE c2_provider_id=$1 AND session_kind=$2 AND external_id=$3
FOR UPDATE`, providerID, kind, externalID).Scan(
			&existing.id, &existing.targetHost, &existing.targetHostSource, &existing.status, &existing.attributionStatus,
			&existing.attributionMethod, &existing.attributionNote, &existing.attributedBy,
			&uid, &existing.attributionRev,
		)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if uid.Valid {
			v := uid.Int64
			existing.attributedByUserID = &v
		}

		targetHost, targetSource := c2TargetSource(snap.Hostname, snap.InternalIP, snap.ExternalIP)
		if targetHost == "" && existing.targetHost != "" && existing.attributionStatus == "confirmed" {
			// A provider dropping its hostname hint must not erase a target
			// that was explicitly derived from an attached asset.
			targetHost = existing.targetHost
			targetSource = existing.targetHostSource
		}
		if targetHost == "" && existing.targetHost != "" && existing.attributionStatus != "confirmed" &&
			existing.targetHostSource == "hostname" && !usableC2Hostname(existing.targetHost) {
			// One-time cleanup for rows imported before short hostnames were
			// rejected as authorization targets.
			targetHost = ""
			targetSource = ""
		}
		status := "active"
		if snap.IsDead {
			status = "offline"
		}
		proxyHost, proxySet := redactC2ProxyURL(snap.ProxyURL)
		state := map[string]any{
			"sliver_name":      snap.SliverName,
			"c2_transport":     snap.Transport,
			"remote_address":   snap.RemoteAddress,
			"proxy_host":       proxyHost,
			"proxy_configured": proxySet,
			"sliver_version":   snap.Version,
			"next_checkin":     snap.NextCheckin,
			"peer_id":          snap.PeerID,
			"integrity":        snap.Integrity,
			"listener":         snap.ActiveC2,
			"sync_run":         marker,
		}
		stateRaw, _ := json.Marshal(state)
		firstSeen := time.Now()
		if snap.FirstContact > 0 {
			firstSeen = time.Unix(snap.FirstContact, 0)
		}
		lastSeen := time.Now()
		if snap.LastCheckin > 0 {
			lastSeen = time.Unix(snap.LastCheckin, 0)
		}

		if err == sql.ErrNoRows {
			var id int64
			err = tx.QueryRowContext(ctx, `
INSERT INTO postex_sessions (
    kind, session_kind, company_id, c2_provider_id, external_id, listener_name,
    attribution_status, status, hostname, username, os, arch, pid, process_name,
    is_admin, target_host, target_host_source, sleep_seconds, jitter_percent,
    state, first_seen_at, last_seen_at, missed_sync_count, closed_at
) VALUES (
    'c2',$1,$2,$3,$4,$5,'unattributed',$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18::jsonb,$19,$20,0,NULL
)
RETURNING id`, kind, companyID, providerID, externalID, snap.ActiveC2,
				status, snap.Hostname, snap.Username, snap.OS, snap.Arch, snap.PID, snap.ProcessName,
				snap.IsAdmin, targetHost, targetSource, snap.Interval, snap.Jitter,
				string(stateRaw), firstSeen, lastSeen).Scan(&id)
			if err != nil {
				return nil, err
			}
			summary.Inserted++
			if err := recordAccessAuditTx(ctx, tx, AccessAuditEvent{
				ActorType:       "system",
				ActorID:         "c2-sync",
				CompanyID:       &companyID,
				PostexSessionID: &id,
				Action:          "c2.session.discovered",
				Target:          targetHost,
				After: map[string]any{
					"external_id":  externalID,
					"session_kind": kind,
					"provider_id":  providerID,
					"hostname":     snap.Hostname,
				},
				NetworkPath: "provider",
			}); err != nil {
				return nil, err
			}
			continue
		}

		if existing.status == "killed" {
			// A killed external ID that reappears is either provider residue or
			// ID reuse. Never resurrect it silently.
			summary.KilledHit++
			if err := recordAccessAuditTx(ctx, tx, AccessAuditEvent{
				ActorType:       "system",
				ActorID:         "c2-sync",
				CompanyID:       &companyID,
				PostexSessionID: &existing.id,
				Action:          "c2.session.killed_reappeared",
				Target:          targetHost,
				After: map[string]any{
					"external_id":  externalID,
					"session_kind": kind,
					"provider_id":  providerID,
				},
				NetworkPath: "provider",
				RiskTier:    "L5",
			}); err != nil {
				return nil, err
			}
			continue
		}

		targetChanged := existing.targetHost != "" && targetHost != "" && existing.targetHost != targetHost
		reopened := existing.status == "closed" || existing.status == "offline"
		rev := existing.attributionRev
		attrStatus, attrMethod, attrNote, attrBy := existing.attributionStatus, existing.attributionMethod, existing.attributionNote, existing.attributedBy
		var attrUID *int64 = existing.attributedByUserID
		if targetChanged {
			attrStatus, attrMethod, attrNote, attrBy = "unattributed", "", "", ""
			attrUID = nil
			rev++
			summary.Changed++
		}
		if reopened {
			summary.Reopened++
		}
		_, err = tx.ExecContext(ctx, `
UPDATE postex_sessions SET
    status=$2,
    hostname=$3, username=$4, os=$5, arch=$6, pid=$7, process_name=$8,
    is_admin=$9, listener_name=$10,
    target_host=$11, target_host_source=$12,
    attribution_status=$13, attribution_method=$14, attribution_note=$15,
    attributed_by=$16, attributed_by_user_id=$17, attribution_revision=$18,
    asset_id=CASE WHEN $19::boolean THEN NULL ELSE asset_id END,
    sleep_seconds=$20, jitter_percent=$21, state=$22::jsonb,
    last_seen_at=$23, missed_sync_count=0, closed_at=NULL, updated_at=now()
WHERE id=$1`,
			existing.id, status, snap.Hostname, snap.Username, snap.OS, snap.Arch, snap.PID, snap.ProcessName,
			snap.IsAdmin, snap.ActiveC2, targetHost, targetSource,
			attrStatus, attrMethod, attrNote, attrBy, attrUID, rev,
			targetChanged, snap.Interval, snap.Jitter, string(stateRaw), lastSeen)
		if err != nil {
			return nil, err
		}
		summary.Updated++
		if targetChanged {
			if err := recordAccessAuditTx(ctx, tx, AccessAuditEvent{
				ActorType:       "system",
				ActorID:         "c2-sync",
				CompanyID:       &companyID,
				PostexSessionID: &existing.id,
				Action:          "session.target_changed",
				Target:          targetHost,
				After: map[string]any{
					"previous_target":      existing.targetHost,
					"target_host":          targetHost,
					"attribution_revision": rev,
				},
				NetworkPath: "provider",
			}); err != nil {
				return nil, err
			}
		}
		if reopened {
			if err := recordAccessAuditTx(ctx, tx, AccessAuditEvent{
				ActorType:       "system",
				ActorID:         "c2-sync",
				CompanyID:       &companyID,
				PostexSessionID: &existing.id,
				Action:          "c2.session.reopened",
				Target:          targetHost,
				After:           map[string]any{"previous_status": existing.status, "status": status},
				NetworkPath:     "provider",
			}); err != nil {
				return nil, err
			}
		}
	}

	rows, err := tx.QueryContext(ctx, `
UPDATE postex_sessions
SET missed_sync_count=missed_sync_count+1,
    status=CASE WHEN missed_sync_count+1 >= 2 AND status NOT IN ('killed','closed') THEN 'closed' ELSE status END,
    closed_at=CASE WHEN missed_sync_count+1 >= 2 AND status NOT IN ('killed','closed') THEN now() ELSE closed_at END,
    updated_at=now()
WHERE c2_provider_id=$1 AND status <> 'killed'
  AND COALESCE(state->>'sync_run','') <> $2
  AND missed_sync_count < 2
RETURNING id`, providerID, marker)
	if err != nil {
		return nil, err
	}
	var closedIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		closedIDs = append(closedIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range closedIDs {
		sessionID := id
		if err := recordAccessAuditTx(ctx, tx, AccessAuditEvent{
			ActorType:       "system",
			ActorID:         "c2-sync",
			CompanyID:       &companyID,
			PostexSessionID: &sessionID,
			Action:          "c2.session.closed",
			After:           map[string]any{"reason": "missed two healthy syncs"},
			NetworkPath:     "provider",
		}); err != nil {
			return nil, err
		}
		summary.Closed++
	}
	if _, err := tx.ExecContext(ctx, `UPDATE c2_providers SET last_synced_at=now(), last_checked_at=now() WHERE id=$1`, providerID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return summary, nil
}

// MarkC2SessionKilled is the only path that turns a C2 session into killed.
// It also denies actions that have not been sent yet; in-flight actions keep
// their real status so the provider can still settle them.
func (d *DB) MarkC2SessionKilled(ctx context.Context, sessionID int64) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var companyID int64
	var targetHost string
	err = tx.QueryRowContext(ctx, `
UPDATE postex_sessions SET status='killed', closed_at=now(), updated_at=now()
WHERE id=$1 AND kind='c2' AND status <> 'killed'
RETURNING company_id, COALESCE(target_host,'')`, sessionID).Scan(&companyID, &targetHost)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE postex_actions SET status='denied', finished_at=now(), error='implant killed'
WHERE session_id=$1 AND status IN ('awaiting_approval','queued')`, sessionID); err != nil {
		return err
	}
	if err := denyPendingApprovalsForScopeTx(ctx, tx, "session", sessionID, "implant killed"); err != nil {
		return err
	}
	if err := recordAccessAuditTx(ctx, tx, AccessAuditEvent{
		ActorType:       "system",
		ActorID:         "dispatcher",
		CompanyID:       &companyID,
		PostexSessionID: &sessionID,
		Action:          "session.killed",
		Target:          targetHost,
		NetworkPath:     "provider",
		RiskTier:        "L5",
	}); err != nil {
		return err
	}
	return tx.Commit()
}
