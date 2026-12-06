package db

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrAssetNotFound is returned when an asset id has no assets row.
var ErrAssetNotFound = errors.New("asset not found")

// AssetScanHistoryItem links one scan observation back to its job and run.
type AssetScanHistoryItem struct {
	ID         int64           `json:"id"`
	JobID      int64           `json:"job_id"`
	JobName    string          `json:"job_name"`
	RunID      int64           `json:"run_id"`
	RunStatus  string          `json:"run_status"`
	Engine     string          `json:"engine"`
	Kind       string          `json:"kind"`
	AssetKey   string          `json:"asset_key"`
	ObservedAt time.Time       `json:"observed_at"`
	Data       json.RawMessage `json:"data"`
	RecordHash string          `json:"record_hash"`
}

// ListAssetScanHistory joins the asset's scan provenance refs to the typed
// observation history. Provenance is the authorization boundary: an
// observation is returned only when a scan run recorded this asset.
func (s *AssetStore) ListAssetScanHistory(assetID int64, limit, offset int) ([]AssetScanHistoryItem, int, error) {
	assets, err := s.GetByIDs([]int64{assetID})
	if err != nil {
		return nil, 0, err
	}
	if len(assets) == 0 {
		return nil, 0, ErrAssetNotFound
	}
	keys := assetObservationKeys(assets[0])
	if len(keys) == 0 {
		return []AssetScanHistoryItem{}, 0, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	const refs = `
refs AS (
    SELECT DISTINCT
           ((regexp_match(source_ref, '^scan_job:([0-9]+)/run:([0-9]+)$'))[1])::bigint AS job_id,
           ((regexp_match(source_ref, '^scan_job:([0-9]+)/run:([0-9]+)$'))[2])::bigint AS run_id
    FROM asset_provenance
    WHERE asset_id=$1
      AND source_kind='scan'
      AND source_ref ~ '^scan_job:[0-9]+/run:[0-9]+$'
)`
	var total int
	if err := s.db.QueryRow(`
WITH `+refs+`
SELECT count(*)
FROM scan_observations o
JOIN refs r ON r.job_id=o.job_id AND r.run_id=o.run_id
WHERE o.asset_key = ANY($2::text[])`, assetID, keys).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 || offset >= total {
		return []AssetScanHistoryItem{}, total, nil
	}
	rows, err := s.db.Query(`
WITH `+refs+`
SELECT o.id, o.job_id, j.name, o.run_id, COALESCE(r.status, ''),
       COALESCE(r.engine, ''), o.kind, o.asset_key, o.observed_at,
       o.data, o.record_hash
FROM scan_observations o
JOIN refs ref ON ref.job_id=o.job_id AND ref.run_id=o.run_id
JOIN scan_jobs j ON j.id=o.job_id
LEFT JOIN scan_runs r ON r.id=o.run_id
WHERE o.asset_key = ANY($2::text[])
ORDER BY o.observed_at DESC, o.id DESC
LIMIT $3 OFFSET $4`, assetID, keys, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := []AssetScanHistoryItem{}
	for rows.Next() {
		var item AssetScanHistoryItem
		var raw []byte
		if err := rows.Scan(&item.ID, &item.JobID, &item.JobName, &item.RunID,
			&item.RunStatus, &item.Engine, &item.Kind, &item.AssetKey,
			&item.ObservedAt, &raw, &item.RecordHash); err != nil {
			return nil, 0, err
		}
		item.Data = rawJSONOrObject(raw)
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func assetObservationKeys(asset *Asset) []string {
	if asset == nil {
		return nil
	}
	seen := map[string]bool{}
	keys := make([]string, 0, 4)
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		keys = append(keys, value)
	}
	add(strings.ToLower(asset.Domain))
	add(asset.IP)
	if asset.URL != "" {
		add(asset.URL)
		if normalized, err := NormalizeAssetURL(asset.URL); err == nil {
			add(normalized)
			if !strings.HasSuffix(normalized, "/") {
				add(normalized + "/")
			}
		} else {
			add(asset.URL)
		}
	}
	if strings.TrimSpace(asset.AppName) != "" {
		add("app:" + strings.TrimSpace(asset.AppName))
	}
	return keys
}
