package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

// fingerprintPackageResult reports one operator-visible bulk import. Rules are
// named package@version/original-name so a version can coexist with the
// previous one and the provenance stays readable without a schema change.
type fingerprintPackageResult struct {
	Name    string                  `json:"name"`
	Version string                  `json:"version"`
	Kind    string                  `json:"kind"`
	Source  string                  `json:"source,omitempty"`
	License string                  `json:"license,omitempty"`
	Created int                     `json:"created"`
	Skipped int                     `json:"skipped"`
	Failed  int                     `json:"failed"`
	Items   []db.WebFingerprintRule `json:"items,omitempty"`
	Errors  []string                `json:"errors,omitempty"`
}

type fingerprintPackagePlan struct {
	Name    string
	Version string
	Source  string
	License string
	URL     string
	Rules   []db.WebFingerprintRule
	Failed  int
	Errors  []string
}

func (p *fingerprintPackagePlan) addError(msg string) {
	if len(p.Errors) < 20 {
		p.Errors = append(p.Errors, msg)
	}
}

// importWebFingerprintPackage validates a JSON or zip package and inserts every
// valid rule. Import is idempotent on the normalized rule content: re-importing
// the same package version skips rows that already exist.
func importWebFingerprintPackage(pg *db.DB, packageName, packageVersion, license, sourceURL, filename string, body []byte) (*fingerprintPackageResult, error) {
	plan, err := planFingerprintPackage(packageName, packageVersion, license, sourceURL, filename, body)
	if err != nil {
		return nil, err
	}
	result := &fingerprintPackageResult{
		Name: plan.Name, Version: plan.Version, Kind: "web_fingerprint",
		Source: plan.Source, License: plan.License,
		Failed: plan.Failed, Errors: plan.Errors,
	}
	existing, err := pg.ListWebFingerprintRules()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(existing)+len(plan.Rules))
	for _, rule := range existing {
		seen[fingerprintRuleKey(rule)] = true
	}
	for _, rule := range plan.Rules {
		if strings.TrimSpace(rule.Source) == "" {
			rule.Source = plan.Source
		}
		if strings.TrimSpace(rule.License) == "" {
			rule.License = plan.License
		}
		if strings.TrimSpace(rule.SourceURL) == "" {
			rule.SourceURL = plan.URL
		}
		key := fingerprintRuleKey(rule)
		if seen[key] {
			result.Skipped++
			continue
		}
		created, err := pg.CreateWebFingerprintRule(rule)
		if errors.Is(err, db.ErrWebFingerprintInvalid) {
			result.Failed++
			result.addError(rule.Name + ": " + err.Error())
			continue
		}
		if err != nil {
			result.Failed++
			result.addError(rule.Name + ": " + err.Error())
			continue
		}
		seen[key] = true
		result.Created++
		if len(result.Items) < 50 {
			result.Items = append(result.Items, *created)
		}
	}
	if result.Created == 0 && result.Skipped == 0 && result.Failed == 0 {
		return nil, fmt.Errorf("%w: package contains no fingerprint rules", db.ErrWebFingerprintInvalid)
	}
	return result, nil
}

func (r *fingerprintPackageResult) addError(msg string) {
	if len(r.Errors) < 20 {
		r.Errors = append(r.Errors, msg)
	}
}

func planFingerprintPackage(packageName, packageVersion, license, sourceURL, filename string, body []byte) (*fingerprintPackagePlan, error) {
	name := scanPackageToken(packageName)
	if name == "" {
		name = scanPackageToken(strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename)))
	}
	if name == "" {
		name = "fingerprint-package"
	}
	version := scanPackageToken(packageVersion)
	if version == "" {
		version = "1"
	}
	prefix := name + "@" + version
	plan := &fingerprintPackagePlan{
		Name: name, Version: version,
		Source: name, License: strings.TrimSpace(license), URL: strings.TrimSpace(sourceURL),
	}
	if strings.EqualFold(filepath.Ext(filename), ".zip") {
		if err := addFingerprintZip(plan, prefix, body); err != nil {
			return nil, err
		}
	} else {
		rules, metadata, err := parseFingerprintRules(body)
		if err != nil {
			plan.Failed++
			plan.addError(filename + ": " + err.Error())
		} else {
			plan.applyMetadata(metadata)
			plan.Rules = appendFingerprintRules(plan.Rules, prefix, rules)
		}
	}
	return plan, nil
}

func addFingerprintZip(plan *fingerprintPackagePlan, prefix string, body []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return fmt.Errorf("%w: invalid zip archive: %v", db.ErrWebFingerprintInvalid, err)
	}
	if len(zr.File) > scanContentPackageEntries {
		return fmt.Errorf("%w: package has more than %d entries", db.ErrWebFingerprintInvalid, scanContentPackageEntries)
	}
	var unpacked int64
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		entryPath := path.Clean(strings.ReplaceAll(entry.Name, "\\", "/"))
		base := path.Base(entryPath)
		if entryPath == "." || strings.HasPrefix(entryPath, "../") || path.IsAbs(entryPath) ||
			strings.HasPrefix(entryPath, "__MACOSX/") || strings.HasPrefix(base, ".") {
			continue
		}
		if !strings.EqualFold(path.Ext(base), ".json") {
			continue
		}
		if entry.UncompressedSize64 > uint64(scan.MaxScanContentBytes) {
			plan.Failed++
			plan.addError(fmt.Sprintf("%s: exceeds %d bytes", entryPath, scan.MaxScanContentBytes))
			continue
		}
		unpacked += int64(entry.UncompressedSize64)
		if unpacked > scanContentPackageUnpacked {
			return fmt.Errorf("%w: package expands beyond %d bytes", db.ErrWebFingerprintInvalid, scanContentPackageUnpacked)
		}
		rc, err := entry.Open()
		if err != nil {
			plan.Failed++
			plan.addError(entryPath + ": " + err.Error())
			continue
		}
		content, readErr := io.ReadAll(io.LimitReader(rc, int64(scan.MaxScanContentBytes)+1))
		_ = rc.Close()
		if readErr != nil {
			plan.Failed++
			plan.addError(entryPath + ": " + readErr.Error())
			continue
		}
		if len(content) > scan.MaxScanContentBytes {
			plan.Failed++
			plan.addError(fmt.Sprintf("%s: exceeds %d bytes", entryPath, scan.MaxScanContentBytes))
			continue
		}
		rules, metadata, err := parseFingerprintRules(content)
		if err != nil {
			plan.Failed++
			plan.addError(entryPath + ": " + err.Error())
			continue
		}
		plan.applyMetadata(metadata)
		plan.Rules = appendFingerprintRules(plan.Rules, prefix, rules)
	}
	return nil
}

type fingerprintPackageMetadata struct {
	Source  string `json:"source"`
	License string `json:"license"`
	URL     string `json:"source_url"`
	Package string `json:"package"`
	Version string `json:"version"`
}

func (p *fingerprintPackagePlan) applyMetadata(m fingerprintPackageMetadata) {
	if v := strings.TrimSpace(m.Source); v != "" && p.Source == p.Name {
		p.Source = v
	}
	if v := strings.TrimSpace(m.License); v != "" && p.License == "" {
		p.License = v
	}
	if v := strings.TrimSpace(m.URL); v != "" && p.URL == "" {
		p.URL = v
	}
}

func appendFingerprintRules(out []db.WebFingerprintRule, prefix string, rules []db.WebFingerprintRule) []db.WebFingerprintRule {
	for _, rule := range rules {
		rule.Name = fingerprintPackageRuleName(prefix, rule.Name)
		rule.Package = strings.SplitN(prefix, "@", 2)[0]
		rule.Version = strings.SplitN(prefix, "@", 2)[1]
		out = append(out, rule)
	}
	return out
}

func parseFingerprintRules(body []byte) ([]db.WebFingerprintRule, fingerprintPackageMetadata, error) {
	var metadata fingerprintPackageMetadata
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, metadata, errors.New("file is empty")
	}
	if trimmed[0] == '[' {
		var rules []db.WebFingerprintRule
		if err := json.Unmarshal(trimmed, &rules); err != nil {
			return nil, metadata, fmt.Errorf("invalid fingerprint JSON: %v", err)
		}
		return rules, metadata, nil
	}
	var wrapper struct {
		Rules   []db.WebFingerprintRule `json:"rules"`
		Source  string                  `json:"source"`
		License string                  `json:"license"`
		URL     string                  `json:"source_url"`
		Package string                  `json:"package"`
		Version string                  `json:"version"`
	}
	if err := json.Unmarshal(trimmed, &wrapper); err == nil && wrapper.Rules != nil {
		metadata = fingerprintPackageMetadata{
			Source: wrapper.Source, License: wrapper.License, URL: wrapper.URL,
			Package: wrapper.Package, Version: wrapper.Version,
		}
		return wrapper.Rules, metadata, nil
	}
	var rule db.WebFingerprintRule
	if err := json.Unmarshal(trimmed, &rule); err != nil {
		return nil, metadata, fmt.Errorf("invalid fingerprint JSON: %v", err)
	}
	return []db.WebFingerprintRule{rule}, metadata, nil
}

func fingerprintPackageRuleName(prefix, name string) string {
	full := prefix + "/" + strings.TrimSpace(name)
	return truncateUTF8(full, 120)
}

// truncateUTF8 cuts at a rune boundary so a Chinese rule name never becomes an
// invalid UTF-8 string that PostgreSQL rejects.
func truncateUTF8(v string, max int) string {
	if len(v) <= max {
		return v
	}
	out := v[:max]
	for len(out) > 0 && !utf8.ValidString(out) {
		out = out[:len(out)-1]
	}
	return out
}

func fingerprintRuleKey(rule db.WebFingerprintRule) string {
	matchType := strings.ToLower(strings.TrimSpace(rule.MatchType))
	if matchType == "" {
		matchType = "contains"
	}
	return strings.Join([]string{
		strings.ToLower(strings.TrimSpace(rule.Name)),
		strings.ToLower(strings.TrimSpace(rule.Field)),
		matchType,
		strings.TrimSpace(rule.Pattern),
		strings.ToLower(strings.TrimSpace(rule.Technology)),
	}, "\x00")
}
