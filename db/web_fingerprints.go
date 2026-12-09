package db

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

// WebFingerprintRule is one operator-managed technology detection rule.
// Matching is evaluated against fields already present in the scan observation
// (title, web server, technology list, URL, favicon hash) so no extra network
// request is needed.
type WebFingerprintRule struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Field      string    `json:"field"`
	MatchType  string    `json:"match_type"`
	Pattern    string    `json:"pattern"`
	Technology string    `json:"technology"`
	Enabled    bool      `json:"enabled"`
	Priority   int       `json:"priority"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

var (
	ErrWebFingerprintInvalid = errors.New("invalid web fingerprint rule")
	ErrWebFingerprintMissing = errors.New("web fingerprint rule not found")
)

var webFingerprintFields = map[string]bool{
	"title": true, "webserver": true, "technology": true, "url": true, "favicon": true,
}

var webFingerprintMatchTypes = map[string]bool{
	"contains": true, "equals": true, "prefix": true, "regex": true,
}

func normalizeWebFingerprintRule(r WebFingerprintRule) (WebFingerprintRule, error) {
	r.Name = strings.TrimSpace(r.Name)
	r.Field = strings.ToLower(strings.TrimSpace(r.Field))
	r.MatchType = strings.ToLower(strings.TrimSpace(r.MatchType))
	r.Pattern = strings.TrimSpace(r.Pattern)
	r.Technology = strings.TrimSpace(r.Technology)
	if r.MatchType == "" {
		r.MatchType = "contains"
	}
	if r.Priority == 0 {
		r.Priority = 100
	}
	if r.Name == "" || len(r.Name) > 120 {
		return r, fmt.Errorf("%w: name is required and must be at most 120 bytes", ErrWebFingerprintInvalid)
	}
	if !webFingerprintFields[r.Field] {
		return r, fmt.Errorf("%w: field must be title/webserver/technology/url/favicon", ErrWebFingerprintInvalid)
	}
	if !webFingerprintMatchTypes[r.MatchType] {
		return r, fmt.Errorf("%w: match_type must be contains/equals/prefix/regex", ErrWebFingerprintInvalid)
	}
	if r.Pattern == "" || len(r.Pattern) > 512 {
		return r, fmt.Errorf("%w: pattern is required and must be at most 512 bytes", ErrWebFingerprintInvalid)
	}
	if r.Technology == "" || len(r.Technology) > 128 {
		return r, fmt.Errorf("%w: technology is required and must be at most 128 bytes", ErrWebFingerprintInvalid)
	}
	if r.MatchType == "regex" {
		if _, err := regexp.Compile("(?i)" + r.Pattern); err != nil {
			return r, fmt.Errorf("%w: invalid regex: %v", ErrWebFingerprintInvalid, err)
		}
	}
	return r, nil
}

func (d *DB) ListWebFingerprintRules() ([]WebFingerprintRule, error) {
	rows, err := d.Query(`
SELECT id, name, field, match_type, pattern, technology, enabled, priority, created_at, updated_at
FROM web_fingerprint_rules ORDER BY priority DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebFingerprintRule{}
	for rows.Next() {
		var r WebFingerprintRule
		if err := rows.Scan(&r.ID, &r.Name, &r.Field, &r.MatchType, &r.Pattern,
			&r.Technology, &r.Enabled, &r.Priority, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) CreateWebFingerprintRule(r WebFingerprintRule) (*WebFingerprintRule, error) {
	r, err := normalizeWebFingerprintRule(r)
	if err != nil {
		return nil, err
	}
	var out WebFingerprintRule
	err = d.QueryRow(`
INSERT INTO web_fingerprint_rules(name, field, match_type, pattern, technology, enabled, priority)
VALUES ($1,$2,$3,$4,$5,$6,$7)
RETURNING id, name, field, match_type, pattern, technology, enabled, priority, created_at, updated_at`,
		r.Name, r.Field, r.MatchType, r.Pattern, r.Technology, r.Enabled, r.Priority).
		Scan(&out.ID, &out.Name, &out.Field, &out.MatchType, &out.Pattern,
			&out.Technology, &out.Enabled, &out.Priority, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (d *DB) UpdateWebFingerprintRule(id int64, r WebFingerprintRule) (*WebFingerprintRule, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: id must be positive", ErrWebFingerprintInvalid)
	}
	r, err := normalizeWebFingerprintRule(r)
	if err != nil {
		return nil, err
	}
	var out WebFingerprintRule
	err = d.QueryRow(`
UPDATE web_fingerprint_rules
SET name=$2, field=$3, match_type=$4, pattern=$5, technology=$6, enabled=$7, priority=$8, updated_at=now()
WHERE id=$1
RETURNING id, name, field, match_type, pattern, technology, enabled, priority, created_at, updated_at`,
		id, r.Name, r.Field, r.MatchType, r.Pattern, r.Technology, r.Enabled, r.Priority).
		Scan(&out.ID, &out.Name, &out.Field, &out.MatchType, &out.Pattern,
			&out.Technology, &out.Enabled, &out.Priority, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrWebFingerprintMissing
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (d *DB) DeleteWebFingerprintRule(id int64) (bool, error) {
	res, err := d.Exec(`DELETE FROM web_fingerprint_rules WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// matchWebFingerprintRules returns technologies inferred by enabled rules. The
// function is pure; the AssetStore loads rules once per result batch.
func matchWebFingerprintRules(rules []WebFingerprintRule, a *ingest.Asset) []string {
	if a == nil || len(rules) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, tech := range a.Technologies {
		seen[strings.ToLower(strings.TrimSpace(tech))] = true
	}
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if !fingerprintRuleMatches(rule, a) {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(rule.Technology))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, rule.Technology)
	}
	return out
}

func fingerprintRuleMatches(rule WebFingerprintRule, a *ingest.Asset) bool {
	var values []string
	switch rule.Field {
	case "title":
		values = []string{a.PageTitle}
	case "webserver":
		values = []string{a.WebServer}
	case "technology":
		values = a.Technologies
	case "url":
		values = []string{a.URL}
	case "favicon":
		values = []string{a.FaviconMMH3}
	}
	pattern := strings.ToLower(rule.Pattern)
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		switch rule.MatchType {
		case "equals":
			if value == pattern {
				return true
			}
		case "prefix":
			if strings.HasPrefix(value, pattern) {
				return true
			}
		case "regex":
			re, err := regexp.Compile("(?i)" + rule.Pattern)
			if err == nil && re.MatchString(value) {
				return true
			}
		default:
			if strings.Contains(value, pattern) {
				return true
			}
		}
	}
	return false
}

// loadWebFingerprintRules caches the rule set for one AssetStore instance.
// AssetStore instances are scoped to one result batch, so a config change is
// picked up by the next result without cross-batch staleness.
func (s *AssetStore) loadWebFingerprintRules() []WebFingerprintRule {
	if s.fpRulesLoaded {
		return s.fpRules
	}
	s.fpRulesLoaded = true
	if s.db == nil {
		return nil
	}
	rules, err := s.db.ListWebFingerprintRules()
	if err != nil {
		return nil
	}
	s.fpRules = rules
	return rules
}
