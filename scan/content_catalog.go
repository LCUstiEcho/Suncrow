package scan

// BuiltinContentItem describes one read-only content pack shipped with the
// scan engine image. Custom uploads remain in scan_content and are listed
// separately by the API.
type BuiltinContentItem struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Name      string   `json:"name"`
	Profile   string   `json:"profile,omitempty"`
	Engines   []string `json:"engines,omitempty"`
	Entries   int64    `json:"entries"`
	Version   string   `json:"version"`
	Source    string   `json:"source"`
	SourceURL string   `json:"source_url,omitempty"`
	License   string   `json:"license"`
	SHA256    string   `json:"sha256,omitempty"`
	Path      string   `json:"path,omitempty"`
	Default   bool     `json:"default"`
}

const (
	secListsCommit            = "d5bda8ae"
	secListsSubdomainsSHA256  = "685fad386d19c3b7ecbcd18645606bc5c47a3b2339fa3d79f44c46bd9e79c1ef"
	secListsDirectoriesSHA256 = "06e1ac7b390c17eb9e0da416d0599c785a1541813daa95b01c676bc92d55185f"
	subdomainsSmallSHA256     = "fb5a3d819d4b5919d501cbce8d74e7a6249638f2c19cf225de105e8aa7a35eff"
	directoriesSmallSHA256    = "25b4542aec2c239bbfdf6f5fdc82d2c9445bb32d37e09abc2186c5b9eea637a1"
	nucleiTemplatesVersion    = "v10.5.1"
	nucleiTemplatesEntryCount = 14148
)

// BuiltinContentCatalog returns the content baked into Dockerfile.scan-engine.
// Counts and checksums are covered by content_catalog_test.go so a wordlist
// edit cannot silently make the operator-facing inventory lie.
func BuiltinContentCatalog() []BuiltinContentItem {
	return []BuiltinContentItem{
		{
			ID: "subdomains-small", Kind: "wordlist", Name: "DNS fast",
			Profile: "small", Engines: []string{"dnsx"}, Entries: 309,
			Version: "curated", Source: "Suncrow", License: "Project",
			SHA256: subdomainsSmallSHA256, Path: "/opt/suncrow/wordlists/subdomains.txt",
			Default: true,
		},
		{
			ID: "subdomains-balanced", Kind: "wordlist", Name: "DNS balanced",
			Profile: "balanced", Engines: []string{"dnsx"}, Entries: 20000,
			Version: secListsCommit, Source: "SecLists",
			SourceURL: "https://github.com/danielmiessler/SecLists",
			License:   "MIT", SHA256: secListsSubdomainsSHA256,
			Path: "/opt/suncrow/wordlists/subdomains-top20k.txt",
		},
		{
			ID: "directories-small", Kind: "wordlist", Name: "Directories fast",
			Profile: "small", Engines: []string{"ffuf"}, Entries: 216,
			Version: "curated", Source: "Suncrow", License: "Project",
			SHA256: directoriesSmallSHA256, Path: "/opt/suncrow/wordlists/common.txt",
			Default: true,
		},
		{
			ID: "directories-balanced", Kind: "wordlist", Name: "Directories balanced",
			Profile: "balanced", Engines: []string{"ffuf"}, Entries: 20115,
			Version: secListsCommit, Source: "SecLists",
			SourceURL: "https://github.com/danielmiessler/SecLists",
			License:   "MIT", SHA256: secListsDirectoriesSHA256,
			Path: "/opt/suncrow/wordlists/directories-raft-small.txt",
		},
		{
			ID: "nuclei-templates", Kind: "nuclei_template", Name: "Nuclei templates",
			Engines: []string{"nuclei"}, Entries: nucleiTemplatesEntryCount,
			Version: nucleiTemplatesVersion, Source: "ProjectDiscovery",
			SourceURL: "https://github.com/projectdiscovery/nuclei-templates",
			License:   "MIT", Path: "/opt/nuclei-templates", Default: true,
		},
	}
}
