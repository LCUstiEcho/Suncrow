package db

// RiskMatchRuleSet is the normalized NVD applicability expression stored with
// one CVE. Configurations are alternatives (OR); operators and negation inside
// a configuration preserve the source expression.
type RiskMatchRuleSet struct {
	SchemaVersion  int                      `json:"schema_version"`
	Configurations []RiskMatchConfiguration `json:"configurations"`
}

type RiskMatchConfiguration struct {
	Operator string          `json:"operator"`
	Negate   bool            `json:"negate,omitempty"`
	Nodes    []RiskMatchNode `json:"nodes"`
}

type RiskMatchNode struct {
	Operator string               `json:"operator"`
	Negate   bool                 `json:"negate,omitempty"`
	Criteria []RiskMatchCriterion `json:"criteria"`
}

type RiskMatchCriterion struct {
	MatchCriteriaID  string `json:"match_criteria_id,omitempty"`
	Vulnerable       bool   `json:"vulnerable"`
	CPE              string `json:"cpe"`
	VersionStartIncl string `json:"version_start_including,omitempty"`
	VersionStartExcl string `json:"version_start_excluding,omitempty"`
	VersionEndIncl   string `json:"version_end_including,omitempty"`
	VersionEndExcl   string `json:"version_end_excluding,omitempty"`
}

func (r RiskMatchRuleSet) Empty() bool {
	return len(r.Configurations) == 0
}
