package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/LCUstiEcho/suncrow/scan"
)

// ErrScanProfileNotFound is returned when a profile id does not exist.
var ErrScanProfileNotFound = errors.New("scan profile not found")

// CreateScanProfileReq creates a new versioned profile. Definition must be a
// structured scan.ProfileDefinition, never a shell command.
type CreateScanProfileReq struct {
	Name        string
	Description string
	Definition  json.RawMessage
	Enabled     bool
}

// ListScanProfiles returns enabled and disabled profiles newest first.
func (s *ScanStore) ListScanProfiles() ([]scan.Profile, error) {
	rows, err := s.db.Query(`
SELECT id, name, version, description, definition, enabled, created_at, updated_at
FROM scan_profiles
ORDER BY name, version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.Profile{}
	for rows.Next() {
		var (
			p   scan.Profile
			raw []byte
		)
		if err := rows.Scan(&p.ID, &p.Name, &p.Version, &p.Description, &raw, &p.Enabled, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.Definition = rawJSONOrObject(raw)
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetScanProfile returns one profile or ErrScanProfileNotFound.
func (s *ScanStore) GetScanProfile(id int64) (*scan.Profile, error) {
	var (
		p   scan.Profile
		raw []byte
	)
	err := s.db.QueryRow(`
SELECT id, name, version, description, definition, enabled, created_at, updated_at
FROM scan_profiles WHERE id=$1`, id).
		Scan(&p.ID, &p.Name, &p.Version, &p.Description, &raw, &p.Enabled, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanProfileNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Definition = rawJSONOrObject(raw)
	return &p, nil
}

// CreateScanProfile inserts the next version of a named profile. Updating a
// template therefore never mutates the definition a running job snapshotted.
func (s *ScanStore) CreateScanProfile(req CreateScanProfileReq) (*scan.Profile, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("profile name is required")
	}
	def, err := scan.ParseProfileDefinition(req.Definition)
	if err != nil {
		return nil, err
	}
	if err := s.ValidateProfileContentRefs(def); err != nil {
		return nil, err
	}
	normalizeContentRefs(&def)
	raw, err := json.Marshal(def)
	if err != nil {
		return nil, err
	}
	var version int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version),0)+1 FROM scan_profiles WHERE name=$1`, name).Scan(&version); err != nil {
		return nil, err
	}
	var p scan.Profile
	err = s.db.QueryRow(`
INSERT INTO scan_profiles(name, version, description, definition, enabled)
VALUES ($1,$2,$3,$4::jsonb,$5)
RETURNING id, name, version, description, definition, enabled, created_at, updated_at`,
		name, version, strings.TrimSpace(req.Description), raw, req.Enabled).
		Scan(&p.ID, &p.Name, &p.Version, &p.Description, &raw, &p.Enabled, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	p.Definition = rawJSONOrObject(raw)
	return &p, nil
}

// normalizeContentRefs stores content references as numbers. ContentRefs
// accepts numeric strings for hand-edited JSON, but the delete guard compares
// JSONB values, so the stored form must be canonical.
func normalizeContentRefs(def *scan.ProfileDefinition) {
	for i := range def.Stages {
		params := def.Stages[i].Params
		if params == nil {
			continue
		}
		wordlist, templates, err := scan.ContentRefs(params)
		if err != nil {
			continue
		}
		if _, ok := params[scan.ParamWordlistContentID]; ok {
			if wordlist > 0 {
				params[scan.ParamWordlistContentID] = wordlist
			} else {
				delete(params, scan.ParamWordlistContentID)
			}
		}
		if _, ok := params[scan.ParamTemplateContentIDs]; ok {
			if len(templates) > 0 {
				params[scan.ParamTemplateContentIDs] = templates
			} else {
				delete(params, scan.ParamTemplateContentIDs)
			}
		}
	}
}

// EnsureBuiltinProfiles seeds the built-in workflow library. Existing rows are
// left untouched so an operator can edit or disable a profile without the next
// boot overwriting it; a new built-in name is added once and then versioned
// through the normal create-version flow.
func (s *ScanStore) EnsureBuiltinProfiles() error {
	severity := map[string]any{"severity": []string{"low", "medium", "high", "critical"}}
	builtins := []struct {
		name        string
		description string
		definition  scan.ProfileDefinition
	}{
		{
			name:        "risk-poc-verify",
			description: "Controlled single-CVE POC validation for one authorized external asset",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{
						ID: "poc", Stage: "vulnerability", Engine: "nuclei", Input: "http_url", BatchSize: 1,
						Params: map[string]any{
							"rate":     5,
							"threads":  5,
							"timeout":  10,
							"retry":    1,
							"severity": []string{"low", "medium", "high", "critical"},
						},
					},
				},
			},
		},
		{
			name:        "web-baseline",
			description: "Discovery -> HTTP probe -> vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "web-deep",
			description: "Discovery -> HTTP probe -> crawl -> vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{ID: "crawl", Stage: "crawl", Engine: "katana", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 50},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"crawl"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "web-dir",
			description: "Discovery -> HTTP probe -> ffuf directory discovery (auto-calibrated, one level of recursion)",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{ID: "directories", Stage: "directories", Engine: "ffuf", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 1,
						Params: map[string]any{"auto_calibrate": true, "recursion": true, "recursion_depth": 1}},
				},
			},
		},
		{
			name:        "web-dir-balanced",
			description: "Discovery -> HTTP probe -> ffuf directory discovery with the pinned 20k balanced wordlist",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{ID: "directories", Stage: "directories", Engine: "ffuf", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 1,
						Params: map[string]any{
							"auto_calibrate": true, "recursion": true, "recursion_depth": 1,
							scan.ParamWordlistProfile: scan.WordlistProfileBalanced,
						}},
				},
			},
		},
		{
			name:        "web-spa",
			description: "Discovery -> HTTP probe -> headless JS crawl (XHR + forms) -> vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{ID: "crawl", Stage: "crawl", Engine: "katana", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 10,
						Params: map[string]any{
							"headless": true, "js_crawl": true, "xhr_extraction": true,
							"form_extraction": true, "depth": 4, "known_files": "all",
						}},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"crawl"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "web-api",
			description: "Discovery -> HTTP probe -> JS/XHR crawl -> DAST and vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{ID: "crawl", Stage: "crawl", Engine: "katana", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 25,
						Params: map[string]any{
							"js_crawl": true, "xhr_extraction": true, "depth": 3,
						}},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"crawl"}, Input: "http_url", BatchSize: 50,
						Params: map[string]any{
							"severity": []string{"low", "medium", "high", "critical"},
							"dast":     true,
						}},
				},
			},
		},
		{
			name:        "web-browser",
			description: "Discovery -> HTTP probe -> Chromium browser crawl (rad) -> vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{
						ID: "crawl", Stage: "crawl", Engine: "rad",
						DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 5,
						Params: map[string]any{"max_urls": 2000, "exclude_static": true},
					},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"crawl"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "port-surface",
			description: "Host port discovery with naabu, then nmap service and version detection",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "ports", Stage: "ports", Engine: "naabu", Input: "host", BatchSize: 1},
					{ID: "services", Stage: "services", Engine: "nmap", DependsOn: []string{"ports"}, Input: "host", BatchSize: 10},
				},
			},
		},
		{
			name:        "port-surface-1000",
			description: "Top-1000 TCP port discovery with naabu, then nmap service and version detection",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "ports", Stage: "ports", Engine: "naabu", Input: "host", BatchSize: 1,
						Params: map[string]any{"top_ports": "1000", "skip_cdn": true}},
					{ID: "services", Stage: "services", Engine: "nmap", DependsOn: []string{"ports"}, Input: "host", BatchSize: 10},
				},
			},
		},
		{
			name:        "port-surface-rustscan",
			description: "Top-1000 TCP port discovery with rustscan (raw SYN, IPv4 only), then nmap service and version detection",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "ports", Stage: "ports", Engine: "rustscan", Input: "host", BatchSize: 1,
						Params: map[string]any{"top_ports": "1000"}},
					{ID: "services", Stage: "services", Engine: "nmap", DependsOn: []string{"ports"}, Input: "host", BatchSize: 10},
				},
			},
		},
		{
			name:        "full-port-surface",
			description: "Full 1-65535 TCP port sweep with naabu, then nmap service and version detection",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "ports", Stage: "ports", Engine: "naabu", Input: "host", BatchSize: 1,
						Params: map[string]any{"ports": "1-65535", "skip_cdn": true}},
					{ID: "services", Stage: "services", Engine: "nmap", DependsOn: []string{"ports"}, Input: "host", BatchSize: 10},
				},
			},
		},
		{
			name:        "domain-sweep",
			description: "Subdomain enumeration only; fast inventory refresh with no active probing",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
				},
			},
		},
		{
			name:        "subdomain-bruteforce",
			description: "Dictionary-based DNS brute force with automatic wildcard filtering",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "bruteforce", Stage: "bruteforce", Engine: "dnsx", Input: "root_domain", BatchSize: 1,
						Params: map[string]any{"auto_wildcard": true}},
				},
			},
		},
		{
			name:        "subdomain-bruteforce-balanced",
			description: "Dictionary-based DNS brute force with the pinned 20k balanced wordlist and wildcard filtering",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "bruteforce", Stage: "bruteforce", Engine: "dnsx", Input: "root_domain", BatchSize: 1,
						Params: map[string]any{"auto_wildcard": true, scan.ParamWordlistProfile: scan.WordlistProfileBalanced}},
				},
			},
		},
		{
			name:        "domain-full-discovery",
			description: "Passive and brute-force subdomain discovery, HTTP probe and vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "bruteforce", Stage: "bruteforce", Engine: "dnsx", Input: "root_domain", BatchSize: 1,
						Params: map[string]any{"auto_wildcard": true}},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery", "bruteforce"}, Input: "subdomain", BatchSize: 100},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "domain-full-discovery-balanced",
			description: "Passive and balanced brute-force subdomain discovery, HTTP probe and vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "bruteforce", Stage: "bruteforce", Engine: "dnsx", Input: "root_domain", BatchSize: 1,
						Params: map[string]any{"auto_wildcard": true, scan.ParamWordlistProfile: scan.WordlistProfileBalanced}},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery", "bruteforce"}, Input: "subdomain", BatchSize: 100},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "http-screenshot",
			description: "Capture a browser screenshot for one or more HTTP URLs",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{
						ID:        "screenshot",
						Stage:     "websites",
						Engine:    "httpx",
						Input:     "http_url",
						BatchSize: 50,
						Params: map[string]any{
							"web_server":         false,
							"cdn":                false,
							"jarm":               false,
							"tls":                false,
							"favicon":            false,
							"screenshot":         true,
							"threads":            4,
							"timeout":            10,
							"retries":            0,
							"screenshot_timeout": 10,
							"screenshot_idle":    1,
						},
					},
				},
			},
		},
		{
			name:        "asset-refresh",
			description: "Refresh HTTP status, title, web server and favicon for library assets",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{
						ID:        "refresh",
						Stage:     "websites",
						Engine:    "httpx",
						Input:     "http_url",
						BatchSize: 100,
						Params: map[string]any{
							"web_server": true,
							"cdn":        false,
							"jarm":       false,
							"tls":        false,
							"favicon":    true,
							"screenshot": false,
							"threads":    8,
							"timeout":    10,
							"retries":    0,
						},
					},
				},
			},
		},
		{
			name:        "full-surface",
			description: "Discovery, HTTP probe, port scan, service detection and vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{ID: "ports", Stage: "ports", Engine: "naabu", DependsOn: []string{"websites"}, Input: "host", BatchSize: 1},
					{ID: "services", Stage: "services", Engine: "nmap", DependsOn: []string{"ports"}, Input: "host", BatchSize: 10},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "web-full",
			description: "Discovery, HTTP probe, passive URLs, subdomain takeover, crawl, secret exposure and vulnerability candidates",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{
						// Passive sources only see the domain. Running the stage
						// without dependencies gives it the job scope roots and
						// subdomains; gau --subs expands below each root.
						ID: "urls", Stage: "urls", Engine: "urls", Input: "domain", BatchSize: 10,
						Params: map[string]any{
							"providers":      "wayback,commoncrawl,otx,urlscan",
							"max_urls":       2000,
							"exclude_static": true,
							"threads":        10,
						},
					},
					{
						ID: "takeover", Stage: "takeover", Engine: "nuclei",
						DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100,
						Params: map[string]any{
							"templates": []string{
								"/opt/nuclei-templates/http/takeovers/",
								"/opt/nuclei-templates/dns/detect-dangling-cname.yaml",
							},
							"severity":           []string{"low", "medium", "high", "critical"},
							"rate":               30,
							"candidate_category": "takeover",
						},
					},
					{ID: "crawl", Stage: "crawl", Engine: "katana", DependsOn: []string{"websites", "urls"}, Input: "http_url", BatchSize: 50},
					{
						ID: "secrets", Stage: "secrets", Engine: "nuclei",
						DependsOn: []string{"crawl", "urls"}, Input: "http_url", BatchSize: 50,
						Params: map[string]any{
							"templates": []string{
								"/opt/nuclei-templates/http/exposures/tokens/",
								"/opt/nuclei-templates/http/exposures/configs/",
								"/opt/nuclei-templates/http/exposures/logs/",
								"/opt/suncrow/templates/secrets/",
							},
							"severity":           []string{"medium", "high", "critical"},
							"rate":               25,
							"redact":             true,
							"candidate_category": "secret",
						},
					},
					{ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei", DependsOn: []string{"websites", "urls", "crawl"}, Input: "http_url", BatchSize: 50, Params: severity},
				},
			},
		},
		{
			name:        "web-secrets",
			description: "Subdomain discovery, HTTP probe, passive URLs, crawl, nuclei exposures and trufflehog secret scanning",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
					{ID: "websites", Stage: "websites", Engine: "httpx", DependsOn: []string{"discovery"}, Input: "subdomain", BatchSize: 100},
					{
						ID: "urls", Stage: "urls", Engine: "urls", Input: "domain", BatchSize: 10,
						Params: map[string]any{
							"providers":      "wayback,commoncrawl,otx,urlscan",
							"max_urls":       2000,
							"exclude_static": true,
							"threads":        10,
						},
					},
					{ID: "crawl", Stage: "crawl", Engine: "katana", DependsOn: []string{"websites", "urls"}, Input: "http_url", BatchSize: 50},
					{
						ID: "secrets", Stage: "secrets", Engine: "nuclei",
						DependsOn: []string{"crawl", "urls"}, Input: "http_url", BatchSize: 50,
						Params: map[string]any{
							"templates": []string{
								"/opt/nuclei-templates/http/exposures/tokens/",
								"/opt/nuclei-templates/http/exposures/configs/",
								"/opt/nuclei-templates/http/exposures/logs/",
								"/opt/suncrow/templates/secrets/",
							},
							"severity":           []string{"medium", "high", "critical"},
							"rate":               25,
							"redact":             true,
							"candidate_category": "secret",
						},
					},
					{
						ID: "secret-files", Stage: "secrets", Engine: "trufflehog",
						DependsOn: []string{"crawl", "urls"}, Input: "http_url", BatchSize: 20,
						Params: map[string]any{
							"max_urls":           200,
							"max_bytes":          5242880,
							"timeout":            10,
							"concurrency":        8,
							"verify":             false,
							"redact":             true,
							"candidate_category": "secret",
						},
					},
				},
			},
		},
		{
			name:        "service-fast",
			description: "Top-1000 TCP ports with fingerprintx protocol/product/version detection; connect-only and much faster than nmap -sV",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "ports", Stage: "ports", Engine: "naabu", Input: "host", BatchSize: 1,
						Params: map[string]any{"top_ports": "1000", "skip_cdn": true}},
					{ID: "services", Stage: "services", Engine: "fingerprintx", DependsOn: []string{"ports"}, Input: "host", BatchSize: 20,
						Params: map[string]any{"fast": false, "timeout": 2}},
				},
			},
		},
		{
			name:        "port-deep",
			description: "Port discovery plus aggressive nmap service detection with persisted product/version/CPE fingerprint",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "ports", Stage: "ports", Engine: "naabu", Input: "host", BatchSize: 1,
						Params: map[string]any{"top_ports": "1000", "skip_cdn": true}},
					{ID: "services", Stage: "services", Engine: "nmap", DependsOn: []string{"ports"}, Input: "host", BatchSize: 10,
						Params: map[string]any{"version_intensity": 9}},
				},
			},
		},
		{
			name:        "port-nse",
			description: "Top-1000 TCP ports, nmap service detection and non-intrusive NSE discovery scripts",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "ports", Stage: "ports", Engine: "naabu", Input: "host", BatchSize: 1,
						Params: map[string]any{"top_ports": "1000", "skip_cdn": true}},
					{ID: "services", Stage: "services", Engine: "nmap", DependsOn: []string{"ports"}, Input: "host", BatchSize: 10,
						Params: map[string]any{
							"version_intensity": 2,
							"nse_safe":          true,
							"nse_timeout":       60,
						}},
				},
			},
		},
		{
			name:        "udp-surface",
			description: "Top-50 UDP ports with nmap service detection and safe UDP NSE scripts",
			definition: scan.ProfileDefinition{
				Version: 1,
				Stages: []scan.StageDefinition{
					{ID: "udp", Stage: "ports", Engine: "nmap", Input: "host", BatchSize: 10,
						Params: map[string]any{
							"protocol":          "udp",
							"top_ports":         "50",
							"version_intensity": 2,
							"nse_safe":          true,
							"nse_timeout":       60,
						}},
				},
			},
		},
		{
			name:        "full-coverage",
			description: "Full root-domain coverage: passive + active discovery, HTTP mapping, passive URLs, static + browser crawl, directory discovery, ports + service fingerprinting, takeover, secrets and vulnerability candidates",
			definition:  fullCoverageProfileDefinition("naabu", false),
		},
		{
			name:        "full-coverage-deep",
			description: "Deep full root-domain coverage with the balanced DNS/directory wordlists, headless crawl, deeper nmap fingerprinting and larger URL budgets",
			definition:  fullCoverageProfileDefinition("naabu", true),
		},
		{
			name:        "full-coverage-rustscan",
			description: "Full root-domain coverage using rustscan for top-1000 TCP discovery (IPv4 only), then nmap and fingerprintx service detection",
			definition:  fullCoverageProfileDefinition("rustscan", false),
		},
	}
	for _, builtin := range builtins {
		if err := builtin.definition.Validate(); err != nil {
			return fmt.Errorf("seed profile %q: %w", builtin.name, err)
		}
		raw, err := json.Marshal(builtin.definition)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(`
INSERT INTO scan_profiles(name, version, description, definition, enabled)
VALUES ($1, 1, $2, $3::jsonb, true)
ON CONFLICT (name, version) DO NOTHING`, builtin.name, builtin.description, raw); err != nil {
			return err
		}
	}
	return nil
}

// fullCoverageProfileDefinition is the one-workflow alternative to combining
// the scenario presets by hand. It keeps the strongly-overlapping engines on
// separate branches (naabu vs rustscan, katana vs rad, nmap vs fingerprintx)
// and joins their observations at the nuclei stages.
func fullCoverageProfileDefinition(portEngine string, deep bool) scan.ProfileDefinition {
	dnsxParams := map[string]any{"auto_wildcard": true}
	if deep {
		dnsxParams[scan.ParamWordlistProfile] = scan.WordlistProfileBalanced
	}

	crawlParams := map[string]any{
		"js_crawl":       true,
		"xhr_extraction": true,
		"depth":          3,
	}
	if deep {
		crawlParams = map[string]any{
			"headless":        true,
			"js_crawl":        true,
			"xhr_extraction":  true,
			"form_extraction": true,
			"depth":           4,
			"known_files":     "all",
		}
	}

	directoryParams := map[string]any{
		"auto_calibrate":  true,
		"recursion":       true,
		"recursion_depth": 1,
	}
	if deep {
		directoryParams = map[string]any{
			"auto_calibrate":          true,
			"recursion":               true,
			"recursion_depth":         2,
			scan.ParamWordlistProfile: scan.WordlistProfileBalanced,
		}
	}

	urlsMax := 2000
	radMax := 1000
	trufflehogMax := 200
	if deep {
		urlsMax = 5000
		radMax = 3000
		trufflehogMax = 500
	}

	serviceStage := scan.StageDefinition{
		ID: "services", Stage: "services", Engine: "nmap",
		DependsOn: []string{"ports"}, Input: "host", BatchSize: 10,
	}
	if deep {
		serviceStage.Params = map[string]any{
			"version_intensity": 9,
			"nse_safe":          true,
			"nse_timeout":       60,
		}
	}

	severity := func() map[string]any {
		return map[string]any{"severity": []string{"low", "medium", "high", "critical"}}
	}

	portParams := map[string]any{"top_ports": "1000", "skip_cdn": true}
	return scan.ProfileDefinition{
		Version: 1,
		Stages: []scan.StageDefinition{
			{ID: "discovery", Stage: "discovery", Engine: "subfinder", Input: "root_domain", BatchSize: 1},
			{
				ID: "bruteforce", Stage: "bruteforce", Engine: "dnsx",
				Input: "root_domain", BatchSize: 1, Params: dnsxParams,
			},
			{
				ID: "websites", Stage: "websites", Engine: "httpx",
				DependsOn: []string{"discovery", "bruteforce"}, Input: "subdomain", BatchSize: 100,
			},
			{
				ID: "urls", Stage: "urls", Engine: "urls", Input: "domain", BatchSize: 10,
				Params: map[string]any{
					"providers":      "wayback,commoncrawl,otx,urlscan",
					"max_urls":       urlsMax,
					"exclude_static": true,
					"threads":        10,
				},
			},
			{
				ID: "crawl", Stage: "crawl", Engine: "katana",
				DependsOn: []string{"websites", "urls"}, Input: "http_url", BatchSize: 50,
				Params: crawlParams,
			},
			{
				ID: "browser", Stage: "crawl", Engine: "rad",
				DependsOn: []string{"websites"}, Input: "http_url", BatchSize: 5,
				Params: map[string]any{"max_urls": radMax, "exclude_static": true},
			},
			{
				ID: "directories", Stage: "directories", Engine: "ffuf",
				DependsOn: []string{"websites"}, Input: "url", BatchSize: 1,
				Params: directoryParams,
			},
			{
				ID: "ports", Stage: "ports", Engine: portEngine,
				DependsOn: []string{"discovery", "bruteforce"}, Input: "host", BatchSize: 1,
				Params: portParams,
			},
			serviceStage,
			{
				ID: "service-fingerprint", Stage: "services", Engine: "fingerprintx",
				DependsOn: []string{"ports"}, Input: "host", BatchSize: 20,
				Params: map[string]any{"fast": false, "timeout": 2},
			},
			{
				ID: "takeover", Stage: "takeover", Engine: "nuclei",
				DependsOn: []string{"discovery", "bruteforce"}, Input: "subdomain", BatchSize: 100,
				Params: map[string]any{
					"templates": []string{
						"/opt/nuclei-templates/http/takeovers/",
						"/opt/nuclei-templates/dns/detect-dangling-cname.yaml",
					},
					"severity":           []string{"low", "medium", "high", "critical"},
					"rate":               30,
					"candidate_category": "takeover",
				},
			},
			{
				ID: "secrets", Stage: "secrets", Engine: "nuclei",
				DependsOn: []string{"crawl", "urls"}, Input: "http_url", BatchSize: 50,
				Params: map[string]any{
					"templates": []string{
						"/opt/nuclei-templates/http/exposures/tokens/",
						"/opt/nuclei-templates/http/exposures/configs/",
						"/opt/nuclei-templates/http/exposures/logs/",
						"/opt/suncrow/templates/secrets/",
					},
					"severity":           []string{"medium", "high", "critical"},
					"rate":               25,
					"redact":             true,
					"candidate_category": "secret",
				},
			},
			{
				ID: "secret-files", Stage: "secrets", Engine: "trufflehog",
				DependsOn: []string{"crawl", "urls"}, Input: "http_url", BatchSize: 20,
				Params: map[string]any{
					"max_urls":           trufflehogMax,
					"max_bytes":          5242880,
					"timeout":            10,
					"concurrency":        8,
					"verify":             false,
					"redact":             true,
					"candidate_category": "secret",
				},
			},
			{
				ID: "vulnerability", Stage: "vulnerability", Engine: "nuclei",
				DependsOn: []string{"websites", "urls", "crawl", "browser", "directories"},
				Input:     "http_url", BatchSize: 50, Params: severity(),
			},
		},
	}
}

// ScanEngineConfig configures the built-in engine pack rows.
type ScanEngineConfig struct {
	Image         string
	Digest        string
	AllowUnpinned bool
}

// EnsureEnginePacks seeds one row per built-in engine. A pack is enabled only
// when the configured digest is a real sha256 digest, unless the operator
// explicitly allows an unpinned local image for development. Superseded
// digests for the same engine/version are removed so rebuilds do not
// accumulate disabled history; scan_runs keeps the digest used by each run.
func (s *ScanStore) EnsureEnginePacks(cfg ScanEngineConfig) error {
	image := strings.TrimSpace(cfg.Image)
	if image == "" {
		image = "suncrow-scan-engine:dev"
	}
	digest := strings.TrimSpace(cfg.Digest)
	pinned := ValidImageDigest(digest)
	enabled := pinned || cfg.AllowUnpinned
	if digest == "" {
		digest = "local-dev"
	}
	for _, spec := range scan.Engines {
		inSchema, _ := json.Marshal(map[string]any{"input": spec.Inputs})
		outSchema, _ := json.Marshal(map[string]any{"format": spec.OutputFormat})
		if _, err := s.db.Exec(`
UPDATE scan_engine_packs SET enabled=false
WHERE engine=$1 AND version=$2 AND image_digest<>$3`, spec.Engine, spec.Version, digest); err != nil {
			return err
		}
		if _, err := s.db.Exec(`
INSERT INTO scan_engine_packs(engine, version, image, image_digest, input_schema, output_schema, enabled)
VALUES ($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7)
ON CONFLICT (engine, version, image_digest) DO UPDATE SET
    image=EXCLUDED.image,
    input_schema=EXCLUDED.input_schema,
    output_schema=EXCLUDED.output_schema,
    enabled=EXCLUDED.enabled`,
			spec.Engine, spec.Version, image, digest, inSchema, outSchema, enabled); err != nil {
			return err
		}
		if _, err := s.db.Exec(`
DELETE FROM scan_engine_packs
WHERE engine=$1 AND version=$2 AND image_digest<>$3`, spec.Engine, spec.Version, digest); err != nil {
			return err
		}
	}
	return nil
}

// ValidImageDigest reports whether digest is a fully pinned sha256 image
// digest. Remote nodes require a pinned digest; an unpinned local development
// image is only usable when the operator explicitly allows it.
func ValidImageDigest(digest string) bool {
	if !strings.HasPrefix(digest, "sha256:") {
		return false
	}
	hex := strings.TrimPrefix(digest, "sha256:")
	if len(hex) != 64 {
		return false
	}
	for _, r := range hex {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// ListScanEnginePacks returns the configured engine rows for the workflow page.
func (s *ScanStore) ListScanEnginePacks() ([]scan.EnginePack, error) {
	rows, err := s.db.Query(`
SELECT id, engine, version, image, image_digest, input_schema, output_schema, enabled, created_at
FROM scan_engine_packs
ORDER BY engine, version DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scan.EnginePack{}
	for rows.Next() {
		var (
			p         scan.EnginePack
			in        []byte
			outSchema []byte
		)
		if err := rows.Scan(&p.ID, &p.Engine, &p.Version, &p.Image, &p.ImageDigest,
			&in, &outSchema, &p.Enabled, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.InputSchema = rawJSONOrObject(in)
		p.OutputSchema = rawJSONOrObject(outSchema)
		out = append(out, p)
	}
	return out, rows.Err()
}

// EnginePackFor returns the enabled pack for engine, or ErrEnginePackNotReady.
func (s *ScanStore) EnginePackFor(engine, version string) (*scan.EnginePack, error) {
	var (
		p   scan.EnginePack
		in  []byte
		out []byte
	)
	err := s.db.QueryRow(`
SELECT id, engine, version, image, image_digest, input_schema, output_schema, enabled, created_at
FROM scan_engine_packs
WHERE engine=$1 AND ($2='' OR version=$2)
ORDER BY enabled DESC, id DESC LIMIT 1`, engine, version).
		Scan(&p.ID, &p.Engine, &p.Version, &p.Image, &p.ImageDigest, &in, &out, &p.Enabled, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("engine pack %s not configured", engine)
	}
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, fmt.Errorf("engine pack %s %s is not enabled (pin an image digest or set SUNCROW_SCAN_ALLOW_UNPINNED=1)", p.Engine, p.Version)
	}
	p.InputSchema = rawJSONOrObject(in)
	p.OutputSchema = rawJSONOrObject(out)
	return &p, nil
}
