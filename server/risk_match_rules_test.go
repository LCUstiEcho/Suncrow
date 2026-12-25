package server

import (
	"reflect"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestParseNVDFeedPreservesMatchRangesAndOperators(t *testing.T) {
	body := []byte(`{"totalResults":1,"vulnerabilities":[{"cve":{
		"id":"CVE-2026-1000",
		"published":"2026-01-02T03:04:05.000",
		"descriptions":[{"lang":"en","value":"Example bug"}],
		"configurations":[{
			"operator":"AND","negate":true,
			"nodes":[
				{"operator":"AND","cpeMatch":[{
					"matchCriteriaId":"00000000-0000-0000-0000-000000000001",
					"criteria":"cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*",
					"vulnerable":true,
					"versionStartIncluding":"1.0",
					"versionEndExcluding":"2.0"
				}]},
				{"operator":"OR","cpeMatch":[{
					"matchCriteriaId":"00000000-0000-0000-0000-000000000002",
					"criteria":"cpe:2.3:o:acme:os:*:*:*:*:*:*:*:*",
					"vulnerable":false,
					"versionStartExcluding":"3.0",
					"versionEndIncluding":"4.0"
				}]}
			]
		}]
	}}]}`)
	entries, _, err := parseNVDFeed(body)
	if err != nil {
		t.Fatalf("parseNVDFeed: %v", err)
	}
	if len(entries) != 1 || len(entries[0].MatchRules.Configurations) != 1 {
		t.Fatalf("rules = %#v", entries)
	}
	configuration := entries[0].MatchRules.Configurations[0]
	if configuration.Operator != "AND" || !configuration.Negate || len(configuration.Nodes) != 2 {
		t.Fatalf("configuration = %#v", configuration)
	}
	criterion := configuration.Nodes[0].Criteria[0]
	if criterion.VersionStartIncl != "1.0" || criterion.VersionEndExcl != "2.0" {
		t.Fatalf("criterion ranges = %#v", criterion)
	}
	environment := configuration.Nodes[1].Criteria[0]
	if environment.Vulnerable || environment.VersionStartExcl != "3.0" || environment.VersionEndIncl != "4.0" {
		t.Fatalf("environment criterion = %#v", environment)
	}
}

func TestRiskMatchRulesUseNumericVersionBounds(t *testing.T) {
	idx := newRiskMatchIndex([]db.RiskIntelAsset{{
		ID: 1, RefID: 11, CompanyID: 101,
		CPEs: []string{"cpe:2.3:a:acme:widget:2.4.5:*:*:*:*:*:*:*"},
	}})
	rules := db.RiskMatchRuleSet{
		SchemaVersion: 1,
		Configurations: []db.RiskMatchConfiguration{{
			Operator: "OR",
			Nodes: []db.RiskMatchNode{{
				Operator: "OR",
				Criteria: []db.RiskMatchCriterion{{
					Vulnerable:       true,
					CPE:              "cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*",
					VersionStartIncl: "2.4.5",
					VersionEndExcl:   "2.4.50",
				}},
			}},
		}},
	}
	matches := idx.match("", "", nil, rules)
	if got := matchedAssetIDs(matches); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("range matches = %v, want [1]", got)
	}
	if want := []string{"cpe_version_range"}; len(matches) != 1 || !reflect.DeepEqual(matches[0].Reasons, want) {
		t.Fatalf("reasons = %#v, want %v", matches, want)
	}

	idx = newRiskMatchIndex([]db.RiskIntelAsset{{
		ID: 1, RefID: 11,
		CPEs: []string{"cpe:2.3:a:acme:widget:2.4.50:*:*:*:*:*:*:*"},
	}})
	if matches := idx.match("", "", nil, rules); len(matches) != 0 {
		t.Fatalf("exclusive upper bound matched: %#v", matches)
	}
}

func TestRiskMatchRulesRequireVersionForBoundedCriteria(t *testing.T) {
	idx := newRiskMatchIndex([]db.RiskIntelAsset{{
		ID: 1, RefID: 11, Product: "Acme Widget",
	}})
	rules := db.RiskMatchRuleSet{
		SchemaVersion: 1,
		Configurations: []db.RiskMatchConfiguration{{
			Operator: "OR",
			Nodes: []db.RiskMatchNode{{
				Operator: "OR",
				Criteria: []db.RiskMatchCriterion{{
					Vulnerable:     true,
					CPE:            "cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*",
					VersionEndExcl: "2.0",
				}},
			}},
		}},
	}
	if matches := idx.match("", "", nil, rules); len(matches) != 0 {
		t.Fatalf("missing version matched a bounded rule: %#v", matches)
	}
	rules.Configurations[0].Nodes[0].Criteria[0] = db.RiskMatchCriterion{
		Vulnerable: true,
		CPE:        "cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*",
	}
	matches := idx.match("", "", nil, rules)
	if got := matchedAssetIDs(matches); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("all-versions rule matches = %v, want [1]", got)
	}
	if len(matches) != 1 || !reflect.DeepEqual(matches[0].Reasons, []string{"product_all_versions"}) {
		t.Fatalf("all-versions reasons = %#v", matches)
	}
}

func TestRiskMatchRulesHonorAndOrAndNegation(t *testing.T) {
	rules := db.RiskMatchRuleSet{
		SchemaVersion: 1,
		Configurations: []db.RiskMatchConfiguration{{
			Operator: "OR",
			Nodes: []db.RiskMatchNode{{
				Operator: "AND",
				Criteria: []db.RiskMatchCriterion{
					{Vulnerable: true, CPE: "cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*"},
					{Vulnerable: false, CPE: "cpe:2.3:o:acme:os:*:*:*:*:*:*:*:*"},
				},
			}},
		}},
	}
	onlyVulnerable := newRiskMatchIndex([]db.RiskIntelAsset{{
		ID: 1, RefID: 11,
		CPEs: []string{"cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*"},
	}})
	if matches := onlyVulnerable.match("", "", nil, rules); len(matches) != 0 {
		t.Fatalf("AND matched without its environment criterion: %#v", matches)
	}
	both := newRiskMatchIndex([]db.RiskIntelAsset{{
		ID: 1, RefID: 11,
		CPEs: []string{
			"cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*",
			"cpe:2.3:o:acme:os:*:*:*:*:*:*:*:*",
		},
	}})
	if matches := both.match("", "", nil, rules); len(matches) != 1 {
		t.Fatalf("complete AND matched %d assets, want 1", len(matches))
	}

	rules.Configurations[0].Operator = "AND"
	rules.Configurations[0].Nodes = []db.RiskMatchNode{
		{
			Operator: "OR",
			Negate:   true,
			Criteria: []db.RiskMatchCriterion{{
				Vulnerable: true, CPE: "cpe:2.3:o:acme:os:*:*:*:*:*:*:*:*",
			}},
		},
		{
			Operator: "OR",
			Criteria: []db.RiskMatchCriterion{{
				Vulnerable: true, CPE: "cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*",
			}},
		},
	}
	withoutOS := newRiskMatchIndex([]db.RiskIntelAsset{{
		ID: 1, RefID: 11,
		CPEs: []string{"cpe:2.3:a:acme:widget:*:*:*:*:*:*:*:*"},
	}})
	if matches := withoutOS.match("", "", nil, rules); len(matches) != 1 {
		t.Fatalf("negated environment condition matched %d assets, want 1", len(matches))
	}
	if matches := both.match("", "", nil, rules); len(matches) != 0 {
		t.Fatalf("asset with excluded OS still matched: %#v", matches)
	}
}

func TestCompareRiskVersionsDoesNotUseStringPrefixes(t *testing.T) {
	if compareRiskVersions("2.4.5", "2.4.50") >= 0 {
		t.Fatal("2.4.5 must sort before 2.4.50")
	}
	if compareRiskVersions("1.0.0", "1.0") != 0 {
		t.Fatal("equivalent trailing zero segments should compare equal")
	}
	if compareRiskVersions("1.0.0-rc1", "1.0.0") >= 0 {
		t.Fatal("a prerelease should sort before its release")
	}
}
