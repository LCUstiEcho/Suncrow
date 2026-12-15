package db

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func ensureScanOwnerScopeTx(tx *sql.Tx, companyID int64) (int64, error) {
	if companyID > 0 {
		if _, err := tx.Exec(`
INSERT INTO asset_owner_scopes(kind, company_id)
VALUES ('company', $1)
ON CONFLICT DO NOTHING`, companyID); err != nil {
			return 0, err
		}
		var id int64
		err := tx.QueryRow(`
SELECT id FROM asset_owner_scopes WHERE kind='company' AND company_id=$1`, companyID).Scan(&id)
		return id, err
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM asset_owner_scopes WHERE kind='unassigned' LIMIT 1`).Scan(&id)
	return id, err
}

func validateScanNetworkScopeTx(tx *sql.Tx, ownerScopeID, scopeID int64) error {
	var exists bool
	if err := tx.QueryRow(`
SELECT EXISTS(
    SELECT 1 FROM network_scopes
    WHERE id=$1 AND owner_scope_id=$2 AND status <> 'archived'
)`, scopeID, ownerScopeID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errors.New("network_scope_id does not belong to this company or is archived")
	}
	return nil
}

func provisionalCIDRsForScanScope(scope scan.Scope) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(scope.CIDRs)+len(scope.IPs)+len(scope.URLs))
	add := func(raw string) {
		_, network, err := net.ParseCIDR(strings.TrimSpace(raw))
		if err != nil {
			return
		}
		value := network.String()
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	for _, cidr := range scope.CIDRs {
		add(cidr)
	}
	addHost := func(raw string) {
		ip := net.ParseIP(strings.Trim(strings.TrimSpace(raw), "[]"))
		if ip == nil {
			return
		}
		if v4 := ip.To4(); v4 != nil {
			add(v4.Mask(net.CIDRMask(24, 32)).String() + "/24")
			return
		}
		add(ip.Mask(net.CIDRMask(64, 128)).String() + "/64")
	}
	for _, ip := range scope.IPs {
		addHost(ip)
	}
	for _, rawURL := range scope.URLs {
		if parsed, err := url.Parse(strings.TrimSpace(rawURL)); err == nil {
			addHost(parsed.Hostname())
		}
	}
	return out
}

// ensureScanNetworkScopeTx binds a provisional network scope to an intranet
// scan job when the operator did not choose one. The scope stays marked
// needs_confirmation until an operator confirms or edits it.
func ensureScanNetworkScopeTx(tx *sql.Tx, ownerScopeID, jobID int64, jobName string, scope scan.Scope) (int64, error) {
	cidrs := provisionalCIDRsForScanScope(scope)
	name := strings.TrimSpace(jobName)
	if len(name) > 120 {
		name = name[:120]
	}
	var key string
	if len(cidrs) == 0 {
		key = fmt.Sprintf("provisional:scan_job:%d", jobID)
		if name == "" {
			name = fmt.Sprintf("待确认内网范围 #%d", jobID)
		} else {
			name = "待确认内网范围 · " + name
		}
	} else {
		key = networkScopeKey("待确认内网范围", cidrs)
		name = "待确认内网范围 · " + strings.Join(cidrs, ", ")
	}
	if len(name) > 200 {
		name = name[:200]
	}
	var id int64
	now := time.Now().UTC()
	err := tx.QueryRow(`
INSERT INTO network_scopes(owner_scope_id, scope_key, name, scope_kind, cidrs, provisional, status,
                           source_kind, source_ref, first_seen, last_seen)
VALUES ($1,$2,$3,'scan_source',$4::text[],true,'needs_confirmation','scan_job',$5,$6,$6)
ON CONFLICT (owner_scope_id, scope_key) DO UPDATE SET
    last_seen=GREATEST(network_scopes.last_seen, EXCLUDED.last_seen),
    source_ref=CASE WHEN network_scopes.source_ref='' THEN EXCLUDED.source_ref ELSE network_scopes.source_ref END,
    updated_at=now()
RETURNING id`,
		ownerScopeID, key, name, marshalStringArray(cidrs), fmt.Sprintf("scan_job:%d", jobID), now).Scan(&id)
	return id, err
}
