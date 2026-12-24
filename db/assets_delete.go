package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// hostDeletePreviewHostLimit bounds the number of matched host labels a
// dry-run prints; Total and ByType always cover the whole matched set.
const hostDeletePreviewHostLimit = 50

// HostDeletePreview is the read-only scope of DeleteByHost: what a dry-run
// shows the operator before anything is deleted.
type HostDeletePreview struct {
	Host      string           `json:"host"`
	Total     int64            `json:"total"`
	ByType    map[string]int64 `json:"by_type"`
	Hosts     []string         `json:"hosts"`
	Truncated bool             `json:"truncated,omitempty"`
	// Digest identifies the matched set (types and host columns of every row).
	// A confirm token is bound to it: if the matched set changes between the
	// dry-run and the confirm call, the deletion is refused.
	Digest string `json:"digest"`
}

// PreviewDeleteByHost returns exactly the rows DeleteByHost would delete, with
// the same matching predicate, without deleting anything.
func (s *AssetStore) PreviewDeleteByHost(host string) (*HostDeletePreview, error) {
	h := DomainKey(host)
	if h == "" {
		return nil, fmt.Errorf("host is required")
	}
	rows, err := s.db.Query(`SELECT type, COALESCE(domain,''), COALESCE(root_domain,''), COALESCE(ip,'')
FROM assets WHERE domain = $1 OR root_domain = $1 OR ip = $1`, h)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &HostDeletePreview{Host: h, ByType: map[string]int64{}}
	seen := map[string]bool{}
	var lines []string
	for rows.Next() {
		var typ, domain, root, ip string
		if err := rows.Scan(&typ, &domain, &root, &ip); err != nil {
			return nil, err
		}
		out.Total++
		out.ByType[typ]++
		label := domain
		if label == "" {
			label = ip
		}
		if label == "" {
			label = root
		}
		if label != "" && !seen[label] {
			seen[label] = true
			out.Hosts = append(out.Hosts, label)
		}
		lines = append(lines, typ+"|"+domain+"|"+root+"|"+ip)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out.Hosts)
	if len(out.Hosts) > hostDeletePreviewHostLimit {
		out.Hosts = out.Hosts[:hostDeletePreviewHostLimit]
		out.Truncated = true
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	out.Digest = hex.EncodeToString(sum[:])
	return out, nil
}

// AssetDeleteAudit carries who asked for a host deletion, for audit_events.
type AssetDeleteAudit struct {
	ActorType      string
	ActorID        string
	TaskID         int64
	ConversationID int64
}

// DeleteByHostAudited is DeleteByHost with the audit row written in the same
// transaction: either both the deletion and its audit commit, or neither does.
func (s *AssetStore) DeleteByHostAudited(ctx context.Context, host string, audit AssetDeleteAudit) (map[string]int64, error) {
	h := DomainKey(host)
	if h == "" {
		return nil, fmt.Errorf("host is required")
	}
	actorType := strings.TrimSpace(audit.ActorType)
	switch actorType {
	case "user", "agent", "system":
	default:
		actorType = "system"
	}
	actorID := strings.TrimSpace(audit.ActorID)
	if actorID == "" {
		actorID = "system"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `DELETE FROM assets
WHERE domain = $1 OR root_domain = $1 OR ip = $1
RETURNING type`, h)
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	var total int64
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			_ = rows.Close()
			return nil, err
		}
		counts[t]++
		total++
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	after, _ := json.Marshal(map[string]any{
		"host":            h,
		"deleted":         total,
		"deleted_by_type": counts,
		"conversation_id": audit.ConversationID,
	})
	var taskArg any
	if audit.TaskID > 0 {
		taskArg = audit.TaskID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_events
(actor_type, actor_id, task_id, action, target, after)
VALUES ($1, $2, $3, 'asset.delete_by_host', $4, $5::jsonb)`,
		actorType, actorID, taskArg, "assets:host:"+h, string(after)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return counts, nil
}
