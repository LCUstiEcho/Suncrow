package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const assetSourceDiffSampleLimit = 100

// AssetSourceDiffChange is one field-level difference on a row present in both
// runs.
type AssetSourceDiffChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// AssetSourceDiffItem is one added, removed or changed FOFA row. The sample
// payload is deliberately bounded; counts remain exact even when the stored
// sample list is truncated.
type AssetSourceDiffItem struct {
	Key        string                  `json:"key"`
	ExternalID string                  `json:"external_id,omitempty"`
	Host       string                  `json:"host"`
	Domain     string                  `json:"domain,omitempty"`
	IP         string                  `json:"ip,omitempty"`
	Port       *int                    `json:"port,omitempty"`
	Protocol   string                  `json:"protocol,omitempty"`
	Title      string                  `json:"title,omitempty"`
	Server     string                  `json:"server,omitempty"`
	Changes    []AssetSourceDiffChange `json:"changes,omitempty"`
}

// AssetSourceRunDiff is the comparison between one refresh run and the
// previous successful run of the same plan.
type AssetSourceRunDiff struct {
	ID            int64                 `json:"id"`
	Source        string                `json:"source"`
	RefreshPlanID int64                 `json:"refresh_plan_id"`
	CompanyID     int64                 `json:"company_id"`
	RunID         int64                 `json:"run_id"`
	PreviousRunID *int64                `json:"previous_run_id,omitempty"`
	Baseline      bool                  `json:"baseline"`
	AddedCount    int                   `json:"added_count"`
	RemovedCount  int                   `json:"removed_count"`
	ChangedCount  int                   `json:"changed_count"`
	Added         []AssetSourceDiffItem `json:"added"`
	Removed       []AssetSourceDiffItem `json:"removed"`
	Changed       []AssetSourceDiffItem `json:"changed"`
	CreatedAt     time.Time             `json:"created_at"`
}

// AssetSourceDiffResult is the pure comparison result before sampling.
type AssetSourceDiffResult struct {
	Added   []AssetSourceDiffItem
	Removed []AssetSourceDiffItem
	Changed []AssetSourceDiffItem
}

// DiffAssetSourceRunItems compares two runs by FOFA's stable row id (falling
// back to host/ip/port). ObservedAt is deliberately ignored: FOFA refreshes it
// on every crawl and would otherwise mark every row as changed.
func DiffAssetSourceRunItems(previous, current []AssetSourceRunItem) AssetSourceDiffResult {
	prevByKey := make(map[string]AssetSourceRunItem, len(previous))
	for _, item := range previous {
		if key := assetSourceDiffKey(item); key != "" {
			prevByKey[key] = item
		}
	}
	currByKey := make(map[string]AssetSourceRunItem, len(current))
	for _, item := range current {
		if key := assetSourceDiffKey(item); key != "" {
			currByKey[key] = item
		}
	}
	result := AssetSourceDiffResult{
		Added:   []AssetSourceDiffItem{},
		Removed: []AssetSourceDiffItem{},
		Changed: []AssetSourceDiffItem{},
	}
	for key, item := range currByKey {
		prev, ok := prevByKey[key]
		if !ok {
			result.Added = append(result.Added, assetSourceDiffItem(key, item, nil))
			continue
		}
		if changes := assetSourceDiffChanges(prev, item); len(changes) > 0 {
			result.Changed = append(result.Changed, assetSourceDiffItem(key, item, changes))
		}
	}
	for key, item := range prevByKey {
		if _, ok := currByKey[key]; !ok {
			result.Removed = append(result.Removed, assetSourceDiffItem(key, item, nil))
		}
	}
	return result
}

func assetSourceDiffKey(item AssetSourceRunItem) string {
	if id := strings.TrimSpace(item.ExternalID); id != "" {
		return "id:" + id
	}
	host := strings.ToLower(strings.TrimSpace(item.Host))
	ip := strings.TrimSpace(item.IP)
	if host == "" && ip == "" {
		return ""
	}
	port := 0
	if item.Port != nil {
		port = *item.Port
	}
	return "row:" + host + "\x00" + ip + "\x00" + strconv.Itoa(port)
}

func assetSourceDiffItem(key string, item AssetSourceRunItem, changes []AssetSourceDiffChange) AssetSourceDiffItem {
	return AssetSourceDiffItem{
		Key: key, ExternalID: item.ExternalID, Host: item.Host, Domain: item.Domain,
		IP: item.IP, Port: item.Port, Protocol: item.Protocol, Title: item.Title,
		Server: item.Server, Changes: changes,
	}
}

func assetSourceDiffChanges(prev, curr AssetSourceRunItem) []AssetSourceDiffChange {
	fields := []struct {
		name   string
		before string
		after  string
	}{
		{"host", prev.Host, curr.Host},
		{"domain", prev.Domain, curr.Domain},
		{"ip", prev.IP, curr.IP},
		{"port", assetSourcePortText(prev.Port), assetSourcePortText(curr.Port)},
		{"protocol", prev.Protocol, curr.Protocol},
		{"title", prev.Title, curr.Title},
		{"server", prev.Server, curr.Server},
	}
	out := []AssetSourceDiffChange{}
	for _, field := range fields {
		if field.before != field.after {
			out = append(out, AssetSourceDiffChange{Field: field.name, Before: field.before, After: field.after})
		}
	}
	return out
}

func assetSourcePortText(port *int) string {
	if port == nil {
		return ""
	}
	return strconv.Itoa(*port)
}

func truncateAssetSourceDiffItems(items []AssetSourceDiffItem) []AssetSourceDiffItem {
	if len(items) <= assetSourceDiffSampleLimit {
		return items
	}
	return items[:assetSourceDiffSampleLimit]
}

// CreateRefreshPlanDiff stores the diff for one completed refresh run. It is
// idempotent on run_id, so a retried scheduler tick cannot create duplicates.
func (s *AssetSourceStore) CreateRefreshPlanDiff(refreshPlanID, runID int64) (*AssetSourceRunDiff, error) {
	if refreshPlanID <= 0 || runID <= 0 {
		return nil, fmt.Errorf("%w: refresh_plan_id and run_id are required", ErrAssetSourceValidation)
	}
	var companyID int64
	if err := s.db.QueryRow(`SELECT company_id FROM asset_source_refresh_plans WHERE id=$1`, refreshPlanID).Scan(&companyID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetSourceNotFound
		}
		return nil, err
	}
	var runCompany sql.NullInt64
	var runPlan sql.NullInt64
	if err := s.db.QueryRow(`SELECT company_id, refresh_plan_id FROM asset_source_runs WHERE id=$1`, runID).Scan(&runCompany, &runPlan); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAssetSourceNotFound
		}
		return nil, err
	}
	if !runPlan.Valid || runPlan.Int64 != refreshPlanID {
		return nil, fmt.Errorf("%w: run does not belong to this refresh plan", ErrAssetSourceConflict)
	}
	if runCompany.Valid && runCompany.Int64 != companyID {
		return nil, fmt.Errorf("%w: run belongs to another company", ErrAssetSourceConflict)
	}

	var previousID sql.NullInt64
	err := s.db.QueryRow(`
SELECT id FROM asset_source_runs
WHERE refresh_plan_id=$1 AND id<$2 AND status IN ('succeeded','imported')
ORDER BY id DESC LIMIT 1`, refreshPlanID, runID).Scan(&previousID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	result := AssetSourceDiffResult{
		Added:   []AssetSourceDiffItem{},
		Removed: []AssetSourceDiffItem{},
		Changed: []AssetSourceDiffItem{},
	}
	if previousID.Valid {
		previous, err := s.runItemsForDiff(previousID.Int64)
		if err != nil {
			return nil, err
		}
		current, err := s.runItemsForDiff(runID)
		if err != nil {
			return nil, err
		}
		result = DiffAssetSourceRunItems(previous, current)
	}
	added := truncateAssetSourceDiffItems(result.Added)
	removed := truncateAssetSourceDiffItems(result.Removed)
	changed := truncateAssetSourceDiffItems(result.Changed)
	addedRaw, err := json.Marshal(added)
	if err != nil {
		return nil, err
	}
	removedRaw, err := json.Marshal(removed)
	if err != nil {
		return nil, err
	}
	changedRaw, err := json.Marshal(changed)
	if err != nil {
		return nil, err
	}
	var previousArg any
	if previousID.Valid {
		previousArg = previousID.Int64
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var id int64
	err = tx.QueryRow(`
INSERT INTO asset_source_run_diffs(
    source, refresh_plan_id, company_id, run_id, previous_run_id, baseline,
    added_count, removed_count, changed_count, added, removed, changed
) VALUES ('fofa', $1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10::jsonb, $11::jsonb)
ON CONFLICT (run_id) DO NOTHING
RETURNING id`,
		refreshPlanID, companyID, runID, previousArg, !previousID.Valid,
		len(result.Added), len(result.Removed), len(result.Changed),
		string(addedRaw), string(removedRaw), string(changedRaw)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.QueryRow(`SELECT id FROM asset_source_run_diffs WHERE run_id=$1`, runID).Scan(&id); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`
UPDATE asset_source_refresh_plans
SET last_diff_id=$2, last_diff_baseline=$3,
    last_added_count=$4, last_removed_count=$5, last_changed_count=$6,
    updated_at=now()
WHERE id=$1`, refreshPlanID, id, !previousID.Valid,
		len(result.Added), len(result.Removed), len(result.Changed)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRunDiff(id)
}

func (s *AssetSourceStore) runItemsForDiff(runID int64) ([]AssetSourceRunItem, error) {
	rows, err := s.db.Query(`
SELECT id, run_id, ordinal, external_id, host, domain, ip, port, protocol,
       title, server, observed_at
FROM asset_source_run_items
WHERE run_id=$1
ORDER BY ordinal, id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssetSourceRunItem{}
	for rows.Next() {
		var (
			item     AssetSourceRunItem
			port     sql.NullInt64
			observed sql.NullTime
		)
		if err := rows.Scan(&item.ID, &item.RunID, &item.Ordinal, &item.ExternalID,
			&item.Host, &item.Domain, &item.IP, &port, &item.Protocol,
			&item.Title, &item.Server, &observed); err != nil {
			return nil, err
		}
		if port.Valid {
			n := int(port.Int64)
			item.Port = &n
		}
		if observed.Valid {
			item.ObservedAt = &observed.Time
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetRunDiff returns one stored diff including its bounded sample lists.
func (s *AssetSourceStore) GetRunDiff(id int64) (*AssetSourceRunDiff, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: invalid diff id", ErrAssetSourceValidation)
	}
	var (
		item     AssetSourceRunDiff
		previous sql.NullInt64
		added    []byte
		removed  []byte
		changed  []byte
	)
	err := s.db.QueryRow(`
SELECT id, source, refresh_plan_id, company_id, run_id, previous_run_id,
       baseline, added_count, removed_count, changed_count,
       added, removed, changed, created_at
FROM asset_source_run_diffs WHERE id=$1`, id).Scan(
		&item.ID, &item.Source, &item.RefreshPlanID, &item.CompanyID, &item.RunID,
		&previous, &item.Baseline, &item.AddedCount, &item.RemovedCount,
		&item.ChangedCount, &added, &removed, &changed, &item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAssetSourceNotFound
	}
	if err != nil {
		return nil, err
	}
	if previous.Valid {
		item.PreviousRunID = &previous.Int64
	}
	if err := json.Unmarshal(added, &item.Added); err != nil {
		return nil, fmt.Errorf("decode added diff: %w", err)
	}
	if err := json.Unmarshal(removed, &item.Removed); err != nil {
		return nil, fmt.Errorf("decode removed diff: %w", err)
	}
	if err := json.Unmarshal(changed, &item.Changed); err != nil {
		return nil, fmt.Errorf("decode changed diff: %w", err)
	}
	if item.Added == nil {
		item.Added = []AssetSourceDiffItem{}
	}
	if item.Removed == nil {
		item.Removed = []AssetSourceDiffItem{}
	}
	if item.Changed == nil {
		item.Changed = []AssetSourceDiffItem{}
	}
	return &item, nil
}
