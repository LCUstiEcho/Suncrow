package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// FindingSemantics separates three questions that were previously collapsed
// into one "actionable" boolean:
//   - ProofValid: may the observation prove a goal when its evidence verifies?
//   - OpenForAction: should it drive new testing, exploitation or retest work?
//   - CurrentProgress: may it reset stagnation for its structured host?
type FindingSemantics struct {
	ProofValid      bool
	OpenForAction   bool
	CurrentProgress bool
}

// FindingStatusProofValid reports whether a triage status still represents a
// real vulnerability observation. Resolved, fixed and risk-accepted findings
// remain historical proof; false-positive, duplicate and ignored do not.
func FindingStatusProofValid(status string) bool {
	return !FindingStatusInvalidatesGoal(status)
}

// ClassifyFinding applies the shared finding lifecycle rules. effectiveDuplicate
// is true only when duplicate_of resolves to a live, proof-valid canonical row;
// an untrusted integer alone must never hide an observation.
func ClassifyFinding(status string, effectiveDuplicate bool) FindingSemantics {
	normalized := strings.ToLower(strings.TrimSpace(status))
	if normalized == "" {
		normalized = FindingPending
	}
	proofValid := FindingStatusProofValid(normalized)
	open := proofValid && !effectiveDuplicate
	switch normalized {
	case FindingPending, FindingInProgress, FindingConfirmed:
	default:
		open = false
	}
	return FindingSemantics{
		ProofValid:      proofValid,
		OpenForAction:   open,
		CurrentProgress: open,
	}
}

// FindingAssessment is the database-backed classification of one exploration
// finding node. Hosts contains only structured asset hosts, never values parsed
// from free-form summaries or evidence.
type FindingAssessment struct {
	Status             string
	DuplicateOf        int64
	EffectiveDuplicate bool
	Hosts              []string
	Semantics          FindingSemantics
}

type findingStatusRecord struct {
	ID          int64
	NodeID      int64
	Status      string
	DuplicateOf int64
}

type findingStatusQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func expandFindingStatusRecords(querier findingStatusQuerier, records map[int64]findingStatusRecord) error {
	queryIDs := map[int64]bool{}
	for _, record := range records {
		if record.DuplicateOf > 0 {
			if _, exists := records[record.DuplicateOf]; !exists {
				queryIDs[record.DuplicateOf] = true
			}
		}
	}
	for round := 0; round < 32 && len(queryIDs) > 0; round++ {
		ids := make([]int64, 0, len(queryIDs))
		for id := range queryIDs {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		rows, err := querier.Query(`SELECT id, COALESCE(status,'pending'), COALESCE(duplicate_of,0)
FROM findings WHERE id=ANY($1::bigint[])`, ids)
		if err != nil {
			return err
		}
		next := map[int64]bool{}
		for rows.Next() {
			var record findingStatusRecord
			if err := rows.Scan(&record.ID, &record.Status, &record.DuplicateOf); err != nil {
				rows.Close()
				return err
			}
			if _, exists := records[record.ID]; exists {
				continue
			}
			records[record.ID] = record
			if record.DuplicateOf > 0 {
				if _, exists := records[record.DuplicateOf]; !exists {
					next[record.DuplicateOf] = true
				}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		queryIDs = next
	}
	return nil
}

func effectiveFindingDuplicate(record findingStatusRecord, records map[int64]findingStatusRecord) bool {
	if record.DuplicateOf <= 0 {
		return false
	}
	seen := map[int64]bool{record.ID: true}
	current := record.DuplicateOf
	for depth := 0; current > 0 && depth < 32; depth++ {
		if seen[current] {
			return false
		}
		seen[current] = true
		canonical, exists := records[current]
		if !exists {
			return false
		}
		if canonical.DuplicateOf <= 0 {
			return FindingStatusProofValid(canonical.Status)
		}
		current = canonical.DuplicateOf
	}
	return false
}

// AssessFindings resolves finding status, canonical duplicate validity and
// structured asset hosts from database relations. The returned map is keyed by
// exploration node ID. Nodes without a findings row are omitted.
func (s *ExplorationStore) AssessFindings(nodes []*Node) (map[int64]FindingAssessment, error) {
	out := map[int64]FindingAssessment{}
	if s == nil || s.db == nil {
		return out, errors.New("exploration store is unavailable")
	}
	nodeIDs := make([]int64, 0, len(nodes))
	seenNodes := map[int64]bool{}
	for _, node := range nodes {
		if node == nil || node.Kind != KindFinding || node.ID <= 0 || seenNodes[node.ID] {
			continue
		}
		seenNodes[node.ID] = true
		nodeIDs = append(nodeIDs, node.ID)
	}
	if len(nodeIDs) == 0 {
		return out, nil
	}

	records := map[int64]findingStatusRecord{}
	findingNodes := map[int64]int64{}
	findingIDs := make([]int64, 0, len(nodeIDs))
	nodeAssets := map[int64]map[int64]bool{}
	rows, err := s.db.Query(`SELECT node_id, id, COALESCE(status,'pending'), COALESCE(duplicate_of,0),
       COALESCE(asset_ids,'[]'::jsonb)
FROM findings WHERE node_id=ANY($1::bigint[])`, nodeIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var record findingStatusRecord
		var rawAssets []byte
		if err := rows.Scan(&record.NodeID, &record.ID, &record.Status, &record.DuplicateOf, &rawAssets); err != nil {
			rows.Close()
			return nil, err
		}
		records[record.ID] = record
		findingNodes[record.NodeID] = record.ID
		findingIDs = append(findingIDs, record.ID)
		var assetIDs []int64
		_ = json.Unmarshal(rawAssets, &assetIDs)
		for _, assetID := range assetIDs {
			if assetID > 0 {
				if nodeAssets[record.NodeID] == nil {
					nodeAssets[record.NodeID] = map[int64]bool{}
				}
				nodeAssets[record.NodeID][assetID] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(records) == 0 {
		return out, nil
	}
	if err := expandFindingStatusRecords(s.db, records); err != nil {
		return nil, err
	}

	nodeRefs := map[int64]map[int64]bool{}
	addNodeLinks := func(query string, keys []int64, isAsset bool) error {
		if len(keys) == 0 {
			return nil
		}
		linkRows, err := s.db.Query(query, keys)
		if err != nil {
			return err
		}
		defer linkRows.Close()
		for linkRows.Next() {
			var nodeID, linkedID int64
			if err := linkRows.Scan(&nodeID, &linkedID); err != nil {
				return err
			}
			if linkedID <= 0 {
				continue
			}
			if isAsset {
				if nodeAssets[nodeID] == nil {
					nodeAssets[nodeID] = map[int64]bool{}
				}
				nodeAssets[nodeID][linkedID] = true
			} else {
				if nodeRefs[nodeID] == nil {
					nodeRefs[nodeID] = map[int64]bool{}
				}
				nodeRefs[nodeID][linkedID] = true
			}
		}
		return linkRows.Err()
	}
	if err := addNodeLinks(`SELECT node_id, asset_id FROM exploration_anchors
WHERE node_id=ANY($1::bigint[])`, nodeIDs, true); err != nil {
		return nil, err
	}
	if err := addNodeLinks(`SELECT node_id, asset_ref_id FROM exploration_asset_refs
WHERE node_id=ANY($1::bigint[])`, nodeIDs, false); err != nil {
		return nil, err
	}
	refRows, err := s.db.Query(`SELECT finding_id, asset_ref_id FROM finding_asset_refs
WHERE finding_id=ANY($1::bigint[])`, findingIDs)
	if err != nil {
		return nil, err
	}
	for refRows.Next() {
		var findingID, refID int64
		if err := refRows.Scan(&findingID, &refID); err != nil {
			refRows.Close()
			return nil, err
		}
		record, exists := records[findingID]
		if !exists || record.NodeID <= 0 || refID <= 0 {
			continue
		}
		if nodeRefs[record.NodeID] == nil {
			nodeRefs[record.NodeID] = map[int64]bool{}
		}
		nodeRefs[record.NodeID][refID] = true
	}
	if err := refRows.Err(); err != nil {
		refRows.Close()
		return nil, err
	}
	refRows.Close()

	assetIDs := map[int64]bool{}
	refIDs := map[int64]bool{}
	for _, ids := range nodeAssets {
		for id := range ids {
			assetIDs[id] = true
		}
	}
	for _, ids := range nodeRefs {
		for id := range ids {
			refIDs[id] = true
		}
	}
	assetHosts, err := s.structuredAssetHosts(sortedInt64Keys(assetIDs))
	if err != nil {
		return nil, err
	}
	refHosts, err := s.structuredAssetRefHosts(sortedInt64Keys(refIDs))
	if err != nil {
		return nil, err
	}

	for nodeID, findingID := range findingNodes {
		record := records[findingID]
		effectiveDuplicate := effectiveFindingDuplicate(record, records)
		hostSet := map[string]bool{}
		for assetID := range nodeAssets[nodeID] {
			for _, host := range assetHosts[assetID] {
				hostSet[host] = true
			}
		}
		for refID := range nodeRefs[nodeID] {
			for _, host := range refHosts[refID] {
				hostSet[host] = true
			}
		}
		hosts := make([]string, 0, len(hostSet))
		for host := range hostSet {
			hosts = append(hosts, host)
		}
		slices.Sort(hosts)
		out[nodeID] = FindingAssessment{
			Status:             record.Status,
			DuplicateOf:        record.DuplicateOf,
			EffectiveDuplicate: effectiveDuplicate,
			Hosts:              hosts,
			Semantics:          ClassifyFinding(record.Status, effectiveDuplicate),
		}
	}
	return out, nil
}

func sortedInt64Keys(values map[int64]bool) []int64 {
	out := make([]int64, 0, len(values))
	for id := range values {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func addStructuredHost(hosts map[string]bool, raw string) {
	if host := normalizeTargetHost(raw); host != "" {
		hosts[host] = true
	}
}

func addURLHost(hosts map[string]bool, raw string) {
	if host, _ := hostFromAssetURL(raw); host != "" {
		hosts[host] = true
	}
}

func (s *ExplorationStore) structuredAssetHosts(ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	assets, err := s.db.Assets().GetByIDs(ids)
	if err != nil {
		return nil, err
	}
	for _, asset := range assets {
		if asset == nil {
			continue
		}
		hosts := map[string]bool{}
		addStructuredHost(hosts, asset.Domain)
		addStructuredHost(hosts, asset.IP)
		for _, bound := range asset.BoundDomains {
			addStructuredHost(hosts, bound)
		}
		addURLHost(hosts, asset.URL)
		out[asset.ID] = sortedTrueStringKeys(hosts)
	}
	return out, nil
}

func sortedTrueStringKeys(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	slices.Sort(out)
	return out
}

func (s *ExplorationStore) structuredAssetRefHosts(ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`
SELECT r.id, COALESCE(h.fqdn,''), COALESCE(h.hostname,''), array_to_string(COALESCE(h.ip_addresses,'{}'::text[]), E'\n'), ''
FROM asset_refs r
JOIN intranet_hosts h ON h.ref_id=r.id
WHERE r.id=ANY($1::bigint[]) AND h.status<>'deleted'
UNION ALL
SELECT r.id, COALESCE(h.fqdn,''), COALESCE(h.hostname,''), array_to_string(COALESCE(h.ip_addresses,'{}'::text[]), E'\n'), ''
FROM asset_refs r
JOIN intranet_services svc ON svc.ref_id=r.id
JOIN intranet_hosts h ON h.ref_id=svc.host_ref_id
WHERE r.id=ANY($1::bigint[]) AND svc.status<>'deleted' AND h.status<>'deleted'
UNION ALL
SELECT r.id, COALESCE(h.fqdn,''), COALESCE(h.hostname,''), array_to_string(COALESCE(h.ip_addresses,'{}'::text[]), E'\n'), COALESCE(app.url,'')
FROM asset_refs r
JOIN intranet_apps app ON app.ref_id=r.id
LEFT JOIN intranet_hosts direct_host ON direct_host.ref_id=app.host_ref_id
LEFT JOIN intranet_services svc ON svc.ref_id=app.service_ref_id
LEFT JOIN intranet_hosts service_host ON service_host.ref_id=svc.host_ref_id
LEFT JOIN intranet_hosts h ON h.ref_id=COALESCE(direct_host.ref_id,service_host.ref_id)
WHERE r.id=ANY($1::bigint[]) AND app.status<>'deleted' AND (h.ref_id IS NULL OR h.status<>'deleted')
UNION ALL
SELECT r.id, COALESCE(h.fqdn,''), COALESCE(h.hostname,''), array_to_string(COALESCE(h.ip_addresses,'{}'::text[]), E'\n'), COALESCE(ep.url,'')
FROM asset_refs r
JOIN intranet_endpoints ep ON ep.ref_id=r.id
JOIN intranet_apps app ON app.ref_id=ep.app_ref_id
LEFT JOIN intranet_hosts direct_host ON direct_host.ref_id=app.host_ref_id
LEFT JOIN intranet_services svc ON svc.ref_id=app.service_ref_id
LEFT JOIN intranet_hosts service_host ON service_host.ref_id=svc.host_ref_id
LEFT JOIN intranet_hosts h ON h.ref_id=COALESCE(direct_host.ref_id,service_host.ref_id)
WHERE r.id=ANY($1::bigint[]) AND ep.status<>'deleted' AND app.status<>'deleted' AND (h.ref_id IS NULL OR h.status<>'deleted')
UNION ALL
SELECT r.id, COALESCE(a.domain,''), '',
       COALESCE(a.ip,''), COALESCE(a.url,'')
FROM asset_refs r
JOIN assets a ON r.plane='external' AND a.id=r.local_id
WHERE r.id=ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var refID int64
		var fqdn, hostname, ips, rawURL string
		if err := rows.Scan(&refID, &fqdn, &hostname, &ips, &rawURL); err != nil {
			return nil, err
		}
		hosts := map[string]bool{}
		for _, existing := range out[refID] {
			hosts[existing] = true
		}
		addStructuredHost(hosts, fqdn)
		addStructuredHost(hosts, hostname)
		for _, ip := range strings.Split(ips, "\n") {
			addStructuredHost(hosts, ip)
		}
		addURLHost(hosts, rawURL)
		out[refID] = sortedTrueStringKeys(hosts)
	}
	return out, rows.Err()
}
