package db

import (
	"fmt"
	"strings"
	"time"
)

// AssetPriorityTargetQuery is the normalized locator extracted from a tool
// input. URL uses a lowercase URL with a trailing slash removed (matching the
// comparison used for asset_http_details); Host is a bare hostname or IP;
// HostPort is "host:port" with no protocol suffix.
type AssetPriorityTargetQuery struct {
	URL      string
	Host     string
	HostPort string
	Port     int
}

// ResolveExternalAssetForPriorityTarget maps one tool target to an external
// asset. Exact URL matches win over exact host:port service matches, which win
// over a unique host match. Ambiguous matches return 0 so a call is never
// attributed to the wrong asset. When taskID > 0 the asset must also be inside
// the task's operator-approved scope.
func (s *AssetStore) ResolveExternalAssetForPriorityTarget(taskID int64, q AssetPriorityTargetQuery) (int64, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("asset store is unavailable")
	}
	urlKey := strings.ToLower(strings.TrimRight(strings.TrimSpace(q.URL), "/"))
	host := strings.ToLower(strings.TrimSpace(q.Host))
	hostPort := strings.ToLower(strings.TrimSpace(q.HostPort))
	if urlKey == "" && host == "" && hostPort == "" {
		return 0, nil
	}
	scopeCTE := "WITH "
	scopePredicate := "TRUE"
	args := []any{taskID}
	if taskID > 0 {
		scopeCTE = "WITH " + scopeTargetCTE + ", "
		scopePredicate = "a.id IN (SELECT id FROM target)"
	} else {
		args[0] = nil
		scopePredicate = "$1::bigint IS NULL"
	}
	query := scopeCTE + `
candidates AS (
    SELECT a.id,
           CASE
             WHEN $2 <> '' AND (
                 lower(rtrim(COALESCE(a.url,''), '/')) = $2
                 OR EXISTS (
                     SELECT 1 FROM asset_http_details h
                     WHERE h.asset_id = a.id
                       AND (lower(rtrim(COALESCE(h.url,''), '/')) = $2
                            OR lower(rtrim(COALESCE(h.final_url,''), '/')) = $2)
                 )
             ) THEN 1
             WHEN $4 <> '' AND $5 > 0 AND EXISTS (
                 SELECT 1 FROM asset_services svc
                 WHERE svc.asset_id = a.id AND svc.port = $5
                   AND lower(CASE
                       WHEN position(':' in COALESCE(NULLIF(svc.ip,''), NULLIF(a.ip,''), COALESCE(a.domain,''), '')) > 0
                       THEN '[' || COALESCE(NULLIF(svc.ip,''), NULLIF(a.ip,''), COALESCE(a.domain,''), '') || ']:' || svc.port
                       ELSE COALESCE(NULLIF(svc.ip,''), NULLIF(a.ip,''), COALESCE(a.domain,''), '') || ':' || svc.port
                   END) = $4
             ) THEN 2
             WHEN $3 <> '' AND (
                 lower(COALESCE(a.domain,'')) = $3 OR lower(COALESCE(a.ip,'')) = $3
             ) THEN 3
             ELSE 0
           END AS match_rank
    FROM assets a
    JOIN asset_refs ar ON ar.plane='external' AND ar.local_id=a.id
    WHERE ` + scopePredicate + `
      AND (
          ($2 <> '' AND (
              lower(rtrim(COALESCE(a.url,''), '/')) = $2
              OR EXISTS (
                  SELECT 1 FROM asset_http_details h
                  WHERE h.asset_id = a.id
                    AND (lower(rtrim(COALESCE(h.url,''), '/')) = $2
                         OR lower(rtrim(COALESCE(h.final_url,''), '/')) = $2)
              )
          ))
          OR ($4 <> '' AND $5 > 0 AND EXISTS (
              SELECT 1 FROM asset_services svc
              WHERE svc.asset_id = a.id AND svc.port = $5
                AND lower(CASE
                    WHEN position(':' in COALESCE(NULLIF(svc.ip,''), NULLIF(a.ip,''), COALESCE(a.domain,''), '')) > 0
                    THEN '[' || COALESCE(NULLIF(svc.ip,''), NULLIF(a.ip,''), COALESCE(a.domain,''), '') || ']:' || svc.port
                    ELSE COALESCE(NULLIF(svc.ip,''), NULLIF(a.ip,''), COALESCE(a.domain,''), '') || ':' || svc.port
                END) = $4
          ))
          OR ($3 <> '' AND (
              lower(COALESCE(a.domain,'')) = $3 OR lower(COALESCE(a.ip,'')) = $3
          ))
      )
)
SELECT id, match_rank FROM candidates
WHERE match_rank > 0
ORDER BY match_rank, id
LIMIT 4`
	args = append(args, urlKey, host, hostPort, q.Port)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type match struct {
		id   int64
		rank int
	}
	matches := make([]match, 0, 4)
	for rows.Next() {
		var item match
		if err := rows.Scan(&item.id, &item.rank); err != nil {
			return 0, err
		}
		matches = append(matches, item)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(matches) == 0 {
		return 0, nil
	}
	bestRank := matches[0].rank
	bestCount := 0
	var bestID int64
	for _, item := range matches {
		if item.rank != bestRank {
			break
		}
		bestCount++
		bestID = item.id
	}
	if bestCount != 1 {
		return 0, nil
	}
	return bestID, nil
}

// FilterExternalPriorityAssetIDs keeps ids that exist in the external asset
// plane and, for task-scoped runs, belong to the task's approved scope.
func (s *AssetStore) FilterExternalPriorityAssetIDs(taskID int64, ids []int64) ([]int64, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	if len(ids) == 0 {
		return []int64{}, nil
	}
	scopeCTE := ""
	scopePredicate := "TRUE"
	args := []any{taskID}
	if taskID > 0 {
		scopeCTE = "WITH " + scopeTargetCTE + " "
		scopePredicate = "a.id IN (SELECT id FROM target)"
	} else {
		args[0] = nil
		scopePredicate = "$1::bigint IS NULL"
	}
	query := scopeCTE + `
SELECT a.id
FROM assets a
JOIN asset_refs ar ON ar.plane='external' AND ar.local_id=a.id
WHERE a.id = ANY($2::bigint[])
  AND ` + scopePredicate + `
ORDER BY a.id`
	args = append(args, ids)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, len(ids))
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ResolveExternalPriorityAssetRefs maps external asset_ref IDs to local asset
// IDs, applying the same optional task-scope filter as asset IDs.
func (s *AssetStore) ResolveExternalPriorityAssetRefs(taskID int64, refIDs []int64) ([]int64, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("asset store is unavailable")
	}
	if len(refIDs) == 0 {
		return []int64{}, nil
	}
	scopeCTE := ""
	scopePredicate := "TRUE"
	args := []any{taskID}
	if taskID > 0 {
		scopeCTE = "WITH " + scopeTargetCTE + " "
		scopePredicate = "a.id IN (SELECT id FROM target)"
	} else {
		args[0] = nil
		scopePredicate = "$1::bigint IS NULL"
	}
	rows, err := s.db.Query(scopeCTE+`
SELECT DISTINCT ar.local_id
FROM asset_refs ar
JOIN assets a ON a.id = ar.local_id
WHERE ar.plane='external'
  AND ar.id = ANY($2::bigint[])
  AND ar.local_id IS NOT NULL
  AND `+scopePredicate+`
ORDER BY ar.local_id`, args[0], refIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, len(refIDs))
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AssetPriorityEntryRef is one persisted entry row used to map an observed
// action to the exact score entry it changed.
type AssetPriorityEntryRef struct {
	ScoreID   int64
	AssetID   int64
	EntryKind string
	EntryKey  string
}

// AssetPriorityEntryRefs loads persisted entries for external assets.
func (s *AssetStore) AssetPriorityEntryRefs(assetIDs []int64) ([]AssetPriorityEntryRef, error) {
	out := make([]AssetPriorityEntryRef, 0)
	if s == nil || s.db == nil || len(assetIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT es.score_id, ar.local_id, es.entry_kind, es.entry_key
FROM asset_entry_scores es
JOIN asset_refs ar ON ar.id=es.asset_ref_id AND ar.plane='external'
WHERE ar.local_id = ANY($1::bigint[])
ORDER BY ar.local_id, es.score_id DESC`, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item AssetPriorityEntryRef
		if err := rows.Scan(&item.ScoreID, &item.AssetID, &item.EntryKind, &item.EntryKey); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// AssetPriorityEvidenceWatermark is a cheap comparable snapshot of the
// evidence tables a priority entry depends on. Tool execution compares it
// before and after a call to classify whether new information arrived.
type AssetPriorityEvidenceWatermark struct {
	AssetID          int64
	UpdatedAt        time.Time
	LastSeen         time.Time
	HTTPObservedAt   time.Time
	ServiceLastSeen  time.Time
	IdentityLastSeen time.Time
	DNSLastSeen      time.Time
	CertLastSeen     time.Time
	FindingCount     int
}

func (w AssetPriorityEvidenceWatermark) Equal(other AssetPriorityEvidenceWatermark) bool {
	return w.UpdatedAt.Equal(other.UpdatedAt) &&
		w.LastSeen.Equal(other.LastSeen) &&
		w.HTTPObservedAt.Equal(other.HTTPObservedAt) &&
		w.ServiceLastSeen.Equal(other.ServiceLastSeen) &&
		w.IdentityLastSeen.Equal(other.IdentityLastSeen) &&
		w.DNSLastSeen.Equal(other.DNSLastSeen) &&
		w.CertLastSeen.Equal(other.CertLastSeen) &&
		w.FindingCount == other.FindingCount
}

// AssetPriorityEvidenceWatermarks snapshots current evidence state for the
// given external assets.
func (s *AssetStore) AssetPriorityEvidenceWatermarks(assetIDs []int64) (map[int64]AssetPriorityEvidenceWatermark, error) {
	out := make(map[int64]AssetPriorityEvidenceWatermark, len(assetIDs))
	if s == nil || s.db == nil || len(assetIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT a.id, a.updated_at, a.last_seen,
       COALESCE((SELECT max(h.observed_at) FROM asset_http_details h WHERE h.asset_id=a.id), to_timestamp(0)),
       COALESCE((SELECT max(svc.last_seen) FROM asset_services svc WHERE svc.asset_id=a.id), to_timestamp(0)),
       COALESCE((SELECT max(i.last_seen) FROM asset_identities i WHERE i.asset_id=a.id), to_timestamp(0)),
       COALESCE((SELECT max(d.last_seen) FROM asset_dns_records d WHERE d.asset_id=a.id), to_timestamp(0)),
       COALESCE((SELECT max(c.last_seen) FROM asset_certificates c WHERE c.asset_id=a.id), to_timestamp(0)),
       (SELECT count(*) FROM findings f
         WHERE f.asset_ids @> jsonb_build_array(a.id)
            OR EXISTS (
                SELECT 1 FROM finding_asset_refs far
                JOIN asset_refs ar ON ar.id=far.asset_ref_id AND ar.plane='external'
                WHERE ar.local_id=a.id AND far.finding_id=f.id
            ))
FROM assets a
WHERE a.id = ANY($1::bigint[])`, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item AssetPriorityEvidenceWatermark
		if err := rows.Scan(&item.AssetID, &item.UpdatedAt, &item.LastSeen,
			&item.HTTPObservedAt, &item.ServiceLastSeen, &item.IdentityLastSeen,
			&item.DNSLastSeen, &item.CertLastSeen, &item.FindingCount); err != nil {
			return nil, err
		}
		out[item.AssetID] = item
	}
	return out, rows.Err()
}
