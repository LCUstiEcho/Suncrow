package server

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/LCUstiEcho/suncrow/db"
)

const riskMatchRulesSchemaVersion = 1

func buildRiskMatchRules(configurations []nvdConfiguration) (db.RiskMatchRuleSet, error) {
	out := db.RiskMatchRuleSet{SchemaVersion: riskMatchRulesSchemaVersion}
	for _, configuration := range configurations {
		operator, err := normalizedRiskRuleOperator(configuration.Operator)
		if err != nil {
			return out, err
		}
		ruleConfiguration := db.RiskMatchConfiguration{
			Operator: operator,
			Negate:   configuration.Negate,
		}
		for _, node := range configuration.Nodes {
			nodeOperator, err := normalizedRiskRuleOperator(node.Operator)
			if err != nil {
				return out, err
			}
			ruleNode := db.RiskMatchNode{Operator: nodeOperator, Negate: node.Negate}
			for _, criterion := range node.CPEMatch {
				criteria := strings.TrimSpace(criterion.Criteria)
				if !strings.HasPrefix(strings.ToLower(criteria), "cpe:") {
					continue
				}
				ruleNode.Criteria = append(ruleNode.Criteria, db.RiskMatchCriterion{
					MatchCriteriaID:  criterion.MatchCriteriaID,
					Vulnerable:       criterion.Vulnerable,
					CPE:              criteria,
					VersionStartIncl: normVersion(criterion.VersionStartIncl),
					VersionStartExcl: normVersion(criterion.VersionStartExcl),
					VersionEndIncl:   normVersion(criterion.VersionEndIncl),
					VersionEndExcl:   normVersion(criterion.VersionEndExcl),
				})
			}
			if len(ruleNode.Criteria) > 0 {
				ruleConfiguration.Nodes = append(ruleConfiguration.Nodes, ruleNode)
			}
		}
		if len(ruleConfiguration.Nodes) > 0 {
			out.Configurations = append(out.Configurations, ruleConfiguration)
		}
	}
	return out, nil
}

func normalizedRiskRuleOperator(value string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "", "OR":
		return "OR", nil
	case "AND":
		return "AND", nil
	default:
		return "", fmt.Errorf("unsupported NVD configuration operator %q", value)
	}
}

type riskRuleResult struct {
	matched           bool
	matchedVulnerable bool
	reasons           map[string]bool
}

func (idx *riskMatchIndex) matchRules(rules db.RiskMatchRuleSet) []db.RiskIntelMatch {
	candidates := map[int64]riskAssetRef{}
	for _, configuration := range rules.Configurations {
		for _, node := range configuration.Nodes {
			for _, criterion := range node.Criteria {
				vendor, product := cpeVendorProduct(criterion.CPE)
				if product == "" {
					continue
				}
				refs := idx.cpeByVendorProduct[vendor+":"+product]
				if len(refs) == 0 {
					refs = idx.cpeByProduct[product]
				}
				for _, ref := range refs {
					candidates[ref.refID] = ref
				}
				for _, ref := range idx.refsForPhrase(product) {
					candidates[ref.refID] = ref
				}
			}
		}
	}

	matches := make([]db.RiskIntelMatch, 0)
	for _, ref := range candidates {
		asset, ok := idx.assetByRef[ref.refID]
		if !ok {
			continue
		}
		result := idx.evaluateRules(rules, asset)
		if !result.matched || !result.matchedVulnerable || len(result.reasons) == 0 {
			continue
		}
		reasons := make([]string, 0, len(result.reasons))
		for reason := range result.reasons {
			reasons = append(reasons, reason)
		}
		sort.Strings(reasons)
		matches = append(matches, db.RiskIntelMatch{
			AssetRefID: ref.refID,
			AssetID:    ref.id,
			CompanyID:  ref.companyID,
			Reasons:    reasons,
		})
	}
	sortRiskMatches(matches)
	return matches
}

func (idx *riskMatchIndex) evaluateRules(rules db.RiskMatchRuleSet, asset db.RiskIntelAsset) riskRuleResult {
	combined := riskRuleResult{}
	for _, configuration := range rules.Configurations {
		results := make([]riskRuleResult, 0, len(configuration.Nodes))
		for _, node := range configuration.Nodes {
			results = append(results, evaluateRuleGroup(node.Operator, node.Negate, node.Criteria, asset))
		}
		result := combineRuleResults(configuration.Operator, configuration.Negate, results)
		if result.matched && result.matchedVulnerable {
			combined.matched = true
			combined.matchedVulnerable = true
			if combined.reasons == nil {
				combined.reasons = map[string]bool{}
			}
			for reason := range result.reasons {
				combined.reasons[reason] = true
			}
		}
	}
	return combined
}

func evaluateRuleGroup(
	operator string,
	negate bool,
	criteria []db.RiskMatchCriterion,
	asset db.RiskIntelAsset,
) riskRuleResult {
	results := make([]riskRuleResult, 0, len(criteria))
	for _, criterion := range criteria {
		result := evaluateRuleCriterion(criterion, asset)
		results = append(results, result)
	}
	return combineRuleResults(operator, negate, results)
}

func combineRuleResults(operator string, negate bool, results []riskRuleResult) riskRuleResult {
	combined := riskRuleResult{reasons: map[string]bool{}}
	if len(results) == 0 {
		if negate {
			combined.matched = true
		}
		return combined
	}
	if strings.EqualFold(operator, "AND") {
		combined.matched = true
		for _, result := range results {
			combined.matched = combined.matched && result.matched
			combined.matchedVulnerable = combined.matchedVulnerable || result.matchedVulnerable
			for reason := range result.reasons {
				combined.reasons[reason] = true
			}
		}
		if !combined.matched {
			combined.matchedVulnerable = false
			combined.reasons = map[string]bool{}
		}
	} else {
		for _, result := range results {
			if !result.matched {
				continue
			}
			combined.matched = true
			combined.matchedVulnerable = combined.matchedVulnerable || result.matchedVulnerable
			for reason := range result.reasons {
				combined.reasons[reason] = true
			}
		}
	}
	if negate {
		combined.matched = !combined.matched
		combined.matchedVulnerable = false
		combined.reasons = map[string]bool{}
	}
	return combined
}

func evaluateRuleCriterion(criterion db.RiskMatchCriterion, asset db.RiskIntelAsset) riskRuleResult {
	vendor, product := cpeVendorProduct(criterion.CPE)
	if product == "" {
		return riskRuleResult{}
	}
	assetVersion, explicitCPE, matched := riskCriterionAssetEvidence(criterion, vendor, product, asset)
	if !matched || !riskCriterionVersionMatches(assetVersion, criterion) {
		return riskRuleResult{}
	}
	reason := riskMatchReason(criterion, explicitCPE)
	return riskRuleResult{
		matched:           true,
		matchedVulnerable: criterion.Vulnerable,
		reasons:           map[string]bool{reason: true},
	}
}

func riskCriterionAssetEvidence(
	criterion db.RiskMatchCriterion,
	vendor, product string,
	asset db.RiskIntelAsset,
) (string, bool, bool) {
	hasCPE := false
	for _, assetCPE := range asset.CPEs {
		assetVendor, assetProduct := cpeVendorProduct(assetCPE)
		if assetProduct == "" {
			continue
		}
		hasCPE = true
		if vendor != "" && assetVendor != vendor {
			continue
		}
		if assetProduct != product {
			continue
		}
		version := cpeVersion(assetCPE)
		if version == "" {
			version = normVersion(asset.Version)
		}
		return version, true, true
	}
	if hasCPE {
		return "", false, false
	}
	if !riskAssetHasProduct(asset, product) {
		return "", false, false
	}
	return normVersion(asset.Version), false, true
}

func riskAssetHasProduct(asset db.RiskIntelAsset, product string) bool {
	parts := strings.Split(product, "-")
	if len(parts) == 0 {
		return false
	}
	fields := append([]string{asset.Product, asset.AppName, asset.WebServer, asset.ServiceName}, asset.Tech...)
	for _, field := range fields {
		tokens := riskTokens(field)
		if len(tokens) < len(parts) {
			continue
		}
		for start := 0; start <= len(tokens)-len(parts); start++ {
			matched := true
			for offset := range parts {
				if tokens[start+offset] != parts[offset] {
					matched = false
					break
				}
			}
			if matched {
				return true
			}
		}
	}
	return false
}

func riskCriterionVersionMatches(assetVersion string, criterion db.RiskMatchCriterion) bool {
	assetVersion = normVersion(assetVersion)
	exact := cpeVersion(criterion.CPE)
	hasRange := criterion.VersionStartIncl != "" || criterion.VersionStartExcl != "" ||
		criterion.VersionEndIncl != "" || criterion.VersionEndExcl != ""
	if exact == "" && !hasRange {
		return true
	}
	if assetVersion == "" {
		return false
	}
	if exact != "" && compareRiskVersions(assetVersion, exact) != 0 {
		return false
	}
	if criterion.VersionStartIncl != "" && compareRiskVersions(assetVersion, criterion.VersionStartIncl) < 0 {
		return false
	}
	if criterion.VersionStartExcl != "" && compareRiskVersions(assetVersion, criterion.VersionStartExcl) <= 0 {
		return false
	}
	if criterion.VersionEndIncl != "" && compareRiskVersions(assetVersion, criterion.VersionEndIncl) > 0 {
		return false
	}
	if criterion.VersionEndExcl != "" && compareRiskVersions(assetVersion, criterion.VersionEndExcl) >= 0 {
		return false
	}
	return true
}

func riskMatchReason(criterion db.RiskMatchCriterion, explicitCPE bool) string {
	prefix := "product_"
	if explicitCPE {
		prefix = "cpe_"
	}
	hasRange := criterion.VersionStartIncl != "" || criterion.VersionStartExcl != "" ||
		criterion.VersionEndIncl != "" || criterion.VersionEndExcl != ""
	switch {
	case hasRange:
		return prefix + "version_range"
	case cpeVersion(criterion.CPE) != "":
		return prefix + "exact_version"
	default:
		return prefix + "all_versions"
	}
}

func sortRiskMatches(matches []db.RiskIntelMatch) {
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].AssetID == matches[j].AssetID {
			return matches[i].AssetRefID < matches[j].AssetRefID
		}
		return matches[i].AssetID < matches[j].AssetID
	})
}

type riskVersionPart struct {
	numeric bool
	value   string
}

func riskVersionParts(value string) []riskVersionPart {
	value = normVersion(value)
	var parts []riskVersionPart
	var current strings.Builder
	currentNumeric := false
	flush := func() {
		if current.Len() == 0 {
			return
		}
		part := current.String()
		if currentNumeric {
			part = strings.TrimLeft(part, "0")
			if part == "" {
				part = "0"
			}
		}
		parts = append(parts, riskVersionPart{numeric: currentNumeric, value: part})
		current.Reset()
	}
	for _, r := range strings.ToLower(value) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		numeric := unicode.IsDigit(r)
		if current.Len() > 0 && numeric != currentNumeric {
			flush()
		}
		currentNumeric = numeric
		current.WriteRune(r)
	}
	flush()
	return parts
}

func compareRiskVersions(left, right string) int {
	leftParts := riskVersionParts(left)
	rightParts := riskVersionParts(right)
	length := len(leftParts)
	if len(rightParts) > length {
		length = len(rightParts)
	}
	for index := 0; index < length; index++ {
		leftMissing := index >= len(leftParts)
		rightMissing := index >= len(rightParts)
		if leftMissing || rightMissing {
			var present riskVersionPart
			if !leftMissing {
				present = leftParts[index]
			} else {
				present = rightParts[index]
			}
			if present.numeric {
				if present.value == "0" {
					continue
				}
				if leftMissing {
					return -1
				}
				return 1
			}
			// A release tag sorts after a pre-release suffix.
			if leftMissing {
				return 1
			}
			return -1
		}
		leftPart, rightPart := leftParts[index], rightParts[index]
		if leftPart.numeric && rightPart.numeric {
			if len(leftPart.value) < len(rightPart.value) {
				return -1
			}
			if len(leftPart.value) > len(rightPart.value) {
				return 1
			}
			if leftPart.value < rightPart.value {
				return -1
			}
			if leftPart.value > rightPart.value {
				return 1
			}
			continue
		}
		if leftPart.numeric != rightPart.numeric {
			if leftPart.numeric {
				return 1
			}
			return -1
		}
		if leftPart.value < rightPart.value {
			return -1
		}
		if leftPart.value > rightPart.value {
			return 1
		}
	}
	return 0
}
