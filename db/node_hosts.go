package db

import (
	"errors"
)

// AssessNodeHosts resolves the structured host set of exploration nodes from
// the asset relations recorded for them: exploration_anchors rows pointing at
// assets and exploration_asset_refs rows pointing at cross-plane asset refs.
// Payload text is never parsed. Nodes without a resolvable binding are absent
// from the returned map, and a query failure is returned rather than treated
// as "no hosts" so callers can fail closed.
func (s *ExplorationStore) AssessNodeHosts(nodes []*Node) (map[int64][]string, error) {
	out := map[int64][]string{}
	if s == nil || s.db == nil {
		return out, errors.New("exploration store is unavailable")
	}
	nodeIDs := make([]int64, 0, len(nodes))
	seen := map[int64]bool{}
	for _, n := range nodes {
		if n == nil || n.ID <= 0 || seen[n.ID] {
			continue
		}
		seen[n.ID] = true
		nodeIDs = append(nodeIDs, n.ID)
	}
	if len(nodeIDs) == 0 {
		return out, nil
	}

	nodeAssets := map[int64]map[int64]bool{}
	rows, err := s.db.Query(`SELECT node_id, asset_id FROM exploration_anchors
WHERE node_id=ANY($1::bigint[])`, nodeIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var nodeID, assetID int64
		if err := rows.Scan(&nodeID, &assetID); err != nil {
			rows.Close()
			return nil, err
		}
		if assetID <= 0 {
			continue
		}
		if nodeAssets[nodeID] == nil {
			nodeAssets[nodeID] = map[int64]bool{}
		}
		nodeAssets[nodeID][assetID] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	nodeRefs := map[int64]map[int64]bool{}
	refRows, err := s.db.Query(`SELECT node_id, asset_ref_id FROM exploration_asset_refs
WHERE node_id=ANY($1::bigint[])`, nodeIDs)
	if err != nil {
		return nil, err
	}
	for refRows.Next() {
		var nodeID, refID int64
		if err := refRows.Scan(&nodeID, &refID); err != nil {
			refRows.Close()
			return nil, err
		}
		if refID <= 0 {
			continue
		}
		if nodeRefs[nodeID] == nil {
			nodeRefs[nodeID] = map[int64]bool{}
		}
		nodeRefs[nodeID][refID] = true
	}
	if err := refRows.Err(); err != nil {
		refRows.Close()
		return nil, err
	}
	refRows.Close()

	assetIDs := map[int64]bool{}
	for _, ids := range nodeAssets {
		for assetID := range ids {
			assetIDs[assetID] = true
		}
	}
	refIDs := map[int64]bool{}
	for _, ids := range nodeRefs {
		for refID := range ids {
			refIDs[refID] = true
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

	for nodeID, ids := range nodeAssets {
		hosts := map[string]bool{}
		for assetID := range ids {
			for _, host := range assetHosts[assetID] {
				hosts[host] = true
			}
		}
		if len(hosts) > 0 {
			out[nodeID] = sortedTrueStringKeys(hosts)
		}
	}
	for nodeID, ids := range nodeRefs {
		hosts := map[string]bool{}
		for _, host := range out[nodeID] {
			hosts[host] = true
		}
		for refID := range ids {
			for _, host := range refHosts[refID] {
				hosts[host] = true
			}
		}
		if len(hosts) > 0 {
			out[nodeID] = sortedTrueStringKeys(hosts)
		}
	}
	return out, nil
}
