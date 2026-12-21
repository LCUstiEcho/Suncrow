package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

var (
	ErrProxyAuthorizationMissing = errors.New("proxy company authorization is missing or inactive")
	ErrProxyScopeEmpty           = errors.New("proxy company has no approved probe scope")
)

type ProxyScopeEntry struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type ProxyReachabilityInput struct {
	RunnerID   string
	Kind       string
	Value      string
	ResolvedIP string
	Source     string
	Port       int
	LatencyMS  int
	Detail     map[string]any
}

type ProxyAccessEvent struct {
	CompanyID     int64
	RunnerID      string
	TaskID        int64
	Target        string
	Action        string
	Reason        string
	RequestID     string
	RequestedBy   string
	Protocol      string
	Purpose       string
	ScopeRevision int64
	RemoteAddr    string
	ResolvedIP    string
}

type ProxyCoverageItem struct {
	CompanyID      int64      `json:"company_id"`
	CompanyName    string     `json:"company_name"`
	Scope          string     `json:"scope"`
	Kind           string     `json:"kind"`
	Authorized     bool       `json:"authorized"`
	NodeIDs        []string   `json:"node_ids"`
	Nodes          []string   `json:"nodes"`
	Modes          []string   `json:"modes"`
	Status         string     `json:"status"`
	ProbePort      *int       `json:"port,omitempty"`
	LastVerifiedAt *time.Time `json:"last_verified_at,omitempty"`
}

type ProxyCoverageResult struct {
	Summary        ProxyCoverageSummary `json:"summary"`
	Items          []ProxyCoverageItem  `json:"items"`
	Authorizations int                  `json:"authorizations"`
}

type proxyReachabilityRow struct {
	RunnerID      string
	Kind          string
	Value         string
	CIDR          string
	ResolvedIPs   []string
	Source        string
	Port          int
	LastVerified  time.Time
	LatencyMillis int
}

type proxyOnlineNode struct {
	ID   string
	Name string
}

// CompanyAuthorizedScope returns the operator-approved target set currently
// usable for a company. An active company_authorizations row is mandatory. A
// non-empty scope_snapshot is an upper bound intersected with the approved
// company_scope; an empty snapshot falls back to company_scope alone. Risk
// verification and proxy reachability probes share this rule; it does not
// depend on proxy nodes.
func (d *DB) CompanyAuthorizedScope(ctx context.Context, companyID int64) ([]ProxyScopeEntry, error) {
	if companyID <= 0 {
		return nil, ErrProxyAuthorizationMissing
	}
	var active int
	if err := d.QueryRowContext(ctx, `
SELECT count(*)::int FROM company_authorizations
WHERE company_id=$1 AND status='active'
  AND starts_at <= now() AND ends_at > now()`, companyID).Scan(&active); err != nil {
		return nil, err
	}
	if active == 0 {
		return nil, ErrProxyAuthorizationMissing
	}

	rows, err := d.QueryContext(ctx, `
SELECT scope_snapshot FROM company_authorizations
WHERE company_id=$1 AND status='active'
  AND starts_at <= now() AND ends_at > now()
ORDER BY ends_at DESC, id DESC`, companyID)
	if err != nil {
		return nil, err
	}
	var snapshotScopes []ProxyScopeEntry
	seen := map[string]bool{}
	for rows.Next() {
		var snapshot []byte
		if err := rows.Scan(&snapshot); err != nil {
			_ = rows.Close()
			return nil, err
		}
		entries, err := parseAuthorizationScope(snapshot)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		for _, entry := range entries {
			key := entry.Kind + "\x00" + entry.Value
			if !seen[key] {
				seen[key] = true
				snapshotScopes = append(snapshotScopes, entry)
			}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	sortProxyScopes(snapshotScopes)

	companyRows, err := d.QueryContext(ctx, `
SELECT kind, COALESCE(domain,''), COALESCE(net::text,'')
FROM company_scope
WHERE company_id=$1 AND approved_by_operator=TRUE
  AND kind IN ('domain','ip','cidr')
ORDER BY kind, COALESCE(domain,''), COALESCE(net::text,'')`, companyID)
	if err != nil {
		return nil, err
	}
	defer companyRows.Close()
	var companyScopes []ProxyScopeEntry
	companySeen := map[string]bool{}
	for companyRows.Next() {
		var kind, domain, cidr string
		if err := companyRows.Scan(&kind, &domain, &cidr); err != nil {
			return nil, err
		}
		entry, ok, err := normalizeProbeScope(kind, domain, cidr)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		key := entry.Kind + "\x00" + entry.Value
		if !companySeen[key] {
			companySeen[key] = true
			companyScopes = append(companyScopes, entry)
		}
	}
	if err := companyRows.Err(); err != nil {
		return nil, err
	}
	sortProxyScopes(companyScopes)

	if len(snapshotScopes) == 0 {
		if len(companyScopes) == 0 {
			return nil, ErrProxyScopeEmpty
		}
		return companyScopes, nil
	}
	scopes := intersectProxyScopes(snapshotScopes, companyScopes)
	if len(scopes) == 0 {
		return nil, ErrProxyScopeEmpty
	}
	return scopes, nil
}

// ProbeScope returns the operator-approved target set currently usable for a
// company-level reachability probe.
func (s *ProxyNodeStore) ProbeScope(ctx context.Context, companyID int64) ([]ProxyScopeEntry, error) {
	return s.db.CompanyAuthorizedScope(ctx, companyID)
}

func parseAuthorizationScope(raw []byte) ([]ProxyScopeEntry, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var snapshot struct {
		Domains []string `json:"domains"`
		CIDRs   []string `json:"cidrs"`
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("invalid authorization scope_snapshot: %w", err)
	}
	seen := map[string]bool{}
	out := make([]ProxyScopeEntry, 0, len(snapshot.Domains)+len(snapshot.CIDRs))
	for _, domain := range snapshot.Domains {
		if strings.Contains(domain, "*") {
			return nil, fmt.Errorf("invalid authorization scope_snapshot: wildcard domain %q", domain)
		}
		entry, ok, err := normalizeProbeScope("domain", domain, "")
		if err != nil {
			return nil, err
		}
		if ok && !seen["domain\x00"+entry.Value] {
			seen["domain\x00"+entry.Value] = true
			out = append(out, entry)
		}
	}
	for _, cidr := range snapshot.CIDRs {
		if !strings.Contains(strings.TrimSpace(cidr), "/") {
			return nil, fmt.Errorf("invalid authorization scope_snapshot: CIDR %q must include a prefix", cidr)
		}
		entry, ok, err := normalizeProbeScope("cidr", "", cidr)
		if err != nil {
			return nil, err
		}
		if ok && !seen["cidr\x00"+entry.Value] {
			seen["cidr\x00"+entry.Value] = true
			out = append(out, entry)
		}
	}
	sortProxyScopes(out)
	return out, nil
}

func normalizeProbeScope(kind, domain, cidr string) (ProxyScopeEntry, bool, error) {
	switch kind {
	case "domain", "root_domain", "subdomain":
		value := strings.ToLower(strings.TrimSpace(domain))
		value = strings.TrimPrefix(strings.TrimPrefix(value, "*."), ".")
		value = strings.TrimSuffix(value, ".")
		return ProxyScopeEntry{Kind: "domain", Value: value}, value != "", nil
	case "ip", "cidr", "ip_range":
		raw := strings.TrimSpace(cidr)
		if raw == "" {
			return ProxyScopeEntry{}, false, nil
		}
		if !strings.Contains(raw, "/") {
			addr, err := netip.ParseAddr(raw)
			if err != nil {
				return ProxyScopeEntry{}, false, fmt.Errorf("invalid IP probe scope %q: %w", raw, err)
			}
			raw = netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()).String()
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return ProxyScopeEntry{}, false, fmt.Errorf("invalid CIDR probe scope %q: %w", raw, err)
		}
		return ProxyScopeEntry{Kind: "cidr", Value: prefix.Masked().String()}, true, nil
	default:
		return ProxyScopeEntry{}, false, nil
	}
}

func sortProxyScopes(scopes []ProxyScopeEntry) {
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].Kind != scopes[j].Kind {
			return scopes[i].Kind < scopes[j].Kind
		}
		return scopes[i].Value < scopes[j].Value
	})
}

// intersectProxyScopes applies the frozen-scope rule: an authorization
// snapshot is an upper bound, never a way to widen the current approved
// company_scope. CIDRs keep the more specific prefix; domains keep the more
// specific suffix. Cross-kind pairs do not intersect.
func intersectProxyScopes(a, b []ProxyScopeEntry) []ProxyScopeEntry {
	var out []ProxyScopeEntry
	seen := map[string]bool{}
	for _, left := range a {
		for _, right := range b {
			entry, ok := intersectProxyScope(left, right)
			if !ok {
				continue
			}
			key := entry.Kind + "\x00" + entry.Value
			if !seen[key] {
				seen[key] = true
				out = append(out, entry)
			}
		}
	}
	sortProxyScopes(out)
	return out
}

func intersectProxyScope(a, b ProxyScopeEntry) (ProxyScopeEntry, bool) {
	if a.Kind != b.Kind {
		return ProxyScopeEntry{}, false
	}
	switch a.Kind {
	case "domain":
		switch {
		case a.Value == b.Value, domainWithin(a.Value, b.Value):
			return a, true
		case domainWithin(b.Value, a.Value):
			return b, true
		default:
			return ProxyScopeEntry{}, false
		}
	case "cidr":
		left, err := netip.ParsePrefix(a.Value)
		if err != nil {
			return ProxyScopeEntry{}, false
		}
		right, err := netip.ParsePrefix(b.Value)
		if err != nil {
			return ProxyScopeEntry{}, false
		}
		switch {
		case prefixContains(left, right):
			return b, true
		case prefixContains(right, left):
			return a, true
		default:
			return ProxyScopeEntry{}, false
		}
	default:
		return ProxyScopeEntry{}, false
	}
}

func domainWithin(child, parent string) bool {
	return child == parent || strings.HasSuffix(child, "."+parent)
}

// ProxyScopeAllowsTarget is the panel-side pre-check before a reachability
// probe opens a tunnel stream. A literal IP must fall inside an authorized
// CIDR; a domain must match an authorized domain or one of its subdomains.
// The tunnel repeats the check with sandbox.EgressPolicy after any DNS lookup.
func ProxyScopeAllowsTarget(scopes []ProxyScopeEntry, host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(h, "]"), "["), ".")
	if h == "" {
		return false
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		for _, scope := range scopes {
			if scope.Kind != "cidr" {
				continue
			}
			prefix, err := netip.ParsePrefix(scope.Value)
			if err == nil && prefix.Contains(addr) {
				return true
			}
		}
		return false
	}
	for _, scope := range scopes {
		if scope.Kind == "domain" && (h == scope.Value || strings.HasSuffix(h, "."+scope.Value)) {
			return true
		}
	}
	return false
}

// RecordProxyReachability stores a successful probe as fresh evidence. CIDR
// probes use the schema's port=0 shape; domain probes retain the probed port.
func (s *ProxyNodeStore) RecordProxyReachability(ctx context.Context, in ProxyReachabilityInput) error {
	in.RunnerID = strings.TrimSpace(in.RunnerID)
	if in.RunnerID == "" {
		return fmt.Errorf("proxy reachability: runner_id is required")
	}
	if in.Source == "" {
		in.Source = "probe"
	}
	if in.Source != "probe" && in.Source != "reported" {
		return fmt.Errorf("proxy reachability: invalid source %q", in.Source)
	}
	var (
		cidr       any
		port       int
		resolvedIP []string
	)
	switch in.Kind {
	case "cidr":
		prefix, err := netip.ParsePrefix(strings.TrimSpace(in.Value))
		if err != nil {
			addr, addrErr := netip.ParseAddr(strings.TrimSpace(in.Value))
			if addrErr != nil {
				return fmt.Errorf("proxy reachability: invalid CIDR %q", in.Value)
			}
			prefix = netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen())
		}
		in.Value = prefix.Masked().String()
		cidr = in.Value
		port = 0
		if addr, err := netip.ParseAddr(strings.TrimSpace(in.ResolvedIP)); err == nil {
			resolvedIP = []string{addr.Unmap().String()}
		}
	case "domain":
		in.Value = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Value), "."))
		if in.Value == "" {
			return fmt.Errorf("proxy reachability: domain is required")
		}
		port = in.Port
		if port <= 0 || port > 65535 {
			return fmt.Errorf("proxy reachability: domain port is invalid")
		}
		if addr, err := netip.ParseAddr(strings.TrimSpace(in.ResolvedIP)); err == nil {
			resolvedIP = []string{addr.Unmap().String()}
		}
	default:
		return fmt.Errorf("proxy reachability: invalid kind %q", in.Kind)
	}

	detail, err := json.Marshal(in.Detail)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO runner_reachability
    (runner_id, kind, value, cidr, resolved_ips, source, port,
     last_verified_at, latency_ms, detail)
VALUES ($1,$2,$3,$4,$5::inet[],$6,$7,now(),$8,$9::jsonb)
ON CONFLICT (runner_id, kind, value, source, port) DO UPDATE SET
    cidr=EXCLUDED.cidr,
    resolved_ips=EXCLUDED.resolved_ips,
    last_verified_at=EXCLUDED.last_verified_at,
    latency_ms=EXCLUDED.latency_ms,
    detail=EXCLUDED.detail`,
		in.RunnerID, in.Kind, in.Value, cidr, resolvedIP, in.Source, port,
		in.LatencyMS, string(detail))
	return err
}

// RecordProxyAccess writes one connection decision to audit_events. It never
// stores request/response bodies, headers or credentials.
func (s *ProxyNodeStore) RecordProxyAccess(ctx context.Context, e ProxyAccessEvent) error {
	if e.Action != "proxy.connect" && e.Action != "proxy.deny" &&
		e.Action != "proxy.dns" && e.Action != "proxy.dns_deny" &&
		e.Action != "proxy.handshake" {
		return fmt.Errorf("proxy audit: invalid action %q", e.Action)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	after := map[string]any{
		"reason":         e.Reason,
		"protocol":       e.Protocol,
		"purpose":        e.Purpose,
		"scope_revision": e.ScopeRevision,
	}
	if e.ResolvedIP != "" {
		after["resolved_ip"] = e.ResolvedIP
	}
	if e.RequestedBy != "" {
		after["requested_by"] = e.RequestedBy
	}
	var taskID *int64
	if e.TaskID > 0 {
		taskID = &e.TaskID
	}
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "agent", ActorID: e.RunnerID, CompanyID: e.CompanyID, RunnerID: e.RunnerID,
		TaskID: taskID, Action: e.Action, Target: e.Target, After: after,
		RequestID: e.RequestID, RemoteAddr: e.RemoteAddr,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// Coverage builds the operator-visible matrix from active authorizations, online
// tunnel nodes and fresh reachability evidence. It does not infer reachability
// from an empty declaration: no fresh evidence is "unverified", not "covered".
func (s *ProxyNodeStore) Coverage(ctx context.Context, companyID int64) (*ProxyCoverageResult, error) {
	args := []any{}
	where := `WHERE a.status='active' AND a.starts_at <= now() AND a.ends_at > now()`
	if companyID > 0 {
		args = append(args, companyID)
		where += fmt.Sprintf(" AND a.company_id=$%d", len(args))
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT a.company_id, c.name
FROM company_authorizations a
JOIN companies c ON c.id=a.company_id
`+where+`
ORDER BY a.company_id, a.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type companyAuth struct {
		id   int64
		name string
	}
	var auths []companyAuth
	for rows.Next() {
		var a companyAuth
		if err := rows.Scan(&a.id, &a.name); err != nil {
			return nil, err
		}
		auths = append(auths, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := &ProxyCoverageResult{Authorizations: len(auths), Items: []ProxyCoverageItem{}}
	seenCompany := map[int64]bool{}
	for _, auth := range auths {
		if seenCompany[auth.id] {
			continue
		}
		seenCompany[auth.id] = true
		scopes, err := s.ProbeScope(ctx, auth.id)
		if err != nil {
			if errors.Is(err, ErrProxyScopeEmpty) {
				continue
			}
			return nil, err
		}
		nodes, err := s.coverageNodes(ctx, auth.id)
		if err != nil {
			return nil, err
		}
		reach, err := s.coverageReachability(ctx, auth.id)
		if err != nil {
			return nil, err
		}
		nodeNames := map[string]string{}
		for _, node := range nodes {
			nodeNames[node.ID] = node.Name
		}

		for _, scope := range scopes {
			item := ProxyCoverageItem{
				CompanyID: auth.id, CompanyName: auth.name, Scope: scope.Value,
				Kind: scope.Kind, Authorized: true, Modes: []string{"tunnel"},
				NodeIDs: []string{}, Nodes: []string{},
			}
			var matched []proxyReachabilityRow
			for _, rec := range reach {
				if coverageScopeMatches(scope, rec) {
					matched = append(matched, rec)
				}
			}
			nodeSeen := map[string]bool{}
			for _, rec := range matched {
				if nodeSeen[rec.RunnerID] {
					continue
				}
				nodeSeen[rec.RunnerID] = true
				item.NodeIDs = append(item.NodeIDs, rec.RunnerID)
				if name := nodeNames[rec.RunnerID]; name != "" {
					item.Nodes = append(item.Nodes, name)
				}
				if item.LastVerifiedAt == nil || rec.LastVerified.After(*item.LastVerifiedAt) {
					verified := rec.LastVerified.UTC()
					item.LastVerifiedAt = &verified
					if scope.Kind == "domain" {
						port := rec.Port
						item.ProbePort = &port
					}
				}
			}
			switch {
			case len(nodes) == 0:
				item.Status = "gap"
			case len(matched) > 0:
				item.Status = "covered"
			default:
				item.Status = "unverified"
			}
			countCoverage(out, item.Status)
			out.Items = append(out.Items, item)
		}

		// CIDRs learned by a node but not contained by any authorized CIDR are
		// overreach. A domain probe never creates a new authorization row.
		for _, rec := range reach {
			if rec.Kind != "cidr" || reachabilityContainedByAny(rec, scopes) {
				continue
			}
			verified := rec.LastVerified.UTC()
			out.Items = append(out.Items, ProxyCoverageItem{
				CompanyID: auth.id, CompanyName: auth.name, Scope: rec.Value,
				Kind: "cidr", Authorized: false, Modes: []string{"tunnel"},
				NodeIDs: []string{rec.RunnerID}, Nodes: namesForIDs(nodeNames, []string{rec.RunnerID}),
				Status: "overreach", LastVerifiedAt: &verified,
			})
			countCoverage(out, "overreach")
		}
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if a.CompanyID != b.CompanyID {
			return a.CompanyID < b.CompanyID
		}
		ra, rb := coverageRank(a.Status), coverageRank(b.Status)
		if ra != rb {
			return ra < rb
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Scope < b.Scope
	})
	return out, nil
}

func (s *ProxyNodeStore) coverageNodes(ctx context.Context, companyID int64) ([]proxyOnlineNode, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id::text, name FROM runners
WHERE company_id=$1 AND execution_mode='tunnel'
  AND status='online' AND desired_state='active'
ORDER BY lower(name), id`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []proxyOnlineNode
	for rows.Next() {
		var node proxyOnlineNode
		if err := rows.Scan(&node.ID, &node.Name); err != nil {
			return nil, err
		}
		out = append(out, node)
	}
	return out, rows.Err()
}

func (s *ProxyNodeStore) coverageReachability(ctx context.Context, companyID int64) ([]proxyReachabilityRow, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT rr.runner_id::text, rr.kind, rr.value, COALESCE(rr.cidr::text,''),
       COALESCE(array_to_string(rr.resolved_ips, ','),''),
       rr.source, rr.port, rr.last_verified_at, COALESCE(rr.latency_ms,0)
FROM runner_reachability rr
JOIN runners r ON r.id=rr.runner_id
WHERE r.company_id=$1 AND r.execution_mode='tunnel'
  AND r.status='online' AND r.desired_state='active'
  AND rr.source IN ('probe','reported')
  AND rr.last_verified_at > now() - interval '24 hours'`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []proxyReachabilityRow
	for rows.Next() {
		var (
			rec      proxyReachabilityRow
			resolved string
			verified time.Time
		)
		if err := rows.Scan(
			&rec.RunnerID, &rec.Kind, &rec.Value, &rec.CIDR, &resolved,
			&rec.Source, &rec.Port, &verified, &rec.LatencyMillis,
		); err != nil {
			return nil, err
		}
		if resolved != "" {
			rec.ResolvedIPs = strings.Split(resolved, ",")
		}
		rec.LastVerified = verified
		out = append(out, rec)
	}
	return out, rows.Err()
}

func coverageScopeMatches(scope ProxyScopeEntry, rec proxyReachabilityRow) bool {
	if scope.Kind != rec.Kind {
		return false
	}
	if scope.Kind == "domain" {
		return rec.Value == scope.Value || strings.HasSuffix(rec.Value, "."+scope.Value)
	}
	authorized, err := netip.ParsePrefix(scope.Value)
	if err != nil {
		return false
	}
	reachable, err := netip.ParsePrefix(rec.Value)
	if err != nil {
		return false
	}
	return prefixContains(authorized, reachable)
}

func reachabilityContainedByAny(rec proxyReachabilityRow, scopes []ProxyScopeEntry) bool {
	for _, scope := range scopes {
		if scope.Kind == "cidr" && coverageScopeMatches(scope, rec) {
			return true
		}
	}
	return false
}

func prefixContains(outer, inner netip.Prefix) bool {
	if outer.Addr().BitLen() != inner.Addr().BitLen() {
		return false
	}
	return outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr())
}

func namesForIDs(names map[string]string, ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if name := names[id]; name != "" {
			out = append(out, name)
		}
	}
	return out
}

func coverageRank(status string) int {
	switch status {
	case "overreach":
		return 0
	case "gap":
		return 1
	case "unverified":
		return 2
	default:
		return 3
	}
}

func countCoverage(out *ProxyCoverageResult, status string) {
	switch status {
	case "covered":
		out.Summary.Covered++
	case "gap":
		out.Summary.Gaps++
	case "overreach":
		out.Summary.Overreach++
	case "unverified":
		out.Summary.Unverified++
	}
}
