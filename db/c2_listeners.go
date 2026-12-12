package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// C2ListenerSnapshot is one Sliver job returned by GetJobs. The panel only
// mirrors it; Sliver remains responsible for the listener lifecycle.
type C2ListenerSnapshot struct {
	ExternalJobID string   `json:"external_job_id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Protocol      string   `json:"protocol"`
	Port          int      `json:"port"`
	Domains       []string `json:"domains,omitempty"`
	ProfileName   string   `json:"profile_name,omitempty"`
}

type C2Listener struct {
	ID            int64     `json:"id"`
	ProviderID    int64     `json:"provider_id"`
	ProviderName  string    `json:"provider_name,omitempty"`
	CompanyID     int64     `json:"company_id"`
	CompanyName   string    `json:"company_name,omitempty"`
	ExternalJobID string    `json:"external_job_id"`
	Name          string    `json:"name"`
	Description   string    `json:"description,omitempty"`
	Protocol      string    `json:"protocol"`
	Port          *int      `json:"port,omitempty"`
	Domains       []string  `json:"domains"`
	ProfileName   string    `json:"profile_name,omitempty"`
	Status        string    `json:"status"`
	FirstSeenAt   time.Time `json:"first_seen_at"`
	LastSeenAt    time.Time `json:"last_seen_at"`
	LastSyncedAt  time.Time `json:"last_synced_at"`
}

type C2ListenerFilter struct {
	CompanyID  int64
	ProviderID int64
	Status     string
	Limit      int
}

type C2ListenerSyncSummary struct {
	Seen     int `json:"seen"`
	Inserted int `json:"inserted"`
	Updated  int `json:"updated"`
	Stale    int `json:"stale"`
}

func cleanC2ListenerText(raw string, maxRunes int) string {
	raw = strings.TrimSpace(raw)
	raw = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	runes := []rune(raw)
	if len(runes) > maxRunes {
		raw = string(runes[:maxRunes])
	}
	return raw
}

func normalizeC2ListenerDomains(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		domain := cleanC2ListenerText(item, 253)
		if domain == "" || seen[domain] {
			continue
		}
		seen[domain] = true
		out = append(out, domain)
		if len(out) >= 64 {
			break
		}
	}
	return out
}

// SyncC2ProviderListeners applies one GetJobs snapshot. Existing listeners that
// are absent from the snapshot stay in the table with status=stale; they are
// never deleted or stopped by the panel.
func (d *DB) SyncC2ProviderListeners(ctx context.Context, providerID, companyID int64, listeners []C2ListenerSnapshot) (*C2ListenerSyncSummary, error) {
	if providerID <= 0 || companyID <= 0 {
		return nil, fmt.Errorf("%w: provider and company are required", ErrC2ProviderInvalid)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, fmt.Sprintf("c2-listeners:%d", providerID)); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE c2_listeners SET status='stale', updated_at=now()
WHERE provider_id=$1 AND status='online'`, providerID); err != nil {
		return nil, err
	}

	summary := &C2ListenerSyncSummary{}
	seen := map[string]bool{}
	for _, snap := range listeners {
		jobID := cleanC2ListenerText(snap.ExternalJobID, 128)
		if jobID == "" || seen[jobID] {
			continue
		}
		seen[jobID] = true
		summary.Seen++

		var port any
		if snap.Port > 0 && snap.Port <= 65535 {
			port = snap.Port
		}
		var inserted bool
		err := tx.QueryRowContext(ctx, `
INSERT INTO c2_listeners (
    provider_id, company_id, external_job_id, name, description, protocol, port,
    domains, profile_name, status, first_seen_at, last_seen_at, last_synced_at
) VALUES (
    $1,$2,$3,$4,$5,$6,$7,$8::text[],$9,'online',now(),now(),now()
)
ON CONFLICT (provider_id, external_job_id) DO UPDATE SET
    company_id=EXCLUDED.company_id,
    name=EXCLUDED.name,
    description=EXCLUDED.description,
    protocol=EXCLUDED.protocol,
    port=EXCLUDED.port,
    domains=EXCLUDED.domains,
    profile_name=EXCLUDED.profile_name,
    status='online',
    last_seen_at=now(),
    last_synced_at=now(),
    updated_at=now()
RETURNING (xmax = 0)`,
			providerID, companyID, jobID,
			cleanC2ListenerText(snap.Name, 256),
			cleanC2ListenerText(snap.Description, 1024),
			cleanC2ListenerText(snap.Protocol, 64),
			port,
			marshalStringArray(normalizeC2ListenerDomains(snap.Domains)),
			cleanC2ListenerText(snap.ProfileName, 256),
		).Scan(&inserted)
		if err != nil {
			return nil, err
		}
		if inserted {
			summary.Inserted++
		} else {
			summary.Updated++
		}
	}
	if err := tx.QueryRowContext(ctx, `
SELECT count(*) FROM c2_listeners
WHERE provider_id=$1 AND status='stale'`, providerID).Scan(&summary.Stale); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return summary, nil
}

func (d *DB) ListC2Listeners(ctx context.Context, f C2ListenerFilter) ([]*C2Listener, error) {
	args := []any{}
	where := []string{"1=1"}
	if f.CompanyID > 0 {
		args = append(args, f.CompanyID)
		where = append(where, fmt.Sprintf("l.company_id=$%d", len(args)))
	}
	if f.ProviderID > 0 {
		args = append(args, f.ProviderID)
		where = append(where, fmt.Sprintf("l.provider_id=$%d", len(args)))
	}
	switch strings.TrimSpace(f.Status) {
	case "":
	case "online", "stale":
		args = append(args, strings.TrimSpace(f.Status))
		where = append(where, fmt.Sprintf("l.status=$%d", len(args)))
	default:
		return nil, fmt.Errorf("%w: invalid listener status", ErrC2ProviderInvalid)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	args = append(args, limit)
	rows, err := d.QueryContext(ctx, `
SELECT l.id, l.provider_id, COALESCE(p.name,''), l.company_id, COALESCE(c.name,''),
       l.external_job_id, l.name, l.description, l.protocol, l.port,
       to_jsonb(l.domains)::text, l.profile_name, l.status,
       l.first_seen_at, l.last_seen_at, l.last_synced_at
FROM c2_listeners l
JOIN c2_providers p ON p.id=l.provider_id
LEFT JOIN companies c ON c.id=l.company_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY CASE l.status WHEN 'online' THEN 0 ELSE 1 END,
         lower(p.name), lower(l.name), l.id
LIMIT $`+fmt.Sprintf("%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*C2Listener{}
	for rows.Next() {
		var item C2Listener
		var port sql.NullInt64
		var domainsRaw string
		if err := rows.Scan(
			&item.ID, &item.ProviderID, &item.ProviderName, &item.CompanyID, &item.CompanyName,
			&item.ExternalJobID, &item.Name, &item.Description, &item.Protocol, &port,
			&domainsRaw, &item.ProfileName, &item.Status,
			&item.FirstSeenAt, &item.LastSeenAt, &item.LastSyncedAt,
		); err != nil {
			return nil, err
		}
		if port.Valid {
			v := int(port.Int64)
			item.Port = &v
		}
		item.Domains = []string{}
		if domainsRaw != "" {
			_ = json.Unmarshal([]byte(domainsRaw), &item.Domains)
		}
		out = append(out, &item)
	}
	return out, rows.Err()
}
