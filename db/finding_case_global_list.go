package db

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// FindingCaseListFilter narrows the global issue list. An empty field means no
// constraint. CompanyID / Severity / GroupKind / ReportState / Query filter
// issues; the observation counts in the stats endpoint use the same clauses so
// the cards and the list can be reconciled.
type FindingCaseListFilter struct {
	State              string
	CompanyID          int64
	Severity           string
	GroupKind          string
	ReportState        string
	Status             string
	VerificationStatus string
	VulnClass          string
	TaskID             string
	Query              string
	Sort               string
	Limit              int
	Offset             int
}

func (f *FindingCaseListFilter) normalize() {
	f.State = strings.ToLower(strings.TrimSpace(f.State))
	f.Severity = strings.ToLower(strings.TrimSpace(f.Severity))
	f.GroupKind = strings.ToLower(strings.TrimSpace(f.GroupKind))
	f.ReportState = strings.ToLower(strings.TrimSpace(f.ReportState))
	f.Status = strings.ToLower(strings.TrimSpace(f.Status))
	f.VerificationStatus = strings.ToLower(strings.TrimSpace(f.VerificationStatus))
	f.VulnClass = strings.TrimSpace(f.VulnClass)
	f.TaskID = strings.TrimSpace(f.TaskID)
	f.Query = strings.TrimSpace(f.Query)
	f.Sort = strings.ToLower(strings.TrimSpace(f.Sort))
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
}

// memberFindingClauses translates the finding-level filters (the ones the
// all-findings table offers) into predicates on a findings row. Issues match
// when at least one member finding satisfies them. Placeholders start after
// offset positional arguments.
func (f FindingCaseListFilter) memberFindingClauses(alias string, offset int) ([]string, []any) {
	var clauses []string
	var args []any
	add := func(column, value string) {
		if value == "" {
			return
		}
		args = append(args, value)
		clauses = append(clauses, fmt.Sprintf("%s.%s=$%d", alias, column, offset+len(args)))
	}
	add("status", f.Status)
	add("verification_status", f.VerificationStatus)
	add("vulnclass", f.VulnClass)
	if f.TaskID == FindingUnassignedTask {
		clauses = append(clauses, fmt.Sprintf("(%s.task_id IS NULL OR NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id=%s.task_id))", alias, alias))
	} else if f.TaskID != "" {
		if tid, err := strconv.ParseInt(f.TaskID, 10, 64); err == nil && tid > 0 {
			args = append(args, tid)
			clauses = append(clauses, fmt.Sprintf("%s.task_id=$%d", alias, offset+len(args)))
		}
	}
	return clauses, args
}

func (f FindingCaseListFilter) caseWhere(activeOnly bool) (string, []any) {
	var clauses []string
	var args []any
	add := func(clause string, value any) {
		args = append(args, value)
		clauses = append(clauses, fmt.Sprintf(clause, len(args)))
	}
	if activeOnly {
		clauses = append(clauses, "c.state='active'")
	} else if f.State != "" {
		add("c.state=$%d", f.State)
	}
	if f.CompanyID > 0 {
		add("c.company_id=$%d", f.CompanyID)
	}
	if f.Severity != "" {
		add("c.severity=$%d", f.Severity)
	}
	if f.GroupKind != "" {
		add("c.group_kind=$%d", f.GroupKind)
	}
	switch f.ReportState {
	case "dirty":
		clauses = append(clauses, "c.report_dirty")
	case "ready":
		clauses = append(clauses, "(c.report_status='ready' AND NOT c.report_dirty)")
	case "pending":
		clauses = append(clauses, "c.report_status IN ('queued','generating')")
	case "failed":
		clauses = append(clauses, "c.report_status='failed'")
	case "none":
		clauses = append(clauses, "c.report_status='none'")
	}
	if f.Query != "" {
		args = append(args, "%"+f.Query+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf(`(c.title ILIKE $%d OR c.summary ILIKE $%d OR COALESCE(c.root_cause,'') ILIKE $%d
OR EXISTS (SELECT 1 FROM finding_case_members qm JOIN findings qf ON qf.id=qm.finding_id
           WHERE qm.case_id=c.id AND (COALESCE(qf.name,'') ILIKE $%d OR COALESCE(qf.vulnclass,'') ILIKE $%d)))`, n, n, n, n, n))
	}
	if memberClauses, memberArgs := f.memberFindingClauses("mf", len(args)); len(memberClauses) > 0 {
		args = append(args, memberArgs...)
		clauses = append(clauses, fmt.Sprintf(`EXISTS (SELECT 1 FROM finding_case_members mm JOIN findings mf ON mf.id=mm.finding_id
WHERE mm.case_id=c.id AND %s)`, strings.Join(memberClauses, " AND ")))
	}
	if len(clauses) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

func (f FindingCaseListFilter) orderBy() string {
	switch f.Sort {
	case "severity":
		return ` ORDER BY CASE c.severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END DESC,
COALESCE(c.last_seen_at, c.updated_at) DESC, c.id DESC`
	case "members":
		return ` ORDER BY (SELECT COUNT(*) FROM finding_case_members om WHERE om.case_id=c.id) DESC,
COALESCE(c.last_seen_at, c.updated_at) DESC, c.id DESC`
	default:
		return ` ORDER BY COALESCE(c.last_seen_at, c.updated_at) DESC, c.id DESC`
	}
}

// scanFindingCaseRow reads the finding_cases base columns shared by the single
// lookup and the batch list loader.
func scanFindingCaseRow(row interface{ Scan(dest ...any) error }) (*FindingCase, error) {
	c := &FindingCase{}
	var primary, splitFrom, restoredFrom sql.NullInt64
	var firstSeen, lastSeen sql.NullTime
	var confirmedAt, generatedAt sql.NullTime
	var companyID sql.NullInt64
	err := row.Scan(&c.ID, &c.TaskID, &c.Title, &c.Summary, &c.Severity, &c.Report, &c.ReportVersion, &c.State,
		&c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
		&c.RootCause, &primary, &c.GroupKind, &c.RelationSummary,
		&c.SeverityMode, &c.SeverityConfirmedValue, &c.SeverityConfirmedStale,
		&c.SeverityRationale, &c.SeverityConfirmedBy, &confirmedAt,
		&c.ReportMode, &c.ReportDirty, &c.ReportStatus, &c.ReportSourceDigest,
		&generatedAt, &c.ReportGeneratedBy, &c.ReportLastError,
		&c.Version, &c.MemberCount, &c.EffectiveMemberCount,
		&c.AssetCount, &c.TaskCount, &companyID,
		&firstSeen, &lastSeen, &splitFrom, &restoredFrom)
	if err != nil {
		return nil, err
	}
	if primary.Valid {
		v := primary.Int64
		c.PrimaryFindingID = &v
	}
	if splitFrom.Valid {
		v := splitFrom.Int64
		c.SplitFromCaseID = &v
	}
	if restoredFrom.Valid {
		v := restoredFrom.Int64
		c.RestoredFromCaseID = &v
	}
	if firstSeen.Valid {
		v := firstSeen.Time
		c.FirstSeenAt = &v
	}
	if lastSeen.Valid {
		v := lastSeen.Time
		c.LastSeenAt = &v
	}
	if confirmedAt.Valid {
		v := confirmedAt.Time
		c.SeverityConfirmedAt = &v
	}
	if generatedAt.Valid {
		v := generatedAt.Time
		c.ReportGeneratedAt = &v
	}
	if companyID.Valid {
		v := companyID.Int64
		c.CompanyID = &v
	}
	return c, nil
}

const findingCaseBaseColumns = `id, COALESCE(task_id,0), title, summary, severity, report, report_version, state,
       created_by, created_at, updated_at,
       COALESCE(root_cause,''), primary_finding_id, COALESCE(group_kind,'legacy'), COALESCE(relation_summary,''),
       COALESCE(severity_mode,'derived_max'), COALESCE(severity_confirmed_value,''), severity_confirmed_stale,
       COALESCE(severity_rationale,''), COALESCE(severity_confirmed_by,''), severity_confirmed_at,
       COALESCE(report_mode,'auto'), report_dirty, COALESCE(report_status,'none'), COALESCE(report_source_digest,''),
       report_generated_at, COALESCE(report_generated_by,''), COALESCE(report_last_error,''),
       COALESCE(version,1), COALESCE(member_count,0), COALESCE(effective_member_count,0),
       COALESCE(asset_count,0), COALESCE(task_count,0), company_id,
       first_seen_at, last_seen_at, split_from_case_id, restored_from_case_id`

// loadFindingCaseSummaries loads the list projection for the given case ids in
// a fixed number of queries (base rows, members, relations) regardless of how
// many issues are on the page. Events / reviews / closures stay on the detail
// endpoint.
func (d *DB) loadFindingCaseSummaries(ids []int64) ([]*FindingCase, error) {
	if len(ids) == 0 {
		return []*FindingCase{}, nil
	}
	rows, err := d.Query(`SELECT `+findingCaseBaseColumns+` FROM finding_cases WHERE id = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*FindingCase, len(ids))
	for rows.Next() {
		c, err := scanFindingCaseRow(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		byID[c.ID] = c
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	members, err := d.Query(`SELECT m.case_id, m.finding_id, COALESCE(f.vulnclass,''), COALESCE(f.name,''), COALESCE(f.severity,''),
       COALESCE(f.summary,''), COALESCE(f.status,'pending'), COALESCE(f.verification_status,''), m.added_by, m.added_at
FROM finding_case_members m JOIN findings f ON f.id = m.finding_id
WHERE m.case_id = ANY($1::bigint[]) ORDER BY m.case_id, m.finding_id`, ids)
	if err != nil {
		return nil, err
	}
	for members.Next() {
		var caseID int64
		var m FindingCaseMember
		if err := members.Scan(&caseID, &m.FindingID, &m.VulnClass, &m.Name, &m.Severity, &m.Summary, &m.Status, &m.VerificationStatus, &m.AddedBy, &m.AddedAt); err != nil {
			members.Close()
			return nil, err
		}
		if c := byID[caseID]; c != nil {
			c.Members = append(c.Members, m)
		}
	}
	if err := members.Err(); err != nil {
		members.Close()
		return nil, err
	}
	members.Close()

	rels, err := d.Query(`SELECT id, case_id, finding_a, finding_b, relation_kind, direction, confidence, rationale, source, created_by, created_at
FROM finding_case_relations WHERE case_id = ANY($1::bigint[]) ORDER BY case_id, finding_a, finding_b, relation_kind, id`, ids)
	if err != nil {
		return nil, err
	}
	for rels.Next() {
		var r FindingCaseRelation
		var conf sql.NullFloat64
		if err := rels.Scan(&r.ID, &r.CaseID, &r.FindingA, &r.FindingB, &r.RelationKind, &r.Direction, &conf, &r.Rationale, &r.Source, &r.CreatedBy, &r.CreatedAt); err != nil {
			rels.Close()
			return nil, err
		}
		if conf.Valid {
			v := conf.Float64
			r.Confidence = &v
		}
		if c := byID[r.CaseID]; c != nil {
			c.Relations = append(c.Relations, r)
		}
	}
	if err := rels.Err(); err != nil {
		rels.Close()
		return nil, err
	}
	rels.Close()

	out := make([]*FindingCase, 0, len(ids))
	for _, id := range ids {
		if c := byID[id]; c != nil {
			out = append(out, c)
		}
	}
	return out, nil
}

// ListFindingCasesGlobalFiltered lists issues newest-first with the filter
// applied to the issue row and (for q) its members.
func (d *DB) ListFindingCasesGlobalFiltered(filter FindingCaseListFilter) ([]*FindingCase, int, error) {
	filter.normalize()
	where, args := filter.caseWhere(false)
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_cases c`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	listArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)
	query := fmt.Sprintf(`SELECT c.id FROM finding_cases c%s%s LIMIT $%d OFFSET $%d`,
		where, filter.orderBy(), len(args)+1, len(args)+2)
	rows, err := d.Query(query, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	items, err := d.loadFindingCaseSummaries(ids)
	if err != nil {
		return nil, 0, err
	}
	if err := d.fillMatchedMemberCounts(filter, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListFindingCasesForExport returns every issue matching filter (capped) with
// members and relations, for the asynchronous issue-scope export.
func (d *DB) ListFindingCasesForExport(filter FindingCaseListFilter, max int) ([]*FindingCase, error) {
	filter.normalize()
	if max <= 0 || max > 5000 {
		max = 2000
	}
	where, args := filter.caseWhere(false)
	args = append(args, max)
	query := fmt.Sprintf(`SELECT c.id FROM finding_cases c%s%s LIMIT $%d`, where, filter.orderBy(), len(args))
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return d.loadFindingCaseSummaries(ids)
}

// fillMatchedMemberCounts annotates each issue with how many of its members
// match the member-level part of the filter (q / severity / company). When no
// member-level filter is set every member matches.
func (d *DB) fillMatchedMemberCounts(filter FindingCaseListFilter, items []*FindingCase) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	for _, c := range items {
		ids = append(ids, c.ID)
	}
	var clauses []string
	var args []any
	args = append(args, ids)
	if filter.Query != "" {
		args = append(args, "%"+filter.Query+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf(`(COALESCE(f.name,'') ILIKE $%d OR COALESCE(f.vulnclass,'') ILIKE $%d OR COALESCE(f.summary,'') ILIKE $%d)`, n, n, n))
	}
	if filter.Severity != "" {
		args = append(args, filter.Severity)
		clauses = append(clauses, fmt.Sprintf("f.severity=$%d", len(args)))
	}
	if filter.CompanyID > 0 {
		args = append(args, filter.CompanyID)
		clauses = append(clauses, fmt.Sprintf(`EXISTS (SELECT 1 FROM finding_asset_refs fr
JOIN asset_refs ar ON ar.id=fr.asset_ref_id
JOIN asset_owner_scopes os ON os.id=ar.owner_scope_id
WHERE fr.finding_id=f.id AND os.kind='company' AND os.company_id=$%d)`, len(args)))
	}
	if memberClauses, memberArgs := filter.memberFindingClauses("f", len(args)); len(memberClauses) > 0 {
		args = append(args, memberArgs...)
		clauses = append(clauses, memberClauses...)
	}
	query := `SELECT m.case_id, COUNT(*) FROM finding_case_members m JOIN findings f ON f.id=m.finding_id
WHERE m.case_id = ANY($1::bigint[])`
	if len(clauses) > 0 {
		query += " AND " + strings.Join(clauses, " AND ")
	}
	query += " GROUP BY m.case_id"
	rows, err := d.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	matched := map[int64]int{}
	for rows.Next() {
		var caseID int64
		var n int
		if err := rows.Scan(&caseID, &n); err != nil {
			return err
		}
		matched[caseID] = n
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range items {
		n := matched[c.ID]
		c.MatchedMemberCount = n
		c.MatchedObservationCount = n
	}
	return nil
}

// FindingCaseGlobalStatsFiltered computes the issue / observation counters for
// the active issues that match the case-level part of filter. The legacy
// findings stats endpoint keeps its observation-only meaning.
func (d *DB) FindingCaseGlobalStatsFiltered(filter FindingCaseListFilter) (*FindingCaseGlobalStats, error) {
	filter.normalize()
	st := &FindingCaseGlobalStats{BySeverity: map[string]int{}}
	where, args := filter.caseWhere(true)
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_cases c`+where, args...).Scan(&st.GroupedIssueCount); err != nil {
		return nil, err
	}

	var standaloneWhere []string
	var standaloneArgs []any
	standaloneWhere = append(standaloneWhere, "f.duplicate_of IS NULL",
		"NOT EXISTS (SELECT 1 FROM finding_case_members m JOIN finding_cases mc ON mc.id=m.case_id WHERE m.finding_id=f.id AND mc.state='active')")
	if filter.CompanyID > 0 {
		standaloneArgs = append(standaloneArgs, filter.CompanyID)
		standaloneWhere = append(standaloneWhere, fmt.Sprintf(`EXISTS (SELECT 1 FROM finding_asset_refs fr
JOIN asset_refs ar ON ar.id=fr.asset_ref_id
JOIN asset_owner_scopes os ON os.id=ar.owner_scope_id
WHERE fr.finding_id=f.id AND os.kind='company' AND os.company_id=$%d)`, len(standaloneArgs)))
	}
	if filter.Severity != "" {
		standaloneArgs = append(standaloneArgs, filter.Severity)
		standaloneWhere = append(standaloneWhere, fmt.Sprintf("f.severity=$%d", len(standaloneArgs)))
	}
	if filter.Query != "" {
		standaloneArgs = append(standaloneArgs, "%"+filter.Query+"%")
		n := len(standaloneArgs)
		standaloneWhere = append(standaloneWhere, fmt.Sprintf(`(COALESCE(f.name,'') ILIKE $%d OR COALESCE(f.vulnclass,'') ILIKE $%d OR COALESCE(f.summary,'') ILIKE $%d)`, n, n, n))
	}
	if memberClauses, memberArgs := filter.memberFindingClauses("f", len(standaloneArgs)); len(memberClauses) > 0 {
		standaloneArgs = append(standaloneArgs, memberArgs...)
		standaloneWhere = append(standaloneWhere, memberClauses...)
	}
	standaloneClause := " WHERE " + strings.Join(standaloneWhere, " AND ")
	if err := d.QueryRow(`SELECT COUNT(*) FROM findings f`+standaloneClause, standaloneArgs...).Scan(&st.StandaloneIssueCount); err != nil {
		return nil, err
	}
	st.IssueCount = st.GroupedIssueCount + st.StandaloneIssueCount

	var groupedMembers int
	if err := d.QueryRow(`SELECT COALESCE(SUM((SELECT COUNT(*) FROM finding_case_members m WHERE m.case_id=c.id)),0)
FROM finding_cases c`+where, args...).Scan(&groupedMembers); err != nil {
		return nil, err
	}
	st.ObservationCount = groupedMembers + st.StandaloneIssueCount

	var groupedUnique int
	if err := d.QueryRow(`SELECT COUNT(*) FROM finding_case_members m
JOIN finding_cases c ON c.id=m.case_id
JOIN findings f ON f.id=m.finding_id`+where+` AND f.duplicate_of IS NULL`, args...).Scan(&groupedUnique); err != nil {
		return nil, err
	}
	st.UniqueObservationCount = groupedUnique + st.StandaloneIssueCount

	collect := func(query string, queryArgs []any) error {
		rows, err := d.Query(query, queryArgs...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var sev string
			var n int
			if err := rows.Scan(&sev, &n); err != nil {
				return err
			}
			if sev == "" {
				sev = "unrated"
			}
			st.BySeverity[sev] += n
		}
		return rows.Err()
	}
	if err := collect(`SELECT COALESCE(c.severity,''), COUNT(*) FROM finding_cases c`+where+` GROUP BY 1`, args); err != nil {
		return nil, err
	}
	if err := collect(`SELECT COALESCE(f.severity,''), COUNT(*) FROM findings f`+standaloneClause+` GROUP BY 1`, standaloneArgs); err != nil {
		return nil, err
	}
	return st, nil
}
