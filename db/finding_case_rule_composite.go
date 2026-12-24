package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Composite escalation keywords. A deterministic rule only proposes a
// composite chain when one finding yields a prerequisite (enabler: leaked
// information, exposure, weak posture) and another on the same asset yields a
// concrete exploitation primitive (impact). Suggestions are never
// auto-accepted and never raise severity without a human decision.
var (
	compositeImpactKeywords = []string{
		"injection", "remote code execution", "code execution", "command execution",
		"arbitrary code", "sql injection", "sqli", "xss", "cross-site scripting",
		"deserialization", "deserialize", "auth bypass", "authentication bypass",
		"authorization bypass", "access control", "privilege escalation",
		"file upload", "arbitrary file", "path traversal", "directory traversal",
		"local file inclusion", "remote file inclusion", "file inclusion", "lfi", "rfi",
		"xxe", "xml external", "ssti", "template injection", "ssrf",
		"server-side request", "idor", "insecure direct", "weak password",
		"default password", "default credential", "code injection",
		"expression language injection",
	}
	compositeEnablerKeywords = []string{
		"info", "disclosure", "leak", "exposure", "exposed", "misconfig", "cors",
		"subdomain takeover", "subdomain-takeover", "takeover", "dangling",
		"directory listing", "debug", "verbose", "backup", "source code",
		"swagger", "api docs", "crossdomain", "clickjack", "transport", "tls",
		"certificate", "hsts", "plaintext", "enumeration", "open redirect",
	}
)

type compositeFindingRow struct {
	ID        int64
	VulnClass string
	Severity  string
	CaseID    int64
}

func caseCompositeRole(vulnclass string) string {
	v := strings.ToLower(strings.TrimSpace(vulnclass))
	if v == "" {
		return ""
	}
	// Short tokens need boundary checks to avoid accidental matches (for
	// example "rce" inside "source").
	if v == "rce" || strings.HasPrefix(v, "rce ") || strings.HasPrefix(v, "rce/") ||
		strings.Contains(v, " rce") || strings.Contains(v, "(rce") {
		return "impact"
	}
	for _, k := range compositeImpactKeywords {
		if strings.Contains(v, k) {
			return "impact"
		}
	}
	for _, k := range compositeEnablerKeywords {
		if strings.Contains(v, k) {
			return "enabler"
		}
	}
	return ""
}

func escalateFindingSeverity(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case SeverityLow:
		return SeverityMedium
	case SeverityMedium:
		return SeverityHigh
	case SeverityHigh:
		return SeverityCritical
	}
	return ""
}

// runFindingCaseCompositeRulePass records pending composite_escalation
// suggestions for findings on the same asset reference that combine an
// enabler with an impact. It never auto-accepts, even when rule auto-accept is
// enabled.
func (d *DB) runFindingCaseCompositeRulePass(res *FindingCaseRuleRunResult, maxIDBefore int64, limit int) error {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.Query(`SELECT fr.asset_ref_id, f.id, COALESCE(f.vulnclass,''), COALESCE(f.severity,''), COALESCE(m.case_id,0)
FROM findings f
JOIN finding_asset_refs fr ON fr.finding_id = f.id
LEFT JOIN finding_case_members m ON m.finding_id = f.id
WHERE f.duplicate_of IS NULL
  AND COALESCE(f.dedup_bypass,false)=false
  AND lower(COALESCE(f.status,'pending')) NOT IN ('false_positive','ignored','duplicate')
  AND COALESCE(f.vulnclass,'') <> ''
  AND fr.asset_ref_id IN (
      SELECT fr2.asset_ref_id
      FROM findings f2 JOIN finding_asset_refs fr2 ON fr2.finding_id = f2.id
      WHERE f2.duplicate_of IS NULL AND COALESCE(f2.dedup_bypass,false)=false
        AND lower(COALESCE(f2.status,'pending')) NOT IN ('false_positive','ignored','duplicate')
        AND COALESCE(f2.vulnclass,'') <> ''
      GROUP BY fr2.asset_ref_id
      HAVING COUNT(DISTINCT lower(f2.vulnclass)) >= 2
      ORDER BY MAX(f2.created_at) DESC
      LIMIT $1)
ORDER BY fr.asset_ref_id, f.id`, limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	groups := map[int64][]compositeFindingRow{}
	var order []int64
	for rows.Next() {
		var assetRefID int64
		var r compositeFindingRow
		if err := rows.Scan(&assetRefID, &r.ID, &r.VulnClass, &r.Severity, &r.CaseID); err != nil {
			return err
		}
		if _, ok := groups[assetRefID]; !ok {
			order = append(order, assetRefID)
		}
		groups[assetRefID] = append(groups[assetRefID], r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, assetRefID := range order {
		group := groups[assetRefID]
		var impacts, enablers []compositeFindingRow
		for _, r := range group {
			switch caseCompositeRole(r.VulnClass) {
			case "impact":
				impacts = append(impacts, r)
			case "enabler":
				enablers = append(enablers, r)
			}
		}
		if len(impacts) == 0 || len(enablers) == 0 {
			continue
		}
		sort.SliceStable(impacts, func(i, j int) bool {
			ri, rj := severityRank(impacts[i].Severity), severityRank(impacts[j].Severity)
			if ri != rj {
				return ri > rj
			}
			return impacts[i].ID < impacts[j].ID
		})
		sort.SliceStable(enablers, func(i, j int) bool { return enablers[i].ID < enablers[j].ID })

		chosen := []compositeFindingRow{impacts[0]}
		seenClass := map[string]bool{strings.ToLower(strings.TrimSpace(impacts[0].VulnClass)): true}
		for _, e := range enablers {
			if len(chosen) >= 3 {
				break
			}
			if e.ID == impacts[0].ID {
				continue
			}
			cls := strings.ToLower(strings.TrimSpace(e.VulnClass))
			if seenClass[cls] {
				continue
			}
			seenClass[cls] = true
			chosen = append(chosen, e)
		}
		if len(chosen) < 2 {
			continue
		}
		caseSet := map[int64]bool{}
		var standalone []compositeFindingRow
		for _, r := range chosen {
			if r.CaseID > 0 {
				caseSet[r.CaseID] = true
			} else {
				standalone = append(standalone, r)
			}
		}
		if len(caseSet) > 1 || len(standalone) == 0 {
			continue
		}
		var targetCaseID int64
		for cid := range caseSet {
			targetCaseID = cid
		}
		primary := standalone[0].ID
		var others []int64
		for _, r := range standalone[1:] {
			others = append(others, r.ID)
		}
		if targetCaseID > 0 {
			anchor, err := d.findingCaseAnchor(targetCaseID)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrFindingCaseNotFound) {
					continue
				}
				return err
			}
			others = append([]int64{anchor}, others...)
		}
		if len(others) == 0 {
			continue
		}
		allIDs := append([]int64{primary}, others...)
		keys, err := findingCompanyKeysQ(d, allIDs)
		if err != nil {
			return err
		}
		first := keys[primary]
		if strings.HasPrefix(first, "multi:") {
			continue
		}
		consistent := true
		for _, id := range others {
			if strings.HasPrefix(keys[id], "multi:") || keys[id] != first {
				consistent = false
				break
			}
		}
		if !consistent {
			continue
		}
		derivedSevs := make([]string, 0, len(chosen))
		for _, r := range chosen {
			derivedSevs = append(derivedSevs, r.Severity)
		}
		derived := maxFindingSeverity(derivedSevs)
		if targetCaseID > 0 {
			var caseSeverity string
			if err := d.QueryRow(`SELECT COALESCE(severity,'') FROM finding_cases WHERE id=$1`, targetCaseID).Scan(&caseSeverity); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				return err
			}
			if severityRank(caseSeverity) > severityRank(derived) {
				derived = strings.ToLower(strings.TrimSpace(caseSeverity))
			}
		}
		suggested := escalateFindingSeverity(derived)
		if suggested == "" {
			continue
		}

		ordered := make([]compositeFindingRow, 0, len(chosen))
		for _, r := range chosen {
			if caseCompositeRole(r.VulnClass) == "enabler" {
				ordered = append(ordered, r)
			}
		}
		for _, r := range chosen {
			if caseCompositeRole(r.VulnClass) == "impact" {
				ordered = append(ordered, r)
			}
		}
		steps := make([]map[string]any, 0, len(ordered))
		enablerClasses := make([]string, 0, len(ordered))
		var impactClass string
		for i, r := range ordered {
			role := caseCompositeRole(r.VulnClass)
			action := "Chain with the prerequisite finding(s) to increase impact"
			if role == "enabler" {
				action = "Obtain prerequisite information or access"
				enablerClasses = append(enablerClasses, r.VulnClass)
			} else {
				impactClass = r.VulnClass
			}
			steps = append(steps, map[string]any{
				"step":       i + 1,
				"role":       role,
				"finding_id": r.ID,
				"vulnclass":  r.VulnClass,
				"severity":   r.Severity,
				"action":     action,
			})
		}
		chain, err := json.Marshal(steps)
		if err != nil {
			return err
		}
		rationale := normalizeCaseText(fmt.Sprintf(
			"Rule composite_escalation: on asset_ref #%d, %s can enable %s; combined severity %s is above the derived max %s",
			assetRefID, strings.Join(enablerClasses, ", "), impactClass, suggested, derived), findingCaseMaxNote)
		res.CompositeCandidates++
		sg, err := d.CreateFindingCaseSuggestion("rule", SuggestionActionMerge, primary, others, targetCaseID,
			CaseRelationComposite, rationale, 0.5, chain, "", "", CaseGroupComposite, suggested, 0)
		if err != nil {
			if errors.Is(err, ErrFindingCaseConflict) || errors.Is(err, ErrFindingCaseInvalid) ||
				errors.Is(err, ErrFindingNotFound) {
				continue
			}
			return err
		}
		if sg.ID > maxIDBefore {
			res.Created++
			res.CompositeCreated++
		}
	}
	return nil
}
